package task

import (
	"slices"
	"testing"
)

func TestTaskCount(t *testing.T) {
	tasks := "# Việc\n" +
		"- [ ] TSK-1 [AC-1]: a — xong khi: x\n" +
		"- [x] TSK-2 [AC-1]: b — xong khi: y\n" +
		"* [ ] TSK-3 [AC-2]: c — xong khi: z\n" +
		"- [ ] TSK-3 [AC-2]: lặp ID, tính một lần — xong khi: z\n" +
		"- [ ] việc không có ID\n" +
		"- TSK-9 không phải checkbox\n" +
		"```\n- [ ] TSK-7 [AC-1]: trong code fence — xong khi: x\n```\n"
	if got := TaskCount(tasks); got != 3 {
		t.Errorf("TaskCount = %d, muốn 3", got)
	}
	if got := TaskCount("không có việc nào\r\n"); got != 0 {
		t.Errorf("TaskCount rỗng = %d, muốn 0", got)
	}
	if got := TaskCount("- [ ] TSK-1 [AC-1]: a — xong khi: x\r\n- [ ] TSK-2 [AC-1]: b — xong khi: y\r\n"); got != 2 {
		t.Errorf("TaskCount CRLF = %d, muốn 2", got)
	}
}

func TestPlanFileRefs(t *testing.T) {
	plan := "# Kế hoạch\n" +
		"Sửa `internal/workflow/plansize.go` và `./internal/task/plan_measure.go`, đọc `run.go:2681`.\n" +
		"- `app.txt` và `.bint/config.yml`; lặp lại `internal/workflow/plansize.go`.\n" +
		"Chạy `go test ./...` rồi `bint run next`, cờ `--resume`, URL `https://x.y/z.go`.\n" +
		"Tham chiếu `AC-1`, `TSK-2`, `AC-1/AC-2`, hàm `fmt.Println`, trường `rs.t`, mẫu `./...`, `a<b.go`.\n" +
		"```\n`trong/code-fence.go`\n```\n"
	tasks := "- [ ] TSK-1 [AC-1]: sửa `migrations/002.sql` và `internal/task/plan_measure_test.go` — xong khi: `go test ./internal/task` đạt\n"
	want := []string{"internal/workflow/plansize.go", "internal/task/plan_measure.go", "run.go", "app.txt", ".bint/config.yml",
		"migrations/002.sql", "internal/task/plan_measure_test.go"}
	got := PlanFileRefs(plan, tasks)
	if !slices.Equal(got, want) {
		t.Errorf("PlanFileRefs:\n got %v\nwant %v", got, want)
	}
	if got := PlanFileRefs("", "không có gì"); len(got) != 0 {
		t.Errorf("PlanFileRefs rỗng = %v", got)
	}
}
