package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 看板 P1 新 View 模板：真实价值流 + 一句话 + 建议≤3 + 11 环 + 选中环样本单；
// 不再渲染旧「总览」长文（cosIAPageHead/cosIAOverviewContent）。
func TestCosWorkbenchBoardViewTemplate(t *testing.T) {
	oldSt := cosWorkbenchSt
	oldSel := cosWBBoardSel
	t.Cleanup(func() { cosWorkbenchSt = oldSt; cosWBBoardSel = oldSel })
	cosWBBoardSel = cosWBBoardSelState{}
	inProg, overdue := 84, 0
	rings := []cosValueStreamRing{
		{Ring: "F-01", Name: "客户咨询/需求", Connected: false, Status: "未接入",
			Missing: "未接入（需新增：客户会话/委托记录表）"},
		{Ring: "F-06", Name: "拣配/发货/改期", Connected: true, Status: "红", Rules: []string{"R10"},
			SLA: &cosValueStreamSLA{Label: "T+15min 提醒", Value: 15, Unit: "min"},
			Cells: cosValueStreamCells{InProgress: &inProg, Overdue: &overdue,
				AvgStayDisplay: "—", CompletionRateDisplay: "—"},
			Samples: []cosValueStreamSample{
				{ExternalID: "10720", OrderNo: "SO-10720", Customer: "石器时代",
					Rules: []cosValueStreamRule{{Rule: "R10", Title: "部分发货未发齐", Severity: "error"}}},
				{ExternalID: "10817", OrderNo: "SO-10817", Customer: "石器时代",
					Rules: []cosValueStreamRule{{Rule: "R10", Title: "部分发货未发齐", Severity: "warn"}}},
			}},
	}
	rings = append(rings, cosValueStreamRing{Ring: "F-07", Name: "出库复核", Connected: true, Status: "黄", Rules: []string{"R4"},
		Samples: []cosValueStreamSample{
			{ExternalID: "20001", OrderNo: "SO-20001", Customer: "客户乙",
				Rules: []cosValueStreamRule{{Rule: "R4", Title: "发货后长期未签收", Severity: "warn"}}},
		}})
	for _, code := range []string{"F-02", "F-03", "F-04", "F-05", "F-08", "F-09", "F-10", "F-11"} {
		rings = append(rings, cosValueStreamRing{Ring: code, Name: code, Connected: false, Status: "未接入",
			Missing: "未接入（需新增：xxx）"})
	}
	vs := &cosValueStream{
		Available: true, SnapshotID: "WB-TEST", AsOfLabel: "14:30", ThresholdsStatus: "已定稿（D-11，2026-12-30）",
		Summary: cosValueStreamSummary{Red: 1, Yellow: 1, Green: 0, Unavailable: 9, OpenRecords: 84},
		Rings:   rings, Note: "只读聚合：不补 0。",
	}
	if n := len(cosValueStreamSuggestions(vs)); n == 0 || n > 3 {
		t.Fatalf("建议条应 1..3 条，got %d", n)
	}
	cosWorkbenchSt = &cosWorkbenchState{
		tenant: "TEN-WBB",
		data: &cosWorkbenchSnapshot{
			SnapshotID: "WB-TEST", AsOfLabel: "14:30",
			ValueStream: vs,
		},
		streamOpen: map[string]bool{},
		issues:     map[string]*cosValueStreamIssues{},
		issuesErr:  map[string]string{},
	}
	c := cosRoleHomeTestClient("ops", "运营经理", "USR-OPS")
	panel := cosRoleHomeTestPanel(c)
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(1500).Height(1100).Children(func() {
			a.cosWorkbenchBoardView(ctx, panel, themeLightForTest())
		})
	}, 1520, 1120)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"看板", "数据截至 14:30 · 红 1 · 黄 1 · 绿 0 · 未接入 9",
		cosValueStreamHeadline(vs),
		"全部 11", "红 1", "未接入 9",
		"环", "名称", "状态", "在单 / 信号", "SLA", "样本单",
		"F-06", "拣配/发货/改期", "SLA T+15min 提醒", "SO-10720",
		"F-07", "出库复核", "F-01", "未接入",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("看板列表缺 %q\n%s", want, texts)
		}
	}
	// 旧「总览」长文/旧页头/自造建议横幅不得再出现。
	for _, bad := range []string{"经营总览", "订单监控", "今日工作", "价值流 11 环 × 6 格", "旧总览", "建议先看"} {
		if strings.Contains(texts, bad) {
			t.Errorf("看板不应再出现旧内容/自造横幅 %q\n%s", bad, texts)
		}
	}
	// 点行进入详情页（带返回），展示环指标/规则/样本/动作；列表消失。
	if err := tt.Click("出库复核"); err != nil {
		t.Fatalf("click 出库复核: %v", err)
	}
	tt.Frame()
	texts2 := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"F-07 出库复核", "← 看板", "规则 R4", "SO-20001", "样本单",
		"看全部问题单", "去流程看板", "看单", "去处理",
	} {
		if !strings.Contains(texts2, want) {
			t.Errorf("环详情页缺 %q\n%s", want, texts2)
		}
	}
	if strings.Contains(texts2, "SLA T+15min 提醒") {
		t.Errorf("环详情页不应再显示 F-06 的 SLA\n%s", texts2)
	}
	// 返回列表
	if err := tt.Click("← 看板"); err != nil {
		t.Fatalf("click back: %v", err)
	}
	tt.Frame()
	texts3 := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts3, "全部 11") || !strings.Contains(texts3, "F-06") {
		t.Errorf("返回后应回到环列表\n%s", texts3)
	}
}

func TestCosWorkbenchBoardViewUnavailableRingsNoFakeNumbers(t *testing.T) {
	oldSt := cosWorkbenchSt
	t.Cleanup(func() { cosWorkbenchSt = oldSt })
	cosWorkbenchSt = &cosWorkbenchState{
		tenant: "TEN-WBB0",
		data: &cosWorkbenchSnapshot{
			AsOfLabel: "14:30",
			ValueStream: &cosValueStream{
				Available: false, AsOfLabel: "14:30",
				Summary: cosValueStreamSummary{Unavailable: 11},
			},
		},
	}
	c := cosRoleHomeTestClient("ops", "运营经理", "USR-OPS")
	panel := cosRoleHomeTestPanel(c)
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(1200).Height(600).Children(func() {
			a.cosWorkbenchBoardView(ctx, panel, themeLightForTest())
		})
	}, 1220, 620)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "看板") || !strings.Contains(texts, "11 环全部未接入") {
		t.Errorf("无价值流数据时应如实显示未接入，不铺假数\n%s", texts)
	}
	for _, bad := range []string{"建议先看", "红 1", "在单 0"} {
		if strings.Contains(texts, bad) {
			t.Errorf("无数据时不应出现 %q\n%s", bad, texts)
		}
	}
}
