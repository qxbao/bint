package dynrec

// bgraph đọc HEAD và chụp cây ở ĐẦU lượt ghi, chạy test hàng phút tới hàng giờ rồi lưu bản ghi theo blob OID của ảnh chụp đó mà không kiểm
// lại. Cây chính đổi giữa chừng (task khác land, người sửa tệp) thì test đã chạy trên mã khác mã bản ghi khai. Vì vậy bgraph ghi vào tệp tạm
// (RecordOptions.Out), và bản ghi chỉ được nhập vào kho khi bản checkout còn nguyên như lúc bắt đầu.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/qxbao/bgraph"

	"bint/internal/gitrepo"
)

// ErrMoved: HEAD hoặc cây làm việc đổi trong lúc ghi, bản ghi của vòng đó bị bỏ.
var ErrMoved = errors.New("HEAD hoặc cây làm việc đổi trong lúc ghi nên bản ghi vừa chạy bị bỏ (ghi lại khi cây sạch và đứng yên)")

type recordFunc func(context.Context, *bgraph.Index, bgraph.RecordOptions) (bgraph.RecordSummary, error)

func bgraphRecord(ctx context.Context, ix *bgraph.Index, o bgraph.RecordOptions) (bgraph.RecordSummary, error) {
	return ix.Record(ctx, o)
}

// checkout là ảnh rẻ của bản checkout để biết nó có đổi giữa hai thời điểm.
type checkout struct {
	head string
	// reflog: kích thước logs/HEAD; commit, merge, reset, checkout đều nối thêm, nên bắt được cả HEAD đi rồi quay lại.
	reflog int64
	status string
}

func readCheckout(ctx context.Context, root string) (c checkout, err error) {
	if c.head, err = gitrepo.Run(ctx, root, "rev-parse", "HEAD"); err != nil {
		return c, err
	}
	p, err := gitrepo.Run(ctx, root, "rev-parse", "--git-path", "logs/HEAD")
	if err != nil {
		return c, err
	}
	if p = filepath.FromSlash(strings.TrimSpace(p)); !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	if fi, err := os.Stat(p); err == nil {
		c.reflog = fi.Size()
	}
	c.status, err = gitrepo.Run(ctx, root, "--no-optional-locks", "status", "--porcelain=v1", "-z", "--untracked-files=normal",
		"--ignore-submodules=none", "--no-renames")
	return c, err
}

// unchanged báo bản checkout còn như before: cùng HEAD, không có hoạt động HEAD, và cây sạch (allowDirty: cùng danh sách thay đổi như lúc đầu).
// Không đọc được thì coi là đã đổi.
func unchanged(ctx context.Context, root string, before checkout, allowDirty bool) bool {
	now, err := readCheckout(ctx, root)
	if err != nil || now.head != before.head || now.reflog != before.reflog {
		return false
	}
	if allowDirty {
		return now.status == before.status
	}
	return !dirtyStatus(now.status)
}

func storePath(stateDir, eco string) string { return filepath.Join(stateDir, "dynamic", eco+".jsonl") }

// seedStaging chép kho hiện có của eco (rỗng: mọi hệ) vào tệp tạm, để Resume của bgraph vẫn thấy bản ghi còn đúng.
func seedStaging(stateDir, eco, staging string) error {
	ecos := Ecos
	if eco != "" {
		ecos = []string{eco}
	}
	var all []byte
	for _, e := range ecos {
		b, err := os.ReadFile(storePath(stateDir, e))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if len(all) > 0 && all[len(all)-1] != '\n' {
			all = append(all, '\n')
		}
		all = append(all, b...)
	}
	if len(all) == 0 {
		if err := os.Remove(staging); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	return os.WriteFile(staging, all, 0o644)
}

// recordGuarded chạy một lượt ghi của một hệ sinh thái vào tệp tạm rồi chỉ nhập vào kho khi bản checkout còn nguyên như before; đổi thì
// ErrMoved và kho không bị đụng tới. Người gọi giữ khoá của lượt ghi nên chỉ có một người dùng tệp tạm.
func recordGuarded(ctx context.Context, ix *bgraph.Index, o Options, before checkout, opt bgraph.RecordOptions) (bgraph.RecordSummary, error) {
	staging := filepath.Join(o.StateDir, "dynamic-staging.jsonl")
	if err := seedStaging(o.StateDir, opt.Eco, staging); err != nil {
		return bgraph.RecordSummary{}, err
	}
	defer os.Remove(staging)
	opt.Out = staging
	record := o.record
	if record == nil {
		record = bgraphRecord
	}
	sum, err := record(ctx, ix, opt)
	if err != nil && strings.Contains(err.Error(), "differs from HEAD") {
		return sum, ErrDirty
	}
	// ctx bị huỷ vẫn phải kiểm: bgraph đã lưu phần xong được, và phần đó chỉ dùng được khi checkout không đổi.
	if !unchanged(context.WithoutCancel(ctx), o.Root, before, o.AllowDirty) {
		return bgraph.RecordSummary{}, ErrMoved
	}
	if sum.Recorded == 0 {
		sum.Store = ""
		return sum, err
	}
	_, warn, ierr := ix.ImportRecords(staging)
	sum.Warnings = append(sum.Warnings, warn...)
	var paths []string
	for _, e := range sum.Ecos {
		if slices.Contains(Ecos, e) {
			paths = append(paths, storePath(o.StateDir, e))
		}
	}
	sum.Store = strings.Join(paths, ", ")
	if ierr != nil {
		return sum, errors.Join(err, ierr)
	}
	return sum, err
}
