package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCosDelegationDetailClient(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"delegation":{"id":"D-20261230-0001","goal":"确认 10720 拆批","object_id":"10720","rule_id":"R10",`+
			`"status":"awaiting_readback","nudge_count":2,"max_nudge":3,"waiting_reason":"等仓","waiting_reason_inferred":true,`+
			`"success_criteria":"确认剩余 1 件是否补发","constraints":{"max_level":"L2","roles":["运营经理"]},`+
			`"resources":{"rule_version":"R10 2026-12-30.2"},"params":{"price_kind":"sale"}},`+
			`"receipt":{"delegation_id":"D-20261230-0001","delegation_status":"awaiting_readback","receipt":{`+
			`"id":"RC-1","delegation_id":"D-20261230-0001","final_state":"needs_confirmation",`+
			`"result":{"conclusion":"建议确认拆批","suggested_actions":["确认拆批","通知仓库"],"confirmation_card":{"action_type":"拆批确认"}},`+
			`"process":{"capabilities":[{"id":"A-C02","version":"2026-12-30.2"}],"data_queried":["order-lifecycle:10720"],`+
			`"rules_hit":[{"id":"R10","version":"2026-12-30.2"}],"confidence":0.86,"unanswered":["源端未返回拆批原因"]},`+
			`"evidence":[{"source":"order-lifecycle","shipped":"0/1"}],"pending_items":["确认拆批"],`+
			`"readback":{"method":"order-lifecycle","required":true}}}}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	c.tenant = "TEN-DG"
	d, err := c.cosDelegationDetail("D-20261230-0001")
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if gotPath != "/v1/tenants/TEN-DG/delegations/D-20261230-0001" {
		t.Fatalf("path = %q", gotPath)
	}
	if d.Delegation.SuccessCriteria == "" || d.Delegation.Constraints["max_level"] != "L2" {
		t.Fatalf("delegation detail = %+v", d.Delegation)
	}
	if d.Receipt == nil || d.Receipt.Receipt.FinalState != "needs_confirmation" {
		t.Fatalf("receipt = %+v", d.Receipt)
	}
	if d.Receipt.Receipt.Result["conclusion"] != "建议确认拆批" {
		t.Fatalf("result = %+v", d.Receipt.Receipt.Result)
	}
	if d.Receipt.Receipt.Process["confidence"] != 0.86 {
		t.Fatalf("process = %+v", d.Receipt.Receipt.Process)
	}
	srv2 := httptest.NewServer(http.NotFoundHandler())
	defer srv2.Close()
	c2 := &cosClient{base: srv2.URL, hc: srv2.Client()}
	c2.tenant = "TEN-DG"
	if _, err := c2.cosDelegationDetail("D-X"); err == nil {
		t.Fatal("expected 404 error")
	}
}

func TestCosRoleHomeRendersDelegationDetailAndHint(t *testing.T) {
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
			SnapshotID: "WB-TEST", AsOfLabel: "14:30", RefreshSeconds: 60, StaleAfterSeconds: 120, Total: 2,
			Delegations: []cosDelegation{
				{ID: "D-1", Goal: "确认 10720 拆批", ObjectID: "10720", RuleID: "R10",
					Status: "awaiting_readback", NudgeCount: 2, MaxNudge: 3, WaitingReason: "等仓", WaitingInferred: true},
				{ID: "D-2", Goal: "另一单", ObjectID: "10817", RuleID: "R10",
					Status: "pending", NudgeCount: 0, MaxNudge: 3},
			},
		},
		details: map[string]*cosDelegationDetailResp{
			"D-1": {
				Delegation: cosDelegation{ID: "D-1", Goal: "确认 10720 拆批", SuccessCriteria: "确认剩余 1 件是否补发",
					Constraints: map[string]any{"max_level": "L2"}, Resources: map[string]any{"rule_version": "R10 2026-12-30.2"}},
				Receipt: &cosDelegationReceiptWrap{Receipt: cosDelegationReceipt{
					FinalState: "needs_confirmation",
					Result: map[string]any{"conclusion": "建议确认拆批", "suggested_actions": []any{"确认拆批", "通知仓库"},
						"confirmation_card": map[string]any{"action_type": "拆批确认"}},
					Process: map[string]any{"capabilities": []any{map[string]any{"id": "A-C02", "version": "2026-12-30.2"}},
						"data_queried": []any{"order-lifecycle:10720"},
						"rules_hit":    []any{map[string]any{"id": "R10", "version": "2026-12-30.2"}},
						"confidence":   0.86, "unanswered": []any{"源端未返回拆批原因"}},
					Evidence:     []any{map[string]any{"source": "order-lifecycle", "shipped": "0/1"}},
					PendingItems: []any{"确认拆批"},
					Readback:     map[string]any{"method": "order-lifecycle"},
				}},
			},
		},
		detailOpen: map[string]bool{"D-1": true},
		hintOpen:   map[string]bool{"D-1": true},
	}
	t.Cleanup(func() { cosWorkbenchSt = oldWB })
	panel := cosRoleHomeTestPanel(c)
	st := cosRoleHomeTestState("TEN-X", "USR-OPS", "ops", data)
	texts := cosRoleHomeRenderTexts(t, panel, st)
	for _, want := range []string{
		"委托详情 · D-1", "成功判据：确认剩余 1 件是否补发", "约束：", "资源引用：",
		"回执（最终态：needs_confirmation）", "结论：建议确认拆批", "建议动作：确认拆批；通知仓库",
		"待确认卡：", "过程：能力 A-C02@2026-12-30.2", "命中规则 R10@2026-12-30.2",
		"置信度 0.86", "未答上 源端未返回拆批原因", "证据：", "回读方式：",
		"看订单", "下一步建议 ▾", "下一步建议 ▴",
		"运营核对拆批与剩余发货", "当前等仓（推断）", "看详情",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("内嵌详情/建议缺 %q\n%s", want, texts)
		}
	}
}
