//go:build !windows && !unix

package cli

func acquireFileLock(string) (func(), error) {
	return func() {}, nil
}
