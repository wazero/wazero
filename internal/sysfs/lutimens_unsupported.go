//go:build !(windows || linux || darwin || freebsd || openbsd || dragonfly || solaris || aix)

package sysfs

import "github.com/tetratelabs/wazero/experimental/sys"

func lutimens(string, int64, int64) sys.Errno {
	return sys.ENOSYS
}
