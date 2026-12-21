package signalcli

import (
	"io"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// stopGently closes signal-cli's input, after which it exits by itself: Windows has no
// SIGTERM. Without a window of its own it would also be stopped by Ctrl+C or by closing
// ours, before the last messages are delivered.
func stopGently(cmd *exec.Cmd, stdin io.Closer) {
	cmd.Cancel = stdin.Close
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}

// Windows closes this job when we are gone, however that happened, and stops what is in it.
// Otherwise signal-cli could live on, finishing an old request, and block the next start.
var job = sync.OnceValues(func() (windows.Handle, error) {
	h, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(h, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	return h, err
})

func endWithUs(cmd *exec.Cmd) error {
	j, err := job()
	if err != nil {
		return err
	}
	p, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(p)
	return windows.AssignProcessToJobObject(j, p)
}
