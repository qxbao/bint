package cli_test

import (
	"encoding/json"
	"strings"
	"testing"

	"bint/internal/testutil"
)

// task set --worktree/--shared đổi chế độ cô lập của phiếu chưa sửa mã; task new/set cảnh báo phạm vi chồng nhau.
func TestTaskSetIsolationAndScopeOverlapE2E(t *testing.T) {
	testutil.Isolate(t)
	asHuman(t)
	root := testutil.NewRepo(t, map[string]string{"go.mod": "module demo\n", "a.go": "package a\n"})
	if out, code := run(t, root, "", "init", "--no-hooks"); code != 0 {
		t.Fatalf("init: %d\n%s", code, out)
	}
	newTask := func(goal string, args ...string) (id, out string) {
		t.Helper()
		out = exec2(t, root, append([]string{"task", "new", "--shared", goal}, args...)...)
		const p = "Tác vụ "
		i := strings.Index(out, p)
		if i < 0 {
			t.Fatalf("không thấy ID:\n%s", out)
		}
		rest := out[i+len(p):]
		return rest[:strings.Index(rest, ":")], out
	}
	isolation := func(id string) string {
		t.Helper()
		var m map[string]any
		if err := json.Unmarshal([]byte(exec2(t, root, "task", "show", id, "--json")), &m); err != nil {
			t.Fatal(err)
		}
		return m["isolation"].(string)
	}

	a, _ := newTask("sửa phần lõi", "--allow", "internal/cli/**")
	idB, outB := newTask("sửa lệnh task", "--allow", "internal/cli/task.go")
	if !strings.Contains(outB, "Phạm vi chồng với tác vụ "+a) || !strings.Contains(outB, "chạy song song có thể xung đột khi land hoặc chờ khoá") {
		t.Fatalf("task new phải cảnh báo chồng phạm vi:\n%s", outB)
	}
	_, outC := newTask("sửa tài liệu", "--allow", "docs/**")
	if strings.Contains(outC, "Phạm vi chồng") {
		t.Fatalf("phạm vi không chồng không được cảnh báo:\n%s", outC)
	}
	if s := exec2(t, root, "task", "show", a); !strings.Contains(s, "Phạm vi chồng với tác vụ") {
		t.Fatalf("task show phải nêu chồng phạm vi:\n%s", s)
	}
	if s := exec2(t, root, "run", "status", a); !strings.Contains(s, "Phạm vi chồng với tác vụ") {
		t.Fatalf("run status phải nêu chồng phạm vi:\n%s", s)
	}

	// Cờ loại trừ nhau (mã 2), phiếu không đổi.
	if out, code := run(t, root, "", "task", "set", a, "--worktree", "--shared"); code != 2 || !strings.Contains(out, "loại trừ nhau") {
		t.Fatalf("--worktree --shared: mã %d\n%s", code, out)
	}
	if got := isolation(a); got != "shared" {
		t.Fatalf("isolation = %s", got)
	}

	// shared → worktree rồi về lại shared (chưa dựng worktree).
	out := exec2(t, root, "task", "set", a, "--worktree")
	if !strings.Contains(out, "cô lập: shared → worktree") || isolation(a) != "worktree" {
		t.Fatalf("set --worktree:\n%s", out)
	}
	if out := exec2(t, root, "task", "set", a, "--worktree"); !strings.Contains(out, "đã ở chế độ worktree") {
		t.Fatalf("đặt lại cùng chế độ:\n%s", out)
	}
	out = exec2(t, root, "task", "set", a, "--shared", "--json")
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil || m["isolation"] != "shared" {
		t.Fatalf("set --shared --json: %v\n%s", err, out)
	}
	// Kèm sửa phiếu trong một lệnh.
	out = exec2(t, root, "task", "set", a, "--worktree", "--goal", "sửa phần lõi (đổi)")
	if !strings.Contains(out, "sửa phần lõi (đổi)") || isolation(a) != "worktree" {
		t.Fatalf("set --worktree --goal:\n%s", out)
	}

	// Phiếu đã bắt đầu (in_progress): từ chối, nêu lý do.
	exec2(t, root, "task", "status", a, "in_progress")
	if out, code := run(t, root, "", "task", "set", a, "--shared"); code == 0 || !strings.Contains(out, "đang in_progress") || !strings.Contains(out, "created, planned") {
		t.Fatalf("in_progress phải bị từ chối: mã %d\n%s", code, out)
	}
	if got := isolation(a); got != "worktree" {
		t.Fatalf("isolation phải giữ nguyên: %s", got)
	}

	// Phiếu kia huỷ: không còn cảnh báo.
	exec2(t, root, "task", "status", a, "cancelled")
	if s := exec2(t, root, "task", "show", "--json", idB); strings.Contains(s, "Phạm vi chồng") {
		t.Fatalf("phiếu đã huỷ không tính:\n%s", s)
	}
}
