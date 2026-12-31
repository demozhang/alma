package app

// UP0-11 工作台体验守卫（2027-01-01）：
//   · 今日运营四态：加载骨架 / 成功（来源+读取时间）/ 空（真实空 vs 筛选无结果，各有下一步）/
//     错误（中文 + 重试 + HTTP/错误码/trace_id 可复制）；过期 / 部分失败 / 无权限为额外标识。
//   · 状态单源（UP0-02）：9 态中文标签 + 未知状态原样 raw 可复制（语义组/Tooltip 标未知）；
//     「完成」标明对象；计数优先 effective_counts；已知 9 态不把英文 raw 当可见标签。
//   · 复制回执：行内复制走 cosUVDTaskCopyText（任务号/ID/落库状态 raw/有效状态）+ 可见回执；错误诊断信息可复制。
//   · 窄屏：390/768/1024/1440 布局断点、抽屉开关/Esc 关闭、宽屏收起后「展开右栏」可达；
//     关键文本不超出窗口右缘（无整页横向溢出）。
//   · 不新增手绘按钮（走 mgBtn），不修改/放宽既有断言。

import (
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// cosUXGuardSetup 重置本组测试用到的包级状态（每个用例独立、结束还原）。
func cosUXGuardSetup(t *testing.T) *cosPanel {
	t.Helper()
	oldUnmanned, oldOps, oldMain := cosUnmannedSt, cosOpsAlertsSt, cosMainSt
	oldRight, oldCopy, oldListPrev, oldWB := cosUVDRightSt, cosUXCopyNote, cosListTextPrev, cosWBSt
	t.Cleanup(func() {
		cosUnmannedSt, cosOpsAlertsSt, cosMainSt = oldUnmanned, oldOps, oldMain
		cosUVDRightSt, cosUXCopyNote, cosListTextPrev, cosWBSt = oldRight, oldCopy, oldListPrev, oldWB
	})
	cosUXCopyNote = ""
	cosListTextPrev = map[*string]string{}
	cosUVDRightSt = &cosUVDRightState{width: cosUVDRightDefaultW}
	cosWBSt = &cosWBState{chat: map[string][]cosWorkChatMsg{}, tenant: "TEN-UVD"}
	cosOpsAlertsSt = &cosOpsAlertsState{tenant: "TEN-UVD", data: &cosOpsAlerts{}, at: time.Now()}
	c := &cosClient{tenant: "TEN-UVD", tenantName: "无人车运营台账", role: "owner", userID: "USR-UVD"}
	panel := &cosPanel{client: c, prefix: "uvd-", section: cosSecWorkbench}
	cosMainSt = panel
	return panel
}

func cosUXBriefState(tasks *cosPlatformTasks, veh *cosVehicleSummary) *cosUnmannedState {
	st := &cosUnmannedState{tenant: "TEN-UVD", tasks: tasks, veh: veh, fetchedAt: time.Now()}
	cosUnmannedSt = st
	return st
}

func cosUXRenderBrief(t *testing.T, a *App, panel *cosPanel, width, height float32) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(width).Height(height).Children(func() {
			a.cosUnmannedBriefContent(c, panel, themeLightForTest())
		})
	}, int(width)+20, int(height)+20)
	tt.Frame()
	return tt
}

// ① 四态：加载骨架不显示 0/空态；错误中文+重试+trace；403 无权限不当空态；真实空 vs 筛选空可区分。
func TestCosUnmannedBriefFourStatesAndTrace(t *testing.T) {
	panel := cosUXGuardSetup(t)
	a := &App{}

	// 加载态：只有骨架/标题，不显示空态或指标 0。
	cosUnmannedSt = &cosUnmannedState{tenant: "TEN-UVD", loading: true}
	tt := cosUXRenderBrief(t, a, panel, 520, 900)
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "今日运营 · 任务与车辆（无人车）") {
		t.Fatalf("加载态应保留模块标题\n%s", texts)
	}
	for _, bad := range []string{"今日暂无任务", "今日任务", "当前没有在途或待发任务", "服务暂时不可用"} {
		if strings.Contains(texts, bad) {
			t.Errorf("加载态不应显示 %q（不把未知当 0/空/错）\n%s", bad, texts)
		}
	}

	// 错误态（HTTP 500 + RFC7807 code + request_id）：中文主文案 + 重试 + 可复制诊断标识。
	cosUnmannedSt = &cosUnmannedState{
		tenant: "TEN-UVD",
		err:    `平台任务拉取失败（HTTP 500）：{"code":"PLATFORM_UPSTREAM","detail":"platform exploded","request_id":"REQ-UP011-500"}`,
	}
	tt = cosUXRenderBrief(t, a, panel, 640, 900)
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"服务暂时不可用", "重试", "追踪号 REQ-UP011-500", "复制诊断信息"} {
		if !strings.Contains(texts, want) {
			t.Errorf("错误态缺 %q\n%s", want, texts)
		}
	}
	// 主文案不露 HTTP/英文错误码（沿用既有守卫）；诊断信息靠按钮可复制。
	for _, bad := range []string{"今日暂无任务", "platform exploded", "当前没有在途或待发任务", "HTTP 500", "PLATFORM_UPSTREAM"} {
		if strings.Contains(texts, bad) {
			t.Errorf("错误态不应显示 %q\n%s", bad, texts)
		}
	}
	// 复制诊断信息：剪贴板保留 HTTP / 错误码 / 追踪号；可见回执。
	if err := tt.Click("复制诊断信息"); err != nil {
		t.Fatalf("点复制诊断信息: %v", err)
	}
	tt.Frame()
	if got := tt.Clipboard(); !strings.Contains(got, "HTTP 500") || !strings.Contains(got, "PLATFORM_UPSTREAM") || !strings.Contains(got, "REQ-UP011-500") {
		t.Errorf("复制诊断信息 clipboard = %q, want 含 HTTP 500 / PLATFORM_UPSTREAM / REQ-UP011-500", got)
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "已复制") {
		t.Errorf("复制后应有可见回执「已复制」\n%s", strings.Join(tt.Texts(), "\n"))
	}

	// 403：无权限明确说明，不当空态，不给无效重试按钮；
	// 原始 RFC7807 code/request_id 不被构造文案吞掉：复制诊断信息可见。
	cosUXCopyReset()
	cosUnmannedSt = &cosUnmannedState{tenant: "TEN-UVD",
		err: `平台任务不可用（HTTP 403）：{"code":"FORBIDDEN","detail":"无权访问平台任务","request_id":"REQ-UP011-403"}`}
	tt = cosUXRenderBrief(t, a, panel, 640, 900)
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"没有权限查看今日运营", "复制诊断信息", "追踪号 REQ-UP011-403"} {
		if !strings.Contains(texts, want) {
			t.Errorf("无权限态缺 %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{"今日暂无任务", "当前没有在途或待发任务", "HTTP 403", "FORBIDDEN"} {
		if strings.Contains(texts, bad) {
			t.Errorf("无权限态不应显示成空态/技术枚举 %q\n%s", bad, texts)
		}
	}
	if strings.Contains(texts, "重试") {
		t.Errorf("403 不应给无效重试按钮\n%s", texts)
	}
	if err := tt.Click("复制诊断信息"); err != nil {
		t.Fatalf("403 点复制诊断信息: %v", err)
	}
	tt.Frame()
	if got := tt.Clipboard(); !strings.Contains(got, "HTTP 403") || !strings.Contains(got, "FORBIDDEN") || !strings.Contains(got, "REQ-UP011-403") {
		t.Errorf("403 复制诊断信息应保留原始 RFC7807 code/request_id：%q", got)
	}
	cosUXCopyReset()

	// 真实空：平台今日 0 条 → 空态标题 + 下一步（刷新/问 Agent），不是「没有在途或待发任务」。
	cosUXBriefState(&cosPlatformTasks{Day: "2026-12-31", Total: 0, Source: "platform"}, &cosVehicleSummary{Total: 0})
	tt = cosUXRenderBrief(t, a, panel, 640, 1200)
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"今日暂无任务", "平台今天还没有任务记录", "刷新"} {
		if !strings.Contains(texts, want) {
			t.Errorf("真实空态缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "当前没有在途或待发任务") {
		t.Errorf("真实空不应显示成「当前没有在途或待发任务」\n%s", texts)
	}

	// 筛选无结果：区分于真实空，提示已搜全部条数 + 清除搜索下一步。
	st := cosUXBriefState(&cosPlatformTasks{
		Day: "2026-12-31", Total: 2, Source: "platform",
		Counts: map[string]int{"enroute": 1, "planned": 1},
		Items: []cosPlatformTask{
			{TaskNo: "DP-261231-001", PlateNo: "鲁B20132T", Status: "enroute", EffectiveStatus: "enroute", Origin: "A", Dest: "B"},
			{TaskNo: "DP-261231-002", PlateNo: "鲁B30094T", Status: "planned", EffectiveStatus: "planned", Origin: "A", Dest: "B"},
		},
	}, &cosVehicleSummary{Total: 1, Counts: map[string]int{"online": 1}})
	st.search = "找不存在的单"
	tt = cosUXRenderBrief(t, a, panel, 640, 1400)
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"今日任务 · 匹配 0 条（今日共 2）", "今日任务里没有匹配“找不存在的单”", "下一步", "清除搜索"} {
		if !strings.Contains(texts, want) {
			t.Errorf("筛选空态缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "今日暂无任务") {
		t.Errorf("筛选无结果不应说成今日暂无任务\n%s", texts)
	}
	if err := tt.Click("清除搜索"); err != nil {
		t.Fatalf("点清除搜索: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "进行中与待发任务 · 2 条（今日共 2）") {
		t.Errorf("清除搜索后应恢复进行中与待发视图\n%s", texts)
	}
}

// ② 成功态：数据时间/来源/读取时间；过期与部分失败是额外标识，不隐藏数据。
func TestCosUnmannedBriefFreshnessAndPartialBadges(t *testing.T) {
	panel := cosUXGuardSetup(t)
	a := &App{}
	st := cosUXBriefState(&cosPlatformTasks{
		Day: "2026-12-31", Total: 3, Source: "platform live",
		Counts: map[string]int{"enroute": 1, "planned": 1, "completed": 1},
		Items: []cosPlatformTask{
			{TaskNo: "DP-261231-001", PlateNo: "鲁B20132T", Status: "enroute", EffectiveStatus: "enroute", Origin: "A", Dest: "B"},
		},
	}, &cosVehicleSummary{Total: 2, Counts: map[string]int{"online": 2}})
	st.fetchedAt = time.Date(2027, 1, 1, 15, 4, 0, 0, time.Local)
	tt := cosUXRenderBrief(t, a, panel, 640, 1600)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"数据日 2026-12-31 · 来源 platform live（只读） · 读取于 15:04", // 页头/卡片都带读取时间
		"源平台已完成 1 · 已取消 0", "进行中与待发任务 · 1 条",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("成功态缺 %q\n%s", want, texts)
		}
	}

	// 过期：读取 20 分钟前 → 额外「数据可能过期」标识，但数据仍显示。
	st.fetchedAt = time.Now().Add(-20 * time.Minute)
	tt = cosUXRenderBrief(t, a, panel, 640, 1600)
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"数据可能过期", "20 分钟", "进行中与待发任务"} {
		if !strings.Contains(texts, want) {
			t.Errorf("过期标识缺 %q\n%s", want, texts)
		}
	}

	// 部分失败：车辆概况未取到 → 额外「部分数据未取到」+ 已到手任务照常显示 + 可重试。
	st.fetchedAt = time.Now()
	st.partialErr = "车辆概况"
	tt = cosUXRenderBrief(t, a, panel, 640, 1600)
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"部分数据未取到", "车辆概况（已显示其余数据）", "重试", "进行中与待发任务"} {
		if !strings.Contains(texts, want) {
			t.Errorf("部分失败标识缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "今日暂无任务") {
		t.Errorf("部分失败不应显示成空态\n%s", texts)
	}
	// 「部分数据未取到（已显示其余数据）」与「车辆概况」在同行拼接由 Row 渲染为独立 Text，
	// 这里断言两者都在（上两 want 已覆盖）。
}

// ③ 状态单源（UP0-02）：9 态中文标签、未知状态原样 raw 可复制（语义组/Tooltip 标未知）；
// 默认列表含 6 个非终态 + 未知并按 Rank 排序；计数 effective 优先、归一 canceled、不改写原 map。
func TestCosUnmannedStatusDictionaryChinese(t *testing.T) {
	cases := map[string]string{
		"planned": "待发车", "dispatched": "已发车", "enroute": "在途", "arrived": "已到站",
		"unloaded": "已卸货", "completed": "已完成", "settled": "已结算", "cancelled": "已取消",
		"canceled": "已取消", "abnormal": "异常", "": "—",
		// 旧值/未知英文枚举不硬翻成中文：原样 raw（不丢信息，可复制）。
		"unloading": "unloading", "weird_backend_enum": "weird_backend_enum",
	}
	for in, want := range cases {
		if got := cosPlatformTaskStatusLabel(in); got != want {
			t.Errorf("label(%q) = %q, want %q", in, got, want)
		}
		if got := cosUVDTaskStatusLabel(in); got != want {
			t.Errorf("cosUVDTaskStatusLabel(%q) = %q, want %q", in, got, want)
		}
	}
	// 未知状态：语义组仍标「未知状态」，可访问文本带 raw；已知 9 态标签不露英文枚举。
	if got := cosUVDTaskStatusGroupLabel("weird_backend_enum"); got != "未知状态" {
		t.Errorf("unknown group label = %q, want 未知状态", got)
	}
	if got := cosUVDTaskStatusA11y("unloading"); !strings.Contains(got, "未知") || !strings.Contains(got, "unloading") {
		t.Errorf("unknown a11y = %q, want 含未知与 raw", got)
	}
	for _, known := range []string{"planned", "dispatched", "enroute", "arrived", "unloaded", "completed", "settled", "cancelled", "abnormal"} {
		lbl := cosUVDTaskStatusLabel(known)
		for _, r := range lbl {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				t.Errorf("已知态 %q 标签不应露英文枚举: %q", known, lbl)
			}
		}
	}

	items := []cosPlatformTask{
		{TaskNo: "P-待发", Status: "planned", EffectiveStatus: "planned", PlannedDepartAt: "2027-01-01T08:00:00"},
		{TaskNo: "A-到站", Status: "enroute", EffectiveStatus: "arrived", PlannedDepartAt: "2027-01-01T07:00:00"},
		{TaskNo: "AB-异常", Status: "abnormal", EffectiveStatus: "abnormal", PlannedDepartAt: "2027-01-01T06:00:00"},
		{TaskNo: "D-已发", Status: "planned", EffectiveStatus: "dispatched", PlannedDepartAt: "2027-01-01T08:30:00"},
		{TaskNo: "E-在途", Status: "enroute", EffectiveStatus: "enroute", PlannedDepartAt: "2027-01-01T09:00:00"},
		{TaskNo: "U-已卸", Status: "unloaded", EffectiveStatus: "unloaded", PlannedDepartAt: "2027-01-01T12:00:00"},
		{TaskNo: "W-未知", Status: "weird_backend_enum", EffectiveStatus: "weird_backend_enum", PlannedDepartAt: "2027-01-01T13:00:00"},
		{TaskNo: "C-完成", Status: "completed", EffectiveStatus: "completed"},
		{TaskNo: "X-取消", Status: "cancelled", EffectiveStatus: "cancelled"},
		{TaskNo: "S-结算", Status: "settled", EffectiveStatus: "settled"},
		{TaskNo: "EF-完成", Status: "arrived", EffectiveStatus: "completed"},
	}
	got := cosActiveTasks(items, 10)
	wantOrder := []string{"E-在途", "A-到站", "AB-异常", "D-已发", "P-待发", "U-已卸", "W-未知"}
	if len(got) != len(wantOrder) {
		t.Fatalf("cosActiveTasks 应含 6 非终态+未知共 %d 条，got %d (%v)", len(wantOrder), len(got), got)
	}
	for i, w := range wantOrder {
		if got[i].TaskNo != w {
			t.Errorf("cosActiveTasks[%d] = %q, want %q（UP0-02 Rank 顺序）", i, got[i].TaskNo, w)
		}
	}

	// effective_counts 优先、canceled 归一、不改写原 map；无 effective 回退 counts。
	tasks := &cosPlatformTasks{
		Counts:          map[string]int{"enroute": 9, "planned": 9, "completed": 1, "canceled": 8},
		EffectiveCounts: map[string]int{"enroute": 2, "planned": 3, "completed": 4, "arrived": 5, "canceled": 2},
	}
	counts, usedEff := cosUVDTaskDisplayCounts(tasks)
	if !usedEff || counts["enroute"] != 2 || counts["arrived"] != 5 || counts["completed"] != 4 {
		t.Fatalf("effective counts = %+v used=%v", counts, usedEff)
	}
	if v := cosUVDTaskStatusCount(counts, "cancelled"); v != 2 {
		t.Errorf("cosUVDTaskStatusCount 应归一 canceled→cancelled：got %d want 2", v)
	}
	if v := cosUVDTaskStatusCount(counts, "unloaded"); v != 0 {
		t.Errorf("effective_counts 生效时未列出的键应为 0：got %d", v)
	}
	if tasks.Counts["planned"] != 9 || tasks.EffectiveCounts["planned"] != 3 {
		t.Errorf("cosUVDTaskDisplayCounts 不得改写调用方 map：counts=%+v eff=%+v", tasks.Counts, tasks.EffectiveCounts)
	}
	rawOnly := &cosPlatformTasks{Counts: map[string]int{"planned": 6}}
	c2, used2 := cosUVDTaskDisplayCounts(rawOnly)
	if used2 || cosUVDTaskStatusCount(c2, "planned") != 6 {
		t.Errorf("无 effective_counts 应回退 counts：%+v used=%v", c2, used2)
	}

	// 渲染守卫：已知 9 态中文徽标（图标+中文），不把英文 raw 当可见标签；
	// 未知状态原样 raw 可见、可复制；a11y/Tooltip 带源平台归属与 raw。
	panel := cosUXGuardSetup(t)
	a := &App{}
	st := cosUXBriefState(&cosPlatformTasks{
		Day: "2026-12-31", Total: 2, Source: "platform",
		Counts: map[string]int{"arrived": 1, "weird_backend_enum": 1},
		Items: []cosPlatformTask{
			{TaskNo: "DP-ARR-1", TaskID: 11, PlateNo: "鲁B20132T", Status: "enroute", EffectiveStatus: "arrived", Origin: "A", Dest: "B"},
			{TaskNo: "DP-ODD-1", TaskID: 22, PlateNo: "鲁B30094T", Status: "weird_status_x", EffectiveStatus: "weird_status_x", Origin: "A", Dest: "B"},
		},
	}, &cosVehicleSummary{Total: 1})
	tt := cosUXRenderBrief(t, a, panel, 640, 1600)
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "◆ 已到站") && !strings.Contains(texts, "到站待卸") {
		t.Errorf("渲染缺 arrived 中文状态\n%s", texts)
	}
	if !strings.Contains(texts, "源平台任务状态：已到站（arrived") {
		t.Errorf("arrived 徽标缺可访问文本/raw\n%s", texts)
	}
	if !strings.Contains(texts, "? weird_status_x") {
		t.Errorf("未知状态应原样显示 raw（配 ? 图标）\n%s", texts)
	}
	for _, line := range strings.Split(texts, "\n") {
		switch strings.TrimSpace(line) {
		case "planned", "dispatched", "enroute", "arrived", "unloaded", "completed", "settled", "cancelled", "abnormal":
			t.Errorf("已知状态不应把英文 raw 当可见标签：%q", line)
		}
	}
	// 未知 raw 可复制：搜索命中后点击行内复制，剪贴板含 raw 状态与任务 ID。
	st.search = "DP-ODD-1"
	tt = cosUXRenderBrief(t, a, panel, 640, 1600)
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "weird_status_x") {
		t.Errorf("搜索未知状态任务时 raw 应可见\n%s", texts)
	}
	rects := cosUXDistinctCenters(tt.FindAll("复制"))
	if len(rects) == 0 {
		t.Fatalf("未知状态任务行应有复制按钮\n%s", texts)
	}
	tt.ClickAt(rects[0].X+rects[0].W/2, rects[0].Y+rects[0].H/2)
	tt.Frame()
	if got := tt.Clipboard(); !strings.Contains(got, "任务号 DP-ODD-1") || !strings.Contains(got, "任务ID 22") || !strings.Contains(got, "源平台落库状态 weird_status_x") {
		t.Errorf("未知状态复制内容应含任务号/ID/raw：%q", got)
	}
}

// ④ 复制回执：行内「复制」按钮写对任务号 + 可见回执；不改筛选/不重复请求。
func TestCosUnmannedBriefCopyReceipt(t *testing.T) {
	panel := cosUXGuardSetup(t)
	a := &App{}
	cosUXBriefState(&cosPlatformTasks{
		Day: "2026-12-31", Total: 2, Source: "platform",
		Counts: map[string]int{"enroute": 2},
		Items: []cosPlatformTask{
			{TaskNo: "DP-261231-001", TaskID: 101, PlateNo: "鲁B20132T", Status: "enroute", EffectiveStatus: "enroute", Origin: "A", Dest: "B"},
			{TaskNo: "DP-261231-002", TaskID: 102, PlateNo: "鲁B30094T", Status: "enroute", EffectiveStatus: "enroute", Origin: "A", Dest: "B"},
		},
	}, &cosVehicleSummary{Total: 1})
	tt := cosUXRenderBrief(t, a, panel, 640, 1800)
	rects := cosUXDistinctCenters(tt.FindAll("复制"))
	if len(rects) == 0 {
		t.Fatalf("任务行应有「复制」按钮")
	}
	// 第一行（enroute 按计划发车时间为空保持原序）：DP-261231-001。
	tt.ClickAt(rects[0].X+rects[0].W/2, rects[0].Y+rects[0].H/2)
	tt.Frame()
	if got := tt.Clipboard(); !strings.Contains(got, "任务号 DP-261231-001") || !strings.Contains(got, "任务ID 101") ||
		!strings.Contains(got, "源平台落库状态 在途（enroute）") || !strings.Contains(got, "有效状态 在途（enroute）") {
		t.Errorf("clipboard = %q, want 含任务号/ID/落库状态/有效状态", got)
	}
	if txt := strings.Join(tt.Texts(), "\n"); !strings.Contains(txt, "已复制任务号 DP-261231-001") {
		t.Errorf("复制后应有可见回执「已复制任务号 DP-261231-001」\n%s", txt)
	}
	// 第二行（若存在）复制另一条任务号，回执更新。
	rects = cosUXDistinctCenters(tt.FindAll("复制"))
	if len(rects) < 2 {
		t.Fatalf("应有两个任务行复制按钮，got %d", len(rects))
	}
	tt.ClickAt(rects[1].X+rects[1].W/2, rects[1].Y+rects[1].H/2)
	tt.Frame()
	if got := tt.Clipboard(); !strings.Contains(got, "任务号 DP-261231-002") || !strings.Contains(got, "任务ID 102") {
		t.Errorf("第二行 clipboard = %q, want 含 DP-261231-002 / ID 102", got)
	}
	if txt := strings.Join(tt.Texts(), "\n"); !strings.Contains(txt, "已复制任务号 DP-261231-002") {
		t.Errorf("复制后回执应更新为 DP-261231-002\n%s", txt)
	}
	// 源码守卫：复制按钮走 mgBtn（不新增手绘按钮）+ 有回执文案与轨迹。
	src, err := os.ReadFile("cos_unmanned_brief.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"unmanned-copy-", "已复制任务号 ", "cosUXCopyReceiptLine", "cosUVDTaskCopyText", "uvd-brief-retry", "清除搜索"} {
		if !strings.Contains(string(src), want) {
			t.Errorf("cos_unmanned_brief.go 缺守卫片段 %q", want)
		}
	}
}

// ⑤ 错误中文映射（422 Pydantic 不露英文）与追踪号提取。
func TestCosErrLinePydanticAndTraceRef(t *testing.T) {
	cosUXGuardSetup(t)
	// 422 Pydantic 数组 → 中文；主文案不露 Input should / list_type；标识行保留 HTTP 422。
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(620).Height(300).Children(func() {
			cosErrLine(c, themeLightForTest(), `平台任务拉取失败（HTTP 422）：{"detail":[{"type":"list_type","msg":"Input should be a valid list"}]}`)
		})
	}, 640, 320)
	tt.Frame()
	txt := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(txt, "某项内容应为列表") {
		t.Errorf("422 Pydantic 应映射中文：\n%s", txt)
	}
	for _, bad := range []string{"Input should be a valid list", "list_type"} {
		if strings.Contains(txt, bad) {
			t.Errorf("422 主文案不应露英文 %q\n%s", bad, txt)
		}
	}
	if !strings.Contains(txt, "复制诊断信息") {
		t.Errorf("错误诊断信息应可复制\n%s", txt)
	}
	if err := tt.Click("复制诊断信息"); err != nil {
		t.Fatalf("点复制诊断信息: %v", err)
	}
	tt.Frame()
	if got := tt.Clipboard(); !strings.Contains(got, "HTTP 422") {
		t.Errorf("复制诊断信息应含 HTTP 422：%q", got)
	}

	// 追踪号提取：JSON 字段与 key=value 两种形态；无字段不编。
	if got := cosHumanTraceID(`{"request_id":"REQ-1"}`); got != "REQ-1" {
		t.Errorf("trace json = %q", got)
	}
	if got := cosHumanTraceID(`{"trace_id":"TR-2"}`); got != "TR-2" {
		t.Errorf("trace json trace_id = %q", got)
	}
	if got := cosHumanTraceID("失败 request_id=REQ-3"); got != "REQ-3" {
		t.Errorf("trace kv = %q", got)
	}
	if got := cosHumanTraceID("服务暂时不可用"); got != "" {
		t.Errorf("无追踪号不应编：%q", got)
	}
	if got := cosHumanHTTPStatusOf("平台任务拉取失败（HTTP 503）"); got != 503 {
		t.Errorf("status = %d, want 503", got)
	}
	if cosUXErrRetryable("失败（HTTP 403）") || !cosUXErrRetryable("失败（HTTP 503）") || !cosUXErrRetryable("dial tcp: timeout") {
		t.Errorf("重试判定不对：403 不应重试；5xx/网络错应可重试")
	}
}

// ⑥ 真实 HTTP 路径：getTenantJSON 错误保留响应体（code/request_id），供中文映射与可复制诊断。
func TestCosUnmannedHTTPErrorBodyAndPartial(t *testing.T) {
	cosUXGuardSetup(t)
	var taskHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/tenants/TEN-UVD/platform/tasks":
			taskHits.Add(1)
			_, _ = w.Write([]byte(`{"day":"2026-12-31","total":1,"counts":{"enroute":1},"items":[{"task_no":"DP-HTTP-1","status":"enroute","effective_status":"enroute","origin":"A","dest":"B"}],"source":"platform"}`))
		case "/v1/tenants/TEN-UVD/platform/vehicle-summary":
			w.WriteHeader(500)
			_, _ = w.Write([]byte(`{"detail":"车辆上游超时","request_id":"REQ-VEH-9"}`))
		case "/v1/tenants/TEN-UVD/screen-brief":
			_, _ = w.Write([]byte(`{"title":"值班解释","lines":[{"tone":"info","text":"今日 1 单"}]}`))
		default:
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"detail":"not found"}`))
		}
	}))
	defer srv.Close()

	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-UVD", tenantName: "无人车运营台账", role: "owner"}
	// 直接走真实 HTTP：错误体保留但主错误仍带 HTTP 状态。
	var out cosPlatformTasks
	if err := c.getTenantJSON("/platform/vehicle-summary", &out, "车辆概况"); err == nil {
		t.Fatal("500 应返回错误")
	} else {
		msg := err.Error()
		if !strings.Contains(msg, "HTTP 500") || !strings.Contains(msg, "REQ-VEH-9") {
			t.Errorf("错误应保留 HTTP 状态与响应体追踪号：%q", msg)
		}
	}

	// cosUnmannedEnsure 真实拉取：tasks 成功、veh 失败 → 部分失败标识（不归为空态），fetchedAt 记录。
	cosUnmannedSt = &cosUnmannedState{}
	panel := &cosPanel{client: c, prefix: "uvd-"}
	a := &App{}
	a.cosUnmannedEnsure(panel)
	deadline := time.Now().Add(3 * time.Second)
	for cosUnmannedGet().loading && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	st := cosUnmannedGet()
	if st.loading {
		t.Fatal("拉取未在 3s 内完成")
	}
	if st.tasks == nil || len(st.tasks.Items) != 1 || st.tasks.Items[0].TaskNo != "DP-HTTP-1" {
		t.Fatalf("tasks 未按真实 HTTP 解析：%+v", st.tasks)
	}
	if st.veh != nil || !strings.Contains(st.partialErr, "车辆概况") {
		t.Errorf("车辆概况 500 应记入 partialErr：veh=%v partial=%q", st.veh, st.partialErr)
	}
	if st.fetchedAt.IsZero() {
		t.Error("成功拉取后应记录 fetchedAt（读取时间）")
	}
	tt := cosUXRenderBrief(t, a, panel, 640, 1600)
	txt := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"部分数据未取到", "车辆概况（已显示其余数据）", "DP-HTTP-1", "今日 1 单"} {
		if !strings.Contains(txt, want) {
			t.Errorf("部分失败渲染缺 %q\n%s", want, txt)
		}
	}
	// 点「重试」触发重新拉取（真实 HTTP 计数增长）。
	before := taskHits.Load()
	// 注意：顶部可能同时有报警横幅的「重试」；partial 行的按钮 Label 也是「重试」。取第一个可点坐标。
	rects := cosUXDistinctCenters(tt.FindAll("重试"))
	if len(rects) == 0 {
		t.Fatalf("部分失败应有重试按钮")
	}
	tt.ClickAt(rects[0].X+rects[0].W/2, rects[0].Y+rects[0].H/2)
	tt.Frame()
	deadline = time.Now().Add(3 * time.Second)
	for cosUnmannedGet().loading && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if taskHits.Load() <= before {
		t.Errorf("点重试应重新发起 /platform/tasks 请求：before=%d after=%d", before, taskHits.Load())
	}
}

// ⑦ 窄屏断点与抽屉：390/768/1024/1440 不整页横滑；抽屉开关/Esc/关闭按钮；宽屏收起后能展开。
func TestCosUVDResponsiveLayoutAndDrawer(t *testing.T) {
	// 纯断点：宽屏并排；中/窄屏抽屉（含左栏占用）。
	for _, tc := range []struct {
		winW, side float32
		want       cosUVDLayoutMode
	}{
		{1440, 0, cosUVDLayoutDocked},
		{1440, 286, cosUVDLayoutDocked},
		{1024, 0, cosUVDLayoutDocked},
		{1024, 286, cosUVDLayoutDrawer},
		{768, 0, cosUVDLayoutDrawer},
		{390, 0, cosUVDLayoutDrawer},
	} {
		if got := cosUVDLayoutFor(tc.winW, tc.side); got != tc.want {
			t.Errorf("cosUVDLayoutFor(%v,%v) = %v, want %v", tc.winW, tc.side, got, tc.want)
		}
	}

	shotDir := os.Getenv("UP011_SCREENSHOT_DIR")

	for _, width := range []int{390, 768, 1024, 1440} {
		panel := cosUXGuardSetup(t)
		panel.section = cosSecWorkbench
		a := &App{}
		cosUXBriefState(&cosPlatformTasks{
			Day: "2026-12-31", Total: 2, Source: "platform",
			Counts: map[string]int{"enroute": 1, "planned": 1},
			Items: []cosPlatformTask{
				{TaskNo: "DP-261231-001", PlateNo: "鲁B20132T", Status: "enroute", EffectiveStatus: "enroute", Origin: "A", Dest: "B"},
				{TaskNo: "DP-261231-002", PlateNo: "鲁B30094T", Status: "planned", EffectiveStatus: "planned", Origin: "A", Dest: "B"},
			},
		}, &cosVehicleSummary{Total: 2, Counts: map[string]int{"online": 2}})
		h := 1100
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(float32(width)).Height(float32(h)).Children(func() {
				a.cosUVDWorkbenchContent(c, panel, themeLightForTest())
			})
		}, width, h)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		if !strings.Contains(texts, "无人车运营 Agent") {
			t.Fatalf("width %d: 缺主区会话标题\n%s", width, texts)
		}
		overflow := cosUXOverflowTexts(tt, float32(width))
		if len(overflow) > 0 {
			t.Errorf("width %d: 文本横向溢出窗口右缘（整页横滑风险）：%v", width, overflow)
		}
		if shotDir != "" {
			_ = os.MkdirAll(shotDir, 0o755)
			if img := tt.Image(); img != nil {
				f, err := os.Create(filepath.Join(shotDir, "uvd-workbench-"+itoa(width)+".png"))
				if err == nil {
					_ = png.Encode(f, img)
					_ = f.Close()
				}
			}
		}
		if width < 1024 {
			// 窄屏：右栏默认不并排（无排车卡）；标题带保留模块入口（当前「今日运营」）。
			if strings.Contains(texts, "排车 / 派车 / 换车 / 装卸确认") {
				t.Errorf("width %d: 窄屏右栏不应默认并排占满（应改抽屉）", width)
			}
			if !tt.HasText("今日运营") {
				t.Errorf("width %d: 窄屏标题带应有「今日运营」模块抽屉入口\n%s", width, texts)
			}
			// 打开抽屉：点击标题带模块入口（mgBtn Label=今日运营）。
			if err := tt.Click("今日运营"); err != nil {
				t.Fatalf("width %d: 点模块入口: %v", width, err)
			}
			tt.Frame()
			dt := strings.Join(tt.Texts(), "\n")
			for _, want := range []string{"模块 · 今日运营", "关闭", "排车 / 派车 / 换车 / 装卸确认"} {
				if !strings.Contains(dt, want) {
					t.Errorf("width %d: 抽屉缺 %q\n%s", width, want, dt)
				}
			}
			if over := cosUXOverflowTexts(tt, float32(width)); len(over) > 0 {
				t.Errorf("width %d: 抽屉打开时文本溢出：%v", width, over)
			}
			if shotDir != "" {
				if img := tt.Image(); img != nil {
					f, err := os.Create(filepath.Join(shotDir, "uvd-workbench-"+itoa(width)+"-drawer.png"))
					if err == nil {
						_ = png.Encode(f, img)
						_ = f.Close()
					}
				}
			}
			// Esc 关闭抽屉并返回主区。
			tt.Key(0, ui.KeyEscape)
			tt.Frame()
			ct := strings.Join(tt.Texts(), "\n")
			if strings.Contains(ct, "模块 · 今日运营") {
				t.Errorf("width %d: Esc 应关闭抽屉\n%s", width, ct)
			}
			if !strings.Contains(ct, "无人车运营 Agent") {
				t.Errorf("width %d: Esc 关闭抽屉后应回到主会话\n%s", width, ct)
			}
			// 再开一次用「关闭」按钮关。
			if err := tt.Click("今日运营"); err != nil {
				t.Fatalf("width %d: 二次点模块入口: %v", width, err)
			}
			tt.Frame()
			if err := tt.Click("关闭"); err != nil {
				t.Fatalf("width %d: 点关闭抽屉: %v", width, err)
			}
			tt.Frame()
			if strings.Contains(strings.Join(tt.Texts(), "\n"), "模块 · 今日运营") {
				t.Errorf("width %d: 点「关闭」应关抽屉", width)
			}
		} else {
			// 宽屏：右栏默认固定并排，含今日运营内容。
			if !strings.Contains(texts, "排车 / 派车 / 换车 / 装卸确认") {
				t.Errorf("width %d: 宽屏右栏应固定显示今日运营\n%s", width, texts)
			}
		}
		if width == 1440 {
			// 宽屏「收起右栏」→ 回收起后必须出现「展开右栏」按钮（修复此前 UVD 收起后无入口）。
			if err := tt.Click("收起右栏"); err != nil {
				t.Fatalf("点收起右栏: %v", err)
			}
			tt.Frame()
			if strings.Contains(strings.Join(tt.Texts(), "\n"), "排车 / 派车 / 换车 / 装卸确认") {
				t.Errorf("收起右栏后右栏内容应隐藏")
			}
			if !tt.HasText("展开右栏") {
				t.Errorf("收起右栏后标题带应有「展开右栏」入口\n%s", strings.Join(tt.Texts(), "\n"))
			}
			if err := tt.Click("展开右栏"); err != nil {
				t.Fatalf("点展开右栏: %v", err)
			}
			tt.Frame()
			if !strings.Contains(strings.Join(tt.Texts(), "\n"), "排车 / 派车 / 换车 / 装卸确认") {
				t.Errorf("展开右栏后应恢复右栏内容")
			}
		}
	}
}

// cosUXDistinctCenters 合并同一按钮的 label 与内部文字（中心相近视为同一个），按 Y/X 排序。
func cosUXDistinctCenters(rects []ui.Rect) []ui.Rect {
	out := make([]ui.Rect, 0, len(rects))
	for _, r := range rects {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		dup := false
		for _, o := range out {
			ox, oy := o.X+o.W/2, o.Y+o.H/2
			dx, dy := cx-ox, cy-oy
			if dx < 0 {
				dx = -dx
			}
			if dy < 0 {
				dy = -dy
			}
			if dx <= 12 && dy <= 8 {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, r)
		}
	}
	// 按 Y 从上到下，再按 X。
	for i := 1; i < len(out); i++ {
		for j := i; j > 0; j-- {
			a, b := out[j-1], out[j]
			if a.Y < b.Y || (a.Y == b.Y && a.X <= b.X) {
				break
			}
			out[j-1], out[j] = out[j], out[j-1]
		}
	}
	return out
}

// cosUXOverflowTexts 返回超出窗口右缘/左缘的文本（留 1px 容差）；用于窄屏无整页横滑守卫。
func cosUXOverflowTexts(tt *ui.Tester, winW float32) []string {
	seen := map[string]bool{}
	var out []string
	for _, txt := range tt.Texts() {
		if strings.TrimSpace(txt) == "" || seen[txt] {
			continue
		}
		seen[txt] = true
		for _, r := range tt.FindAll(txt) {
			if r.X < -1 || r.X+r.W > winW+1 {
				out = append(out, txt+" @x="+itoa(int(r.X))+" w="+itoa(int(r.W)))
				break
			}
		}
	}
	return out
}

// ⑧ 抽屉直接从侧栏点模块时自动打开（窄屏）；不新增手绘按钮守卫回归另跑。
func TestCosUVDDrawerOpensWhenEnteringModuleSection(t *testing.T) {
	panel := cosUXGuardSetup(t)
	panel.section = cosSecOpsAlerts
	a := &App{}
	cosUXBriefState(&cosPlatformTasks{Day: "2026-12-31", Total: 1, Source: "platform"}, &cosVehicleSummary{Total: 1})
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(390).Height(900).Children(func() {
			a.cosUVDWorkbenchContent(c, panel, themeLightForTest())
		})
	}, 390, 900)
	tt.Frame()
	txt := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(txt, "模块 · 报警") {
		t.Errorf("窄屏从侧栏进入「报警」应自动打开抽屉\n%s", txt)
	}
}
