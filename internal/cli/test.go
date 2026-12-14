package cli

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"bint/internal/app"
	"bint/internal/dynrec"
)

func newTestCmd(stdio IO) *cobra.Command {
	c := &cobra.Command{
		Use:   "test",
		Short: "Công cụ kiểm thử theo thay đổi",
	}
	c.AddCommand(newTestAffectedCmd(stdio))
	c.AddCommand(newTestRecordCmd(stdio))
	return c
}

func newTestRecordCmd(stdio IO) *cobra.Command {
	var (
		ecos       []string
		units      string
		jobs       int
		timeout    time.Duration
		allowDirty bool
		ifStale    bool
		waitQuiet  bool
		quiet      bool
		stateDir   string
		status     bool
		asJSON     bool
	)
	c := &cobra.Command{
		Use:   "record",
		Short: "Ghi/làm mới bản ghi của lớp dynamic bgraph cho dự án",
		Long: `Chạy từng đơn vị test trong tiến trình riêng để bgraph ghi lại các tệp mà test đã đọc (lớp dynamic, xem
docs/dynamic-layer.md của bgraph) và lưu vào thư mục state của dự án — đúng chỗ các lần chọn test của Bint
(bint test affected, kiểm chứng, cổng mục tiêu) đọc, với workflow.verify.dynamic = on hoặc bgraph.toml [dynamic_layer].
Thay cho việc chạy tay 'bgraph record --out <state>/bgraph/dynamic/<eco>.jsonl'.

Mặc định ghi các hệ sinh thái trong [dynamic_layer] ecosystems của bgraph.toml, không có thì mọi hệ sinh thái có đơn vị test; --eco chọn
riêng. Tốn cỡ chạy cả bộ test, một lần mỗi đơn vị. bgraph từ chối ghi cây làm việc khác HEAD, nên cây đang sửa thì lệnh ghi trong một
worktree tạm tách rời ở HEAD khi mọi hệ sinh thái cần ghi là Go (bản ghi khoá theo nội dung tệp nên cây chính dùng được; cây của bạn không bị đụng tới); hệ khác vẫn từ chối; --allow-dirty ghi
chính cây đang sửa, phụ thuộc theo nội dung trên đĩa.
Go: hàm test có bản ghi còn đúng (cùng môi trường, đã qua, phụ thuộc không đổi) không chạy lại; bị ngắt giữa chừng (Ctrl+C) thì bản ghi
của các hàm đã xong vẫn được lưu, chạy lại lệnh chỉ chạy phần còn thiếu.

--if-stale chỉ ghi hệ sinh thái có bản ghi thiếu hoặc cũ, không làm gì nếu mọi thứ còn dùng được. Đây là lệnh mà lượt làm mới nền chạy
(workflow.verify.dynamic_record: auto): khi dynamic bật (dynamic: on, hoặc bgraph.toml bật và chưa có bản ghi, hoặc hệ sinh thái đã có
bản ghi), lần chọn test kế tiếp tách một tiến trình nền chạy lệnh này: sau mỗi lần HEAD đổi (cách nhau ít nhất 10 phút; ngay sau commit
của Bint thì không chờ) hoặc vài giờ một lần, nhật ký ở <state>/bgraph/dynamic-refresh.log. Cây làm việc chính sạch thì ghi tại chỗ, còn
bẩn thì hệ Go ghi trong worktree tạm ở HEAD nên không phải chờ cây sạch (hệ khác bỏ qua, thử lại sau 15 phút); tiến trình chạy ở ưu tiên thấp. Ghi xong mà HEAD đã đổi (commit đến lúc đang ghi) thì lượt nền ghi
thêm một vòng cho HEAD mới, tối đa 5 vòng.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := cwd()
			if err != nil {
				return err
			}
			if status {
				var es []string
				for _, e := range ecos {
					es = append(es, strings.Split(e, ",")...)
				}
				sts, err := app.TestRecordStatus(cmd.Context(), dir, stateDir, es)
				if err != nil {
					return err
				}
				if asJSON {
					if sts == nil {
						sts = []dynrec.EcoStatus{}
					}
					return writeJSON(stdio.Out, sts)
				}
				fmt.Fprint(stdio.Out, app.FormatRecordStatus(sts))
				return nil
			}
			o := app.TestRecordOptions{Units: units, Jobs: jobs, Timeout: timeout, AllowDirty: allowDirty, IfStale: ifStale, StateDir: stateDir}
			for _, e := range ecos {
				for _, p := range strings.Split(e, ",") {
					if p = strings.TrimSpace(p); p != "" {
						o.Eco = append(o.Eco, p)
					}
				}
			}
			if !quiet {
				o.Out = stdio.Err
			}
			res, err := app.TestRecord(cmd.Context(), dir, o)
			if errors.Is(err, dynrec.ErrBusy) && ifStale {
				return nil // lượt khác đang ghi: không phải lỗi của lượt nền
			}
			if err != nil {
				return err
			}
			if !quiet {
				fmt.Fprint(stdio.Out, app.FormatRecordSummary(res))
				if !strings.HasSuffix(app.FormatRecordSummary(res), "\n") {
					fmt.Fprintln(stdio.Out)
				}
			}
			return nil
		},
	}
	f := c.Flags()
	f.StringSliceVar(&ecos, "eco", nil, "chỉ ghi các hệ sinh thái này (python,node,jvm,dotnet,ruby,php,go,rust,dart,elixir); lặp cờ hoặc ngăn cách bằng dấu phẩy")
	f.StringVar(&units, "units", "", "chỉ ghi các đơn vị test khớp glob này")
	f.IntVar(&jobs, "jobs", 0, "số đơn vị chạy song song (mặc định theo bgraph)")
	f.DurationVar(&timeout, "timeout", 0, "giới hạn thời gian mỗi đơn vị (mặc định theo bgraph: 10 phút)")
	f.BoolVar(&allowDirty, "allow-dirty", false, "ghi cả khi cây làm việc khác HEAD")
	f.BoolVar(&ifStale, "if-stale", false, "chỉ ghi hệ sinh thái có bản ghi thiếu hoặc cũ")
	f.BoolVar(&waitQuiet, "wait-quiet", false, "không còn tác dụng (giữ để tiến trình nền của bản cũ vẫn gọi được)")
	_ = f.MarkHidden("wait-quiet")
	f.BoolVar(&quiet, "quiet", false, "không in tiến độ và tóm tắt")
	f.BoolVar(&status, "status", false, "chỉ báo trạng thái bản ghi từng hệ sinh thái (mới/cũ/thiếu, bgraph dynamic status) rồi thoát, không ghi gì")
	f.BoolVar(&asJSON, "json", false, "với --status: xuất JSON")
	f.StringVar(&stateDir, "state-dir", "", "thư mục state của bgraph (mặc định <state>/bgraph của dự án)")
	_ = f.MarkHidden("state-dir")
	return c
}

func newTestAffectedCmd(stdio IO) *cobra.Command {
	var (
		base   string
		asJSON bool
		run    bool
	)
	c := &cobra.Command{
		Use:   "affected",
		Short: "Chọn (và chạy) các test bị ảnh hưởng bởi thay đổi so với một commit gốc",
		Long: `Chọn các test bị ảnh hưởng bởi thay đổi so với --base (mặc định HEAD), bằng bgraph nhúng trong Bint
(Node, Python, Rust, JVM, .NET, Go, PHP, Ruby). Thay đổi gồm phần đã commit kể từ điểm tách của --base
khỏi HEAD (merge-base), phần chưa commit và tệp chưa theo dõi. Phạm vi từ hẹp đến rộng:

  none     không test nào bị ảnh hưởng
  graph    đơn vị test chứng minh được từ đồ thị phụ thuộc (tệp test, gói Go, Cargo target, project…)
  package  nới tới gói/thư mục/target
  module   nới tới cả dự án (manifest đổi, import không phân giải được…)
  full     cả bộ (không có mốc, tệp CI hay toolchain pin đổi, nguồn chọn không dùng được)

Không bao giờ thu hẹp im lặng: không chắc thì nới rộng và ghi lý do. In phạm vi, base/head, tệp đổi,
lý do nới và lệnh chạy.

--run chạy luôn: lệnh bgraph dựng cho runner của dự án khi graph/package/module, eval.test_command
khi full, không chạy gì khi none. Bint thoát theo mã thoát của lệnh test, dùng được trong CI. Với --json,
đầu ra của lệnh test đi sang stderr.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := cwd()
			if err != nil {
				return err
			}
			out := stdio.Out
			if asJSON {
				out = stdio.Err
			}
			res, err := app.TestAffected(cmd.Context(), dir, app.TestAffectedOptions{Base: base, Run: run, Out: out})
			if err != nil {
				return err
			}
			sel := res.Selection
			if asJSON {
				v := map[string]any{"selection": sel, "command": res.Command, "ran": res.Ran}
				if res.Ran {
					v["exit_code"] = res.ExitCode
				}
				if err := writeJSON(stdio.Out, v); err != nil {
					return err
				}
			} else {
				fmt.Fprintf(stdio.Out, "scope: %s\n", sel.Scope)
				if sel.Source != "" {
					fmt.Fprintf(stdio.Out, "nguồn: %s\n", sel.Source)
				}
				fmt.Fprintf(stdio.Out, "base: %s\nhead: %s\n", orDash(sel.Base), orDash(sel.Head))
				fmt.Fprintf(stdio.Out, "tệp đổi: %d%s\n", sel.ChangedTotal, map[bool]string{true: " (chỉ liệt kê 200 đầu)"}[sel.Truncated])
				for _, f := range sel.Changed {
					fmt.Fprintf(stdio.Out, "  %s\n", f)
				}
				for _, w := range sel.Widening {
					fmt.Fprintf(stdio.Out, "nới → %s: %s %s %s\n", w.Tier, orDash(w.Path), w.Reason, w.Detail)
				}
				if len(sel.TestDirs) > 0 {
					fmt.Fprintf(stdio.Out, "thư mục test: %s\n", strings.Join(sel.TestDirs, " "))
				}
				if res.Command != "" {
					fmt.Fprintf(stdio.Out, "lệnh: %s\n", res.Command)
				}
			}
			if res.Ran && res.ExitCode != 0 {
				return withCode(res.ExitCode, fmt.Errorf("lệnh kiểm thử thoát với mã %d", res.ExitCode))
			}
			return nil
		},
	}
	f := c.Flags()
	f.StringVar(&base, "base", "", "commit/ref gốc để so thay đổi (mặc định HEAD)")
	f.BoolVar(&asJSON, "json", false, "xuất JSON")
	f.BoolVar(&run, "run", false, "chạy lệnh kiểm thử đã chọn và thoát theo mã của nó")
	return c
}
