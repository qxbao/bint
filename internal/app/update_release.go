package app

// Chế độ release của `bint update`: tải binary dựng sẵn từ GitHub Release, kiểm SHA-256, thay tệp đang chạy rồi
// gỡ các bản build từ mã nguồn còn che khuất. Logic tải/kiểm bám theo install.sh và install.ps1.

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"bint/internal/fsafe"
)

// Biến môi trường dùng chung với install.sh / install.ps1.
const (
	releaseVersionEnv  = "BINT_VERSION"
	releaseBaseEnv     = "BINT_DOWNLOAD_BASE"
	releaseLatestEnv   = "BINT_LATEST_URL"
	releaseNoVerifyEnv = "BINT_NO_VERIFY"

	defaultDownloadBase = "https://github.com/qxbao/bint/releases/download"
	defaultLatestURL    = "https://api.github.com/repos/qxbao/bint/releases/latest"

	releaseUserAgent = "bint-update"
	maxDownload      = 256 << 20
	// bintMainPath là đường dẫn gói main của Bint trong build info.
	bintMainPath = "bint/cmd/bint"
)

var releaseVersionRe = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)

// Thay được trong kiểm thử.
var (
	executablePath = os.Executable
	currentVersion = runningVersion
	releaseHTTP    = &http.Client{Timeout: 5 * time.Minute}
)

// IsReleaseVersion: phiên bản của binary phát hành. release.yml gắn Version bằng -ldflags ("vX.Y.Z[-rc.N]"), còn bản
// build từ mã nguồn mang giá trị mặc định "X.Y.Z-dev" (cli.Version). Không dựa vào build info: Go không ghi -ldflags
// khi build -trimpath, và bản release cũng có thông tin VCS.
func IsReleaseVersion(v string) bool {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	return releaseVersionRe.MatchString(v) && !strings.HasSuffix(v, "-dev")
}

// useRelease chọn chế độ: cờ tường minh trước, rồi yêu cầu mã nguồn (--source, --pull, BINT_SOURCE_DIR), cuối cùng
// theo loại binary đang chạy.
func (o UpdateOptions) useRelease() bool {
	switch {
	case o.Release || o.Version != "":
		return true
	case o.Source != "" || o.Pull || strings.TrimSpace(os.Getenv(SourceEnv)) != "":
		return false
	}
	return IsReleaseVersion(currentVersion())
}

func updateRelease(ctx context.Context, opts UpdateOptions, out io.Writer) (UpdateResult, error) {
	res := UpdateResult{Release: true}
	exe, err := executablePath()
	if err != nil {
		return res, fmt.Errorf("không xác định được tệp đang chạy: %w", err)
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	res.Current, res.Target = exe, exe
	current := strings.TrimPrefix(currentVersion(), "v")
	res.OldRev = current

	explicit := opts.Version
	if explicit == "" {
		explicit = strings.TrimSpace(os.Getenv(releaseVersionEnv))
	}
	version := explicit
	if version == "" {
		if version, err = latestRelease(ctx); err != nil {
			return res, err
		}
	}
	version = strings.TrimPrefix(version, "v")
	if !releaseVersionRe.MatchString(version) {
		return res, fmt.Errorf("phiên bản không hợp lệ %q (cần X.Y.Z hoặc X.Y.Z-rc.N)", version)
	}
	res.NewRev = version

	if !opts.Force && IsReleaseVersion(current) {
		// Không chỉ định phiên bản thì không tự hạ cấp (vd đang chạy bản mới hơn "latest").
		cmp, ok := compareVersions(current, version)
		if current == version || (explicit == "" && ok && cmp > 0) {
			res.UpToDate, res.NewRev = true, current
			return res, nil
		}
	}

	ext, binName := ".tar.gz", "bint"
	if runtime.GOOS == "windows" {
		ext, binName = ".zip", "bint.exe"
	}
	name := fmt.Sprintf("bint_%s_%s_%s", version, runtime.GOOS, runtime.GOARCH)
	asset := name + ext
	base := strings.TrimRight(envOr(releaseBaseEnv, defaultDownloadBase), "/") + "/v" + version + "/"

	fmt.Fprintf(out, "Tải %s\n", base+asset)
	archive, err := download(ctx, base+asset)
	if err != nil {
		return res, err
	}
	if os.Getenv(releaseNoVerifyEnv) == "1" {
		fmt.Fprintf(out, "! %s=1: bỏ qua kiểm SHA-256\n", releaseNoVerifyEnv)
	} else {
		sums, err := download(ctx, base+"SHA256SUMS")
		if err != nil {
			return res, err
		}
		if err := verifySHA256(sums, asset, archive); err != nil {
			return res, err
		}
		fmt.Fprintln(out, "SHA-256 khớp")
	}
	bin, err := extractBinary(archive, ext, name+"/"+binName)
	if err != nil {
		return res, fmt.Errorf("giải nén %s: %w", asset, err)
	}
	if res.OldBackup, err = replaceExecutable(exe, bin); err != nil {
		return res, err
	}
	if !opts.KeepSourceBuild {
		res.Removed, res.Warnings = removeShadowBuilds(exe)
	}
	return res, nil
}

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func download(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", releaseUserAgent)
	resp, err := releaseHTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("tải %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("tải %s: máy chủ trả %s", url, resp.Status)
	}
	return readLimited(resp.Body, url)
}

func readLimited(r io.Reader, what string) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxDownload+1))
	if err != nil {
		return nil, fmt.Errorf("đọc %s: %w", what, err)
	}
	if len(b) > maxDownload {
		return nil, fmt.Errorf("%s lớn hơn %d MiB", what, maxDownload>>20)
	}
	return b, nil
}

func latestRelease(ctx context.Context) (string, error) {
	url := envOr(releaseLatestEnv, defaultLatestURL)
	b, err := download(ctx, url)
	if err != nil {
		return "", fmt.Errorf("không tra được bản release mới nhất (đặt %s để bỏ bước này): %w", releaseVersionEnv, err)
	}
	var r struct {
		Tag string `json:"tag_name"`
	}
	if err := json.Unmarshal(b, &r); err != nil || r.Tag == "" {
		return "", fmt.Errorf("không có tag_name tại %s (đặt %s để chỉ định phiên bản)", url, releaseVersionEnv)
	}
	return r.Tag, nil
}

// verifySHA256 đối chiếu data với dòng của asset trong tệp dạng sha256sum ("<băm>  <tên>" hoặc "<băm> *<tên>").
func verifySHA256(sums []byte, asset string, data []byte) error {
	sum := sha256.Sum256(data)
	got := hex.EncodeToString(sum[:])
	for line := range strings.SplitSeq(string(sums), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == asset {
			if !strings.EqualFold(f[0], got) {
				return fmt.Errorf("SHA-256 không khớp cho %s (cần %s, nhận %s); chưa cài gì", asset, strings.ToLower(f[0]), got)
			}
			return nil
		}
	}
	return fmt.Errorf("%s không có trong SHA256SUMS; chưa cài gì", asset)
}

// extractBinary đọc đúng một mục want trong gói vào bộ nhớ (không giải ra đĩa nên không lo đường dẫn thoát thư mục).
func extractBinary(archive []byte, ext, want string) ([]byte, error) {
	missing := fmt.Errorf("gói không chứa %s", want)
	if ext == ".zip" {
		zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
		if err != nil {
			return nil, err
		}
		for _, f := range zr.File {
			if path.Clean(f.Name) != want || !f.Mode().IsRegular() {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			return readLimited(rc, want)
		}
		return nil, missing
	}
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, missing
		}
		if err != nil {
			return nil, err
		}
		if path.Clean(h.Name) == want && h.Typeflag == tar.TypeReg {
			return readLimited(tr, want)
		}
	}
}

// replaceExecutable thay exe bằng data qua tệp tạm cùng thư mục rồi đổi tên. Windows không cho ghi đè tệp đang chạy
// nên bản cũ được đổi tên trước (trả về trong backup) và được đặt lại nếu ghi hỏng.
func replaceExecutable(exe string, data []byte) (backup string, err error) {
	if runtime.GOOS == "windows" {
		backup = oldBackupPath(exe)
		if err := os.Rename(exe, backup); err != nil {
			return "", fmt.Errorf("đổi tên bản đang chạy để cài bản mới: %w", err)
		}
	}
	if err := fsafe.WriteAtomic(exe, data, 0o755); err != nil {
		if backup != "" {
			if rerr := os.Rename(backup, exe); rerr != nil {
				return backup, fmt.Errorf("ghi %s: %w; không trả lại được bản cũ (đang ở %s): %v", exe, err, backup, rerr)
			}
		}
		return "", fmt.Errorf("ghi %s: %w", exe, err)
	}
	return backup, nil
}

// shadowCandidates liệt kê nơi có thể còn bint khác: $GOBIN, $GOPATH/bin (không cần lệnh go) và các thư mục PATH đứng
// trước thư mục của target. target không nằm trong PATH thì chỉ lấy bint đầu tiên tìm thấy trong PATH.
func shadowCandidates(target string) []string {
	name := "bint"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	var dirs []string
	if d := os.Getenv("GOBIN"); d != "" {
		dirs = append(dirs, d)
	}
	gopath := os.Getenv("GOPATH")
	if gopath == "" {
		if home, err := os.UserHomeDir(); err == nil {
			gopath = filepath.Join(home, "go")
		}
	}
	for _, d := range filepath.SplitList(gopath) {
		dirs = append(dirs, filepath.Join(d, "bin"))
	}
	var before []string
	inPath := false
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(d) {
			continue
		}
		if samePath(d, filepath.Dir(target)) {
			inPath = true
			break
		}
		before = append(before, d)
	}
	for _, d := range before {
		dirs = append(dirs, d)
		if !inPath {
			if st, err := os.Stat(filepath.Join(d, name)); err == nil && !st.IsDir() {
				break
			}
		}
	}

	targetInfo, _ := os.Stat(target)
	var out []string
	var seen []os.FileInfo
next:
	for _, d := range dirs {
		if !filepath.IsAbs(d) {
			continue
		}
		p := filepath.Join(d, name)
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() || (targetInfo != nil && os.SameFile(st, targetInfo)) {
			continue
		}
		for _, s := range seen {
			if os.SameFile(s, st) {
				continue next
			}
		}
		seen = append(seen, st)
		out = append(out, p)
	}
	return out
}

// isSourceBuild chỉ nhận là bản build từ mã nguồn khi chắc chắn: build info đúng gói main của Bint và không có
// -trimpath (bản release và CI luôn -trimpath).
func isSourceBuild(p string) bool {
	bi, err := buildinfo.ReadFile(p)
	if err != nil || bi.Path != bintMainPath {
		return false
	}
	for _, s := range bi.Settings {
		if s.Key == "-trimpath" && s.Value == "true" {
			return false
		}
	}
	return true
}

// removeShadowBuilds gỡ các bản build từ mã nguồn khác target; tệp không chắc chắn chỉ được cảnh báo.
func removeShadowBuilds(target string) (removed, warnings []string) {
	for _, p := range shadowCandidates(target) {
		if !isSourceBuild(p) {
			warnings = append(warnings, fmt.Sprintf("còn một bint khác ở %s (không chắc là bản build từ mã nguồn nên giữ nguyên); kiểm PATH nếu lệnh bint không phải bản mới", p))
			continue
		}
		err := os.Remove(p)
		if err == nil {
			removed = append(removed, p)
			continue
		}
		// Windows: tệp đang chạy không xoá được nhưng đổi tên được.
		old := oldBackupPath(p)
		if rerr := os.Rename(p, old); rerr != nil {
			warnings = append(warnings, fmt.Sprintf("không gỡ được bản build từ mã nguồn %s: %v", p, err))
			continue
		}
		removed = append(removed, p+" (đang bị giữ, đổi tên thành "+old+")")
	}
	return removed, warnings
}
