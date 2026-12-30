//go:build !windows

package desktop

import (
	"context"
	"time"

	sysproxy "github.com/mar0ls/go-sysproxy"
)

func nativeProxy() staticProxy {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cfg, _ := sysproxy.GetConfigContext(ctx)
	return staticProxy{HTTP: cfg.HTTP, HTTPS: cfg.HTTPS, SOCKS: cfg.SOCKS, NoProxy: cfg.NoProxy}
}
