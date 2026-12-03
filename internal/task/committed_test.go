package task

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// State.Committed chỉ của máy này: ghi bằng Annotate không đổi UpdatedAt, không vào bản chiếu bền; phiếu cũ không có nó vẫn nạp được.
func TestAnnotateCommittedKeepsUpdatedAtAndIsNotDurable(t *testing.T) {
	s := NewStore(t.TempDir())
	tk, err := s.Create(Ticket{Goal: "g"}, State{Status: StatusPlanned, Workflow: "b-do",
		Classification: &Classification{Commit: CommitAuto, CommitReason: CommitReasonDefault}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !tk.State.Classification.AutoCommit() || (Classification{}).AutoCommit() || (Classification{Commit: CommitOff}).AutoCommit() {
		t.Fatal("AutoCommit chỉ đúng với commit=auto (phiếu cũ rỗng = không commit)")
	}
	before := tk.State.UpdatedAt
	time.Sleep(1100 * time.Millisecond) // UpdatedAt tính theo giây
	rec := &CommitRecord{SHA: "abc123", At: "2026-12-03T10:00:00Z", Files: []string{"a.go"}}
	if _, err := s.Annotate(tk.State.ID, func(x *Task) error { x.State.Committed = rec; return nil }); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load(tk.State.ID)
	if err != nil || got.State.Committed == nil || got.State.Committed.SHA != "abc123" {
		t.Fatalf("nạp lại: %v %+v", err, got.State.Committed)
	}
	if got.State.UpdatedAt != before {
		t.Fatalf("Annotate không được đổi UpdatedAt: %s → %s", before, got.State.UpdatedAt)
	}
	b, _ := json.Marshal(ToDurable(got.State))
	if strings.Contains(string(b), "abc123") || strings.Contains(string(b), "committed") {
		t.Fatalf("Committed không được vào bản chiếu bền: %s", b)
	}
	// Phiếu cũ không có trường committed vẫn nạp được.
	p := filepath.Join(s.Dir, tk.State.ID, StateFile)
	raw, _ := os.ReadFile(p)
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || m["committed"] == nil {
		t.Fatalf("state.json phải có committed:\n%s", raw)
	}
	delete(m, "committed")
	old, _ := json.Marshal(m)
	if err := os.WriteFile(p, old, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err = s.Load(tk.State.ID); err != nil || got.State.Committed != nil {
		t.Fatalf("phiếu cũ: %v %+v", err, got.State.Committed)
	}
}
