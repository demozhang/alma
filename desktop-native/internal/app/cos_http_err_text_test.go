package app

import (
	"strings"
	"testing"
)

func TestCosHTTPErrText(t *testing.T) {
	got := cosHTTPErrText(500, "x")
	if !strings.Contains(got, "HTTP 500") || !strings.Contains(got, "当前账号无写权限") || !strings.Contains(got, "换租户账号") {
		t.Fatalf("5xx hint wrong: %q", got)
	}
	if !strings.Contains(cosHTTPErrText(503, ""), "HTTP 503") {
		t.Fatal("503 must get hint too")
	}
	if got := cosHTTPErrText(404, "原样返回"); got != "原样返回" {
		t.Fatalf("non-5xx must pass through, got %q", got)
	}
	if got := cosHTTPErrText(422, "校验失败"); got != "校验失败" {
		t.Fatalf("422 must pass through, got %q", got)
	}
}
