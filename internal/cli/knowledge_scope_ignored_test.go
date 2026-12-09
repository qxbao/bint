package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bint/internal/testutil"
)

// `bint knowledge add --paths bgraph.toml` với bgraph.toml chỉ có trên máy (.git/info/exclude): phạm vi là tên cụ thể có
// thật trên đĩa phải được chấp nhận, không bị báo "không khớp tệp nào"; mẫu glob giữ hành vi cũ.
func TestKnowledgeAddScopeIgnoredFile(t *testing.T) {
	testutil.Isolate(t)
	asHuman(t)
	root := testutil.NewRepo(t, map[string]string{
		"go.mod":   "module demo\n",
		"Makefile": "gen:\n\tsqlc generate\n",
	})
	testutil.Git(t, root, "config", "user.name", "Rev")
	testutil.Git(t, root, "config", "user.email", "rev@example.com")
	if out, code := run(t, root, "", "init", "--no-hooks"); code != 0 {
		t.Fatalf("init: %d\n%s", code, out)
	}
	exclude := filepath.Join(root, ".git", "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(exclude), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exclude, []byte("/bgraph.toml\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bgraph.toml"), []byte("[index]\nexclude = [\"**/*.csproj\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	asAgent(t)
	out, code := run(t, root, "bgraph.toml chỉ có trên máy: giữ [index] exclude.\n", "knowledge", "add", "--type", "warning",
		"--title", "bgraph.toml cục bộ", "--paths", "bgraph.toml", "--evidence", "Makefile:1-2", "--input", "Makefile", "--json", "-")
	var added struct {
		Saved bool `json:"saved"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &added) != nil || !added.Saved {
		t.Fatalf("add với phạm vi là tệp bị exclude: %d\n%s", code, out)
	}
	out, code = run(t, root, "Mẫu glob không khớp tệp nào trong Files().\n", "knowledge", "add", "--type", "warning", "--title", "mẫu glob",
		"--paths", "bgraph.t*", "--evidence", "Makefile:1-2", "--input", "Makefile", "--json", "-")
	if code == 0 || !strings.Contains(out, "không khớp tệp nào") {
		t.Fatalf("glob không khớp Files() vẫn phải bị từ chối: %d\n%s", code, out)
	}
}
