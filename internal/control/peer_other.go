//go:build !windows && !linux && !darwin

package control

// Unsupported platforms cannot authenticate the connected peer.
func matchesUnixPeer(fd, pid, uid int) bool { return false }
