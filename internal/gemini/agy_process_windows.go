//go:build windows

package gemini

import (
	"context"
	"fmt"
	"os/exec"
	"sync"
	"unsafe"

	"github.com/licoy/quosparr/internal/platform"
	"golang.org/x/sys/windows"
)

var agyNTResumeProcess = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtResumeProcess")

func prepareAGYProcessAttr(cmd *exec.Cmd) {
	platform.HideConsoleWindow(cmd)
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED
}

// startAGYProcess starts cmd suspended while preserving HideConsoleWindow
// (HideWindow + CREATE_NO_WINDOW), assigns it to a non-breakaway
// KILL_ON_JOB_CLOSE Job Object, and then resumes it so no descendant can escape
// cleanup.
func startAGYProcess(ctx context.Context, cmd *exec.Cmd) (*agyProcess, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)),
		uint32(unsafe.Sizeof(limits)),
	); err != nil {
		_ = windows.CloseHandle(job)
		return nil, err
	}
	prepareAGYProcessAttr(cmd)
	if err = cmd.Start(); err != nil {
		_ = windows.CloseHandle(job)
		return nil, err
	}
	process, err := windows.OpenProcess(
		windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.PROCESS_SUSPEND_RESUME,
		false,
		uint32(cmd.Process.Pid),
	)
	if err == nil {
		defer windows.CloseHandle(process)
		err = windows.AssignProcessToJobObject(job, process)
	}
	if err == nil {
		status, _, _ := agyNTResumeProcess.Call(uintptr(process))
		if uint32(status) != 0 {
			err = fmt.Errorf("resume process status %d", uint32(status))
		}
	}
	if err != nil {
		_ = cmd.Process.Kill()
		_ = windows.CloseHandle(job)
		_ = cmd.Wait()
		return nil, err
	}
	var once sync.Once
	kill := func() {
		once.Do(func() {
			_ = windows.CloseHandle(job)
		})
	}
	return newAGYProcess(ctx, cmd, kill), nil
}
