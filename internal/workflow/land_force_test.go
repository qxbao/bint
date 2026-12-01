package workflow

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"bint/internal/task"
)

// land --force chỉ bỏ qua điều chặn trong danh sách cho phép tường minh (task.BlockerKind.Forceable): tiêu chí đã đánh
// dấu chưa đạt và lệnh kiểm chứng chưa được người xác nhận vẫn chặn, kể cả khi lần kiểm chứng cuối không qua.
func TestLandForceKeepsHardBlockers(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T) (*harness, *Runner, string) {
		h := newHarness(t).wtHarness()
		h.behave = featWrites(h, nil)
		r := h.runner()
		id := h.newDo(r, NewTaskOptions{}).State.ID
		if res, err := r.Run(ctx, RunOptions{Workflow: StepFeat, TaskRef: id}); err != nil || res.Status != task.StatusInReview {
			t.Fatalf("b-feat: %+v %v", res, err)
		}
		return h, r, id
	}
	land := func(t *testing.T, r *Runner, id string) error {
		t.Helper()
		_, err := r.Land(ctx, id, LandOptions{Force: true, Reason: "sự cố ngoài mã"})
		return err
	}
	t.Run("tiêu chí chưa đạt", func(t *testing.T) {
		_, r, id := setup(t)
		setCriteriaRaw(t, r, id, "app.txt ghi v2")
		if _, err := r.CheckCriterion(id, 1, false, "chưa xong"); err != nil {
			t.Fatal(err)
		}
		var nd *NotDoneError
		if err := land(t, r, id); !errors.As(err, &nd) || !strings.Contains(err.Error(), "tiêu chí 1 chưa đạt") {
			t.Fatalf("--force không được bỏ qua tiêu chí chưa đạt: %v", err)
		}
	})
	t.Run("lệnh kiểm chứng chưa xác nhận", func(t *testing.T) {
		_, r, id := setup(t)
		if _, err := r.Tasks.Update(id, time.Now(), func(tk *task.Task) error {
			tk.Ticket.Verify.Command = "echo lenh-la-chua-xac-nhan"
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		var nd *NotDoneError
		if err := land(t, r, id); !errors.As(err, &nd) || !strings.Contains(err.Error(), "chưa được người xác nhận") {
			t.Fatalf("--force không được bỏ qua lệnh chưa xác nhận: %v", err)
		}
	})
	// Đợt callbot A6: tệp bảo vệ vừa chặn land được ghi vào PendingPaths để `bint task approve <id>` (không cờ) duyệt
	// đúng danh sách người vừa thấy, kể cả khi lúc duyệt diff tính lại khác.
	t.Run("đường dẫn bảo vệ ghi PendingPaths", func(t *testing.T) {
		h, r, id := setup(t)
		root, err := r.Env.RootFor(loadTask(t, h, id))
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(root, "migrations", "001.sql")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("alter table x;\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		var nd *NotDoneError
		if _, err := r.Land(ctx, id, LandOptions{}); !errors.As(err, &nd) || !strings.Contains(err.Error(), "migrations/001.sql") {
			t.Fatalf("land phải bị chặn vì migrations/001.sql: %v", err)
		}
		if pp := loadTask(t, h, id).State.PendingPaths; !slices.Contains(pp, "migrations/001.sql") {
			t.Fatalf("land bị chặn phải ghi PendingPaths: %v", pp)
		}
	})
}
