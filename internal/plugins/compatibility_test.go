package plugins

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGatewayPoolAndRequestScope(t *testing.T) {
	needEngine(t)
	ctx := t.Context()
	s, err := New(ctx, t.TempDir(), nil, nil)
	check(t, err)
	f := files{"package.json": `{"name":"local","magpie":{"middleware":"run.mjs"}}`,
		"inner.js": `export const value = 42`,
		"run.mjs": `import {value} from "./inner.js"
 let calls=0
 export function onRequest(b,c){
  if (typeof globalThis.process !== "undefined" || typeof globalThis.fetch !== "undefined"
      || typeof globalThis.require !== "undefined" || typeof console.log !== "function") throw Error()
  if(c.state.id) throw Error()
  c.state.id=c.id
  return {value,calls:++calls}
 }
 export function onEvent(e,c){return {id:c.state.id}}`}
	check(t, s.install(ctx, f, "npm", Grant{Trusted: true}, false, nil, true))
	snap := s.Snapshot()
	a := snap.Begin(object{"id": "a"})
	b := snap.Begin(object{"id": "b"})
	defer a.Close()
	defer b.Close()
	for _, run := range []*Run{a, b} {
		if got := string(run.Request(ctx, []byte("{}")).Data); got != `{"value":42,"calls":1}` {
			t.Fatal(got)
		}
	}
	if got := string(a.Event(ctx, []byte("{}"), "", 200).Data); got != `{"id":"a"}` {
		t.Fatal(got)
	}
	a.Close()
	next := snap.Begin(object{"id": "next"})
	defer next.Close()
	if got := string(next.Request(ctx, []byte("{}")).Data); got != `{"value":42,"calls":2}` {
		t.Fatal(got)
	}
	if got := string(b.Event(ctx, []byte("{}"), "", 200).Data); got != `{"id":"b"}` {
		t.Fatal(got)
	}
	if got := string(next.Event(ctx, []byte("{}"), "", 200).Data); got != `{"id":"next"}` {
		t.Fatal(got)
	}
	if _, err := (files{"entry.mjs": `import {readFile} from "node:fs";export function onRequest(){return readFile()}`}).bundleGateway("entry.mjs"); err == nil {
		t.Fatal("gateway resolved a provider module")
	}
}

func TestProviderNetworkMigration(t *testing.T) {
	needEngine(t)
	ctx := t.Context()
	dir := t.TempDir()
	calls := 0
	client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "api.example.org:8443" || r.Method != "POST" || r.Header.Get("X-Api-Key") != "dummy" {
			t.Fatalf("unexpected redirect or credential handling: %s %s", r.Method, r.URL)
		}
		data, err := io.ReadAll(r.Body)
		check(t, err)
		r.Body.Close()
		if !bytes.Equal(data, []byte{0, 128, 255, 65}) {
			t.Fatalf("changed binary payload %x", data)
		}
		location := "/final"
		if r.URL.Path == "/final" {
			location = "https://other.example.org"
		}
		return &http.Response{Request: r, StatusCode: 307, Header: http.Header{"Location": {location}}, Body: http.NoBody}, nil
	})}
	s, err := New(ctx, dir, client, nil)
	check(t, err)
	f := files{"package.json": `{"name":"demo","version":"1.0.0","main":"index.js"}`,
		"index.js": `export default async()=>({auth:{provider:"demo", methods:[{type:"api",keyless:true,authorize:async()=>{
			const url="https://"+["api","example","org"].join(".")+":8443/start"
			const r=await fetch(url,{method:"POST",body:new Uint8Array([0,128,255,65]),headers:{"x-api-key":"dummy"}})
			return r.status===307 && r.url.endsWith("/final")? {type:"success",key:"dummy"} : {type:"failed"}
		}}]}})`}
	check(t, s.install(ctx, f, "npm", Grant{Trusted: true}, false, nil, true))
	login := func() error {
		_, _, err := requireProvider(t, s, "demo").Login(ctx, 0, "", nil)
		return err
	}
	// Load an existing installation with a stale host list, without saving or reinstalling.
	statePath := filepath.Join(dir, "state.json")
	raw, err := os.ReadFile(statePath)
	check(t, err)
	raw = bytes.Replace(raw, []byte(`"Source":"npm"`), []byte(`"Source":"npm","Hosts":["old.example.org"],"ProviderNetwork":false`), 1)
	if !bytes.Contains(raw, []byte("old.example.org")) {
		t.Fatal("missing legacy fixture")
	}
	check(t, os.WriteFile(statePath, raw, 0600))
	s, err = New(ctx, dir, client, nil)
	check(t, err)
	check(t, login())
	if calls != 2 {
		t.Fatalf("expected two same-origin requests, got %d", calls)
	}
}

func TestProviderPromptContract(t *testing.T) {
	needEngine(t)
	ctx := t.Context()
	s, err := New(ctx, t.TempDir(), nil, nil)
	check(t, err)
	f := files{"package.json": `{"name":"demo","version":"1.0.0","main":"index.js","magpie":{"maxConcurrency":4}}`,
		"index.js": `export default async()=>({auth:{provider:"demo",maxConcurrency:1,methods:[
			{type:"api",prompts:[{key:"account",type:"text"}],authorize:async()=>({type:"success"})},
			{type:"api",prompts:[
				{key:"site",type:"select",options:[{value:"public"},{value:"private"}]},
				{key:"token",type:"password",when:{key:"site",op:"eq",value:"private"},validate:v=>v==="ok"?undefined:"invalid"},
				{key:"extra",type:"text",condition:i=>!!i.token}
			],authorize:async i=>i.site==="public" && ("token" in i||"extra" in i)?{type:"failed"}:{type:"success",key:"dummy"}},
			{type:"api",keyless:true,ask:i=>i.tenant===undefined?{type:"input",key:"tenant"}:null,authorize:async i=>({type:"success",key:i.tenant})}
		]}})`}
	check(t, s.install(ctx, f, "npm", Grant{Trusted: true}, false, nil, true))
	p := requireProvider(t, s, "demo")
	if p.Methods[0].Keyless || !p.Methods[1].Keyless || !p.Methods[1].Dynamic || !p.Methods[2].Keyless || !p.Methods[2].Dynamic {
		t.Fatal("unexpected key/conditional field contract")
	}
	if cap(p.slots) != 1 {
		t.Fatal("provider concurrency should override package default")
	}
	p.slots <- struct{}{}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := p.Execute(canceled, []byte("{}")); !errors.Is(err, context.Canceled) {
		t.Fatalf("queued request ignored cancellation: %v", err)
	}
	<-p.slots
	fields, err := p.LoginFields(ctx, 1, map[string]string{"site": "public", "token": "stale"})
	check(t, err)
	if strings.Contains(fields, "token") || strings.Contains(fields, "extra") || !strings.Contains(fields, "site") {
		t.Fatalf("hidden answers altered form: %s", fields)
	}
	fields, err = p.LoginFields(ctx, 1, map[string]string{"site": "private", "token": "test"})
	check(t, err)
	if !strings.Contains(fields, "token") || !strings.Contains(fields, "extra") {
		t.Fatalf("missing visible fields: %s", fields)
	}
	fields, err = p.LoginFields(ctx, 2, nil)
	check(t, err)
	if !strings.Contains(fields, "tenant") {
		t.Fatalf("missing ask field: %s", fields)
	}
	if _, _, err := p.Login(ctx, 1, "", map[string]string{"site": "private", "token": "bad"}); !errors.Is(err, BadInput) {
		t.Fatalf("validate ignored: %v", err)
	}
	_, _, err = p.Login(ctx, 1, "", map[string]string{"site": "public", "token": "stale", "extra": "stale"})
	check(t, err)
}

func TestPreserveGatewayIntegerIDs(t *testing.T) {
	before := []byte(`{"a":[9007199254740993,9007199254740992,-9007199254740993],"edit":9007199254740993,"str":"9007199254740993"}`)
	after := []byte(`{"a":[9007199254740992,9007199254740992,-9007199254740992],"edit":5,"str":"9007199254740992"}`)
	want := `{"a":[9007199254740993,9007199254740992,-9007199254740993],"edit":5,"str":"9007199254740992"}`
	if got := string(restoreIntegers(before, after)); got != want {
		t.Fatal(got)
	}
}
