package workflow

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bint/internal/task"
)

// Tác vụ shared đang giữ khoá ghi cây gốc (b-feat) và đã công bố ảnh chụp trước khi sửa: tác vụ worktree mới không chờ
// khoá mà dựng base từ ảnh chụp đó, nên không thấy tệp dở dang của bước đang chạy và chạy song song được.
func TestWorktreeBaseUsesPublishedTreeWhileRootLocked(t *testing.T) {
	h := newHarness(t).wtHarness()
	h.write("app.txt", "nguoi dung sua do\n") // thay đổi chưa commit có trước bước b-feat của tác vụ shared
	r := h.runner()
	tk := h.newDo(r, NewTaskOptions{})
	ctx := context.Background()

	before, err := WorktreeSnapshot(ctx, h.root)
	if err != nil {
		t.Fatal(err)
	}
	holder, err := AcquireLock(r.Tasks.Dir, h.root, "01SHARED b-feat", LockExclusive)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Release()
	holder.PublishTree(before)
	h.write("half.txt", "dang viet do\n") // tệp dở dang của b-feat shared, sau ảnh chụp

	seen := map[string]string{}
	h.behave = func(ctx context.Context, step string, e *Env, id string) error {
		if step == StepFeat {
			for _, f := range []string{"app.txt", "half.txt"} {
				if b, err := os.ReadFile(filepath.Join(e.Root, f)); err == nil {
					seen[f] = string(b)
				} else {
					seen[f] = "<không có>"
				}
			}
			holder.Release() // b-feat shared xong trước khi tác vụ worktree cần đưa về cây gốc
		}
		return featWrites(h, nil)(ctx, step, e, id)
	}
	res, err := r.Run(ctx, RunOptions{Workflow: StepDo, TaskRef: tk.State.ID, NoWait: true})
	if err != nil || res.Status != task.StatusDone {
		t.Fatalf("run: %+v %v", res, err)
	}
	if seen["app.txt"] != "nguoi dung sua do\n" || seen["half.txt"] != "<không có>" {
		t.Fatalf("worktree phải dựng từ ảnh chụp trước b-feat shared: %v", seen)
	}
	if !strings.Contains(strings.Join(res.Notes, "\n"), "01SHARED b-feat giữ khoá có quyền ghi") {
		t.Fatalf("thiếu ghi chú base lấy từ ảnh chụp của chủ khoá: %v", res.Notes)
	}
}

// Chủ khoá ghi không công bố ảnh chụp (bước khác b-feat, bản Bint cũ): giữ hành vi cũ, không tự chụp cây đang bị sửa.
func TestWorktreeBaseWaitsWithoutPublishedTree(t *testing.T) {
	h := newHarness(t).wtHarness()
	h.behave = featWrites(h, nil)
	r := h.runner()
	tk := h.newDo(r, NewTaskOptions{})
	holder, err := AcquireLock(r.Tasks.Dir, h.root, "01SHARED verify", LockExclusive)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Release()
	res, err := r.Run(context.Background(), RunOptions{Workflow: StepDo, TaskRef: tk.State.ID, NoWait: true})
	if err != nil || res.Status != task.StatusBlocked {
		t.Fatalf("muốn blocked vì khoá bận: %+v %v", res, err)
	}
	if got := loadTask(t, h, tk.State.ID); got.State.Origin != "" {
		t.Fatalf("không được tạo worktree khi chưa có base ổn định: %+v", got.State)
	}
}

// b-feat của tác vụ shared công bố ảnh chụp cây ngay trước khi agent sửa, suốt thời gian giữ khoá ghi.
func TestSharedFeatPublishesTreeWhileHoldingLock(t *testing.T) {
	h := newHarness(t)
	h.write("app.txt", "truoc b-feat\n")
	var published, owner, before string
	h.behave = func(ctx context.Context, step string, e *Env, id string) error {
		if step == StepFeat {
			published, owner = stableHolderTree(h.tasks.Dir, h.root)
			before, _ = WorktreeSnapshot(ctx, e.Root)
		}
		return featWrites(h, nil)(ctx, step, e, id)
	}
	r := h.runner()
	res, err := r.Run(context.Background(), RunOptions{Workflow: StepFeat, Request: "Thêm tính năng phiên bản v2 cho app.txt"})
	if err != nil || res.Status == task.StatusFailed {
		t.Fatalf("run: %+v %v", res, err)
	}
	if published == "" || published != before || !strings.HasSuffix(owner, " "+StepFeat) {
		t.Fatalf("b-feat phải công bố ảnh chụp trước khi sửa: tree=%q owner=%q, ảnh chụp lúc vào bước=%q", published, owner, before)
	}
	if tree, _ := stableHolderTree(h.tasks.Dir, h.root); tree != "" {
		t.Fatalf("hết bước thì không còn ảnh chụp công bố: %q", tree)
	}
}
