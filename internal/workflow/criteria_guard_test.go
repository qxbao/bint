package workflow

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"bint/internal/task"
)

// reqWithExtraACs dựng requirement.md có AC-1..N theo tiêu chí của phiếu rồi thêm các AC chỉ b-req biết (task.yml chưa có).
func reqWithExtraACs(crit []string, extra ...string) string {
	var b strings.Builder
	b.WriteString("# Yêu cầu\n## Tiêu chí chấp nhận\n")
	for i, c := range append(slices.Clone(crit), extra...) {
		fmt.Fprintf(&b, "- [ ] AC-%d: %s\n", i+1, c)
	}
	b.WriteString("## Câu hỏi mở\n")
	return b.String()
}

// Mục 11 (phase 3): `task set --clear-criteria --criteria …` không được âm thầm xoá AC mà b-req chỉ thêm vào requirement.md.
func TestSetTicketRefusesToDropRequirementOnlyACs(t *testing.T) {
	h := newHarness(t)
	r := h.runner()
	res, err := r.Run(context.Background(), RunOptions{Workflow: StepReq, Request: "Thêm tính năng v2"})
	if err != nil || res.Status != task.StatusPlanned {
		t.Fatalf("%+v %v", res, err)
	}
	orig := loadTask(t, h, res.TaskID).Ticket.Verify.Criteria
	extra := []string{"giữ Spend & invest ngoài chế độ tự động", "ngưỡng benchmark feed 200 ms"}
	req := reqWithExtraACs(orig, extra...)
	if _, _, err := r.WriteArtifact(res.TaskID, "requirement", req); err != nil {
		t.Fatal(err)
	}
	reqPath := loadTask(t, h, res.TaskID).ArtifactPath("requirement")

	// Đặt lại tiêu chí gốc (sửa tiêu chí cuối): AC-N+1, AC-N+2 sẽ mất ⇒ từ chối, không ghi gì.
	edited := append(slices.Clone(orig[:len(orig)-1]), orig[len(orig)-1]+" (sửa)")
	_, _, err = r.SetTicket(res.TaskID, TicketEdit{ClearCriteria: true, Criteria: edited})
	n := len(orig)
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("AC-%d", n+1)) || !strings.Contains(err.Error(), fmt.Sprintf("AC-%d", n+2)) ||
		!strings.Contains(err.Error(), "--criteria-from-requirement") || !strings.Contains(err.Error(), "--drop-requirement-only") {
		t.Fatalf("phải từ chối và nêu AC sẽ mất cùng cách xử lý: %v", err)
	}
	if body, _ := os.ReadFile(reqPath); string(body) != req {
		t.Fatalf("requirement.md bị đổi dù bị từ chối:\n%s", body)
	}
	if got := loadTask(t, h, res.TaskID).Ticket.Verify.Criteria; !slices.Equal(got, orig) {
		t.Fatalf("task.yml bị đổi dù bị từ chối: %q", got)
	}
	// Thêm tiêu chí khác (không clear) cũng ghi đè AC-N+1 ⇒ từ chối.
	if _, _, err := r.SetTicket(res.TaskID, TicketEdit{Criteria: []string{"tiêu chí mới"}}); err == nil {
		t.Fatal("thêm tiêu chí ghi đè AC chỉ có trong requirement.md phải bị từ chối")
	}

	// Đồng bộ một chiều requirement.md → task.yml: phiếu nhận đủ AC, requirement.md giữ nguyên, lint sạch tiêu chí.
	if _, _, err := r.SetTicket(res.TaskID, TicketEdit{CriteriaFromRequirement: true}); err != nil {
		t.Fatal(err)
	}
	tk := loadTask(t, h, res.TaskID)
	if want := append(slices.Clone(orig), extra...); !slices.Equal(tk.Ticket.Verify.Criteria, want) {
		t.Fatalf("tiêu chí sau --criteria-from-requirement: %q, muốn %q", tk.Ticket.Verify.Criteria, want)
	}
	if body, _ := os.ReadFile(reqPath); string(body) != req {
		t.Fatalf("--criteria-from-requirement không được ghi requirement.md:\n%s", body)
	}
	rep := task.LintPlanningTask(tk, true)
	for _, is := range rep.Errors {
		if is.Code == "criterion_mismatch" || is.Code == "criteria_count_mismatch" {
			t.Fatalf("còn lệch tiêu chí: %v", rep.Errors)
		}
	}
	// Không đi cùng --criteria/--clear-criteria.
	if _, _, err := r.SetTicket(res.TaskID, TicketEdit{CriteriaFromRequirement: true, Criteria: []string{"x"}}); err == nil {
		t.Fatal("--criteria-from-requirement cùng --criteria phải lỗi")
	}

	// Người chủ động bỏ: --drop-requirement-only cho phép xoá.
	if _, _, err := r.WriteArtifact(res.TaskID, "requirement", reqWithExtraACs(edited, extra...)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.SetTicket(res.TaskID, TicketEdit{ClearCriteria: true, Criteria: edited}); err != nil {
		t.Fatalf("AC-1..%d đã có trong phiếu (không còn AC chỉ có trong requirement.md): %v", n+2, err)
	}
	if _, _, err := r.WriteArtifact(res.TaskID, "requirement", reqWithExtraACs(edited, extra...)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.SetTicket(res.TaskID, TicketEdit{ClearCriteria: true, Criteria: orig, DropRequirementOnly: true}); err != nil {
		t.Fatal(err)
	}
	if body, _ := os.ReadFile(reqPath); strings.Contains(string(body), extra[0]) {
		t.Fatalf("--drop-requirement-only phải bỏ AC thừa:\n%s", body)
	}
}
