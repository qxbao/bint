package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"bint/internal/iso"
	"bint/internal/state"
	"bint/internal/task"
	"bint/internal/workflow"
)

// DefaultGCMinAge là tuổi tối thiểu (tính theo lần sửa mới nhất trong cây) để gc xoá một mục lạ: mục mới hơn có thể
// đang được agent dùng (cache build của lượt đang chạy).
const DefaultGCMinAge = 24 * time.Hour

// StateGCOptions điều khiển StateGC.
type StateGCOptions struct {
	DryRun bool
	// Foreign: xoá cả mục lạ (không do Bint tạo) cũ hơn MinAge. Chỉ người dùng (CLI kiểm); mặc định chỉ liệt kê.
	Foreign bool
	MinAge  time.Duration
	now     func() time.Time
}

// GCWorktree là một worktree mồ côi gc đã xét.
type GCWorktree struct {
	Path   string `json:"path"`
	TaskID string `json:"task_id,omitempty"`
	Reason string `json:"reason"`
	Bytes  int64  `json:"bytes"`
	// Remove: được chọn để gỡ (cùng nhánh bint/<id>); false thì Blocked nêu lý do giữ.
	Remove  bool     `json:"remove"`
	Blocked string   `json:"blocked,omitempty"`
	Actions []string `json:"actions,omitempty"`
	Err     string   `json:"error,omitempty"`
}

// GCForeign là một mục lạ trong thư mục trạng thái: không thuộc bố cục của Bint (state.Known*Entry).
type GCForeign struct {
	Path    string    `json:"path"`
	Scope   string    `json:"scope"` // base | root | runtime
	Bytes   int64     `json:"bytes"`
	ModTime time.Time `json:"mod_time"`
	Remove  bool      `json:"remove"`
	Note    string    `json:"note,omitempty"` // lý do giữ
	Err     string    `json:"error,omitempty"`
}

// StateGCReport là kết quả StateGC. Freed là số byte đã (hoặc sẽ, khi DryRun) giải phóng.
type StateGCReport struct {
	StateDir  string       `json:"state_dir"`
	DryRun    bool         `json:"dry_run"`
	Worktrees []GCWorktree `json:"worktrees"`
	Foreign   []GCForeign  `json:"foreign"`
	Freed     int64        `json:"freed"`
}

// StateGC dọn thư mục trạng thái của repository ở dir: gỡ worktree mồ côi xoá được an toàn (cùng điều kiện với
// doctor fix: tác vụ đã kết thúc, không còn tệp chưa commit hay commit chưa gộp) và liệt kê mục lạ; o.Foreign thì
// xoá cả mục lạ cũ hơn o.MinAge. Mục lạ được tìm ngay dưới <Root>, <Root>/runtime và — khi state.dir là mặc định —
// thư mục gốc chung chứa trạng thái mọi repository.
func StateGC(ctx context.Context, dir string, o StateGCOptions) (StateGCReport, error) {
	if o.now == nil {
		o.now = time.Now
	}
	if o.MinAge <= 0 {
		o.MinAge = DefaultGCMinAge
	}
	ws, err := OpenWorkspace(ctx, dir, true)
	if err != nil {
		return StateGCReport{}, err
	}
	rep := StateGCReport{StateDir: ws.Paths.Root, DryRun: o.DryRun, Worktrees: []GCWorktree{}, Foreign: []GCForeign{}}
	var errs []error

	env := &workflow.Env{Root: ws.Repo.Toplevel, Tasks: task.NewStore(ws.Paths.Runtime)}
	orphans, err := env.OrphanWorktrees(ctx)
	if err != nil {
		errs = append(errs, err)
	}
	for _, g := range orphans {
		w := GCWorktree{Path: g.Path, TaskID: g.TaskID, Reason: g.Reason}
		w.Bytes, _ = treeUsage(g.Path)
		if berr := orphanFixBlocker(ctx, env, g); berr != nil {
			w.Blocked = berr.Error()
		} else {
			w.Remove = true
			if !o.DryRun {
				acts, rerr := removeOrphanWorktree(ctx, env, g)
				w.Actions = acts
				if rerr != nil {
					w.Err = rerr.Error()
					errs = append(errs, rerr)
				}
			}
			if w.Err == "" {
				rep.Freed += w.Bytes
			}
		}
		rep.Worktrees = append(rep.Worktrees, w)
	}

	type scope struct {
		name, dir string
		known     func(string) bool
	}
	scopes := []scope{
		{"root", ws.Paths.Root, state.KnownRootEntry},
		{"runtime", ws.Paths.Runtime, state.KnownRuntimeEntry},
	}
	if base, ok := defaultStateBase(ws.Paths); ok {
		scopes = append([]scope{{"base", base, func(n string) bool { return state.KnownBaseEntry(base, n) }}}, scopes...)
	}
	now := o.now()
	for _, s := range scopes {
		ents, err := os.ReadDir(s.dir)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
			}
			continue
		}
		for _, e := range ents {
			if s.known(e.Name()) {
				continue
			}
			p := filepath.Join(s.dir, e.Name())
			f := GCForeign{Path: p, Scope: s.name}
			var newest time.Time
			f.Bytes, newest = treeUsage(p)
			f.ModTime = newest
			switch {
			case !o.Foreign:
			case now.Sub(newest) < o.MinAge:
				f.Note = fmt.Sprintf("sửa gần đây (%s trước): có thể đang được dùng", now.Sub(newest).Round(time.Minute))
			default:
				f.Remove = true
				if !o.DryRun {
					if rerr := iso.RemoveTree(p); rerr != nil {
						f.Err = rerr.Error()
						errs = append(errs, fmt.Errorf("xoá %s: %w", p, rerr))
					}
				}
				if f.Err == "" {
					rep.Freed += f.Bytes
				}
			}
			rep.Foreign = append(rep.Foreign, f)
		}
	}
	sort.SliceStable(rep.Foreign, func(i, j int) bool { return rep.Foreign[i].Bytes > rep.Foreign[j].Bytes })
	return rep, errors.Join(errs...)
}

// defaultStateBase trả thư mục gốc chung (state.BaseDir) khi thư mục trạng thái của repository là mặc định
// (<base>/<repo-id>). state.dir tuỳ biến thì thư mục cha có thể là thư mục bất kỳ của người dùng: không quét.
func defaultStateBase(p state.Paths) (string, bool) {
	base, err := state.BaseDir()
	if err != nil {
		return "", false
	}
	if state.NormalizePath(filepath.Join(base, p.RepoID)) != state.NormalizePath(p.Root) {
		return "", false
	}
	return base, true
}

// treeUsage trả tổng kích thước tệp và lần sửa mới nhất trong cây p (không đi theo liên kết).
func treeUsage(p string) (int64, time.Time) {
	var size int64
	var newest time.Time
	_ = filepath.WalkDir(p, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		fi, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		if fi.Mode().IsRegular() {
			size += fi.Size()
		}
		if fi.ModTime().After(newest) {
			newest = fi.ModTime()
		}
		return nil
	})
	return size, newest
}
