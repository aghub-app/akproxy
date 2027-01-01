//go:build linux || darwin

package control

import (
	"encoding/json"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestVerifyUnixConnectionBeforeWrite(t *testing.T) {
	t.Setenv("TMPDIR", "/tmp")
	root := filepath.Join(t.TempDir(), strings.Repeat("p", 105))
	h := startIPC(t, root)
	client, err := Local(root)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.Call(t.Context(), "ping", nil, nil); err != nil {
		t.Fatal(err)
	}
	client.Close()
	var sent atomic.Bool
	ctx := httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{
		WroteHeaders: func() { sent.Store(true) },
	})
	if err := os.Chmod(h.owner.Endpoint, 0660); err != nil {
		t.Fatal(err)
	}
	if err := client.Call(ctx, "ping", nil, nil); err == nil || sent.Load() {
		t.Fatal("reconnect ignored changed permissions")
	}
	if err := os.Chmod(h.owner.Endpoint, 0600); err != nil {
		t.Fatal(err)
	}
	wrong := h.owner
	wrong.PID++
	raw, err := json.Marshal(wrong)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	other, err := Local(root)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := other.Call(ctx, "ping", nil, nil); err == nil || sent.Load() {
		t.Fatal("connection accepted a different peer PID")
	}
}
