package cli

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"bint/internal/app"
	"bint/internal/config"
	"bint/internal/state"
)

var stepIcon = map[app.StepStatus]string{
	app.StepCreated: "+", app.StepUpdated: "~", app.StepOK: "✓",
	app.StepSkipped: "-", app.StepWarn: "!", app.StepConflict: "✗",
}

var levelIcon = map[app.Level]string{
	app.LevelOK: "✓", app.LevelInfo: "i", app.LevelWarn: "!", app.LevelFail: "✗",
}

func newInitCmd(stdio IO) *cobra.Command {
	flags := app.InitDefaults(config.Default())
	c := &cobra.Command{
		Use:   "init",
		Short: "Khởi tạo Bint cho repository (chạy lại an toàn)",
		Long: `Khởi tạo Bint: tạo .bint/config.yml (không bao giờ ghi đè), thư mục trạng thái
cục bộ ngoài repository (dùng chung cho mọi worktree) cùng SQLite, cài hook ghi
nhận lượt chạy nếu được đồng ý, và thêm khối bint vào .gitignore.

Repository đã init bằng bản Bint cũ: ` + "`bint init --update`" + ` thêm vào .bint/config.yml các khoá
mới của mẫu hiện tại (ví dụ harnesses.<h>.models: model theo role) kèm chú thích,
sửa chú thích mẫu cũ bị hỏng và nâng danh sách readonly_tools nếu khớp mẫu lịch sử.
Danh sách tuỳ biến được giữ nguyên; bản cũ được sao lưu vào thư mục trạng thái.
Lệnh áp dụng thay đổi và cũng làm mới hook, skill đã cài. Xem diff cấu hình trước
trong TUI, thẻ Cấu hình, phím U. Harness đã đặt tay model chung thì khối models được
để trống để giữ hành vi cũ.

Hiện diện trong Git (--git, lựa chọn được nhớ cho máy này; lần init đầu thì hỏi):
  track  (mặc định) tệp của Bint được commit cho cả nhóm; tệp riêng của máy vào .gitignore.
  local  chỉ dùng trên máy này: tệp chưa được theo dõi (.bint/, skill, hook, .mcp.json…)
         vào khối bint của .git/info/exclude (không commit, chung mọi worktree); tệp đã
         được theo dõi mà Bint sửa (AGENTS.md, CLAUDE.md…) được đặt skip-worktree;
         .gitignore không bị đụng. Chuyển lại track: gỡ cả hai.

Không gọi mô hình, không cài phần mềm, không chạy lệnh của dự án.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := flags.Validate(); err != nil {
				return usageError{err}
			}
			dir, err := cwd()
			if err != nil {
				return err
			}
			opts, err := flags.ToInit(dir, bintPath(), Version)
			if err != nil {
				return usageError{err}
			}
			if opts.Hooks == nil && isTerminal(stdio.In) {
				opts.Confirm = func(q string) bool { return confirm(stdio, q) }
			}
			rep, err := app.Init(cmd.Context(), opts)
			if err != nil {
				return err
			}
			w := stdio.Out
			if rep.FirstInit {
				fmt.Fprintf(w, "Khởi tạo Bint cho %s\n\n", rep.Repo.Toplevel)
			} else {
				fmt.Fprintf(w, "Đồng bộ Bint cho %s\n\n", rep.Repo.Toplevel)
			}
			tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
			for _, s := range rep.Steps {
				fmt.Fprintf(tw, "  %s\t%s\t%s\n", stepIcon[s.Status], s.Name, s.Detail)
			}
			tw.Flush()
			if len(rep.NextSteps) > 0 {
				fmt.Fprintln(w, "\nBước tiếp theo:")
				for i, s := range rep.NextSteps {
					fmt.Fprintf(w, "  %d. %s\n", i+1, s)
				}
			}
			if rep.HasProblem {
				return withCode(ExitError, fmt.Errorf("khởi tạo xong nhưng có mục cần xử lý (đánh dấu ! hoặc ✗)"))
			}
			return nil
		},
	}
	f := c.Flags()
	f.StringSliceVar(&flags.Harnesses, "harness", nil, "harness kích hoạt khi tạo cấu hình mới (claude, codex, antigravity, omp)")
	f.BoolVar(&flags.Hooks, "hooks", false, "cài hook ghi nhận lượt chạy mà không hỏi")
	f.BoolVar(&flags.NoHooks, "no-hooks", false, "không cài (hoặc gỡ) hook ghi nhận")
	f.StringVar(&flags.HooksScope, "hooks-scope", flags.HooksScope, "nơi cài hook: local | project | user (Claude: .claude/settings[.local].json; Codex: .codex/hooks.json; Antigravity: .agents/hooks.json; omp: .omp/hooks/pre/bint.ts; local = thêm vào .gitignore)")
	f.BoolVar(&flags.AgentsMD, "agents-md", false, "ghi khối bint (quy tắc đã duyệt) vào AGENTS.md và nhập lại AGENTS.md trong CLAUDE.md")
	f.BoolVar(&flags.Force, "force", false, "ghi đè khối bint hoặc skill gốc đã bị sửa tay (bản cũ được sao lưu)")
	f.BoolVar(&flags.NoSkills, "no-skills", false, "không xuất bản skill gốc cho harness (.claude/skills, .agents/skills)")
	f.BoolVar(&flags.MCP, "mcp", false, "đăng ký MCP server của Bint (Context Engine) cho harness hỗ trợ: .mcp.json (Claude Code), .codex/config.toml (Codex), .omp/mcp.json (omp)")
	f.BoolVar(&flags.NoMCP, "no-mcp", false, "gỡ MCP server của Bint khỏi cấu hình harness")
	f.BoolVar(&flags.MCPUser, "mcp-user", false, "ghi mục `bint mcp serve` vào cấu hình MCP cấp người dùng của harness chỉ có MCP cấp user (Antigravity: ~/.gemini/config/mcp_config.json; có sao lưu)")
	f.StringVar(&flags.GitMode, "git", "", "hiện diện trong Git: track (commit cho nhóm) | local (riêng máy: .git/info/exclude + skip-worktree)")
	f.BoolVar(&flags.Update, "update", false, "áp dụng nâng cấu hình (có sao lưu), gồm nâng readonly_tools theo mẫu cũ; làm mới hook và skill đã cài")
	return c
}

func newDoctorCmd(stdio IO) *cobra.Command {
	var asJSON bool
	c := &cobra.Command{
		Use:   "doctor",
		Short: "Kiểm tra môi trường, cấu hình, cơ sở dữ liệu và hook",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dir, err := cwd()
			if err != nil {
				return err
			}
			rep := app.Doctor(cmd.Context(), dir)
			if asJSON {
				enc := json.NewEncoder(stdio.Out)
				enc.SetIndent("", "  ")
				if err := enc.Encode(rep.Checks); err != nil {
					return err
				}
			} else {
				tw := tabwriter.NewWriter(stdio.Out, 0, 2, 2, ' ', 0)
				for _, ch := range rep.Checks {
					fmt.Fprintf(tw, "  %s\t%s\t%s\n", levelIcon[ch.Level], ch.Name, ch.Detail)
				}
				tw.Flush()
			}
			if rep.Failed() {
				return withCode(ExitError, fmt.Errorf("có kiểm tra thất bại"))
			}
			return nil
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "xuất JSON")
	return c
}

func newStatusCmd(stdio IO) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Trạng thái Bint của repository hiện tại",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			dir, err := cwd()
			if err != nil {
				return err
			}
			autoResync(cmd, stdio)
			rep, err := app.Status(ctx, dir)
			if err != nil {
				return err
			}
			w := stdio.Out
			fmt.Fprintf(w, "Repository:     %s\n", rep.Repo)
			fmt.Fprintf(w, "Repo ID:        %s\n", rep.RepoID)
			fmt.Fprintf(w, "Trạng thái:     %s\n", rep.StateDir)
			fmt.Fprintf(w, "Schema:         v%d\n", rep.Schema)
			fmt.Fprintf(w, "Harness:        %s\n", strings.Join(rep.Harnesses, ", "))
			var parts []string
			keys := make([]string, 0, len(rep.Runs))
			for k := range rep.Runs {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				parts = append(parts, fmt.Sprintf("%s=%d", k, rep.Runs[k]))
			}
			fmt.Fprintf(w, "Lượt chạy:      %d %s\n", rep.TotalRuns, strings.Join(parts, " "))
			// Chế độ deferred (mục 13.4): lần gọi CLI này là "lần gọi phù hợp tiếp theo" để xử lý yêu cầu tiến hoá.
			pending := rep.PendingProposals
			if ev := rep.Config.Evolution; ev.Enabled && ev.Execution == "deferred" {
				deferredTick(cmd, w, func() (bool, float64) {
					b := 0.0
					if ev.Deferred.BudgetUSD != nil {
						b = *ev.Deferred.BudgetUSD
					}
					return true, b
				}, rep.Ingest.Events)
				pending = app.PendingProposals(ctx, dir) // bước hoãn có thể vừa tạo đề xuất mới
			}
			if pending > 0 {
				fmt.Fprintf(w, "Tiến hoá:       %d đề xuất chờ duyệt (bint evolve list)\n", pending)
			}
			if rep.Ingest.Events > 0 || rep.Ingest.Interrupted > 0 {
				fmt.Fprintf(w, "Vừa nạp:        %d sự kiện, %d lượt chuyển interrupted\n", rep.Ingest.Events, rep.Ingest.Interrupted)
			}
			return nil
		},
	}
}

func newEventsCmd(stdio IO) *cobra.Command {
	c := &cobra.Command{Use: "events", Short: "Hàng đợi sự kiện từ hook"}
	c.AddCommand(&cobra.Command{
		Use:   "ingest",
		Short: "Nạp sự kiện từ spool vào cơ sở dữ liệu (loại trùng theo event_id)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			r, err := openRuns(cmd)
			if err != nil {
				return err
			}
			defer r.Close()
			res, err := app.IngestEvents(cmd.Context(), r, app.EventsIngestDefaults(config.Default()))
			if err != nil {
				return err
			}
			fmt.Fprintf(stdio.Out, "Đã nạp %d tệp: %d sự kiện mới, %d trùng, %d tệp hỏng, %d để lần sau; %d lượt chạy chuyển interrupted\n",
				res.Files, res.Events, res.Duplicates, res.Rejected, res.Skipped, res.Interrupted)
			return nil
		},
	})
	return c
}

func newHookCmd(stdio IO) *cobra.Command {
	c := &cobra.Command{
		Use:    "hook",
		Short:  "Điểm vào cho hook của harness (nội bộ)",
		Hidden: true,
	}
	c.AddCommand(&cobra.Command{
		Use:   "claude",
		Short: "Nhận sự kiện hook Claude Code từ stdin và ghi vào spool",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			app.RunClaudeHook(cmd.Context(), stdio.In, stdio.Out, stdio.Err, Version)
			return nil // không bao giờ chặn agent
		},
	}, &cobra.Command{
		Use:   "codex",
		Short: "Nhận sự kiện hook Codex từ stdin và ghi vào spool",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			app.RunHook(cmd.Context(), "codex", "", stdio.In, stdio.Out, stdio.Err, Version)
			return nil
		},
	}, &cobra.Command{
		Use:   "antigravity <sự kiện>",
		Short: "Nhận sự kiện hook Antigravity (SessionStart | PreToolUse | PostToolUse) từ stdin",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ev := ""
			if len(args) > 0 {
				ev = args[0]
			}
			app.RunHook(cmd.Context(), "antigravity", ev, stdio.In, stdio.Out, stdio.Err, Version)
			return nil
		},
	}, &cobra.Command{
		Use:   "omp",
		Short: "Nhận sự kiện hook omp (do extension .omp/hooks/pre/bint.ts gửi) từ stdin",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			app.RunHook(cmd.Context(), "omp", "", stdio.In, stdio.Out, stdio.Err, Version)
			return nil
		},
	})
	return c
}

func plannedCommands() []*cobra.Command {
	planned := []struct{ use, short, phase string }{
		{"docs", "Sinh tài liệu cho người đọc từ tri thức", "P3"},
	}
	var out []*cobra.Command
	for _, p := range planned {
		p := p
		out = append(out, &cobra.Command{
			Use:                p.use,
			Short:              p.short + " [" + p.phase + "]",
			DisableFlagParsing: true,
			RunE: func(*cobra.Command, []string) error {
				return withCode(ExitNotImplemented,
					fmt.Errorf("`bint %s` chưa được triển khai trong bản này (dự kiến %s)", p.use, p.phase))
			},
		})
	}
	return out
}

// bintPath trả về cách gọi bint cho hook: "bint" nếu PATH trỏ đúng tệp đang chạy,
// nếu không thì đường dẫn tuyệt đối.
func bintPath() string {
	self, err := os.Executable()
	if err != nil {
		return "bint"
	}
	self, _ = filepath.EvalSymlinks(self)
	if p, err := exec.LookPath("bint"); err == nil {
		if rp, err := filepath.EvalSymlinks(p); err == nil && state.NormalizePath(rp) == state.NormalizePath(self) {
			return "bint"
		}
	}
	return self
}

func isTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

func confirm(stdio IO, q string) bool {
	fmt.Fprintf(stdio.Out, "%s [y/N] ", q)
	line, _ := bufio.NewReader(stdio.In).ReadString('\n')
	a := strings.ToLower(strings.TrimSpace(line))
	return a == "y" || a == "yes" || a == "c" || a == "có"
}

func fmtTime(s string) string {
	if s == "" {
		return "-"
	}
	t, err := time.Parse("2006-01-02T15:04:05.000Z", s)
	if err != nil {
		return s
	}
	return t.Local().Format("2006-01-02 15:04")
}
