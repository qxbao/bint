package cli

import (
	"fmt"
	"io"
	"time"

	"github.com/spf13/cobra"

	"bint/internal/app"
)

func newGCCmd(stdio IO) *cobra.Command {
	var dry, foreign, asJSON bool
	var minAge time.Duration
	c := &cobra.Command{
		Use:   "gc",
		Short: "Dọn thư mục trạng thái: worktree mồ côi, mục lạ (cache/build do agent để lại)",
		Long: `Dọn thư mục trạng thái của repository hiện tại (ngoài repository, vd. %LOCALAPPDATA%\bint\state\<repo-id>):
  - worktree mồ côi: gỡ worktree cùng nhánh bint/<id> của tác vụ đã kết thúc, khi không còn tệp chưa commit
    hay commit chưa gộp (cùng điều kiện với sửa nhanh worktree mồ côi của doctor); worktree còn giữ thay đổi
    chưa đưa về chỉ được liệt kê kèm lý do;
  - mục lạ: tệp/thư mục không do Bint tạo ngay dưới <state>, <state>/runtime và thư mục gốc chung chứa trạng thái
    mọi repository (chỉ khi state.dir là mặc định) — thường là cache Go/pnpm, tệp thực thi, thư mục tạm mà agent
    đặt vào đây. Mặc định chỉ liệt kê kèm dung lượng; --foreign xoá các mục không đổi trong --min-age gần nhất
    (chỉ người dùng chạy được).
--dry-run chỉ liệt kê đúng danh sách sẽ xoá. Không đụng tới cơ sở dữ liệu, tri thức hay hồ sơ tác vụ.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if foreign && !dry {
				if err := app.RequireHuman("bint gc --foreign"); err != nil {
					return err
				}
			}
			dir, err := cwd()
			if err != nil {
				return err
			}
			rep, gerr := app.StateGC(cmd.Context(), dir, app.StateGCOptions{DryRun: dry, Foreign: foreign, MinAge: minAge})
			if rep.StateDir == "" {
				return gerr
			}
			if asJSON {
				if err := writeJSON(stdio.Out, rep); err != nil {
					return err
				}
				return gerr
			}
			printStateGC(stdio.Out, rep, foreign)
			return gerr
		},
	}
	c.Flags().BoolVar(&dry, "dry-run", false, "chỉ liệt kê, không xoá")
	c.Flags().BoolVar(&foreign, "foreign", false, "xoá cả mục lạ cũ hơn --min-age (chỉ người dùng)")
	c.Flags().DurationVar(&minAge, "min-age", app.DefaultGCMinAge, "mục lạ có thay đổi gần hơn khoảng này thì giữ")
	c.Flags().BoolVar(&asJSON, "json", false, "in dạng JSON")
	return c
}

func mb(n int64) string { return fmt.Sprintf("%.1f MB", float64(n)/(1<<20)) }

func printStateGC(w io.Writer, rep app.StateGCReport, foreign bool) {
	will := "đã "
	if rep.DryRun {
		will = "sẽ "
	}
	fmt.Fprintf(w, "Thư mục trạng thái: %s\n", rep.StateDir)
	for _, g := range rep.Worktrees {
		switch {
		case g.Err != "":
			fmt.Fprintf(w, "✗ worktree %s: %s\n", g.Path, g.Err)
		case g.Remove:
			fmt.Fprintf(w, "%sgỡ worktree %s (%s; %s)\n", will, g.Path, mb(g.Bytes), g.Reason)
		default:
			fmt.Fprintf(w, "giữ worktree %s (%s): %s\n", g.Path, mb(g.Bytes), g.Blocked)
		}
	}
	var listed int64
	for _, f := range rep.Foreign {
		switch {
		case f.Err != "":
			fmt.Fprintf(w, "✗ mục lạ %s: %s\n", f.Path, f.Err)
		case f.Remove:
			fmt.Fprintf(w, "%sxoá mục lạ %s (%s)\n", will, f.Path, mb(f.Bytes))
		default:
			listed += f.Bytes
			fmt.Fprintf(w, "mục lạ %s (%s, sửa lần cuối %s)", f.Path, mb(f.Bytes), f.ModTime.Local().Format("2006-01-02 15:04"))
			if f.Note != "" {
				fmt.Fprintf(w, ": giữ, %s", f.Note)
			}
			fmt.Fprintln(w)
		}
	}
	if len(rep.Worktrees) == 0 && len(rep.Foreign) == 0 {
		fmt.Fprintln(w, "Không có gì để dọn.")
		return
	}
	fmt.Fprintf(w, "Giải phóng: %s%s\n", will, mb(rep.Freed))
	if !foreign && listed > 0 {
		fmt.Fprintf(w, "Mục lạ chiếm %s; xem lại rồi chạy `bint gc --foreign` để xoá (thêm --dry-run để xem trước).\n", mb(listed))
	}
}
