package dynrec

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"time"

	"bint/internal/gitrepo"
)

// EnvOff tắt mọi lượt làm mới nền khi đặt (bất kỳ giá trị khác rỗng).
const EnvOff = "BINT_DYNAMIC_RECORD_OFF"

// MaybeRefresh tách (không chờ) một tiến trình `bint test record --if-stale` ghi/làm mới bản ghi của lớp dynamic, nếu tới hạn thử lại, chưa có
// lượt nào đang chạy và cây làm việc chính sạch. Rẻ: chỉ đọc marker và thử khoá; việc kiểm tra bản ghi cũ và ghi nằm ở tiến trình con.
// ecos giới hạn các hệ sinh thái cần xét (rỗng: mọi hệ sinh thái có lớp dynamic). head là commit HEAD của root (rỗng: không biết): lượt trước
// xong ở commit khác thì làm mới sớm, không chờ hết cooldown (due). Cây bẩn (khác HEAD theo tiêu chí của bgraph, xem TreeClean) thì không tách
// và không ghi marker: lượt con sẽ chỉ nhận ErrDirty và ghi cooldown 15 phút, có thể chặn lượt đúng lúc ngay sau commit.
// Trả true khi đã tách tiến trình. Không bao giờ lỗi: làm mới nền chỉ là tối ưu.
func MaybeRefresh(ctx context.Context, root, stateDir string, ecos []string, head string) bool {
	if disabled(root, stateDir) {
		return false
	}
	return refresh(ctx, root, stateDir, ecos, head, false, spawnRecord)
}

// RefreshAfterCommit như MaybeRefresh nhưng cho đường "vừa commit": HEAD khác HEAD mà marker đã xét thì làm mới ngay, không chờ CooldownMoved
// (dueAfterCommit). Vẫn tôn trọng khoá (lượt đang chạy tự đuổi theo HEAD mới, xem RecordFollowing), cây sạch, EnvOff.
func RefreshAfterCommit(ctx context.Context, root, stateDir string, ecos []string, head string) bool {
	if disabled(root, stateDir) {
		return false
	}
	return refresh(ctx, root, stateDir, ecos, head, true, spawnRecord)
}

func disabled(root, stateDir string) bool {
	return root == "" || stateDir == "" || os.Getenv(EnvOff) != "" || isTestBinary()
}

// refresh là lõi của MaybeRefresh/RefreshAfterCommit; spawn tách tiến trình (thay được trong kiểm thử). Thứ tự kiểm từ rẻ đến đắt: marker,
// khoá, cây sạch (một lệnh git), rồi mới ghi marker và tách.
func refresh(ctx context.Context, root, stateDir string, ecos []string, head string, afterCommit bool, spawn func(root, stateDir string, args []string) bool) bool {
	// Nhiều task commit cùng lúc: đọc marker, kiểm, ghi marker và tách phải là một đoạn tuần tự, không thì cùng HEAD bị tách nhiều lần.
	unlock, ok := lockSpawn(ctx, stateDir)
	if !ok {
		return false
	}
	defer unlock()
	m := readMarker(stateDir)
	now := time.Now()
	if afterCommit {
		if !dueAfterCommit(m, head, now) {
			return false
		}
	} else if !due(m, head, now) {
		return false
	}
	// Khoá đang bị giữ: đã có lượt nền (hoặc `bint test record` tay) chạy.
	f, err := os.OpenFile(lockPath(stateDir), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return false
	}
	busy, lerr := tryLock(f)
	f.Close()
	if busy || lerr != nil {
		return false
	}
	if !TreeClean(ctx, root) {
		return false
	}
	args := []string{"test", "record", "--if-stale", "--wait-quiet", "--quiet", "--state-dir", stateDir}
	if len(ecos) > 0 {
		args = append(args, "--eco", strings.Join(ecos, ","))
	}
	// Đặt marker trước khi tách để các lần chọn song song/sau đó không tách thêm; lượt con ghi lại kết cục thật (Finish). Head là HEAD lúc tách
	// để lượt sau-commit cùng HEAD không tách đôi.
	writeMarker(stateDir, marker{LastRun: now, RetryAfter: now.Add(CooldownFail), Result: "started", Head: head})
	if !spawn(root, stateDir, args) {
		writeMarker(stateDir, m) // không tách được: trả marker cũ để lần sau thử lại
		return false
	}
	return true
}

// lockSpawn giành khoá của đoạn quyết định tách, chờ tối đa spawnWait (đoạn đó chỉ gồm vài thao tác tệp và một lệnh git status).
func lockSpawn(ctx context.Context, stateDir string) (unlock func(), ok bool) {
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		return nil, false
	}
	f, err := os.OpenFile(spawnLockPath(stateDir), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, false
	}
	for deadline := time.Now().Add(spawnWait); ; {
		busy, err := tryLock(f)
		if err == nil && !busy {
			return func() { f.Close() }, true
		}
		if err != nil || ctx.Err() != nil || time.Now().After(deadline) {
			f.Close()
			return nil, false
		}
		time.Sleep(20 * time.Millisecond)
	}
}

const spawnWait = 10 * time.Second

func spawnRecord(root, stateDir string, args []string) bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = root
	if lf, err := openLog(stateDir); err == nil {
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

// maxLog: nhật ký lớn hơn thì xoay sang .1 ở lần tách kế tiếp.
const maxLog = 1 << 20

// openLog mở nhật ký để nối thêm: lượt tách sau (cho HEAD khác, sẽ thua khoá) không được cắt nhật ký của lượt đang chạy. Xoay lỗi (Windows:
// tiến trình khác đang mở tệp) thì cứ nối tiếp.
func openLog(stateDir string) (*os.File, error) {
	p := logPath(stateDir)
	if fi, err := os.Stat(p); err == nil && fi.Size() >= maxLog {
		_ = os.Rename(p, p+".1")
	}
	return os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
}

// TreeClean báo cây làm việc ở root không khác HEAD theo đúng tiêu chí bgraph dùng để từ chối ghi (Index.Record: "differs from HEAD"): tệp đã
// theo dõi khác HEAD (sửa, xoá, đã stage), tệp chưa theo dõi không bị ignore; riêng bgraph.toml chưa theo dõi (cấu hình riêng máy) không tính.
// Tệp bị ignore không tính. Một lệnh git (status), không khoá index (--no-optional-locks) để không tranh với git khác. Lỗi git: coi là bẩn
// (không tách lượt nền khi không chắc).
func TreeClean(ctx context.Context, root string) bool {
	out, err := gitrepo.Run(ctx, root, "--no-optional-locks", "status", "--porcelain=v1", "-z", "--untracked-files=normal",
		"--ignore-submodules=none", "--no-renames")
	return err == nil && !dirtyStatus(out)
}

// dirtyStatus đọc đầu ra `git status --porcelain=v1 -z` (mỗi mục "XY <đường dẫn>" ngăn bằng NUL): có mục nào ngoài bgraph.toml chưa theo dõi
// (bgraph bỏ nó khỏi tập thay đổi, bgraph.go localRules) là bẩn.
func dirtyStatus(out string) bool {
	for _, e := range strings.Split(out, "\x00") {
		if e == "" || e == "?? bgraph.toml" {
			continue
		}
		return true
	}
	return false
}

func isTestBinary() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	exe = strings.ToLower(exe)
	return strings.HasSuffix(exe, ".test") || strings.HasSuffix(exe, ".test.exe")
}
