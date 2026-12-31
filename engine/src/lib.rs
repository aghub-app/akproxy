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
    host::{CancelHandle, Host},
    modules,
};

static STOPS: LazyLock<Mutex<HashMap<u64, CancelHandle>>> = LazyLock::new(Default::default);
thread_local! { static LOCAL: RefCell<Option<Instance>> = const {RefCell::new(None)}; }

struct Instance {
    id: u64,
    invoke: CallableRef,
    driver: Driver,
}

fn create(id: u64, source: &str) -> Result<Instance, String> {
    let host = Host::capture();
    let cancel = host.clock.cancel_handle();
    let mut d = Driver::with_heap(host, 128 << 20)?;
    // No entry::realm, filesystem resolver, package installer or process module.
    modules::exception::install(&mut d)?;
    modules::timers::install(&mut d)?;
    modules::event::install(&mut d)?;
    modules::async_hooks::install(&mut d)?;
    modules::abort::install(&mut d)?;
    modules::url::install(&mut d)?;
    modules::buffer::install(&mut d)?;
    modules::util::install(&mut d)?;
    modules::intl::install(&mut d)?;
    modules::crypto::install(&mut d)?;
    modules::stream_web::install(&mut d)?;
    modules::fetch::install(&mut d)?;
    // The Web constructors use the fetch prelude. Its transport is a global
    // lookup, including from __fetch_tls. Remove it before any package runs.
    d.eval("for (const k of ['__fetch','__fetch_read','__fetch_abort','__fetch_free','__log']) Object.defineProperty(globalThis,k,{value:undefined,configurable:false,writable:false}); globalThis.fetch=undefined;")?;
    STOPS.lock().unwrap().insert(id, cancel);
    let Value::Object(obj) = d.timed(Duration::from_secs(15), |d| d.eval(source))? else {
        return Err("entry".into());
    };
    let invoke = d
        .context()
        .as_callable(&obj)
        .map_err(|e| e.to_string())?
        .ok_or("entry")?;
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
                0 if vm.is_none() => {
                    *vm = Some(super::create(id, input)?);
                    Ok(String::new())
                }
                2 => {
                    super::STOPS.lock().unwrap().remove(&id);
                    *vm = None;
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
