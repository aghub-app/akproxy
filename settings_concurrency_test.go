package main

import (
	"testing"

	"akproxy/internal/desktop"
)

func checkConcurrentPrefs(t *testing.T, save func(desktop.AppPrefs) (UpdatePrefsStatus, error)) {
	t.Helper()
	base := desktop.ReadAppPrefs(prefsRoot())
	ui, cli := base, base
	ui.Base, cli.Base = &base, &base
	ui.Theme, ui.UsageEnabled = "dark", false
	cli.Language, cli.Livestream = "en", true
	for _, edit := range []desktop.AppPrefs{ui, cli, ui} {
		status, err := save(edit)
		if err != nil {
			t.Fatal(err)
		}
		if status.Prefs.Base != nil || status.Prefs != desktop.ReadAppPrefs(prefsRoot()) {
			t.Fatal("status diverged from saved preferences")
		}
	}
	got := desktop.ReadAppPrefs(prefsRoot())
	if got.Theme != "dark" || got.UsageEnabled || got.Language != "en" || !got.Livestream || got.CLIEnabled || got.SidebarPins != base.SidebarPins {
		t.Fatal("lost a preference from an earlier save", got)
	}
}

func initConcurrentPrefs(t *testing.T) {
	t.Helper()
	t.Setenv("AKPROXY_CONFIG_DIR", t.TempDir())
	base := desktop.DefaultAppPrefs()
	base.CLIEnabled = false
	base.SidebarPins[0] = "pinned"
	if err := desktop.WriteAppPrefs(prefsRoot(), base); err != nil {
		t.Fatal(err)
	}
}

func TestSchedulerConcurrentPrefs(t *testing.T) {
	initConcurrentPrefs(t)
	s := newUpdateScheduler(func(string, any) {}, &fakeUpdateClient{}, func(string) {})
	defer s.Stop()
	checkConcurrentPrefs(t, s.Save)
}
