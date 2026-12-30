// One instance per request and plugin. The only asynchronous host operations
// below are explicit messages. Reading the next chunk requires another pull.
(load => {
  let output, next = 0, gateway, ctx, provider, credential, changed, login, reader
  const queue = [], pending = new Map(), providers = new Map()
  globalThis.__process = {env:{}, argv:[], platform:"unsupported", versions:{}, cwd:()=>"/package", on:()=>{}, once:()=>{}}
  const noop = () => {}
  globalThis.console = { log: noop, info: noop, warn: noop, debug: noop, error: noop }
  const ask = task => new Promise((resolve, reject) => {
    const id = ++next
    pending.set(id, {resolve, reject})
    queue.push({id, ...task})
  })
  globalThis.fetch = async (input, init) => {
    const r = new Request(input, init)
    if (r.signal?.aborted) throw Error()
    const reply = await ask({op:"fetch", url:r.url, method:r.method,
      headers:Object.fromEntries(r.headers), body:await r.text()})
    const body = [204,205,304].includes(reply.status) ? null : new ReadableStream({
      async pull(c) {
        const chunk = await ask({op:"read", stream:reply.stream})
        if (chunk.done) c.close()
        else c.enqueue(new Uint8Array(Buffer.from(chunk.data, "base64")))
      },
      cancel() { return ask({op:"close",stream:reply.stream}) }
    }, {highWaterMark:0})
    return new Response(body, {status:reply.status,headers:reply.headers})
  }
  const getAuth = async () => credential
  function save(info) {
    if (!info || (!info.key && !info.access && !info.refresh)) throw Error()
    credential = {...info, type:info.refresh || info.access ? "oauth" : "api"}
    changed = credential
  }
  function finishLogin(result, method, inputs, key) {
    if (!result || result.provider && result.provider !== provider.id) throw Error()
    const directOAuth = method.type === "oauth" && !result.type && (result.access || result.refresh)
    if (result.type !== "success" && !directOAuth) throw Error()
    const {type, provider: owner, ...fields} = result
    if (fields.refresh || fields.access) { save(fields); return }
    const apiKey = fields.key ?? key
    if (!apiKey) throw Error()
    // Without authorize, named prompts are the only way to pass additional
    // login parameters. With authorize, the plugin owns typed answers.
    const answers = Object.create(null)
    for (const q of method.prompts ?? []) {
      if (method.authorize && q.type !== "select") continue
      if (inputs && Object.hasOwn(inputs, q.key) && inputs[q.key] !== key && inputs[q.key] !== apiKey)
        answers[q.key] = inputs[q.key]
    }
    const metadata = {...answers, ...fields.metadata}
    save(Object.keys(metadata).length ? {key:apiKey, metadata} : {key:apiKey})
  }
  const client = {
    auth:{set:async ({path,body}) => {
      if (!provider || path?.id !== provider.id) throw Error()
      save(body)
    }},
    app:{log:async()=>{}}, config:{get:async()=>({data:{}})}, tui:{showToast:async()=>{}}
  }
  async function initialize(a) {
    await load()
    const mod = globalThis.__package
    if (a.gateway) {
      gateway = mod.default ?? mod
      const hooks = ["onRequest","onAccount","onProvider","onEvent","onResponse"].filter(k=>typeof gateway[k]==="function")
      if (!hooks.length) throw Error()
      ctx = {...a.info, options:a.options ?? {}, state:{}}
      return hooks
    }
    const cfg = {provider:{}}
    const fns = mod.default?.server ? [mod.default.server] :
      [...new Set(Object.values(mod).map(f=>f?.server ?? f).filter(f=>typeof f==="function"))]
    for (const fn of fns) {
      const h = await fn({client, directory:".",worktree:".",project:{id:"akproxy"}}, a.options ?? {})
      if (!h?.auth?.provider) continue
      await h.config?.(cfg)
      const id=h.auth.provider
      providers.set(id,{id, auth:h.auth, hook:h.provider, headers:h["chat.headers"], config:cfg.provider[id] ?? {}})
    }
    if (!providers.size && !(a.companion && fns.length)) throw Error()
    provider = providers.get(a.provider)
    credential = a.credential
    return Array.from(providers.values(),p=>({id:p.id,name:p.config.name ?? p.id,
      models:Object.keys(p.config.models ?? {}),methods:(p.auth.methods??[]).map(({type,label,prompts,authorize,keyless})=>({
        type,label,prompts,
        // Legacy API methods can collect the credential in their own prompts.
        // Without authorize, inputs are metadata and the host still needs a key.
        keyless:type==="api" && typeof authorize==="function" &&
          (keyless ?? (Array.isArray(prompts) && prompts.some(q=>["password","input","text"].includes(q?.type))))
      })),
      refreshLead:Number.isFinite(p.auth.refreshLead)&&p.auth.refreshLead>=0?Math.min(86400000,Math.floor(p.auth.refreshLead)):300000,
      usage:typeof p.auth.usage==="function", refresh:typeof p.auth.refresh==="function"}))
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
  // Public model keys belong to routing and hooks. Only fetch uses api.id.
  function modelInfo(info, key, api) {
    const cfg = Object.hasOwn(info.models,key) ? info.models[key] : undefined
    const route = api ?? {id:cfg?.id, npm:cfg?.provider?.npm, url:cfg?.provider?.api}
    return {...cfg, id:key, providerID:info.id, name:cfg?.name ?? key,
      api:{
        id:route.id || key,
        npm:route.npm || info.npm || "@ai-sdk/openai-compatible",
        url:route.url || info.options.baseURL || info.api || ""
      }}
  }
  function withModels(info, apis) {
    const models = Object.keys(apis ?? info.models).map(key => [key,modelInfo(info,key,apis?.[key])])
    return {...info,models:Object.fromEntries(models)}
  }
  async function chatHeaders(a, info, model, options, headers) {
    const fn = provider.headers
    if (typeof fn !== "function") return
    const modelID = model.id, providerID = provider.id
    const sessionID = a.info?.sessionID ?? ""
    const input = {
      agent:"build", sessionID, model,
      ...(a.info?.caller ? {caller:a.info.caller} : {}),
      provider:{source:"custom", info, options},
      message:{id:"", sessionID, role:"user", agent:"build", time:{created:Date.now()}, model:{providerID,modelID}}
    }
    const out = {headers:{}}
    // A failed optional hook must not expose its JS exception to the client.
    try { await fn(input, out) } catch {}
    for (const [name,value] of Object.entries(out.headers)) headers.set(name,String(value))
  }
  async function run(a) {
    if (a.op==="init") return initialize(a)
    if (a.op==="hook") return hook(a)
    const {id,auth,config,hook:ph}=provider
    const info={...config,id,name:config.name??id,options:config.options??{},models:config.models??{}}
    const signal=new AbortController().signal
    switch(a.op) {
      case "login": {
        const m=auth.methods[a.method]
        const r=m.type==="api" && !m.authorize ? {type:"success"} :
          await m.authorize(m.type==="oauth"&&!m.prompts?.length?undefined:a.inputs??{},{signal})
        if (r.callback) {
          login=async code=>finishLogin(await r.callback(code),m,a.inputs,a.key)
          return {url:r.url,method:r.method,instructions:r.instructions}
        }
        finishLogin(r,m,a.inputs,a.key)
        return {}
      }
      case "callback": {
        await login(a.code)
        return {}
      }
      case "models": {
        if (!ph?.models) return {keys:Object.keys(info.models)}
        const models=await ph.models(withModels(info),{auth:credential,signal,refresh:true})
        const keys=Object.keys(models??{})
        const apis=Object.fromEntries(keys.map(key=>{
          const {id,url,npm}=models[key]?.api ?? {}
          return [key,{id,url,npm}]
        }))
        return {keys,apis}
      }
      case "refresh": {
        const update=await auth.refresh(credential,id)
        if (!update) throw Error()
        save({...credential,...update})
        return {}
      }
      case "usage": return auth.usage(getAuth,info,{signal,asked:true})
      case "execute": {
        const resolved=withModels(info,a.apis)
        const modelID=a.info?.modelKey ?? a.data.model
        const model=Object.hasOwn(resolved.models,modelID) ? resolved.models[modelID] : modelInfo(info,modelID)
        const {id:wireID,url}=model.api
        const o=await auth.loader?.(getAuth,resolved)??{}
        const base=o.baseURL || url
        if (!base) throw Error()
        const headers=new Headers({...info.options.headers,...o.headers,"content-type":"application/json"})
        const key=o.apiKey??credential?.key
        if(key&&!headers.has("authorization")) headers.set("authorization","Bearer "+key)
        await chatHeaders(a,resolved,model,o,headers)
        a.data.model=wireID
        if (a.info?.reasoningEffort) a.data.reasoning_effort=a.info.reasoningEffort
        const r=await (o.fetch??fetch)(base.replace(/\/+$/,"")+"/chat/completions",
          {method:"POST",headers,body:JSON.stringify(a.data),signal})
        if (!r.ok) return {status:r.status}
        reader=r.body.getReader()
        return {status:r.status}
      }
      case "next": {
        const {value,done}=await reader.read()
        return done?{done:true}:{data:Buffer.from(value).toString("base64")}
      }
      default: throw Error()
    }
  }
  return function(input) {
    if (input===undefined) {
      if (queue.length) return JSON.stringify({task:queue.shift()})
      const data=output
      output=undefined
      return data??""
    }
    const a=JSON.parse(input)
    if (a.reply) {
      const p=pending.get(a.reply)
      pending.delete(a.reply)
      if(a.error) p.reject(Error("fetch failed"))
      else p.resolve(a)
    } else {
      changed=undefined
      run(a).then(value=>{output=JSON.stringify({value,changed})}).catch(()=>{output='{"failed":true}'})
    }
  }
})
