package workflow

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"bint/internal/task"
)

// Phiếu cestlavie phase 3 mục 1 và 2: cổng mục tiêu đỏ vì sự cố ngoài mã (testcontainers mất container ryuk) chặn tác vụ mãi, vì resume trên
// CÙNG cây không chạy lại cổng (log dừng ở goal-N.log) và lỗi hạ tầng bị coi như mục tiêu không đạt.

// goalScriptBox: goalBox với tệp kiểm tra mục tiêu đóng băng có nội dung body.
func goalScriptBox(t *testing.T, body string) *harness {
	t.Helper()
	h := goalBox(t, true, nil)
	h.goal = func(_ context.Context, e *Env, _ string) error { return writeAt(e.Root, frozenRel, body) }
	return h
}

func flagPath(t *testing.T) string {
	return filepath.ToSlash(filepath.Join(t.TempDir(), "outage"))
}

func goalLogN(g *task.Verification) string { return filepath.Base(g.Log) }

// Mục 1: cổng đỏ (không có dấu hiệu hạ tầng) chặn finalize; người khắc phục rồi resume trên cùng cây → cổng chạy lại (goal-(N+1).log) và done.
func TestResumeRerunsRedGoalGate(t *testing.T) {
	ctx := context.Background()
	flag := flagPath(t)
	h := goalScriptBox(t, "# FROZEN-FLAG\ntest -f done.txt && ! test -f "+flag+"\n")
	h.cfg.Workflow.MaxReviewRounds = 0
	setFlag(t, flag, true)
	r := h.runner()
	res, err := r.Run(ctx, RunOptions{Workflow: StepDo, Request: vagueReq, Plan: ptr(true)})
	if err != nil || res.Status != task.StatusBlocked || !h.load(res.TaskID).State.ReviewExhausted {
		t.Fatalf("cổng mục tiêu đỏ, hết vòng sửa phải dừng chờ người: %+v %v calls=%v", res, err, h.calls)
	}
	id := res.TaskID
	// Người chấp nhận (--accept) khi sự cố còn: finalize chạy lại cổng (resume) rồi chặn vì cổng mục tiêu.
	n := len(h.load(id).State.GoalChecks)
	res, err = r.Run(ctx, RunOptions{Workflow: StepDo, TaskRef: id, Resume: true, Accept: true})
	if err != nil || res.Status != task.StatusBlocked || !strings.Contains(res.Reason, "cổng mục tiêu không qua") ||
		!strings.Contains(res.Reason, "resume chạy lại cổng mục tiêu") {
		t.Fatalf("--accept khi còn sự cố phải chặn vì cổng mục tiêu: %+v %v", res, err)
	}
	if got := len(h.load(id).State.GoalChecks); got != n+1 {
		t.Fatalf("--accept phải chạy lại cổng mục tiêu một lần: %d → %d", n, got)
	}
	n++
	setFlag(t, flag, false)
	calls := len(h.calls)
	res = h.resumeDo(id)
	got := h.load(id)
	if len(got.State.GoalChecks) != n+1 {
		t.Fatalf("resume phải chạy lại cổng mục tiêu đúng một lần: %d → %d lần (%+v)", n, len(got.State.GoalChecks), res)
	}
	if g := got.State.LastGoalCheck(); !g.Passed || goalLogN(g) != fmt.Sprintf("goal-%d.log", n+1) {
		t.Fatalf("lần chạy lại phải xanh, log goal-%d.log: %+v", n+1, g)
	}
	if res.Status != task.StatusDone {
		t.Fatalf("cổng mục tiêu xanh thì phải done: %+v", res)
	}
	if len(h.calls) != calls {
		t.Errorf("resume trên cùng cây không chạy bước agent nào (không review lại): %v", h.calls[calls:])
	}
}

const infraOut = "--- FAIL: TestRPC\n    rpc_test.go:41: Error response from daemon: No such container: c445a3558262c53586edb2b4561c2d0ea5e145f38067ac7c32c4eaf3ada92c01\n"

// infraScript: tệp kiểm tra mục tiêu in infraOut và đỏ khi tệp cờ tồn tại (sau khi b-feat ghi done.txt); consume=true thì xoá cờ ở lần đỏ đầu
// (sự cố thoáng qua).
func infraScript(flag string, consume bool) string {
	rm := ""
	if consume {
		rm = "rm -f " + flag + "; "
	}
	return "# FROZEN-INFRA\nif test -f done.txt && test -f " + flag + "; then " + rm + "printf '%s' '" + infraOut + "'; exit 1; fi\ntest -f done.txt\n"
}

// Mục 2: cổng mục tiêu đỏ với dấu hiệu lỗi hạ tầng tự chạy lại một lần; lần chạy lại xanh thì đi tiếp, không mở vòng sửa.
func TestGoalGateRetriesInfraFailureOnce(t *testing.T) {
	flag := flagPath(t)
	h := goalScriptBox(t, infraScript(flag, true))
	h.cfg.Workflow.ExternalRetry = []string{"30s"}
	setFlag(t, flag, true)
	res, err := h.runner().Run(context.Background(), RunOptions{Workflow: StepDo, Request: vagueReq, Plan: ptr(true)})
	if err != nil || res.Status != task.StatusDone {
		t.Fatalf("lỗi hạ tầng thoáng qua phải được chạy lại rồi done: %+v %v calls=%v", res, err, h.calls)
	}
	if got := strings.Join(h.calls, ","); got != "b-req,b-goal,b-feat,b-review" {
		t.Errorf("không được mở vòng sửa vì lỗi hạ tầng: %s", got)
	}
	gs := h.load(res.TaskID).State.GoalChecks
	if len(gs) != 3 {
		t.Fatalf("cần mốc + lần đỏ hạ tầng + lần chạy lại: %+v", gs)
	}
	if gs[1].Passed || gs[1].RedClass != redInfra || !gs[2].Passed || goalLogN(&gs[2]) != "goal-3.log" {
		t.Errorf("lần đỏ phải đánh dấu infra, lần chạy lại xanh ở goal-3.log: %+v", gs[1:])
	}
	if len(h.waits) != 1 || h.waits[0] != h.cfg.Workflow.ExternalRetrySchedule()[0] {
		t.Errorf("chờ đúng một lần theo workflow.external_retry trước khi chạy lại: %v", h.waits)
	}
	if !slices.ContainsFunc(res.Notes, func(s string) bool { return strings.Contains(s, "dấu hiệu lỗi hạ tầng") }) {
		t.Errorf("notes phải nêu lần tự chạy lại vì hạ tầng: %v", res.Notes)
	}
}

// Mục 2 (còn đỏ): lỗi hạ tầng kéo dài thì sau một lần chạy lại vẫn đỏ: không mở vòng sửa, finalize chặn nêu rõ lỗi hạ tầng và resume;
// khắc phục rồi resume (mục 1) thì cổng chạy lại và done.
func TestGoalGateInfraFailurePersistsBlocksWithClearReason(t *testing.T) {
	flag := flagPath(t)
	h := goalScriptBox(t, infraScript(flag, false))
	h.cfg.Workflow.ExternalRetry = []string{"30s"}
	setFlag(t, flag, true)
	res, err := h.runner().Run(context.Background(), RunOptions{Workflow: StepDo, Request: vagueReq, Plan: ptr(true)})
	if err != nil || res.Status != task.StatusBlocked {
		t.Fatalf("lỗi hạ tầng kéo dài phải chặn: %+v %v calls=%v", res, err, h.calls)
	}
	if got := strings.Join(h.calls, ","); got != "b-req,b-goal,b-feat,b-review" {
		t.Errorf("không được mở vòng sửa vì lỗi hạ tầng: %s", got)
	}
	for _, want := range []string{"lỗi hạ tầng", "No such container", "resume chạy lại cổng mục tiêu", "bint run resume " + res.TaskID} {
		if !strings.Contains(res.Reason, want) {
			t.Errorf("lý do chặn thiếu %q: %s", want, res.Reason)
		}
	}
	n := len(h.load(res.TaskID).State.GoalChecks)
	if n != 3 {
		t.Fatalf("mốc + đỏ + đúng một lần chạy lại: %d", n)
	}
	setFlag(t, flag, false)
	res2 := h.resumeDo(res.TaskID)
	gs := h.load(res.TaskID).State.GoalChecks
	if res2.Status != task.StatusDone || len(gs) != n+1 || !gs[n].Passed {
		t.Fatalf("khắc phục rồi resume phải chạy lại cổng và done: %+v checks=%d", res2, len(gs))
	}
}

func TestInfraLine(t *testing.T) {
	for _, tc := range []struct {
		out  string
		want bool
	}{
		{infraOut, true},
		{"Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?", true},
		{"error during connect: Get \"http://%2F%2F.%2Fpipe%2Fdocker_engine/v1.24/containers/json\": open //./pipe/docker_engine", true},
		{"dial unix /var/run/docker.sock: connect: connection refused", true},
		{"failed to pull image \"postgres:16\": net/http: TLS handshake timeout", true},
		{"toomanyrequests: You have reached your pull rate limit.", true},
		{"creating reaper failed: failed to start container", true},
		{"Bind for 0.0.0.0:5432 failed: port is already allocated", true},
		{"--- FAIL: TestServer\n    dial tcp 127.0.0.1:8080: connect: connection refused", false},
		{"--- FAIL: TestNoSuchUser: no such user", false},
		{"expected 3, got 4", false},
	} {
		if got := infraLine(tc.out) != ""; got != tc.want {
			t.Errorf("infraLine(%q) khớp = %v, muốn %v", tc.out, got, tc.want)
		}
	}
	if got := infraLine("a\nb Error: No such container: abc\nc"); got != "b Error: No such container: abc" {
		t.Errorf("phải trả đúng dòng khớp: %q", got)
	}
}
