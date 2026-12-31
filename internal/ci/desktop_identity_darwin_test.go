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
	// A developer's thin library must never satisfy a release build.
	dev := filepath.Join(dir, "engine/target/release/libakplugins.dylib")
	lib := filepath.Join(dir, "engine/target/libakplugins.dylib")
	if err := os.MkdirAll(filepath.Dir(dev), 0755); err != nil {
		t.Fatal(err)
	}
	compile := func(out string, archs ...string) {
		args := []string{"-dynamiclib", "-mmacosx-version-min=12.0", "-o", out, "-x", "c", "/dev/null"}
		for _, arch := range archs {
			args = append(args, "-arch", arch)
		}
		if out, err := exec.Command("/usr/bin/clang", args...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	compile(dev)
	for _, bad := range []string{"missing", "thin"} {
		if bad == "thin" {
			compile(lib)
		}
		if err := exec.Command("bash", filepath.Join(dir, "scripts/package-app.sh"), "1.0.3").Run(); err == nil {
			t.Fatalf("accepted %s release engine", bad)
		}
	}
	compile(lib, "arm64", "x86_64")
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
		engine := filepath.Join(app, "Contents/Frameworks/libakplugins.dylib")
		if err := exec.Command("codesign", "--verify", "--strict", engine).Run(); err != nil {
			t.Fatal(err)
		}
		if name == "akproxy" {
			if out, err := exec.Command("lipo", "-archs", engine).Output(); err != nil || len(strings.Fields(string(out))) != 2 {
				t.Fatalf("expected universal engine, got %s (%v)", out, err)
			}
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
