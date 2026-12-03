package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"bint/internal/app"
)

func newUpdateCmd(stdio IO) *cobra.Command {
	var o app.UpdateOptions
	c := &cobra.Command{
		Use:   "update",
		Short: "Cập nhật Bint: tải bản release, hoặc build lại từ thư mục mã nguồn",
		Long: `Hai chế độ:

Release: tải bản dựng sẵn từ GitHub Release, kiểm SHA-256 theo SHA256SUMS rồi thay tệp đang chạy. Là mặc định
khi bản đang chạy là bản phát hành (phiên bản không có hậu tố "-dev"); --release hoặc --version ép chế độ này.
Đã đúng phiên bản thì không làm gì (--force để cài lại). Sau khi cài, các bint khác trong GOBIN, GOPATH/bin và
PATH đứng trước mà là bản build từ mã nguồn bị gỡ (--keep-source-build để giữ); bint khác chỉ được cảnh báo.
Biến môi trường như script cài: BINT_VERSION, BINT_DOWNLOAD_BASE, BINT_LATEST_URL, BINT_NO_VERIFY=1.

Mã nguồn: mặc định cho bản build từ mã nguồn, và khi có --source, --pull hoặc ` + app.SourceEnv + `. Chạy
` + "`go install ./cmd/bint`" + ` trong thư mục lấy theo thứ tự: --source, biến ` + app.SourceEnv + `, rồi thư mục mà
bản đang chạy được build từ đó (chỉ có khi build không dùng -trimpath). --pull chạy ` + "`git pull --ff-only`" + `
trước khi build; mặc định chỉ build mã hiện có, kể cả thay đổi chưa commit.

Sau khi cập nhật, chạy ` + "`bint init --update`" + ` (hoặc ` + "`bint sync`" + `) trong từng repository để
xuất bản skill gốc mới.`,
		Example: `  bint update
  bint update --release
  bint update --version 1.0.0
  bint update --pull
  bint update --source ~/src/bint`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			o.Out = stdio.Err
			if err := o.Validate(); err != nil {
				return usageError{err}
			}
			res, err := app.UpdateSelf(cmd.Context(), o)
			if res.Source != "" {
				fmt.Fprintf(stdio.Out, "Mã nguồn: %s\n", res.Source)
			}
			if err != nil {
				return err
			}
			if res.UpToDate {
				fmt.Fprintf(stdio.Out, "Đã là bản %s (%s); dùng --force để cài lại.\n", res.OldRev, res.Target)
				return nil
			}
			if res.Pulled != "" {
				fmt.Fprintf(stdio.Out, "git pull: %s\n", res.Pulled)
			}
			fmt.Fprintf(stdio.Out, "Đã cài: %s (%s → %s)\n", res.Target, orUnknown(res.OldRev), orUnknown(res.NewRev))
			if res.OldBackup != "" {
				fmt.Fprintf(stdio.Out, "Bản cũ được đổi tên thành %s (xoá được sau khi thoát lệnh này)\n", res.OldBackup)
			}
			for _, p := range res.Removed {
				fmt.Fprintf(stdio.Out, "Đã gỡ bản build từ mã nguồn: %s\n", p)
			}
			for _, w := range res.Warnings {
				fmt.Fprintf(stdio.Out, "! %s\n", w)
			}
			if res.Mismatch {
				fmt.Fprintf(stdio.Out, "! Bản đang chạy là %s, khác tệp vừa cài; kiểm tra PATH (`which bint`) nếu lệnh bint vẫn là bản cũ.\n", res.Current)
			}
			fmt.Fprintln(stdio.Out, "Cập nhật skill trong từng repository: bint init --update (hoặc bint sync)")
			return nil
		},
	}
	f := c.Flags()
	f.StringVar(&o.Source, "source", "", "thư mục mã nguồn Bint (mặc định: "+app.SourceEnv+" hoặc thư mục lúc build)")
	f.BoolVar(&o.Pull, "pull", false, "git pull --ff-only trước khi build")
	f.BoolVar(&o.Release, "release", false, "cài bản dựng sẵn từ GitHub Release")
	f.StringVar(&o.Version, "version", "", "phiên bản release cần cài, vd 1.0.0 (mặc định: mới nhất)")
	f.BoolVar(&o.Force, "force", false, "cài lại bản release dù đã đúng phiên bản")
	f.BoolVar(&o.KeepSourceBuild, "keep-source-build", false, "không gỡ các bản bint build từ mã nguồn")
	return c
}

func orUnknown(s string) string {
	if s == "" {
		return "không rõ"
	}
	return s
}
