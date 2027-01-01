package control

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestHostRetainsLockUntilHandlerReturns(t *testing.T) {
	root := t.TempDir()
	h, err := Acquire(root, "server")
	if err != nil {
		t.Fatal(err)
	}
	entered, finish, closed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	if err := h.Serve(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-finish // Simulate a write which cannot be interrupted by closing its socket.
		respond(w, 200, true)
	})); err != nil {
		h.Release()
		t.Fatal(err)
	}
	c, err := Local(root)
	if err != nil {
		h.Close()
		h.Release()
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	requestDone := make(chan struct{})
	go func() {
		defer close(requestDone)
		_ = c.Call(ctx, "settings/apply", Settings{Reset: "service.debug"}, nil)
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		close(finish)
		h.Close()
		h.Release()
		t.Fatal("handler did not start")
	}
	go func() {
		h.Close()
		h.Release()
		close(closed)
	}()
	<-requestDone
	select {
	case <-closed:
		t.Error("host released its lock while a write was still active")
	case <-time.After(100 * time.Millisecond):
	}
	if other, err := Acquire(root, "desktop"); err == nil {
		other.Release()
		t.Error("second host admitted during a write")
	}
	close(finish)
	select {
	case <-closed:
	case <-ctx.Done():
		t.Fatal("host did not release after handler returned")
	}
	next, err := Acquire(root, "desktop")
	if err != nil {
		t.Fatal(err)
	}
	next.Release()
}
