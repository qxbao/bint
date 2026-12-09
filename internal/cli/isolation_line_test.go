package cli

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"bint/internal/task"
)

// Cảnh báo "cây này đang có tác vụ shared khác chưa kết thúc" (task show, run status) chỉ nêu tác vụ hiện vẫn chưa kết thúc: IsolationTasks là
// ảnh chụp lúc lập phiếu, tác vụ trong đó có thể đã done/cancelled hay không còn.
func TestIsolationLineListsOnlyLiveTasks(t *testing.T) {
	store := task.NewStore(t.TempDir())
	now := time.Now()
	mk := func(status string, i int) string {
		tk, err := store.Create(task.Ticket{Goal: "Phiếu " + status}, task.State{Status: status}, now.Add(time.Duration(i)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		return tk.State.ID
	}
	doneID, cancelledID, liveID := mk(task.StatusDone, 1), mk(task.StatusCancelled, 2), mk(task.StatusInProgress, 3)
	missing := "01MISSING0000000000000000"
	sharedWith := func(ids ...string) *task.Task {
		tk, err := store.Create(task.Ticket{Goal: "Phiếu đang xem"}, task.State{Classification: &task.Classification{
			Isolation: task.IsolationShared, IsolationReason: task.IsolationReasonUser, IsolationTasks: ids}}, now.Add(10*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		return tk
	}
	render := func(tk *task.Task) string {
		var b bytes.Buffer
		printIsolationLines(&b, "  ", tk, store)
		return b.String()
	}

	// Chỉ còn tác vụ đã kết thúc hoặc không còn: không in cảnh báo.
	if out := render(sharedWith(doneID, cancelledID, missing)); strings.Contains(out, "CẢNH BÁO") || strings.Contains(out, doneID) {
		t.Fatalf("tác vụ đã kết thúc không được nêu:\n%s", out)
	}
	// Lẫn tác vụ đang chạy: chỉ nêu đúng ID đó.
	out := render(sharedWith(doneID, liveID, cancelledID))
	if !strings.Contains(out, "CẢNH BÁO") || !strings.Contains(out, ": "+liveID+";") || strings.Contains(out, doneID) || strings.Contains(out, cancelledID) {
		t.Fatalf("phải nêu đúng tác vụ chưa kết thúc %s:\n%s", liveID, out)
	}
	// Lúc lập phiếu (task new) danh sách vốn mới: in nguyên ảnh chụp.
	var b bytes.Buffer
	tk := sharedWith(doneID)
	printIsolationLine(&b, "  ", tk, isolationTasks(tk))
	if !strings.Contains(b.String(), "CẢNH BÁO") || !strings.Contains(b.String(), doneID) {
		t.Fatalf("task new giữ nguyên danh sách:\n%s", b.String())
	}
}
