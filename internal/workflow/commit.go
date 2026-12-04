package workflow

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"bint/internal/gitrepo"
	"bint/internal/task"
)

// Tự commit khi tác vụ done (workflow.commit: auto; Classification.Commit của phiếu).
//
// Chỉ commit các tệp CỦA TÁC VỤ, không cuốn thay đổi khác của người dùng (kể cả thứ họ đã `git add`): dùng
// `git commit --only <đường dẫn>` (commit nội dung cây làm việc của riêng các tệp đó, chỉ mục của tệp khác nguyên vẹn) nên hook
// pre-commit và danh tính git của người dùng chạy như thường; không dùng --no-verify. Tệp mới (chưa theo dõi) được `git add`
// trước và gỡ lại khỏi chỉ mục nếu commit không thành.
//
// Tập tệp: tác vụ shared = State.Touched (hợp tệp đổi qua các lượt b-feat; thay đổi ngoài b-feat như sửa tay hay tác vụ khác
// KHÔNG vào commit); tác vụ worktree = Landing.Files (tệp land vừa đưa về cây gốc).
//
// Bỏ qua cả commit (tác vụ vẫn done; State.Committed.Skipped và ghi chú của lượt chạy nêu lý do), không commit một phần, khi:
//   - phiếu không theo dõi riêng tệp của tác vụ (không có BaseTree) hoặc worktree chưa đưa về;
//   - một tệp của tác vụ lẫn thay đổi chưa commit có sẵn của người dùng (shared: blob ở BaseTree khác blob ở Base; worktree: tệp
//     đã có thay đổi chưa commit ở cây gốc TRƯỚC khi land);
//   - repo đang merge/rebase/cherry-pick/revert dở;
//   - hook pre-commit (hay git commit) lỗi;
//   - không còn gì để commit.
//
// Sổ phiếu `.bint/tasks/<id>/`: chỉ tệp ĐÃ được theo dõi và đang khác HEAD mới đi cùng commit. Sổ mới (chưa theo dõi) không tự
// vào: Bint còn ghi lại nó sau commit (đóng lượt chạy, ghi chú) nên bản trong commit luôn cũ ngay lập tức, và người dùng quyết định
// khi nào đưa sổ vào Git như trước nay. Mã commit chỉ ghi ở state cục bộ (Store.Annotate), không vào sổ.

const (
	commitTimeout  = 5 * time.Minute // hook pre-commit có thể chạy lint/test
	commitArgBatch = 20000           // trần độ dài đường dẫn trên một dòng lệnh git (Windows ~32k)
	// maxCommitNames là số tên tệp nêu trong một ghi chú.
	maxCommitNames = 8
)

// midOperation là tệp/thư mục trong git dir cho biết repo đang giữa merge/rebase/cherry-pick/revert.
var midOperation = []struct{ name, what string }{
	{"MERGE_HEAD", "merge"}, {"rebase-merge", "rebase"}, {"rebase-apply", "rebase/am"},
	{"CHERRY_PICK_HEAD", "cherry-pick"}, {"REVERT_HEAD", "revert"}, {"sequencer", "cherry-pick/revert nhiều commit"},
}

// autoCommit chạy ngay sau khi finalize đặt tác vụ done: commit các tệp của tác vụ nếu phiếu chọn auto, ghi kết quả vào phiếu,
// ghi chú của lượt chạy và nhật ký. Không bao giờ làm tác vụ hết done: mọi lỗi chỉ thành lý do bỏ qua.
func (r *Runner) autoCommit(ctx context.Context, rs *runState) {
	c := rs.t.State.Classification
	if c == nil || !c.AutoCommit() || rs.t.State.Committed != nil {
		return
	}
	rec := r.commitTask(ctx, rs.t)
	rec.At = r.at()
	if t, err := r.Tasks.Annotate(rs.t.State.ID, func(t *task.Task) error { t.State.Committed = &rec; return nil }); err == nil {
		rs.t = t
	} else {
		rs.res.Notes = append(rs.res.Notes, "không ghi được kết quả commit vào phiếu: "+err.Error())
	}
	rs.res.Commit = &rec
	if rec.SHA == "" {
		r.logf("Không tự commit: %s", rec.Skipped)
		rs.res.Notes = append(rs.res.Notes, "không tự commit (tác vụ vẫn done, thay đổi để chưa commit): "+rec.Skipped)
		return
	}
	r.logf("✓ Đã commit %s (%d tệp)", shortSHA(rec.SHA), len(rec.Files))
	if rec.Note != "" {
		rs.res.Notes = append(rs.res.Notes, "commit "+shortSHA(rec.SHA)+": "+rec.Note)
	}
	r.afterCommit(ctx, rs, rec.SHA)
}

// afterCommit chạy sau một commit thành công của tác vụ (sha là commit vừa tạo): HEAD vừa đổi nên tách ngay lượt làm mới bản ghi
// dynamic ngầm (không chờ CooldownMoved; bất đồng bộ, không lỗi), để task kế tiếp thu hẹp được theo mã vừa commit.
func (r *Runner) afterCommit(ctx context.Context, rs *runState, sha string) {
	root := r.Root
	if o := rs.t.State.Origin; o != "" {
		root = o // tác vụ worktree: commit nằm ở cây gốc, worktree có thể đã bị dọn
	}
	if RefreshDynamicAfterCommit(ctx, &r.Cfg, r.Tasks.Dir, root) {
		r.logf("Làm mới bản ghi dynamic ngầm sau commit %s", shortSHA(sha))
	}
}

func shortSHA(s string) string {
	if len(s) > 10 {
		return s[:10]
	}
	return s
}

// commitTask chọn tập tệp, kiểm các điều kiện bỏ qua rồi commit. Trả bản ghi có SHA (đã commit) hoặc Skipped.
func (r *Runner) commitTask(ctx context.Context, t *task.Task) task.CommitRecord {
	skip := func(format string, a ...any) task.CommitRecord {
		return task.CommitRecord{Skipped: fmt.Sprintf(format, a...)}
	}
	st := &t.State
	var root string
	var files []string
	var note []string
	switch {
	case st.Origin != "":
		if st.Landed == nil {
			return skip("tác vụ worktree chưa được đưa về cây gốc")
		}
		if len(st.Landed.Conflicts) > 0 {
			return skip("tệp đưa về còn dấu xung đột: %s", names(st.Landed.Conflicts))
		}
		root, files = st.Origin, slices.Clone(st.Landed.Files)
	default:
		if !st.TracksTouched() {
			return skip("phiếu không theo dõi riêng tệp của tác vụ (không có cây gốc BaseTree), không phân biệt được với thay đổi của người dùng")
		}
		var err error
		if root, err = r.RootFor(t); err != nil {
			return skip("%v", err)
		}
		files = slices.Clone(st.Touched)
	}
	files = slices.DeleteFunc(files, task.IsLedgerPath)
	sort.Strings(files)
	files = slices.Compact(files)
	if len(files) == 0 {
		return skip("tác vụ không đổi tệp nào để commit")
	}
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitTimeout)
	defer cancel()

	repo, err := gitrepo.Discover(cctx, root)
	if err != nil {
		return skip("không đọc được repository: %v", err)
	}
	for _, m := range midOperation {
		if _, err := os.Stat(filepath.Join(repo.GitDir, m.name)); err == nil {
			return skip("repository đang %s dở (%s)", m.what, m.name)
		}
	}
	// Git khác đang ghi index (phiếu chạy song song, agent, IDE): chờ nó xong thay vì để git add/commit hỏng giữa chừng.
	if err := waitIndexUnlocked(cctx, repo.GitDir); err != nil {
		return skip("%v", err)
	}
	if mixed := r.mixedFiles(cctx, root, t, files); len(mixed) > 0 {
		return skip("tệp của tác vụ lẫn thay đổi chưa commit có sẵn (của người dùng hay tác vụ khác), không tách được nên không commit một phần: %s", names(mixed))
	}

	// Tệp tồn tại mà chưa theo dõi (mới): git add trước để --only nhận; tệp vắng mặt và chưa từng theo dõi: bỏ.
	tracked, err := lsFiles(cctx, root, files)
	if err != nil {
		return skip("git ls-files: %v", err)
	}
	var toAdd, cands []string
	for _, f := range files {
		_, statErr := os.Lstat(filepath.Join(root, filepath.FromSlash(f)))
		switch {
		case statErr == nil && !tracked[f]:
			toAdd = append(toAdd, f)
			cands = append(cands, f)
		case statErr == nil || tracked[f]:
			cands = append(cands, f)
		}
	}
	rollback := func() {
		if len(toAdd) > 0 {
			for _, b := range PathBatches(toAdd, commitArgBatch) {
				retryOnIndexLock(cctx, repo.GitDir, func() (string, error) {
					return gitrepo.Run(cctx, root, append([]string{"--literal-pathspecs", "rm", "--cached", "-q", "--ignore-unmatch", "--"}, b...)...)
				})
			}
		}
	}
	for _, b := range PathBatches(toAdd, commitArgBatch) {
		if _, err := retryOnIndexLock(cctx, repo.GitDir, func() (string, error) {
			return gitrepo.Run(cctx, root, append([]string{"--literal-pathspecs", "add", "--"}, b...)...)
		}); err != nil {
			rollback()
			return skip("git add: %s", summarize(err.Error()))
		}
	}
	head := gitrepo.HeadCommit(cctx, root)
	changed, err := diffAgainstHead(cctx, root, head, cands)
	if err != nil {
		rollback()
		return skip("git diff: %s", summarize(err.Error()))
	}
	ledger := trackedLedgerChanges(cctx, root, st.ID, head)
	if len(changed) == 0 {
		rollback()
		return skip("không còn gì để commit (các tệp của tác vụ đã giống HEAD)")
	}
	if extra := r.outsideFeatNote(cctx, root, t, changed); extra != "" {
		note = append(note, extra)
	}
	commitFiles := append(slices.Clone(changed), ledger...)
	if len(ledger) > 0 {
		note = append(note, "kèm sổ phiếu đã theo dõi: "+names(ledger))
	}
	if gitrepo.Branch(cctx, root) == "" {
		note = append(note, "HEAD tách rời: commit không thuộc nhánh nào")
	}

	out, err := retryOnIndexLock(cctx, repo.GitDir, func() (string, error) { return runCommit(cctx, root, commitMessage(t), commitFiles) })
	if err != nil {
		rollback()
		return skip("git commit không thành (hook pre-commit hay lỗi khác): %s", summarize(out+" "+err.Error()))
	}
	sha := gitrepo.HeadCommit(cctx, root)
	if sha == "" || sha == head {
		rollback()
		return skip("git commit không tạo commit mới: %s", summarize(out))
	}
	return task.CommitRecord{SHA: sha, Files: commitFiles, Note: strings.Join(note, "; ")}
}

// mixedFiles liệt kê tệp của tác vụ lẫn thay đổi chưa commit có sẵn của người dùng.
func (r *Runner) mixedFiles(ctx context.Context, root string, t *task.Task, files []string) []string {
	st := &t.State
	var mixed []string
	if st.Origin != "" {
		// Worktree: tệp đã có thay đổi chưa commit ở cây gốc trước khi land (Landing.PreDirty). Không chấp nhận kể cả khi kết quả
		// khớp ảnh chụp lúc land: worktree dựng từ ảnh chụp cây gốc CÓ thay đổi chưa commit của người dùng, nên ảnh chụp của tác
		// vụ cũng mang thay đổi đó và "khớp" không chứng minh được tệp chỉ chứa việc của tác vụ.
		for _, f := range files {
			if slices.Contains(st.Landed.PreDirty, f) {
				mixed = append(mixed, f)
			}
		}
		return mixed
	}
	// Shared: thay đổi chưa commit có sẵn trước khi tác vụ bắt đầu = blob ở BaseTree khác blob ở commit gốc.
	for _, f := range files {
		if blobAt(ctx, root, st.BaseTree, f) != blobAt(ctx, root, st.Base, f) {
			mixed = append(mixed, f)
		}
	}
	return mixed
}

// outsideFeatNote nêu thay đổi ngoài các lượt b-feat (sửa tay, tác vụ khác) không vào commit; chỉ tác vụ shared.
func (r *Runner) outsideFeatNote(ctx context.Context, root string, t *task.Task, committed []string) string {
	if t.State.Origin != "" || !t.State.TracksTouched() {
		return ""
	}
	out, err := outsideFeat(ctx, root, r.Tasks, t, r.Cfg.Limits.ProtectedPaths)
	if err != nil {
		return ""
	}
	out = slices.DeleteFunc(out, func(f string) bool { return slices.Contains(committed, f) })
	if len(out) == 0 {
		return ""
	}
	return "không vào commit (đổi ngoài các lượt b-feat của tác vụ): " + names(out)
}

// blobAt là mã blob của tệp ở rev ("" khi rev rỗng hoặc tệp vắng).
func blobAt(ctx context.Context, root, rev, rel string) string {
	if rev == "" {
		return ""
	}
	out, err := gitrepo.Run(ctx, root, "rev-parse", "--verify", "-q", rev+":"+rel)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// lsFiles trả tập tệp (trong files) đã được theo dõi trong chỉ mục.
func lsFiles(ctx context.Context, root string, files []string) (map[string]bool, error) {
	out := map[string]bool{}
	for _, b := range PathBatches(files, commitArgBatch) {
		s, err := gitrepo.Run(ctx, root, append([]string{"--literal-pathspecs", "ls-files", "-z", "--"}, b...)...)
		if err != nil {
			return nil, err
		}
		for p := range strings.SplitSeq(s, "\x00") {
			if p != "" {
				out[p] = true
			}
		}
	}
	return out, nil
}

// diffAgainstHead trả tệp (trong files) mà cây làm việc khác HEAD (kể cả tệp mới đã `git add` và tệp bị xoá). Repo chưa có commit:
// mọi tệp đang có trong chỉ mục.
func diffAgainstHead(ctx context.Context, root, head string, files []string) ([]string, error) {
	var out []string
	for _, b := range PathBatches(files, commitArgBatch) {
		var args []string
		if head == "" {
			args = append([]string{"--literal-pathspecs", "ls-files", "-z", "--"}, b...)
		} else {
			args = append([]string{"--literal-pathspecs", "diff", "--name-only", "--no-renames", "-z", "HEAD", "--"}, b...)
		}
		s, err := gitrepo.Run(ctx, root, args...)
		if err != nil {
			return nil, err
		}
		for p := range strings.SplitSeq(s, "\x00") {
			if p != "" {
				out = append(out, p)
			}
		}
	}
	sort.Strings(out)
	return slices.Compact(out), nil
}

// trackedLedgerChanges là tệp sổ phiếu của tác vụ đã được theo dõi và đang khác HEAD.
func trackedLedgerChanges(ctx context.Context, root, id, head string) []string {
	if head == "" {
		return nil
	}
	dir := task.LedgerRel(id)
	tracked, err := lsFiles(ctx, root, []string{dir})
	if err != nil || len(tracked) == 0 {
		return nil
	}
	var all []string
	for f := range tracked {
		all = append(all, f)
	}
	changed, err := diffAgainstHead(ctx, root, head, all)
	if err != nil {
		return nil
	}
	return changed
}

// commitMessage dựng thông điệp: dòng đầu là tiêu đề phiếu (một dòng, gọn), thân có trailer Bint-Task.
func commitMessage(t *task.Task) string {
	return commitSubject(t.Ticket.Goal) + "\n\nBint-Task: " + t.State.ID
}

// commitSubject lấy dòng đầu không rỗng của mục tiêu, gộp khoảng trắng, cắt ở 72 ký tự.
func commitSubject(goal string) string {
	line := ""
	for l := range strings.SplitSeq(goal, "\n") {
		if l = strings.Join(strings.Fields(l), " "); l != "" {
			line = l
			break
		}
	}
	if line == "" {
		return "Bint: tác vụ"
	}
	const max = 72
	if utf8.RuneCountInString(line) <= max {
		return line
	}
	r := []rune(line)[:max-1]
	if i := strings.LastIndexByte(string(r), ' '); i > max/2 {
		return strings.TrimRight(string(r)[:i], " ,;:.-") + "…"
	}
	return string(r) + "…"
}

// runCommit chạy `git commit --only` cho đúng các đường dẫn files (đưa qua stdin, tách bằng NUL; không dính giới hạn độ dài
// dòng lệnh của Windows). Trả đầu ra gộp (để tóm tắt khi lỗi).
func runCommit(ctx context.Context, root, msg string, files []string) (string, error) {
	subject, body, _ := strings.Cut(msg, "\n\n")
	cmd := gitrepo.CommandContext(ctx, "-C", root, "--literal-pathspecs", "commit", "--only", "--pathspec-from-file=-", "--pathspec-file-nul",
		"-m", subject, "-m", body)
	cmd.Stdin = strings.NewReader(strings.Join(files, "\x00") + "\x00")
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	return buf.String(), err
}

// summarize rút gọn đầu ra git/hook thành vài dòng cuối (tối đa ~400 ký tự).
func summarize(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > 6 {
		lines = lines[len(lines)-6:]
	}
	out := strings.Join(strings.Fields(strings.Join(lines, " | ")), " ")
	if r := []rune(out); len(r) > 400 {
		out = "…" + string(r[len(r)-400:])
	}
	return out
}

// names nối tối đa maxCommitNames tên tệp, phần còn lại gộp thành "và N tệp khác".
func names(fs []string) string {
	if len(fs) <= maxCommitNames {
		return strings.Join(fs, ", ")
	}
	return strings.Join(fs[:maxCommitNames], ", ") + fmt.Sprintf(" và %d tệp khác", len(fs)-maxCommitNames)
}

// dirtyFiles liệt kê tệp (trong files) mà cây root đang có thay đổi chưa commit (sửa, xoá, mới chưa theo dõi, đã staged).
// Dùng ngay trước khi land để biết tệp nào đã lẫn thay đổi của người dùng. Lỗi git ⇒ coi mọi tệp là lẫn (bảo thủ).
func dirtyFiles(ctx context.Context, root string, files []string) []string {
	var out []string
	for _, b := range PathBatches(files, commitArgBatch) {
		s, err := gitrepo.Run(ctx, root, append([]string{"--literal-pathspecs", "status", "--porcelain=v1", "-z", "--no-renames",
			"--untracked-files=all", "--"}, b...)...)
		if err != nil {
			return slices.Clone(files)
		}
		for e := range strings.SplitSeq(s, "\x00") {
			if len(e) > 3 {
				out = append(out, e[3:])
			}
		}
	}
	sort.Strings(out)
	return slices.Compact(out)
}
