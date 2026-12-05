package workflow

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bint/internal/task"
)

// wantReasonCode kiểm mã lý do (task.Code*) của một kết quả dừng.
func wantReasonCode(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("reason_code = %q, muốn %q", got, want)
	}
}

// Không còn chỗ dừng nào (block/blockKeep/blockExhausted/blockFinalize/fail/interrupt) bỏ trống mã: đối số mã phải là hằng task.Code*
// có trong task.ReasonCodes, hoặc biểu thức tính mã (biến, cmp.Or…), không phải chuỗi chữ hay rỗng.
func TestEveryStopSiteCarriesReasonCode(t *testing.T) {
	codeArg := map[string]int{"block": 1, "blockKeep": 1, "blockExhausted": 1, "blockFinalize": 2, "fail": 2, "interrupt": 1}
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("glob: %v %v", files, err)
	}
	sites := 0
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			recv, ok := sel.X.(*ast.Ident)
			idx, tracked := codeArg[sel.Sel.Name]
			if !ok || recv.Name != "r" || !tracked {
				return true
			}
			sites++
			pos := fset.Position(call.Pos())
			if len(call.Args) <= idx {
				t.Errorf("%s: %s thiếu đối số mã", pos, sel.Sel.Name)
				return true
			}
			switch a := call.Args[idx].(type) {
			case *ast.BasicLit:
				t.Errorf("%s: %s truyền chuỗi chữ %s làm mã", pos, sel.Sel.Name, a.Value)
			case *ast.SelectorExpr:
				if x, ok := a.X.(*ast.Ident); ok && x.Name == "task" {
					val := codeValue(t, a.Sel.Name)
					if !task.ValidReasonCode(val) {
						t.Errorf("%s: task.%s không có trong task.ReasonCodes", pos, a.Sel.Name)
					}
				}
			}
			return true
		})
	}
	if sites < 50 {
		t.Fatalf("chỉ thấy %d chỗ dừng: bộ quét hỏng?", sites)
	}
}

// codeValue trả giá trị của hằng task.<name> (đọc từ reasoncode.go) để kiểm có trong ReasonCodes.
func codeValue(t *testing.T, name string) string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filepath.Join("..", "task", "reasoncode.go"), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	val := ""
	ast.Inspect(f, func(n ast.Node) bool {
		if vs, ok := n.(*ast.ValueSpec); ok {
			for i, id := range vs.Names {
				if id.Name == name && i < len(vs.Values) {
					if lit, ok := vs.Values[i].(*ast.BasicLit); ok {
						val = strings.Trim(lit.Value, `"`)
					}
				}
			}
		}
		return true
	})
	return val
}

// Điều chặn done được ánh xạ về mã theo thứ tự ưu tiên: điều người phải quyết đứng trước bằng chứng.
func TestDoneBlockCodePriority(t *testing.T) {
	cases := []struct {
		name    string
		kinds   []task.BlockerKind
		untyped bool
		want    string
	}{
		{"không điều chặn", nil, false, ""},
		{"xung đột thắng đường dẫn bảo vệ", []task.BlockerKind{task.BlockPendingPaths, task.BlockLandConflict}, false, task.CodeLandConflictUnresolved},
		{"đường dẫn bảo vệ thắng kiểm chứng đỏ", []task.BlockerKind{task.BlockVerifyFailed, task.BlockPendingPaths}, false, task.CodeProtectedPaths},
		{"lệnh chưa xác nhận", []task.BlockerKind{task.BlockVerifyUnconfirm}, false, task.CodeVerifyCommandUnconf},
		{"không có bằng chứng nào", []task.BlockerKind{task.BlockNoEvidence}, false, task.CodeVerifyCommandMissing},
		{"kiểm chứng cuối không qua", []task.BlockerKind{task.BlockVerifyFailed}, false, task.CodeFinalVerifyFailed},
		{"cổng mục tiêu đỏ", []task.BlockerKind{task.BlockGoalFailed}, false, task.CodeFinalVerifyFailed},
		{"mã đổi sau kiểm chứng", []task.BlockerKind{task.BlockVerifyStale}, false, task.CodeVerifyStale},
		{"tiêu chí chưa đạt", []task.BlockerKind{task.BlockCriterionUnmet}, false, task.CodeCriteriaUnmet},
		{"chưa đưa về", []task.BlockerKind{task.BlockLand}, false, task.CodeLandRequired},
		{"không có loại", nil, true, task.CodeOther},
	}
	for _, tc := range cases {
		if got := doneBlockCode(tc.kinds, tc.untyped); got != tc.want {
			t.Errorf("%s: %q, muốn %q", tc.name, got, tc.want)
		}
	}
}

// Người tự đặt blocked bằng `bint task status` thì mã là human_paused; orchestrator không nêu mã thì other (không bao giờ rỗng khi dừng);
// rời trạng thái dừng xoá mã.
func TestSetStatusReasonCodeDefaults(t *testing.T) {
	h := newHarness(t)
	r := h.runner()
	tk := h.newDo(r, NewTaskOptions{})
	id := tk.State.ID
	if _, _, err := r.SetStatus(context.Background(), id, task.StatusBlocked, TransitionOptions{Reason: "đợi"}); err != nil {
		t.Fatal(err)
	}
	wantReasonCode(t, loadTask(t, h, id).State.ReasonCode, task.CodeHumanPaused)
	if _, _, err := r.SetStatus(context.Background(), id, task.StatusCreated, TransitionOptions{Reason: "tiếp"}); err != nil {
		t.Fatal(err)
	}
	wantReasonCode(t, loadTask(t, h, id).State.ReasonCode, "")
	if _, _, err := r.SetStatus(context.Background(), id, task.StatusBlocked, TransitionOptions{Reason: "x", Orchestrator: true}); err != nil {
		t.Fatal(err)
	}
	wantReasonCode(t, loadTask(t, h, id).State.ReasonCode, task.CodeOther)
	if _, _, err := r.SetStatus(context.Background(), id, task.StatusCreated, TransitionOptions{Reason: "tiếp", Orchestrator: true}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.SetStatus(context.Background(), id, task.StatusBlocked, TransitionOptions{Reason: "x", ReasonCode: task.CodeLargePlan, Orchestrator: true}); err != nil {
		t.Fatal(err)
	}
	wantReasonCode(t, loadTask(t, h, id).State.ReasonCode, task.CodeLargePlan)
}

// Mọi mã đều có hàng trong bảng reason_code ở docs/workflows.md.
func TestReasonCodesDocumented(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "workflows.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	for _, info := range task.ReasonCodes {
		if !strings.Contains(doc, "| `"+info.Code+"` |") {
			t.Errorf("docs/workflows.md thiếu hàng của mã %q", info.Code)
		}
	}
}
