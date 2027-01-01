package plugins

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"akproxy/internal/plugins/bridge"
	"ekesti.dev/scarf"
)

func TestMain(m *testing.M) {
	if path := os.Getenv("AK_TEST_ENGINE"); path != "" {
		enginePath = func() (string, error) { return path, nil }
	}
	os.Exit(m.Run())
}
func needEngine(t *testing.T) {
	t.Helper()
	if os.Getenv("AK_TEST_ENGINE") == "" {
		t.Skip("set AK_TEST_ENGINE to the built Scarf library")
	}
}
func TestVM(t *testing.T) {
	needEngine(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	t.Setenv("AK_TEST_SECRET", "fake-secret")
	f := files{"test.js": `await new Promise(r=>setTimeout(r,1)); export default async()=>({auth:{provider:"sample",usage:()=>({env:process.env.AK_TEST_SECRET})}})`}
	root, err := f.materialize(t.TempDir())
	check(t, err)
	src, err := f.module(root, "test.js")
	if err != nil {
		t.Fatal(err)
	}
	s, err := start(ctx, src, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	check(t, s.call(ctx, object{"op": "init", "provider": "sample"}, nil))
	var got struct{ Env string }
	if err = s.call(ctx, object{"op": "usage"}, &got); err != nil || got.Env != "fake-secret" {
		t.Fatal(err, got)
	}
}
func TestInterrupt(t *testing.T) {
	needEngine(t)
	s, err := start(t.Context(), "for(;;){}", nil)
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if err = s.call(ctx, object{"op": "init"}, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("interrupt: %v", err)
	}
}
func TestNativePackageModules(t *testing.T) {
	needEngine(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	file := filepath.Join(t.TempDir(), "sample")
	check(t, os.WriteFile(file, []byte("fixture"), 0600))
	t.Setenv("AK_TEST_FIXTURE", file)
	f := files{"data.txt": "YXNzZXQ=", "inner.mjs": `export const value = "inner"`, "index.mjs": `import {readFileSync} from 'node:fs'
 import {readFile} from 'node:fs/promises'
 import {createServer} from 'node:http'
 import {execFile} from 'node:child_process'
 import {value} from './inner.mjs'
 export default async()=>({auth:{provider:"sample",usage:async()=>{
 const asset=readFileSync(new URL("./data.txt",import.meta.url),"utf8")
 const external=await readFile(process.env.AK_TEST_FIXTURE,"utf8")
 return {asset,external,value,http:typeof createServer,child:typeof execFile}
 }}})`}
	root, err := f.materialize(filepath.Join(t.TempDir(), "Application Support"))
	check(t, err)
	script, err := f.module(root, "index.mjs")
	check(t, err)
	s, err := start(ctx, script, nil)
	check(t, err)
	defer s.close()
	check(t, s.call(ctx, object{"op": "init", "provider": "sample"}, nil))
	var got struct{ Asset, External, Value, HTTP, Child string }
	check(t, s.call(ctx, object{"op": "usage"}, &got))
	if got.Asset != "asset" || got.External != "fixture" || got.Value != "inner" || got.HTTP != "function" || got.Child != "function" {
		t.Fatal(got)
	}
}

func TestEngineBindingErrors(t *testing.T) {
	path := filepath.Join(t.TempDir(), scarf.PlatformLibFilename("akplugins"))
	if _, err := bind(path); err != Missing {
		t.Fatalf("absent library: got %v, want %v", err, Missing)
	}
	check(t, os.WriteFile(path, []byte("not a shared library"), 0600))
	if _, err := bind(path); err != ABI {
		t.Fatalf("incompatible library: got %v, want %v", err, ABI)
	}
}

func TestWrongABI(t *testing.T) {
	needEngine(t)
	if _, err := engine(); err != nil {
		t.Fatal(err)
	}
	// Reuse exactly the already resident image, asking for a different contract.
	path, err := enginePath()
	check(t, err)
	l, err := scarf.Open(scarf.LoadOptions{Path: path}, bridge.DefaultModuleName, bridge.ExpectedProtocolVersion, bridge.ExpectedSchemaHash^1)
	if err == nil {
		l.Close()
		t.Fatal("schema mismatch accepted")
	}
}
