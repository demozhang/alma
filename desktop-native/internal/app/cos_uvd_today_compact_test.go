package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// 2027-01-02 创始人截图反馈（无人车右栏「今日运营」）：
// 「这个界面要彻底的修改一下」「设计的太拥挤了 根本没法看清楚全部 也不好操作和发现问题」
// 「特别是右边的应用区 看看 orca 怎么做的 普遍问题都是堆砌的内容太多」。
//
// 前一轮（2027-01-01 12:14 CST）为了把下方可操作区塞进 1008 视口，把 4 个报警 KPI 压成同排单行、
// 汇总压成 11px 2×2 小字，并让报警+汇总钉在顶部——结果满屏 11px、可点面积小、下方操作区靠挤才露头。
// 本轮彻底重做（不是放宽旧门禁，而是按新设计意图重写守卫）：
//   - 全部内容（报警 → 今日概览 → 值班解释 → 今日任务 → 排车/装卸 → 只读查询）收进同一条滚动区，
//     报警不再钉死在顶部；滚动后下方操作卡与只读卡都能完整露出（Orca 右栏：一条滚动、分区、按需展开）；
//   - 报警 4 个分类改成 2×2 大卡（标签完整不截断、可点面积翻倍、点击切换详情能力不变）；
//   - 「今日概览」改成 2×2 大数字卡（20px 数字 + 12px 标签 + 全部真实副注），不再压成 11px 内联小字；
//   - 任务行三层：任务号 + 状态 / 路线 / 车牌 + 计划发车时间（用易读的 2027-01-01 15:00，不再裸露带 T/秒的 ISO 串）；
//   - 排车/操作卡仍排在只读卡之前（UP0-04 只读卡不删除/不折叠/默认展开不变）；
//   - 360px（右栏最小宽）仍 2×2 不溢出、字段齐全。
func cosUVDCompactFixture(t *testing.T) *cosPanel {
	t.Helper()
	oldUnmanned, oldOps := cosUnmannedSt, cosOpsAlertsSt
	t.Cleanup(func() { cosUnmannedSt, cosOpsAlertsSt = oldUnmanned, oldOps })
	cosOpsAlertBannerResetTab()
	t.Cleanup(cosOpsAlertBannerResetTab)
	cosUnmannedSt = &cosUnmannedState{
		tenant: "TEN-UVD-COMPACT",
		tasks: &cosPlatformTasks{
			Day: "2027-01-01", Source: "platform_live", Total: 267,
			Counts: map[string]int{"enroute": 13, "completed": 27, "cancelled": 63, "planned": 163},
			Items: []cosPlatformTask{{
				TaskNo: "DP-270101-045", PlateNo: "鲁B30054T", Origin: "顺丰速运（八大街店）", Dest: "卸车三区",
				PlannedDepartAt: "2027-01-01T15:00:00", Status: "enroute", EffectiveStatus: "enroute",
			}},
		},
		veh: &cosVehicleSummary{Total: 99, LowBattery: 29, Maintenance: 1,
			Counts: map[string]int{"online": 42, "charging": 1, "offline": 56}},
	}
	d := &cosOpsAlerts{Day: "2027-01-01", ReadOnly: true, Source: "platform_live"}
	d.Thresholds.LowBatteryPct = 15
	d.Thresholds.TaskDelayMinutes = 10
	d.Thresholds.UnloadWaitMinutes = 60
	d.LowBattery = []cosOpsLowBattery{
		cosOpsLow("鲁B-I13", "V-I13", 12, true, false),
		cosOpsLow("鲁B-O16", "V-O16", 0, false, false),
	}
	d.Counts.LowBattery, d.Counts.LowBatteryOnline, d.Counts.LowBatteryExecuting = 29, 13, 0
	d.TaskDelay = []cosOpsTaskDelay{cosOpsDelay("DP-270101-099", 20)}
	d.Counts.TaskDelay = 3
	d.PendingUnload = []cosOpsPendingUnload{
		cosOpsUnloadItem(1, "DP-270101-002-3", "鲁B-X60625", 469, "error", false),
		cosOpsUnloadItem(2, "DP-270101-020-3", "鲁B-X65088", 37, "warning", false),
	}
	d.Counts.PendingUnload = 2
	cosOpsAlertsSt = &cosOpsAlertsState{tenant: "TEN-UVD-COMPACT", data: d, at: time.Now()}
	return &cosPanel{client: &cosClient{tenant: "TEN-UVD-COMPACT", tenantName: "无人车运营台账", role: "owner", userID: "USR-UVD"}, prefix: "uvd-", section: cosSecBrief}
}

func cosUVDCompactRender(t *testing.T, panel *cosPanel, w, h int) (*ui.Tester, string) {
	t.Helper()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(float32(w)).Height(float32(h)).Children(func() {
			(&App{}).cosUnmannedBriefContent(c, panel, themeLightForTest())
		})
	}, w+20, h+20)
	tt.Frame()
	return tt, strings.Join(tt.Texts(), "\n")
}

func cosUVDRectAbs(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// cosUVDTwoByTwoKPI 锁定报警 4 个分类是 2×2 大卡：两行两列、第 2 行在第 1 行下方、列对齐、
// 卡片明显变大（高 ≥70、宽 ≥ 半宽阈值），且不超出右栏宽度。
func cosUVDTwoByTwoKPI(t *testing.T, tt *ui.Tester, winW float32, minCardW float32, where string) {
	t.Helper()
	row1 := []string{"执行中低电", "在线空闲低电"}
	row2 := []string{"任务延误", "待卸货"}
	rects := map[string]ui.Rect{}
	for _, label := range append(append([]string{}, row1...), row2...) {
		el, ok := tt.Find(label)
		if !ok {
			t.Fatalf("%s找不到 KPI %q", where, label)
		}
		rects[label] = el
		if el.H < 70 {
			t.Errorf("%sKPI %q 高 %.1f < 70（应 2×2 大卡，不再压成单行小卡）", where, label, el.H)
		}
		if el.W < minCardW {
			t.Errorf("%sKPI %q 宽 %.1f < %.0f（应两列大卡，可点面积够大）", where, label, el.W, minCardW)
		}
		if el.X < -1 || el.X+el.W > winW+1 {
			t.Errorf("%sKPI %q 超出右栏 %.0f：x=%.1f w=%.1f", where, label, winW, el.X, el.W)
		}
	}
	if d := cosUVDRectAbs(rects[row1[0]].Y - rects[row1[1]].Y); d > 1 {
		t.Errorf("%s第一行 KPI 不在同一行（Y=%.1f vs %.1f）", where, rects[row1[0]].Y, rects[row1[1]].Y)
	}
	if d := cosUVDRectAbs(rects[row2[0]].Y - rects[row2[1]].Y); d > 1 {
		t.Errorf("%s第二行 KPI 不在同一行（Y=%.1f vs %.1f）", where, rects[row2[0]].Y, rects[row2[1]].Y)
	}
	if rects[row2[0]].Y < rects[row1[0]].Y+rects[row1[0]].H-1 {
		t.Errorf("%s第二行 KPI（Y=%.1f）应在第一行（底 %.1f）下方", where, rects[row2[0]].Y, rects[row1[0]].Y+rects[row1[0]].H)
	}
	for i := 0; i < 2; i++ {
		if rects[row2[i]].X <= rects[row1[i]].X-0.5 {
			t.Errorf("%s第 %d 列 KPI 横向倒序（X=%.1f vs %.1f）", where, i+1, rects[row2[i]].X, rects[row1[i]].X)
		}
		if d := cosUVDRectAbs(rects[row2[i]].X - rects[row1[i]].X); d > 2 {
			t.Errorf("%s第 %d 列 KPI 未对齐（X=%.1f vs %.1f）", where, i+1, rects[row2[i]].X, rects[row1[i]].X)
		}
	}
	// 「其他低电」次要行跟在 2×2 大卡之后，不再挤进分类大卡里。
	if el, ok := tt.Find("其他低电（离线/充电/无任务）"); !ok {
		t.Errorf("%s找不到其他低电行", where)
	} else if el.Y < rects[row2[0]].Y+rects[row2[0]].H-1 {
		t.Errorf("%s其他低电行（Y=%.1f）应排在 2×2 分类卡下方", where, el.Y)
	}
}

func TestCosUVDTodayRedesignAt509(t *testing.T) {
	panel := cosUVDCompactFixture(t)
	tt, texts := cosUVDCompactRender(t, panel, 509, 1008)
	cosBatch2Want(t, "uvd today redesign", texts, []string{
		"无人车报警", "执行中低电", "在线空闲低电", "任务延误", "待卸货",
		"无", "建议充电", "超 10 分钟未发车", "有超时未确认",
		"今日概览",
		"今日任务", "267", "平台标记已完成 27 · 已取消 63",
		"进行中与待发", "176", "待发车 163 · 在途 13 · 到站 0",
		"车辆", "99", "在线 42 · 充电 1 · 离线 56", "低电车辆", "29", "维保 1 台",
		"统计方式：按平台记录的状态（旧接口没有最新状态）",
		"排车 / 派车 / 换车 / 装卸确认",
		"跨日待卸 / 查单 / 详情（只读）",
	})

	// 1) 报警 4 个分类 = 2×2 大卡（高 ≥70、宽 ≥180），点击切换详情的能力另行验证。
	cosUVDTwoByTwoKPI(t, tt, 509, 180, "509px ")

	// 2) 「今日概览」= 2×2 大数字卡：两行标签、标签列与报警 2×2 对齐、两行间距 ≥60（旧紧凑版是 ≤32 的内联小字）、
	//    数字是 20px 大字号（高度 ≥20），真实副注全部保留且排在数字下方。
	todayLabel := tt.FindAll("今日任务")
	if len(todayLabel) < 1 {
		t.Fatalf("找不到今日概览「今日任务」标签")
	}
	activeLabel := tt.FindAll("进行中与待发")
	if len(activeLabel) < 1 {
		t.Fatalf("找不到今日概览「进行中与待发」标签")
	}
	vehLabel, ok := tt.Find("车辆")
	if !ok {
		t.Fatalf("找不到今日概览「车辆」标签")
	}
	lowLabel, ok := tt.Find("低电车辆")
	if !ok {
		t.Fatalf("找不到今日概览「低电车辆」标签")
	}
	if d := cosUVDRectAbs(todayLabel[0].Y - activeLabel[0].Y); d > 1 {
		t.Errorf("今日概览第一行标签不在同一行（Y=%.1f vs %.1f）", todayLabel[0].Y, activeLabel[0].Y)
	}
	if d := cosUVDRectAbs(vehLabel.Y - lowLabel.Y); d > 1 {
		t.Errorf("今日概览第二行标签不在同一行（Y=%.1f vs %.1f）", vehLabel.Y, lowLabel.Y)
	}
	if span := vehLabel.Y - todayLabel[0].Y; span < 60 {
		t.Errorf("今日概览两行标签跨度 %.1f < 60（应 2×2 大数字卡，不再压成 11px 内联小字）", span)
	}
	// 概览自身两列两行对齐：第二行沿用第一行两列的 X，左右两列各占约一半宽度且不溢出右栏。
	if d := cosUVDRectAbs(todayLabel[0].X - vehLabel.X); d > 2 {
		t.Errorf("概览第一列两行未对齐（X=%.1f vs %.1f）", todayLabel[0].X, vehLabel.X)
	}
	if d := cosUVDRectAbs(activeLabel[0].X - lowLabel.X); d > 2 {
		t.Errorf("概览第二列两行未对齐（X=%.1f vs %.1f）", activeLabel[0].X, lowLabel.X)
	}
	if activeLabel[0].X <= todayLabel[0].X {
		t.Errorf("概览第二列应在第一列右侧（X=%.1f vs %.1f）", activeLabel[0].X, todayLabel[0].X)
	}
	if activeLabel[0].X+activeLabel[0].W > 509+1 {
		t.Errorf("概览第二列溢出右栏（右缘 %.1f）", activeLabel[0].X+activeLabel[0].W)
	}
	if todayLabel[0].W < 180 || activeLabel[0].W < 180 {
		t.Errorf("概览大卡内容宽不足（左 %.1f / 右 %.1f，应两列大卡）", todayLabel[0].W, activeLabel[0].W)
	}
	val, ok := tt.Find("267")
	if !ok {
		t.Fatalf("找不到今日任务大数字 267")
	}
	if val.H < 20 {
		t.Errorf("今日任务数字高度 %.1f < 20（应 20px 大数字）", val.H)
	}
	if val.Y <= todayLabel[0].Y {
		t.Errorf("今日任务数字（Y=%.1f）应在标签（Y=%.1f）下方", val.Y, todayLabel[0].Y)
	}
	if sub, ok := tt.Find("平台标记已完成 27 · 已取消 63"); !ok {
		t.Errorf("找不到今日任务真实副注")
	} else if sub.Y <= val.Y {
		t.Errorf("真实副注（Y=%.1f）应在数字（Y=%.1f）下方", sub.Y, val.Y)
	}
	for _, want := range []string{"平台标记已完成 27 · 已取消 63", "待发车 163 · 在途 13 · 到站 0", "在线 42 · 充电 1 · 离线 56", "维保 1 台"} {
		if !strings.Contains(texts, want) {
			t.Errorf("今日概览丢了真实副注 %q", want)
		}
	}
	if oh, ok := tt.Find("今日概览"); !ok {
		t.Errorf("找不到「今日概览」段标题")
	} else if oh.Y >= todayLabel[0].Y {
		t.Errorf("「今日概览」段标题（Y=%.1f）应在卡片上方（Y=%.1f）", oh.Y, todayLabel[0].Y)
	}

	// 3) 任务行三层 & 时间可读（用加高视口看完整行，避免被 1008 视口裁掉）。
	tall, tallTexts := cosUVDCompactRender(t, panel, 509, 1500)
	no, ok := tall.Find("DP-270101-045")
	if !ok {
		t.Fatalf("找不到任务号 DP-270101-045")
	}
	route, ok := tall.Find("顺丰速运（八大街店） → 卸车三区")
	if !ok {
		t.Fatalf("找不到任务路线行")
	}
	meta, ok := tall.Find("车牌 鲁B30054T · 计划发车 2027-01-01 15:00")
	if !ok {
		t.Fatalf("找不到车牌 + 计划发车时间行")
	}
	if !(no.Y < route.Y && route.Y < meta.Y) {
		t.Errorf("任务行应三层从上到下：任务号 y=%.1f → 路线 y=%.1f → 车牌/时间 y=%.1f", no.Y, route.Y, meta.Y)
	}
	if no.H < 15 {
		t.Errorf("任务号行高 %.1f < 15（应正文 13px，不再用 11px）", no.H)
	}
	if meta.H < 14 {
		t.Errorf("车牌/时间行高 %.1f < 14（应 12px 元信息）", meta.H)
	}
	for _, bad := range []string{"2027-01-01T15:00:00"} {
		if strings.Contains(texts, bad) || strings.Contains(tallTexts, bad) {
			t.Errorf("任务行不应再裸露带 T/秒的原始 ISO 时间 %q", bad)
		}
	}

	// 4) 单一滚动流：报警 → 今日概览 → 今日任务 → 排车/装卸 → 只读查询同序，报警不再钉死在顶部；
	//    滚动能把下方操作卡和只读卡完整带进视口（Orca 右栏的一条滚动、分区呈现）。
	flow, _ := cosUVDCompactRender(t, panel, 509, 1008)
	alertBefore, ok := flow.Find("无人车报警")
	if !ok {
		t.Fatalf("找不到报警卡标题")
	}
	overviewBefore, _ := flow.Find("今日概览")
	opsBefore, ok := flow.Find("排车 / 派车 / 换车 / 装卸确认")
	if !ok {
		t.Fatalf("找不到下方排车/派车/换车/装卸确认区")
	}
	roBefore, ok := flow.Find("跨日待卸 / 查单 / 详情（只读）")
	if !ok {
		t.Fatalf("找不到 UP0-04 只读卡（重设计不得隐藏/删除只读卡）")
	}
	if !(alertBefore.Y < overviewBefore.Y && overviewBefore.Y < opsBefore.Y && opsBefore.Y < roBefore.Y) {
		t.Errorf("各段应从上到下同序：报警 y=%.1f / 概览 y=%.1f / 排车 y=%.1f / 只读 y=%.1f",
			alertBefore.Y, overviewBefore.Y, opsBefore.Y, roBefore.Y)
	}
	flow.Scroll(254, 600, 0, 300)
	flow.Frame()
	alertAfter, ok := flow.Find("无人车报警")
	if !ok {
		t.Errorf("滚动后找不到报警卡（应随内容滚动）")
	} else if alertAfter.Y >= alertBefore.Y-1 {
		t.Errorf("报警卡滚动后未上移（y=%.1f → %.1f）：报警仍钉死在顶部", alertBefore.Y, alertAfter.Y)
	}
	overviewAfter, ok := flow.Find("今日概览")
	if !ok {
		t.Errorf("滚动后找不到今日概览")
	} else if diff := overviewBefore.Y - overviewAfter.Y; diff < 280 || diff > 320 {
		t.Errorf("今日概览随滚动移动 %.1f（应约 300）：未与报警同处一条滚动流", diff)
	}
	opsAfter, ok := flow.Find("排车 / 派车 / 换车 / 装卸确认")
	if !ok {
		t.Errorf("滚动后找不到排车卡")
	} else if opsAfter.Y >= opsBefore.Y-1 {
		t.Errorf("排车卡未随滚动上移（y=%.1f → %.1f）", opsBefore.Y, opsAfter.Y)
	}
	flow.Scroll(254, 600, 0, 1200)
	flow.Frame()
	if opsBottom, ok := flow.Find("排车 / 派车 / 换车 / 装卸确认"); !ok {
		t.Errorf("滚到底后找不到排车卡")
	} else if opsBottom.Y+16 > 1008 {
		t.Errorf("滚到底后排车卡仍被挤出视口（y=%.1f）", opsBottom.Y)
	}
	if roBottom, ok := flow.Find("跨日待卸 / 查单 / 详情（只读）"); !ok {
		t.Errorf("滚到底后找不到只读卡")
	} else if roBottom.Y+16 > 1008 {
		t.Errorf("滚到底后只读卡仍被挤出视口（y=%.1f）", roBottom.Y)
	}

	// 5) 交互仍可用：点「任务延误」切到该类详情（2×2 大卡仍可点）。
	clickT, _ := cosUVDCompactRender(t, panel, 509, 1008)
	if err := clickT.Click("任务延误"); err != nil {
		t.Fatalf("点击任务延误失败：%v", err)
	}
	clickT.Frame()
	got := strings.Join(clickT.Texts(), "\n")
	if cosOpsAlertBannerTab != cosOpsAlertTabDelay {
		t.Errorf("点击任务延误后当前 tab=%q，应为 %q", cosOpsAlertBannerTab, cosOpsAlertTabDelay)
	}
	if !strings.Contains(got, "任务延误（") || !strings.Contains(got, "DP-270101-099") {
		t.Errorf("任务延误详情未展开：\n%s", got)
	}
}

// 窄到 360px（无人车右栏最小宽）也不应横向溢出或丢字段：2×2 大卡保持两列两行、文字不溢出右栏。
func TestCosUVDTodayRedesignAt360(t *testing.T) {
	panel := cosUVDCompactFixture(t)
	tt, texts := cosUVDCompactRender(t, panel, 360, 1600)
	for _, want := range []string{
		"无人车报警", "执行中低电", "在线空闲低电", "任务延误", "待卸货",
		"今日概览", "今日任务", "进行中与待发", "车辆", "低电车辆",
		"平台标记已完成 27 · 已取消 63", "待发车 163 · 在途 13 · 到站 0", "在线 42 · 充电 1 · 离线 56", "维保 1 台",
		"统计方式：按平台记录的状态（旧接口没有最新状态）",
		"DP-270101-045", "车牌 鲁B30054T · 计划发车 2027-01-01 15:00",
		"排车 / 派车 / 换车 / 装卸确认", "跨日待卸 / 查单 / 详情（只读）",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("360px 窄栏缺 %q", want)
		}
	}
	cosUVDTwoByTwoKPI(t, tt, 360, 140, "360px ")

	// 360px 窄栏「今日概览」也保持 2×2 大数字卡（两行标签），不溢出右栏。
	labels := [][2]string{{"今日任务", "进行中与待发"}, {"车辆", "低电车辆"}}
	var row1Y float32
	for rowIdx, pair := range labels {
		a := tt.FindAll(pair[0])
		if len(a) == 0 {
			t.Fatalf("360px 找不到静态汇总 %q", pair[0])
		}
		b, ok := tt.Find(pair[1])
		if !ok {
			t.Fatalf("360px 找不到静态汇总 %q", pair[1])
		}
		ra, rb := a[0], b
		if d := cosUVDRectAbs(ra.Y - rb.Y); d > 1 {
			t.Errorf("360px 今日概览第 %d 行标签不在同一行（Y=%.1f vs %.1f）", rowIdx+1, ra.Y, rb.Y)
		}
		if ra.X+ra.W > 360+1 || rb.X+rb.W > 360+1 {
			t.Errorf("360px 今日概览第 %d 行标签溢出右栏（右缘 %.1f / %.1f）", rowIdx+1, ra.X+ra.W, rb.X+rb.W)
		}
		if rowIdx == 0 {
			row1Y = ra.Y
		} else if span := ra.Y - row1Y; span < 60 {
			t.Errorf("360px 今日概览两行标签跨度 %.1f < 60（应 2×2 大数字卡）", span)
		}
	}
	if over := cosUXOverflowTexts(tt, 360); len(over) > 0 {
		t.Errorf("360px 窄栏文字横向溢出：%v", over)
	}

	// 360×900 真实视口里也能滚到排车/只读卡（内容可滚动，不靠压缩字号硬塞）。
	small, _ := cosUVDCompactRender(t, panel, 360, 900)
	opsBefore, ok := small.Find("排车 / 派车 / 换车 / 装卸确认")
	if !ok {
		t.Fatalf("360px 找不到排车卡")
	}
	small.Scroll(180, 450, 0, 1200)
	small.Frame()
	opsAfter, ok := small.Find("排车 / 派车 / 换车 / 装卸确认")
	if !ok {
		t.Errorf("360px 滚动后找不到排车卡")
	} else if opsAfter.Y+16 > 900 {
		t.Errorf("360px 滚到底后排车卡仍被挤出视口（y=%.1f）", opsAfter.Y)
	} else if opsAfter.Y >= opsBefore.Y-1 {
		t.Errorf("360px 排车卡未随滚动上移（y=%.1f → %.1f）", opsBefore.Y, opsAfter.Y)
	}
	if roAfter, ok := small.Find("跨日待卸 / 查单 / 详情（只读）"); !ok {
		t.Errorf("360px 滚动后找不到只读卡")
	} else if roAfter.Y+16 > 900 {
		t.Errorf("360px 滚到底后只读卡仍被挤出视口（y=%.1f）", roAfter.Y)
	}
}
