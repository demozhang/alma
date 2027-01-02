package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosWorkLedgerDetailHumanizedRender(t *testing.T) {
	cosTechOpenSt = map[string]bool{}
	contract := map[string]any{
		"approved_by": "",
		"policy":      "source_readback",
		"required":    true,
		"c01_expected_artifacts": []any{map[string]any{
			"key": "sign_readback", "kind": "source_readback", "label": "签收回读证据", "required": true,
		}},
		"c02_acceptance_criteria": []any{map[string]any{
			"key": "order_signed", "label": "订单 SIGNED 回读",
			"params": map[string]any{"condition_type": "order_status_in", "values": []any{"SIGNED"}},
		}},
	}
	d := cosWLDetail{
		cosWLItem: cosWLItem{
			ID: "WI-5EF80E0F211B4224", Title: "订单 3602", Status: "blocked",
			ObjectType: "order", ObjectID: "3602", WorkflowID: "r4_sign_chase",
			UpdatedAt: "2026-12-29T10:04:00Z", BlockerCode: "result_missing", BlockerReason: "没有已提交的 Result",
		},
		CloseGate: cosWLCloseGate{OK: false, Blockers: []any{
			map[string]any{"code": "result_missing", "detail": "没有已提交的 Result"},
			map[string]any{"code": "acceptance_not_accepted", "detail": "没有独立验收通过（accepted）的 Acceptance"},
			map[string]any{"code": "open_wait_conditions", "detail": "仍有 1 个等待条件未满足"},
		}},
		Contract: contract,
		WaitConditions: []cosWLWait{{
			ID: "WWC-53C0B1A2", Kind: "object_state", ObjectType: "order_item", ObjectID: "3602", Status: "waiting",
		}},
		Results:     []cosWLResult{{ID: "RES-1", Summary: "已补发", Status: "submitted"}},
		Acceptances: []cosWLAcceptance{{ID: "ACC-1", ResultID: "RES-1", Verdict: "accepted", Notes: "照片齐全"}},
		Deliveries:  []cosWLDelivery{{ID: "DEL-1", Channel: "wecom", Status: "delivered"}},
	}
	st := &cosWLState{tenant: "TEN-X", detailID: d.ID, detail: &d, view: "all", status: "active"}
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(2400).Children(func() {
			(&App{}).cosWLDetailView(c, panel, themeLightForTest(), st, true, true)
		})
	}, 1120, 2420)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"完成条件：暂时不能结束", "还没有提交处理结果", "还没有通过他人确认", "还有 1 个等待事项未满足",
		"交付要求", "需要提交的材料", "签收核对证据（必需）", "平台核对",
		"需要满足的条件", "订单已签收", "订单状态属于：已签收",
		"证据来源：平台核对", "确认人：尚未确认", "是否必需：是",
		"流程：签收催办流程", "等待事项 · 订单条目 3602 · 对象状态：等待中",
		"处理结果（1）", "确认记录（1）", "交付记录（1）", "已提交", "企业微信", "已交付", "查看技术详情",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("detail render missing %q\n--- texts ---\n%s", want, texts)
		}
	}
	for _, bad := range []string{
		"result_missing", "acceptance_not_accepted", "open_wait_conditions",
		"\"code\"", "\"detail\"", "c01_expected_artifacts", "source_readback", "params",
		"{", "}", "WWC-53C0B1A2", "SIGNED", "submitted", "wecom",
		"r4_sign_chase", "回读核销", "契约", "关单闸", "阻塞", "投递", "验收", "独立验收", "未履行责任", "等待条件",
	} {
		if strings.Contains(texts, bad) {
			t.Errorf("detail main copy leaked %q\n--- texts ---\n%s", bad, texts)
		}
	}
	if err := tt.Click("查看技术详情"); err != nil {
		t.Fatalf("click tech fold: %v", err)
	}
	tt.Frame()
	opened := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"c01_expected_artifacts", "source_readback", "close_gate", "收起技术详情"} {
		if !strings.Contains(opened, want) {
			t.Errorf("tech detail opened missing %q", want)
		}
	}
}

func TestCosApprovalDetailHumanizedRender(t *testing.T) {
	cosTechOpenSt = map[string]bool{}
	cosapprUISt = nil
	ap := cosApproval{
		ID: "APV-HUMAN-1", Action: "custom.action", Status: "pending",
		Payload: map[string]any{
			"summary": map[string]any{
				"note": "客户改期", "count": "2", "status": "pending", "mystery": "需要人工确认",
			},
		},
	}
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(2200).Children(func() {
			(&App{}).cosApprDetailPane(c, panel, themeLightForTest(), &ap)
		})
	}, 1020, 2220)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "custom.action") {
		t.Fatalf("approval detail leaked raw action in main copy:\n%s", texts)
	}
	for _, bad := range []string{"custom.action", "note=", "count=", "mystery", "{", "}"} {
		if strings.Contains(texts, bad) {
			t.Errorf("approval detail main copy leaked %q\n%s", bad, texts)
		}
	}
	if !strings.Contains(texts, "其他审批事项") || !strings.Contains(texts, "备注：客户改期") {
		t.Errorf("approval detail missing Chinese summary:\n%s", texts)
	}
	// 展开「详情」后仍不吐英文 key / k=v
	if err := tt.Click("详情 ▸"); err != nil {
		t.Fatalf("click detail: %v", err)
	}
	tt.Frame()
	expanded := strings.Join(tt.Texts(), "\n")
	for _, bad := range []string{"custom.action", "note=", "mystery", "k="} {
		if strings.Contains(expanded, bad) {
			t.Errorf("approval expanded detail leaked %q\n%s", bad, expanded)
		}
	}
	if !strings.Contains(expanded, "其他信息") || !strings.Contains(expanded, "需要人工确认") {
		t.Errorf("approval expanded detail missing fallback Chinese:\n%s", expanded)
	}
	// 原始 JSON 默认收起，点开技术详情才可见
	if strings.Contains(expanded, "\"payload\"") {
		t.Fatalf("raw payload should be collapsed by default")
	}
	if err := tt.Click("查看技术详情"); err != nil {
		t.Fatalf("click approval tech fold: %v", err)
	}
	tt.Frame()
	tech := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(tech, "custom.action") || !strings.Contains(tech, "\"payload\"") {
		t.Errorf("approval tech fold did not reveal raw JSON")
	}
}

func TestCosApprovalCenterActionCardHumanizedRender(t *testing.T) {
	cosTechOpenSt = map[string]bool{}
	cfg := &cosApprovalPolicyResp{
		Roles:   []cosApprovalPolicyRole{{Value: "owner", Label: "所有者"}},
		Members: []cosApprovalPolicyMember{{ID: "U1", Label: "盛包"}},
		Settings: cosApprovalPolicySettings{
			ApproverRoles: []string{"owner"},
		},
	}
	act := cosApprovalPolicyAction{
		Key: "shengbao.rule_settings", Label: "规则参数变更", Scope: "R1–R9 规则参数",
		ExecutionMode: "auto_apply_readback", RequireApproval: true, LockedRequired: true,
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Children(func() {
			(&App{}).cosApprovalActionCard(c, themeLightForTest(), cfg, act)
		})
	}, 920, 900)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"规则参数变更", "自动处理，并核对结果", "必须审批", "查看技术详情"} {
		if !strings.Contains(texts, want) {
			t.Errorf("action card missing %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{"shengbao.rule_settings", "动作键", "auto_apply_readback"} {
		if strings.Contains(texts, bad) {
			t.Errorf("action card main copy leaked %q\n%s", bad, texts)
		}
	}
	if err := tt.Click("查看技术详情"); err != nil {
		t.Fatalf("click action tech fold: %v", err)
	}
	tt.Frame()
	if opened := strings.Join(tt.Texts(), "\n"); !strings.Contains(opened, "shengbao.rule_settings") || !strings.Contains(opened, "auto_apply_readback") {
		t.Errorf("action tech fold did not reveal raw fields")
	}
}

func TestCosBriefTimeoutErrorHumanizedRender(t *testing.T) {
	cosUnmannedSt = nil
	panel := &cosPanel{briefErr: "Get \"http://127.0.0.1:8011/v1/tenants/TEN-39A1D2B883C44122/app-plugins/shengbao-waylink/operations-brief\": context deadline exceeded (Client.Timeout exceeded while awaiting headers)"}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Children(func() {
			(&App{}).cosBriefContent(c, panel, themeLightForTest())
		})
	}, 920, 700)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "加载超时，请稍后重试") {
		t.Fatalf("brief timeout render missing Chinese message: %q", texts)
	}
	for _, bad := range []string{"http://", "context deadline", "Client.Timeout", "127.0.0.1"} {
		if strings.Contains(texts, bad) {
			t.Errorf("brief timeout render leaked %q: %q", bad, texts)
		}
	}
}
