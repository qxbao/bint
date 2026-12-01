//go:build windows

package dynrec

import (
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"

	"bint/internal/fslock"
)

// detachCmd tách tiến trình khỏi nhóm của cha: không nhận Ctrl+C của cha, sống sau khi cha thoát, không hiện cửa sổ.
// KHÔNG dùng DETACHED_PROCESS: tiến trình không có console thì mỗi tiến trình console con của nó (go.exe, git.exe… do bgraph record chạy
// song song) tự mở một cửa sổ console mới, hàng chục cửa sổ nháy lên. CREATE_NO_WINDOW cho nó một console ẩn mà các con kế thừa
// (và DETACHED_PROCESS đi kèm sẽ vô hiệu hoá CREATE_NO_WINDOW).
func detachCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW, HideWindow: true}
}

func tryLock(f *os.File) (bool, error) { return fslock.Try(f, true) }
