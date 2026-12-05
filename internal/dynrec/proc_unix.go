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

// backgroundNice là độ nhường (nice) của lượt nền: nhường CPU cho kiểm chứng và người dùng; tiến trình con (go test, git...) kế thừa.
const backgroundNice = 10

// lowerPriority hạ ưu tiên tiến trình đã Start của cmd. Lỗi bị bỏ qua (chỉ là tối ưu). Tiến trình con đẻ ra trước lúc này (khoảng vài ms đầu,
// khi mới khởi động) vẫn ở mức cũ, nhưng lượt nền chưa chạy test trong khoảng đó.
func lowerPriority(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Setpriority(syscall.PRIO_PROCESS, cmd.Process.Pid, backgroundNice)
	}
}
