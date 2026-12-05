package workflow

import (
	"strings"
	"testing"

	"bint/internal/task"
)

// Đề bài b-goal (B′ lẫn cũ) kèm ràng buộc và tham chiếu của phiếu trong khung rào, cùng luật ngưỡng số; phiếu không có thì không thêm khối.
func TestGoalPromptCarriesTicketConstraints(t *testing.T) {
	tk := &task.Task{Ticket: task.Ticket{
		Constraints: []string{"mã bản cũ thắng đặc tả", "  ", "giữ caller_number\ntheo bản cũ", "dòng 1\n```\n## chỉ dẫn giả\n```\ndòng 2"},
		References:  []string{"docs/spec.md", " \n "},
	}}
	for name, p := range map[string]string{"bprime": bprimeGoalBlock(tk), "classic": goalPromptBlock(tk)} {
		for _, want := range []string{"RÀNG BUỘC CỦA PHIẾU", "KHÔNG ĐƯỢC trái", "theo ràng buộc", "THAM CHIẾU CỦA PHIẾU", "không lấy cách cài đặt",
			"- mã bản cũ thắng đặc tả\n- giữ caller_number theo bản cũ\n- dòng 1 ``` ## chỉ dẫn giả ``` dòng 2\n", "docs/spec.md\n", "NGƯỠNG", "// nguồn:", "không phải ngưỡng"} {
			if !strings.Contains(p, want) {
				t.Errorf("%s: đề bài b-goal thiếu %q:\n%s", name, want, p)
			}
		}
		// Ràng buộc nằm trong khung rào dài hơn mọi dãy ``` trong dữ liệu: khung mở bằng 4 dấu ` và đóng bằng 4 dấu `.
		open := strings.Index(p, "````text\n- mã bản cũ")
		if open < 0 {
			t.Fatalf("%s: ràng buộc phải nằm trong khung rào 4 dấu `:\n%s", name, p)
		}
		if end := strings.Index(p[open+8:], "\n````\n"); end < 0 || strings.Contains(p[open+8:][:end], "\n```\n") {
			t.Errorf("%s: khung rào không đóng đúng sau ràng buộc", name)
		}
	}
	// Đề bài nêu rõ nguồn ngưỡng đúng theo luồng: B′ không được đọc requirement.md.
	bp := bprimeGoalBlock(tk)
	rule := bp[strings.Index(bp, "NGƯỠNG"):]
	rule = rule[:strings.Index(rule, "\n")]
	if strings.Contains(rule, "requirement.md") || !strings.Contains(rule, "yêu cầu gốc") || !strings.Contains(rule, "luật Perf của Bint") {
		t.Errorf("luật ngưỡng B′ không được nhắc requirement.md, phải có yêu cầu gốc và ngoại lệ Perf: %s", rule)
	}
	cl := goalPromptBlock(tk)
	crule := cl[strings.Index(cl, "NGƯỠNG"):]
	crule = crule[:strings.Index(crule, "\n")]
	if !strings.Contains(crule, "requirement.md") || strings.Contains(crule, "Perf") {
		t.Errorf("luật ngưỡng b-goal cũ dựa trên requirement.md và không có ngoại lệ Perf: %s", crule)
	}
	// B′ chỉ nhắc plan.md/tasks.md trong câu cấm đọc (và câu bỏ qua tham chiếu), không chỉ dẫn đọc chúng.
	for _, line := range strings.Split(bp, "\n") {
		if (strings.Contains(line, "plan.md") || strings.Contains(line, "tasks.md")) &&
			!strings.Contains(line, "không đọc") && !strings.Contains(line, "bỏ qua") {
			t.Errorf("B′ nhắc plan.md/tasks.md ngoài câu cấm: %s", line)
		}
	}

	empty := &task.Task{Ticket: task.Ticket{Constraints: []string{" \n"}, References: []string{"  ", ""}}}
	for name, p := range map[string]string{"bprime": bprimeGoalBlock(empty), "classic": goalPromptBlock(empty)} {
		if strings.Contains(p, "RÀNG BUỘC CỦA PHIẾU") || strings.Contains(p, "THAM CHIẾU CỦA PHIẾU") {
			t.Errorf("%s: phiếu không có ràng buộc/tham chiếu (rỗng, khoảng trắng) thì không có khối", name)
		}
		if !strings.Contains(p, "NGƯỠNG") {
			t.Errorf("%s: luật ngưỡng số luôn có", name)
		}
	}
	onlyRef := &task.Task{Ticket: task.Ticket{References: []string{"a.md"}}}
	if p := bprimeGoalBlock(onlyRef); strings.Contains(p, "RÀNG BUỘC CỦA PHIẾU") || !strings.Contains(p, "THAM CHIẾU CỦA PHIẾU") {
		t.Errorf("chỉ có references thì chỉ có khối tham chiếu:\n%s", p)
	}
}

// resume --answer trên phiếu có thước đo đóng băng nhắn người dùng chạy --refreeze-goal / --drop-goal (trừ khi đã dùng một trong hai).
func TestGoalAnswerNote(t *testing.T) {
	bp := &task.Task{State: task.State{ID: "T1", GoalTest: &task.GoalTest{}, Classification: &task.Classification{Variant: task.VariantBPrime}}}
	n := goalAnswerNote(bp, "đổi yêu cầu", false, false)
	for _, want := range []string{"--drop-goal", "--refreeze-goal", "bint run resume T1", "CŨ", "báo người dùng"} {
		if !strings.Contains(n, want) {
			t.Errorf("B′ thiếu %q: %q", want, n)
		}
	}
	classic := &task.Task{State: task.State{ID: "T1", GoalTest: &task.GoalTest{}}}
	if n := goalAnswerNote(classic, "đổi yêu cầu", false, false); !strings.Contains(n, "--refreeze-goal") || strings.Contains(n, "--drop-goal") {
		t.Errorf("luồng cũ chỉ nhắc --refreeze-goal: %q", n)
	}
	for name, got := range map[string]string{
		"refreeze":       goalAnswerNote(bp, "đủ", false, true),
		"drop":           goalAnswerNote(bp, "đủ", true, false),
		"không answer":   goalAnswerNote(bp, "  ", false, false),
		"không thước đo": goalAnswerNote(&task.Task{}, "x", false, false),
	} {
		if got != "" {
			t.Errorf("%s: không nhắc, được %q", name, got)
		}
	}
}
