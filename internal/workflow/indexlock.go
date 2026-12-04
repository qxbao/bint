package workflow

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// indexLockWait là thời gian bước tự commit chờ index.lock của git khác (phiếu chạy song song, agent, IDE) biến mất.
var indexLockWait = 30 * time.Second

// waitIndexUnlocked chờ tới khi <gitDir>/index.lock biến mất, tối đa indexLockWait. Khoá còn thì trả lỗi nêu đường dẫn
// và cách gỡ. Không tự xoá khoá: không phân biệt được khoá của một git đang chạy với khoá do git bị giết giữa chừng
// bỏ lại, xoá nhầm khoá đang giữ làm hỏng lệnh git kia (cùng lý do với fslock, không thu hồi khoá theo phỏng đoán).
func waitIndexUnlocked(ctx context.Context, gitDir string) error {
	deadline := time.Now().Add(indexLockWait)
	for {
		note := indexLockNote(gitDir)
		if note == "" {
			return nil
		}
		if !time.Now().Before(deadline) || ctx.Err() != nil {
			return fmt.Errorf("%s", note)
		}
		select {
		case <-ctx.Done():
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// indexLockNote mô tả <gitDir>/index.lock nếu đang tồn tại, không thì "".
func indexLockNote(gitDir string) string {
	lock := filepath.Join(gitDir, "index.lock")
	fi, err := os.Stat(lock)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%s còn tồn tại (từ %s): một lệnh git khác đang ghi index, hoặc git bị giết giữa chừng đã bỏ lại khoá;"+
		" nếu không còn tiến trình git nào chạy trên repo thì xoá tệp đó rồi commit tay", lock, fi.ModTime().Format("2006-01-02 15:04:05"))
}

// retryOnIndexLock chạy run; lỗi do index.lock đang bị giữ thì chờ khoá nhả (waitIndexUnlocked) rồi chạy lại một lần.
// Lỗi cuối vẫn do khoá thì nối thêm mô tả khoá để người dùng biết cách gỡ.
func retryOnIndexLock(ctx context.Context, gitDir string, run func() (string, error)) (string, error) {
	out, err := run()
	if err == nil || !strings.Contains(out+err.Error(), "index.lock") {
		return out, err
	}
	if waitIndexUnlocked(ctx, gitDir) == nil {
		if out, err = run(); err == nil || !strings.Contains(out+err.Error(), "index.lock") {
			return out, err
		}
	}
	if note := indexLockNote(gitDir); note != "" {
		err = fmt.Errorf("%w (%s)", err, note)
	}
	return out, err
}
