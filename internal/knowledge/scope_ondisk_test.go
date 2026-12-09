package knowledge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bint/internal/testutil"
)

// Phạm vi là tên cụ thể của tệp/thư mục có thật trên đĩa nhưng bị .git/info/exclude loại khỏi Files() (bgraph.toml chỉ có
// trên máy) vẫn hợp lệ với cây làm việc; glob và nguồn commit giữ hành vi cũ (phải khớp tệp trong Files()).
func TestVerifyScopeAcceptsIgnoredPathOnWorktree(t *testing.T) {
	root, src := repoWith(t, map[string]string{"Makefile": "gen:\n\tgo generate ./...\n"})
	exclude := filepath.Join(root, ".git", "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(exclude), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exclude, []byte("/bgraph.toml\n/localdir/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bgraph.toml"), []byte("[index]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "localdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "localdir", "x.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, f := range src.Files() {
		if f == "bgraph.toml" || strings.HasPrefix(f, "localdir/") {
			t.Fatalf("điều kiện đầu: %s phải bị exclude khỏi Files()", f)
		}
	}
	scoped := func(paths ...string) *Item {
		it := newItem(TypeWarning, StatusCandidate, OriginAgent)
		it.Scope = Scope{Paths: paths}
		it.Evidence = []Evidence{{Path: "Makefile"}}
		if err := FillFingerprints(it, src); err != nil {
			t.Fatal(err)
		}
		return it
	}
	for _, p := range []string{"bgraph.toml", "localdir", "localdir/", "localdir/x.txt"} {
		if r := (Verifier{Src: src}).Verify(scoped(p)); r.Has(CodeScope) {
			t.Errorf("phạm vi %q có thật trên đĩa mà bị từ chối: %s", p, codes(r))
		}
	}
	for _, p := range []string{"khong-co.toml", "bgraph.t*", "localdir/**", "../bgraph.toml", ".git/config"} {
		if r := (Verifier{Src: src}).Verify(scoped(p)); !r.Has(CodeScope) {
			t.Errorf("phạm vi %q phải bị từ chối, thấy: %s", p, codes(r))
		}
	}
	// Nguồn commit: tệp ngoài commit không được chấp nhận chỉ vì có trên đĩa.
	head := strings.TrimSpace(testutil.Git(t, root, "rev-parse", "HEAD"))
	cs := &CommitSource{RepoDir: root, Commit: head}
	if r := (Verifier{Src: cs}).Verify(scoped("bgraph.toml")); !r.Has(CodeScope) {
		t.Errorf("CommitSource không được chấp nhận tệp ngoài commit: %s", codes(r))
	}
}
