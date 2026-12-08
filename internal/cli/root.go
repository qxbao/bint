// Package cli là tầng dòng lệnh của Bint (cobra). Logic nằm ở package app.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"bint/internal/app"
	"bint/internal/config"
	"bint/internal/gitrepo"
	"bint/internal/skills"
)

// Version được gán khi build: -ldflags "-X bint/internal/cli.Version=v1.0.0" (release.yml). Bản build từ mã nguồn
// (không ldflags) mang số của bản phát hành kế tiếp kèm "-dev": CompareVersions chỉ so phần số, nên "1.0.0-dev" cùng
// số với release v1.0.0 và được so tiếp bằng vcs.time, còn "0.1.0-dev" sẽ luôn bị coi là cũ hơn mọi core.lock do
// binary release ghi (cảnh báo "binary cũ hơn" giả, AutoResync/Sync chặn hạ cấp). Sau khi cắt release, tăng số này lên bản kế.
var Version = "1.2.4-dev"

// init cho app biết phiên bản binary (ldflags đã áp dụng trước init) để doctor phân biệt binary cũ với core.lock mới hơn.
func init() { app.SetBinaryVersion(Version) }

// Mã thoát.
const (
	ExitOK             = 0
	ExitError          = 1
	ExitUsage          = 2
	ExitNotImplemented = 3
	ExitNotInitialized = 4
	// ExitUnavailable (69, EX_UNAVAILABLE của sysexits): dịch vụ phụ thuộc không sẵn sàng (Codex LB của bint iso).
	ExitUnavailable = 69
)

// ExitError mang mã thoát cụ thể.
type exitError struct {
	code int
	err  error
	// quiet: mã thoát được chuyển nguyên từ tiến trình con (bint iso run), Execute không in thêm dòng "lỗi:".
	quiet bool
}

func (e *exitError) Error() string { return e.err.Error() }
func (e *exitError) Unwrap() error { return e.err }

func withCode(code int, err error) error { return &exitError{code: code, err: err} }

// quietExit trả mã thoát code mà không in gì (mã của tiến trình con).
func quietExit(code int) error {
	return &exitError{code: code, err: fmt.Errorf("thoát với mã %d", code), quiet: true}
}

// IO gom các luồng vào/ra để kiểm thử.
type IO struct {
	In  io.Reader
	Out io.Writer
	Err io.Writer
}

// Execute chạy CLI và trả về mã thoát.
func Execute(ctx context.Context, args []string, stdio IO) int {
	// `bint` không đối số mở TUI khi có terminal và ngoài phiên agent. Chặn ở đây thay vì thêm RunE
	// cho lệnh gốc: RunE làm gốc thành runnable và cobra sẽ đổi phần Usage của `bint --help`.
	if len(args) == 0 && shouldOpenTUI(stdio) {
		if err := openTUI(ctx, stdio, tuiRequest{}); err != nil {
			fmt.Fprintln(stdio.Err, "lỗi:", err)
			return ExitError
		}
		return ExitOK
	}
	root := NewRoot(stdio)
	if err := unknownSubcommand(root, args); err != nil {
		fmt.Fprintln(stdio.Err, "lỗi:", err)
		return ExitUsage
	}
	root.SetArgs(args)
	err := root.ExecuteContext(ctx)
	if err == nil {
		return ExitOK
	}
	var ee *exitError
	asExit := errors.As(err, &ee)
	if !asExit || !ee.quiet {
		fmt.Fprintln(stdio.Err, "lỗi:", err)
	}
	switch {
	case asExit:
		return ee.code
	case errors.Is(err, gitrepo.ErrNotRepo), errors.Is(err, app.ErrNotInitialized), errors.Is(err, config.ErrNoProjectConfig):
		return ExitNotInitialized
	case isUsageError(err):
		return ExitUsage
	}
	return ExitError
}

type usageError struct{ error }

func isUsageError(err error) bool {
	var u usageError
	if errors.As(err, &u) || app.IsUsage(err) {
		return true
	}
	// Lỗi cú pháp do cobra sinh ra (lệnh lạ, sai số đối số).
	msg := err.Error()
	return strings.HasPrefix(msg, "unknown command") || strings.HasPrefix(msg, "unknown flag") ||
		strings.Contains(msg, "arg(s), received")
}

// NewRoot dựng cây lệnh.
func NewRoot(stdio IO) *cobra.Command {
	root := &cobra.Command{
		Use:           "bint",
		Short:         "Bint — ghi nhận, đo lường và tri thức cho coding agent",
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       versionString(),
	}
	root.SetIn(stdio.In)
	root.SetOut(stdio.Out)
	root.SetErr(stdio.Err)
	root.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		return usageError{fmt.Errorf("%w\n\n%s", err, c.UsageString())}
	})
	root.CompletionOptions.HiddenDefaultCmd = true

	root.AddGroup(
		&cobra.Group{ID: "project", Title: "Dự án:"},
		&cobra.Group{ID: "knowledge", Title: "Tri thức:"},
		&cobra.Group{ID: "workflow", Title: "Workflow:"},
		&cobra.Group{ID: "runs", Title: "Lượt chạy:"},
		&cobra.Group{ID: "eval", Title: "Đánh giá:"},
		&cobra.Group{ID: "evolve", Title: "Tiến hoá:"},
		&cobra.Group{ID: "planned", Title: "Dự kiến (chưa có trong bản này):"},
	)
	add := func(group string, cmds ...*cobra.Command) {
		for _, c := range cmds {
			c.GroupID = group
			root.AddCommand(c)
		}
	}
	add("project", newInitCmd(stdio), newDoctorCmd(stdio), newStatusCmd(stdio), newSyncCmd(stdio), newHarnessCmd(stdio), newUpdateCmd(stdio),
		newTUICmd(stdio))
	add("knowledge", newInspectCmd(stdio), newBootstrapCmd(stdio), newKnowledgeCmd(stdio),
		newContextCmd(stdio), newIndexCmd(stdio), newMCPCmd(stdio))
	add("project", newIsoCmd(stdio), newGCCmd(stdio))
	add("workflow", newRunCmd(stdio), newTaskCmd(stdio), newTestCmd(stdio), newFindingsCmd(stdio), newSkillCmd(stdio), newFlowCmd(stdio))
	add("runs", newRunsCmd(stdio), newEventsCmd(stdio))
	add("eval", newEvalCmd(stdio))
	add("evolve", newEvolveCmd(stdio), newExperienceCmd(stdio))
	add("planned", plannedCommands()...)
	root.AddCommand(newHookCmd(stdio))
	return root
}

// versionString là phiên bản kèm dấu build: "1.0.0-dev (abc1234, 2026-11-15T10:00:00Z, sửa)"; không có VCS chỉ in phiên bản.
func versionString() string {
	b := skills.CurrentBuild()
	b.Version = Version
	return b.String()
}

func cwd() (string, error) { return os.Getwd() }
