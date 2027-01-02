package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func cosOpsTestData(day string) *cosOpsAlerts {
	d := &cosOpsAlerts{Day: day, ReadOnly: true, Source: "platform"}
	d.Thresholds.LowBatteryPct = 15
	d.Thresholds.TaskDelayMinutes = 10
	d.Thresholds.UnloadWaitMinutes = 60
	return d
}

func cosOpsLow(plate, code string, battery float64, online, executing bool, tasks ...string) cosOpsLowBattery {
	mode := "离线/无任务"
	status := "离线"
	if online {
		status = "在线"
	}
	if executing {
		mode = "执行任务"
	}
	return cosOpsLowBattery{
		Kind: "low_battery", PlateNo: plate, VehicleCode: code, BatteryPercent: battery,
		Status: status, Online: online, Executing: executing,
		PendingTaskCount: len(tasks), TaskNos: tasks,
		Text: fmt.Sprintf("%s 电量 %.0f%%（%s）", plate, battery, mode),
	}
}

func cosOpsDelay(no string, late int) cosOpsTaskDelay {
	return cosOpsTaskDelay{
		Kind: "task_delay", TaskNo: no, PlateNo: "鲁B-D1", PlannedDepartAt: "2026-12-29T11:00:00",
		Origin: "甲", Dest: "乙", LateMinutes: late,
		Text: fmt.Sprintf("%s 已过计划发车 %d 分钟仍未发车", no, late),
	}
}

func cosOpsUnloadItem(id float64, no, plate string, wait float64, severity string, proxy bool) cosOpsPendingUnload {
	return cosOpsPendingUnload{
		Kind: "pending_unload", TaskID: id, TaskNo: no, ConfirmTaskID: id, ConfirmTaskNo: no,
		PlateNo: plate, Status: "arrived", Origin: "A", Dest: "B",
		WaitingMinutes: fptr(wait), Severity: severity, Proxy: proxy,
		Text: fmt.Sprintf("车辆 %s 任务 %s 已到站待卸（A → B），已等待 %.0f 分钟", plate, no, wait),
	}
}

func cosOpsBannerRender(t *testing.T, role string, d *cosOpsAlerts, width, height int) (*ui.Tester, *cosPanel, string) {
	t.Helper()
	cosOpsAlertBannerResetTab()
	t.Cleanup(cosOpsAlertBannerResetTab)
	oldSt := cosOpsAlertsSt
	cosOpsAlertsSt = &cosOpsAlertsState{tenant: "TEN-UV", data: d, at: time.Now()}
	t.Cleanup(func() { cosOpsAlertsSt = oldSt })
	a := New()
	s := &cosPanel{client: &cosClient{tenant: "TEN-UV", tenantName: "无人车运营台账", role: role, userID: "USR-ALERT"}}
	tt := ui.NewTester(func(c *ui.Context) {
		a.cosOpsAlertsBanner(c, s, a.palette(c))
	}, width, height)
	tt.SetScale(2)
	tt.Frame()
	return tt, s, strings.Join(tt.Texts(), "\n")
}

func cosOpsPageRender(t *testing.T, role string, d *cosOpsAlerts, width, height int) (*ui.Tester, string) {
	t.Helper()
	cosOpsAlertBannerResetTab()
	oldExpanded := cosOpsLowBattExpanded
	cosOpsLowBattExpanded = false
	t.Cleanup(func() {
		cosOpsLowBattExpanded = oldExpanded
		cosOpsAlertBannerResetTab()
	})
	oldSt := cosOpsAlertsSt
	cosOpsAlertsSt = &cosOpsAlertsState{tenant: "TEN-UV", data: d, at: time.Now()}
	t.Cleanup(func() { cosOpsAlertsSt = oldSt })
	panel := &cosPanel{client: &cosClient{role: role, tenant: "TEN-UV", tenantName: "无人车运营台账"}}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(float32(width)).Height(float32(height)).Children(func() {
			a.cosOpsAlertsContent(c, panel, themeLightForTest())
		})
	}, width+20, height+20)
	tt.Frame()
	return tt, strings.Join(tt.Texts(), "\n")
}

// ① 默认优先级（含待卸货 error/warning 两档）+ KPI 点击切换 + 各分类详情只显示当前分类。
func TestCosOpsAlertBannerDefaultPriorityAndSwitch(t *testing.T) {
	exec := []cosOpsLowBattery{cosOpsLow("鲁B-E1", "V-E1", 10, true, true, "T-E1", "T-E2")}
	idle := []cosOpsLowBattery{cosOpsLow("鲁B-I1", "V-I1", 14, true, false)}
	other := []cosOpsLowBattery{cosOpsLow("鲁B-O1", "V-O1", 0, false, false)}
	delay := []cosOpsTaskDelay{cosOpsDelay("T-D1", 30)}
	unloadWarn := []cosOpsPendingUnload{cosOpsUnloadItem(501, "T-U1", "鲁B-U1", 45, "warning", true)}
	unloadErr := []cosOpsPendingUnload{cosOpsUnloadItem(502, "T-U2", "鲁B-U2", 80, "error", false)}

	// 纯函数：优先级 执行中 > 待卸货(error) > 任务延误 > 在线空闲 > 待卸货(warning) > 其他。
	for _, tc := range []struct {
		name string
		d    *cosOpsAlerts
		want string
	}{
		{"执行中最高", &cosOpsAlerts{LowBattery: exec, TaskDelay: delay, PendingUnload: unloadErr}, cosOpsAlertTabExecuting},
		{"待卸货error高于延误", &cosOpsAlerts{LowBattery: idle, TaskDelay: delay, PendingUnload: unloadErr}, cosOpsAlertTabUnload},
		{"延误高于在线空闲/待卸货warning", &cosOpsAlerts{LowBattery: idle, TaskDelay: delay, PendingUnload: unloadWarn}, cosOpsAlertTabDelay},
		{"在线空闲高于待卸货warning/其他", &cosOpsAlerts{LowBattery: append(append([]cosOpsLowBattery{}, idle...), other...), PendingUnload: unloadWarn}, cosOpsAlertTabOnlineIdle},
		{"待卸货warning高于其他", &cosOpsAlerts{LowBattery: other, PendingUnload: unloadWarn}, cosOpsAlertTabUnload},
		{"仅其他低电", &cosOpsAlerts{LowBattery: other}, cosOpsAlertTabOther},
		{"全无", &cosOpsAlerts{}, ""},
	} {
		if got := cosOpsAlertDefaultTab(tc.d); got != tc.want {
			t.Errorf("%s: default tab = %q, want %q", tc.name, got, tc.want)
		}
	}

	d := cosOpsTestData("2026-12-29")
	d.LowBattery = append(append(append([]cosOpsLowBattery{}, exec...), idle...), other...)
	d.TaskDelay = []cosOpsTaskDelay{cosOpsDelay("T-D1", 30), cosOpsDelay("T-D2", 90)}
	d.PendingUnload = unloadWarn
	d.Counts.LowBattery, d.Counts.LowBatteryOnline, d.Counts.LowBatteryExecuting = 3, 2, 1
	d.Counts.TaskDelay, d.Counts.PendingUnload, d.Counts.Total = 2, 1, 5

	ex, oi, delayN, unloadN, otherN := cosOpsAlertCategoryCounts(d)
	if ex != 1 || oi != 1 || delayN != 2 || unloadN != 1 || otherN != 1 {
		t.Fatalf("分类数量不符：exec=%d idle=%d delay=%d unload=%d other=%d", ex, oi, delayN, unloadN, otherN)
	}
	tt, _, texts := cosOpsBannerRender(t, "ops", d, 480, 1500)
	for _, want := range []string{
		"无人车报警", "有紧急项 · 需立即处理",
		"截至 2026-12-29 · 车辆平台数据 · 低电共 3 台",
		"执行中低电", "在线空闲低电", "任务延误", "待卸货", "其他低电（离线/充电/无任务）",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("横幅缺 %q\n%s", want, texts)
		}
	}
	// 默认只展开执行中低电详情，其他分类明细不出现。
	for _, want := range []string{"执行中低电（1 台）", "鲁B-E1 电量 10%（执行任务）", "在办任务：T-E1、T-E2", "交看板"} {
		if !strings.Contains(texts, want) {
			t.Errorf("默认执行中详情缺 %q\n%s", want, texts)
		}
	}
	for _, hidden := range []string{"T-D1", "任务 T-U1", "鲁B-I1 电量 14%", "鲁B-O1 电量 0%"} {
		if strings.Contains(texts, hidden) {
			t.Errorf("默认详情不应出现其他分类 %q\n%s", hidden, texts)
		}
	}

	clickFrame := func(label string) string {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
		tt.Frame()
		return strings.Join(tt.Texts(), "\n")
	}

	// 切到任务延误：按延误分钟降序，只显示延误卡。
	delayTexts := clickFrame("任务延误")
	if cosOpsAlertBannerTab != cosOpsAlertTabDelay {
		t.Fatalf("点击任务延误后 tab = %q", cosOpsAlertBannerTab)
	}
	if strings.Index(delayTexts, "T-D2") < 0 || strings.Index(delayTexts, "T-D1") < 0 || strings.Index(delayTexts, "T-D2") > strings.Index(delayTexts, "T-D1") {
		t.Errorf("任务延误应按分钟降序（T-D2 在 T-D1 前）\n%s", delayTexts)
	}
	if strings.Contains(delayTexts, "鲁B-E1 电量 10%（执行任务）") {
		t.Errorf("切到任务延误后不应再显示执行中低电明细\n%s", delayTexts)
	}

	// 切到待卸货：卡片字段 + 代点标记 + 确认已卸货按钮。
	unloadTexts := clickFrame("待卸货")
	if cosOpsAlertBannerTab != cosOpsAlertTabUnload {
		t.Fatalf("点击待卸货后 tab = %q", cosOpsAlertBannerTab)
	}
	for _, want := range []string{"待卸货（1 条 · 等待超 60 分钟标红）", "任务 T-U1", "车牌 鲁B-U1", "路线 A → B", "已等待 45 分钟", "代点", "确认已卸货"} {
		if !strings.Contains(unloadTexts, want) {
			t.Errorf("待卸货详情缺 %q\n%s", want, unloadTexts)
		}
	}

	// 切到在线空闲低电：只显示在线空闲车。
	idleTexts := clickFrame("在线空闲低电")
	if !strings.Contains(idleTexts, "在线空闲低电（1 台）") || !strings.Contains(idleTexts, "鲁B-I1 电量 14%（离线/无任务）") {
		t.Errorf("在线空闲详情不符：\n%s", idleTexts)
	}
	if strings.Contains(idleTexts, "鲁B-O1 电量 0%") {
		t.Errorf("在线空闲详情不应出现其他低电\n%s", idleTexts)
	}

	// 切到其他低电：只显示离线/充电/无任务车。
	otherTexts := clickFrame("其他低电")
	if !strings.Contains(otherTexts, "其他低电（离线/充电/无任务，1 台）") || !strings.Contains(otherTexts, "鲁B-O1 电量 0%（离线/无任务）") {
		t.Errorf("其他低电详情不符：\n%s", otherTexts)
	}
	if strings.Contains(otherTexts, "鲁B-I1 电量 14%") {
		t.Errorf("其他低电详情不应出现在线空闲车\n%s", otherTexts)
	}

	// 再切回执行中。
	execTexts := clickFrame("执行中低电")
	if !strings.Contains(execTexts, "执行中低电（1 台）") || !strings.Contains(execTexts, "鲁B-E1 电量 10%（执行任务）") {
		t.Errorf("切回执行中详情失败：\n%s", execTexts)
	}
}

// ①-b KPI 卡必须是竖向三层（标签 → 数字 → 提示），不能因 ButtonBase 横向排布而重叠。
func TestCosOpsAlertBannerKPICardStacksVertically(t *testing.T) {
	d := cosOpsTestData("2026-12-29")
	d.LowBattery = []cosOpsLowBattery{cosOpsLow("鲁B-E1", "V-E1", 10, true, true, "T-E1")}
	tt, _, _ := cosOpsBannerRender(t, "ops", d, 480, 1500)
	label, ok := tt.Find("执行中低电")
	if !ok {
		t.Fatalf("找不到 KPI 标签「执行中低电」：%q", tt.Texts())
	}
	hint, ok := tt.Find("最需优先处理")
	if !ok {
		t.Fatalf("找不到 KPI 提示「最需优先处理」：%q", tt.Texts())
	}
	if hint.Y <= label.Y+label.H/2 {
		t.Fatalf("KPI 提示应排在标签下方（竖排），实际 label=%+v hint=%+v", label, hint)
	}
	if hint.X < label.X-1 || hint.X > label.X+label.W {
		t.Fatalf("KPI 提示与标签应在同一张卡内左对齐，实际 label=%+v hint=%+v", label, hint)
	}
}

// ② 任务延误：按延误分钟降序、最多 6 条、字段齐全（任务号/延误分钟/计划发车/路线/交看板）。
func TestCosOpsAlertBannerDelaySortedAndLimited(t *testing.T) {
	d := cosOpsTestData("2026-12-29")
	for _, late := range []int{10, 70, 30, 60, 20, 50, 40} {
		d.TaskDelay = append(d.TaskDelay, cosOpsDelay(fmt.Sprintf("T-L%02d", late), late))
	}
	_, _, texts := cosOpsBannerRender(t, "owner", d, 480, 1600)
	for _, want := range []string{
		"任务延误（7 条，按延误分钟降序）",
		"任务 T-L70", "已延误 70 分钟", "计划发车", "路线 甲 → 乙", "交看板",
		"另有 1 条任务延误",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("任务延误详情缺 %q\n%s", want, texts)
		}
	}
	order := []string{"任务 T-L70", "任务 T-L60", "任务 T-L50", "任务 T-L40", "任务 T-L30", "任务 T-L20"}
	last := -1
	for _, want := range order {
		idx := strings.Index(texts, want)
		if idx < 0 {
			t.Fatalf("排序结果缺 %q\n%s", want, texts)
		}
		if idx <= last {
			t.Errorf("任务延误未按分钟降序：%q 位置 %d 不在前一项之后", want, idx)
		}
		last = idx
	}
	if strings.Contains(texts, "任务 T-L10") {
		t.Errorf("超过 6 条的第 7 条不应展开明细\n%s", texts)
	}
}

// ③ 数量/全清/旧后端/错误：all-clear 仅在低电+延误+待卸货都为 0 时出现。
func TestCosOpsAlertBannerCountsAllClearAndTaskError(t *testing.T) {
	// 全清
	empty := cosOpsTestData("2026-12-29")
	if !cosOpsAlertsAllClear(empty) {
		t.Fatal("空数据应判定 all-clear")
	}
	_, _, texts := cosOpsBannerRender(t, "ops", empty, 480, 1400)
	for _, want := range []string{"无人车报警", "正常", "截至 2026-12-29 · 车辆平台数据 · 低电共 0 台", "当前没有低电量车辆，也没有任务延误或待卸货。"} {
		if !strings.Contains(texts, want) {
			t.Errorf("全清横幅缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "有紧急项") || strings.Contains(texts, "需关注") {
		t.Errorf("全清不应显示告警状态\n%s", texts)
	}

	// 仅待卸货（warning）：不能全清
	unloadOnly := cosOpsTestData("2026-12-29")
	unloadOnly.PendingUnload = []cosOpsPendingUnload{cosOpsUnloadItem(601, "T-U1", "鲁B-U1", 45, "warning", false)}
	unloadOnly.Counts.PendingUnload = 1 // total 仍为 0（旧语义不含待卸货）
	if cosOpsAlertsAllClear(unloadOnly) {
		t.Fatal("仅待卸货不能判定 all-clear")
	}
	_, _, texts = cosOpsBannerRender(t, "ops", unloadOnly, 480, 1400)
	for _, want := range []string{"需关注", "待卸货（1 条", "任务 T-U1"} {
		if !strings.Contains(texts, want) {
			t.Errorf("仅待卸货横幅缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "当前没有低电量车辆") {
		t.Errorf("仅待卸货不得显示全清\n%s", texts)
	}
	if _, ok := findExactText(texts, "正常"); ok {
		t.Errorf("仅待卸货不得显示正常徽标\n%s", texts)
	}

	// 仅待卸货（error 超时）：紧急
	unloadErr := cosOpsTestData("2026-12-29")
	unloadErr.PendingUnload = []cosOpsPendingUnload{cosOpsUnloadItem(602, "T-U2", "鲁B-U2", 90, "error", false)}
	unloadErr.Counts.PendingUnload = 1
	_, _, texts = cosOpsBannerRender(t, "ops", unloadErr, 480, 1400)
	for _, want := range []string{"有紧急项 · 需立即处理", "等待超时", "任务 T-U2"} {
		if !strings.Contains(texts, want) {
			t.Errorf("待卸货超时横幅缺 %q\n%s", want, texts)
		}
	}

	// 仅其他低电：不能全清，默认展开其他低电
	otherOnly := cosOpsTestData("2026-12-29")
	otherOnly.LowBattery = []cosOpsLowBattery{cosOpsLow("鲁B-O1", "V-O1", 0, false, false)}
	otherOnly.Counts.LowBattery = 1
	if cosOpsAlertsAllClear(otherOnly) {
		t.Fatal("仅其他低电不能判定 all-clear")
	}
	_, _, texts = cosOpsBannerRender(t, "owner", otherOnly, 480, 1400)
	for _, want := range []string{"需关注", "其他低电（离线/充电/无任务，1 台）", "鲁B-O1 电量 0%（离线/无任务）"} {
		if !strings.Contains(texts, want) {
			t.Errorf("仅其他低电横幅缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "当前没有低电量车辆") || strings.Contains(texts, "正常") {
		t.Errorf("仅其他低电不得显示全清\n%s", texts)
	}

	// 仅任务延误：不能全清
	delayOnly := cosOpsTestData("2026-12-29")
	delayOnly.TaskDelay = []cosOpsTaskDelay{cosOpsDelay("T-D1", 30)}
	if cosOpsAlertsAllClear(delayOnly) {
		t.Fatal("仅任务延误不能判定 all-clear")
	}
	_, _, texts = cosOpsBannerRender(t, "owner", delayOnly, 480, 1400)
	if !strings.Contains(texts, "需关注") || !strings.Contains(texts, "任务 T-D1") || strings.Contains(texts, "当前没有低电量车辆") {
		t.Errorf("仅任务延误横幅状态不符\n%s", texts)
	}

	// task_error：真实显示错误，不冒充全清
	taskErr := cosOpsTestData("2026-12-29")
	taskErr.TaskError = "平台任务接口 502"
	if cosOpsAlertsAllClear(taskErr) {
		t.Fatal("task_error 不能判定 all-clear")
	}
	_, _, texts = cosOpsBannerRender(t, "owner", taskErr, 480, 1400)
	for _, want := range []string{"需关注", "任务数据读取失败：平台任务接口 502", "暂时无法判断任务延误"} {
		if !strings.Contains(texts, want) {
			t.Errorf("task_error 横幅缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "当前没有低电量车辆") || strings.Contains(texts, "正常") {
		t.Errorf("task_error 不得显示全清\n%s", texts)
	}
}

// ④ 选中分类刷新后变空 → 回自动选择并清旧选择；“查看全部报警”跳 cosSecOpsAlerts。
func TestCosOpsAlertBannerStaleSelectionAndViewAll(t *testing.T) {
	d := cosOpsTestData("2026-12-29")
	d.LowBattery = []cosOpsLowBattery{cosOpsLow("鲁B-E1", "V-E1", 10, true, true)}
	d.TaskDelay = []cosOpsTaskDelay{cosOpsDelay("T-D1", 30)}
	tt, _, texts := cosOpsBannerRender(t, "ops", d, 480, 1400)
	if !strings.Contains(texts, "鲁B-E1 电量 10%（执行任务）") {
		t.Fatalf("默认应选执行中低电\n%s", texts)
	}
	if err := tt.Click("任务延误"); err != nil {
		t.Fatalf("click 任务延误: %v", err)
	}
	tt.Frame()
	if cosOpsAlertBannerTab != cosOpsAlertTabDelay {
		t.Fatalf("切换后 tab = %q", cosOpsAlertBannerTab)
	}
	// 刷新后延误变空、只剩执行中低电：应自动回执行中并清掉旧选择。
	d2 := cosOpsTestData("2026-12-29")
	d2.LowBattery = []cosOpsLowBattery{cosOpsLow("鲁B-E1", "V-E1", 10, true, true)}
	cosOpsAlertsSt.mu.Lock()
	cosOpsAlertsSt.data = d2
	cosOpsAlertsSt.at = time.Now()
	cosOpsAlertsSt.mu.Unlock()
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if got := cosOpsAlertBannerActiveTab(d2); got != cosOpsAlertTabExecuting {
		t.Errorf("刷新后自动选择 = %q, want executing", got)
	}
	if cosOpsAlertBannerTab != "" {
		t.Errorf("刷新后旧选择应清空，实际 %q", cosOpsAlertBannerTab)
	}
	if !strings.Contains(texts, "鲁B-E1 电量 10%（执行任务）") || strings.Contains(texts, "任务 T-D1") {
		t.Errorf("刷新后详情未切回自动选择\n%s", texts)
	}

	// 查看全部报警 → cosSecOpsAlerts
	unloadOnly := cosOpsTestData("2026-12-29")
	unloadOnly.PendingUnload = []cosOpsPendingUnload{cosOpsUnloadItem(701, "T-U7", "鲁B-U7", 45, "warning", false)}
	unloadOnly.Counts.PendingUnload = 1
	tt2, panel2, texts2 := cosOpsBannerRender(t, "ops", unloadOnly, 480, 1400)
	if err := tt2.Click("查看全部报警"); err != nil {
		t.Fatalf("click 查看全部报警: %v", err)
	}
	tt2.Frame()
	if panel2.section != cosSecOpsAlerts {
		t.Fatalf("查看全部报警后 section = %q, want %q", panel2.section, cosSecOpsAlerts)
	}
	if !strings.Contains(texts2, "点「查看全部报警」可看全部分类明细并处理。") {
		t.Errorf("横幅缺查看全部报警提示\n%s", texts2)
	}
}

// ⑤ 待卸货卡片：最多 8 条、字段（任务号/车牌/路线/等待分钟/代点）+ ops 两击 arm；viewer 无确认按钮。
func TestCosOpsAlertBannerUnloadCardsLimitAndConfirm(t *testing.T) {
	d := cosOpsTestData("2026-12-29")
	for i := 1; i <= 9; i++ {
		it := cosOpsUnloadItem(float64(100+i), fmt.Sprintf("T-U%d", i), fmt.Sprintf("鲁B-U%d", i), float64(10+i), "warning", i == 1)
		d.PendingUnload = append(d.PendingUnload, it)
	}
	d.Counts.PendingUnload = 9
	tt, _, texts := cosOpsBannerRender(t, "ops", d, 480, 1800)
	for _, want := range []string{"待卸货（9 条 · 等待超 60 分钟标红）", "任务 T-U1", "车牌 鲁B-U1", "路线 A → B", "已等待 11 分钟", "代点", "另有 1 条待卸货", "确认已卸货"} {
		if !strings.Contains(texts, want) {
			t.Errorf("待卸货详情缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "任务 T-U9") {
		t.Errorf("超过 8 条的第 9 条不应渲染\n%s", texts)
	}
	if err := tt.Click("确认已卸货"); err != nil {
		t.Fatalf("click 确认已卸货: %v", err)
	}
	tt.Frame()
	if _, _, msg := cosOpsAlertsConfirmState(); msg != "" {
		t.Logf("confirm msg: %s", msg)
	}
	armed, _, _ := cosOpsAlertsConfirmState()
	if armed != "101" {
		t.Fatalf("第一击应 arm 第一条（101），实际 %q", armed)
	}
	for _, want := range []string{"确认这单已经卸完了吗？", "确认后会记下你的名字，并立刻向车辆平台核对结果；核对失败不算完成。", "先不确认"} {
		if !tt.HasText(want) {
			t.Fatalf("第一击后应显示确认卡片段 %q：%q", want, tt.Texts())
		}
	}
	if err := tt.Click("先不确认"); err != nil {
		t.Fatalf("click 先不确认: %v", err)
	}
	tt.Frame()
	if armed, _, _ := cosOpsAlertsConfirmState(); armed != "" {
		t.Fatalf("点先不确认后应取消选中，实际 armed=%q", armed)
	}
	if tt.HasText("确认这单已经卸完了吗？") {
		t.Fatalf("取消后确认卡应关闭：%q", tt.Texts())
	}

	// viewer 只读：能看到卡片字段，但没有确认按钮。
	vd := cosOpsTestData("2026-12-29")
	vd.PendingUnload = []cosOpsPendingUnload{cosOpsUnloadItem(201, "T-VIEW", "鲁B-VIEW", 45, "warning", false)}
	vd.Counts.PendingUnload = 1
	ttv, _, textsV := cosOpsBannerRender(t, "viewer", vd, 480, 1400)
	for _, want := range []string{"任务 T-VIEW", "车牌 鲁B-VIEW", "已等待 45 分钟"} {
		if !strings.Contains(textsV, want) {
			t.Errorf("viewer 待卸货详情缺 %q\n%s", want, textsV)
		}
	}
	if _, ok := ttv.Find("确认已卸货"); ok || ttv.HasText("先不确认") || strings.Contains(textsV, "先不确认") {
		t.Errorf("viewer 不应看到确认已卸货按钮\n%s", textsV)
	}
}

// ⑥ 报警独立页：指标带第4项=待卸货；待卸货卡（owner/ops 两击确认、viewer 只读）；
// all-clear 含 pending_unload；header 精简为数据日+只读、阈值进对应指标卡；footer 准确。
func TestCosOpsAlertsPageMetricsUnloadAllClear(t *testing.T) {
	d := cosOpsTestData("2026-12-29")
	d.LowBattery = []cosOpsLowBattery{
		cosOpsLow("鲁B-E1", "V-E1", 10, true, true, "T-E1"),
		cosOpsLow("鲁B-O1", "V-O1", 0, false, false),
	}
	d.TaskDelay = []cosOpsTaskDelay{cosOpsDelay("T-D1", 30)}
	d.PendingUnload = []cosOpsPendingUnload{
		cosOpsUnloadItem(801, "T-U1", "鲁B-U1", 45, "warning", true),
		cosOpsUnloadItem(802, "T-U2", "鲁B-U2", 70, "error", false),
	}
	d.Counts.LowBattery, d.Counts.LowBatteryOnline, d.Counts.LowBatteryExecuting = 2, 1, 1
	d.Counts.TaskDelay, d.Counts.PendingUnload, d.Counts.Total = 1, 2, 3

	tt, texts := cosOpsPageRender(t, "owner", d, 1000, 2000)
	for _, want := range []string{
		"报警",
		"截至 2026-12-29 · 来自车辆平台",
		"低电量车辆", "在线执行低电", "任务延误", "待卸货",
		"低电 <15% · 在线 1 · 离线/充电 1",
		"计划发车已过 >10 分钟",
		"等待超 60 分钟标红 · 核对后确认两次",
		"重点：在线且执行任务（1 台）",
		"任务延误（1 条）", "任务 T-D1", "已延误 30 分钟", "计划发车", "路线 甲 → 乙",
		"待卸货（2 条）", "等待超 60 分钟标红",
		"任务 T-U1", "车牌 鲁B-U1", "路线 A → B", "已等待 45 分钟", "代点", "确认已卸货",
		"任务 T-U2", "等待超时",
		"这些车已经到站，或任务已被平台标记完成，但还没确认卸货。负责人或运营核对车牌后点「确认已卸货」；为避免误点需要点两次，确认结果以车辆平台为准；其他人只能查看。",
		"这里不会派车，也不会改动任务；「交看板」只是放进跟进看板继续跟踪。确认卸货需要负责人或运营核对车牌后点两次，确认后会再向车辆平台核实。",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("报警页缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "数据日期") {
		t.Errorf("指标带第4项应改为待卸货（数据日期只在标题带），不应再有“数据日期”\n%s", texts)
	}
	if got := cosOpsAlertsHeaderMeta(d); got != "截至 2026-12-29 · 来自车辆平台" {
		t.Errorf("报警页标题带应精简为数据日+只读，实际 %q", got)
	}
	if strings.Contains(texts, "无人车低电量与任务延误 · 低电") {
		t.Errorf("标题带不应再塞长阈值串（窄栏会截断）\n%s", texts)
	}
	if strings.Contains(texts, "本页只读") {
		t.Errorf("footer 不应再写“本页只读”\n%s", texts)
	}
	if err := tt.Click("确认已卸货"); err != nil {
		t.Fatalf("click 确认已卸货: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"确认这单已经卸完了吗？", "先不确认"} {
		if !tt.HasText(want) {
			t.Fatalf("报警页第一击应展开确认卡 %q：%q", want, tt.Texts())
		}
	}

	// viewer 报警页：有卡片但无确认按钮。
	ttv, viewerTexts := cosOpsPageRender(t, "viewer", d, 1000, 2000)
	for _, want := range []string{"待卸货（2 条）", "任务 T-U1", "车牌 鲁B-U1"} {
		if !strings.Contains(viewerTexts, want) {
			t.Errorf("viewer 报警页缺 %q\n%s", want, viewerTexts)
		}
	}
	if _, ok := ttv.Find("确认已卸货"); ok || strings.Contains(viewerTexts, "先不确认") || strings.Contains(viewerTexts, "确认这单已经卸完了吗？") {
		t.Errorf("viewer 报警页不应显示确认按钮\n%s", viewerTexts)
	}

	// 仅待卸货：不得显示全清，必须渲染待卸货卡。
	unloadOnly := cosOpsTestData("2026-12-29")
	unloadOnly.PendingUnload = []cosOpsPendingUnload{cosOpsUnloadItem(803, "T-U3", "鲁B-U3", 20, "warning", false)}
	unloadOnly.Counts.PendingUnload = 1 // total=0（旧语义不含待卸货）
	_, texts = cosOpsPageRender(t, "owner", unloadOnly, 1000, 1400)
	if strings.Contains(texts, "当前没有低电量车辆") {
		t.Errorf("仅待卸货不能显示全清\n%s", texts)
	}
	if !strings.Contains(texts, "待卸货（1 条）") || !strings.Contains(texts, "任务 T-U3") {
		t.Errorf("仅待卸货应渲染待卸货卡\n%s", texts)
	}

	// 仅其他低电：不得显示全清。
	otherOnly := cosOpsTestData("2026-12-29")
	otherOnly.LowBattery = []cosOpsLowBattery{cosOpsLow("鲁B-O9", "V-O9", 0, false, false)}
	otherOnly.Counts.LowBattery = 1
	_, texts = cosOpsPageRender(t, "owner", otherOnly, 1000, 1400)
	if strings.Contains(texts, "当前没有低电量车辆") {
		t.Errorf("仅其他低电不能显示全清\n%s", texts)
	}
	if !strings.Contains(texts, "其他低电量（离线 / 充电 / 无任务，1 台）") {
		t.Errorf("仅其他低电应渲染其他低电卡\n%s", texts)
	}

	// 空数据（旧后端无 pending_unload）：全清，不渲染待卸货卡/确认按钮。
	empty := cosOpsTestData("2026-12-29")
	_, texts = cosOpsPageRender(t, "owner", empty, 1000, 1400)
	if !strings.Contains(texts, "当前没有低电量车辆，也没有任务延误或待卸货 ✓") {
		t.Errorf("空数据应显示全清\n%s", texts)
	}
	if strings.Contains(texts, "待卸货（") || strings.Contains(texts, "确认已卸货") || strings.Contains(texts, "先不确认") {
		t.Errorf("旧后端缺 pending_unload 时不应渲染待卸货卡/确认按钮\n%s", texts)
	}

	// task_error：错误真实显示，不冒充全清。
	taskErr := cosOpsTestData("2026-12-29")
	taskErr.TaskError = "平台任务接口不可用"
	_, texts = cosOpsPageRender(t, "owner", taskErr, 1000, 1400)
	if !strings.Contains(texts, "任务数据读取失败：平台任务接口不可用") {
		t.Errorf("报警页应显示 task_error\n%s", texts)
	}
	if strings.Contains(texts, "当前没有低电量车辆") {
		t.Errorf("task_error 时不得显示全清\n%s", texts)
	}
}

// findExactText 在换行拼接的 texts 中查找某一整行是否恰好等于 target（避免 "正常" 误命中长句）。
func findExactText(texts, target string) (int, bool) {
	for i, line := range strings.Split(texts, "\n") {
		if line == target {
			return i, true
		}
	}
	return -1, false
}
