// Package dynrec tạo và làm mới bản ghi của lớp dynamic bgraph (`bgraph record`) cho Bint: lệnh `bint test record`, kiểm tra bản ghi cũ/thiếu,
// và lượt làm mới chạy nền do các lần chọn test kích hoạt (MaybeRefresh). Bản ghi nằm ở <state>/bgraph/dynamic/<eco>.jsonl, đúng chỗ
// bgraph.Select đọc, nên không cần `--out` hay `dynamic import`.
//
// Bản ghi khoá theo đường dẫn tương đối của repo và blob OID nội dung tệp (không có đường dẫn tuyệt đối của checkout; vân tay môi trường
// cũng không) nên còn dùng được qua các commit tới khi một phụ thuộc đổi, và ghi ở checkout nào cũng dùng được ở checkout khác của repo.
// bgraph từ chối ghi cây khác HEAD, nên cây chính bẩn thì ghi trong worktree tạm tách rời ở HEAD (Options.Worktree) chứ không chờ cây sạch;
// cây sạch thì ghi tại chỗ. Lượt nền không chạy quá một lần mỗi cooldown, trừ lượt ngay sau commit (RefreshAfterCommit) và lượt con tự
// đuổi theo HEAD đã đổi (RecordFollowing).
package dynrec

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/qxbao/bgraph"

	"bint/internal/fsafe"
	"bint/internal/fslock"
	"bint/internal/gitrepo"
)

// Ecos là các hệ sinh thái có lớp dynamic mà `bgraph dynamic status` kiểm tra được (thứ tự của bgraph).
var Ecos = []string{"python", "node", "jvm", "dotnet", "ruby", "php", "go", "rust", "dart", "elixir"}

// Thời gian chờ giữa hai lượt làm mới nền, theo kết cục lượt trước.
const (
	CooldownOK    = 6 * time.Hour
	CooldownDirty = 15 * time.Minute
	CooldownFail  = time.Hour
	// CooldownMoved: khoảng tối thiểu giữa hai lượt do lần chọn test kích hoạt khi HEAD đã đổi sau lượt ok (chuỗi commit liền nhau gộp vào một
	// lượt). Lượt ngay sau commit (RefreshAfterCommit) không chờ khoảng này: commit thứ hai trong khoảng đó nếu bị bỏ thì không có bộ hẹn giờ
	// nào bù lại.
	CooldownMoved = 10 * time.Minute
	// MaxFollowRounds là số vòng ghi tối đa của một lượt nền khi HEAD đổi giữa chừng (RecordFollowing).
	MaxFollowRounds = 5
)

// ErrDirty: cây làm việc khác HEAD, bgraph không ghi (dùng AllowDirty để ghi tay).
var ErrDirty = errors.New("cây làm việc khác HEAD (commit hoặc stash, hoặc dùng --allow-dirty)")

// ErrIsolatedChanged: worktree tạm bị đổi trong lúc ghi (test ghi tệp vào cây làm việc của nó). Khác ErrMoved: worktree không có ai khác
// sửa nên làm lại sẽ ra y hệt, vì thế đây là lỗi (cooldown lỗi) chứ không phải "chờ cây đứng yên".
var ErrIsolatedChanged = errors.New("worktree tạm bị đổi trong lúc ghi (test sửa tệp trong cây làm việc)")

// ErrBusy: đang có lượt record khác giữ khoá.
var ErrBusy = errors.New("đang có lượt record khác chạy")

// Runners là tham số và biến môi trường runner chuyển cho bgraph (bgraph.Options.RunnerArgs/RunnerEnv): bản ghi được làm với chúng và chỉ
// dùng được khi lần chọn có cùng tham số, nên lượt ghi, lượt xem trạng thái và lần chọn phải dùng cùng một Runners.
type Runners struct {
	Args map[string][]string
	Env  map[string][]string
}

func (rn Runners) open(ctx context.Context, root, stateDir string) (*bgraph.Index, error) {
	return bgraph.Open(ctx, root, bgraph.Options{StateDir: stateDir, RunnerArgs: rn.Args, RunnerEnv: rn.Env})
}

// key là dạng chuỗi ổn định của rn (khoá cache).
func (rn Runners) key() string {
	var b strings.Builder
	for _, m := range []map[string][]string{rn.Args, rn.Env} {
		for _, k := range slices.Sorted(maps.Keys(m)) {
			b.WriteString(k + "=" + strings.Join(m[k], "\x1f") + "\x1e")
		}
		b.WriteString("\x1d")
	}
	return b.String()
}

// Options của Record.
type Options struct {
	// Runners: tham số runner của dự án (workflow.DynamicRunners).
	Runners  Runners
	Root     string // thư mục trong repo
	StateDir string // <state>/bgraph; rỗng là lỗi (bgraph không có chỗ ghi)
	// Eco: các hệ sinh thái cần ghi, rỗng: theo bgraph ([dynamic_layer] ecosystems của bgraph.toml, không có thì mọi hệ sinh thái có đơn vị test).
	Eco        []string
	Units      string // glob đơn vị test
	Jobs       int    // <= 0: mặc định của bgraph
	Timeout    time.Duration
	AllowDirty bool
	// Worktree dựng worktree tạm tách rời ở một commit (nil: không có, ghi tại Root). Khác nil, Root khác HEAD, không AllowDirty và mọi hệ
	// sinh thái cần ghi là Go thì lượt ghi chạy trong worktree tạm ở HEAD của Root thay vì trả ErrDirty.
	Worktree TempWorktree
	// SweepWorktrees gỡ worktree tạm mồ côi của các lượt ghi trước (nil: không dọn); gọi trước mỗi lần dựng, khi đang giữ khoá độc quyền.
	SweepWorktrees func(ctx context.Context)
	// IfStale: chỉ ghi lại các hệ sinh thái có đơn vị test mà bản ghi thiếu hoặc cũ (Stale); không có gì cũ thì không ghi.
	IfStale  bool
	Progress func(done, total int, rec bgraph.DynamicRecord, elapsed time.Duration, tail string)
	// record thay lời gọi bgraph trong kiểm thử (nil: ix.Record).
	record recordFunc
}

// TempWorktree dựng worktree tạm tách rời ở commit và trả thư mục của nó cùng hàm gỡ (gọi được cả khi ctx đã bị huỷ), ví dụ
// workflow.AddTempWorktree.
type TempWorktree func(ctx context.Context, commit string) (dir string, cleanup func(), err error)

// Result là kết quả của Record.
type Result struct {
	// Stale: các hệ sinh thái được xác định là thiếu/cũ (chỉ với IfStale).
	Stale []string
	// Summary của lượt ghi; zero khi không ghi gì (Ran=false).
	Summary bgraph.RecordSummary
	Ran     bool
	// Isolated: lượt ghi chạy trong worktree tạm ở HEAD (cây chính khác HEAD); Commit là HEAD đó.
	Isolated bool
	Commit   string
}

// Stale trả các hệ sinh thái trong ecos có đơn vị test mà bản ghi ở HEAD thiếu hoặc cũ: không dùng được bản nào, hoặc dưới nửa số đơn vị đã ghi còn dùng được.
func Stale(ctx context.Context, ix *bgraph.Index, ecos []string) []string {
	var out []string
	for _, e := range ecos {
		st, err := ix.DynamicStatusOf(ctx, e)
		if err == nil && isStale(st) {
			out = append(out, e)
		}
	}
	return out
}

// EcoStatus là trạng thái bản ghi của một hệ sinh thái so với HEAD (bgraph `dynamic status --eco`), kèm kết luận cũ/mới.
type EcoStatus struct {
	bgraph.DynamicStatus
	// Stale: có đơn vị test mà bản ghi thiếu hoặc cũ (cùng tiêu chí với Stale/IfStale).
	Stale bool `json:"stale"`
}

// unusableIncomplete là lý do của bgraph (DynamicStatus.Unusable) cho bản ghi chưa đủ: test chạy tiến trình không đo được (git, binary
// không gắn coverage), bị bỏ qua... Bản ghi như vậy không bao giờ thu hẹp, ghi lại cũng ra cùng kết luận khi mã không đổi.
const unusableIncomplete = "incomplete record"

// unusableStale là lý do của bgraph cho bản ghi đầy đủ mà một phụ thuộc đã đổi từ lúc ghi.
const unusableStale = "stale (a dependency changed since)"

// resumable: hệ sinh thái mà bgraph ghi tiếp được (RecordOptions.Resume): lượt làm mới chỉ chạy lại hàm test có bản ghi cũ hoặc chưa có.
func resumable(eco string) bool { return eco == "go" }

// complete là số bản ghi đầy đủ trong môi trường hiện tại (dùng được hoặc cũ): bản ghi chưa đủ không tính.
func complete(st bgraph.DynamicStatus) int { return st.CurrentEnv - st.Unusable[unusableIncomplete] }

// isStale là tiêu chí cũ/thiếu dùng chung: có đơn vị test, môi trường tính được, và chưa có bản ghi nào của môi trường hiện tại, hoặc:
//   - hệ ghi tiếp được (Go): còn một bản ghi đầy đủ cũ: lượt làm mới chỉ chạy lại các hàm bị ảnh hưởng, nên bản ghi theo kịp từng commit;
//   - hệ khác: dưới nửa số bản ghi đầy đủ còn dùng được, vì lượt làm mới ghi lại cả bộ.
//
// Bản ghi chưa đủ không tính: ở bint phần lớn test E2E chạy git nên luôn chưa đủ, tính cả chúng thì bản ghi luôn "cũ" và lượt nền ghi lại
// (hàng giờ) mỗi lần hết cooldown mà không thu hẹp thêm được gì.
func isStale(st bgraph.DynamicStatus) bool {
	if st.TestUnits == 0 || st.EnvError != "" {
		return false
	}
	if st.CurrentEnv == 0 {
		return true
	}
	if resumable(st.Eco) {
		return st.Unusable[unusableStale] > 0
	}
	return st.Usable*2 < complete(st)
}

// Status trả trạng thái bản ghi của các hệ sinh thái trong ecos (rỗng: mọi hệ sinh thái có lớp dynamic), bỏ hệ sinh thái không có bản ghi lẫn đơn vị test.
// Mọi hệ sinh thái đều đi qua DynamicStatusOf của bgraph, không riêng Go.
func Status(ctx context.Context, root, stateDir string, ecos []string, rn Runners) ([]EcoStatus, error) {
	if stateDir == "" {
		return nil, errors.New("không xác định được thư mục state của bgraph (dự án chưa `bint init`?)")
	}
	ix, err := rn.open(ctx, root, stateDir)
	if err != nil {
		return nil, err
	}
	defer ix.Close()
	if len(ecos) == 0 {
		ecos = Ecos
	}
	var out []EcoStatus
	for _, e := range ecos {
		st, err := ix.DynamicStatusOf(ctx, e)
		if err != nil {
			return out, fmt.Errorf("%s: %w", e, err)
		}
		if st.Records == 0 && st.TestUnits == 0 {
			continue
		}
		out = append(out, EcoStatus{DynamicStatus: st, Stale: isStale(st)})
	}
	return out, nil
}

// lockPath, markerPath và logPath nằm cạnh thư mục bgraph, ngoài cây DataWatch theo dõi.
func lockPath(stateDir string) string   { return filepath.Join(stateDir, "dynamic-refresh.lock") }
func markerPath(stateDir string) string { return filepath.Join(stateDir, "dynamic-refresh.json") }
func spawnLockPath(stateDir string) string {
	return filepath.Join(stateDir, "dynamic-spawn.lock")
}
func logPath(stateDir string) string { return filepath.Join(stateDir, "dynamic-refresh.log") }

// Record ghi bản ghi của lớp dynamic vào <StateDir>/dynamic/<eco>.jsonl. Giữ khoá độc quyền suốt lượt; có lượt khác đang chạy thì ErrBusy.
// HEAD hoặc cây làm việc đổi trong lúc ghi thì ErrMoved, hệ sinh thái đang chạy chỉ lưu bản ghi không chạm tệp đổi (hệ đã lưu trước đó vẫn giữ).
func Record(ctx context.Context, o Options) (res Result, err error) {
	if o.StateDir == "" {
		return res, errors.New("không xác định được thư mục state của bgraph (dự án chưa `bint init`?)")
	}
	if err := os.MkdirAll(o.StateDir, 0o755); err != nil {
		return res, err
	}
	lock, err := os.OpenFile(lockPath(o.StateDir), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return res, err
	}
	defer lock.Close()
	if busy, err := fslock.Try(lock, true); err != nil {
		return res, err
	} else if busy {
		return res, ErrBusy
	}
	ix, err := o.Runners.open(ctx, o.Root, o.StateDir)
	if err != nil {
		return res, err
	}
	defer func() { // ix có thể đổi sang chỉ mục của worktree tạm (khi đó hàm gỡ đã đóng và đặt nil)
		if ix != nil {
			ix.Close()
		}
	}()
	ecos := o.Eco
	if o.IfStale {
		cand := ecos
		if len(cand) == 0 {
			cand = Ecos
		}
		if res.Stale = Stale(ctx, ix, cand); len(res.Stale) == 0 {
			return res, nil
		}
		ecos = res.Stale
	}
	// Chỉ dựng worktree tạm khi thật sự có gì để ghi (worktree add của repo lớn trên Windows mất hàng chục giây) và mọi hệ sinh thái cần ghi
	// là Go: chỉ Go ghi tiếp được (Resume) nên lượt cô lập rẻ; hệ khác ghi lại cả bộ và giữ cách cũ (cây bẩn: ErrDirty, cooldown dirty).
	// Trạng thái cũ/thiếu chỉ đọc cây HEAD nên không phụ thuộc cây làm việc bẩn.
	isolated := false
	if o.Worktree != nil && !o.AllowDirty && onlyGo(ecos) && !TreeClean(ctx, o.Root) {
		if o.SweepWorktrees != nil {
			o.SweepWorktrees(ctx) // đang giữ khoá độc quyền: mọi worktree tạm của lượt ghi còn sót là của tiến trình đã chết
		}
		wt, cleanup, err := o.isolate(ctx)
		if err != nil {
			return res, err
		}
		nix, err := o.Runners.open(ctx, wt, o.StateDir)
		if err != nil {
			cleanup()
			return res, err
		}
		ix.Close()
		ix, o.Root, isolated = nix, wt, true
		res.Isolated = true
		// Đóng chỉ mục (cat-file --batch giữ thư mục worktree, Windows không xoá được) rồi mới gỡ worktree.
		defer func() {
			ix.Close()
			ix = nil
			cleanup()
		}()
	}
	// Chụp trước lượt ghi đầu: mọi hệ sinh thái của lượt phải chạy trên cùng một bản checkout.
	before, err := readCheckout(ctx, o.Root)
	if err != nil {
		return res, err
	}
	if isolated {
		res.Commit = strings.TrimSpace(before.head)
	}
	run := func(eco string) error {
		// Resume: hàm test có bản ghi còn đúng không chạy lại, nên lượt bị ngắt (bgraph vẫn lưu phần đã xong) chạy tiếp chỗ còn thiếu và lượt
		// làm mới sau một thay đổi nhỏ chỉ chạy các hàm bị ảnh hưởng. Bản ghi còn đúng thì chạy lại cũng ra bản ghi như cũ.
		sum, err := recordGuarded(ctx, ix, o, before, bgraph.RecordOptions{Eco: eco, Units: o.Units, Jobs: o.Jobs, Timeout: o.Timeout, AllowDirty: o.AllowDirty,
			Resume: true, Progress: o.Progress})
		res.Ran = true
		res.Summary = mergeSummary(res.Summary, sum)
		if isolated && (errors.Is(err, ErrMoved) || errors.Is(err, ErrDirty)) {
			err = fmt.Errorf("%w: %v", ErrIsolatedChanged, err)
		}
		return err
	}
	if len(ecos) == 0 {
		return res, run("")
	}
	for _, e := range ecos {
		if err := run(e); err != nil {
			return res, fmt.Errorf("%s: %w", e, err)
		}
	}
	return res, nil
}

// isolate dựng worktree tạm ở HEAD của o.Root và chép bgraph.toml chưa theo dõi vào đó (cấu hình riêng máy mà bgraph đọc từ thư mục gốc,
// không có trong commit). Trả thư mục và hàm gỡ.
func (o Options) isolate(ctx context.Context) (string, func(), error) {
	head, err := gitrepo.Run(ctx, o.Root, "rev-parse", "HEAD")
	if err != nil {
		return "", nil, err
	}
	wt, cleanup, err := o.Worktree(ctx, strings.TrimSpace(head))
	if err != nil {
		return "", nil, fmt.Errorf("không dựng được worktree tạm để ghi bản ghi: %w", err)
	}
	if b, err := os.ReadFile(filepath.Join(o.Root, "bgraph.toml")); err == nil {
		if _, err := os.Stat(filepath.Join(wt, "bgraph.toml")); err != nil {
			_ = os.WriteFile(filepath.Join(wt, "bgraph.toml"), b, 0o644)
		}
	}
	return wt, cleanup, nil
}

func mergeSummary(a, b bgraph.RecordSummary) bgraph.RecordSummary {
	if a.Reasons == nil {
		a.Reasons = map[string]int{}
	}
	a.Ecos = append(a.Ecos, b.Ecos...)
	a.Units += b.Units
	a.Reused += b.Reused
	a.Recorded += b.Recorded
	a.Complete += b.Complete
	a.Incomplete += b.Incomplete
	a.Failed += b.Failed
	for k, v := range b.Reasons {
		a.Reasons[k] += v
	}
	a.Skipped = append(a.Skipped, b.Skipped...)
	a.Warnings = append(a.Warnings, b.Warnings...)
	a.Commit, a.Env = b.Commit, b.Env
	if b.Store != "" {
		if a.Store != "" {
			a.Store += ", "
		}
		a.Store += b.Store
	}
	a.Elapsed += b.Elapsed
	return a
}

// marker là tệp nhớ lúc nào được thử làm mới nền lại.
type marker struct {
	RetryAfter time.Time `json:"retry_after"`
	LastRun    time.Time `json:"last_run"`
	Result     string    `json:"result"`
	// Head: commit mà lượt đã xét (với "started": commit lúc tách). HEAD khác (commit mới, land, fix) thì không chờ hết CooldownOK (due, dueAfterCommit).
	Head string `json:"head,omitempty"`
}

// due báo đã tới lúc thử làm mới nền do lần chọn test kích hoạt: hết RetryAfter, hoặc lượt trước xong (ok/fresh) ở commit khác HEAD hiện tại
// và đã qua CooldownMoved. Lượt lỗi/cây bẩn giữ cooldown của nó.
func due(m marker, head string, now time.Time) bool {
	if !now.Before(m.RetryAfter) {
		return true
	}
	if m.Result != "ok" && m.Result != "fresh" {
		return false
	}
	return head != "" && head != m.Head && !now.Before(m.LastRun.Add(CooldownMoved))
}

// dueAfterCommit là due cho lượt ngay sau commit: HEAD khác HEAD mà marker đã xét thì tới hạn ngay, không chờ CooldownMoved, cả khi lượt trước
// bị bỏ vì cây bẩn (dirty) hay vừa tách (started: marker.Head là HEAD lúc tách nên cùng HEAD thì không tách đôi). Lượt lỗi giữ CooldownFail:
// nếu không, một lỗi bền (test đỏ, thiếu toolchain) sẽ chạy lại ở mỗi commit.
func dueAfterCommit(m marker, head string, now time.Time) bool {
	if !now.Before(m.RetryAfter) {
		return true
	}
	if strings.HasPrefix(m.Result, "error") {
		return false
	}
	return head != "" && head != m.Head
}

// RecordedEcos trả các hệ sinh thái (theo thứ tự Ecos) đã có tệp bản ghi không rỗng <stateDir>/dynamic/<eco>.jsonl, đúng chỗ bgraph đọc. Chỉ
// stat tệp, không mở chỉ mục bgraph. Dùng để biết lớp dynamic đã được ghi cho hệ nào: bgraph chỉ cảnh báo "no records" khi tệp rỗng, nên chỉ
// cảnh báo đó thì đã ghi một lần rồi sẽ không bao giờ được làm mới ở auto.
func RecordedEcos(stateDir string) []string {
	if stateDir == "" {
		return nil
	}
	var out []string
	for _, e := range Ecos {
		if fi, err := os.Stat(filepath.Join(stateDir, "dynamic", e+".jsonl")); err == nil && fi.Mode().IsRegular() && fi.Size() > 0 {
			out = append(out, e)
		}
	}
	return out
}

// RecordFollowing chạy record tối đa maxRounds vòng. Sau mỗi vòng xong không lỗi, đọc lại HEAD (cur): đổi so với vòng vừa ghi và cây sạch (clean)
// thì ghi thêm một vòng cho HEAD mới, để commit đến lúc lượt đang chạy (khoá bận nên lượt kích hoạt bị bỏ) không bị sót. HEAD được đọc sau khi
// record đã nhả khoá: lượt kích hoạt đến trước lúc nhả (bị bỏ) có commit nằm trước lần đọc, lượt đến sau thì giành được khoá. Trả kết quả gộp
// các vòng và HEAD của vòng cuối; lỗi của một vòng dừng vòng lặp (HEAD trả về là của vòng lỗi). Riêng ErrMoved (checkout đổi) và ErrDirty thì
// chạy lại khi cây sạch, kể cả khi HEAD đã quay về như cũ; hết vòng hoặc cây còn bẩn thì trả lỗi đó. clean được gọi khi không giữ khoá và có
// thể chặn để chờ (QuietWaiter).
func RecordFollowing(ctx context.Context, head string, maxRounds int, record func(context.Context) (Result, error), cur func(context.Context) string,
	clean func(context.Context) bool) (res Result, last string, err error) {
	last = head
	rounds := max(maxRounds, 1)
	for i := 0; i < rounds; i++ {
		r, rerr := record(ctx)
		res = mergeResult(res, r)
		moved := errors.Is(rerr, ErrMoved) || errors.Is(rerr, ErrDirty)
		if rerr != nil && !moved {
			return res, last, rerr
		}
		err = rerr
		if i == rounds-1 || ctx.Err() != nil {
			break
		}
		next := cur(ctx)
		if next == "" || (next == last && !moved) || !clean(ctx) {
			break
		}
		last = next
	}
	return res, last, err
}

// mergeResult gộp kết quả hai vòng ghi: Ran nếu có vòng ghi, tóm tắt cộng dồn, Stale của vòng sau.
func mergeResult(a, b Result) Result {
	if !a.Ran {
		return b
	}
	if !b.Ran {
		b.Summary, b.Ran, b.Isolated, b.Commit = a.Summary, true, a.Isolated, a.Commit
		return b
	}
	b.Summary = mergeSummary(a.Summary, b.Summary)
	if !b.Isolated {
		b.Commit = a.Commit // vòng sau ghi tại chỗ không xoá HEAD của vòng cô lập trước
	}
	b.Isolated = a.Isolated || b.Isolated
	return b
}

func readMarker(stateDir string) (m marker) {
	if b, err := os.ReadFile(markerPath(stateDir)); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

func writeMarker(stateDir string, m marker) {
	if b, err := json.Marshal(m); err == nil {
		// Nguyên tử: tiến trình khác đọc marker nửa chừng sẽ coi là chưa có marker và tách thêm lượt.
		_ = fsafe.WriteAtomicNoSync(markerPath(stateDir), b, 0o644)
	}
}

// Finish ghi kết cục của lượt nền vào marker để lần chọn sau biết khi nào thử lại (gọi ở cuối `bint test record`). head là commit HEAD của
// vòng ghi cuối (bgraph chỉ ghi cây bằng HEAD; RecordFollowing trả nó); rỗng: không biết, lần đổi HEAD kế tiếp vẫn làm mới.
func Finish(stateDir, head string, res Result, err error) {
	now := time.Now()
	m := marker{LastRun: now, RetryAfter: now.Add(CooldownOK), Result: "ok", Head: head}
	switch {
	case errors.Is(err, ErrBusy):
		return // lượt khác đang chạy sẽ tự ghi marker
	case errors.Is(err, ErrMoved):
		m.RetryAfter, m.Result = now, "moved" // không phải lỗi: lần kích hoạt kế tiếp với cây sạch làm lại ngay
	case errors.Is(err, ErrDirty):
		m.RetryAfter, m.Result = now.Add(CooldownDirty), "dirty"
	case err != nil:
		m.RetryAfter, m.Result = now.Add(CooldownFail), "error: "+err.Error()
	case !res.Ran:
		m.Result = "fresh"
	}
	writeMarker(stateDir, m)
}

// Relevant giữ các hệ sinh thái mà lớp dynamic đang được dùng (hoặc cần được dùng) theo workflow.verify.dynamic: off không giữ gì; on giữ mọi hệ có đơn
// vị test; auto giữ hệ mà [dynamic_layer] ecosystems của bgraph.toml đang có hiệu lực bật (Enabled, kể cả tệp chỉ có trên máy) và có đơn vị test, cùng
// hệ đã có bản ghi. Hệ không bật và chưa từng ghi thì bỏ qua: người dùng không dùng lớp dynamic cho nó.
func Relevant(mode string, sts []EcoStatus) []EcoStatus {
	var out []EcoStatus
	for _, st := range sts {
		switch mode {
		case "off":
		case "on":
			if st.TestUnits > 0 || st.Records > 0 {
				out = append(out, st)
			}
		default:
			if st.Records > 0 || (st.Enabled && st.TestUnits > 0) {
				out = append(out, st)
			}
		}
	}
	return out
}

// NextRefresh trả thời điểm sớm nhất lượt làm mới nền tự thử lại và kết cục lượt trước ("ok", "fresh", "dirty", "moved", "error: …"); zero khi chưa có lượt nào.
func NextRefresh(stateDir string) (time.Time, string) {
	m := readMarker(stateDir)
	return m.RetryAfter, m.Result
}

// Describe là mô tả một dòng của trạng thái: cũ/thiếu/dùng được, kèm số bản ghi dùng được ở HEAD.
func (st EcoStatus) Describe() string {
	switch {
	case st.EnvError != "":
		return fmt.Sprintf("không tính được môi trường nên không biết bản ghi dùng được hay không (%s)", st.EnvError)
	case st.Records == 0:
		return fmt.Sprintf("chưa có bản ghi cho %d đơn vị test", st.TestUnits)
	case st.CurrentEnv == 0:
		return fmt.Sprintf("bản ghi cũ: %d bản ghi đều của môi trường khác (phiên bản Go, GOFLAGS...)", st.Records)
	case st.Stale:
		if resumable(st.Eco) {
			return fmt.Sprintf("bản ghi cũ: %d/%d bản ghi đầy đủ dùng được ở HEAD (%d cần ghi lại)", st.Usable, complete(st.DynamicStatus),
				st.Unusable[unusableStale])
		}
		return fmt.Sprintf("bản ghi cũ: %d/%d bản ghi đầy đủ dùng được ở HEAD (cần từ một nửa)", st.Usable, complete(st.DynamicStatus))
	}
	s := fmt.Sprintf("bản ghi dùng được: %d/%d đơn vị đã ghi ở HEAD", st.Usable, st.Units)
	if n := st.Unusable[unusableIncomplete]; n > 0 {
		s += fmt.Sprintf(" (%d chưa đủ, không thu hẹp được: test chạy tiến trình không đo được như git)", n)
	}
	return s
}

// statusTTL là thời gian giữ kết quả Status trong bộ nhớ của StatusCached: Status mở chỉ mục bgraph (vài giây) nên không gọi lại ở mỗi lần kiểm hẹp.
const statusTTL = 10 * time.Minute

var statusCache struct {
	sync.Mutex
	m map[string]cachedStatus
}

type cachedStatus struct {
	at  time.Time
	sts []EcoStatus
}

// StatusCached như Status nhưng dùng lại kết quả trong statusTTL cho cùng (root, stateDir). Lỗi không được nhớ.
func StatusCached(ctx context.Context, root, stateDir string, ecos []string, rn Runners) ([]EcoStatus, error) {
	key := root + "\x00" + stateDir + "\x00" + strings.Join(ecos, ",") + "\x00" + rn.key()
	statusCache.Lock()
	if c, ok := statusCache.m[key]; ok && time.Since(c.at) < statusTTL {
		statusCache.Unlock()
		return c.sts, nil
	}
	statusCache.Unlock()
	sts, err := Status(ctx, root, stateDir, ecos, rn)
	if err != nil {
		return sts, err
	}
	statusCache.Lock()
	if statusCache.m == nil {
		statusCache.m = map[string]cachedStatus{}
	}
	statusCache.m[key] = cachedStatus{at: time.Now(), sts: sts}
	statusCache.Unlock()
	return sts, nil
}

// onlyGo: ecos không rỗng và chỉ có Go. Rỗng là "theo bgraph.toml", chưa biết hệ nào nên không cô lập.
func onlyGo(ecos []string) bool {
	return len(ecos) > 0 && !slices.ContainsFunc(ecos, func(e string) bool { return e != "go" })
}
