//go:build windows

package engine

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func validExecutable(path string, header []byte) bool {
	return strings.EqualFold(filepath.Ext(path), ".exe") && bytes.HasPrefix(header, []byte("MZ"))
}

// Assign the suspended process to the job before any engine code can start a
// worker. Closing the job also ends workers if the relay itself is terminated.
func startGroup(cmd *exec.Cmd) (func(), error) {
	job, e := windows.CreateJobObject(nil, nil)
	if e != nil {
		return nil, e
	}
	closeJob := func() { windows.CloseHandle(job) }
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, e = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); e != nil {
		closeJob()
		return nil, e
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_SUSPENDED}
	if e = cmd.Start(); e != nil {
		closeJob()
		return nil, e
	}
	if e = attach(job, uint32(cmd.Process.Pid)); e != nil {
		cmd.Process.Kill()
		closeJob()
		cmd.Wait()
		return nil, e
	}
	return closeJob, nil
}
func attach(job windows.Handle, pid uint32) error {
	proc, e := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, pid)
	if e != nil {
		return e
	}
	defer windows.CloseHandle(proc)
	if e = windows.AssignProcessToJobObject(job, proc); e != nil {
		return e
	}
	snapshot, e := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if e != nil {
		return e
	}
	defer windows.CloseHandle(snapshot)
	var entry windows.ThreadEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for e = windows.Thread32First(snapshot, &entry); e == nil; e = windows.Thread32Next(snapshot, &entry) {
		if entry.OwnerProcessID != pid {
			continue
		}
		thread, e := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, entry.ThreadID)
		if e != nil {
			return e
		}
		defer windows.CloseHandle(thread)
		_, e = windows.ResumeThread(thread)
		return e
	}
	return e
}
