package dynrec

import (
	"os"
	"os/exec"
	"strings"
	"time"
)

// EnvOff tắt mọi lượt làm mới nền khi đặt (bất kỳ giá trị khác rỗng).
const EnvOff = "BINT_DYNAMIC_RECORD_OFF"

// MaybeRefresh tách (không chờ) một tiến trình `bint test record --if-stale` ghi/làm mới bản ghi của lớp dynamic, nếu tới hạn thử lại và chưa có
// lượt nào đang chạy. Rẻ: chỉ đọc marker và thử khoá; việc kiểm tra bản ghi cũ và ghi nằm ở tiến trình con. ecos giới hạn các hệ sinh thái
// cần xét (rỗng: mọi hệ sinh thái có lớp dynamic). head là commit HEAD của root (rỗng: không biết): lượt trước xong ở commit khác thì làm mới
// sớm, không chờ hết cooldown (due). Trả true khi đã tách tiến trình. Không bao giờ lỗi: làm mới nền chỉ là tối ưu.
func MaybeRefresh(root, stateDir string, ecos []string, head string) bool {
	if root == "" || stateDir == "" || os.Getenv(EnvOff) != "" || isTestBinary() {
		return false
	}
	if !due(readMarker(stateDir), head, time.Now()) {
		return false
	}
	// Khoá đang bị giữ: đã có lượt nền (hoặc `bint test record` tay) chạy.
	_ = os.MkdirAll(stateDir, 0o755)
	f, err := os.OpenFile(lockPath(stateDir), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return false
	}
	busy, lerr := tryLock(f)
	f.Close()
	if busy || lerr != nil {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	args := []string{"test", "record", "--if-stale", "--quiet", "--state-dir", stateDir}
	if len(ecos) > 0 {
		args = append(args, "--eco", strings.Join(ecos, ","))
	}
	// Đặt marker trước khi tách để các lần chọn song song/sau đó không tách thêm; lượt con ghi lại kết cục thật (Finish).
	writeMarker(stateDir, marker{LastRun: time.Now(), RetryAfter: time.Now().Add(CooldownFail), Result: "started"})
	cmd := exec.Command(exe, args...)
	cmd.Dir = root
	if lf, err := os.Create(logPath(stateDir)); err == nil {
		cmd.Stdout, cmd.Stderr = lf, lf
		defer lf.Close()
	}
	detachCmd(cmd)
	if err := cmd.Start(); err != nil {
		return false
	}
	_ = cmd.Process.Release()
	return true
}

func isTestBinary() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	exe = strings.ToLower(exe)
	return strings.HasSuffix(exe, ".test") || strings.HasSuffix(exe, ".test.exe")
}
