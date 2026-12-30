package sysfs

import (
	"strings"
	"syscall"

	"github.com/tetratelabs/wazero/experimental/sys"
)

func utimens(path string, atim, mtim int64) sys.Errno {
	return chtimes(path, atim, mtim)
}

func lutimens(path string, atim, mtim int64) sys.Errno {
	if len(path) == 0 {
		return sys.ENOENT
	}
	pathp, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return sys.EINVAL
	}

	// Use FILE_FLAG_OPEN_REPARSE_POINT so CreateFile opens the symlink itself
	// instead of following it, and FILE_FLAG_BACKUP_SEMANTICS to also support
	// directories. FILE_WRITE_ATTRIBUTES is sufficient for SetFileTime and
	// works on read-only files, directories, and symlinks.
	attrs := uint32(syscall.FILE_FLAG_BACKUP_SEMANTICS | syscall.FILE_FLAG_OPEN_REPARSE_POINT)
	h, err := syscall.CreateFile(
		pathp,
		syscall.FILE_WRITE_ATTRIBUTES,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil,
		syscall.OPEN_EXISTING,
		attrs,
		0,
	)
	if err != nil {
		errno := sys.UnwrapOSError(err)
		if errno == sys.ENOTDIR && !strings.HasSuffix(path, "/") {
			errno = sys.ENOENT
		}
		return errno
	}
	defer syscall.CloseHandle(h)

	return sys.UnwrapOSError(futimens(uintptr(h), atim, mtim))
}

func futimens(fd uintptr, atim, mtim int64) error {
	// Per docs, zero isn't a valid timestamp as it cannot be differentiated
	// from nil. In both cases, it is a marker like sys.UTIME_OMIT.
	// See https://learn.microsoft.com/en-us/windows/win32/api/fileapi/nf-fileapi-setfiletime
	a, w := timespecToFiletime(atim, mtim)

	if a == nil && w == nil {
		return nil // both omitted, so nothing to change
	}

	// Attempt to get the stat by handle, which works for normal files
	h := syscall.Handle(fd)

	// Note: This returns ERROR_ACCESS_DENIED when the input is a directory.
	return syscall.SetFileTime(h, nil, a, w)
}

func timespecToFiletime(atim, mtim int64) (a, w *syscall.Filetime) {
	a = timespecToFileTime(atim)
	w = timespecToFileTime(mtim)
	return
}

func timespecToFileTime(tim int64) *syscall.Filetime {
	if tim == sys.UTIME_OMIT {
		return nil
	}
	ft := syscall.NsecToFiletime(tim)
	return &ft
}
