//go:build linux || darwin || freebsd || openbsd || dragonfly || solaris || aix

package sysfs

import (
	"golang.org/x/sys/unix"

	experimentalsys "github.com/tetratelabs/wazero/experimental/sys"
)

func lutimens(path string, atim, mtim int64) experimentalsys.Errno {
	var times [2]unix.Timespec
	if atim == experimentalsys.UTIME_OMIT {
		times[0] = unix.Timespec{Nsec: _UTIME_OMIT}
	} else {
		times[0] = unix.NsecToTimespec(atim)
	}
	if mtim == experimentalsys.UTIME_OMIT {
		times[1] = unix.Timespec{Nsec: _UTIME_OMIT}
	} else {
		times[1] = unix.NsecToTimespec(mtim)
	}
	return experimentalsys.UnwrapOSError(unix.UtimesNanoAt(unix.AT_FDCWD, path, times[:], unix.AT_SYMLINK_NOFOLLOW))
}
