// Package plugins implements the trusted, in-process Magpie backend.
package plugins

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"

	"akproxy/internal/plugins/bridge"
	"ekesti.dev/scarf"
)

// Code is also the entire externally visible error. Native exceptions, JS
// values, URLs and request data never go to a log, event or proxy error.
type Code string

func (c Code) Error() string { return string(c) }

const (
	Missing            Code = "plugin_engine_missing"
	ABI                Code = "plugin_engine_abi"
	Invalid            Code = "plugin_invalid"
	Denied             Code = "plugin_denied"
	Failed             Code = "plugin_failed"
	Storage            Code = "plugin_storage"
	Conflict           Code = "plugin_conflict"
	Unavailable        Code = "plugin_unavailable"
	NotPublished       Code = "plugin_not_published"
	DownloadFailed     Code = "plugin_download_failed"
	VerificationFailed Code = "plugin_verification_failed"
	Timeout            Code = "plugin_timeout"
)

func code(err error) Code {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return Timeout
	}
	if c, ok := err.(Code); ok {
		return c
	}
	return Failed
}

func bind(path string) (*bridge.Library, error) {
	if !filepath.IsAbs(path) {
		return nil, Missing
	}
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, Missing
		}
		return nil, Storage
	}
	lib, err := bridge.Open(scarf.WithPath(path), scarf.WithSHA256(engineDigest()))
	if err != nil {
		return nil, ABI
	}
	return lib, nil
}

// CheckEngine exercises the same lazy loader, ABI and JS turn as an installed
// plugin, without opening any user state or executing a third-party package.
func CheckEngine() error {
	ctx := context.Background()
	vm, err := openVM(ctx, `() => String(6 * 7)`)
	if err != nil {
		return err
	}
	defer vm.close()
	if result, err := vm.send(ctx, 1, ""); err != nil || result != "42" {
		return Failed
	}
	return nil
}

var engineMu sync.Mutex
var loadedEngine *bridge.Library
var enginePath = EnginePath // overridden only by tests before first use
var nextID atomic.Uint64

// Keep one native image for the process lifetime. A failed cache preparation
// must leave the next plugin operation free to try again.
func engine() (*bridge.Library, error) {
	engineMu.Lock()
	defer engineMu.Unlock()
	if loadedEngine != nil {
		return loadedEngine, nil
	}
	path, err := enginePath()
	if err != nil {
		return nil, err
	}
	lib, err := bind(path)
	if err != nil {
		return nil, err
	}
	loadedEngine = lib
	return lib, nil
}

type command struct {
	ctx   context.Context
	op    int32
	input string
	reply chan result
}
type result struct {
	data string
	err  error
}
type vm struct {
	jobs chan command
	done chan struct{}
}

func openVM(ctx context.Context, src string) (*vm, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	lib, err := engine()
	if err != nil {
		return nil, err
	}
	v := &vm{make(chan command), make(chan struct{})}
	go v.run(lib, nextID.Add(1))
	if _, err = v.send(ctx, 0, src); err != nil {
		v.close()
		return nil, err
	}
	return v, nil
}
func (v *vm) run(l *bridge.Library, id uint64) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(v.done)
	defer l.Turn(id, 2, "")
	for req := range v.jobs {
		finished := make(chan struct{})
		stop := context.AfterFunc(req.ctx, func() { l.Turn(id, 3, ""); close(finished) })
		data, err := l.Turn(id, req.op, req.input)
		if err != nil {
			err = Failed
		}
		if !stop() {
			<-finished
		}
		if req.ctx.Err() != nil {
			err = req.ctx.Err()
		}
		req.reply <- result{data, err}
		if err != nil {
			return
		}
	}
}
func (v *vm) send(ctx context.Context, op int32, input string) (string, error) {
	req := command{ctx, op, input, make(chan result, 1)}
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-v.done:
		return "", Unavailable
	case v.jobs <- req:
	}
	r := <-req.reply
	return r.data, r.err
}
func (v *vm) close() { close(v.jobs); <-v.done }
