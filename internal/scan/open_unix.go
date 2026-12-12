//go:build unix

package scan

import "golang.org/x/sys/unix"

// A file can be replaced with a FIFO or symlink between Lstat and open.
const regularOpenFlags = unix.O_NONBLOCK | unix.O_NOFOLLOW
