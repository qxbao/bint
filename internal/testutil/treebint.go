package testutil

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"
)

// Luồng workflow (trước b-review) chạy `bint task show` của PATH để phát hiện binary cũ hơn cấu hình
// (workflow.cliSkewCheck). Trên máy dev PATH thường có bản `go install` cũ: khi cây đang test thêm khoá cấu hình mới,
// bản đó không đọc được .bint/config.yml và kiểm thử bị chặn với lý do "binary cũ hơn cấu hình". MainWithBint dựng
// bint từ cây đang test (tiến trình con của RunTests nhận đường dẫn qua envTreeBint, không dựng lại); Isolate đặt thư
// mục chứa nó đầu PATH nên kết quả không phụ thuộc bint cài trên máy.
//
// Bản dựng được dùng chung giữa các tiến trình test qua thư mục đệm theo nội dung (TreeBintExe): `go build` có cache
// nhưng vẫn link lại và ghi binary mới (4–5 s trên Windows, cộng Defender quét), mà `bgraph record` (bint test record)
// chạy mỗi hàm test trong một tiến trình riêng, nên mỗi tiến trình dựng lại thì hàng nghìn test tốn thêm hàng giờ.

// envTreeBint: thư mục chứa bint dựng từ cây hiện tại (chỉ có tệp bint/bint.exe).
const envTreeBint = "BINT_TEST_TREE_BINT_DIR"

// treeBintStaleAfter: thư mục đệm không được dùng lâu hơn mức này thì bị xoá (mỗi lần dùng cập nhật mtime).
const treeBintStaleAfter = 24 * time.Hour

// MainWithBint như Main nhưng trước đó dựng bint từ cây đang test (xem đầu tệp); dùng trong TestMain của gói có
// kiểm thử chạy workflow tới b-review hay cách khác gọi `bint` trên PATH.
func MainWithBint(m *testing.M) {
	if os.Getenv(envTreeBint) == "" {
		exe, err := TreeBintExe()
		if err != nil {
			fmt.Fprintf(os.Stderr, "testutil: dựng bint từ cây hiện tại: %v\n", err)
			os.Exit(1)
		}
		os.Setenv(envTreeBint, filepath.Dir(exe))
	}
	code := RunTests(m)
	CleanupHarness()
	os.Exit(code)
}

// UseTreeBint báo cho Isolate thư mục chứa bint đã dựng từ cây đang test (gói tự dựng bint, như internal/cli), để
// Isolate đặt nó đầu PATH như MainWithBint mà không dựng thêm lần nữa. Thư mục chỉ nên chứa bint.
func UseTreeBint(dir string) { os.Setenv(envTreeBint, dir) }

// TreeBintExe trả đường dẫn bint dựng từ cây đang test, trong thư mục đệm <TEMP>/bint-tree-bint/<khoá> (thư mục chỉ chứa
// bint) với khoá là băm mọi đầu vào của `go build bint/cmd/bint` (treeBintKey): cây không đổi thì không dựng lại. Không
// được sửa hay xoá tệp trả về: tiến trình test khác có thể đang dùng.
func TreeBintExe() (string, error) {
	root, err := moduleRoot()
	if err != nil {
		return "", err
	}
	key, err := treeBintKey(root)
	if err != nil {
		return "", err
	}
	base := filepath.Join(os.TempDir(), "bint-tree-bint")
	if err := os.MkdirAll(base, 0o755); err != nil {
		return "", err
	}
	// Tên dài thật: TEMP trên Windows có thể ở dạng ngắn 8.3 (xem internal/cli/e2e_test.go).
	if long, lerr := filepath.EvalSymlinks(base); lerr == nil {
		base = long
	}
	dir := filepath.Join(base, key)
	exe := filepath.Join(dir, bintExeName())
	if _, err := os.Stat(exe); err == nil {
		now := time.Now()
		_ = os.Chtimes(dir, now, now)
		return exe, nil
	}
	sweepTreeBint(base, time.Now())
	// Dựng vào thư mục tạm rồi đổi tên cả thư mục: tiến trình khác hoặc thấy đủ binary hoặc không thấy gì. Hai tiến trình
	// cùng dựng một khoá thì bên đổi tên sau thua và dùng bản của bên kia.
	tmp, err := os.MkdirTemp(base, key+".tmp-")
	if err != nil {
		return "", err
	}
	out, err := exec.Command("go", "build", "-o", filepath.Join(tmp, bintExeName()), "bint/cmd/bint").CombinedOutput()
	if err != nil {
		os.RemoveAll(tmp)
		return "", fmt.Errorf("%v\n%s", err, out)
	}
	if err := os.Rename(tmp, dir); err != nil {
		os.RemoveAll(tmp)
		if _, serr := os.Stat(exe); serr != nil {
			return "", err
		}
	}
	return exe, nil
}

func bintExeName() string {
	if runtime.GOOS == "windows" {
		return "bint.exe"
	}
	return "bint"
}

// moduleRoot tìm thư mục có go.mod của module bint, đi lên từ thư mục hiện tại (thư mục gói khi chạy go test).
func moduleRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if b, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil {
			first, _, _ := strings.Cut(string(b), "\n")
			if strings.TrimSpace(first) == "module bint" {
				return dir, nil
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("không tìm thấy go.mod của module bint từ thư mục hiện tại")
		}
		dir = parent
	}
}

// treeBintEnv: biến môi trường đổi kết quả của `go build` (ngoài nội dung mã nguồn).
var treeBintEnv = []string{"GOFLAGS", "CGO_ENABLED", "GOEXPERIMENT", "GOAMD64", "GOARM64", "GOTOOLCHAIN", "GOWORK", "CC"}

// treeBintKey băm mọi đầu vào của `go build bint/cmd/bint`: phiên bản Go, GOOS/GOARCH, các biến treeBintEnv, go.mod,
// go.sum và mọi tệp dưới cmd/ và internal/ (gồm tệp nhúng bằng go:embed), trừ *_test.go và thư mục testdata, ".*", "_*"
// mà go build không biên dịch. Gói của bint chỉ nằm dưới cmd/ và internal/; thêm thư mục gói ở chỗ khác thì phải thêm vào đây.
func treeBintKey(root string) (string, error) {
	h := sha256.New()
	fmt.Fprintf(h, "bint-tree-bint-1\n%s %s/%s\n", runtime.Version(), runtime.GOOS, runtime.GOARCH)
	for _, k := range treeBintEnv {
		fmt.Fprintf(h, "env %s=%q\n", k, os.Getenv(k))
	}
	var files []string
	for _, f := range []string{"go.mod", "go.sum"} {
		if _, err := os.Stat(filepath.Join(root, f)); err == nil {
			files = append(files, f)
		}
	}
	for _, top := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			name := d.Name()
			if d.IsDir() {
				if p != filepath.Join(root, top) && (name == "testdata" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(name, "_test.go") || !d.Type().IsRegular() {
				return nil
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			files = append(files, filepath.ToSlash(rel))
			return nil
		})
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
	}
	sort.Strings(files)
	for _, f := range files {
		fh, err := os.Open(filepath.Join(root, filepath.FromSlash(f)))
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "file %q\n", f)
		_, err = io.Copy(h, fh)
		fh.Close()
		if err != nil {
			return "", err
		}
		fmt.Fprint(h, "\n")
	}
	return hex.EncodeToString(h.Sum(nil))[:24], nil
}

// sweepTreeBint xoá thư mục đệm (và thư mục dựng dở) không được dùng trong treeBintStaleAfter. Lỗi bị bỏ qua: trên
// Windows binary đang chạy không xoá được, để lượt sau.
func sweepTreeBint(base string, now time.Time) {
	ents, err := os.ReadDir(base)
	if err != nil {
		return
	}
	for _, e := range ents {
		info, err := e.Info()
		if err != nil || now.Sub(info.ModTime()) < treeBintStaleAfter {
			continue
		}
		_ = os.RemoveAll(filepath.Join(base, e.Name()))
	}
}
