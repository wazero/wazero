//go:build linux || darwin || windows

package sysfs

import (
	"testing"
	"time"

	"github.com/tetratelabs/wazero/experimental/sys"
	socketapi "github.com/tetratelabs/wazero/internal/sock"
	"github.com/tetratelabs/wazero/internal/testing/require"
)

func TestTcpConnFile_Shutdown(t *testing.T) {
	tcp, peer := tcpConnPair(t)
	file := newTcpConn(tcp)

	require.EqualErrno(t, 0, file.Shutdown(socketapi.SHUT_RDWR))
	requireEOF(t, peer)
	// The connection is shut down, and not closed.
	require.NoError(t, tcp.SetDeadline(time.Time{}))

	_, errno := file.Write([]byte("wazero"))
	require.NotEqual(t, sys.Errno(0), errno)
}
