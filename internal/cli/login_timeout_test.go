package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"akproxy/internal/control"
)

func TestLoginDeadlineDuringCallback(t *testing.T) {
	isolatedCLI(t)
	var submitted, cancelled atomic.Bool
	serveCLI(t, func(w http.ResponseWriter, r *http.Request) {
		var in control.Login
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			t.Error("missing login request")
			return
		}
		switch strings.TrimPrefix(r.URL.Path, control.Prefix) {
		case "login/start":
			fmt.Fprint(w, `{"session":"fixture"}`)
		case "login/status":
			fmt.Fprint(w, `{"phase":"callback"}`)
		case "login/complete":
			submitted.Store(true)
			<-r.Context().Done()
		case "login/cancel":
			cancelled.Store(in.Session == "fixture")
			fmt.Fprint(w, "true")
		default:
			t.Error("unexpected login path")
		}
	})
	raw := invoke(t, 1, "login", "claude", "--timeout", "1s", "--callback-url", "fixture-callback")
	if !submitted.Load() || !cancelled.Load() || !strings.Contains(raw, "LOGIN_EXPIRED") || strings.Contains(raw, "fixture-callback") {
		t.Fatalf("expected expired login and cancellation, got %q", raw)
	}
}
