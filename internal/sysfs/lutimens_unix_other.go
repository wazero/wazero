//go:build freebsd || openbsd || dragonfly || solaris || aix

package sysfs

import "golang.org/x/sys/unix"

const _UTIME_OMIT = unix.UTIME_OMIT
