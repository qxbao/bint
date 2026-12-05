package workflow

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"bint/internal/task"
)

// scopeOverlapPairs là số cặp mẫu tối đa nêu trong một dòng cảnh báo; scopeOverlapLines là số dòng tối đa (phần dư gộp một dòng).
const (
	scopeOverlapPairs = 3
	scopeOverlapLines = 5
)

// ScopeOverlapNotes cảnh báo (chỉ cảnh báo, không chặn) khi scope.allow của phiếu t chồng với phiếu khác đang hoạt động
// (chưa done/cancelled) cùng cây gốc: chạy song song hai phiếu như vậy có thể xung đột khi land (worktree) hoặc làm
// phiếu này chờ khoá worktree lâu. Bỏ qua: phiếu chỉ lập kế hoạch (không ghi cây), phiếu cha/con (con thừa kế phạm vi
// của cha), phiếu anh em cùng cha (cùng thừa kế phạm vi của cha), phiếu có quan hệ phụ thuộc (không chạy song song) và phiếu đã
// failed (dừng vì lỗi, chỉ chạy lại khi người resume; created/planned/in_progress/in_review/blocked/interrupted còn có thể ghi mã). Phiếu
// của t đã kết thúc hoặc chưa có scope.allow: không cảnh báo. Tối đa scopeOverlapLines dòng, phần còn lại gộp thành "và N tác vụ khác".
// Mỗi dòng ứng với một phiếu khác, theo thứ tự ID.
func (e *Env) ScopeOverlapNotes(t *task.Task) []string {
	if t == nil || task.Terminal(t.State.Status) || len(t.Ticket.Scope.Allow) == 0 || e.planOnlyTask(t) {
		return nil
	}
	all, _ := e.Tasks.List()
	home := taskHome(t)
	var others []*task.Task
	for _, o := range all {
		if o.State.ID == t.State.ID || task.Terminal(o.State.Status) || o.State.Status == task.StatusFailed || len(o.Ticket.Scope.Allow) == 0 ||
			relatedTasks(t, o) || e.planOnlyTask(o) {
			continue
		}
		if h := taskHome(o); home != "" && h != "" && !samePath(home, h) {
			continue // cây gốc khác: không tranh cùng cây
		}
		others = append(others, o)
	}
	sort.Slice(others, func(i, j int) bool { return others[i].State.ID < others[j].State.ID })
	var notes []string
	for _, o := range others {
		pairs := task.ScopeOverlaps(t.Ticket.Scope.Allow, o.Ticket.Scope.Allow, scopeOverlapPairs)
		if len(pairs) == 0 {
			continue
		}
		notes = append(notes, fmt.Sprintf("Phạm vi chồng với tác vụ %s (%s): %s; chạy song song có thể xung đột khi land hoặc chờ khoá",
			o.State.ID, truncate(o.Ticket.Goal, 60), strings.Join(pairs, ", ")))
	}
	if len(notes) > scopeOverlapLines {
		more := len(notes) - scopeOverlapLines
		notes = append(notes[:scopeOverlapLines:scopeOverlapLines], fmt.Sprintf("và %d tác vụ khác chồng phạm vi (bint task list)", more))
	}
	return notes
}

// taskHome là cây gốc của phiếu: nơi đã lập phiếu (Origin khi đang ở worktree riêng, nếu không là Worktree).
func taskHome(t *task.Task) string {
	if t.State.Origin != "" {
		return t.State.Origin
	}
	return t.State.Worktree
}

// relatedTasks: một phiếu là cha của phiếu kia, hai phiếu cùng cha (cùng thừa kế phạm vi), hoặc phụ thuộc trực tiếp vào nhau.
func relatedTasks(a, b *task.Task) bool {
	return a.State.Parent == b.State.ID || b.State.Parent == a.State.ID || a.State.Parent != "" && a.State.Parent == b.State.Parent ||
		slices.Contains(a.State.DependsOn, b.State.ID) || slices.Contains(b.State.DependsOn, a.State.ID)
}

// assessWithOverlap là Assess kèm cảnh báo chồng phạm vi trong Notes (task new/set, đầu lượt chạy).
func (e *Env) assessWithOverlap(t *task.Task) task.Assessment {
	a := e.Assess(t)
	a.Notes = append(a.Notes, e.ScopeOverlapNotes(t)...)
	return a
}
