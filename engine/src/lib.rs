//! Synchronous Scarf boundary. Only the cancellation latch crosses threads.
use std::{
    cell::RefCell,
    collections::HashMap,
    sync::{LazyLock, Mutex},
    time::Duration,
};
use tachyon::engine::api::core::{CallableRef, JsString, Value};
use xmas_runtime::{
    driver::Driver,
    entry,
    host::{CancelHandle, Host},
};

static STOPS: LazyLock<Mutex<HashMap<u64, CancelHandle>>> = LazyLock::new(Default::default);
thread_local! { static LOCAL: RefCell<Option<Instance>> = const {RefCell::new(None)}; }

struct Instance {
    id: u64,
    invoke: CallableRef,
    driver: Driver,
}

fn create(id: u64, source: &str, gateway: bool) -> Result<Instance, String> {
    let host = Host::capture();
    let cancel = host.clock.cancel_handle();
    // A gateway only needs Tachyon and its job queue. Only provider
    // sessions install Xmas's native modules and package resolver.
    let mut d = if gateway {
        Driver::with_heap(host, 128 << 20)?
    } else {
        entry::realm(host, "")?
    };
    let Value::Object(obj) = d.timed(Duration::from_secs(15), |d| d.eval(source))? else {
        return Err("entry".into());
    };
    let invoke = d
        .context()
        .as_callable(&obj)
        .map_err(|e| e.to_string())?
        .ok_or("entry")?;
    STOPS.lock().unwrap().insert(id, cancel);
    Ok(Instance {
        id,
        invoke,
        driver: d,
    })
}

impl Instance {
    fn step(&mut self, input: &str) -> Result<String, String> {
        let arg = Value::String(JsString::try_from_utf8(input).map_err(|_| "allocation")?);
        let d = &mut self.driver;
        let run = &self.invoke;
        d.timed(Duration::from_secs(15), |d| {
            if !input.is_empty() {
                d.context()
                    .call(run, Value::Undefined, &[arg])
                    .map_err(|e| d.render(e))?;
            }
            d.slice()?;
            match d.context().call(run, Value::Undefined, &[]) {
                Ok(Value::String(s)) => Ok(s.to_utf8_lossy()),
                Err(e) => Err(d.render(e)),
                _ => Err("protocol".into()),
            }
        })
    }
}

#[scarf::bridge]
pub mod akplugins {
    #[scarf(export)]
    pub fn turn(id: u64, op: i32, input: &str) -> Result<String, String> {
        if op == 3 {
            if let Some(stop) = super::STOPS.lock().unwrap().get(&id) {
                stop.cancel();
            }
            return Ok(String::new());
        }
        super::LOCAL.with(|cell| {
            let mut vm = cell.try_borrow_mut().map_err(|_| "reentry")?;
            match op {
                0 | 5 if vm.is_none() => {
                    *vm = Some(super::create(id, input, op == 5)?);
                    Ok(String::new())
                }
                2 => {
                    super::STOPS.lock().unwrap().remove(&id);
                    *vm = None;
                    Ok(String::new())
                }
                // A browser may follow a redirect after the plugin has already
                // resolved its login promise. Let its listener finish on this
                // same thread, without keeping a broken listener forever.
                4 => {
                    let d = &mut vm.as_mut().filter(|v| v.id == id).ok_or("thread")?.driver;
                    if d.host.bridge.has_work() {
                        let grace = std::time::Duration::from_secs(15);
                        d.timed(grace, |d| {
                            xmas_runtime::host::block_on(async {
                                let _ = tokio::time::timeout(grace, d.run_until_idle()).await;
                            });
                        });
                    }
                    Ok(String::new())
                }
                1 => vm
                    .as_mut()
                    .filter(|v| v.id == id)
                    .ok_or("thread")?
                    .step(input),
                _ => Err("operation".into()),
            }
        })
    }
}
