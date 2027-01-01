// A pooled callable holds the module, never the previous request's context.
(load => {
  let gateway, hooks, ctx, output
  const noop = () => {}
  globalThis.console = {log:noop, info:noop, warn:noop, error:noop, debug:noop}
  async function run(a) {
    if (a.op === "init") {
      if (!gateway) {
        await load(mod => { gateway = mod.default ?? mod })
        hooks = ["onRequest","onAccount","onProvider","onEvent","onResponse"].filter(k=>typeof gateway[k]==="function")
        if (!hooks.length) throw Error()
      }
      ctx = {...a.info, options:a.options ?? {}, state:{}}
      return hooks
    }
    if (a.op === "end") {
      ctx = undefined
      return
    }
    return hook(a)
  }
  async function hook(a) {
    const k=a.hook
    if (k==="onAccount") ctx.account=a.data ?? undefined
    if (k==="onAccount" && !a.data) return {}
    if (k==="onProvider") ctx.provider=a.provider
    if (k==="onEvent" || k==="onResponse") ctx.status=a.status
    if (!gateway[k] || (k==="onEvent" && gateway.events && (!a.event || !gateway.events.includes(a.event)))) return {}
    let reject
    ctx.reject=(status,message)=>{
      if(k==="onRequest") reject ??= {status:typeof status==="number" && status>=400 && status<=599 ? Math.trunc(status) : 403,
        message:typeof message==="string"?message:"turned away by a gateway middleware"}
    }
    const value=await gateway[k](a.data,ctx)
    if (reject) return {reject}
    if (value===undefined) return {}
    if (value===null && k==="onEvent") return {drop:true}
    if (!value || typeof value!=="object") throw Error()
    if (k==="onAccount") return {skip:value.skip===true}
    return {data:value}
  }
  return input => {
    if (input === undefined) {
      const reply = output
      output = undefined
      return reply ?? ""
    }
    run(JSON.parse(input))
      .then(value => { output = JSON.stringify({value}) })
      .catch(() => { output = '{"failed":"plugin_failed"}' })
  }
})
