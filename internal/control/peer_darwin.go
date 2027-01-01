package control

import "golang.org/x/sys/unix"

func matchesUnixPeer(fd, pid, uid int) bool {
	cred, err := unix.GetsockoptXucred(fd, unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	if err != nil || int(cred.Uid) != uid {
		return false
	}
	if pid == 0 {
		return true
	}
	peer, err := unix.GetsockoptInt(fd, unix.SOL_LOCAL, unix.LOCAL_PEERPID)
	return err == nil && peer == pid
}
