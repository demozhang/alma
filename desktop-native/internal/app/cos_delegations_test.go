package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCosDelegationsClient(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path + "?" + r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"items":[{"id":"D-20261230-0001","goal":"确认 10720 差 1 件是拆批还是少拣",`+
			`"object_type":"order","object_id":"10720","ring":"F-06","rule_id":"R10","customer":"石器时代",`+
			`"status":"awaiting_readback","nudge_count":2,"max_nudge":3,"close_reason":"","readback_note":"等仓管回读",`+
			`"created_at":"2026-12-30T05:00:00Z"}],"total":1,"counts":{"pending":0,"awaiting_readback":1,"escalated":0,"closed":0}}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	c.tenant = "TEN-DG"
	d, err := c.cosDelegations(0)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if gotPath != "/v1/tenants/TEN-DG/delegations?limit=200" {
		t.Fatalf("path = %q", gotPath)
	}
	if d.Total != 1 || len(d.Items) != 1 {
		t.Fatalf("resp = %+v", d)
	}
	dg := d.Items[0]
	if dg.ID != "D-20261230-0001" || dg.Status != "awaiting_readback" || dg.NudgeCount != 2 || dg.MaxNudge != 3 {
		t.Fatalf("delegation = %+v", dg)
	}
	if d.Counts["awaiting_readback"] != 1 {
		t.Fatalf("counts = %+v", d.Counts)
	}
}

func TestCosDelegationsClientNotFound(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	c.tenant = "TEN-NOPE"
	if _, err := c.cosDelegations(10); err == nil {
		t.Fatal("expected 404 error")
	}
}

func TestCosDelegationProgressAndGroups(t *testing.T) {
	cases := []struct {
		dg   cosDelegation
		want string
	}{
		{cosDelegation{RuleID: "R10", ObjectID: "10720", Status: "pending", NudgeCount: 1, MaxNudge: 3},
			"R10·10720·已催办 1/3·待受托"},
		{cosDelegation{RuleID: "R10", ObjectID: "10720", Status: "escalated", NudgeCount: 3, MaxNudge: 3},
			"R10·10720·已催办 3/3·已升维"},
		{cosDelegation{RuleID: "R10", ObjectID: "10817", Status: "awaiting_readback", NudgeCount: 2},
			"R10·10817·已催办 2/3·等回读"},
		{cosDelegation{RuleID: "R10", ObjectID: "10720", Status: "awaiting_readback", NudgeCount: 2, WaitingReason: "等仓"},
			"R10·10720·已催办 2/3·等仓管回读"},
		{cosDelegation{RuleID: "R7", ObjectID: "99001", Status: "awaiting_readback", NudgeCount: 1, WaitingReason: "等工厂"},
			"R7·99001·已催办 1/3·等工厂回读"},
		{cosDelegation{RuleID: "R2", ObjectID: "9785", Status: "awaiting_readback", NudgeCount: 0, WaitingReason: "等签收单"},
			"R2·9785·已催办 0/3·等签收单回读"},
		{cosDelegation{RuleID: "R10", ObjectID: "10720", Status: "closed"},
			"R10·10720·已催办 0/3·已回读闭单"},
		{cosDelegation{Ring: "F-06", Status: "suspended", NudgeCount: 0, MaxNudge: 3},
			"F-06·—·已催办 0/3·已挂起"},
		{cosDelegation{Status: "assigned"},
			"委托·—·已催办 0/3·已受托"},
	}
	for _, tc := range cases {
		if got := cosDelegationProgress(tc.dg); got != tc.want {
			t.Errorf("progress(%+v) = %q, want %q", tc.dg, got, tc.want)
		}
	}
	pend, wait, closed := cosDelegationGroups([]cosDelegation{
		{ID: "A", Status: "pending"}, {ID: "B", Status: "escalated"},
		{ID: "C", Status: "awaiting_readback"}, {ID: "D", Status: "assigned"},
		{ID: "E", Status: "suspended"}, {ID: "F", Status: "closed"},
		{ID: "G", Status: "unknown_future"},
	})
	if len(pend) != 2 || pend[0].ID != "A" || pend[1].ID != "B" {
		t.Fatalf("pending = %+v", pend)
	}
	if len(wait) != 4 || wait[2].ID != "E" || wait[3].ID != "G" {
		t.Fatalf("waiting = %+v", wait)
	}
	if len(closed) != 1 || closed[0].ID != "F" {
		t.Fatalf("closed = %+v", closed)
	}
}

func TestCosRoleHomeRendersDelegationsInThreeColumns(t *testing.T) {
	c := cosRoleHomeTestClient("ops", "运营经理", "USR-OPS")
	c.apprCfgTenant = "TEN-X"
	c.apprCfg = &cosApprovalSettings{}
	c.apprCfg.Settings.ApproverRoles = []string{"owner", "ops"}
	data := &cosRoleHomeData{
		Pending: []cosApproval{}, Alerts: []cosAlertRule{},
		Flows: &cosBoardResp{Instances: []cosBoardInstance{}, Total: 0},
	}
	oldWB := cosWorkbenchSt
	cosWorkbenchSt = &cosWorkbenchState{
		tenant: "TEN-X", fetchedAt: time.Now(),
		data: &cosWorkbenchSnapshot{
			SnapshotID: "WB-20261230143000-TEN-X", AsOfLabel: "14:30",
			RefreshSeconds: 60, StaleAfterSeconds: 120, Total: 4,
			Delegations: []cosDelegation{
				{ID: "D-20261230-0001", Goal: "确认 10720 差 1 件是拆批还是少拣", ObjectID: "10720",
					RuleID: "R10", Customer: "石器时代", Status: "pending", NudgeCount: 1, MaxNudge: 3,
					CreatedAt: "2026-12-30T05:00:00Z"},
				{ID: "D-20261230-0002", Goal: "10720 已催 3 次未回读，升维处理", ObjectID: "10720",
					RuleID: "R10", Status: "escalated", NudgeCount: 3, MaxNudge: 3, EscalateTo: "运营经理"},
				{ID: "D-20261230-0003", Goal: "核实 10817 已拣未发", ObjectID: "10817",
					RuleID: "R10", Customer: "石器时代", Status: "awaiting_readback", NudgeCount: 2,
					WaitingReason: "等仓", ReadbackNote: "等仓管回读"},
				{ID: "D-20261230-0004", Goal: "10720 剩余发货已回读", ObjectID: "10720",
					RuleID: "R10", Status: "closed", NudgeCount: 0, CloseReason: "源端 order-lifecycle 已发 1/1"},
			},
		},
	}
	t.Cleanup(func() { cosWorkbenchSt = oldWB })
	panel := cosRoleHomeTestPanel(c)
	st := cosRoleHomeTestState("TEN-X", "USR-OPS", "ops", data)
	texts := cosRoleHomeRenderTexts(t, panel, st)
	// 三栏计数：待你处理 = pending + escalated = 2；Agent 跟进中 = awaiting_readback = 1；已回读闭单 = 1。
	for _, want := range []string{
		"待你处理·拍板（2）", "Agent 跟进中（1）", "已回读闭单（1）",
		"R10·10720·已催办 1/3·待受托",
		"R10·10720·已催办 3/3·已升维",
		"R10·10817·已催办 2/3·等仓管回读",
		"R10·10720·已催办 0/3·已回读闭单",
		"确认 10720 差 1 件是拆批还是少拣",
		"升维到 运营经理",
		"回读：等仓管回读",
		"关单：源端 order-lifecycle 已发 1/1",
		"看详情",
		"催办",
		"快照截至 14:30",
		"催办未送达（渠道未接，D-02）：仅计数 1 次，未实际通知本人",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("我的工作三栏缺 %q\n%s", want, texts)
		}
	}
}

func TestCosDelegationNudgeClient(t *testing.T) {
	var gotMethod, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":true,"escalated":false,"capped":false,"note":"已催办。"}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	c.tenant = "TEN-DG"
	if err := c.cosDelegationNudge("D-20261230-0001"); err != nil {
		t.Fatalf("nudge err = %v", err)
	}
	if gotMethod != "POST" || gotPath != "/v1/tenants/TEN-DG/delegations/D-20261230-0001/nudge" {
		t.Fatalf("request = %s %s", gotMethod, gotPath)
	}
	srv2 := httptest.NewServer(http.NotFoundHandler())
	defer srv2.Close()
	c2 := &cosClient{base: srv2.URL, hc: srv2.Client()}
	c2.tenant = "TEN-DG"
	if err := c2.cosDelegationNudge("D-X"); err == nil {
		t.Fatal("expected nudge error on 404")
	}
}
