package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestCosSysAuditLogParams 系统审计 type/actor/from/to/cursor 参数透传（后端真值钉死）。
func TestCosSysAuditLogParams(t *testing.T) {
	var got url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		got = r.URL.Query()
		fmt.Fprint(w, `{"items":[{"id":"EV-1","created_at":"2026-12-29T01:00:00Z","actor":"owner","source":"console","entity":"app_plugin","entity_id":"p1","op":"plugin.updated"}],"count":1,"next_cursor":null}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-S"}
	r, err := c.cosSysAuditLogFor("TEN-S", "approval", "张雷", "2026-12-01", "2026-12-29", "50")
	if err != nil {
		t.Fatalf("cosSysAuditLogFor: %v", err)
	}
	want := map[string]string{
		"type": "approval", "actor": "张雷", "from": "2026-12-01", "to": "2026-12-29", "cursor": "50", "limit": "50",
	}
	for k, v := range want {
		if got.Get(k) != v {
			t.Fatalf("param %s = %q, want %q (all: %v)", k, got.Get(k), v, got)
		}
	}
	if len(r.Items) != 1 || r.Count != 1 || r.NextCursor != nil {
		t.Fatalf("decode wrong: %+v", r)
	}
	// 空筛选不传
	if _, err := c.cosSysAuditLogFor("TEN-S", "", "", "", "", ""); err != nil {
		t.Fatalf("cosSysAuditLogFor empty: %v", err)
	}
	for _, k := range []string{"type", "actor", "from", "to", "cursor"} {
		if got.Get(k) != "" {
			t.Fatalf("param %s should be empty, got %q", k, got.Get(k))
		}
	}
}

func TestCosSysAuditSig(t *testing.T) {
	st := &cosSystemState{}
	if cosSysAuditSig(st) != "|||" {
		t.Fatalf("empty sig = %q", cosSysAuditSig(st))
	}
	st.auditActor = "张雷"
	if !strings.Contains(cosSysAuditSig(st), "张雷") {
		t.Fatalf("sig should contain actor")
	}
}

// TestCosSysAuditFilterRowRender 系统审计筛选行渲染守卫：类型/操作人/起止 + 应用/清空；
// 主文案无英文残留；筛选激活不触发网络（secLoaded 已置位）。
func TestCosSysAuditFilterRowRender(t *testing.T) {
	old := cosSystemSt
	st := &cosSystemState{
		tab: "security", secLoaded: true, ttl: "720", methods: "密码登录",
		secAudit: []cosSysAuditItem{{
			ID: "EV-1", CreatedAt: "2026-12-29T01:00:00Z", Actor: "owner", Source: "console",
			Entity: "app_plugin", EntityID: "p1", Op: "plugin.updated",
		}},
		auditType: "approval", auditActor: "张雷", auditFrom: "2026-12-01", auditTo: "2026-12-29",
	}
	cosSystemSt = st
	t.Cleanup(func() { cosSystemSt = old })
	cosListTextPrev = map[*string]string{}
	panel := cosB1Panel()
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(1400).Children(func() {
			a.cosSystemSecurityTab(c, panel, themeLightForTest(), st)
		})
	}, 1120, 1420)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "sys audit filters", texts, []string{
		"最近审计日志（1 条）", "应用", "清空筛选",
	})
	cosBatch2NoLeak(t, "sys audit filters", texts, []string{
		"auditType", "next_cursor", "limit=", "cursor=", "YYYY-MM-DD", "{", "}",
	})
}
