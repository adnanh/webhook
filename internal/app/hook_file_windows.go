//go:build windows && !hub

package app

import (
	"errors"
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func preserveHookFileMetadata(f *os.File, _ os.FileInfo, path string) error {
	const flags = windows.OWNER_SECURITY_INFORMATION | windows.GROUP_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, flags)
	if err != nil {
		return err
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return err
	}
	group, _, err := sd.Group()
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(f.Name(), windows.SE_FILE_OBJECT, flags|windows.PROTECTED_DACL_SECURITY_INFORMATION, owner, group, dacl, nil)
}
func replaceHookFile(from, to string, exists bool) error {
	return replaceHookFileChecked(from, to, exists, nil)
}

func replaceHookFileChecked(from, to string, exists bool, check func() error) error {
	if !exists {
		return os.Rename(from, to)
	}
	source, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	proc := windows.NewLazySystemDLL("kernel32.dll").NewProc("ReplaceFileW")
	// Readers and antivirus scanners may briefly hold a handle without delete
	// sharing. Retry only errors that leave both names intact; never delete the
	// original as a fallback or retry partial-move failures (1176/1177).
	deadline := time.Now().Add(500 * time.Millisecond)
	for {
		if check != nil {
			if err := check(); err != nil {
				return err
			}
		}
		result, _, callErr := proc.Call(uintptr(unsafe.Pointer(target)), uintptr(unsafe.Pointer(source)), 0, 0, 0, 0)
		if result != 0 {
			return nil
		}
		if (!errors.Is(callErr, windows.ERROR_SHARING_VIOLATION) && !errors.Is(callErr, windows.ERROR_UNABLE_TO_REMOVE_REPLACED)) || !time.Now().Before(deadline) {
			return callErr
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Lock files contain no configuration data and inherit the source directory ACL.
