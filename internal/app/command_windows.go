//go:build windows && !hub

package app

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func configureCommandCancellation(_ *exec.Cmd) {}

// os/exec does not expose JOB_LIST. Use a suspended copy of this executable as
// the command's parent: it is created in the job using JOB_LIST and never runs
// application code. The business command inherits that job at creation through
// ParentProcess, with os/exec retaining argv, environment, pipes and cancellation.
func runHookCommand(cmd *exec.Cmd) error {
	job, err := newHookCommandJob()
	if err != nil {
		return err
	}
	defer windows.CloseHandle(job)
	parent, err := newHookJobParent(job)
	if err != nil {
		return fmt.Errorf("create command job parent: %w", err)
	}
	defer windows.CloseHandle(parent.Process)
	originalAttr := cmd.SysProcAttr
	attr := syscall.SysProcAttr{}
	if originalAttr != nil {
		attr = *originalAttr
	}
	if attr.ParentProcess != 0 || attr.Token != 0 || len(attr.AdditionalInheritedHandles) != 0 || attr.CreationFlags&(windows.CREATE_BREAKAWAY_FROM_JOB|windows.CREATE_SUSPENDED) != 0 {
		return fmt.Errorf("unsupported command process attributes")
	}
	attr.ParentProcess = syscall.Handle(parent.Process)
	// Service Ctrl+C drains commands first; it must not interrupt them directly.
	attr.CreationFlags |= windows.CREATE_NEW_PROCESS_GROUP
	cmd.SysProcAttr = &attr
	defer func() { cmd.SysProcAttr = originalAttr }()
	originalCancel := cmd.Cancel
	defer func() { cmd.Cancel = originalCancel }()
	if cmd.Cancel != nil {
		cmd.Cancel = func() error { return windows.TerminateJobObject(job, 1) }
	}
	return cmd.Run()
}

func newHookCommandJob() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, fmt.Errorf("create command job: %w", err)
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		windows.CloseHandle(job)
		return 0, fmt.Errorf("configure command job: %w", err)
	}
	return job, nil
}

func newHookJobParent(job windows.Handle) (*windows.ProcessInformation, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	path, err := windows.UTF16PtrFromString(executable)
	if err != nil {
		return nil, err
	}
	attributes, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return nil, err
	}
	defer attributes.Delete()
	// PROC_THREAD_ATTRIBUTE_JOB_LIST (Windows 10+), absent from x/sys v0.18.
	const jobList = 0x0002000d
	if err := attributes.Update(jobList, unsafe.Pointer(&job), unsafe.Sizeof(job)); err != nil {
		return nil, err
	}
	si := windows.StartupInfoEx{
		StartupInfo:             windows.StartupInfo{Cb: uint32(unsafe.Sizeof(windows.StartupInfoEx{})), Flags: windows.STARTF_USESHOWWINDOW, ShowWindow: windows.SW_HIDE},
		ProcThreadAttributeList: attributes.List(),
	}
	pi := &windows.ProcessInformation{}
	flags := uint32(windows.CREATE_SUSPENDED | windows.CREATE_NO_WINDOW | windows.EXTENDED_STARTUPINFO_PRESENT)
	if err := windows.CreateProcess(path, nil, nil, nil, false, flags, nil, nil, &si.StartupInfo, pi); err != nil {
		return nil, err
	}
	windows.CloseHandle(pi.Thread)
	return pi, nil
}
