package task

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"strings"
	"testing"
)

var snakeCase = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)

// Mọi hằng Code* trong reasoncode.go phải có trong ReasonCodes (kèm mô tả), giá trị snake_case và không trùng.
func TestReasonCodeRegistryComplete(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "reasoncode.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	consts := map[string]string{} // giá trị → tên hằng
	ast.Inspect(f, func(n ast.Node) bool {
		vs, ok := n.(*ast.ValueSpec)
		if !ok {
			return true
		}
		for i, name := range vs.Names {
			if !strings.HasPrefix(name.Name, "Code") || i >= len(vs.Values) {
				continue
			}
			lit, ok := vs.Values[i].(*ast.BasicLit)
			if !ok {
				continue
			}
			val := strings.Trim(lit.Value, `"`)
			if prev, dup := consts[val]; dup {
				t.Errorf("giá trị %q trùng giữa %s và %s", val, prev, name.Name)
			}
			consts[val] = name.Name
		}
		return true
	})
	if len(consts) == 0 {
		t.Fatal("không đọc được hằng Code*")
	}
	listed := map[string]bool{}
	for _, info := range ReasonCodes {
		if listed[info.Code] {
			t.Errorf("mã %q có hai lần trong ReasonCodes", info.Code)
		}
		listed[info.Code] = true
		if !snakeCase.MatchString(info.Code) || strings.TrimSpace(info.Desc) == "" {
			t.Errorf("mục không hợp lệ: %+v", info)
		}
		if _, ok := consts[info.Code]; !ok {
			t.Errorf("ReasonCodes có %q mà không có hằng tương ứng", info.Code)
		}
	}
	for val, name := range consts {
		if !listed[val] {
			t.Errorf("hằng %s (%q) thiếu trong ReasonCodes", name, val)
		}
		if !snakeCase.MatchString(val) {
			t.Errorf("hằng %s = %q không phải snake_case", name, val)
		}
	}
}

// Mã đi cùng reason: Apply xoá mã khi đổi hoặc rời trạng thái; phiếu cũ (JSON không có reason_code) vẫn đọc được; bản chiếu bền giữ mã.
func TestReasonCodeLifecycleAndCompat(t *testing.T) {
	s := State{ID: "x", Status: StatusInProgress}
	if err := s.Apply(StatusBlocked, "bint", "chờ người", "2026-01-01T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	s.ReasonCode = CodeLargePlan
	var got State
	ToDurable(s).ApplyTo(&got)
	if got.ReasonCode != CodeLargePlan {
		t.Fatalf("bản chiếu bền phải giữ mã: %q", got.ReasonCode)
	}
	if err := s.Apply(StatusBlocked, "bint", "lý do mới", "2026-01-01T00:00:01Z"); err != nil || s.ReasonCode != "" {
		t.Fatalf("cùng trạng thái, lý do mới: mã cũ phải bị xoá: %q %v", s.ReasonCode, err)
	}
	s.ReasonCode = CodeOpenQuestions
	if err := s.Apply(StatusInProgress, "bint", "tiếp tục", "2026-01-01T00:00:02Z"); err != nil || s.ReasonCode != "" {
		t.Fatalf("rời trạng thái dừng: mã phải bị xoá: %q %v", s.ReasonCode, err)
	}
	var old State
	if err := json.Unmarshal([]byte(`{"id":"y","status":"blocked","reason":"kế hoạch lớn: x"}`), &old); err != nil || old.ReasonCode != "" || old.Reason == "" {
		t.Fatalf("state cũ không có mã phải đọc được: %+v %v", old, err)
	}
	if b, _ := json.Marshal(State{ID: "z"}); strings.Contains(string(b), "reason_code") {
		t.Fatalf("reason_code phải omitempty: %s", b)
	}
}
