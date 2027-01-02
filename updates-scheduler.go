package main

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	"akproxy/internal/desktop"
	"github.com/wailsapp/wails/v3/pkg/updater"
)

// UpdatePrefsStatus is the main window's snapshot, including events that
// happened before its WebView loaded.
type UpdatePrefsStatus struct {
	Prefs           desktop.AppPrefs  `json:"prefs"`
	LastCheckAt     string            `json:"lastCheckAt"`
	LastCheckResult string            `json:"lastCheckResult"`
	LastError       *desktop.AppError `json:"lastError,omitempty"`
	LatestVersion   string            `json:"latestVersion"`
	ReadyVersion    string            `json:"readyVersion"`
	ReleaseNotes    string            `json:"releaseNotes"`
	State           UpdateState       `json:"state"`
	SystemPackage   bool              `json:"systemPackage"`
	Platform        string            `json:"platform"`
}

type UpdateState string

const (
	UpdateIdle           UpdateState = ""
	UpdateChecking       UpdateState = "checking"
	UpdateAvailable      UpdateState = "available"
	UpdateSilent         UpdateState = "silent"
	UpdateDownloading    UpdateState = "downloading"
	UpdateReady          UpdateState = "ready"
	UpdateCheckFailed    UpdateState = "check-failed"
	UpdateDownloadFailed UpdateState = "download-failed"
	UpdateRestartFailed  UpdateState = "restart-failed"
)

type NewReleaseNotice struct {
	Version string `json:"version"`
	Notes   string `json:"notes"`
}

type updateClient interface {
	State() updater.State
	Check(context.Context) (*updater.Release, error)
	DownloadAndInstall(context.Context) error
	Restart(context.Context, string) error
}

// checkMu serializes Wails operations. mu protects short-lived state changes
// so a channel switch never has to wait for a network request.
type updateScheduler struct {
	emit       func(event string, data any)
	updater    updateClient
	setChannel func(string)

	mu            sync.Mutex
	checkMu       sync.Mutex
	timer         *time.Timer
	generation    uint64
	channelEpoch  uint64
	systemPackage bool
	stopped       bool
	restarting    bool
	prefs         desktop.AppPrefs
	lastAt        time.Time
	lastResult    string
	lastErr       *desktop.AppError
	state         UpdateState
	pending       *updater.Release
	ready         *updater.Release
}

func newUpdateScheduler(emit func(string, any), client updateClient, setChannel func(string)) *updateScheduler {
	prefs := desktop.ReadAppPrefs(prefsRoot())
	setChannel(prefs.UpdateChannel)
	return &updateScheduler{emit: emit, updater: client, setChannel: setChannel, prefs: prefs}
}

func (s *updateScheduler) Start() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopped = s.systemPackage
	s.armLocked()
}

func (s *updateScheduler) armLocked() {
	s.generation++
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	if s.stopped || version == "dev" || !s.prefs.AutoCheck {
		return
	}
	interval := time.Duration(s.prefs.CheckIntervalHours) * time.Hour
	generation := s.generation
	s.timer = time.AfterFunc(interval, func() { s.tickAt(generation) })
}

func (s *updateScheduler) tick() { s.tickAt(0) }

func (s *updateScheduler) tickAt(generation uint64) {
	s.mu.Lock()
	if s.stopped || version == "dev" || !s.prefs.AutoCheck || (generation != 0 && generation != s.generation) {
		s.mu.Unlock()
		return
	}
	current, epoch := s.generation, s.channelEpoch
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if current == s.generation {
			s.armLocked()
		}
		s.mu.Unlock()
	}()
	if !s.checkMu.TryLock() {
		return
	}
	defer s.checkMu.Unlock()
	_ = s.check(context.Background(), epoch, automaticCheck)
}

type checkSource int

const (
	automaticCheck checkSource = iota
	manualCheck
	channelCheck
	retryDownload
)

var errUpdateBusy = desktop.NewAppError(desktop.ErrCodeUpdateBusy, "更新正在进行中", "", nil)

func (s *updateScheduler) ManualCheck(ctx context.Context) error {
	if !s.checkMu.TryLock() {
		return errUpdateBusy
	}
	defer s.checkMu.Unlock()
	s.mu.Lock()
	epoch := s.channelEpoch
	s.mu.Unlock()
	return s.check(ctx, epoch, manualCheck)
}

// A switch waits for any previous Wails operation to finish. The epoch check
// drops superseded switches, including a quick stable -> rc -> stable.
func (s *updateScheduler) checkChannel(epoch uint64) {
	s.checkMu.Lock()
	defer s.checkMu.Unlock()
	_ = s.check(context.Background(), epoch, channelCheck)
}

func (s *updateScheduler) check(ctx context.Context, epoch uint64, source checkSource) error {
	s.mu.Lock()
	if s.stopped || epoch != s.channelEpoch || s.ready != nil || (source == automaticCheck && !s.prefs.AutoCheck) {
		s.mu.Unlock()
		return nil
	}
	var retryVersion string
	if source == retryDownload && s.pending != nil {
		retryVersion = s.pending.Version
	}
	s.state = UpdateChecking
	s.pending = nil
	s.lastErr = nil
	s.mu.Unlock()
	s.publish()

	rel, err := s.updater.Check(ctx)
	s.mu.Lock()
	if s.stopped || epoch != s.channelEpoch {
		s.mu.Unlock()
		return nil
	}
	s.state = UpdateIdle
	if source == automaticCheck && !s.prefs.AutoCheck {
		s.mu.Unlock()
		s.publish()
		return nil
	}
	s.lastAt = time.Now()
	download := s.prefs.AutoUpdate
	switch {
	case err != nil:
		classified := desktop.ClassifyError(err)
		s.lastErr = classified
		if classified != nil && classified.Code == desktop.ErrCodeGitHubRateLimit {
			s.lastResult = "GitHub 限流"
		} else {
			s.lastResult = "检查失败"
		}
		if source != automaticCheck {
			s.state = UpdateCheckFailed
		}
	case rel == nil:
		s.lastErr = nil
		s.lastResult = "已是最新版本"
	default:
		// A retry authorizes the same version. If the feed changed, apply
		// the usual download preference to the newly selected release.
		download = download || (source == retryDownload && rel.Version == retryVersion)
		s.pending = rel
		s.lastErr = nil
		s.lastResult = "发现新版本"
		if !download {
			s.state = UpdateAvailable
		}
	}
	s.mu.Unlock()
	if err == nil && rel != nil && download {
		return s.download(ctx, epoch, source == automaticCheck)
	}
	s.publish()
	if err == nil && rel != nil {
		s.emit("updates:new-release", NewReleaseNotice{Version: rel.Version, Notes: rel.Notes})
	} else if err == nil && source == manualCheck {
		s.emit("updates:up-to-date", nil)
	}
	return err
}

func (s *updateScheduler) DownloadPendingUpdate() error {
	if !s.checkMu.TryLock() {
		return errUpdateBusy
	}
	defer s.checkMu.Unlock()
	s.mu.Lock()
	epoch := s.channelEpoch
	retry := s.state == UpdateDownloadFailed && s.pending != nil
	s.mu.Unlock()
	if retry {
		// Wails caches the URL and digest from Check. Refresh both when a
		// publisher has repaired a broken archive or checksum sidecar.
		return s.check(context.Background(), epoch, retryDownload)
	}
	return s.download(context.Background(), epoch, false)
}

func (s *updateScheduler) download(ctx context.Context, epoch uint64, silent bool) error {
	s.mu.Lock()
	if s.stopped || epoch != s.channelEpoch {
		s.mu.Unlock()
		return nil
	}
	if s.pending == nil {
		s.mu.Unlock()
		return updater.ErrNoPendingRelease
	}
	s.state = UpdateDownloading
	if silent {
		s.state = UpdateSilent
	}
	s.lastErr = nil
	s.mu.Unlock()
	s.publish()

	err := s.updater.DownloadAndInstall(ctx)
	s.mu.Lock()
	if s.stopped || epoch != s.channelEpoch {
		s.mu.Unlock()
		return nil
	}
	if err != nil {
		s.lastErr = desktop.ClassifyError(err)
		s.state = UpdateDownloadFailed
	} else {
		s.ready, s.pending = s.pending, nil
		s.lastErr = nil
		s.state = UpdateReady
	}
	s.mu.Unlock()
	s.publish()
	return err
}

// Wails retains its last staged path even after a different channel was
// checked. Only the scheduler knows if the staged release is still valid.
func (s *updateScheduler) ApplyUpdate(ctx context.Context) error {
	if !s.checkMu.TryLock() {
		return errUpdateBusy
	}
	defer s.checkMu.Unlock()
	s.mu.Lock()
	if s.stopped || s.restarting || s.ready == nil || s.updater.State() != updater.StateReady {
		s.mu.Unlock()
		return updater.ErrNotReady
	}
	target := s.ready.Version
	s.restarting = true
	s.mu.Unlock()
	if err := s.updater.Restart(ctx, target); err != nil {
		s.mu.Lock()
		s.restarting = false
		s.lastErr = desktop.ClassifyError(err)
		s.state = UpdateRestartFailed
		s.mu.Unlock()
		s.publish()
		return err
	}
	return nil
}

func (s *updateScheduler) publish() {
	s.emit("updates:checked", s.Status())
}

func (s *updateScheduler) Status() UpdatePrefsStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	status := UpdatePrefsStatus{
		Prefs:           s.prefs,
		State:           s.state,
		LastCheckResult: s.lastResult,
		LastError:       s.lastErr,
		Platform:        platformLabel(),
		SystemPackage:   s.systemPackage,
	}
	if !s.lastAt.IsZero() {
		status.LastCheckAt = s.lastAt.Format("2006-01-02 15:04")
	}
	if s.pending != nil {
		status.LatestVersion, status.ReleaseNotes = s.pending.Version, s.pending.Notes
	}
	if s.ready != nil {
		status.ReadyVersion, status.ReleaseNotes = s.ready.Version, s.ready.Notes
	}
	return status
}

func (s *updateScheduler) Save(in desktop.AppPrefs) (UpdatePrefsStatus, error) {
	if in.CheckIntervalHours < 1 || in.CheckIntervalHours > desktop.MaxCheckIntervalHours {
		return s.Status(), desktop.NewAppError(
			desktop.ErrCodeInvalidCheckInterval,
			fmt.Sprintf("间隔要填 1 到 %d 之间的小时数", desktop.MaxCheckIntervalHours),
			"",
			map[string]string{"maxHours": strconv.Itoa(desktop.MaxCheckIntervalHours)},
		)
	}
	s.mu.Lock()
	in = in.Merge(s.prefs)
	if s.systemPackage {
		in.AutoCheck, in.AutoUpdate = s.prefs.AutoCheck, s.prefs.AutoUpdate
		in.UpdateChannel, in.CheckIntervalHours = s.prefs.UpdateChannel, s.prefs.CheckIntervalHours
	}
	in.SidebarPins = s.prefs.SidebarPins
	in.CLIEnabled = s.prefs.CLIEnabled
	in = desktop.NormalizeAppPrefs(in)
	switched := in.UpdateChannel != s.prefs.UpdateChannel
	turnedOn := in.AutoCheck && (!s.prefs.AutoCheck || in.AutoUpdate && !s.prefs.AutoUpdate)
	if switched && s.restarting {
		s.mu.Unlock()
		return s.Status(), errUpdateBusy
	}
	if err := desktop.WriteAppPrefs(prefsRoot(), in); err != nil {
		s.mu.Unlock()
		return s.Status(), err
	}
	s.prefs = in
	if switched {
		s.channelEpoch++
		s.setChannel(in.UpdateChannel)
		s.pending, s.ready = nil, nil
		s.lastAt, s.lastResult, s.lastErr = time.Time{}, "", nil
		s.state = UpdateIdle
		if version != "dev" && !s.stopped {
			s.state = UpdateChecking
		}
	}
	epoch := s.channelEpoch
	s.armLocked()
	s.mu.Unlock()
	if version != "dev" {
		if switched {
			go s.checkChannel(epoch)
		} else if turnedOn {
			go s.tick()
		}
	}
	return s.Status(), nil
}

func (s *updateScheduler) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopped = true
	s.armLocked()
}
