package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"akproxy/internal/desktop"
	"github.com/fsnotify/fsnotify"
)

func smokeCommand(t *testing.T, env []string, name string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), name, args...)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", name, err, out)
	}
	return strings.TrimSpace(string(out))
}

func smokeRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func smokeWrite(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func buildSmokeBundles(t *testing.T, root, base string, versions []string) map[string][]byte {
	t.Helper()
	for _, name := range []string{"scripts/package-app.sh", "build/appicon.png", "build/darwin/Info.plist", "engine/target/libakplugins.dylib"} {
		smokeWrite(t, filepath.Join(root, name), smokeRead(t, name))
	}
	// Use a separate bundle identifier so LaunchServices cannot address a
	// real installation, even if one is already running.
	smokeCommand(t, nil, "/usr/libexec/PlistBuddy", "-c", "Set :CFBundleIdentifier local.akproxy.smoke."+filepath.Base(filepath.Dir(root)), filepath.Join(root, "build/darwin/Info.plist"))
	main := string(smokeRead(t, "main.go"))
	if strings.Count(main, "scheduler.tick()") != 1 {
		t.Fatal("startup hook changed")
	}
	main = strings.Replace(main, "scheduler.tick()", "runSmoke(service)", 1)
	main = strings.Replace(main, "application.WebviewWindowOptions{", "application.WebviewWindowOptions{Hidden:true,", 1)
	smokeWrite(t, filepath.Join(root, "main.go"), []byte(main))
	overlay, err := json.Marshal(map[string]any{"Replace": map[string]string{
		"main.go": filepath.Join(root, "main.go"), "update_smoke.go": "testdata/update_smoke.go",
	}})
	if err != nil {
		t.Fatal(err)
	}
	overlayPath := filepath.Join(root, "overlay.json")
	smokeWrite(t, overlayPath, overlay)
	archives := map[string][]byte{}
	for i, v := range versions {
		t.Logf("building %s", v)
		bin := filepath.Join(root, "build/bin")
		env := []string{"CC=/usr/bin/clang", "CXX=/usr/bin/clang++", "MACOSX_DEPLOYMENT_TARGET=12.0",
			"CGO_CFLAGS=-mmacosx-version-min=12.0", "CGO_LDFLAGS=-mmacosx-version-min=12.0", "GITHUB_RUN_NUMBER=" + strconv.Itoa(i+1)}
		flags := fmt.Sprintf("-s -w -X main.version=%s -X main.updateAPIBase=%s -X 'main.smokeRoot=%s'", v, base, root)
		smokeCommand(t, env, "go", "build", "-mod=readonly", "-tags", "production", "-overlay", overlayPath, "-ldflags", flags, "-o", filepath.Join(bin, "akproxy"), ".")
		smokeCommand(t, env, "go", "build", "-mod=readonly", "-ldflags", "-X akproxy/internal/cli.Version="+v, "-o", filepath.Join(bin, "akproxy-cli"), "./cmd/akproxy")
		smokeCommand(t, env, "bash", filepath.Join(root, "scripts/package-app.sh"), v)
		app := filepath.Join(root, v+".app")
		zip := filepath.Join(root, v+".zip")
		bundle := filepath.Join(bin, "akproxy.app")
		if i == 0 {
			if err := os.Remove(filepath.Join(bundle, "Contents/Frameworks/libakplugins.dylib")); err != nil {
				t.Fatal(err)
			}
			smokeCommand(t, nil, "codesign", "--force", "--sign", "-", bundle)
		}
		smokeCommand(t, nil, "ditto", "-c", "-k", "--norsrc", "--keepParent", bundle, zip)
		if err := os.Rename(bundle, app); err != nil {
			t.Fatal(err)
		}
		archives[v] = smokeRead(t, zip)
	}
	return archives
}

type smokeLaunch struct {
	PID                                int
	Exe, Version, Ready, Result, Error string
	Running                            bool
}

// Opt-in: needs an active macOS login session for the real open -n relaunch.
func TestMacUpdateSmoke(t *testing.T) {
	if os.Getenv("AKPROXY_UPDATE_SMOKE") != "1" {
		t.Skip("set AKPROXY_UPDATE_SMOKE=1 for native .app swaps")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(root, ".app/") {
		t.Fatal("test installation cannot be nested inside another app")
	}
	var active atomic.Pointer[releaseFeed]
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		feed := active.Load()
		if feed == nil {
			http.NotFound(w, r)
			return
		}
		feed.ServeHTTP(w, r)
	}))
	defer server.Close()
	versions := []string{"0.0.1", "0.0.2-rc.1", "0.0.2-rc.2", "0.0.2"}
	archives := buildSmokeBundles(t, root, server.URL, versions)
	for i, tc := range []struct {
		from, to int
		channel  string
		upgrade  bool
	}{
		{0, 1, "stable", false}, {0, 1, "rc", true}, {1, 2, "stable", false}, {1, 2, "rc", true},
		{2, 3, "stable", true}, {2, 3, "rc", true}, {0, 3, "stable", true},
	} {
		from, to := versions[tc.from], versions[tc.to]
		t.Run(from+"_"+to+"_"+tc.channel, func(t *testing.T) {
			home := filepath.Join(root, fmt.Sprintf("case-%d", i))
			app := filepath.Join(home, "akproxy.app")
			exe := filepath.Join(app, "Contents/MacOS/akproxy")
			paths := desktop.Paths{Root: filepath.Join(home, "Library/Application Support/akproxy")}
			paths.Config = filepath.Join(paths.Root, "config.yaml")
			paths.Auth = filepath.Join(paths.Root, "auths")
			if err := desktop.Ensure(paths); err != nil {
				t.Fatal(err)
			}
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			port := listener.Addr().(*net.TCPAddr).Port
			listener.Close()
			config := bytes.Replace(smokeRead(t, paths.Config), []byte("port: 8317"), []byte(fmt.Sprintf("port: %d", port)), 1)
			config = bytes.Replace(config, []byte(`proxy-url: ""`), []byte(`proxy-url: "http://127.0.0.1:1"`), 1)
			smokeWrite(t, paths.Config, config)
			prefs := desktop.DefaultAppPrefs()
			prefs.UpdateChannel = tc.channel
			prefs.Language = "en"
			if err := desktop.WriteAppPrefs(paths.Root, prefs); err != nil {
				t.Fatal(err)
			}
			prefPath := filepath.Join(paths.Root, "app.json")
			saved := smokeRead(t, prefPath)
			feed := &releaseFeed{t: t, asset: updateTargets[0].asset, versions: []string{to, from}, archives: archives}
			active.Store(feed)
			smokeCommand(t, nil, "ditto", filepath.Join(root, from+".app"), app)
			env := []string{"HOME=" + home, "CFFIXED_USER_HOME=" + home, "TMPDIR=" + home}
			checkBundle := func(index int) {
				t.Helper()
				v := versions[index]
				plist := filepath.Join(app, "Contents/Info.plist")
				read := func(key string) string {
					return smokeCommand(t, env, "/usr/libexec/PlistBuddy", "-c", "Print :"+key, plist)
				}
				short, build := read("CFBundleShortVersionString"), read("CFBundleVersion")
				cli := smokeCommand(t, env, exe+"-cli", "--version")
				if short != strings.Split(v, "-")[0] || build != strconv.Itoa(index+1) || cli != v {
					t.Fatalf("expected %s, short=%s build=%s CLI=%s", v, short, build, cli)
				}
				smokeCommand(t, env, "codesign", "--verify", "--deep", "--strict", app)
				if index > 0 {
					smokeCommand(t, env, exe, "--check-plugin-engine")
				}
				t.Logf("plist=%s (%s) CLI=%s codesign OK", short, build, cli)
			}
			checkBundle(tc.from)
			watcher, err := fsnotify.NewWatcher()
			if err != nil {
				t.Fatal(err)
			}
			defer watcher.Close()
			if err := watcher.Add(home); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
			defer cancel()
			launch := func() string {
				t.Helper()
				cmd := exec.CommandContext(ctx, exe)
				cmd.Dir = home
				cmd.Env = append(os.Environ(), env...)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("launch app: %v\n%s", err, out)
				}
				return filepath.Join(home, fmt.Sprintf("launch-%d.json", cmd.Process.Pid))
			}
			initial := launch()
			readLaunch := func(path string) smokeLaunch {
				t.Helper()
				var got smokeLaunch
				if err := json.Unmarshal(smokeRead(t, path), &got); err != nil {
					t.Fatal(err)
				}
				if got.Exe != exe || got.Error != "" {
					t.Fatalf("unexpected installation or service failure: %+v", got)
				}
				t.Logf("PID=%d BuildInfo=%s running=%t ready=%q result=%s", got.PID, got.Version, got.Running, got.Ready, got.Result)
				return got
			}
			first := readLaunch(initial)
			if first.Version != from || !first.Running {
				t.Fatalf("normal startup: %+v", first)
			}
			if tc.upgrade {
				if first.Ready != to {
					t.Fatalf("not ready for %s, HTTP=%v", to, feed.trace())
				}
				var second smokeLaunch
				for second.PID == 0 {
					files, err := filepath.Glob(filepath.Join(home, "launch-*.json"))
					if err != nil {
						t.Fatal(err)
					}
					for _, path := range files {
						if path != initial {
							second = readLaunch(path)
						}
					}
					if second.PID != 0 {
						break
					}
					select {
					case <-watcher.Events:
					case err := <-watcher.Errors:
						t.Fatal(err)
					case <-ctx.Done():
						log, _ := os.ReadFile(filepath.Join(home, fmt.Sprintf("wails-update-%d.log", first.PID)))
						t.Fatalf("no relaunch: %s", log)
					}
				}
				if second.Version != to || second.PID == first.PID || second.Ready != "" || second.Result != "已是最新版本" {
					t.Fatalf("bad relaunch: %+v", second)
				}
				if second.Running {
					t.Error("proxy restarted after update")
				}
				checkBundle(tc.to)
				third := readLaunch(launch())
				if third.Version != to || !third.Running || third.Ready != "" {
					t.Fatalf("subsequent normal startup: %+v", third)
				}
			} else {
				if first.Ready != "" || first.Result != "已是最新版本" || len(feed.trace()) != 1 {
					t.Fatalf("did not ignore RC: %+v %v", first, feed.trace())
				}
				checkBundle(tc.from)
			}
			if !bytes.Equal(saved, smokeRead(t, prefPath)) || !bytes.Equal(config, smokeRead(t, paths.Config)) {
				t.Fatal("user files changed")
			}
			t.Logf("unchanged config.yaml and app.json, GET %v", feed.trace())
		})
	}
}
