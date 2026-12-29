package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"akproxy/internal/desktop"
	"akproxy/internal/updates"
	"github.com/wailsapp/wails/v3/pkg/updater"
)

type fakeUpdateClient struct {
	state          updater.State
	release        *updater.Release
	checkErr       error
	downloadErr    error
	checks         int
	downloads      int
	restarts       int
	restartErr     error
	beforeCheck    func()
	beforeDownload func()
}

func (f *fakeUpdateClient) State() updater.State { return f.state }

func (f *fakeUpdateClient) Check(context.Context) (*updater.Release, error) {
	f.checks++
	if f.beforeCheck != nil {
		f.beforeCheck()
	}
	if f.checkErr != nil {
		f.state = updater.StateError
		return nil, f.checkErr
	}
	if f.release == nil {
		f.state = updater.StateUpToDate
	} else {
		f.state = updater.StateAvailable
	}
	return f.release, nil
}

func (f *fakeUpdateClient) DownloadAndInstall(context.Context) error {
	f.downloads++
	if f.beforeDownload != nil {
		f.beforeDownload()
	}
	if f.downloadErr != nil {
		f.state = updater.StateError
		return f.downloadErr
	}
	f.state = updater.StateReady
	return nil
}

func (f *fakeUpdateClient) Restart(context.Context, string) error {
	f.restarts++
	return f.restartErr
}

func TestUpdateSchedulerRecurringAndDownloadModes(t *testing.T) {
	oldVersion := version
	version = "1.0.0"
	defer func() { version = oldVersion }()

	client := &fakeUpdateClient{}
	s := &updateScheduler{updater: client, prefs: desktop.DefaultAppPrefs(), emit: func(string, any) {}}
	s.Start()
	firstTimer := s.timer
	s.tick()
	if client.checks != 1 || client.downloads != 0 || s.timer == firstTimer {
		t.Fatalf("first tick: checks=%d downloads=%d timer rearmed=%t", client.checks, client.downloads, s.timer != firstTimer)
	}
	client.release = &updater.Release{Version: "1.0.1", Notes: "notes"}
	s.tick()
	if client.checks != 2 || client.downloads != 1 {
		t.Fatalf("second tick: checks=%d downloads=%d", client.checks, client.downloads)
	}
	s.Stop()
	s.tick()
	if client.checks != 2 || s.timer != nil {
		t.Fatal("stopped scheduler checked or retained its timer")
	}

	client = &fakeUpdateClient{release: &updater.Release{Version: "1.0.1"}}
	var notices int
	s = &updateScheduler{
		updater: client,
		prefs:   desktop.AppPrefs{AutoCheck: true, CheckIntervalHours: 1},
		emit: func(event string, _ any) {
			if event == "updates:new-release" {
				notices++
			}
		},
	}
	s.Start()
	s.tick()
	if notices != 1 || client.downloads != 0 || s.pending == nil {
		t.Fatalf("find-only check: notices=%d downloads=%d pending=%v", notices, client.downloads, s.pending)
	}
	client.downloadErr = errors.New("download failed")
	if err := s.DownloadPendingUpdate(); err == nil || s.pending == nil {
		t.Fatal("failed download lost its retryable release")
	}
	client.downloadErr = nil
	if err := s.DownloadPendingUpdate(); err != nil || s.pending != nil {
		t.Fatalf("retry download: %v pending=%v", err, s.pending)
	}
	s.Stop()
}

func TestUpdateSchedulerDevelopmentBuildDoesNotCheck(t *testing.T) {
	oldVersion := version
	version = "dev"
	defer func() { version = oldVersion }()
	client := &fakeUpdateClient{}
	s := &updateScheduler{updater: client, prefs: desktop.DefaultAppPrefs(), emit: func(string, any) {}}
	s.Start()
	s.tick()
	if client.checks != 0 || s.timer != nil {
		t.Fatal("development build scheduled an automatic check")
	}
}

func TestUpdateSchedulerBackgroundCheckErrorStaysInAbout(t *testing.T) {
	oldVersion := version
	version = "1.0.0"
	defer func() { version = oldVersion }()
	client := &fakeUpdateClient{checkErr: errors.New("check failed")}
	var reported string
	s := &updateScheduler{
		updater: client,
		prefs:   desktop.DefaultAppPrefs(),
		emit: func(event string, data any) {
			if event == "updates:check-error" {
				reported, _ = data.(string)
			}
		},
	}
	s.Start()
	s.tick()
	if reported != "" || s.Status().LastCheckResult != "检查失败" || s.Status().State != UpdateIdle || s.Status().LastCheckAt == "" {
		t.Fatalf("background check failure: %q, %+v", reported, s.Status())
	}
	s.Stop()
}

func isolatedPrefs(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, key := range []string{"HOME", "APPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(key, root)
	}
	paths, err := desktop.Resolve()
	if err != nil || !strings.HasPrefix(paths.Root, root) {
		t.Fatalf("not using isolated preferences: %v", err)
	}
	if err := desktop.Ensure(paths); err != nil {
		t.Fatal(err)
	}
	return paths.Root
}

func TestSavePreservesLegacyPreferences(t *testing.T) {
	root := isolatedPrefs(t)
	body := []byte(`{"sidebarPins":["codex","","retired","src_0123456789abcdef"],"cliEnabled":false}`)
	if err := os.WriteFile(filepath.Join(root, "app.json"), body, 0600); err != nil {
		t.Fatal(err)
	}
	s := &updateScheduler{prefs: desktop.ReadAppPrefs(root)}
	defer s.Stop()
	in := desktop.DefaultAppPrefs()
	in.Language = "en"
	result, err := s.Save(in)
	if err != nil {
		t.Fatal(err)
	}
	want := [4]string{"codex", "", "retired", "src_0123456789abcdef"}
	for _, got := range []desktop.AppPrefs{result.Prefs, desktop.ReadAppPrefs(root)} {
		if got.Language != "en" || got.SidebarPins != want || got.CLIEnabled {
			t.Fatalf("saving language overwrote legacy preferences: %+v", got)
		}
	}
}

func TestSilentStagingAndRestartRetry(t *testing.T) {
	old := version
	version = "1.0.0"
	defer func() { version = old }()
	client := &fakeUpdateClient{release: &updater.Release{Version: "1.1.0", Notes: "notes"}}
	s := &updateScheduler{updater: client, prefs: desktop.DefaultAppPrefs(), emit: func(name string, value any) {
		if name != "updates:checked" {
			t.Errorf("unexpected background notification %s", name)
			return
		}
		state := value.(UpdatePrefsStatus).State
		if state != UpdateChecking && state != UpdateSilent && state != UpdateReady {
			t.Errorf("unexpected state %s", state)
		}
	}}
	defer s.Stop()
	client.beforeDownload = func() {
		if got := s.Status(); got.State != UpdateSilent || got.ReadyVersion != "" {
			t.Fatalf("staging: %+v", got)
		}
	}
	s.tick()
	got := s.Status()
	if got.State != UpdateReady || got.ReadyVersion != "1.1.0" || got.ReleaseNotes != "notes" || got.LatestVersion != "" {
		t.Fatalf("ready: %+v", got)
	}
	s.tick()
	if err := s.ManualCheck(t.Context()); err != nil || client.checks != 1 || client.downloads != 1 {
		t.Fatal("staged update was replaced")
	}
	s.emit = func(string, any) {}
	client.restartErr = errors.New("helper failed")
	if err := s.ApplyUpdate(t.Context()); err == nil || s.Status().State != UpdateRestartFailed || s.Status().ReadyVersion != "1.1.0" {
		t.Fatal("restart failure lost staged package")
	}
	client.restartErr = nil
	if err := s.ApplyUpdate(t.Context()); err != nil || client.restarts != 2 || client.downloads != 1 {
		t.Fatal("restart did not retry in place")
	}
}

func TestManualCheckFeedback(t *testing.T) {
	client := &fakeUpdateClient{checkErr: errors.New("offline")}
	var upToDate int
	s := &updateScheduler{updater: client, prefs: desktop.DefaultAppPrefs(), emit: func(name string, _ any) {
		if name == "updates:up-to-date" {
			upToDate++
		}
	}}
	if err := s.ManualCheck(t.Context()); err == nil || s.Status().State != UpdateCheckFailed {
		t.Fatal("manual check error not retryable")
	}
	client.checkErr = nil
	if err := s.ManualCheck(t.Context()); err != nil || upToDate != 1 {
		t.Fatal("manual no-update feedback missing")
	}
	client.release = &updater.Release{Version: "1.2.0"}
	s.prefs.AutoCheck, s.prefs.AutoUpdate = false, false
	if err := s.ManualCheck(t.Context()); err != nil || client.downloads != 0 || s.Status().State != UpdateAvailable {
		t.Fatal("manual check downloaded with automatic updates disabled")
	}
	client.beforeDownload = func() {
		if s.Status().State != UpdateDownloading {
			t.Fatal("user download was silent")
		}
	}
	client.downloadErr = errors.New("bad checksum")
	if err := s.DownloadPendingUpdate(); err == nil || s.Status().State != UpdateDownloadFailed {
		t.Fatal("download error not retryable")
	}
	client.downloadErr = nil
	if err := s.DownloadPendingUpdate(); err != nil || s.Status().ReadyVersion != "1.2.0" {
		t.Fatal("retry failed")
	}
}

func TestChannelSwitch(t *testing.T) {
	for _, stage := range []string{"idle", "checking", "downloading", "ready", "dev"} {
		t.Run(stage, func(t *testing.T) {
			root := isolatedPrefs(t)
			old := version
			version = "1.0.0"
			if stage == "dev" {
				version = "dev"
			}
			defer func() { version = old }()
			prefs := desktop.DefaultAppPrefs()
			prefs.UpdateChannel = "rc"
			prefs.AutoCheck = false
			prefs.AutoUpdate = stage != "idle"
			if err := desktop.WriteAppPrefs(root, prefs); err != nil {
				t.Fatal(err)
			}
			client := &fakeUpdateClient{release: &updater.Release{Version: "1.2.0-rc.1"}}
			var channel string
			checked := make(chan UpdatePrefsStatus, 1)
			s := newUpdateScheduler(func(name string, data any) {
				if name != "updates:checked" {
					return
				}
				status := data.(UpdatePrefsStatus)
				if status.Prefs.UpdateChannel != "stable" {
					return
				}
				if status.ReadyVersion == "1.2.0-rc.1" || status.LatestVersion == "1.2.0-rc.1" {
					t.Error("stale release surfaced")
				}
				if status.State == UpdateReady || status.State == UpdateAvailable {
					checked <- status
				}
			}, client, func(next string) { channel = next })
			defer s.Stop()
			if channel != "rc" {
				t.Fatal("saved channel was not restored")
			}
			var finish chan struct{}
			if stage == "checking" || stage == "downloading" {
				started, resume := make(chan struct{}), make(chan struct{})
				finish = resume
				block := func() { close(started); <-resume }
				if stage == "checking" {
					client.beforeCheck = block
				} else {
					client.beforeDownload = block
				}
				go func() { _ = s.ManualCheck(context.Background()) }()
				<-started
				client.beforeCheck, client.beforeDownload = nil, nil
			} else if stage == "ready" {
				if err := s.ManualCheck(t.Context()); err != nil || s.Status().ReadyVersion == "" {
					t.Fatal("failed to stage RC")
				}
			}
			client.release = &updater.Release{Version: "1.1.0"}
			prefs.UpdateChannel = "stable"
			snapshot, err := s.Save(prefs)
			if err != nil || channel != "stable" || desktop.ReadAppPrefs(root).UpdateChannel != "stable" || snapshot.ReadyVersion == "1.2.0-rc.1" {
				t.Fatalf("switch: %+v, %v", snapshot, err)
			}
			if stage == "dev" {
				if client.checks != 0 {
					t.Fatal("dev checked for updates")
				}
				return
			}
			if finish != nil {
				if err := s.ApplyUpdate(t.Context()); err == nil {
					t.Fatal("old release is still installable")
				}
				close(finish)
			}
			select {
			case status := <-checked:
				s.checkMu.Lock()
				defer s.checkMu.Unlock()
				if stage == "idle" {
					if status.LatestVersion != "1.1.0" || client.downloads != 0 {
						t.Fatalf("find-only switch: %+v", status)
					}
				} else if status.ReadyVersion != "1.1.0" || client.checks != 2 {
					t.Fatalf("new channel not checked: %+v", status)
				}
				if stage == "checking" && client.downloads != 1 {
					t.Fatal("downloaded obsolete check result")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no channel check")
			}
		})
	}
}

func TestInvalidatedStagingCannotRestart(t *testing.T) {
	isolatedPrefs(t)
	client := &fakeUpdateClient{state: updater.StateReady}
	s := &updateScheduler{prefs: desktop.DefaultAppPrefs(), updater: client, setChannel: func(string) {}, ready: &updater.Release{Version: "1.1.0-rc.1"}, state: UpdateReady}
	s.prefs.UpdateChannel = "rc"
	defer s.Stop()
	if _, err := s.Save(desktop.DefaultAppPrefs()); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyUpdate(t.Context()); !errors.Is(err, updater.ErrNotReady) || client.restarts != 0 {
		t.Fatal("Wails still had a staged path and was allowed to restart")
	}
}

func TestFailedChannelSaveKeepsReadyRelease(t *testing.T) {
	root := isolatedPrefs(t)
	if err := os.Mkdir(filepath.Join(root, "app.json"), 0700); err != nil {
		t.Fatal(err)
	}
	client := &fakeUpdateClient{state: updater.StateReady}
	var channel string
	s := newUpdateScheduler(func(string, any) {}, client, func(value string) { channel = value })
	defer s.Stop()
	s.ready = &updater.Release{Version: "1.1.0"}
	s.state = UpdateReady
	prefs := s.prefs
	prefs.UpdateChannel = "rc"
	got, err := s.Save(prefs)
	if err == nil || channel != "stable" || got.Prefs.UpdateChannel != "stable" || got.ReadyVersion != "1.1.0" || client.checks != 0 {
		t.Fatalf("failed save changed active release: %+v, %v", got, err)
	}
}

func TestRetryDoesNotAuthorizeAnotherVersion(t *testing.T) {
	first := &updater.Release{Version: "1.1.0"}
	next := &updater.Release{Version: "1.2.0"}
	client := &fakeUpdateClient{release: next}
	s := &updateScheduler{updater: client, emit: func(string, any) {}, state: UpdateDownloadFailed, pending: first}
	if err := s.DownloadPendingUpdate(); err != nil || s.Status().State != UpdateAvailable || s.Status().LatestVersion != next.Version || client.downloads != 0 {
		t.Fatalf("retry should offer changed release: %+v, %v", s.Status(), err)
	}
}

func TestSchedulerSurfacesStructuredGitHubRateLimitError(t *testing.T) {
	resetAt := time.Date(2026, 12, 29, 4, 20, 0, 0, time.Local)
	client := &fakeUpdateClient{checkErr: &updates.RateLimitError{StatusCode: 403, ResetAt: resetAt}}
	s := &updateScheduler{updater: client, prefs: desktop.DefaultAppPrefs(), emit: func(string, any) {}}
	if err := s.ManualCheck(t.Context()); err == nil {
		t.Fatal("expected check error")
	}
	got := s.Status()
	if got.State != UpdateCheckFailed || got.LastCheckResult != "GitHub 限流" {
		t.Fatalf("unexpected rate limit status: %+v", got)
	}
	if got.LastError == nil || got.LastError.Code != desktop.ErrCodeGitHubRateLimit || got.LastError.Fix != desktop.FixOpenSettingsService || got.LastError.Params["resetAt"] != "04:20" {
		t.Fatalf("unexpected lastError: %+v", got.LastError)
	}
	client.checkErr = nil
	if err := s.ManualCheck(t.Context()); err != nil {
		t.Fatal(err)
	}
	if cleared := s.Status(); cleared.LastError != nil || cleared.LastCheckResult != "已是最新版本" {
		t.Fatalf("lastError was not cleared after recovery: %+v", cleared)
	}
}
