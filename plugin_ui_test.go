//go:build !server

package main

import (
	"akproxy/internal/desktop"
	"akproxy/internal/plugins"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostManagementIPC(t *testing.T) {
	t.Setenv("AKPROXY_HOST", "127.0.0.1")
	t.Setenv("AKPROXY_PUBLIC_URL", "")
	checkHostManagementIPC(t, func() (*desktop.Runtime, error) { return desktop.NewRuntime(nil) })
}

func TestPluginUIAuthorization(t *testing.T) {
	lib := os.Getenv("AK_TEST_ENGINE")
	if lib == "" {
		t.Skip("set AK_TEST_ENGINE to exercise the native sign-in bridge")
	}
	// The zero runtime stores plugins relative to this test's private directory.
	root := t.TempDir()
	t.Chdir(root)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(lib)
	must(err)
	target, err := plugins.EnginePath()
	must(err)
	if _, err = os.Stat(target); os.IsNotExist(err) {
		file, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
		must(err)
		t.Cleanup(func() { os.Remove(target) })
		_, err = file.Write(b)
		must(err)
		must(file.Close())
	}
	app := &App{ctx: t.Context(), desktop: &desktop.Runtime{}}
	svc, err := app.desktop.Plugins()
	must(err)
	path := filepath.Join(root, "demo")
	must(os.Mkdir(path, 0700))
	must(os.WriteFile(filepath.Join(path, "package.json"), []byte(`{"name":"demo","version":"1.0.0","main":"plugin.js"}`), 0600))
	must(os.WriteFile(filepath.Join(path, "plugin.js"), []byte(`
 export default {server:async()=>({
 config(c){c.provider.sample={name:"Sample",models:{a:{}},api:"https://example.org"}},
 provider:{models:async()=>({b:{}})},
 auth:{provider:"sample",methods:[
 {type:"oauth",authorize:async()=>({url:"https://example.org/auth",method:"code",callback:async(code)=>({type:"success",access:code})})},
 {type:"oauth",authorize:async()=>({url:"file:///bad",method:"code",callback:async()=>({type:"success",access:"no"})})}],
 usage:async()=>({plan:"Demo",windows:[{name:"monthly",used:21},{name:"wallet",balance:3.5,unit:"USD"},{name:"over",used:125.5},{name:"empty"}]})}
 })}`), 0600))
	must(svc.InstallLocal(t.Context(), path, plugins.Grant{Trusted: true}))
	start := func(id string, index int) (plugins.Authorization, error) {
		return app.BeginPluginLogin(id, "demo", "sample", index, "", nil)
	}
	if _, err := start("unsafe", 1); err == nil {
		t.Fatal("accepted file URL")
	}
	if _, err := app.BeginPluginLogin("other", "wrong-package", "sample", 0, "", nil); err == nil {
		t.Fatal("accepted provider for different package")
	}
	_, err = start("old", 0)
	must(err)
	next, err := start("new", 0)
	must(err)
	if next.URL != "https://example.org/auth" {
		t.Fatal("callback lost")
	}
	app.CancelPluginLogin("old")
	if app.CompletePluginLogin("old", "stale") == nil {
		t.Fatal("stale callback")
	}
	must(app.CompletePluginLogin("new", "fake-credential-do-not-display"))
	if app.CompletePluginLogin("new", "duplicate") == nil {
		t.Fatal("callback reused")
	}
	models, err := app.DiscoverPluginModels("demo", "sample")
	must(err)
	if len(models) != 1 || models[0] != "b" {
		t.Fatal(models)
	}
	usage, err := app.PluginAccountUsage("demo", "sample")
	must(err)
	if len(usage.Windows) != 3 || usage.Windows[0].Used != 21 || usage.Windows[0].DisplayOnly ||
		!usage.Windows[1].DisplayOnly || usage.Windows[1].Display != "3.5 USD" || usage.Windows[2].Used != 125.5 {
		t.Fatal(usage)
	}
	items, err := app.PluginDirectory(false)
	must(err)
	wire, err := json.Marshal(items)
	must(err)
	if strings.Contains(string(wire), "fake-credential") || items[0].Services[0].Account == "" {
		t.Fatal("account projection")
	}
	_, err = start("closed", 0)
	must(err)
	app.CancelPluginLogin("closed")
	if app.CompletePluginLogin("closed", "late") == nil {
		t.Fatal("cancelled login succeeded")
	}
	must(app.EnablePlugin("demo", false))
	if _, err := app.PluginAccountUsage("demo", "sample"); err == nil {
		t.Fatal("disabled usage")
	}
	must(app.RemovePlugin("demo"))
	must(app.ForgetPluginAccount("demo", "sample"))
	items, err = app.PluginDirectory(false)
	must(err)
	if len(items) != 0 {
		t.Fatal(items)
	}
}
