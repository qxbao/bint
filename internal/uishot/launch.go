package uishot

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Mở trình duyệt trên máy bận (CI chạy -race, máy người dùng yếu) có thể chậm, treo hoặc sập lúc khởi động. Hạn chờ chỉ để chặn
// treo (ctx của người gọi vẫn cắt sớm hơn được); hỏng thì thử lại một lần với profile mới. Biến để kiểm thử rút ngắn.
var (
	// portTimeout là hạn chờ trình duyệt ghi DevToolsActivePort, mỗi lần thử.
	portTimeout = 60 * time.Second
	// handoffGrace: trình duyệt thoát với mã 0 trước khi mở cổng có thể đã giao việc cho tiến trình khác; chờ thêm chừng này.
	handoffGrace = 5 * time.Second
)

const (
	launchAttempts = 2
	stderrTailMax  = 4 << 10
)

type browserProc struct {
	cmd     *exec.Cmd
	profile string
	ws      *wsConn
	id      int

	stderr *tailBuffer
	exited chan struct{} // đóng khi cmd.Wait trả về
	werr   error         // chỉ đọc sau khi exited đóng
}

// launch mở trình duyệt và nối vào trang đầu tiên. Lỗi kèm phần cuối stderr của trình duyệt. Trên Linux, chỉ khi stderr báo không
// dựng được sandbox (Ubuntu 23.10+ chặn user namespace bằng AppArmor với bản Chrome/Chromium không có profile) mới thử lại với
// --no-sandbox; lỗi khác không bao giờ hạ sandbox.
func launch(ctx context.Context, path string) (*browserProc, error) {
	var extra []string
	if runtime.GOOS == "linux" {
		extra = append(extra, "--disable-dev-shm-usage") // /dev/shm nhỏ (container) làm trình duyệt sập
		if os.Geteuid() == 0 {
			extra = append(extra, "--no-sandbox") // Chrome từ chối chạy sandbox dưới root (container CI)
		}
	}
	noSandbox := false
	for attempt := 1; ; attempt++ {
		b, err := launchOnce(ctx, path, extra)
		if err == nil {
			return b, nil
		}
		var start *startError
		if errors.As(err, &start) || ctx.Err() != nil {
			return nil, err
		}
		if !noSandbox && runtime.GOOS == "linux" && sandboxFailed(err.Error()) {
			noSandbox = true
			extra = append(extra, "--no-sandbox")
			attempt-- // đổi cấu hình, không tính là thử lại
			continue
		}
		if attempt >= launchAttempts {
			return nil, fmt.Errorf("%w (đã thử %d lần)", err, attempt)
		}
	}
}

func sandboxFailed(msg string) bool { return strings.Contains(msg, "No usable sandbox") }

// startError: không chạy được tệp trình duyệt; thử lại vô ích.
type startError struct{ err error }

func (e *startError) Error() string { return e.err.Error() }
func (e *startError) Unwrap() error { return e.err }

func launchOnce(ctx context.Context, path string, extra []string) (*browserProc, error) {
	profile, err := os.MkdirTemp("", "bint-uishot-")
	if err != nil {
		return nil, &startError{err}
	}
	args := append(append([]string{}, extra...), "--headless=new", "--disable-gpu", "--hide-scrollbars", "--no-first-run",
		"--no-default-browser-check", "--disable-extensions", "--mute-audio", "--remote-debugging-port=0", "--user-data-dir="+profile, "about:blank")
	b := &browserProc{cmd: exec.Command(path, args...), profile: profile, stderr: &tailBuffer{}, exited: make(chan struct{})}
	b.cmd.Env = browserEnv()
	b.cmd.Stderr = b.stderr
	b.cmd.WaitDelay = 2 * time.Second // tiến trình con của trình duyệt còn giữ ống stderr không được làm Wait treo
	if err := b.cmd.Start(); err != nil {
		os.RemoveAll(profile)
		return nil, &startError{fmt.Errorf("mở trình duyệt %s: %w", path, err)}
	}
	go func() {
		b.werr = b.cmd.Wait()
		close(b.exited)
	}()
	if err := b.connect(ctx); err != nil {
		b.close() // chờ Wait xong nên stderr đã đủ
		if tail := b.stderr.String(); tail != "" {
			err = fmt.Errorf("%w; stderr của trình duyệt:\n%s", err, tail)
		}
		return nil, err
	}
	return b, nil
}

func (b *browserProc) connect(ctx context.Context) error {
	port, err := b.waitPort(ctx)
	if err != nil {
		return err
	}
	wsURL, err := pageWS(ctx, port)
	if err != nil {
		return err
	}
	dctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	b.ws, err = dialWS(dctx, wsURL)
	return err
}

// waitPort đọc cổng DevTools mà trình duyệt ghi vào DevToolsActivePort của profile (cổng 0 = hệ điều hành chọn, không đụng cổng khác).
// Trình duyệt thoát sớm thì báo ngay, không chờ hết hạn.
func (b *browserProc) waitPort(ctx context.Context) (int, error) {
	deadline := time.Now().Add(portTimeout)
	exited := b.exited
	var exitErr error
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(filepath.Join(b.profile, "DevToolsActivePort")); err == nil {
			line, _, _ := strings.Cut(string(data), "\n")
			if p, err := strconv.Atoi(strings.TrimSpace(line)); err == nil && p > 0 {
				return p, nil
			}
		}
		if exitErr != nil {
			return 0, exitErr
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-exited:
			exited = nil
			if b.werr != nil {
				exitErr = fmt.Errorf("trình duyệt thoát trước khi mở cổng DevTools: %w", b.werr) // đọc tệp cổng thêm một lần rồi mới trả
			} else if d := time.Now().Add(handoffGrace); d.Before(deadline) {
				deadline = d
			}
		case <-time.After(100 * time.Millisecond):
		}
	}
	if exited == nil {
		return 0, errors.New("trình duyệt thoát (mã 0) mà không mở cổng DevTools")
	}
	return 0, fmt.Errorf("trình duyệt không mở cổng DevTools sau %s", portTimeout)
}

// tailBuffer giữ stderrTailMax byte cuối được ghi vào.
type tailBuffer struct {
	mu sync.Mutex
	b  []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if n := len(t.b) - stderrTailMax; n > 0 {
		t.b = append(t.b[:0], t.b[n:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(strings.ToValidUTF8(string(t.b), ""))
}
