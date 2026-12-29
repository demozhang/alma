package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCosNoticeClients(t *testing.T) {
	var paths []string
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var b map[string]any
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &b)
		}
		paths = append(paths, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/app-plugins/p1/notices":
			fmt.Fprint(w, `{"ok":true,"plugin_id":"p1","notices":[{"id":"NTC-1","title":"标题","body":"正文","pinned":true,"created_by":"老板","created_at":"2026-12-29T01:00:00Z"}],"count":1}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/app-plugins/p1/notices":
			bodies = append(bodies, b)
			fmt.Fprint(w, `{"ok":true,"notice":{"id":"NTC-2"}}`)
		case r.Method == "PATCH" && r.URL.Path == "/v1/tenants/TEN-X/app-plugins/p1/notices/NTC-1":
			bodies = append(bodies, b)
			fmt.Fprint(w, `{"ok":true,"notice":{"id":"NTC-1"}}`)
		case r.Method == "DELETE" && r.URL.Path == "/v1/tenants/TEN-X/app-plugins/p1/notices/NTC-1":
			fmt.Fprint(w, `{"ok":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	list, err := c.cosNoticesFor("TEN-X", "p1")
	if err != nil || len(list) != 1 || list[0].ID != "NTC-1" || !list[0].Pinned || list[0].Body != "正文" {
		t.Fatalf("list = %+v err=%v", list, err)
	}
	if err := c.cosNoticeCreateFor("TEN-X", "p1", " 标题 ", " 正文 ", true); err != nil {
		t.Fatal(err)
	}
	if err := c.cosNoticePatchFor("TEN-X", "p1", "NTC-1", "改", "新正文", false); err != nil {
		t.Fatal(err)
	}
	if err := c.cosNoticeDeleteFor("TEN-X", "p1", "NTC-1"); err != nil {
		t.Fatal(err)
	}
	if len(paths) != 4 || paths[2] != "PATCH /v1/tenants/TEN-X/app-plugins/p1/notices/NTC-1" || paths[3] != "DELETE /v1/tenants/TEN-X/app-plugins/p1/notices/NTC-1" {
		t.Fatalf("paths = %v", paths)
	}
	if bodies[0]["title"] != "标题" || bodies[0]["body"] != "正文" || bodies[0]["pinned"] != true {
		t.Fatalf("create body=%v", bodies[0])
	}
	if bodies[1]["title"] != "改" || bodies[1]["pinned"] != false {
		t.Fatalf("patch body=%v", bodies[1])
	}
}

func TestCosNoticeValidate(t *testing.T) {
	if title, body, err := cosNoticeValidate("  标题 ", " 正文 "); err != nil || title != "标题" || body != "正文" {
		t.Fatalf("valid = %q %q %v", title, body, err)
	}
	if _, _, err := cosNoticeValidate("  ", ""); err == nil {
		t.Error("empty title should fail")
	}
	if _, _, err := cosNoticeValidate(strings.Repeat("长", 201), ""); err == nil {
		t.Error("long title should fail")
	}
	if _, _, err := cosNoticeValidate("ok", strings.Repeat("长", 4001)); err == nil {
		t.Error("long body should fail")
	}
}
