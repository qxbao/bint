package hookcore

import (
	"reflect"
	"testing"
)

func TestSplitShellSegments(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"toán tử thường", "bint status && go test ./... ; echo x | tail", []string{"bint status", "go test ./...", "echo x", "tail"}},
		{"toán tử trong nháy đơn", `bint task new 'a; go test ./... ; b'`, []string{`bint task new 'a; go test ./... ; b'`}},
		{"toán tử trong nháy kép", `bint x "a && b | c"`, []string{`bint x "a && b | c"`}},
		{`\" trong nháy kép không đóng nháy`, `bint x "a \" ; go test ./... \" b" ; go test ./...`, []string{`bint x "a \" ; go test ./... \" b"`, `go test ./...`}},
		{`\\ trong nháy kép rồi đóng nháy`, `bint x "a\\" ; go test ./...`, []string{`bint x "a\\"`, `go test ./...`}},
		{"nháy đơn không có thoát", `bint x 'a\' ; go test ./...`, []string{`bint x 'a\'`, `go test ./...`}},
		{`\; ngoài nháy không tách`, `bint x a\;b ; c`, []string{`bint x a\;b`, "c"}},
		{`\" ngoài nháy không mở nháy`, `echo \" ; go test ./...`, []string{`echo \"`, "go test ./..."}},
		{"nháy không đóng không panic", `bint x "a ; go test ./...`, []string{`bint x "a ; go test ./...`}},
		{"backslash cuối chuỗi", `bint x \`, []string{`bint x \`}},
		{"rỗng", "", nil},
	}
	for _, tc := range cases {
		if got := splitShellSegments(tc.in); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %q, muốn %q", tc.name, got, tc.want)
		}
	}
}

func TestIsBintSegment(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"bint test affected --run", true},
		{"bint.exe run next", true},
		{"BINT.EXE run", true},
		{"/usr/local/bin/bint status", true},
		{`C:\tools\bint.exe test affected`, true},
		{`"C:\Program Files\bint\bint.exe" test affected --run`, true},
		{`'/opt/my tools/bint' run`, true},
		{`FOO=1 bint run`, true},
		{`FOO="a b" bint run`, true},
		{`FOO="a b" BAR='c d' "C:\Program Files\bint\bint.exe" run`, true},
		{"go test ./...", false},
		{"FOO=1 go test ./...", false},
		{"bintx run", false},
		{"mybint run", false},
		{`"C:\Program Files\other\tool.exe" bint`, false},
		{`FOO="a b`, false}, // nháy không đóng: không phải lệnh bint, không panic
		{`"`, false},
		{"", false},
		{"FOO=1", false},
	}
	for _, tc := range cases {
		if got := isBintSegment(tc.in); got != tc.want {
			t.Errorf("isBintSegment(%q) = %v, muốn %v", tc.in, got, tc.want)
		}
	}
}

func TestWithoutBintSegments(t *testing.T) {
	cases := []struct{ in, want string }{
		{"go test ./... 2>&1 | tail", "go test ./... 2>&1 | tail"}, // không có đoạn bint: nguyên chuỗi
		{"bint test affected --run", ""},
		{"bint status && go test ./...", "go test ./..."},
		{"cd x && bint test affected --run", "cd x"},
		{`bint task new 'a; go test ./... ; b'`, ""},
		{`bint x "a \" ; go test ./... \" b"`, ""},
		{`bint x "a ; go test ./...`, ""},
	}
	for _, tc := range cases {
		if got := withoutBintSegments(tc.in); got != tc.want {
			t.Errorf("withoutBintSegments(%q) = %q, muốn %q", tc.in, got, tc.want)
		}
	}
}
