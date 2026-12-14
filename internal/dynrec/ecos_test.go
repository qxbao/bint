package dynrec

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Bản ghi của mọi hệ sinh thái có lớp dynamic trong bgraph phải được nhận ra: thiếu một hệ thì status, --if-stale và làm mới nền bỏ qua nó.
func TestRecordedEcosSeesEveryDynamicEcosystem(t *testing.T) {
	state := t.TempDir()
	dir := filepath.Join(state, "dynamic")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	want := []string{"python", "node", "jvm", "dotnet", "ruby", "php", "go", "rust", "dart", "elixir"}
	for _, e := range want {
		if err := os.WriteFile(filepath.Join(dir, e+".jsonl"), []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got := RecordedEcos(state); !slices.Equal(got, want) {
		t.Fatalf("RecordedEcos = %v, muốn %v", got, want)
	}
}
