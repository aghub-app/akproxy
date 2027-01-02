package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// AppPrefs is the application-owned preference set. It lives in app.json and
// never touches config.yaml, whose parser drops unknown fields.
type AppPrefs struct {
	SidebarPins           [4]string `json:"sidebarPins"`
	UpdateChannel         string    `json:"updateChannel"`
	AutoUpdate            bool      `json:"autoUpdate"`
	AutoCheck             bool      `json:"autoCheck"`
	CheckIntervalHours    int       `json:"checkIntervalHours"`
	UsageEnabled          bool      `json:"usageEnabled"`
	UsagePercentMode      string    `json:"usagePercentMode"`
	UsageResetMode        string    `json:"usageResetMode"`
	UsageShowExtra        bool      `json:"usageShowExtra"`
	UsageShowResets       bool      `json:"usageShowResets"`
	UsageAlwaysShowPacing bool      `json:"usageAlwaysShowPacing"`
	Language              string    `json:"language"`
	Theme                 string    `json:"theme"`
	Livestream            bool      `json:"livestream"`
	SoundEnabled          bool      `json:"soundEnabled"`
	CLIEnabled            bool      `json:"cliEnabled"`
	// Base is the caller's pre-edit snapshot. Never persist it or return it in status.
	Base *AppPrefs `json:"-"`
}

// Decode the edit baseline only on input. Keep defaults for omitted app.json fields.
func (p *AppPrefs) UnmarshalJSON(data []byte) error {
	type prefs AppPrefs
	in := struct {
		*prefs
		Base *prefs `json:"base"`
	}{prefs: (*prefs)(p)}
	if err := json.Unmarshal(data, &in); err != nil {
		return err
	}
	p.Base = (*AppPrefs)(in.Base)
	return nil
}

const (
	DefaultCheckIntervalHours = 24
	MaxCheckIntervalHours     = 720
)

// DefaultAppPrefs matches the historical built-in behavior.
func DefaultAppPrefs() AppPrefs {
	return AppPrefs{UpdateChannel: "stable", AutoUpdate: true, AutoCheck: true, CheckIntervalHours: DefaultCheckIntervalHours, UsageEnabled: true, UsagePercentMode: "left", UsageResetMode: "countdown", UsageShowExtra: true, UsageShowResets: true, Language: "system", Theme: "system", CLIEnabled: true}
}

// Normalize clamps a parsed prefs value into the accepted range.
func NormalizeAppPrefs(in AppPrefs) AppPrefs {
	out := in
	out.Base = nil
	if out.UpdateChannel != "rc" {
		out.UpdateChannel = "stable"
	}
	if out.CheckIntervalHours < 1 || out.CheckIntervalHours > MaxCheckIntervalHours {
		out.CheckIntervalHours = DefaultCheckIntervalHours
	}
	if out.UsagePercentMode != "left" && out.UsagePercentMode != "used" {
		out.UsagePercentMode = "left"
	}
	if out.UsageResetMode != "countdown" && out.UsageResetMode != "exact" {
		out.UsageResetMode = "countdown"
	}
	if out.Language != "zh-CN" && out.Language != "en" {
		out.Language = "system"
	}
	if out.Theme != "light" && out.Theme != "dark" {
		out.Theme = "system"
	}
	return out
}

// ReadAppPrefs loads app.json, falling back to defaults when the file is
// missing or damaged.
func ReadAppPrefs(root string) AppPrefs {
	body, err := os.ReadFile(filepath.Join(root, "app.json"))
	if err != nil {
		return DefaultAppPrefs()
	}
	prefs := DefaultAppPrefs()
	if err := json.Unmarshal(body, &prefs); err != nil {
		return DefaultAppPrefs()
	}
	return NormalizeAppPrefs(prefs)
}

func mergedValue[T comparable](base, edit, current T) T {
	if base == edit {
		return current
	}
	return edit
}

// Merge applies only edited fields to the latest preferences under the writer's lock.
func (in AppPrefs) Merge(current AppPrefs) AppPrefs {
	b := in.Base
	if b == nil {
		return in
	}
	current.UpdateChannel = mergedValue(b.UpdateChannel, in.UpdateChannel, current.UpdateChannel)
	current.AutoUpdate = mergedValue(b.AutoUpdate, in.AutoUpdate, current.AutoUpdate)
	current.AutoCheck = mergedValue(b.AutoCheck, in.AutoCheck, current.AutoCheck)
	current.CheckIntervalHours = mergedValue(b.CheckIntervalHours, in.CheckIntervalHours, current.CheckIntervalHours)
	current.UsageEnabled = mergedValue(b.UsageEnabled, in.UsageEnabled, current.UsageEnabled)
	current.UsagePercentMode = mergedValue(b.UsagePercentMode, in.UsagePercentMode, current.UsagePercentMode)
	current.UsageResetMode = mergedValue(b.UsageResetMode, in.UsageResetMode, current.UsageResetMode)
	current.UsageShowExtra = mergedValue(b.UsageShowExtra, in.UsageShowExtra, current.UsageShowExtra)
	current.UsageShowResets = mergedValue(b.UsageShowResets, in.UsageShowResets, current.UsageShowResets)
	current.UsageAlwaysShowPacing = mergedValue(b.UsageAlwaysShowPacing, in.UsageAlwaysShowPacing, current.UsageAlwaysShowPacing)
	current.Language = mergedValue(b.Language, in.Language, current.Language)
	current.Theme = mergedValue(b.Theme, in.Theme, current.Theme)
	current.Livestream = mergedValue(b.Livestream, in.Livestream, current.Livestream)
	current.SoundEnabled = mergedValue(b.SoundEnabled, in.SoundEnabled, current.SoundEnabled)
	return current
}

var prefsWriteMu sync.Mutex

// WriteAppPrefs also handles direct Runtime.Settings calls without a host callback.
func WriteAppPrefs(root string, in AppPrefs) error {
	prefsWriteMu.Lock()
	defer prefsWriteMu.Unlock()
	if in.Base != nil {
		in = in.Merge(ReadAppPrefs(root))
	}
	prefs := NormalizeAppPrefs(in)
	body, err := json.MarshalIndent(prefs, "", "  ")
	if err != nil {
		return WrapAppError(ErrCodeConfigWrite, "偏好无法编码", "", nil, err)
	}
	path := filepath.Join(root, "app.json")
	if err := writeAtomic(path, append(body, '\n')); err != nil {
		return WrapAppError(ErrCodeConfigWrite, "偏好无法保存", "", nil, err)
	}
	return nil
}
