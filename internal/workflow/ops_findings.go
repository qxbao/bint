package workflow

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"bint/internal/gitrepo"
	"bint/internal/task"
)

// ErrFindingInput bọc lỗi đầu vào của thao tác trên phát hiện (ID không có, kết cục sai, thiếu commit/lý do).
// Lớp app đổi nó thành lỗi cách dùng.
var ErrFindingInput = errors.New("đầu vào phát hiện không hợp lệ")

func findingInputf(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrFindingInput, fmt.Sprintf(format, a...))
}

// FindingView là một phát hiện kèm kết cục hiệu lực.
type FindingView struct {
	TaskID  string
	Round   int
	Finding task.Finding
	Outcome task.OutcomeRecord
	// History là mọi lần đặt kết cục (rỗng = chưa từng đặt, kết cục mặc định open).
	History []task.OutcomeRecord
	// Status là trạng thái suy ra (task.FindingStatuses): open | fixed-unverified | verified-fixed | not-fixed | fixed | wontfix | deferred.
	Status string
}

// ViewFindings nạp mọi phát hiện của một tác vụ kèm kết cục. Hỏng review.json/findings.json trả lỗi.
func ViewFindings(t *task.Task) ([]FindingView, error) {
	rev, err := t.LoadReview()
	if err != nil {
		return nil, err
	}
	out, err := t.LoadOutcomes()
	if err != nil {
		return nil, err
	}
	st := task.FindingStatuses(rev, out, t.State.FixedReviewRound, t.State.AnswerFixedRound)
	var views []FindingView
	for _, r := range rev.Rounds {
		for _, f := range r.Findings {
			views = append(views, FindingView{TaskID: t.State.ID, Round: r.Round, Finding: f,
				Outcome: out.Effective(f.ID), History: out.History(f.ID), Status: st[f.ID]})
		}
	}
	return views, nil
}

// lookupFinding tìm một phát hiện theo ID; ID không có là lỗi đầu vào.
func (e *Env) lookupFinding(id string) (*task.Task, FindingView, error) {
	t, f, round, err := e.Tasks.LoadFinding(id)
	if err != nil {
		return nil, FindingView{}, findingInputf("%v", err)
	}
	out, err := t.LoadOutcomes()
	if err != nil {
		return nil, FindingView{}, err
	}
	status := task.StatusOpen
	if rev, err := t.LoadReview(); err == nil {
		status = cmp.Or(task.FindingStatuses(rev, out, t.State.FixedReviewRound, t.State.AnswerFixedRound)[f.ID], status)
	}
	return t, FindingView{TaskID: t.State.ID, Round: round.Round, Finding: *f, Outcome: out.Effective(f.ID),
		History: out.History(f.ID), Status: status}, nil
}

// SetFindingOutcome đặt kết cục cho một hoặc nhiều phát hiện (ghi chỉ-thêm vào findings.json của từng tác vụ).
// Kiểm hết đầu vào trước khi ghi: lỗi đầu vào thì không ghi gì. fixed cần commit có thật (lưu SHA đầy đủ);
// rejected và deferred cần lý do. Trả về các bản ghi đã ghi.
func (e *Env) SetFindingOutcome(ctx context.Context, ids []string, outcome, commit, reason string) ([]task.OutcomeRecord, error) {
	outcome = strings.ToLower(strings.TrimSpace(outcome))
	commit, reason = strings.TrimSpace(commit), strings.TrimSpace(reason)
	if !task.ValidOutcome(outcome) {
		return nil, findingInputf("kết cục %q không hợp lệ (%s)", outcome, strings.Join(task.FindingOutcomes, " | "))
	}
	if len(ids) == 0 {
		return nil, findingInputf("thiếu ID phát hiện")
	}
	switch outcome {
	case task.OutcomeFixed:
		if commit == "" {
			return nil, findingInputf("fixed cần --commit trỏ tới commit đã sửa")
		}
		full, err := gitrepo.Run(ctx, e.Root, "rev-parse", "--verify", "-q", commit+"^{commit}")
		if err != nil || strings.TrimSpace(full) == "" {
			return nil, findingInputf("--commit %q không phải commit có thật trong repository", commit)
		}
		commit = strings.TrimSpace(full)
	case task.OutcomeRejected, task.OutcomeDeferred:
		if reason == "" {
			return nil, findingInputf("%s cần --reason", outcome)
		}
		commit = ""
	default:
		commit = ""
	}
	byTask := map[string][]task.OutcomeRecord{}
	seen := map[string]bool{}
	at, by := e.at(), e.actor()
	for _, id := range ids {
		t, v, err := e.lookupFinding(id)
		if err != nil {
			return nil, err
		}
		if seen[v.Finding.ID] {
			continue
		}
		seen[v.Finding.ID] = true
		byTask[t.State.ID] = append(byTask[t.State.ID], task.OutcomeRecord{Finding: v.Finding.ID, Outcome: outcome,
			Commit: commit, Reason: reason, By: by, At: at})
	}
	taskIDs := make([]string, 0, len(byTask))
	for id := range byTask {
		taskIDs = append(taskIDs, id)
	}
	sort.Strings(taskIDs)
	var all []task.OutcomeRecord
	var written []string
	for _, tid := range taskIDs {
		recs := byTask[tid]
		if _, err := e.Tasks.Update(tid, e.now(), func(t *task.Task) error { return t.AppendOutcomes(recs...) }); err != nil {
			if len(written) > 0 {
				return all, fmt.Errorf("%w (đã ghi: %s)", err, strings.Join(written, ", "))
			}
			return all, err
		}
		for _, r := range recs {
			written = append(written, r.Finding)
		}
		all = append(all, recs...)
	}
	return all, nil
}

// fromFindings phân giải các phát hiện làm nguồn của phiếu sửa: bỏ trùng; fixed/rejected hoặc ID không có là
// lỗi đầu vào. Trả về phát hiện theo thứ tự nhập và tập đường dẫn (bỏ trùng, đã sắp xếp).
func (e *Env) fromFindings(ids []string) ([]FindingView, []string, error) {
	var views []FindingView
	seen := map[string]bool{}
	paths := map[string]bool{}
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			continue
		}
		_, v, err := e.lookupFinding(id)
		if err != nil {
			return nil, nil, err
		}
		if seen[v.Finding.ID] {
			continue
		}
		seen[v.Finding.ID] = true
		if o := v.Outcome.Outcome; o == task.OutcomeFixed || o == task.OutcomeRejected {
			return nil, nil, findingInputf("phát hiện %s đã %s: chỉ lập phiếu sửa từ phát hiện open hoặc deferred", v.Finding.ID, o)
		}
		views = append(views, v)
		if v.Finding.Path != "" {
			paths[v.Finding.Path] = true
		}
	}
	if len(views) == 0 {
		return nil, nil, findingInputf("thiếu ID phát hiện")
	}
	sorted := make([]string, 0, len(paths))
	for p := range paths {
		sorted = append(sorted, p)
	}
	sort.Strings(sorted)
	return views, sorted, nil
}

// findingsRequest dựng mô tả phiếu sửa: phần người viết (nếu có) rồi từng phát hiện.
func findingsRequest(user string, views []FindingView) string {
	var b strings.Builder
	user = strings.TrimSpace(user)
	if user != "" {
		b.WriteString(user + "\n\n")
	} else {
		fmt.Fprintf(&b, "Sửa %d phát hiện review\n\n", len(views))
	}
	b.WriteString("Phát hiện cần sửa:\n")
	for _, v := range views {
		f := v.Finding
		loc := f.Path
		if loc != "" && f.Lines != "" {
			loc += ":" + f.Lines
		}
		fmt.Fprintf(&b, "- %s [%s/%s] %s", f.ID, f.Kind, f.Severity, f.Title)
		if loc != "" {
			fmt.Fprintf(&b, " (%s)", loc)
		}
		if v.Outcome.Outcome == task.OutcomeDeferred {
			b.WriteString(" [deferred]")
		}
		b.WriteString("\n")
		if f.Evidence != "" {
			fmt.Fprintf(&b, "  Bằng chứng: %s\n", strings.ReplaceAll(strings.TrimSpace(f.Evidence), "\n", " "))
		}
	}
	return b.String()
}

// closeOutcome là kết quả đóng phát hiện gốc của một phiếu sửa: marked là phát hiện vừa đánh dấu fixed; kept là phát hiện còn mở kèm lý do
// (nhóm theo lý do, giữ thứ tự); warns là cảnh báo (không đọc được phát hiện, không ghi được sổ).
type closeOutcome struct {
	marked []string
	kept   []keptFindings
	warns  []string
}

type keptFindings struct {
	reason string
	ids    []string
}

func (c *closeOutcome) keep(reason, id string) {
	for i := range c.kept {
		if c.kept[i].reason == reason {
			c.kept[i].ids = append(c.kept[i].ids, id)
			return
		}
	}
	c.kept = append(c.kept, keptFindings{reason: reason, ids: []string{id}})
}

// commitFiles liệt kê tệp commit sha đổi (tương đối với gốc repo, dấu /). Lỗi git trả lỗi.
func (e *Env) commitFiles(ctx context.Context, sha string) (map[string]bool, error) {
	out, err := gitrepo.Run(ctx, e.Root, "diff-tree", "--no-commit-id", "--name-only", "-r", "-z", "--root", sha)
	if err != nil {
		return nil, err
	}
	files := map[string]bool{}
	for p := range strings.SplitSeq(out, "\x00") {
		if p != "" {
			files[p] = true
		}
	}
	return files, nil
}

func cleanRel(p string) string {
	return strings.TrimPrefix(path.Clean(filepath.ToSlash(strings.TrimSpace(p))), "./")
}

// closeSourceFindings đánh dấu fixed các phát hiện gốc của phiếu sửa t (State.FromFindings, do `task new --from-findings` lưu) khi t đã
// done. Bint tự làm ở bước hoàn tất (Runner.finalize), không phải agent gọi `bint findings set` (lệnh chỉ dành cho người), nên không
// qua RequireHuman. Chỉ đụng phát hiện có kết cục open hoặc deferred; chạy lại không ghi thêm (idempotent). Chỉ đóng khi chắc chắn:
//   - phiếu do người lập (State.FromFindingsByHuman); phiếu agent lập thì người xác nhận;
//   - không có lát đã bỏ (Slices);
//   - có commit thật của phiếu (giữ bất biến "fixed cần commit") và phát hiện không nêu đường dẫn hoặc đường dẫn nằm trong commit.
//
// Không đóng được thì phát hiện giữ nguyên và nằm trong kept kèm lý do. Không bao giờ làm hỏng việc hoàn tất.
func (e *Env) closeSourceFindings(ctx context.Context, t *task.Task, commit string) closeOutcome {
	var res closeOutcome
	if t == nil || t.State.Status != task.StatusDone || len(t.State.FromFindings) == 0 {
		return res
	}
	blanket := "" // lý do chặn mọi phát hiện của phiếu
	switch {
	case !t.State.FromFindingsByHuman:
		blanket = "phiếu do agent lập từ phát hiện nên cần người xác nhận đã sửa"
	case slices.ContainsFunc(t.State.Slices, func(s task.Slice) bool { return s.Status == task.SliceDiscarded }):
		blanket = "phiếu có lát đã bỏ (discard) nên chưa chắc đã sửa đủ"
	}
	var files map[string]bool
	if blanket == "" {
		if commit != "" {
			if full, err := gitrepo.Run(ctx, e.Root, "rev-parse", "--verify", "-q", commit+"^{commit}"); err == nil && strings.TrimSpace(full) != "" {
				commit = strings.TrimSpace(full)
				if files, err = e.commitFiles(ctx, commit); err != nil {
					blanket = "không đọc được tệp của commit " + shortSHA(commit) + ": " + err.Error()
				}
			} else {
				commit = ""
			}
		}
		if blanket == "" && commit == "" {
			blanket = "phiếu chưa có commit (fixed cần commit)"
		}
	}
	reason := "phiếu sửa " + t.State.ID + " đã hoàn thành"
	byTask := map[string][]task.OutcomeRecord{}
	seen := map[string]bool{}
	var order []string
	at := e.at()
	for _, id := range t.State.FromFindings {
		src, v, err := e.lookupFinding(id)
		if err != nil {
			res.warns = append(res.warns, fmt.Sprintf("không đánh dấu được phát hiện %s: %v", id, err))
			continue
		}
		if seen[v.Finding.ID] {
			continue
		}
		seen[v.Finding.ID] = true
		if o := v.Outcome.Outcome; o != task.OutcomeOpen && o != task.OutcomeDeferred {
			continue // đã fixed/rejected: không đụng
		}
		if blanket != "" {
			res.keep(blanket, v.Finding.ID)
			continue
		}
		if p := cleanRel(v.Finding.Path); v.Finding.Path != "" && !files[p] {
			res.keep("commit "+shortSHA(commit)+" không đụng đường dẫn của phát hiện", v.Finding.ID)
			continue
		}
		if _, ok := byTask[src.State.ID]; !ok {
			order = append(order, src.State.ID)
		}
		byTask[src.State.ID] = append(byTask[src.State.ID], task.OutcomeRecord{Finding: v.Finding.ID, Outcome: task.OutcomeFixed,
			Commit: commit, Reason: reason, By: "bint:" + t.State.ID, At: at})
	}
	for _, tid := range order {
		recs := byTask[tid]
		if _, err := e.Tasks.Update(tid, e.now(), func(st *task.Task) error {
			// Đọc lại trong khoá: kết cục có thể vừa được người đặt (chạy song song) hoặc lần trước đã ghi.
			out, err := st.LoadOutcomes()
			if err != nil {
				return err
			}
			var todo []task.OutcomeRecord
			for _, r := range recs {
				if o := out.Effective(r.Finding).Outcome; o == task.OutcomeOpen || o == task.OutcomeDeferred {
					todo = append(todo, r)
				}
			}
			recs = todo
			if len(todo) == 0 {
				return nil
			}
			return st.AppendOutcomes(todo...)
		}); err != nil {
			res.warns = append(res.warns, fmt.Sprintf("không ghi được kết cục fixed cho phát hiện của phiếu %s: %v", tid, err))
			continue
		}
		for _, r := range recs {
			res.marked = append(res.marked, r.Finding)
		}
	}
	return res
}

// closeFindingsNote chạy ở finalize ngay sau khi tác vụ done và sau tự commit: đóng phát hiện gốc của phiếu sửa (closeSourceFindings) và ghi
// vào ghi chú của lượt chạy cái đã đóng, cái còn mở kèm lệnh để người đóng. Phiếu không có nguồn phát hiện: không làm gì.
func (r *Runner) closeFindingsNote(ctx context.Context, rs *runState) {
	commit := ""
	if rs.res.Commit != nil {
		commit = rs.res.Commit.SHA
	}
	if commit == "" && rs.t.State.Committed != nil {
		commit = rs.t.State.Committed.SHA
	}
	c := r.closeSourceFindings(ctx, rs.t, commit)
	if len(c.marked) > 0 {
		note := fmt.Sprintf("Đã đánh dấu %d phát hiện là đã sửa: %s (commit %s)", len(c.marked), strings.Join(c.marked, ", "), shortSHA(commit))
		r.logf("✓ %s", note)
		rs.res.Notes = append(rs.res.Notes, note)
	}
	sha := "<sha>"
	if commit != "" {
		sha = commit
	}
	for _, k := range c.kept {
		note := fmt.Sprintf("Giữ %d phát hiện còn mở (%s): %s; sau khi xem xét, người đóng bằng: bint findings set fixed %s --commit %s",
			len(k.ids), k.reason, strings.Join(k.ids, ", "), strings.Join(k.ids, " "), sha)
		r.logf("! %s", note)
		rs.res.Notes = append(rs.res.Notes, note)
	}
	rs.res.Notes = append(rs.res.Notes, c.warns...)
}
