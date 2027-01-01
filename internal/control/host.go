// Package control serves the same host operations over local IPC and the
// authenticated Server management port.
package control

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"akproxy/internal/desktop"
	"github.com/gofrs/flock"
)

type discovery struct {
	AppName   string    `json:"appName"`
	Mode      string    `json:"mode"`
	PID       int       `json:"pid"`
	Host      string    `json:"host"`
	StartedAt time.Time `json:"startedAt"`
	Endpoint  string    `json:"endpoint"`
}

func rootHash(root string) string {
	sum := sha256.Sum256([]byte(root))
	return fmt.Sprintf("%x", sum[:6])
}

type Host struct {
	lock   *flock.Flock
	file   string
	owner  discovery
	server *http.Server

	closeOnce sync.Once
	mu        sync.Mutex
	closing   bool
	active    sync.WaitGroup
}

func Acquire(root, mode string) (*Host, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	lock := flock.New(filepath.Join(root, ".akproxy.lock"), flock.SetPermissions(0600))
	ok, err := lock.TryLock()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, desktop.NewAppError("HOST_ALREADY_RUNNING", "Another akproxy host owns this directory", "", nil)
	}
	hostname, _ := os.Hostname()
	info := discovery{desktop.AppName(), mode, os.Getpid(), hostname, time.Now().UTC(), localEndpoint(root)}
	return &Host{lock: lock, file: filepath.Join(root, "runtime.json"), owner: info}, nil
}

func (h *Host) Serve(handler http.Handler) error {
	listener, err := listenLocal(h.owner.Endpoint)
	if err != nil {
		return err
	}
	if listener.Addr().Network() == "unix" {
		h.owner.Endpoint = listener.Addr().String()
	}
	data, err := json.Marshal(h.owner)
	if err == nil {
		tmp := h.file + "." + rand.Text()
		if err = writePrivate(tmp, data); err == nil {
			err = os.Rename(tmp, h.file)
			if err != nil {
				os.Remove(tmp)
			}
		}
	}
	if err != nil {
		listener.Close()
		return err
	}
	h.server = &http.Server{
		Handler: h.Guard(handler),
		BaseContext: func(net.Listener) context.Context {
			return context.WithValue(context.Background(), localTransport{}, true)
		},
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
	go h.server.Serve(listener)
	return nil
}

func readDiscovery(file string) (d discovery, err error) {
	data, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(data, &d)
	}
	return
}

func (h *Host) mine() bool {
	d, err := readDiscovery(h.file)
	return err == nil && d == h.owner
}

// Guard keeps both IPC and authenticated HTTP handlers inside the host lock.
func (h *Host) Guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h == nil {
			reject(w, http.StatusServiceUnavailable, desktop.ErrCodeAppNotReady)
			return
		}
		h.mu.Lock()
		if h.closing {
			h.mu.Unlock()
			reject(w, http.StatusServiceUnavailable, desktop.ErrCodeAppNotReady)
			return
		}
		h.active.Add(1)
		h.mu.Unlock()
		defer h.active.Done()
		next.ServeHTTP(w, r)
	})
}

func (h *Host) Close() {
	h.closeOnce.Do(h.shutdown)
}

func (h *Host) shutdown() {
	h.mu.Lock()
	h.closing = true
	h.mu.Unlock()
	if h.server != nil {
		if h.mine() {
			os.Remove(h.file)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if h.server.Shutdown(ctx) != nil {
			h.server.Close()
		}
	}
	// Closing a connection does not stop a handler already committing state.
	h.active.Wait()
}

// Release only after the proxy and all writers have shut down.
func (h *Host) Release() {
	h.Close()
	_ = h.lock.Unlock()
}
