package desktop

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestMergeAndDropPathDir(t *testing.T) {
	dir := filepath.Join(string(os.PathSeparator), "Users", "me", ".local", "bin")
	merged, changed := MergePathDir("/usr/bin", dir)
	if !changed || !strings.HasPrefix(merged, dir) {
		t.Fatalf("merge = %q %v", merged, changed)
	}
	again, changed := MergePathDir(merged, dir)
	if changed || again != merged {
		t.Fatalf("second merge = %q %v", again, changed)
	}
	dropped, changed := DropPathDir(merged, dir)
	if !changed || dropped != "/usr/bin" {
		t.Fatalf("drop = %q %v", dropped, changed)
	}
}

func TestCLIPathsHonorAppName(t *testing.T) {
	orig := appDirName
	t.Cleanup(func() { appDirName = orig })

	home := t.TempDir()
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}

	appDirName = "akproxy"
	if got, want := cliCommandPath(home), filepath.Join(home, ".local", "bin", "akproxy"+ext); got != want {
		t.Fatalf("cliCommandPath(akproxy) = %q, want %q", got, want)
	}
	if got, want := cliMarkerPath(home), filepath.Join(home, ".local", "bin", ".akproxy-cli"); got != want {
		t.Fatalf("cliMarkerPath(akproxy) = %q, want %q", got, want)
	}

	appDirName = "akproxy-dev"
	if got, want := cliCommandPath(home), filepath.Join(home, ".local", "bin", "akproxy-dev"+ext); got != want {
		t.Fatalf("cliCommandPath(akproxy-dev) = %q, want %q", got, want)
	}
	if got, want := cliMarkerPath(home), filepath.Join(home, ".local", "bin", ".akproxy-dev-cli"); got != want {
		t.Fatalf("cliMarkerPath(akproxy-dev) = %q, want %q", got, want)
	}
}
