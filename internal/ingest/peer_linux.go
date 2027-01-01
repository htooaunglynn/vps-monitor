package ingest

import "golang.org/x/sys/unix"

func peerMatches(fd int, uid uint32) bool {
	c, err := unix.GetsockoptUcred(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
	return err == nil && c.Uid == uid
}
