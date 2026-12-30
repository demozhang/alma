package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCosWorkInboxClient(t *testing.T) {
	var gotURI string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotURI = r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"generated_at":"2026-12-30T08:40:00Z","as_of_label":"16:40",
			"roles":[{"key":"运营经理","label":"运营经理","todo":2,"waiting":1,"done_today":5}],
			"items":[{"id":"card:CC-1","kind":"card","state":"todo","role_key":"运营经理","role_label":"运营经理",
				"title":"10720 申请改期到 12-31","subject":"SO-10720","object_id":"10720","action_kind":"card_decide",
				"actions":["approve","reject"],"ref_id":"CC-1","rule_id":"R10","waited_minutes":42},
				{"id":"flow:SWF-1","kind":"flow","state":"waiting","role_key":"运营经理","title":"等待源端发齐回读",
				"actions":[],"ref_id":"SWF-1","rule_id":"R10"}],
			"counts":{"todo":2,"waiting":1,"done_today":5},"note":"只读聚合"}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	c.tenant = "TEN-WI"
	out, err := c.cosWorkInbox()
	if err != nil {
		t.Fatalf("cosWorkInbox err = %v", err)
	}
	if gotURI != "/v1/tenants/TEN-WI/work-inbox?limit=500" {
		t.Fatalf("uri = %q", gotURI)
	}
	if out.AsOfLabel != "16:40" || out.Counts.Todo != 2 || out.Counts.Waiting != 1 || len(out.Roles) != 1 {
		t.Fatalf("resp = %+v", out)
	}
	if len(out.Items) != 2 || out.Items[0].Kind != "card" || len(out.Items[0].Actions) != 2 ||
		out.Items[0].Actions[0] != "approve" || out.Items[0].WaitedMinutes != 42 {
		t.Fatalf("items = %+v", out.Items)
	}
	c2 := &cosClient{}
	if _, err := c2.cosWorkInbox(); err == nil {
		t.Fatal("未登录应报错")
	}
	srv403 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"detail":"no"}`, http.StatusForbidden)
	}))
	defer srv403.Close()
	c3 := &cosClient{base: srv403.URL, hc: srv403.Client()}
	c3.tenant = "TEN-WI"
	if _, err := c3.cosWorkInbox(); err == nil || !strings.Contains(err.Error(), "岗位收件箱") {
		t.Fatalf("403 err = %v", err)
	}
}

func TestCosWorkInboxActionLabels(t *testing.T) {
	for act, want := range map[string]string{"approve": "批准", "reject": "驳回", "advance": "标记本步完成", "nudge": "催一下"} {
		if got := cosWIActionLabel(act); got != want {
			t.Errorf("cosWIActionLabel(%q) = %q, want %q", act, got, want)
		}
	}
	if got := cosWIWaitedText(130); got != "已等 2 小时" {
		t.Errorf("waited = %q", got)
	}
	if got := cosWIWaitedText(42); got != "已等 42 分钟" {
		t.Errorf("waited = %q", got)
	}
}
