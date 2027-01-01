package control

import (
	"net/http"
	"strings"

	"akproxy/internal/desktop"
)

// Only the owner-restricted IPC listener grants this capability. Never infer it
// from the request's Host, peer IP or forwarding headers.
type localTransport struct{}

func (h Handler) pluginState(r *http.Request, action string) (any, error) {
	if r.Context().Value(localTransport{}) != true {
		return nil, desktop.NewAppError(desktop.ErrCodeNotFound, "", "", nil)
	}
	return decode(r, func(in struct {
		Package string  `json:"package"`
		Enabled *bool   `json:"enabled"`
		Options *string `json:"options"`
		Auto    *bool   `json:"auto"`
	}) (any, error) {
		if strings.TrimSpace(in.Package) == "" {
			return nil, badRequest()
		}
		if action == "enable" {
			if in.Enabled == nil || in.Options != nil || in.Auto != nil {
				return nil, badRequest()
			}
		} else if in.Enabled != nil || in.Options == nil || in.Auto == nil {
			return nil, badRequest()
		}
		s, err := h.Runtime.Plugins()
		if err != nil {
			return nil, desktop.PluginError(err)
		}
		if action == "enable" {
			err = s.Enable(r.Context(), in.Package, *in.Enabled)
		} else {
			err = s.SaveSettings(r.Context(), in.Package, *in.Options, *in.Auto)
		}
		return true, desktop.PluginError(err)
	})
}
