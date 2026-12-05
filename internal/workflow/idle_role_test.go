package workflow

import (
	"context"
	"strings"
	"testing"
	"time"

	"bint/internal/config"
	"bint/internal/task"
)

// idleOf trả AgentRequest.IdleTimeout của lần gọi đầu tiên của bước step.
func idleOf(t *testing.T, h *harness, step string) time.Duration {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	for i, c := range h.calls {
		if c == step {
			return h.reqs[i].IdleTimeout
		}
	}
	t.Fatalf("không có lần gọi %s: calls=%v", step, h.calls)
	return 0
}

// workflow.idle_timeout_role_minutes: lượt b-goal nhận trần im lặng của role goal (mặc định 20 phút khi idle_timeout_minutes chưa chỉnh), các bước khác nhận trần chung;
// khoá theo role thắng trần chung, -1 tắt riêng b-goal, 0 trả về trần chung.
func TestGoalStepGetsRoleIdleTimeout(t *testing.T) {
	cases := []struct {
		name         string
		cfg          func(c *config.Config)
		goal, others time.Duration
	}{
		{"mặc định goal 20, chung 30", func(*config.Config) {}, 20 * time.Minute, 30 * time.Minute},
		{"chung đã chỉnh thì goal theo chung", func(c *config.Config) { c.Workflow.IdleTimeoutMinutes = 45 }, 45 * time.Minute, 45 * time.Minute},
		{"chung -1 thì goal cũng tắt", func(c *config.Config) { c.Workflow.IdleTimeoutMinutes = -1 }, 0, 0},
		{"goal đặt tay", func(c *config.Config) { c.Workflow.IdleTimeoutRoleMinutes = map[string]int{"goal": 6} }, 6 * time.Minute, 30 * time.Minute},
		{"goal đặt tay thắng chung đã chỉnh", func(c *config.Config) {
			c.Workflow.IdleTimeoutMinutes = 45
			c.Workflow.IdleTimeoutRoleMinutes = map[string]int{"goal": 6}
		}, 6 * time.Minute, 45 * time.Minute},
		{"goal -1 tắt riêng b-goal", func(c *config.Config) { c.Workflow.IdleTimeoutRoleMinutes = map[string]int{"goal": -1} }, 0, 30 * time.Minute},
		{"goal 0 dùng trần chung", func(c *config.Config) { c.Workflow.IdleTimeoutRoleMinutes = map[string]int{"goal": 0} }, 30 * time.Minute, 30 * time.Minute},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := goalBox(t, true, nil)
			c.cfg(&h.cfg)
			res, err := h.runner().Run(context.Background(), RunOptions{Workflow: StepDo, Request: vagueReq, Plan: ptr(true)})
			if err != nil || res.Status != task.StatusDone {
				t.Fatalf("%+v %v calls=%v", res, err, h.calls)
			}
			if got := idleOf(t, h, StepGoal); got != c.goal {
				t.Errorf("b-goal IdleTimeout = %v, muốn %v", got, c.goal)
			}
			for _, step := range []string{StepReq, StepFeat, StepReview} {
				if got := idleOf(t, h, step); got != c.others {
					t.Errorf("%s IdleTimeout = %v, muốn trần chung %v", step, got, c.others)
				}
			}
		})
	}
}

// Thăm dò nền B′ (bprime_probe.go) cũng là role goal: cùng trần theo role.
func TestBPrimeProbeGetsRoleIdleTimeout(t *testing.T) {
	h := bpHarness(t, bpOpts{variant: config.VariantBPrime, goal: bpWriteProbe(bpProbeBody),
		cfg: func(h *harness) { h.cfg.Workflow.IdleTimeoutRoleMinutes = map[string]int{"goal": 7} }})
	if _, err := h.runner().Run(context.Background(), RunOptions{Workflow: StepDo, Request: vagueGoalReq}); err != nil {
		t.Fatal(err)
	}
	if got := idleOf(t, h, StepGoal); got != 7*time.Minute {
		t.Errorf("thăm dò nền B′ IdleTimeout = %v, muốn 7m", got)
	}
	if got := idleOf(t, h, StepFeat); got != config.DefaultIdleTimeoutMinutes*time.Minute {
		t.Errorf("b-feat IdleTimeout = %v, muốn trần chung", got)
	}
}

// Đề bài b-feat B′ về kiểm hẹp khác nhau theo driver: process có Bint tự kiểm hẹp nên agent gọi thưa; session không có kiểm tự động nên gọi sau mỗi nhóm.
func TestBPrimeCheckBlockByDriver(t *testing.T) {
	tk := &task.Task{State: task.State{ID: "TSK-X"}}
	proc, sess := bprimeCheckBlock(tk, false), bprimeCheckBlock(tk, true)
	for _, want := range []string{"đừng chạy `bint task check TSK-X` sau mỗi nhóm sửa", "BẮT BUỘC một lần cuối", "không tự nhận kết quả đó", "45s", "không chạy thêm", "Đừng tự chạy toàn bộ bộ test hay verify.command"} {
		if !strings.Contains(proc, want) {
			t.Errorf("đề bài process thiếu %q:\n%s", want, proc)
		}
	}
	for _, want := range []string{"sau MỖI nhóm sửa", "chạy `bint task check TSK-X`", "Đừng tự chạy toàn bộ bộ test hay verify.command"} {
		if !strings.Contains(sess, want) {
			t.Errorf("đề bài session thiếu %q:\n%s", want, sess)
		}
	}
	for _, bad := range []string{"đừng chạy", "BẮT BUỘC", "Bint tự chạy kiểm hẹp"} {
		if strings.Contains(sess, bad) {
			t.Errorf("đề bài session không được nói %q (không có kiểm tự động):\n%s", bad, sess)
		}
	}
	if strings.Contains(proc, "sau MỖI nhóm sửa") {
		t.Errorf("đề bài process không được bắt chạy sau MỖI nhóm sửa:\n%s", proc)
	}
	pe, se := bprimeExtendBlock(tk, false), bprimeExtendBlock(tk, true)
	if !strings.Contains(pe, "khi cần kết quả để đi tiếp và một lần cuối") || strings.Contains(pe, "sau mỗi nhóm sửa") {
		t.Errorf("khối mở rộng process: %s", pe)
	}
	if !strings.Contains(se, "sau mỗi nhóm sửa") {
		t.Errorf("khối mở rộng session: %s", se)
	}
}

// Thông báo dừng vì im lặng nêu khoá đã quyết định trần.
func TestIdleStopReasonNamesKey(t *testing.T) {
	w := config.Default().Workflow
	for _, c := range []struct {
		role string
		mod  func(*config.Workflow)
		want string
	}{
		{"goal", func(*config.Workflow) {}, "mặc định 20 phút của role goal"},
		{"goal", func(w *config.Workflow) { w.IdleTimeoutMinutes = 60 }, "workflow.idle_timeout_minutes = 60"},
		{"goal", func(w *config.Workflow) { w.IdleTimeoutRoleMinutes = map[string]int{"goal": 9} }, "workflow.idle_timeout_role_minutes.goal = 9"},
		{"implementer", func(*config.Workflow) {}, "workflow.idle_timeout_minutes mặc định 30 phút"},
	} {
		x := w
		c.mod(&x)
		if _, got := x.IdleTimeoutSource(c.role); !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, muốn chứa %q", c.role, got, c.want)
		}
	}
}
