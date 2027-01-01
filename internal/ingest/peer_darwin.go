package ingest

import "golang.org/x/sys/unix"

func peerMatches(fd int, uid uint32) bool {
	c, err := unix.GetsockoptXucred(fd, unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	return err == nil && c.Uid == uid
}
