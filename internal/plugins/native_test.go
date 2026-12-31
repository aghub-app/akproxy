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
	f := files{"test.js": `await new Promise(r=>setTimeout(r,1)); export function onRequest(x){return {x,fs:typeof require,env:typeof process.env.AK_TEST_SECRET,raw:typeof __fetch}}`}
	src, err := f.bundle("test.js")
	if err != nil {
		t.Fatal(err)
	}
	s, err := start(ctx, src, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	var hooks []string
	if err = s.call(ctx, object{"op": "init", "gateway": true}, &hooks); err != nil {
		t.Fatal(err)
	}
	var got struct{ Data struct{ Env, Raw string } }
	if err = s.call(ctx, object{"op": "hook", "hook": "onRequest", "data": object{}}, &got); err != nil || got.Data.Env != "undefined" || got.Data.Raw != "undefined" {
		t.Fatal(err, got)
	}
}
func TestInterrupt(t *testing.T) {
	needEngine(t)
	s, err := start(t.Context(), "for(;;){}", nil, nil)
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
func TestPackageBoundary(t *testing.T) {
	needEngine(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	f := files{"index.js": `import {readFileSync} from 'node:fs'
 export async function onRequest(){
 let denied=0
 try{readFileSync("/etc/passwd")}catch{denied++}
 try{await fetch("https://127.0.0.1/private")}catch{denied++}
 try{await import("file:///etc/passwd")}catch{denied++}
 return {denied}
 }`}
	script, err := f.bundle("index.js")
	check(t, err)
	s, err := start(ctx, script, nil, nil)
	check(t, err)
	defer s.close()
	check(t, s.call(ctx, object{"op": "init", "gateway": true}, nil))
	var got struct{ Data struct{ Denied int } }
	check(t, s.call(ctx, object{"op": "hook", "hook": "onRequest"}, &got))
	if got.Data.Denied != 3 {
		t.Fatal("unexpected host access", got)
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
