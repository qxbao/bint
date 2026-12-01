//go:build !windows

package dynrec

import (
	"os"
	"os/exec"
	"syscall"

	"bint/internal/fslock"
)

// detachCmd đặt tiến trình vào phiên riêng để sống sau khi tiến trình khởi động thoát.
func detachCmd(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

func tryLock(f *os.File) (bool, error) { return fslock.Try(f, true) }
