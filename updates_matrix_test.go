package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"akproxy/internal/desktop"
	"akproxy/internal/updates"
	"github.com/wailsapp/wails/v3/pkg/updater"
)

// Only intercept the final process swap. Never give a helper permission to
// replace the running go test executable. The macOS smoke test does the swap.
type guardedUpdater struct {
	*updater.Updater
	restarts   int
	restartErr error
	events     []string
	failure    updater.ErrorInfo
}

func (u *guardedUpdater) Restart(context.Context, string) error { u.restarts++; return u.restartErr }
func (u *guardedUpdater) Emit(name string, args ...any) bool {
	if name == updater.EventError {
		u.failure = args[0].(updater.ErrorInfo)
	}
	u.events = append(u.events, name)
	return true
}
func (*guardedUpdater) OnEvent(string, func(any)) func() { return func() {} }
func (*guardedUpdater) OpenWindow(updater.WindowOptions) updater.WindowHandle {
	panic("unexpected updater window")
}
func (*guardedUpdater) Quit() { panic("unexpected updater quit") }

type updateRun struct {
	*updateScheduler
	u        *guardedUpdater
	feed     *releaseFeed
	states   []UpdateState
	notices  []NewReleaseNotice
	toasts   int
	terminal chan UpdatePrefsStatus
}

func matrixRun(t *testing.T, current, channel, mode string, feed []string, target updateTarget, midAsset func(string)) *updateRun {
	t.Helper()
	root := isolatedPrefs(t)
	old := version
	version = current
	t.Cleanup(func() { version = old })
	prefs := desktop.DefaultAppPrefs()
	prefs.UpdateChannel, prefs.AutoCheck, prefs.AutoUpdate = channel, mode != "off", mode == "auto"
	if err := desktop.WriteAppPrefs(root, prefs); err != nil {
		t.Fatal(err)
	}
	f := &releaseFeed{t: t, versions: feed, asset: target.asset, archives: map[string][]byte{}, midAsset: midAsset}
	for _, v := range feed {
		// Padding used for pagination can never supply an eligible asset.
		if !strings.Contains(v, "-alpha.") && !strings.HasPrefix(v, "draft:") {
			f.archives[v] = makeArchive(t, target, v)
		}
	}
	// The fixture is also an HTTP forward proxy. A direct (bypassing)
	// request arrives with a relative request target instead of an absolute URL.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !r.URL.IsAbs() {
			t.Errorf("outbound proxy bypassed: %s", r.URL)
		}
		f.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	proxy, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client := server.Client()
	client.Transport.(*http.Transport).Proxy = http.ProxyURL(proxy)
	p, err := updates.NewProvider(server.URL, client)
	if err != nil {
		t.Fatal(err)
	}
	u := &guardedUpdater{}
	u.Updater = updater.New(u)
	if err := u.Init(updater.Config{CurrentVersion: current, Platform: target.platform, Arch: target.arch,
		Providers: []updater.Provider{p}, Window: updater.WindowNone}); err != nil {
		t.Fatal(err)
	}
	run := &updateRun{u: u, feed: f, terminal: make(chan UpdatePrefsStatus, 8)}
	run.updateScheduler = newUpdateScheduler(func(name string, payload any) {
		switch name {
		case "updates:checked":
			s := payload.(UpdatePrefsStatus)
			run.states = append(run.states, s.State)
			if s.State == UpdateReady || s.State == UpdateAvailable || s.State == UpdateIdle {
				run.terminal <- s
			}
		case "updates:new-release":
			run.notices = append(run.notices, payload.(NewReleaseNotice))
		case "updates:up-to-date":
			run.toasts++
		}
	}, u, p.SetChannel)
	run.Start()
	t.Cleanup(func() {
		run.Stop()
		run.checkMu.Lock()
		defer run.checkMu.Unlock()
		// Wails stages beside the test executable, even with TMPDIR set.
		if path := u.DownloadedPath(); path != "" {
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Dir(path)
			if filepath.Dir(dir) != filepath.Dir(exe) || !strings.HasPrefix(filepath.Base(dir), "wails-update-") {
				t.Fatalf("unexpected staging path %s", path)
			}
			if err := os.RemoveAll(dir); err != nil {
				t.Error(err)
			}
		}
	})
	return run
}

func (r *updateRun) awaitResult(t *testing.T) UpdatePrefsStatus {
	t.Helper()
	select {
	case result := <-r.terminal:
		// The terminal snapshot is published just before checkMu is released.
		r.checkMu.Lock()
		r.checkMu.Unlock()
		return result
	case <-time.After(5 * time.Second):
		t.Fatalf("no result: %+v HTTP=%v", r.Status(), r.feed.trace())
		return UpdatePrefsStatus{}
	}
}

func (r *updateRun) assertReady(t *testing.T, want string) {
	t.Helper()
	got := r.Status()
	if got.State != UpdateReady || got.ReadyVersion != want || got.LatestVersion != "" || got.ReleaseNotes != "Notes "+want ||
		r.u.State() != updater.StateReady || r.u.restarts != 0 {
		t.Fatalf("want ready %s, got %+v Wails=%s, HTTP=%v", want, got, r.u.State(), r.feed.trace())
	}
	path := r.u.DownloadedPath()
	if strings.HasSuffix(path, ".app") {
		path = filepath.Join(path, "Contents", "MacOS", "akproxy")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != want {
		t.Fatalf("staged %q, want %s: %v", data, want, err)
	}
	for _, event := range []string{updater.EventVerifying, updater.EventInstalling, updater.EventUpdateReady} {
		if !slices.Contains(r.u.events, event) {
			t.Fatalf("missing %s: %v", event, r.u.events)
		}
	}
}

func longFeed(n int) []string {
	feed := []string{"1.0.5"}
	for i := 1; i < n-1; i++ {
		feed = append(feed, fmt.Sprintf("1.3.0-alpha.%d", i))
	}
	return append(feed, "1.2.0-rc.1")
}

func TestUpdateMatrix(t *testing.T) {
	for _, tc := range []struct {
		name, current string
		feed          []string
		stable, rc    string
	}{
		{"stable-up", "1.0.0", []string{"1.1.0"}, "1.1.0", "1.1.0"},
		{"stable-equal", "1.1.0", []string{"1.1.0"}, "", ""},
		{"stable-older", "1.1.0", []string{"1.0.0"}, "", ""},
		{"preview", "1.0.0", []string{"1.1.0-rc.1"}, "", "1.1.0-rc.1"},
		{"same-base-preview", "1.1.0", []string{"1.1.0-rc.1"}, "", ""},
		{"mixed", "1.0.0", []string{"1.1.0-rc.1", "1.0.5"}, "1.0.5", "1.1.0-rc.1"},
		{"rc-up", "1.1.0-rc.1", []string{"1.1.0-rc.2"}, "", "1.1.0-rc.2"},
		{"rc-equal", "1.1.0-rc.1", []string{"1.1.0-rc.1"}, "", ""},
		{"rc-older", "1.1.0-rc.2", []string{"1.1.0-rc.1"}, "", ""},
		{"rc-ten", "1.1.0-rc.1", []string{"1.1.0-rc.10"}, "", "1.1.0-rc.10"},
		{"numeric", "1.1.0-rc.2", []string{"1.1.0-rc.9", "1.1.0-rc.10"}, "", "1.1.0-rc.10"},
		{"graduate", "1.1.0-rc.1", []string{"1.1.0"}, "1.1.0", "1.1.0"},
		{"older-stable", "1.1.0-rc.1", []string{"1.0.9"}, "", ""},
		{"filtered", "1.1.0-rc.1", []string{"draft:1.2.0-rc.1", "1.2.0-alpha.1", "1.1.0-rc.2", "1.1.0"}, "1.1.0", "1.1.0"},
		{"unordered", "1.0.0", []string{"1.0.1", "1.0.2-rc.1", "1.1.0", "1.2.0-rc.1"}, "1.1.0", "1.2.0-rc.1"},
		{"eleventh", "1.0.0", longFeed(11), "1.0.5", "1.2.0-rc.1"},
		{"page-two", "1.0.0", longFeed(101), "1.0.5", "1.2.0-rc.1"},
		{"empty", "1.0.0", nil, "", ""},
	} {
		for _, channel := range []string{"stable", "rc"} {
			want := tc.stable
			if channel == "rc" {
				want = tc.rc
			}
			for _, mode := range []string{"auto", "off", "legacy"} {
				for _, target := range updateTargets {
					name := strings.Join([]string{tc.name, channel, mode, target.platform + "-" + target.arch}, "/")
					t.Run(name, func(t *testing.T) {
						r := matrixRun(t, tc.current, channel, mode, tc.feed, target, nil)
						r.verifyFlow(t, channel, mode, want)
					})
				}
			}
		}
	}
}

func (r *updateRun) verifyFlow(t *testing.T, channel, mode, want string) {
	t.Helper()
	r.tick()
	if mode == "off" {
		if len(r.feed.trace()) != 0 || len(r.states) != 0 {
			t.Fatal("disabled tick did work")
		}
		if err := r.ManualCheck(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	checks := r.feed.trace()
	if len(checks) == 0 || (channel == "stable" && checks[0] != releasesPath+"/latest") || (channel == "rc" && !strings.HasPrefix(checks[0], releasesPath+"?")) {
		t.Fatalf("wrong channel: %v", checks)
	}
	if want == "" {
		wantToasts := 0
		if mode == "off" {
			wantToasts = 1
		}
		if r.u.State() != updater.StateUpToDate || r.Status().LastCheckResult != "已是最新版本" || r.u.DownloadedPath() != "" ||
			len(r.notices) != 0 || r.toasts != wantToasts || len(checks) != 1 || !slices.Equal(r.states, []UpdateState{UpdateChecking, UpdateIdle}) {
			t.Fatalf("unexpected no-update: %+v %v %v", r.Status(), r.states, checks)
		}
		t.Logf("%s → up-to-date, GET %v", r.u.CurrentVersion(), checks)
		return
	}
	states := []UpdateState{UpdateChecking, UpdateSilent, UpdateReady}
	if mode != "auto" {
		states = []UpdateState{UpdateChecking, UpdateAvailable, UpdateDownloading, UpdateReady}
		if r.u.State() != updater.StateAvailable || r.Status().LatestVersion != want || r.u.DownloadedPath() != "" ||
			!slices.Equal(r.notices, []NewReleaseNotice{{Version: want, Notes: "Notes " + want}}) || !strings.HasSuffix(checks[len(checks)-1], "/SHA256SUMS") {
			t.Fatalf("expected pending %s: %+v notices=%v HTTP=%v", want, r.Status(), r.notices, checks)
		}
		if err := r.DownloadPendingUpdate(); err != nil {
			t.Fatal(err)
		}
	} else if len(r.notices) != 0 {
		t.Fatal("silent download announced a release")
	}
	r.assertReady(t, want)
	trace := r.feed.trace()
	if len(trace) < 3 || r.toasts != 0 || !slices.Equal(r.states, states) || !slices.Equal(trace[len(trace)-2:], []string{"/" + want + "/SHA256SUMS", "/" + want + "/" + r.feed.asset}) {
		t.Fatalf("states=%v HTTP=%v", r.states, trace)
	}
	// Dismissal only hides the renderer card. A subsequent tick
	// must keep the very same staged payload restartable.
	r.tick()
	if len(r.feed.trace()) != len(trace) || r.ApplyUpdate(t.Context()) != nil || r.u.restarts != 1 {
		t.Fatal("lost staged release")
	}
	t.Logf("%s → %s, states=%v GET %v", r.u.CurrentVersion(), r.Status().ReadyVersion, r.states, trace)
}

func TestUpdateRetry(t *testing.T) {
	for _, channel := range []string{"stable", "rc"} {
		want := "1.1.0"
		if channel == "rc" {
			want = "1.2.0-rc.1"
		}
		for _, fault := range []struct {
			name    string
			stage   updater.Stage
			message string
		}{
			{"api-500", updater.StageCheck, "500"},
			{"page-500", updater.StageCheck, "500"},
			{"missing-sums", updater.StageCheck, "SHA-256"},
			{"sums-500", updater.StageCheck, "500"},
			{"asset-500", updater.StageDownload, "500"},
			{"bad-sha", updater.StageVerify, "digest mismatch"},
			{"corrupt", updater.StageInstall, "zip"},
		} {
			if channel == "stable" && fault.name == "page-500" {
				continue
			}
			for _, mode := range []string{"auto", "off", "legacy"} {
				t.Run(channel+"/"+fault.name+"/"+mode, func(t *testing.T) {
					feed := []string{want}
					if fault.name == "page-500" {
						feed = longFeed(101)
					}
					r := matrixRun(t, "1.0.0", channel, mode, feed, updateTargets[0], nil)
					r.feed.setFault(fault.name)
					var err error
					if mode == "off" {
						err = r.ManualCheck(t.Context())
					} else {
						r.tick()
					}
					if fault.stage != updater.StageCheck && mode != "auto" {
						if err != nil || r.Status().State != UpdateAvailable {
							t.Fatalf("initial check: %v %+v", err, r.Status())
						}
						err = r.DownloadPendingUpdate()
					}
					state := UpdateDownloadFailed
					if fault.stage == updater.StageCheck {
						state = UpdateCheckFailed
						if mode != "off" {
							state = UpdateIdle
						}
					}
					got := r.Status()
					if r.u.State() != updater.StateError || r.u.DownloadedPath() != "" || got.State != state || got.ReadyVersion != "" ||
						r.u.failure.Stage != fault.stage || !strings.Contains(r.u.failure.Message, fault.message) || !errors.Is(r.ApplyUpdate(t.Context()), updater.ErrNotReady) {
						t.Fatalf("fault %s: %v, %+v, Wails=%+v", fault.name, err, got, r.u.failure)
					}
					r.feed.setFault("")
					// Retry the exact operation offered by the card, without
					// recreating the updater or changing preferences.
					if fault.stage == updater.StageCheck {
						if err := r.ManualCheck(t.Context()); err != nil {
							t.Fatal(err)
						}
					}
					if r.Status().State != UpdateReady {
						if err := r.DownloadPendingUpdate(); err != nil {
							t.Fatalf("retry: %v, HTTP=%v", err, r.feed.trace())
						}
					}
					r.assertReady(t, want)
					t.Logf("rejected at %s → %s, HTTP=%v", fault.stage, r.Status().ReadyVersion, r.feed.trace())
				})
			}
		}
	}
}

func TestUpdateSwitch(t *testing.T) {
	const preview = "1.2.0-rc.1"
	for _, when := range []string{"available", "ready", "ready-off", "in-flight"} {
		for _, stable := range []string{"1.0.0", "1.1.0"} {
			t.Run(when+"/"+stable, func(t *testing.T) {
				started, resume := make(chan struct{}), make(chan struct{})
				release := sync.OnceFunc(func() { close(resume) })
				mode := "auto"
				if when == "available" || when == "ready-off" {
					mode = "off"
				}
				r := matrixRun(t, "1.0.0", "rc", mode, []string{preview, stable}, updateTargets[0], func(v string) {
					if when == "in-flight" && v == preview {
						close(started)
						<-resume
					}
				})
				if when == "in-flight" {
					done := make(chan struct{})
					defer func() { release(); <-done }()
					go func() { defer close(done); r.tick() }()
					select {
					case <-started:
					case <-time.After(5 * time.Second):
						t.Fatal("RC request did not start")
					}
				} else {
					if err := r.ManualCheck(t.Context()); err != nil {
						t.Fatal(err)
					}
					if when == "ready-off" {
						r.awaitResult(t)
						if err := r.DownloadPendingUpdate(); err != nil {
							t.Fatal(err)
						}
					}
					if when == "ready" || when == "ready-off" {
						r.assertReady(t, preview)
					} else if r.Status().LatestVersion != preview {
						t.Fatal("no pending RC")
					}
					r.awaitResult(t)
				}
				prefs := r.Status().Prefs
				prefs.UpdateChannel = "stable"
				snapshot, err := r.Save(prefs)
				if err != nil || snapshot.ReadyVersion == preview || snapshot.LatestVersion == preview || desktop.ReadAppPrefs(prefsRoot()).UpdateChannel != "stable" {
					t.Fatalf("saving channel: %+v, %v", snapshot, err)
				}
				if when == "in-flight" {
					if len(r.feed.trace()) != 3 || !errors.Is(r.ApplyUpdate(t.Context()), errUpdateBusy) {
						t.Fatalf("not serialized: %v", r.feed.trace())
					}
					release()
				}
				got := r.awaitResult(t)
				if got.Prefs.UpdateChannel != "stable" || got.ReadyVersion == preview || got.LatestVersion == preview {
					t.Fatalf("stale: %+v", got)
				}
				trace := r.feed.trace()
				if !slices.Contains(trace, releasesPath+"/latest") {
					t.Fatalf("no stable check: %v", trace)
				}
				if stable == "1.0.0" {
					if r.u.State() != updater.StateUpToDate || r.Status().ReadyVersion != "" || !errors.Is(r.ApplyUpdate(t.Context()), updater.ErrNotReady) ||
						!errors.Is(r.DownloadPendingUpdate(), updater.ErrNoPendingRelease) {
						t.Fatalf("obsolete RC usable: %+v", r.Status())
					}
				} else {
					if mode == "off" {
						if !errors.Is(r.ApplyUpdate(t.Context()), updater.ErrNotReady) || r.Status().LatestVersion != stable || len(r.notices) != 2 || r.notices[1].Version != stable {
							t.Fatalf("notices=%v", r.notices)
						}
						if err := r.DownloadPendingUpdate(); err != nil {
							t.Fatal(err)
						}
					}
					r.assertReady(t, stable)
				}
				t.Logf("rc → stable: Wails=%s ready=%q states=%v GET %v", r.u.State(), r.Status().ReadyVersion, r.states, r.feed.trace())
			})
		}
	}
}

func TestUpdateSwitchToPreview(t *testing.T) {
	const preview = "1.2.0-rc.1"
	for _, mode := range []string{"auto", "off", "legacy"} {
		t.Run(mode, func(t *testing.T) {
			r := matrixRun(t, "1.0.0", "stable", mode, []string{"1.1.0", preview}, updateTargets[0], nil)
			if err := r.ManualCheck(t.Context()); err != nil {
				t.Fatal(err)
			}
			if mode != "auto" {
				r.awaitResult(t)
				if err := r.DownloadPendingUpdate(); err != nil {
					t.Fatal(err)
				}
			}
			r.assertReady(t, "1.1.0")
			r.awaitResult(t)
			prefs := r.Status().Prefs
			prefs.UpdateChannel = "rc"
			if got, err := r.Save(prefs); err != nil || got.ReadyVersion == "1.1.0" {
				t.Fatalf("stale stable package: %+v %v", got, err)
			}
			r.awaitResult(t)
			if mode != "auto" {
				if !errors.Is(r.ApplyUpdate(t.Context()), updater.ErrNotReady) || r.Status().LatestVersion != preview || len(r.notices) != 2 {
					t.Fatalf("stale entry: %+v", r.Status())
				}
				if err := r.DownloadPendingUpdate(); err != nil {
					t.Fatal(err)
				}
			}
			r.assertReady(t, preview)
			trace := r.feed.trace()
			r.u.restartErr = errors.New("helper failed to start")
			if !errors.Is(r.ApplyUpdate(t.Context()), r.u.restartErr) || r.Status().State != UpdateRestartFailed || r.Status().ReadyVersion != preview {
				t.Fatal("restart failure lost RC")
			}
			r.u.restartErr = nil
			if err := r.ApplyUpdate(t.Context()); err != nil || r.u.restarts != 2 || !slices.Equal(r.feed.trace(), trace) {
				t.Fatalf("retry: %v GET %v", err, r.feed.trace())
			}
			t.Logf("stable → rc: ready=%s restart retried, states=%v GET %v", r.Status().ReadyVersion, r.states, trace)
		})
	}
}

// v1.0.4 uses the same Wails 3.2.0 extractor. Even a correctly checksummed
// two-file archive must fail before the helper can replace the executable.
func TestUpdateRejectsSiblingEngine(t *testing.T) {
	for _, target := range updateTargets {
		if target.platform == "darwin" {
			continue
		}
		t.Run(target.platform, func(t *testing.T) {
			const next = "1.0.5"
			r := matrixRun(t, "1.0.4", "stable", "auto", []string{next}, target, nil)
			lib := "libakplugins.so"
			if target.platform == "windows" {
				lib = "akplugins.dll"
			}
			r.feed.archives[next] = makeArchive(t, target, next, lib)
			r.tick()
			if r.u.failure.Stage != updater.StageInstall || !strings.Contains(r.u.failure.Message, "exactly one top-level entry") || r.u.DownloadedPath() != "" {
				t.Fatalf("unexpected extraction result: %+v", r.u.failure)
			}
			t.Log(r.u.failure.Message)
			r.feed.archives[next] = makeArchive(t, target, next)
			if err := r.DownloadPendingUpdate(); err != nil {
				t.Fatal(err)
			}
			r.assertReady(t, next)
		})
	}
}
