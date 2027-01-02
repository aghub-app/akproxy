package ci

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDesktopDraftAssets(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("draft runs on Linux")
	}
	for _, tag := range []string{"v1.0.5-rc.1", "v1.0.5"} {
		t.Run(tag, func(t *testing.T) {
			dir := t.TempDir()
			script := filepath.Join(moduleRoot(t), "scripts", "release-assets.sh")
			// Shadow gh so the actual draft command is exercised entirely offline.
			if err := os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > draft.args\n"), 0755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
			t.Setenv("GITHUB_REF_NAME", tag)
			packages := []string{
				"akproxy.dmg", "akproxy-darwin-universal.zip",
				"akproxy-windows-amd64-setup.exe", "akproxy-windows-amd64.zip",
				"akproxy-linux-amd64.deb", "akproxy-linux-amd64-full.tar.gz", "akproxy-linux-amd64.tar.gz",
			}
			run := func() error {
				cmd := exec.Command("bash", script, "--draft")
				cmd.Dir = dir
				out, err := cmd.CombinedOutput()
				t.Log(string(out))
				return err
			}
			var sums strings.Builder
			for _, name := range packages {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0644); err != nil {
					t.Fatal(err)
				}
				fmt.Fprintf(&sums, "%x  %s\n", sha256.Sum256([]byte(name)), name)
			}
			if err := run(); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
			if err != nil || string(got) != sums.String() {
				t.Fatalf("checksums = %s (%v)", got, err)
			}
			args, err := os.ReadFile(filepath.Join(dir, "draft.args"))
			want := []string{"release", "create", tag, "--verify-tag", "--draft"}
			if strings.Contains(tag, "-rc.") {
				want = append(want, "--prerelease")
			}
			want = append(want, "--title", tag, "--generate-notes")
			want = append(want, packages...)
			want = append(want, "SHA256SUMS")
			if err != nil || string(args) != strings.Join(want, "\n")+"\n" {
				t.Fatalf("draft args = %s (%v)", args, err)
			}
			if err := os.Remove(filepath.Join(dir, "draft.args")); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join(dir, packages[2])); err != nil {
				t.Fatal(err)
			}
			if run() == nil {
				t.Fatal("draft accepted a missing installer")
			}
			if _, err := os.Stat(filepath.Join(dir, "draft.args")); !os.IsNotExist(err) {
				t.Fatal("gh called with incomplete assets")
			}
		})
	}
}
