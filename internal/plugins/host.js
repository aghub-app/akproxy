// Run the package in the standard Xmas realm. Route HTTP fetch through
// the application's transport, with streaming driven by consumer reads.
(load => {
  let output, next = 0, provider, credential, changed, login, reader
  const failures = new WeakMap()
  const queue = [], pending = new Map(), providers = new Map()
  const nativeFetch = globalThis.fetch
  const ask = task => new Promise((resolve, reject) => {
    const id = ++next
    pending.set(id, {resolve, reject})
    queue.push({id, ...task})
  })
  globalThis.fetch = async (input, init) => {
    if (!/^https?:/i.test(input?.url ?? String(input))) return nativeFetch(input, init)
    const r = new Request(input, init)
    if (r.signal?.aborted) throw Error()
    const reply = await ask({op:"fetch", url:r.url, method:r.method,
      redirect:init?.redirect ?? input?.redirect ?? r.redirect ?? "follow",
      headers:Object.fromEntries(r.headers), body:Buffer.from(await r.arrayBuffer()).toString("base64")})
    const body = reply.empty ? null : reply.data !== undefined ?
      new Uint8Array(Buffer.from(reply.data, "base64")) : new ReadableStream({
      async pull(c) {
        const chunk = await ask({op:"read", stream:reply.stream})
        if (chunk.done) c.close()
        else c.enqueue(new Uint8Array(Buffer.from(chunk.data, "base64")))
      },
      cancel() { return ask({op:"close",stream:reply.stream}) }
    }, {highWaterMark:0})
    const response = new Response(body, {status:reply.status,headers:reply.headers})
    Object.defineProperties(response,{url:{value:reply.url},redirected:{value:reply.url!==r.url}})
    return response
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
      npm:p.config.npm,
      maxConcurrency:Number.isInteger(p.auth.maxConcurrency)&&p.auth.maxConcurrency>0?Math.min(p.auth.maxConcurrency,1000):0,
      staticAPIs:Object.fromEntries(Object.entries(p.config.models??{}).map(([key,m])=>[key,{id:m?.id,npm:m?.provider?.npm}])),
      models:Object.keys(p.config.models ?? {}),methods:(p.auth.methods??[]).map(({type,label,prompts,authorize,keyless,ask})=>({
        type,label,prompts,
        dynamic:typeof ask==="function" || prompts?.some(q=>q.when||typeof q.condition==="function")===true,
        // Legacy API methods can collect the credential in their own prompts.
        // Without authorize, inputs are metadata and the host still needs a key.
        keyless:type==="api" && typeof authorize==="function" &&
          (keyless === true || prompts?.some(q=>q?.type==="password") === true)
      })),
      refreshLead:Number.isFinite(p.auth.refreshLead)&&p.auth.refreshLead>=0?Math.min(86400000,Math.floor(p.auth.refreshLead)):300000,
      usage:typeof p.auth.usage==="function", refresh:typeof p.auth.refresh==="function"}))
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
  // Evaluate in declaration order, so an answer from a hidden branch
  // cannot affect a later question or the authorization request.
  async function questions(method, values, submit) {
    const fields=[], inputs=Object.create(null)
    function invalid() {
      const error=Error("invalid sign-in answer")
      failures.set(error,"plugin_bad_input")
      throw error
    }
    const ask=typeof method.ask==="function"
    for (let i=0; ; i++) {
      const q=ask ? await method.ask(inputs) : method.prompts?.[i]
      if (!q) break
      if (!ask && q.when) {
        const v=inputs[q.when.key]
        if (v===undefined || ((q.when.op==="eq") !== (v===q.when.value))) continue
      }
      if (!ask && typeof q.condition==="function" && !q.condition(inputs)) continue
      if (ask && Object.hasOwn(inputs,q.key)) invalid()
      fields.push(q)
      const v=values?.[q.key] ?? (q.type==="select"?q.options?.[0]?.value:undefined)
      if (submit && ((q.required && !v) || (typeof q.validate==="function" && await q.validate(v??"")))) invalid()
      if (v!==undefined) inputs[q.key]=v
      else if (ask) break
    }
    return {fields,inputs}
  }
  async function run(a) {
    if (a.op==="init") return initialize(a)
    const {id,auth,config,hook:ph}=provider
    const info={...config,id,name:config.name??id,options:config.options??{},models:config.models??{}}
    const signal=new AbortController().signal
    switch(a.op) {
      case "fields": return (await questions(auth.methods[a.method],a.inputs,false)).fields
      case "login": {
        const m=auth.methods[a.method]
        if (m.prompts?.length || m.ask) a.inputs=(await questions(m,a.inputs,true)).inputs
        const r=m.type==="api" && !m.authorize ? {type:"success"} :
          await m.authorize(m.type==="oauth"&&!m.prompts?.length&&!m.ask?undefined:a.inputs??{},{signal})
        if (r.callback) {
          login=async code=>finishLogin(await r.callback(code,{signal}),m,a.inputs,a.key)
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
        const modelID=a.info.modelKey
        const model=Object.hasOwn(resolved.models,modelID) ? resolved.models[modelID] : modelInfo(info,modelID)
        const {id:wireID,url}=model.api
        const o=await auth.loader?.(getAuth,resolved)??{}
        const base=o.baseURL || url || ({
          "@ai-sdk/anthropic":"https://api.anthropic.com/v1",
          "@ai-sdk/openai":"https://api.openai.com/v1",
          "@ai-sdk/google":"https://generativelanguage.googleapis.com/v1beta",
          "@ai-sdk/github-copilot":"https://api.githubcopilot.com",
          "@ai-sdk/xai":"https://api.x.ai/v1","@ai-sdk/mistral":"https://api.mistral.ai/v1",
          "@ai-sdk/groq":"https://api.groq.com/openai/v1","@ai-sdk/deepseek":"https://api.deepseek.com/v1"
        })[model.api.npm]
        if (!base) throw Error()
        const headers=new Headers({...info.options.headers,...o.headers,"content-type":"application/json"})
        const key=o.apiKey??credential?.key
        let path="/chat/completions", authHeader="authorization"
        if(a.protocol==="messages"){
          path="/messages"
          authHeader="x-api-key"
          if(!headers.has("anthropic-version")) headers.set("anthropic-version","2023-06-01")
        } else if(a.protocol==="responses") path="/responses"
        else if(a.protocol==="gemini"){
          path="/models/"+encodeURIComponent(wireID)+(a.stream?":streamGenerateContent?alt=sse":":generateContent")
          authHeader="x-goog-api-key"
        }
        if(key&&!headers.has(authHeader)) headers.set(authHeader,authHeader==="authorization"?"Bearer "+key:key)
        await chatHeaders(a,resolved,model,o,headers)
        const r=await (o.fetch??fetch)(base.replace(/\/+$/,"")+path,
          {method:"POST",headers,body:a.body,signal})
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
      if(a.error) {
        const err = Error("fetch failed")
        failures.set(err,a.error)
        p.reject(err)
      }
      else p.resolve(a)
    } else {
      changed=undefined
      run(a).then(value=>{output=JSON.stringify({value,changed})}).catch(err=>{output=JSON.stringify({failed:failures.get(err)??"plugin_failed"})})
    }
  }
})
