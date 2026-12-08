//go:build windows

package gemini

import (
	"errors"
	"net"
	"os/exec"
	"testing"

	"golang.org/x/sys/windows"
)

func assertAGYTestChildExited(t *testing.T, _ net.Conn, pid int) {
	t.Helper()
	process, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		// ERROR_INVALID_PARAMETER means the process already exited and was reaped.
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return
		}
		t.Fatalf("OpenProcess(%d): %v", pid, err)
	}
	defer windows.CloseHandle(process)
	event, err := windows.WaitForSingleObject(process, 2000)
	if err != nil || event != windows.WAIT_OBJECT_0 {
		t.Fatalf("descendant %d did not exit: event=%d err=%v", pid, event, err)
	}
}

func TestPrepareAGYProcessAttrPreservesHideConsoleWindow(t *testing.T) {
	cmd := exec.Command("cmd", "/c", "echo", "test")
	prepareAGYProcessAttr(cmd)
	if cmd.SysProcAttr == nil {
		t.Fatal("expected non-nil SysProcAttr")
	}
	if !cmd.SysProcAttr.HideWindow {
		t.Error("expected HideWindow to be true")
	}
	const createNoWindow = 0x08000000
	if cmd.SysProcAttr.CreationFlags&createNoWindow == 0 {
		t.Error("expected CREATE_NO_WINDOW to be preserved")
	}
	if cmd.SysProcAttr.CreationFlags&windows.CREATE_SUSPENDED == 0 {
		t.Error("expected CREATE_SUSPENDED to be set")
	}
}
