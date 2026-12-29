//go:build !windows

package cli

import "errors"

func createDirJunction(target, link string) error {
	return errors.New("directory junctions are only supported on Windows")
}
