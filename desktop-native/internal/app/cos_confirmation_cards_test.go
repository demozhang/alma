package app

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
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
	if _, err := c.cosCardApprove("CC-20261230-0001"); err != nil {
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
	if _, err := c2.cosCardApprove("CC-X"); err == nil {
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
		"订单 SO-10720 · 要办的事：改交期",
		"补充信息：计划发货日期 2026-12-30 · 生效日期 2026-12-30 · 确认人 运营经理",
		"送达方式：页面（不会自动发到企业微信或飞书）",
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
	if !strings.Contains(textsV, "当前账号仅可查看：请有审批权限的人确认") {
		t.Errorf("只读角色应显示等待审批人确认\n%s", textsV)
	}
}

func TestCosPendingCardsClient(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"items":[{"id":"CC-20261230-0002","status":"pending","channel":"page","object_type":"order","object_id":"10720","order_no":"SO-10720","rule_id":"R10","ring":"F-06","action_type":"改期","title":"10720 改期（工厂确认 12-31 发货）","params":{"new_date":"2026-12-31"},"effective_at":"2026-12-31","approver_role":"运营经理","draft":{"object":{"type":"order","id":"10720"},"action":"改期","params":{"new_date":"2026-12-31"},"effective_at":"2026-12-31"}}],"total":1}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	c.tenant = "TEN-CC"
	cards, err := c.cosPendingCards()
	if err != nil {
		t.Fatalf("cosPendingCards err = %v", err)
	}
	if len(cards) != 1 || cards[0].ID != "CC-20261230-0002" || cards[0].ActionType != "改期" {
		t.Fatalf("cards = %+v", cards)
	}
	if got := cards[0].Params["new_date"]; got != "2026-12-31" {
		t.Fatalf("params = %#v", cards[0].Params)
	}
	if len(paths) != 1 || paths[0] != "/v1/tenants/TEN-CC/confirmation-cards?status=pending&limit=50" {
		t.Fatalf("paths = %v", paths)
	}
	c2 := &cosClient{}
	if _, err := c2.cosPendingCards(); err == nil {
		t.Fatal("未登录 pull 应报错")
	}
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"detail":"无权限"}`, http.StatusForbidden)
	}))
	defer srv2.Close()
	c3 := &cosClient{base: srv2.URL, hc: srv2.Client()}
	c3.tenant = "TEN-CC"
	if _, err := c3.cosPendingCards(); err == nil || !strings.Contains(err.Error(), "待确认卡") {
		t.Fatalf("403 应报待确认卡拉取失败，err = %v", err)
	}
}

func cosApprovalCenterRenderTexts(t *testing.T, panel *cosPanel, st *cosapprovalcenterState) string {
	t.Helper()
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1500).Height(2000).Children(func() {
			a.cosApprovalCenterCardsBlock(c, panel, themeLightForTest(), st)
		})
	}, 1520, 2020)
	tt.Frame()
	return strings.Join(tt.Texts(), "\n")
}

func TestCosApprovalCenterRendersPendingCards(t *testing.T) {
	c := cosRoleHomeTestClient("ops", "运营经理", "USR-OPS")
	panel := cosRoleHomeTestPanel(c)
	st := &cosapprovalcenterState{
		tenant: "TEN-X", cardsFetched: true,
		cards: []cosConfirmationCard{{
			ID: "CC-20261230-0002", Status: "pending", Channel: "page", ObjectType: "order",
			ObjectID: "10720", OrderNo: "SO-10720", RuleID: "R10", Ring: "F-06", ActionType: "改期",
			Title:  "10720 改期（工厂确认 12-31 发货）",
			Params: map[string]any{"new_date": "2026-12-31"}, EffectiveAt: "2026-12-31",
			Summary: "工厂确认 12-31 发货，供应经理申请改期", ApproverRole: "运营经理",
			RemindAt: "2026-12-30T06:30:00Z", CreatedAt: "2026-12-30T06:00:00Z",
		}},
	}
	texts := cosApprovalCenterRenderTexts(t, panel, st)
	for _, want := range []string{
		"需要你确认的事项：批准后会按既定权限办理；暂时不能自动办理的会如实说明。驳回会记录原因，超时不会自动批准。通知只显示在页面。",
		"待确认卡（1）", "待确认",
		"10720 改期（工厂确认 12-31 发货）",
		"订单 SO-10720 · 要办的事：改期",
		"补充信息：新的日期 2026-12-31 · 生效日期 2026-12-31 · 确认人 运营经理",
		"送达方式：页面（不会自动发到企业微信或飞书）",
		"确认人 运营经理", "超时不自动批准", "批准", "驳回", "看订单",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("审批中心待确认卡缺 %q\n%s", want, texts)
		}
	}
	// 只读角色：只提示等待，不放批准/驳回。
	cv := cosRoleHomeTestClient("viewer", "只读", "USR-V")
	textsV := cosApprovalCenterRenderTexts(t, cosRoleHomeTestPanel(cv), st)
	if !strings.Contains(textsV, "当前账号仅可查看：请有审批权限的人确认") {
		t.Errorf("只读角色应显示等待审批人确认\n%s", textsV)
	}
	// 空态：说清楚这里会出现什么。
	empty := cosApprovalCenterRenderTexts(t, panel, &cosapprovalcenterState{tenant: "TEN-X", cardsFetched: true})
	if !strings.Contains(empty, "需要你确认的事项：当前没有 ✓（系统发现异常或智能助手起草的处理，会出现在这里）") {
		t.Errorf("空态缺失\n%s", empty)
	}
	// 拉卡失败：如实显示错误，不装成 0 张。
	bad := cosApprovalCenterRenderTexts(t, panel, &cosapprovalcenterState{tenant: "TEN-X", cardsFetched: true, cardsErr: "待确认卡拉取失败（HTTP 500）"})
	if !strings.Contains(bad, "待确认卡：待确认卡拉取失败（HTTP 500）") {
		t.Errorf("失败态缺失\n%s", bad)
	}
}
