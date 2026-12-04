package eval

import (
	"context"
	"slices"
	"testing"

	"bint/internal/testutil"
)

// Agent chạy với GIT_OPTIONAL_LOCKS=0 (git status của agent không khoá index; bị harness giết giữa chừng thì không bỏ
// lại index.lock trên cây của người dùng); req.Env đứng sau nên vẫn ghi đè được.
func TestAgentEnvDisablesGitOptionalLocks(t *testing.T) {
	testutil.Isolate(t)
	t.Setenv("GIT_OPTIONAL_LOCKS", "")
	senv, err := agentEnv(context.Background(), AgentRequest{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer senv.End()
	if !slices.Contains(senv.Env, "GIT_OPTIONAL_LOCKS=0") {
		t.Fatalf("env của agent thiếu GIT_OPTIONAL_LOCKS=0")
	}
	senv2, err := agentEnv(context.Background(), AgentRequest{Env: []string{"GIT_OPTIONAL_LOCKS=1"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer senv2.End()
	if i, j := slices.Index(senv2.Env, "GIT_OPTIONAL_LOCKS=0"), slices.Index(senv2.Env, "GIT_OPTIONAL_LOCKS=1"); i < 0 || j < i {
		t.Fatalf("req.Env phải đứng sau mặc định: %d %d", i, j)
	}
}
