package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"bint/internal/knowledge"
)

type verdictBackend struct {
	Backend
	got     []Verdict
	suspect string
}

func (v *verdictBackend) Get(context.Context, string) (*knowledge.Item, error) {
	return &knowledge.Item{ID: "01ABC", Type: "rule", Status: "verified", Title: "T", Body: "B"}, nil
}
func (v *verdictBackend) Suspect(context.Context, *knowledge.Item) string { return v.suspect }
func (v *verdictBackend) RecordVerdict(_ context.Context, x Verdict) ([]string, error) {
	v.got = append(v.got, x)
	return x.IDs, nil
}

func call(t *testing.T, b Backend, name, args string) (map[string]any, *rpcError) {
	t.Helper()
	s := New("bint", "test", Instructions)
	RegisterTools(s, b)
	out, rerr := s.dispatch(context.Background(), request{Method: "tools/call",
		Params: json.RawMessage(fmt.Sprintf(`{"name":%q,"arguments":%s}`, name, args))})
	m, _ := out.(map[string]any)
	return m, rerr
}

func TestKnowledgeVerdictTool(t *testing.T) {
	b := &verdictBackend{}
	out, rerr := call(t, b, "knowledge_verdict", `{"ids":["[k:01ABC]"],"verdict":"outdated","reason":"internal/x.go:3 đã bỏ hàm"}`)
	if rerr != nil || out["isError"] == true {
		t.Fatalf("%+v %+v", out, rerr)
	}
	if len(b.got) != 1 || b.got[0].IDs[0] != "01ABC" || b.got[0].Verdict != "outdated" {
		t.Fatalf("backend nhận %+v", b.got)
	}
	for _, bad := range []string{
		`{"ids":["01ABC"],"verdict":"delete","reason":"x"}`,
		`{"ids":["01ABC"],"verdict":"outdated","reason":" "}`,
		`{"ids":[],"verdict":"outdated","reason":"x"}`,
	} {
		before := len(b.got)
		out, rerr := call(t, b, "knowledge_verdict", bad)
		if rerr == nil && out["isError"] != true {
			t.Errorf("%s phải bị từ chối", bad)
		}
		if len(b.got) != before {
			t.Errorf("%s: không được gọi backend", bad)
		}
	}
	for _, tl := range []string{"knowledge_verdict"} {
		s := New("bint", "t", "")
		RegisterTools(s, b)
		for _, x := range s.Tools() {
			if x.Name == tl && x.Annotations["destructiveHint"] != false {
				t.Errorf("%s phải không phá huỷ: %+v", tl, x.Annotations)
			}
		}
	}
}

func TestKnowledgeGetMarksSuspect(t *testing.T) {
	b := &verdictBackend{suspect: "tệp bằng chứng a.go không còn tồn tại (tín hiệu mạnh)"}
	out, rerr := call(t, b, "knowledge_get", `{"id":"01ABC"}`)
	if rerr != nil {
		t.Fatal(rerr)
	}
	text := fmt.Sprint(out)
	if !strings.Contains(text, "có dấu hiệu lỗi thời") || !strings.Contains(text, "knowledge_verdict") {
		t.Fatalf("thiếu dấu hiệu: %s", text)
	}
	b.suspect = ""
	out, _ = call(t, b, "knowledge_get", `{"id":"01ABC"}`)
	if strings.Contains(fmt.Sprint(out), "có dấu hiệu lỗi thời") {
		t.Fatal("mục khoẻ không được đánh dấu")
	}
}
