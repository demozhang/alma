package app

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCosCardDecideClient(t *testing.T) {
	var calls []string
	var rejectBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		if strings.HasSuffix(r.URL.Path, "/reject") {
			b, _ := io.ReadAll(r.Body)
			rejectBody = string(b)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":true}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	c.tenant = "TEN-CC"
	if err := c.cosCardApprove("CC-20261230-0001"); err != nil {
		t.Fatalf("approve err = %v", err)
	}
	if err := c.cosCardReject("CC-20261230-0001", "不认可日期"); err != nil {
		t.Fatalf("reject err = %v", err)
	}
	if len(calls) != 2 || calls[0] != "POST /v1/tenants/TEN-CC/confirmation-cards/CC-20261230-0001/approve" ||
		calls[1] != "POST /v1/tenants/TEN-CC/confirmation-cards/CC-20261230-0001/reject" {
		t.Fatalf("calls = %v", calls)
	}
	if !strings.Contains(rejectBody, "不认可日期") {
		t.Fatalf("reject body = %q", rejectBody)
	}
	srv2 := httptest.NewServer(http.NotFoundHandler())
	defer srv2.Close()
	c2 := &cosClient{base: srv2.URL, hc: srv2.Client()}
	c2.tenant = "TEN-CC"
	if err := c2.cosCardApprove("CC-X"); err == nil {
		t.Fatal("expected error on 404")
	}
}

func TestCosRoleHomeRendersPendingCards(t *testing.T) {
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
			SnapshotID: "WB-TEST", AsOfLabel: "14:30", RefreshSeconds: 60, StaleAfterSeconds: 120,
			Total: 0, PendingCards: 1,
			Cards: []cosConfirmationCard{{
				ID: "CC-20261230-0001", Status: "pending", Channel: "page", ObjectType: "order",
				ObjectID: "10720", OrderNo: "SO-10720", RuleID: "R7", ActionType: "改交期",
				Title:  "10720 改交期（工厂确认 12-30 发货）",
				Params: map[string]any{"planned_ship_date": "2026-12-30"}, EffectiveAt: "2026-12-30",
				Summary: "工厂确认 12-30 发货，供应经理申请改期", ApproverRole: "运营经理",
				RemindAt: "2026-12-30T06:30:00Z", CreatedAt: "2026-12-30T06:00:00Z",
			}},
		},
	}
	t.Cleanup(func() { cosWorkbenchSt = oldWB })
	panel := cosRoleHomeTestPanel(c)
	st := cosRoleHomeTestState("TEN-X", "USR-OPS", "ops", data)
	texts := cosRoleHomeRenderTexts(t, panel, st)
	for _, want := range []string{
		"待你处理·拍板（1）", "待确认卡（1）", "待确认",
		"10720 改交期（工厂确认 12-30 发货）",
		"对象 SO-10720（order）· 动作 改交期 · 规则 R7",
		`草稿：参数 {"planned_ship_date":"2026-12-30"} · 生效 2026-12-30 · 审批人 运营经理`,
		"渠道：页面（D-02 未接，仅落页面；不假装已推企微/飞书）",
		"说明：工厂确认 12-30 发货，供应经理申请改期",
		"确认人 运营经理", "超时不自动批准", "批准", "驳回", "看订单",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("我的工作待确认卡缺 %q\n%s", want, texts)
		}
	}
	// 只读角色：不显示批准/驳回，显示等待审批人确认。
	cv := cosRoleHomeTestClient("viewer", "只读", "USR-V")
	cv.apprCfgTenant = "TEN-X"
	cv.apprCfg = &cosApprovalSettings{}
	cv.apprCfg.Settings.ApproverRoles = []string{"owner", "ops"}
	stv := cosRoleHomeTestState("TEN-X", "USR-V", "viewer", data)
	textsV := cosRoleHomeRenderTexts(t, cosRoleHomeTestPanel(cv), stv)
	if !strings.Contains(textsV, "只读账号：等待审批人确认") {
		t.Errorf("只读角色应显示等待审批人确认\n%s", textsV)
	}
}
