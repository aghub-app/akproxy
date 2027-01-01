//go:build !server

package main

import (
	"context"
	"testing"
	"time"

	"akproxy/internal/desktop"
)

func TestDesktopNotificationDoesNotBlockHostShutdown(t *testing.T) {
	for _, event := range []string{"server:status", "login:done"} {
		t.Run(event, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			queue := make(chan func(), 1)
			returned := make(chan struct{})
			called := make(chan string, 1)
			emit := desktopEvents(ctx, func(f func()) { queue <- f }, func(name string, _ any) { called <- name })
			go func() {
				emit(event, desktop.Status{Running: true})
				close(returned)
			}()
			select {
			case <-returned:
			case <-time.After(2 * time.Second):
				t.Fatal("host request waited for the UI thread")
			}
			if len(queue) != 1 || len(called) != 0 {
				t.Fatal("notification was not dispatched asynchronously")
			}
			(<-queue)()
			if len(called) != 1 || <-called != event {
				t.Fatal("live notification lost")
			}
			emit(event, desktop.Status{})
			cancel()
			(<-queue)()
			if len(called) != 0 {
				t.Fatal("queued notification touched a stopped UI")
			}
		})
	}
}
