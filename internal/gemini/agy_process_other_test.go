//go:build !windows

package gemini

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"syscall"
	"testing"
	"time"
)

func assertAGYTestChildExited(t *testing.T, conn net.Conn, pid int) {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var buf [1]byte
	if _, err := conn.Read(buf[:]); !errors.Is(err, io.EOF) {
		t.Fatalf("descendant %d kept connection open: %v", pid, err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("descendant %d still alive: kill(0) = %v", pid, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestReadAGYTierReapsDescendantsOnLinger(t *testing.T) {
	addr, children := startAGYTreeListener(t)
	t.Setenv("QUOSPARR_TEST_AGY_TREE", "child")
	t.Setenv("QUOSPARR_TEST_AGY_TREE_ADDR", addr)
	path := fakeAGY(t, `
[ "$*" = "acp" ] || exit 2
[ "${AGY_CLI_DISABLE_AUTO_UPDATE}" = "true" ] || exit 3
"`+os.Args[0]+`" -test.run=^TestAGYProcessTreeHelper$ >/dev/null 2>&1 &
IFS= read -r line || exit 4
printf '%s\n' '{"jsonrpc":"2.0","id":1,"result":`+acpInitWithTier+`}'
IFS= read -r line || exit 5
printf '%s\n' '`+acpAuthUltra+`'
exec /bin/sleep 30`)

	tier, err := ReadAGYTier(context.Background(), path, acpMethodPersonal)
	if err != nil || tier.Kind != TierUltra {
		t.Fatalf("tier = %+v, err = %v", tier, err)
	}
	child := waitAGYTestChild(t, children)
	assertAGYTestChildExited(t, child.conn, child.pid)
}
