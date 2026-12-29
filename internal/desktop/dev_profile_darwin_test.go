package desktop

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMacDevDoesNotTouchRelease(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(EnvPortKey, "")
	original := appDirName
	t.Cleanup(func() { appDirName = original })

	type profile struct {
		paths                Paths
		link, marker, binary string
	}
	create := func(name string, port int, version string) profile {
		t.Helper()
		appDirName = name
		paths, err := Resolve()
		if err != nil {
			t.Fatal(err)
		}
		if err := Ensure(paths); err != nil {
			t.Fatal(err)
		}
		cfg, err := loadConfig(paths.Config)
		if err != nil {
			t.Fatal(err)
		}
		if listen := SavedListen(cfg); listen.Host != "127.0.0.1" || listen.Port != port || cfg.AuthDir != paths.Auth {
			t.Fatalf("wrong %s profile: %s:%d", name, listen.Host, listen.Port)
		}
		binary := filepath.Join(t.TempDir(), "akproxy-cli")
		if err := os.WriteFile(binary, []byte("fixture"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := syncCLIInstall(home, binary, true, version); err != nil {
			t.Fatal(err)
		}
		return profile{paths, cliCommandPath(home), cliMarkerPath(home), binary}
	}
	release := create("akproxy", 8317, "1.0.3")
	dev := create("akproxy-dev", 18317, "dev")
	if release.paths.Root == dev.paths.Root || release.paths.Auth == dev.paths.Auth || release.marker == dev.marker {
		t.Fatal("development and release share storage")
	}
	for _, p := range []profile{release, dev} {
		if dest, err := os.Readlink(p.link); err != nil || dest != p.binary {
			t.Fatalf("wrong CLI link %q -> %q: %v", p.link, dest, err)
		}
		if data, err := os.ReadFile(p.marker); err != nil || string(data) != p.link+"\n" {
			t.Fatalf("wrong CLI marker %q: %v", p.marker, err)
		}
	}
	t.Setenv(EnvPortKey, "28317")
	cfg, err := loadConfig(dev.paths.Config)
	if err != nil {
		t.Fatal(err)
	}
	if SavedListen(cfg).Port != 28317 || cfg.Port != 18317 {
		t.Fatal("port override changed the saved setting")
	}
}
