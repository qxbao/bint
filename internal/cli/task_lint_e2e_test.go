package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bint/internal/testutil"
)

type lintJSON struct {
	TaskID          string                            `json:"task_id"`
	ContractVersion int                               `json:"contract_version"`
	Errors          []struct{ Code, Artifact string } `json:"errors"`
	Warnings        []struct{ Code, Artifact string } `json:"warnings"`
	OpenQuestions   []struct{ Code, Detail string }   `json:"open_questions"`
}

// jsonPart cắt phần JSON khỏi đầu ra trộn stdout+stderr (lỗi thoát in thêm một dòng).
func jsonPart(out string) []byte {
	i, j := strings.Index(out, "{"), strings.LastIndex(out, "}")
	if i < 0 || j < i {
		return []byte(out)
	}
	return []byte(out[i : j+1])
}

func newLintRepo(t *testing.T) string {
	t.Helper()
	testutil.Isolate(t)
	asHuman(t)
	root := testutil.NewRepo(t, map[string]string{"app.txt": "v1\n"})
	if out, code := run(t, root, "", "init", "--no-hooks"); code != 0 {
		t.Fatalf("init: %d\n%s", code, out)
	}
	return root
}

func newTaskID(t *testing.T, root string, args ...string) string {
	t.Helper()
	out, code := run(t, root, "", append([]string{"task", "new", "--json"}, args...)...)
	var r struct{ ID string }
	if code != 0 || json.Unmarshal(jsonPart(out), &r) != nil || r.ID == "" {
		t.Fatalf("task new: %d\n%s", code, out)
	}
	return r.ID
}

func writeDoc(t *testing.T, root, id, name, body string) {
	t.Helper()
	if out, code := run(t, root, body, "task", "write", id, name, "-"); code != 0 {
		t.Fatalf("task write %s: %d\n%s", name, code, out)
	}
}

// readDoc đọc artifact name của tác vụ id từ thư mục tác vụ (task show --json).
func readDoc(t *testing.T, root, id, name string) string {
	t.Helper()
	out, code := run(t, root, "", "task", "show", id, "--json")
	var r struct{ Dir string }
	if code != 0 || json.Unmarshal(jsonPart(out), &r) != nil || r.Dir == "" {
		t.Fatalf("task show: %d\n%s", code, out)
	}
	b, err := os.ReadFile(filepath.Join(r.Dir, name+".md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestTaskLint(t *testing.T) {
	root := newLintRepo(t)
	// Lint đầy đủ của luồng classic (B′ là mặc định và có lint gọn riêng).
	id := newTaskID(t, root, "--plan", "--variant", "classic", "--criteria", "app.txt chứa v2", "Thêm tính năng v2 cho app.txt")

	// v1 thiếu artifact: mã 1, JSON có mã lỗi ổn định và mảng rỗng (không null).
	out, code := run(t, root, "", "task", "lint", id, "--json")
	var r lintJSON
	if code != 1 || json.Unmarshal(jsonPart(out), &r) != nil || r.ContractVersion != 2 || len(r.Errors) != 3 || r.Errors[0].Code != "artifact_missing" {
		t.Fatalf("lint v1 lỗi: %d\n%s", code, out)
	}
	if !strings.Contains(out, `"warnings": []`) || !strings.Contains(out, `"open_questions": []`) {
		t.Fatalf("JSON phải chứa mảng rỗng:\n%s", out)
	}

	writeDoc(t, root, id, "requirement", "# Yêu cầu\n## Hiện trạng\n- app.txt: 1 tệp\n## Tiêu chí chấp nhận\n- [ ] AC-1: app.txt chứa v2\n## Câu hỏi mở\n- [ ] Q-1: giữ v1 không?\n")
	writeDoc(t, root, id, "plan", "# Kế hoạch\nSửa app.txt\n## Bề mặt bị ảnh hưởng\n- app.txt: AC-1\n## Giả định thay người dùng\nKhông có\n## Chiến lược thực thi\nChia lát: không — một nhóm\nKiểm tra mục tiêu độc lập (b-goal): có — đo từ ngoài\n")
	writeDoc(t, root, id, "tasks", "- [ ] TSK-1 [AC-1]: sửa app.txt — xong khi: chứa v2\n")
	// Câu hỏi mở: không phải lỗi cấu trúc nhưng vẫn thoát 1.
	out, code = run(t, root, "", "task", "lint", id, "--json")
	r = lintJSON{}
	if code != 1 || json.Unmarshal(jsonPart(out), &r) != nil || len(r.Errors) != 0 || len(r.OpenQuestions) != 1 {
		t.Fatalf("câu hỏi mở: %d\n%s", code, out)
	}
	writeDoc(t, root, id, "requirement", "# Yêu cầu\n## Hiện trạng\n- app.txt: 1 tệp\n## Tiêu chí chấp nhận\n- [ ] AC-1: app.txt chứa v2\n## Câu hỏi mở\n- [x] Q-1: giữ v1 không? — Trả lời: không\n")
	// Thiếu mục `## Kiểm tra mục tiêu`: chỉ cảnh báo goal_check_missing, không chặn (kể cả --strict), thoát 0.
	for _, extra := range [][]string{nil, {"--strict"}} {
		out, code := run(t, root, "", append([]string{"task", "lint", id, "--json"}, extra...)...)
		r = lintJSON{}
		if code != 0 || json.Unmarshal(jsonPart(out), &r) != nil || len(r.Errors) != 0 || !strings.Contains(out, "goal_check_missing") {
			t.Fatalf("thiếu kiểm tra mục tiêu chỉ cảnh báo %v: %d\n%s", extra, code, out)
		}
	}
	writeDoc(t, root, id, "requirement", "# Yêu cầu\n## Hiện trạng\n- app.txt: 1 tệp\n## Tiêu chí chấp nhận\n- [ ] AC-1: app.txt chứa v2\n## Kiểm tra mục tiêu\nTestApp: cài app.txt giả rồi quét, đạt khi chứa v2\n## Câu hỏi mở\n- [x] Q-1: giữ v1 không? — Trả lời: không\n")
	if out, code := run(t, root, "", "task", "lint", id); code != 0 || !strings.Contains(out, "✓") || strings.Contains(out, "goal_check_missing") {
		t.Fatalf("hợp lệ: %d\n%s", code, out)
	}
}

func TestTaskLintLegacyIsAdvisoryUnlessStrict(t *testing.T) {
	root := newLintRepo(t)
	id := newTaskID(t, root, "--no-plan", "Đổi app.txt")
	out, code := run(t, root, "", "task", "lint", id, "--json")
	var r lintJSON
	if code != 0 || json.Unmarshal(jsonPart(out), &r) != nil || r.ContractVersion != 0 || len(r.Errors) != 0 || len(r.Warnings) != 3 {
		t.Fatalf("v0 mặc định chỉ cảnh báo: %d\n%s", code, out)
	}
	out, code = run(t, root, "", "task", "lint", id, "--strict", "--json")
	r = lintJSON{}
	if code != 1 || json.Unmarshal(jsonPart(out), &r) != nil || len(r.Errors) != 3 {
		t.Fatalf("--strict trên v0: %d\n%s", code, out)
	}
	// Không ghi state.
	show, _ := run(t, root, "", "task", "show", id, "--json")
	if strings.Contains(show, "planning_contract_version") {
		t.Fatalf("lint không được đổi state:\n%s", show)
	}
}

// Mục 10–11 (phase 3): tiêu chí có nhãn "Tự động chọn…" không bị coi là placeholder; tiêu chí còn placeholder được cảnh báo ngay
// lúc task new; `--clear-criteria` không âm thầm xoá AC b-req chỉ thêm vào requirement.md; `--criteria-from-requirement` chép AC
// sang phiếu.
func TestTaskSetKeepsRequirementOnlyACs(t *testing.T) {
	root := newLintRepo(t)
	label := `nút "Tự động chọn…" hiện ở thanh công cụ`
	out, code := run(t, root, "", "task", "new", "--plan", "--criteria", "app.txt chứa v2", "--criteria", label, "--criteria", "hiện cảnh báo …", "Thêm tính năng v2 cho app.txt")
	if code != 0 || !strings.Contains(out, "tiêu chí 3 còn placeholder") || strings.Contains(out, "tiêu chí 2 còn placeholder") {
		t.Fatalf("task new phải cảnh báo đúng tiêu chí 3: %d\n%s", code, out)
	}
	id := newTaskID(t, root, "--plan", "--criteria", "app.txt chứa v2", "--criteria", label, "Thêm tính năng v2 cho app.txt")
	req := "# Yêu cầu\n## Tiêu chí chấp nhận\n- [ ] AC-1: app.txt chứa v2\n- [ ] AC-2: " + label + "\n- [ ] AC-3: giữ Spend & invest ngoài chế độ tự động\n## Câu hỏi mở\n"
	writeDoc(t, root, id, "requirement", req)
	writeDoc(t, root, id, "tasks", "- [ ] TSK-1 [AC-1, AC-2]: sửa app.txt — xong khi: chứa v2\n- [ ] TSK-2 [AC-3]: giữ — xong khi: ok\n")
	out, _ = run(t, root, "", "task", "lint", id, "--strict")
	if strings.Contains(out, "placeholder_text") || !strings.Contains(out, "--criteria-from-requirement") {
		t.Fatalf("lint: không được báo placeholder cho nhãn; lệch số tiêu chí phải gợi ý --criteria-from-requirement:\n%s", out)
	}

	out, code = run(t, root, "", "task", "set", id, "--clear-criteria", "--criteria", "app.txt chứa v2", "--criteria", "nút Tự động chọn hiện")
	if code == 0 || !strings.Contains(out, "AC-3: giữ Spend & invest") || !strings.Contains(out, "--drop-requirement-only") {
		t.Fatalf("--clear-criteria phải từ chối và liệt kê AC-3: %d\n%s", code, out)
	}
	if got := readDoc(t, root, id, "requirement"); got != req {
		t.Fatalf("requirement.md bị đổi dù bị từ chối:\n%s", got)
	}

	if out, code = run(t, root, "", "task", "set", id, "--criteria-from-requirement"); code != 0 {
		t.Fatalf("--criteria-from-requirement: %d\n%s", code, out)
	}
	if !strings.Contains(out, "Tiêu chí 3: giữ Spend & invest") {
		t.Fatalf("phiếu phải nhận AC-3:\n%s", out)
	}
	out, _ = run(t, root, "", "task", "lint", id, "--strict")
	if strings.Contains(out, "criterion_mismatch") || strings.Contains(out, "criteria_count_mismatch") || strings.Contains(out, "unknown_ac") {
		t.Fatalf("sau đồng bộ không còn lệch tiêu chí:\n%s", out)
	}
	if out, code = run(t, root, "", "task", "set", id, "--criteria-from-requirement", "--criteria", "x"); code != 2 {
		t.Fatalf("--criteria-from-requirement cùng --criteria là lỗi cách dùng: %d\n%s", code, out)
	}
}

// bint task set --criteria/--clear-criteria trên phiếu đã có artifact b-req tự đồng bộ AC/TSK:
// lint --strict qua ngay, không cần task write.
func TestTaskSetSyncsCriteriaThenLintPasses(t *testing.T) {
	root := newLintRepo(t)
	id := newTaskID(t, root, "--plan", "--criteria", "app.txt chứa v2", "Thêm tính năng v2 cho app.txt")
	writeDoc(t, root, id, "requirement", "# Yêu cầu\n## Hiện trạng\n- app.txt: 1 tệp\n## Tiêu chí chấp nhận\n- [ ] AC-1: app.txt chứa v2\n## Câu hỏi mở\n")
	writeDoc(t, root, id, "plan", "# Kế hoạch\nSửa app.txt\n## Bề mặt bị ảnh hưởng\n- app.txt: AC-1\n## Giả định thay người dùng\nKhông có\n## Chiến lược thực thi\nChia lát: không — một nhóm\nKiểm tra mục tiêu độc lập (b-goal): có — đo từ ngoài\n")
	writeDoc(t, root, id, "tasks", "- [ ] TSK-1 [AC-1]: sửa app.txt — xong khi: chứa v2\n")
	if out, code := run(t, root, "", "task", "lint", id, "--strict"); code != 0 {
		t.Fatalf("lint ban đầu: %d\n%s", code, out)
	}

	out, code := run(t, root, "", "task", "set", id, "--criteria", "app.txt có chú thích đầu tệp")
	if code != 0 || !strings.Contains(out, "đồng bộ tiêu chí") {
		t.Fatalf("task set phải in ghi chú đồng bộ: %d\n%s", code, out)
	}
	if out, code := run(t, root, "", "task", "lint", id, "--strict"); code != 0 {
		t.Fatalf("lint sau --criteria: %d\n%s", code, out)
	}

	out, code = run(t, root, "", "task", "set", id, "--clear-criteria", "--criteria", "một 1", "--criteria", "hai", "--criteria", "ba")
	if code != 0 {
		t.Fatalf("task set --clear-criteria: %d\n%s", code, out)
	}
	if out, code := run(t, root, "", "task", "lint", id, "--strict"); code != 0 {
		t.Fatalf("lint sau --clear-criteria: %d\n%s", code, out)
	}

	// Thu gọn 3 → 1: TSK [AC-1, AC-3]... được gỡ AC đã bỏ; TSK chỉ còn AC đã bỏ giữ và lint báo đúng dòng đó.
	writeDoc(t, root, id, "requirement", "# Yêu cầu\n## Tiêu chí chấp nhận\n- [ ] AC-1: một 1\n- [ ] AC-2: hai\n- [ ] AC-3: ba\n## Câu hỏi mở\n")
	writeDoc(t, root, id, "tasks", "- [ ] TSK-1 [AC-1, AC-3]: việc một — xong khi: một\n- [ ] TSK-2 [AC-2]: việc hai — xong khi: hai\n- [ ] TSK-3 [AC-3]: việc ba — xong khi: ba\n")
	out, code = run(t, root, "", "task", "set", id, "--clear-criteria", "--criteria", "một 1", "--criteria", "hai")
	if code != 0 || !strings.Contains(out, "đã gỡ AC-3 khỏi TSK-1") || !strings.Contains(out, "TSK-3") || !strings.Contains(out, "unknown_ac") {
		t.Fatalf("task set thu gọn phải in ghi chú: %d\n%s", code, out)
	}
	out, code = run(t, root, "", "task", "lint", id, "--strict")
	if code == 0 || !strings.Contains(out, "unknown_ac") || !strings.Contains(out, "TSK-3") || strings.Contains(out, "TSK-1 tham chiếu") {
		t.Fatalf("lint phải báo unknown_ac đúng TSK-3: %d\n%s", code, out)
	}
}
