package app

import "testing"

func TestCosAIHistoryTrimsAndSkipsErrors(t *testing.T) {
	msgs := []cosAIMsg{
		{Role: "user", Content: "q1"},
		{Role: "assistant", Content: "a1"},
		{Role: "user", Content: "q2"},
		{Role: "assistant", Content: "boom", Err: true},
		{Role: "user", Content: "q3"},
		{Role: "assistant", Content: "a3"},
		{Role: "user", Content: "q4"},
		{Role: "assistant", Content: "a4"},
	}
	h := cosAIHistory(msgs)
	if len(h) != 6 {
		t.Fatalf("want 6 history items, got %d: %#v", len(h), h)
	}
	if h[0]["content"] != "a1" || h[0]["role"] != "assistant" || h[1]["content"] != "q2" {
		t.Fatalf("unexpected head: %#v", h[:2])
	}
	for _, m := range h {
		if m["content"] == "boom" || m["role"] == "tool" {
			t.Fatalf("error/tool leaked into history: %#v", m)
		}
	}
}

func TestCosAIDeepLink(t *testing.T) {
	for _, raw := range []string{"alma://cos/ai", "cos://assistants", "alma://cos/assistant"} {
		sec, ok := cosDeepLinkSection(raw)
		if !ok || sec != cosSecAI {
			t.Fatalf("%s -> %q,%v want %q,true", raw, sec, ok, cosSecAI)
		}
	}
}
