package ci

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Exercise the real packager in a private workspace. Only icon generation is
// stubbed, so the test doesn't need the Wails CLI or a signing identity.
func TestMacAppIdentities(t *testing.T) {
	root := moduleRoot(t)
	dir := t.TempDir()
	for _, folder := range []string{"scripts", "build/bin", "build/darwin"} {
		if err := os.MkdirAll(filepath.Join(dir, folder), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"scripts/package-app.sh", "build/darwin/Info.plist"} {
		body, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), body, 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, dest := range []string{"wails3", "build/bin/akproxy", "build/bin/akproxy-cli"} {
		if err := exec.Command("cp", "/usr/bin/true", filepath.Join(dir, dest)).Run(); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "build/bin/iconfile.icns"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	for _, version := range []string{"1.0.3", "dev"} {
		if out, err := exec.Command("bash", filepath.Join(dir, "scripts/package-app.sh"), version).CombinedOutput(); err != nil {
			t.Fatalf("package %s: %v: %s", version, err, out)
		}
	}
	for name, id := range map[string]string{"akproxy": "com.wails.akproxy", "akproxy-dev": "com.wails.akproxy.dev"} {
		app := filepath.Join(dir, "build/bin", name+".app")
		if _, err := os.Stat(filepath.Join(app, "Contents/MacOS", name)); err != nil {
			t.Fatal(err)
		}
		plist := filepath.Join(app, "Contents/Info.plist")
		for key, want := range map[string]string{"CFBundleIdentifier": id, "CFBundleName": name, "CFBundleExecutable": name} {
			got, err := exec.Command("plutil", "-extract", key, "raw", plist).CombinedOutput()
			if err != nil || strings.TrimSpace(string(got)) != want {
				t.Fatalf("%s %s: want %q, got %q (%v)", name, key, want, got, err)
			}
		}
	}
}
