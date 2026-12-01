//go:build windows

package dynrec

import (
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"

	"bint/internal/fslock"
)

// detachCmd tách tiến trình khỏi console và nhóm của cha: không hiện cửa sổ, không nhận Ctrl+C của cha, sống sau khi cha thoát.
func detachCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW,
		HideWindow: true}
}

func tryLock(f *os.File) (bool, error) { return fslock.Try(f, true) }
