//go:build !server

package main

import (
	"akproxy/internal/desktop"
	"testing"
)

func TestSystemPackageDoesNotSelfUpdate(t *testing.T) {
	if !systemPackage("linux", "/usr/lib/akproxy/akproxy") || systemPackage("linux", "/home/user/akproxy") || systemPackage("darwin", "/usr/lib/akproxy/akproxy") {
		t.Fatal("only the Linux package-owned path should disable self-update")
	}
	t.Setenv("AKPROXY_CONFIG_DIR", t.TempDir())
	old, oldVersion := scheduler, version
	t.Cleanup(func() { scheduler, version = old, oldVersion })
	version = "1.0.5-rc.1"
	// No client or provider is initialised by the system package.
	scheduler = &updateScheduler{systemPackage: true, prefs: desktop.DefaultAppPrefs()}
	scheduler.Start()
	scheduler.tick()
	app := &App{}
	for _, operation := range []func() error{app.CheckUpdates, app.DownloadPendingUpdate, app.ApplyUpdate} {
		err := operation()
		if err == nil || desktop.ClassifyError(err).Code != desktop.ErrCodeUpdateSystemPackage {
			t.Fatalf("self-update was not blocked: %v", err)
		}
	}
	in := scheduler.Status().Prefs
	in.UpdateChannel, in.Language = "rc", "en"
	status, err := scheduler.Save(in)
	if err != nil || !status.SystemPackage || status.Prefs.Language != "en" || status.Prefs.UpdateChannel != "stable" || scheduler.timer != nil {
		t.Fatalf("system package preferences: %+v, %v", status, err)
	}
}
