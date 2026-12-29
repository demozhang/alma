package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func cosDigestInt(n int) *int { return &n }

func cosDigestTestReset(t *testing.T) {
	t.Helper()
	oldMentions := cosmentionsSt
	oldDigestUI := cosFinanceDigestUISt
	oldAppr := cosapprUISt
	oldBoard := cosboardSt
	cosFinanceDigestUISt = &cosFinanceDigestUIState{sectionOpen: map[string]bool{}}
	cosapprUISt = &cosapprUIState{expanded: map[string]bool{}, reasons: map[string]*string{}}
	t.Cleanup(func() {
		cosmentionsSt = oldMentions
		cosFinanceDigestUISt = oldDigestUI
		cosapprUISt = oldAppr
		cosboardSt = oldBoard
	})
}

func cosDigestTestFull() *cosFinanceDigest {
	return &cosFinanceDigest{
		Version:     1,
		Kind:        "finance_receivable",
		Title:       "应收底稿",
		BusinessDay: "2026-12-30",
		GeneratedAt: "2026-12-30T09:00:00+08:00",
		Metrics: []cosFinanceDigestMetric{
			{Label: "今日下单", Value: "12 笔", Sub: "¥21,460"},
			{Label: "今日未签收", Value: "5 笔", Sub: "¥9,280"},
			{Label: "本月已签收", Value: "286 笔", Sub: "¥586,400"},
			{Label: "在途", Value: "8 笔", Sub: "¥23,180"},
			{Label: "R4", Value: "9 条"},
		},
		Sections: []cosFinanceDigestSection{
			{Key: "kpi", Title: "一分钟看板", Lines: []string{"今日：下单 12 笔 ¥21,460", "R4：9 条进行中；R2：2 条需财务核对"}},
			{Key: "overview", Title: "总览", Lines: []string{"总览摘要行", "总览正文隐藏行"}},
			{Key: "r2", Title: "R2 提醒", Lines: []string{"已签收但应收为 0：2 条；负责人 财务经理", "核对签收单与应收金额；需补应收 / 改账 → 走审批，不自动改账。"}},
			{Key: "r4", Title: "R4 催办联动", Lines: []string{"R4 摘要行", "R4 正文隐藏行"}},
		},
		Actions: []cosFinanceDigestAction{{
			Rule:  "R2",
			Title: "已签收但应收为 0",
			Owner: "财务",
			Count: cosDigestInt(2),
			Samples: []cosFinanceDigestSample{
				{ExternalID: "2207431441499136-03", Customer: "小焦烧烤", BusinessDate: "2026-12-29", Status: "SIGNED"},
				{ExternalID: "2207431441499136-04", Customer: "石器时代", BusinessDate: "2026-12-29", Status: "SIGNED"},
			},
			NextStep:   "核对签收单与应收；需补应收/改账走审批，不自动改账",
			WorkflowID: "r2_receivable_review",
			ActionKey:  "receivable_adjust",
		}},
		FYI: []cosFinanceDigestFYI{{
			Rule:       "R4",
			Title:      "发货后长期未签收",
			Owner:      "运营+司机",
			Count:      cosDigestInt(9),
			Note:       "运营+司机跟进中，Agent 已自动催办；财务仅知会",
			WorkflowID: "r4_unsigned",
		}},
	}
}

func TestCosFinanceDigestJSONDecode(t *testing.T) {
	raw := `{
		"id": "M-DIG", "channel": "finance", "sender": "财务对账助手", "text": "日报全文",
		"created_at": "2026-12-30T09:00:00+08:00",
		"digest": {
			"version": 1, "kind": "finance_receivable", "title": "应收底稿",
			"business_day": "2026-12-30", "generated_at": "2026-12-30T09:00:00+08:00",
			"metrics": [{"label": "今日下单", "value": "12 笔", "sub": "¥21,460"}],
			"sections": [{"key": "kpi", "title": "一分钟看板", "lines": ["今日：下单 12 笔"]}],
			"actions": [{
				"rule": "R2", "title": "已签收但应收为 0", "owner": "财务", "count": 2,
				"samples": [{"external_id": "2207431441499136-03", "customer": "小焦烧烤", "business_date": "2026-12-29", "status": "SIGNED"}],
				"next_step": "核对签收单与应收；需补应收/改账走审批，不自动改账",
				"workflow_id": "r2_receivable_review", "action_key": "receivable_adjust"
			}],
			"fyi": [{"rule": "R4", "title": "发货后长期未签收", "owner": "运营+司机", "count": 9,
				"note": "运营+司机跟进中，Agent 已自动催办；财务仅知会", "workflow_id": "r4_unsigned"}]
		}
	}`
	var m cosMention
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("unmarshal mention with digest: %v", err)
	}
	if m.Digest == nil {
		t.Fatal("digest 未解码")
	}
	d := m.Digest
	if d.Version != 1 || d.Kind != "finance_receivable" || d.Title != "应收底稿" || d.BusinessDay != "2026-12-30" {
		t.Fatalf("digest header = %+v", d)
	}
	if len(d.Metrics) != 1 || d.Metrics[0].Label != "今日下单" || d.Metrics[0].Value != "12 笔" || d.Metrics[0].Sub != "¥21,460" {
		t.Fatalf("metrics = %+v", d.Metrics)
	}
	if len(d.Sections) != 1 || d.Sections[0].Key != "kpi" || len(d.Sections[0].Lines) != 1 {
		t.Fatalf("sections = %+v", d.Sections)
	}
	if len(d.Actions) != 1 {
		t.Fatalf("actions = %+v", d.Actions)
	}
	act := d.Actions[0]
	if act.Rule != "R2" || act.Owner != "财务" || act.Count == nil || *act.Count != 2 || len(act.Samples) != 1 ||
		act.Samples[0].ExternalID != "2207431441499136-03" || act.NextStep == "" || act.ActionKey != "receivable_adjust" {
		t.Fatalf("action = %+v", act)
	}
	if len(d.FYI) != 1 || d.FYI[0].Rule != "R4" || d.FYI[0].Count == nil || *d.FYI[0].Count != 9 {
		t.Fatalf("fyi = %+v", d.FYI)
	}

	// 缺 digest：旧提及保持原样（nil，安全）。
	var plain cosMention
	if err := json.Unmarshal([]byte(`{"id":"M-PLAIN","text":"普通提及"}`), &plain); err != nil {
		t.Fatalf("unmarshal plain mention: %v", err)
	}
	if plain.Digest != nil {
		t.Fatalf("plain mention digest = %+v, want nil", plain.Digest)
	}

	// digest 字段全部缺省：nil/空切片安全、不 panic。
	var empty cosMention
	if err := json.Unmarshal([]byte(`{"id":"M-EMPTY","digest":{}}`), &empty); err != nil {
		t.Fatalf("unmarshal empty digest: %v", err)
	}
	if empty.Digest == nil {
		t.Fatal("空 digest 应解码为非 nil 结构（缺失字段全零值）")
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Height(300).Children(func() {
			(&App{}).cosFinanceDigestCard(c, &cosPanel{prefix: "cosm-"}, themeLightForTest(), "cosm-digest-empty", empty.Digest)
		})
	}, 920, 320)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"财务日报", "仅知会", "查看完整底稿"} {
		if !strings.Contains(texts, want) {
			t.Errorf("空 digest 渲染缺 %q\n%s", want, texts)
		}
	}
}

func TestCosFinanceDigestPureHelpers(t *testing.T) {
	if got := cosFinanceDigestActionTotal(nil); got != 0 {
		t.Fatalf("nil digest total = %d", got)
	}
	if got := cosFinanceDigestActionTotal(&cosFinanceDigest{}); got != 0 {
		t.Fatalf("no actions total = %d", got)
	}
	if got := cosFinanceDigestActionTotal(&cosFinanceDigest{Actions: []cosFinanceDigestAction{
		{Count: cosDigestInt(2)}, {Count: cosDigestInt(3)},
	}}); got != 5 {
		t.Fatalf("sum counts = %d, want 5", got)
	}
	// 缺 count：按 len(actions) 计。
	if got := cosFinanceDigestActionTotal(&cosFinanceDigest{Actions: []cosFinanceDigestAction{{}, {}}}); got != 2 {
		t.Fatalf("nil counts total = %d, want 2", got)
	}
	// 明确 count=0：不计（仅知会）。
	if got := cosFinanceDigestActionTotal(&cosFinanceDigest{Actions: []cosFinanceDigestAction{{Count: cosDigestInt(0)}}}); got != 0 {
		t.Fatalf("zero count total = %d, want 0", got)
	}
	if got := cosFinanceDigestBadgeLabel(&cosFinanceDigest{Actions: []cosFinanceDigestAction{{Count: cosDigestInt(2)}}}); got != "需要你处理 2 项" {
		t.Fatalf("badge = %q", got)
	}
	if got := cosFinanceDigestBadgeLabel(&cosFinanceDigest{}); got != "仅知会" {
		t.Fatalf("empty badge = %q", got)
	}

	if got := cosFinanceDigestCountText(nil); got != "" {
		t.Fatalf("nil count text = %q", got)
	}
	if got := cosFinanceDigestCountText(cosDigestInt(0)); got != "0 条" {
		t.Fatalf("zero count text = %q", got)
	}
	if got := cosFinanceDigestCountText(cosDigestInt(9)); got != "9 条" {
		t.Fatalf("count text = %q", got)
	}

	if got := cosFinanceDigestSampleLine(cosFinanceDigestSample{
		ExternalID: " 2207431441499136-03 ", Customer: "", BusinessDate: "2026-12-29", Status: "SIGNED",
	}); got != "2207431441499136-03 · 2026-12-29 · SIGNED" {
		t.Fatalf("sample line = %q", got)
	}
	if got := cosFinanceDigestFYILine(cosFinanceDigestFYI{
		Rule: "R4", Title: "发货后长期未签收", Owner: "运营+司机", Count: cosDigestInt(9),
		Note: "运营+司机跟进中，Agent 已自动催办；财务仅知会",
	}); got != "知会 · R4 发货后长期未签收 · 9 条 · 运营+司机 —— 运营+司机跟进中，Agent 已自动催办；财务仅知会" {
		t.Fatalf("fyi line = %q", got)
	}
	if got := cosFinanceDigestFYILine(cosFinanceDigestFYI{
		Rule: "R2", Title: "已签收但应收为 0", Owner: "财务", Count: cosDigestInt(0),
	}); got != "知会 · R2 已签收但应收为 0 · 0 条 · 财务" {
		t.Fatalf("zero-count fyi line = %q", got)
	}

	if got := cosFinanceDigestTitle(&cosFinanceDigest{Kind: "finance_receivable", BusinessDay: "2026-12-30"}); got != "财务日报 · 应收底稿 · 2026-12-30" {
		t.Fatalf("title fallback = %q", got)
	}
	if got := cosFinanceDigestTitle(nil); got != "财务日报" {
		t.Fatalf("nil title = %q", got)
	}

	kpi := cosFinanceDigestSection{Key: "kpi", Title: "一分钟看板"}
	overview := cosFinanceDigestSection{Key: "overview", Title: "总览"}
	r2 := cosFinanceDigestSection{Key: "r2", Title: "R2 提醒"}
	r4 := cosFinanceDigestSection{Key: "r4", Title: "R4 催办联动"}
	if !cosFinanceDigestSectionDefaultOpen(kpi) || !cosFinanceDigestSectionDefaultOpen(r2) {
		t.Fatal("一分钟看板 / R2 提醒应默认展开")
	}
	if cosFinanceDigestSectionDefaultOpen(overview) || cosFinanceDigestSectionDefaultOpen(r4) {
		t.Fatal("总览 / R4 应默认收起")
	}
	// 标题兜底：key 缺省时按标题认默认展开。
	if !cosFinanceDigestSectionDefaultOpen(cosFinanceDigestSection{Title: "一分钟看板"}) ||
		!cosFinanceDigestSectionDefaultOpen(cosFinanceDigestSection{Title: "R2 提醒"}) {
		t.Fatal("标题兜底默认展开失败")
	}
	d := &cosFinanceDigest{Sections: []cosFinanceDigestSection{kpi, overview, r2, r4}}
	open := cosFinanceDigestDefaultSections(d)
	if !open[cosFinanceDigestSectionID(kpi, 0)] || !open[cosFinanceDigestSectionID(r2, 2)] {
		t.Fatalf("default open = %v", open)
	}
	if open[cosFinanceDigestSectionID(overview, 1)] || open[cosFinanceDigestSectionID(r4, 3)] {
		t.Fatalf("collapsed sections opened by default: %v", open)
	}
	if got := cosFinanceDigestSectionPreview(cosFinanceDigestSection{Lines: []string{"", " 摘要 ", "正文"}}); got != "摘要" {
		t.Fatalf("section preview = %q", got)
	}

	// 路由目标：R2 → 流程看板 + R2 过滤；未映射规则（R6）不硬跳。
	if sec, rule := cosFinanceDigestJump("R2"); sec != cosSecBoard || rule != "R2" {
		t.Fatalf("jump R2 = (%q,%q)", sec, rule)
	}
	if sec, rule := cosFinanceDigestJump(" R4 "); sec != cosSecBoard || rule != "R4" {
		t.Fatalf("jump R4 = (%q,%q)", sec, rule)
	}
	if sec, rule := cosFinanceDigestJump("R6"); sec != "" || rule != "" {
		t.Fatalf("jump R6 = (%q,%q), want empty", sec, rule)
	}
	if sec, rule := cosFinanceDigestJump("  "); sec != "" || rule != "" {
		t.Fatalf("jump blank = (%q,%q)", sec, rule)
	}
	if got := cosFinanceDigestActionJumpLabel("R2"); got != "看 R2 任务" {
		t.Fatalf("jump label = %q", got)
	}
	if got := cosFinanceDigestActionJumpLabel(""); got != "看任务" {
		t.Fatalf("blank jump label = %q", got)
	}

	// 选卡：跳过无 digest 的旧提及，取第一条带 digest 的。
	items := []cosMention{
		{ID: "M1", Text: "旧消息"},
		{ID: "M2", Digest: &cosFinanceDigest{Title: "第一条"}},
		{ID: "M3", Digest: &cosFinanceDigest{Title: "第二条"}},
	}
	if id, picked := cosFinanceDigestPick(items); id != "M2" || picked == nil || picked.Title != "第一条" {
		t.Fatalf("pick = (%q,%+v)", id, picked)
	}
	if id, picked := cosFinanceDigestPick([]cosMention{{ID: "M1"}}); id != "" || picked != nil {
		t.Fatalf("pick no digest = (%q,%+v)", id, picked)
	}
}

func TestCosFinanceDigestStripNoDigestDrawsNothing(t *testing.T) {
	cosDigestTestReset(t)
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}, prefix: "cosm-"}
	cosmentionsSt = &cosmentionsState{
		tenant: "TEN-X",
		data:   &cosMentionsResp{Items: []cosMention{{ID: "M1", Text: "普通提及，无 digest"}}},
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(300).Children(func() {
			(&App{}).cosFinanceDigestStrip(c, panel, themeLightForTest())
		})
	}, 1020, 320)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if strings.TrimSpace(texts) != "" {
		t.Fatalf("无 digest 时 strip 应什么都不画，实际:\n%s", texts)
	}
}

func TestCosFinanceDigestStripRendersAndCard(t *testing.T) {
	cosDigestTestReset(t)
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}, prefix: "cosm-"}
	d := cosDigestTestFull()
	cosmentionsSt = &cosmentionsState{
		tenant: "TEN-X",
		data: &cosMentionsResp{Items: []cosMention{
			{ID: "M-OLD", Text: "旧消息"},
			{ID: "M-DIG", Sender: "财务对账助手", Channel: "finance", Text: "整篇财务日报原文不应该铺在工作台",
				CreatedAt: "2026-12-30T09:00:00+08:00", Digest: d},
		}},
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(700).Children(func() {
			(&App{}).cosFinanceDigestStrip(c, panel, themeLightForTest())
		})
	}, 1120, 720)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"财务日报 · 应收底稿 · 2026-12-30",
		"需要你处理 2 项",
		"只读",
		"今日下单", "12 笔", "¥21,460", "本月已签收", "286 笔",
		"R2", "已签收但应收为 0", "2 条", "· 财务",
		"2207431441499136-03", "小焦烧烤", "2026-12-29",
		"下一步：核对签收单与应收；需补应收/改账走审批，不自动改账",
		"看 R2 任务",
		"查看完整底稿",
		"知会 · R4 发货后长期未签收 · 9 条 · 运营+司机 —— 运营+司机跟进中，Agent 已自动催办；财务仅知会",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("短卡缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "整篇财务日报原文") {
		t.Error("短卡不应铺原始日报全文")
	}
	if len(tt.FindAll("看 R4 任务")) != 0 {
		t.Error("R4 只读知会不应提供按钮")
	}
	if strings.Contains(texts, "一分钟看板") {
		t.Error("完整底稿抽屉默认不应打开")
	}
}

func TestCosFinanceDigestOnlyNotifyAndZeroCountFYI(t *testing.T) {
	cosDigestTestReset(t)
	d := &cosFinanceDigest{
		Kind: "finance_receivable",
		FYI: []cosFinanceDigestFYI{{
			Rule: "R2", Title: "已签收但应收为 0", Owner: "财务", Count: cosDigestInt(0), Note: "今日无命中",
		}},
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Height(300).Children(func() {
			(&App{}).cosFinanceDigestCard(c, &cosPanel{prefix: "cosm-"}, themeLightForTest(), "digest-notify", d)
		})
	}, 920, 320)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"财务日报 · 应收底稿", "仅知会",
		"知会 · R2 已签收但应收为 0 · 0 条 · 财务 —— 今日无命中",
		"查看完整底稿",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("仅知会卡缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "今日下单") {
		t.Error("无 metrics 不应出 KPI 行")
	}
}

func TestCosFinanceDigestTruncatesSamplesAndMetrics(t *testing.T) {
	cosDigestTestReset(t)
	var metrics []cosFinanceDigestMetric
	for i := 1; i <= 7; i++ {
		metrics = append(metrics, cosFinanceDigestMetric{Label: "指标" + itoa(i), Value: itoa(i) + " 笔"})
	}
	var samples []cosFinanceDigestSample
	for i := 1; i <= 5; i++ {
		samples = append(samples, cosFinanceDigestSample{ExternalID: "E-" + itoa(i), Customer: "客户" + itoa(i)})
	}
	d := &cosFinanceDigest{
		Title: "应收底稿", BusinessDay: "2026-12-30", Metrics: metrics,
		Actions: []cosFinanceDigestAction{{Rule: "R2", Title: "已签收但应收为 0", Owner: "财务",
			Count: cosDigestInt(5), Samples: samples}},
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Height(500).Children(func() {
			(&App{}).cosFinanceDigestCard(c, &cosPanel{prefix: "cosm-"}, themeLightForTest(), "digest-trunc", d)
		})
	}, 920, 520)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"指标6", "E-1", "E-2", "E-3", "等 5 条"} {
		if !strings.Contains(texts, want) {
			t.Errorf("截断样例缺 %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{"指标7", "E-4", "E-5"} {
		if strings.Contains(texts, bad) {
			t.Errorf("超限内容不应出现 %q\n%s", bad, texts)
		}
	}
}

func TestCosFinanceDigestDrawerOpenToggleClose(t *testing.T) {
	cosDigestTestReset(t)
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}, prefix: "cosm-"}
	d := cosDigestTestFull()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(780).Children(func() {
			(&App{}).cosFinanceDigestCard(c, panel, themeLightForTest(), "cosm-digest-drawer", d)
		})
	}, 1120, 800)
	tt.Frame()
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "一分钟看板") {
		t.Fatal("打开前不应出现抽屉分节")
	}

	if err := tt.Click("查看完整底稿"); err != nil {
		t.Fatalf("click 查看完整底稿: %v", err)
	}
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"财务对账助手 · 应收底稿", "只读", "2026-12-30",
		"一分钟看板", "R2 提醒", "总览", "R4 催办联动",
		"今日：下单 12 笔 ¥21,460", "R4：9 条进行中；R2：2 条需财务核对",
		"已签收但应收为 0：2 条；负责人 财务经理",
		"总览摘要行", // 收起时显示首行摘要
		"2 行", "关闭",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("抽屉默认态缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
	for _, bad := range []string{"总览正文隐藏行", "R4 正文隐藏行"} {
		if strings.Contains(texts, bad) {
			t.Errorf("默认收起节的内容不应展开 %q", bad)
		}
	}

	// 切换折叠：点「总览」展开，正文出现；再点收起，正文消失。
	if err := tt.Click("总览"); err != nil {
		t.Fatalf("click section 总览: %v", err)
	}
	tt.Frame()
	if got := strings.Join(tt.Texts(), "\n"); !strings.Contains(got, "总览正文隐藏行") {
		t.Errorf("展开总览后缺正文\n%s", got)
	}
	if err := tt.Click("总览"); err != nil {
		t.Fatalf("click section 总览 again: %v", err)
	}
	tt.Frame()
	if got := strings.Join(tt.Texts(), "\n"); strings.Contains(got, "总览正文隐藏行") {
		t.Errorf("收起总览后正文仍在\n%s", got)
	}

	// 关闭按钮真实生效。
	if err := tt.Click("关闭"); err != nil {
		t.Fatalf("click 关闭: %v", err)
	}
	tt.Frame()
	closed := strings.Join(tt.Texts(), "\n")
	for _, bad := range []string{"财务对账助手 · 应收底稿", "一分钟看板", "R2 提醒"} {
		if strings.Contains(closed, bad) {
			t.Errorf("关闭后仍显示 %q\n%s", bad, closed)
		}
	}
	if cosFinanceDigestUI().openKey != "" {
		t.Errorf("关闭后 openKey = %q", cosFinanceDigestUI().openKey)
	}

	// 重新打开后 Esc 关闭；再次打开后点击遮罩关闭。
	if err := tt.Click("查看完整底稿"); err != nil {
		t.Fatalf("reopen: %v", err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "一分钟看板") {
		t.Error("Esc 未关闭抽屉")
	}
	if err := tt.Click("查看完整底稿"); err != nil {
		t.Fatalf("reopen 2: %v", err)
	}
	tt.Frame()
	tt.ClickAt(40, 400) // 左侧遮罩（抽屉宽 486 在右侧）
	tt.Frame()
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "一分钟看板") {
		t.Error("点击遮罩未关闭抽屉")
	}
}

func TestCosFinanceDigestR2ButtonRoutesToBoardFiltered(t *testing.T) {
	cosDigestTestReset(t)
	// 看板状态置 fetching=true：cosboardOpenRule 设好 rule 后进入分区，ensure 直接返回，
	// 不发网络请求（只验证现有入口语义：分区=流程看板 + 规则过滤=R2）。
	cosboardSt = &cosboardState{fetching: true}
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}, prefix: "cosm-"}
	d := &cosFinanceDigest{
		Title: "应收底稿", BusinessDay: "2026-12-30",
		Actions: []cosFinanceDigestAction{{Rule: "R2", Title: "已签收但应收为 0", Owner: "财务", Count: cosDigestInt(2)}},
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Height(400).Children(func() {
			(&App{}).cosFinanceDigestCard(c, panel, themeLightForTest(), "cosm-digest-route", d)
		})
	}, 920, 420)
	tt.Frame()
	if err := tt.Click("看 R2 任务"); err != nil {
		t.Fatalf("click 看 R2 任务: %v", err)
	}
	tt.Frame()
	if got := cosboardGetState().rule; got != "R2" {
		t.Fatalf("board rule filter = %q, want R2", got)
	}
	if panel.section != cosSecBoard {
		t.Fatalf("panel.section = %q, want %q", panel.section, cosSecBoard)
	}
}

func TestCosWbMentionDigestRowAndLegacyFallback(t *testing.T) {
	cosDigestTestReset(t)
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}, prefix: "cosm-"}
	d := cosDigestTestFull()
	digestMention := cosMention{
		ID: "M-DIG", Channel: "finance", Sender: "财务对账助手",
		Text: "整篇财务日报原文不应该铺在工作台", CreatedAt: "2026-12-30T09:00:00+08:00", Digest: d,
	}
	cosapprUI().wbSel = "mention-M-DIG"
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(700).Children(func() {
			(&App{}).cosWbMentionRow(c, panel, themeLightForTest(), digestMention)
		})
	}, 1120, 720)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"财务日报 · 应收底稿 · 2026-12-30", "需要你处理 2 项", "看 R2 任务", "查看完整底稿", "知会 · R4"} {
		if !strings.Contains(texts, want) {
			t.Errorf("工作台 digest 提及行缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "整篇财务日报原文") {
		t.Error("工作台 digest 提及行不应铺原文")
	}
	if strings.Contains(texts, "展开全文") {
		t.Error("digest 短卡不应带旧「展开全文」")
	}
	// 工作台列表里的短卡也能打开完整底稿抽屉并关闭。
	if err := tt.Click("查看完整底稿"); err != nil {
		t.Fatalf("click 查看完整底稿 in workbench: %v", err)
	}
	tt.Frame()
	if got := strings.Join(tt.Texts(), "\n"); !strings.Contains(got, "一分钟看板") || !strings.Contains(got, "关闭") {
		t.Fatalf("工作台短卡未打开完整底稿抽屉\n%s", got)
	}
	if err := tt.Click("关闭"); err != nil {
		t.Fatalf("click 关闭 in workbench drawer: %v", err)
	}
	tt.Frame()
	if got := strings.Join(tt.Texts(), "\n"); strings.Contains(got, "一分钟看板") {
		t.Fatalf("工作台抽屉关闭失败\n%s", got)
	}

	// 旧提及（无 digest）保持原样：默认折叠、可展开全文。
	longText := "旧消息正文-" + strings.Repeat("长", 130) + "-尾巴"
	legacy := cosMention{ID: "M-OLD", Channel: "ops", Sender: "张三", Text: longText, CreatedAt: "2026-12-29T09:00:00+08:00"}
	ttOld := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(400).Children(func() {
			(&App{}).cosWbMentionRow(c, panel, themeLightForTest(), legacy)
		})
	}, 1120, 420)
	ttOld.Frame()
	collapsed := strings.Join(ttOld.Texts(), "\n")
	if !strings.Contains(collapsed, "旧消息正文") || !strings.Contains(collapsed, "展开全文") {
		t.Fatalf("旧提及默认态异常\n%s", collapsed)
	}
	if strings.Contains(collapsed, "-尾巴") {
		t.Fatal("旧提及默认应折叠（长文截断）")
	}
	if err := ttOld.Click("展开全文"); err != nil {
		t.Fatalf("click 展开全文: %v", err)
	}
	ttOld.Frame()
	expanded := strings.Join(ttOld.Texts(), "\n")
	if !strings.Contains(expanded, "-尾巴") || !strings.Contains(expanded, "收起") {
		t.Fatalf("旧提及展开全文失败\n%s", expanded)
	}

	// 逐条处理大卡：digest 提及同样只显示短卡（完整底稿按钮可用），不铺原文。
	ttFocus := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(700).Children(func() {
			(&App{}).cosWbFocusMention(c, panel, themeLightForTest(), digestMention)
		})
	}, 1120, 720)
	ttFocus.Frame()
	focusTexts := strings.Join(ttFocus.Texts(), "\n")
	if !strings.Contains(focusTexts, "财务日报 · 应收底稿 · 2026-12-30") || !strings.Contains(focusTexts, "查看完整底稿") {
		t.Fatalf("逐条处理 digest 卡缺内容\n%s", focusTexts)
	}
	if strings.Contains(focusTexts, "整篇财务日报原文") {
		t.Fatal("逐条处理 digest 卡不应铺原文")
	}
}
