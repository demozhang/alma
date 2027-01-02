package app

import (
	"strings"
	"testing"
)

// 真实生产样例（节选，2027-01-01 运营观察）：模型按章节 + **标签** + 编号条目 + 依据/影响输出。
const cosPatrolSamplePlanMD = `## 今日运营观察（2027-01-01）

**当日单量结构**：全天 275 单，其中待发车 146 单、在途 2 单、已完成 51 单、已取消 76 单（取消占比 27.6%）。

**需要留意的三处异常**
1. **待发车积压与在途量严重不匹配**：146 单待发车，在途只有 2 单。抽查的若干待发车单都还没有派发、发车时间记录，其中一单计划 13:30 发车、一单计划 15:00 发车。
2. **两个运力数据来源互相矛盾**：一份运力快照显示可派池登记 46 台，但可用 0 台、全部处于休眠；平台实时数据是车辆总数 100 台，其中在线 47 台、离线 53 台。
3. **对账数据不一致**：平台侧已完成 53 单、金额 992.15 元；系统侧只有 37 单、712.00 元。相差 280.15 元。

**在办与待批**：在办的活 3 件（含 1 件异常挂起、1 件财务处理中）；派车和跑单侧 0 件待办。待批 4 件：2 件是财务侧的平台对账日对齐与补录缺失，2 件是卸车申请。

---

## 下一步建议（3 条）

**1. 先核对运力数据，再派发待发车的 146 单**
依据：运力快照显示可派池可用 0 台、在跑 0 台；平台实时显示在线 47 台、有未结束趟次的车 56 台，两份数据差 58 台。
影响：如果按快照数据排车，会得出“无车可派”的判断；实际在线车辆有 47 台。

**2. 优先处理 16 张“平台有、系统无”的单，把差额 280.15 元追平**
依据：平台 53 单 / 992.15 元 vs 系统 37 单 / 712.00 元，差额 280.15 元全部来自 16 张单侧缺失。
影响：如果不补，今天的对账结果会一直相差 280.15 元，并沿用到后续日期的账期。

**3. 处理今天到期的 4 件待批**
依据：4 件待批全部在今天内到期，含 2 件卸车申请。
影响：卸车申请过期会影响对应趟次的完成状态确认。

**补充说明**：单均价、成本类口径（采购价、结算价、应付、毛利）不在你的查询范围内，上述数字只涉及收入侧与单量。
`

func cosPatrolTestFindBlock(blocks []cosPatrolSummaryBlock, kind, label string) *cosPatrolSummaryBlock {
	for i := range blocks {
		if blocks[i].Kind == kind && (label == "" || blocks[i].Label == label) {
			return &blocks[i]
		}
	}
	return nil
}

// ① 解析：章节 / 事实 / 异常条目 / 待批事实 / 建议条目（依据+影响）/ 补充说明。
func TestCosPatrolSummaryParseStructuredReport(t *testing.T) {
	blocks := cosPatrolSummaryParse(cosPatrolSamplePlanMD)
	if got := cosPatrolTestFindBlock(blocks, "section", "今日运营观察（2027-01-01）"); got == nil {
		t.Fatalf("缺章节「今日运营观察」：%+v", blocks)
	}
	fact := cosPatrolTestFindBlock(blocks, "kv", "当日单量结构")
	if fact == nil {
		t.Fatalf("缺事实「当日单量结构」：%+v", blocks)
	}
	if chips := cosPatrolFactChips(fact.Text); len(chips) != 6 {
		t.Errorf("单量结构应拆 6 个指标胶囊，got %v", chips)
	}
	if got := cosPatrolTestFindBlock(blocks, "section", "需要留意的三处异常"); got == nil {
		t.Fatalf("缺章节「需要留意的三处异常」")
	}
	var alertItems *cosPatrolSummaryBlock
	for i := range blocks {
		if blocks[i].Kind == "items" && len(blocks[i].Items) == 3 && blocks[i].Items[0].Title == "待发车积压与在途量严重不匹配" {
			alertItems = &blocks[i]
		}
	}
	if alertItems == nil {
		t.Fatalf("缺三处异常条目（标题应拆粗体）：%+v", blocks)
	}
	if alertItems.Items[2].Index != 3 || alertItems.Items[2].Title != "对账数据不一致" {
		t.Errorf("第三条异常解析错误：%+v", alertItems.Items[2])
	}
	if got := cosPatrolTestFindBlock(blocks, "kv", "在办与待批"); got == nil || !strings.Contains(got.Text, "在办的活 3 件") {
		t.Errorf("缺「在办与待批」事实：%+v", got)
	}
	if got := cosPatrolTestFindBlock(blocks, "section", "下一步建议（3 条）"); got == nil {
		t.Fatalf("缺章节「下一步建议（3 条）」")
	}
	var sugItems *cosPatrolSummaryBlock
	for i := range blocks {
		if blocks[i].Kind == "items" && len(blocks[i].Items) == 3 && strings.HasPrefix(blocks[i].Items[0].Title, "先核对运力数据") {
			sugItems = &blocks[i]
		}
	}
	if sugItems == nil {
		t.Fatalf("缺 3 条下一步建议：%+v", blocks)
	}
	parts := sugItems.Items[0].Parts
	if len(parts) != 2 || parts[0].Label != "依据" || parts[1].Label != "影响" {
		t.Errorf("建议条目应拆依据/影响子行：%+v", parts)
	}
	if got := cosPatrolTestFindBlock(blocks, "kv", "补充说明"); got == nil {
		t.Errorf("缺「补充说明」事实：%+v", blocks)
	}
}

// ② 事实句拆胶囊：全是「标签 + 数字」才拆；夹带描述就整句回退，不丢信息。
func TestCosPatrolFactChips(t *testing.T) {
	chips := cosPatrolFactChips("全天 275 单，其中待发车 146 单、在途 2 单、已完成 51 单、已取消 76 单（取消占比 27.6%）。")
	want := []string{"全天 275 单", "待发车 146 单", "在途 2 单", "已完成 51 单", "已取消 76 单", "取消占比 27.6%"}
	if strings.Join(chips, "|") != strings.Join(want, "|") {
		t.Errorf("chips = %v, want %v", chips, want)
	}
	if got := cosPatrolFactChips("在办的活 3 件（含 1 件异常挂起、1 件财务处理中）；待批 4 件：2 件是财务侧的平台对账日对齐与补录缺失。"); got != nil {
		t.Errorf("夹带描述的事实句应回退原文显示，got chips=%v", got)
	}
}

// ③ 渲染：报告变成章节条 + 指标胶囊 + 条目卡（依据/影响子行），无 Markdown 标记残留。
func TestCosPatrolSummaryRenderedAsCardsAndChips(t *testing.T) {
	plan := cosProactivePlan{
		ID: "PLA-REPORT", Status: "ok", Trigger: "manual",
		CreatedAt: "2027-01-01T12:45:00+08:00", DurationMs: cosPatrolPtr64(21500), EvidenceCount: 12,
		Text: cosPatrolSamplePlanMD,
	}
	texts, tt := cosPatrolTestRender(t, "owner", &cosPatrolState{
		tenant: "TEN-UVD", loaded: true, plans: []cosProactivePlan{plan},
	})
	for _, want := range []string{
		"今日运营观察（2027-01-01）", "当日单量结构",
		"全天 275 单", "待发车 146 单", "在途 2 单", "已完成 51 单", "已取消 76 单", "取消占比 27.6%",
		"需要留意的三处异常", "待发车积压与在途量严重不匹配", "两个运力数据来源互相矛盾", "对账数据不一致",
		"在办与待批", "下一步建议（3 条）", "依据", "影响",
		"先核对运力数据，再派发待发车的 146 单", "优先处理 16 张“平台有、系统无”的单，把差额 280.15 元追平",
		"补充说明",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("结构化摘要缺 %q\n%s", want, texts)
		}
	}
	for _, hidden := range []string{"**", "##", "---", "PLA-REPORT"} {
		if strings.Contains(texts, hidden) {
			t.Errorf("主视图不应出现 %q\n%s", hidden, texts)
		}
	}

	// 长条目默认折叠：有「展开」按钮；点开后写入展开态并变「收起」，再点恢复。
	if _, ok := tt.Find("展开"); !ok {
		t.Fatalf("长条目应有「展开」按钮\n%s", texts)
	}
	if err := tt.Click("展开"); err != nil {
		t.Fatalf("click 展开: %v", err)
	}
	tt.Frame()
	expanded := strings.Join(tt.Texts(), "\n")
	if _, ok := tt.Find("收起"); !ok {
		t.Errorf("展开后应出现「收起」按钮\n%s", expanded)
	}
	st := cosPatrolSt
	if st == nil || len(st.planOpen) == 0 {
		t.Errorf("展开后应记录 planOpen，got %+v", st)
	}
	if err := tt.Click("收起"); err != nil {
		t.Fatalf("click 收起: %v", err)
	}
	tt.Frame()
	if len(st.planOpen) != 0 {
		t.Errorf("收起后 planOpen 应清空，got %+v", st.planOpen)
	}
}

// ④ Markdown 表格解析为表格块；普通段落仍按原文显示。
func TestCosPatrolSummaryTableAndPlainParagraph(t *testing.T) {
	md := "先看今天的盘面。\n\n| 状态 | 单数 |\n| --- | --- |\n| 待发车 | 146 |\n| 在途 | 2 |"
	blocks := cosPatrolSummaryParse(md)
	if len(blocks) != 2 || blocks[0].Kind != "text" {
		t.Fatalf("blocks = %+v", blocks)
	}
	tb := blocks[1]
	if tb.Kind != "table" || len(tb.Header) != 2 || len(tb.Rows) != 2 {
		t.Fatalf("表格块解析错误：%+v", tb)
	}
	if tb.Header[0] != "状态" || tb.Rows[0][1] != "146" {
		t.Errorf("表格单元格错误：%+v", tb)
	}
	texts, _ := cosPatrolTestRender(t, "owner", &cosPatrolState{
		tenant: "TEN-UVD", loaded: true,
		plans: []cosProactivePlan{{ID: "PLA-T", Status: "ok", Text: md}},
	})
	for _, want := range []string{"先看今天的盘面。", "状态", "单数", "待发车", "146", "在途", "2"} {
		if !strings.Contains(texts, want) {
			t.Errorf("表格/段落渲染缺 %q\n%s", want, texts)
		}
	}
}

// ⑤ 巡检三步图示替代整段说明文字；viewer 只读提示紧凑显示。
func TestCosPatrolBoundaryStripReplacesProse(t *testing.T) {
	texts, _ := cosPatrolTestRender(t, "owner", &cosPatrolState{tenant: "TEN-UVD", loaded: true})
	for _, want := range []string{
		"规则巡检 · 只读不写平台", "待确认草稿 · 不自动批准", "AI 摘要 · 点击才调用",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("三步图示缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "问题只生成本地待确认草稿，不自动批准") {
		t.Errorf("整段说明文字应被图示替代\n%s", texts)
	}
	viewer, _ := cosPatrolTestRender(t, "viewer", &cosPatrolState{tenant: "TEN-UVD", loaded: true})
	if !strings.Contains(viewer, "当前角色只读") {
		t.Errorf("viewer 应有只读胶囊\n%s", viewer)
	}
	if strings.Contains(viewer, "可查看巡检结果与 AI 摘要") {
		t.Errorf("viewer 说明应已精简\n%s", viewer)
	}
}
