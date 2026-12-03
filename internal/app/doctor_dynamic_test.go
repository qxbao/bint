package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bint/internal/testutil"
)

// workflow.verify.dynamic: auto với [dynamic_layer] của bgraph.toml (ở đây bgraph.toml chỉ có trên máy, bị ignore) mà chưa có bản ghi: doctor
// phải báo thiếu, vì lớp dynamic đang bật mà không thu hẹp được gì. Không có [dynamic_layer] và chưa ghi thì không có dòng nào.
func TestDoctorDynamicAutoFollowsDynamicLayer(t *testing.T) {
	testutil.Isolate(t)
	// Mở chỉ mục bgraph trên Windows CI có lúc vượt 20 s; hết giờ thì doctor bỏ dòng dynamic lặng lẽ và test đỏ nhầm.
	old := dynamicStatusTimeout
	dynamicStatusTimeout = 3 * time.Minute
	t.Cleanup(func() { dynamicStatusTimeout = old })
	files := map[string]string{
		"go.mod":         "module demo\n\ngo 1.21\n",
		"a/a.go":         "package a\n\nfunc F() int { return 1 }\n",
		"a/a_test.go":    "package a\n\nimport \"testing\"\n\nfunc TestF(t *testing.T) { _ = F() }\n",
		".gitattributes": "* -text\n",
	}
	for _, c := range []struct {
		name, toml string
		warn       bool
	}{{"dynamic_layer go", "[dynamic_layer]\necosystems = [\"go\"]\n", true}, {"không có dynamic_layer", "", false}} {
		t.Run(c.name, func(t *testing.T) {
			root := testutil.NewRepo(t, files)
			mustInit(t, InitOptions{Dir: root})
			local := "eval:\n  test_command: \"go test ./...\"\nworkflow:\n  verify:\n    dynamic: auto\n"
			if err := os.WriteFile(filepath.Join(root, ".bint", "local.yml"), []byte(local), 0o644); err != nil {
				t.Fatal(err)
			}
			if c.toml != "" {
				ex := filepath.Join(root, ".git", "info", "exclude")
				b, _ := os.ReadFile(ex)
				if err := os.WriteFile(ex, append(b, "\n/bgraph.toml\n"...), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, "bgraph.toml"), []byte(c.toml), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			ch := doctorCheck(t, root, "dynamic go")
			switch {
			case c.warn && (ch == nil || ch.Level != LevelWarn || !strings.Contains(ch.Detail, "chưa có bản ghi") || !strings.Contains(ch.Detail, "bint test record")):
				t.Fatalf("muốn cảnh báo thiếu bản ghi go: %+v", ch)
			case !c.warn && ch != nil:
				t.Fatalf("không bật lớp dynamic, chưa ghi: không có dòng nào, got %+v", ch)
			}
		})
	}
}
