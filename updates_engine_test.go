//go:build bundledengine && !server

package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"akproxy/engine"
	"ekesti.dev/scarf"
)

// Run actual Wails 3.2.0 helper swaps in a private installation. The provider
// and updates.go are unchanged since v1.0.4. Never restart the test binary.
func TestEngineUpgrade(t *testing.T) {
	target := updateTargets[3]
	if runtime.GOOS == "windows" {
		target = updateTargets[2]
	}
	dir := t.TempDir()
	cache := filepath.Join(dir, "cache")
	exe := filepath.Join(dir, target.entry)
	cli := filepath.Join(dir, "akproxy-cli"+filepath.Ext(exe))
	other := filepath.Join(dir, "unrelated")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{cli, other} {
		check(os.WriteFile(p, []byte("keep"), 0600))
	}
	const old, rc, stable = "1.0.4", "1.0.5-rc.1", "1.0.5"
	build := func(version, path string) {
		t.Helper()
		args := []string{"build", "-ldflags", "-s -w -X main.version=" + version, "-o", path}
		if version != old {
			args = append(args, "-tags", "bundledengine")
		}
		args = append(args, "testdata/engine_upgrade.go")
		if version == rc {
			args = append(args, "testdata/engine_variant.go")
		}
		if out, err := exec.CommandContext(t.Context(), "go", args...).CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v %s", version, err, out)
		}
	}
	build(old, exe)
	run := func(path, arg string) *exec.Cmd {
		cmd := exec.CommandContext(t.Context(), path, arg)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "LOCALAPPDATA="+cache, "XDG_CACHE_HOME="+cache, "TEMP="+dir, "TMP="+dir, "TMPDIR="+dir, "SCARF_AKPLUGINS_LIB=missing")
		return cmd
	}
	for _, v := range []string{rc, stable} {
		next := filepath.Join(dir, "next"+filepath.Ext(exe))
		build(v, next)
		data, err := os.ReadFile(next)
		check(err)
		feed := &releaseFeed{t: t, asset: target.asset, versions: []string{v}, archives: map[string][]byte{v: makeArchive(t, target, string(data))}}
		server := httptest.NewServer(feed)
		if v == stable {
			feed.setFault("bad-sha")
			if out, err := run(exe, server.URL).CombinedOutput(); err == nil || !bytes.Contains(out, []byte("digest mismatch")) {
				t.Fatalf("corrupt update was not rejected: %v %s", err, out)
			}
			feed.setFault("")
		}
		out, err := run(exe, server.URL).CombinedOutput()
		server.Close()
		if err != nil {
			t.Fatalf("upgrade to %s: %v %s", v, err, out)
		}
		image := engine.Image
		if v == rc {
			image = append(bytes.Clone(image), 0)
		}
		want := filepath.Join(cache, "akproxy-engines", fmt.Sprintf("%x", sha256.Sum256(image)), scarf.PlatformLibFilename("akplugins"))
		deadline := time.Now().Add(45 * time.Second)
		for {
			report, _ := os.ReadFile(filepath.Join(dir, v))
			if string(report) == want {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("no successful %s relaunch, got %q, want %q", v, report, want)
			}
			time.Sleep(100 * time.Millisecond)
		}
		got, err := os.ReadFile(want)
		check(err)
		if !bytes.Equal(got, image) {
			t.Fatal("installed engine differs from release")
		}
		t.Logf("%s helper relaunched and ran JS from %s", v, filepath.Base(filepath.Dir(want)))
		if v == rc {
			// Keep this image mapped independently throughout the second upgrade.
			holder := filepath.Join(dir, "holder"+filepath.Ext(exe))
			check(os.Rename(next, holder))
			cmd := run(holder, "hold")
			in, err := cmd.StdinPipe()
			check(err)
			stdout, err := cmd.StdoutPipe()
			check(err)
			check(cmd.Start())
			defer func() {
				in.Close()
				if err := cmd.Wait(); err != nil {
					t.Error(err)
				}
			}()
			line, err := bufio.NewReader(stdout).ReadString('\n')
			check(err)
			if strings.TrimSpace(line) != want {
				t.Fatal("wrong held engine")
			}
		}
	}
	for _, p := range []string{cli, other} {
		data, err := os.ReadFile(p)
		check(err)
		if string(data) != "keep" {
			t.Fatalf("changed %s", p)
		}
	}
}
