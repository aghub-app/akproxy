package desktop

import (
	"crypto/rand"
	"testing"

	"golang.org/x/sys/windows/registry"
)

func TestWindowsStaticProxy(t *testing.T) {
	// Never modify the user's Internet Settings.
	path := `Software\akproxy-test-` + rand.Text()
	key, exists, err := registry.CreateKey(registry.CURRENT_USER, path, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer key.Close()
	if exists {
		t.Fatal("temporary registry key already exists")
	}
	t.Cleanup(func() {
		if err := registry.DeleteKey(registry.CURRENT_USER, path); err != nil {
			t.Error(err)
		}
	})
	check := func(want staticProxy) {
		t.Helper()
		if got := proxyFromRegistry(key); got != want {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	}
	set := func(name, value string) {
		t.Helper()
		if err := key.SetStringValue(name, value); err != nil {
			t.Fatal(err)
		}
	}
	set("AutoConfigURL", "https://pac.test/example.pac")
	check(staticProxy{})
	if err := key.SetDWordValue("ProxyEnable", 1); err != nil {
		t.Fatal(err)
	}
	check(staticProxy{})
	set("ProxyServer", "localhost:8080")
	check(staticProxy{HTTP: "http://localhost:8080", HTTPS: "http://localhost:8080"})
	set("ProxyServer", "http=plain.test:80; https=secure.test:8080; socks=[::1]:1080;ftp=unused;bad;")
	set("ProxyOverride", "*.internal.test;10.0.0.0/8")
	check(staticProxy{HTTP: "http://plain.test:80", HTTPS: "http://secure.test:8080", SOCKS: "socks5://[::1]:1080", NoProxy: "*.internal.test;10.0.0.0/8"})
	if err := key.SetDWordValue("ProxyEnable", 0); err != nil {
		t.Fatal(err)
	}
	check(staticProxy{})
}
