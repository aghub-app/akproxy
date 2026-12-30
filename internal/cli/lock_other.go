//go:build !windows && !unix

package cli

import "context"

func acquireFileLockContext(ctx context.Context, _ string) (func(), error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, interruptedError(ctx.Err())
	}
	return func() {}, nil
}
