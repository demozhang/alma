package app

// UP0-02 无人车状态展示合同守卫：9 态中文/语义组/颜色/图标/可访问文本、
// 未知 fallback raw、空值、CSV 单/多状态分离（不与盛包 cosFSLabel/cosFSStatusLabel 混用）、
// 有效状态优先计数（不改写 raw Counts）、默认列表含 dispatched/arrived/异常/未知、
// 落库态诊断与 raw/ID 可复制、审批状态措辞不混用。

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestCosUVDTaskStatusNineStateContract(t *testing.T) {
	p := themeLightForTest()
	type want struct {
		key, label, group, groupLabel, icon, tone string
		terminal, defaultList                     bool
		rank                                      int
		ink                                       ui.Color
	}
	wants := []want{
		{"planned", "待发车", cosUVDStatusGroupPending, "待发", "○", cosUVDStatusToneAmber, false, true, 4, cvIndAmber(p)},
		{"dispatched", "已发车", cosUVDStatusGroupTransit, "已发车", "→", cosUVDStatusTonePrimary, false, true, 3, p.Primary},
		{"enroute", "在途", cosUVDStatusGroupTransit, "在途", "▶", cosUVDStatusTonePrimary, false, true, 0, p.Primary},
		{"arrived", "已到站", cosUVDStatusGroupArrived, "到站待卸", "◆", cosUVDStatusToneAmber, false, true, 1, cvIndAmber(p)},
		{"unloaded", "已卸货", cosUVDStatusGroupUnloaded, "已卸货待收口", "↓", cosUVDStatusTonePrimary, false, true, 5, p.Primary},
		{"completed", "已完成", cosUVDStatusGroupCompleted, "已完成", "✓", cosUVDStatusToneGreen, true, false, 6, cosIndGreen(p)},
		{"settled", "已结算", cosUVDStatusGroupSettled, "已结算", "¥", cosUVDStatusToneGreen, true, false, 7, cosIndGreen(p)},
		{"cancelled", "已取消", cosUVDStatusGroupCancelled, "已取消", "✕", cosUVDStatusToneMuted, true, false, 8, p.MutedForeground},
		{"abnormal", "异常", cosUVDStatusGroupAbnormal, "异常", "⚠", cosUVDStatusToneDestructive, false, true, 2, p.Destructive},
	}
	if len(cosUVDTaskStatusDefs) != 9 {
		t.Fatalf("状态表应为 9 态，got %d", len(cosUVDTaskStatusDefs))
	}
	labels := map[string]string{}
	for _, w := range wants {
		m := cosUVDTaskStatusMetaOf(w.key)
		if m.Key != w.key || m.Label != w.label || m.Group != w.group || m.GroupLabel != w.groupLabel ||
			m.Icon != w.icon || m.Tone != w.tone || m.Terminal != w.terminal ||
			m.DefaultList != w.defaultList || m.Rank != w.rank || m.Raw != w.key {
			t.Fatalf("%s meta = %+v want %+v", w.key, m, w)
		}
		if got := cosUVDTaskStatusLabel(w.key); got != w.label {
			t.Errorf("label(%q)=%q want %q", w.key, got, w.label)
		}
		if got := cosUVDTaskStatusGroup(w.key); got != w.group {
			t.Errorf("group(%q)=%q want %q", w.key, got, w.group)
		}
		if got := cosUVDTaskStatusGroupLabel(w.key); got != w.groupLabel {
			t.Errorf("groupLabel(%q)=%q want %q", w.key, got, w.groupLabel)
		}
		if got := cosUVDTaskStatusIcon(w.key); got != w.icon {
			t.Errorf("icon(%q)=%q want %q", w.key, got, w.icon)
		}
		if got := cosUVDTaskStatusTone(w.key); got != w.tone {
			t.Errorf("tone(%q)=%q want %q", w.key, got, w.tone)
		}
		if got := cosUVDTaskStatusInk(p, w.key); got != w.ink {
			t.Errorf("ink(%q)=%v want %v", w.key, got, w.ink)
		}
		if !cosHumanHasHan(m.Label) {
			t.Errorf("中文标签缺汉字: %q", m.Label)
		}
		for _, r := range m.Label {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				t.Errorf("已知状态标签不应露英文枚举: %q", m.Label)
			}
		}
		if !strings.Contains(m.A11y, "源平台任务状态") || !strings.Contains(m.A11y, w.key) {
			t.Errorf("可访问文本应含源平台归属与 raw: %q", m.A11y)
		}
		if m.Icon == "" {
			t.Errorf("缺图标: %q", w.key)
		}
		if prev, dup := labels[w.label]; dup {
			t.Errorf("中文标签重复: %q = %q / %q", w.label, prev, w.key)
		}
		labels[w.label] = w.key
		if got := cosUVDTaskStatusBadgeText(w.key); got != w.icon+" "+w.label {
			t.Errorf("badge(%q)=%q", w.key, got)
		}
	}
	// 别名 / 大小写归一：canceled 归一到 cancelled；返原接收值 Raw 供诊断。
	if m := cosUVDTaskStatusMetaOf("canceled"); m.Key != "cancelled" || m.Label != "已取消" || m.Raw != "canceled" {
		t.Errorf("canceled alias meta = %+v", m)
	}
	if m := cosUVDTaskStatusMetaOf(" PLANNED "); m.Key != "planned" || m.Label != "待发车" || m.Raw != "PLANNED" {
		t.Errorf("uppercase meta = %+v", m)
	}
	if !cosUVDTaskStatusIsTerminal("settled") || cosUVDTaskStatusIsTerminal("abnormal") {
		t.Error("终态标记不对（completed/cancelled/settled 终态；abnormal 可恢复）")
	}
	// 排序约束：enroute 最先，异常在默认列表靠前，终态在最后；同时保留既有排序测试期望
	// （enroute < planned < completed < cancelled）。
	if cosUVDTaskStatusRank("enroute") >= cosUVDTaskStatusRank("planned") ||
		cosUVDTaskStatusRank("planned") >= cosUVDTaskStatusRank("completed") ||
		cosUVDTaskStatusRank("completed") >= cosUVDTaskStatusRank("cancelled") {
		t.Errorf("rank order 破坏既有排序：%d %d %d %d",
			cosUVDTaskStatusRank("enroute"), cosUVDTaskStatusRank("planned"),
			cosUVDTaskStatusRank("completed"), cosUVDTaskStatusRank("cancelled"))
	}
}

func TestCosUVDTaskStatusUnknownEmptyCSVAndScopeSeparation(t *testing.T) {
	// 未知状态原样 raw（可复制、不丢信息；例：平台旧值 unloading 不在 9 态里）。
	m := cosUVDTaskStatusMetaOf("unloading")
	if m.Label != "unloading" || m.Group != cosUVDStatusGroupUnknown || m.Key != "" || !m.DefaultList ||
		!strings.Contains(m.A11y, "unloading") || m.Icon != "?" {
		t.Fatalf("unknown meta = %+v", m)
	}
	if got := cosUVDTaskStatusLabel("weird"); got != "weird" {
		t.Errorf("unknown label = %q want raw", got)
	}
	if got := cosUVDTaskStatusLabel(""); got != "—" {
		t.Errorf("empty label = %q want —", got)
	}
	if got := cosUVDTaskStatusLabel("   "); got != "—" {
		t.Errorf("blank label = %q want —", got)
	}
	if m := cosUVDTaskStatusMetaOf(""); m.Group != cosUVDStatusGroupUnknown || !strings.Contains(m.A11y, "空") {
		t.Errorf("empty meta = %+v", m)
	}

	// 单状态映射不拆 CSV：CSV 串按未知原样返回；CSV 映射另行逐项映射去重。
	if got := cosUVDTaskStatusLabel("planned,enroute"); got != "planned,enroute" {
		t.Errorf("single mapper must not split CSV, got %q", got)
	}
	csvCases := map[string]string{
		"":                            "—",
		"planned,enroute":             "待发车、在途",
		" planned , arrived ":         "待发车、已到站",
		"planned,planned":             "待发车",
		"planned，abnormal":            "待发车、异常",
		"planned,weird":               "待发车、weird",
		"dispatched,unloaded,settled": "已发车、已卸货、已结算",
		"unloading":                   "unloading",
	}
	for in, want := range csvCases {
		if got := cosUVDTaskStatusCSVLabel(in); got != want {
			t.Errorf("CSV label(%q)=%q want %q", in, got, want)
		}
	}

	// 与盛包履约状态映射分开：SHIPPED 等履约词不是任务状态，不互相翻译。
	if got := cosUVDTaskStatusLabel("SHIPPED"); got != "SHIPPED" {
		t.Errorf("履约状态不应被任务映射翻译，got %q", got)
	}
	if got := cosFSLabel("SHIPPED"); got != "已发货" {
		t.Errorf("盛包 cosFSLabel 不得受影响，got %q", got)
	}
	if got := cosFSStatusLabel("SHIPPED,DELIVERING,DELIVERED"); got != "已发货 / 在途" {
		t.Errorf("盛包 cosFSStatusLabel 不得受影响，got %q", got)
	}
	if got := cosUVDTaskStatusCSVLabel("SHIPPED,DELIVERING"); got != "SHIPPED、DELIVERING" {
		t.Errorf("任务 CSV 映射不应复用履约词典，got %q", got)
	}

	// 待卸语境徽标：completed 绝不写成已卸货。
	unloadCases := map[string]string{
		"arrived":   "到站待卸",
		"completed": "缺卸货确认",
		"unloaded":  "已卸货",
		"abnormal":  "异常",
		"unloading": "unloading",
		"":          "—",
	}
	for in, want := range unloadCases {
		if got := cosUVDTaskUnloadBadge(in); got != want {
			t.Errorf("unload badge(%q)=%q want %q", in, got, want)
		}
	}
	if strings.Contains(cosUVDTaskUnloadBadge("completed"), "已卸货") {
		t.Error("completed 不能显示为已卸货")
	}
}

func TestCosUVDTaskStatusDiagAndCopyText(t *testing.T) {
	tk := cosPlatformTask{
		TaskNo: "DP-261231-001", TaskID: 278499,
		Status: "planned", EffectiveStatus: "enroute",
	}
	if got := cosUVDTaskStatusDiagLine(tk); got != "落库状态：待发车" {
		t.Errorf("diag = %q want 落库状态：待发车", got)
	}
	copyText := cosUVDTaskCopyText(tk)
	for _, want := range []string{"任务号 DP-261231-001", "任务ID 278499", "源平台落库状态 待发车（planned）", "有效状态 在途（enroute）"} {
		if !strings.Contains(copyText, want) {
			t.Errorf("copy text 缺 %q：%q", want, copyText)
		}
	}
	// 一致 / canceled 别名不噪。
	if got := cosUVDTaskStatusDiagLine(cosPlatformTask{TaskNo: "A", Status: "arrived", EffectiveStatus: "arrived"}); got != "" {
		t.Errorf("same status diag = %q want empty", got)
	}
	if got := cosUVDTaskStatusDiagLine(cosPlatformTask{TaskNo: "B", Status: "canceled", EffectiveStatus: "cancelled"}); got != "" {
		t.Errorf("canceled alias diag = %q want empty", got)
	}
	// 有效态缺失：以落库态为准，不报差异。
	if got := cosUVDTaskStatusDiagLine(cosPlatformTask{TaskNo: "C", Status: "dispatched"}); got != "" {
		t.Errorf("empty effective diag = %q want empty", got)
	}
	// 未知 raw 原样保留在标签/复制文案。
	unk := cosPlatformTask{TaskNo: "X-1", TaskID: 7, Status: "weird"}
	if got := cosUVDTaskStatusLabel(unk.Status); got != "weird" {
		t.Errorf("unknown label = %q", got)
	}
	if got := cosUVDTaskCopyText(unk); !strings.Contains(got, "源平台落库状态 weird") || !strings.Contains(got, "任务ID 7") {
		t.Errorf("unknown copy text = %q", got)
	}
	if got := cosUVDTaskEffectiveStatus(cosPlatformTask{Status: "planned", EffectiveStatus: "enroute"}); got != "enroute" {
		t.Errorf("effective = %q", got)
	}
	if got := cosUVDTaskEffectiveStatus(cosPlatformTask{Status: "planned"}); got != "planned" {
		t.Errorf("effective fallback = %q", got)
	}
}

func TestCosUVDTaskDisplayCountsEffectiveBasisNoMutation(t *testing.T) {
	tasks := &cosPlatformTasks{
		Total: 98,
		Counts: map[string]int{
			"planned": 5, "enroute": 2, "completed": 80, "cancelled": 10, "arrived": 1,
		},
		EffectiveCounts: map[string]int{
			"planned": 4, "dispatched": 1, "enroute": 3, "arrived": 2, "completed": 78, "cancelled": 10,
		},
	}
	counts, usedEff := cosUVDTaskDisplayCounts(tasks)
	if !usedEff {
		t.Fatal("有 effective_counts 时应优先用有效状态计数")
	}
	if counts["planned"] != 4 || counts["dispatched"] != 1 || counts["enroute"] != 3 || counts["arrived"] != 2 || counts["completed"] != 78 {
		t.Fatalf("effective counts = %+v", counts)
	}
	if cosUVDTaskStatusCount(counts, "cancelled") != 10 || cosUVDTaskStatusCount(counts, "canceled") != 10 {
		t.Errorf("cancelled count = %d", cosUVDTaskStatusCount(counts, "cancelled"))
	}
	if got := cosUVDTaskActiveCount(counts); got != 4+1+3+2 {
		t.Errorf("active count = %d want 10（待发+已发+在途+到站）", got)
	}
	if got := cosUVDTaskUnknownCount(counts); got != 0 {
		t.Errorf("unknown count = %d want 0", got)
	}
	// 绝不改写调用方 raw Counts / effective_counts。
	if tasks.Counts["planned"] != 5 || tasks.Counts["completed"] != 80 || tasks.Counts["arrived"] != 1 {
		t.Errorf("raw Counts 被改写：%+v", tasks.Counts)
	}
	if tasks.EffectiveCounts["planned"] != 4 || tasks.EffectiveCounts["completed"] != 78 {
		t.Errorf("EffectiveCounts 被改写：%+v", tasks.EffectiveCounts)
	}
	basis := cosUVDTaskCountsBasis(tasks)
	for _, want := range []string{"按平台最新状态", "待发车 5→4", "已完成 80→78", "已到站 1→2"} {
		if !strings.Contains(basis, want) {
			t.Errorf("basis 缺 %q：%q", want, basis)
		}
	}
	if strings.Contains(basis, "effective_status") {
		t.Errorf("主文案不应露英文字段名：%q", basis)
	}

	// 旧后端无 effective_counts：如实说明按落库状态统计并退回 counts。
	rawOnly := &cosPlatformTasks{Total: 3, Counts: map[string]int{"planned": 2, "completed": 1}}
	c2, used2 := cosUVDTaskDisplayCounts(rawOnly)
	if used2 || c2["planned"] != 2 || c2["completed"] != 1 {
		t.Fatalf("raw fallback counts = %+v used=%v", c2, used2)
	}
	if b := cosUVDTaskCountsBasis(rawOnly); !strings.Contains(b, "按平台记录的状态") {
		t.Errorf("raw basis = %q", b)
	}
	if b := cosUVDTaskCountsBasis(&cosPlatformTasks{Total: 2, Counts: map[string]int{"planned": 1, "enroute": 1}, EffectiveCounts: map[string]int{"planned": 1, "enroute": 1}}); !strings.Contains(b, "按平台最新状态") || strings.Contains(b, "不同") {
		t.Errorf("same counts basis = %q", b)
	}

	// 未知计数（旧枚举 unloading）不丢：计入未知与进行中。
	unk := &cosPlatformTasks{Total: 2, EffectiveCounts: map[string]int{"completed": 1, "unloading": 1}}
	uc, _ := cosUVDTaskDisplayCounts(unk)
	if cosUVDTaskUnknownCount(uc) != 1 || cosUVDTaskActiveCount(uc) != 1 {
		t.Errorf("unknown counts: unknown=%d active=%d", cosUVDTaskUnknownCount(uc), cosUVDTaskActiveCount(uc))
	}
}

func TestCosActiveTasksAndSearchCoverActiveNineStates(t *testing.T) {
	items := []cosPlatformTask{
		{TaskNo: "T-completed", Status: "completed"},
		{TaskNo: "T-cancelled", Status: "cancelled"},
		{TaskNo: "T-settled", Status: "settled"},
		{TaskNo: "T-planned", Status: "planned", PlannedDepartAt: "2026-12-31T09:00:00+08:00"},
		{TaskNo: "T-dispatched", Status: "dispatched", PlannedDepartAt: "2026-12-31T08:00:00+08:00"},
		{TaskNo: "T-enroute", Status: "enroute", PlannedDepartAt: "2026-12-31T10:00:00+08:00"},
		{TaskNo: "T-arrived", Status: "arrived", PlannedDepartAt: "2026-12-31T11:00:00+08:00"},
		{TaskNo: "T-unloaded", Status: "unloaded", PlannedDepartAt: "2026-12-31T12:00:00+08:00"},
		{TaskNo: "T-abnormal", Status: "abnormal", PlannedDepartAt: "2026-12-31T07:00:00+08:00"},
		{TaskNo: "T-unknown", Status: "weird", PlannedDepartAt: "2026-12-31T13:00:00+08:00"},
		{TaskNo: "T-raw-arrived-eff-completed", Status: "arrived", EffectiveStatus: "completed", PlannedDepartAt: "2026-12-31T14:00:00+08:00"},
	}
	got := cosActiveTasks(items, 20)
	gotNos := make([]string, 0, len(got))
	for _, tk := range got {
		gotNos = append(gotNos, tk.TaskNo)
	}
	wantNos := []string{
		"T-enroute", "T-arrived", "T-abnormal", "T-dispatched", "T-planned", "T-unloaded", "T-unknown",
	}
	if strings.Join(gotNos, ",") != strings.Join(wantNos, ",") {
		t.Fatalf("active order = %v want %v", gotNos, wantNos)
	}
	// 有效态是 completed 的到达任务不进默认列表（以有效态为准，进搜索）。
	for _, tk := range got {
		if tk.TaskNo == "T-raw-arrived-eff-completed" {
			t.Fatal("有效态 completed 的任务不应进默认进行中列表")
		}
	}

	// 搜索覆盖 9 态中文（含新增中文标签）+ 未知 raw + 分组标签。
	searchItems := []cosPlatformTask{
		{TaskNo: "S-planned", Status: "planned", Origin: "匹配词"},
		{TaskNo: "S-disp", Status: "dispatched", Origin: "匹配词"},
		{TaskNo: "S-enroute", Status: "enroute", Origin: "匹配词"},
		{TaskNo: "S-arrived", Status: "arrived", Origin: "匹配词"},
		{TaskNo: "S-unloaded", Status: "unloaded", Origin: "匹配词"},
		{TaskNo: "S-completed", Status: "completed", Origin: "匹配词"},
		{TaskNo: "S-settled", Status: "settled", Origin: "匹配词"},
		{TaskNo: "S-cancelled", Status: "cancelled", Origin: "匹配词"},
		{TaskNo: "S-abnormal", Status: "abnormal", Origin: "匹配词"},
		{TaskNo: "S-weird", Status: "weird", Origin: "匹配词"},
	}
	checks := map[string][]string{
		"待发车":   {"S-planned"},
		"已发车":   {"S-disp"},
		"已到站":   {"S-arrived"},
		"到站待卸":  {"S-arrived"},
		"已卸货":   {"S-unloaded"},
		"已结算":   {"S-settled"},
		"异常":    {"S-abnormal"},
		"weird": {"S-weird"},
	}
	for q, want := range checks {
		matched := cosSearchTasks(searchItems, q)
		gotN := make([]string, 0, len(matched))
		for _, m := range matched {
			gotN = append(gotN, m.TaskNo)
		}
		if strings.Join(gotN, ",") != strings.Join(want, ",") {
			t.Errorf("search(%q)=%v want %v", q, gotN, want)
		}
	}
}

func TestCosUnmannedBriefRendersNineStatesUnknownDiagAndBasis(t *testing.T) {
	oldUnmanned, oldAlerts, oldOps := cosUnmannedSt, cosOpsAlertsSt, cosOpsSt
	t.Cleanup(func() { cosUnmannedSt, cosOpsAlertsSt, cosOpsSt = oldUnmanned, oldAlerts, oldOps })
	items := []cosPlatformTask{
		{TaskNo: "DP-1", TaskID: 101, Status: "planned", EffectiveStatus: "enroute", Origin: "状态", Dest: "B", PlateNo: "鲁B1"},
		{TaskNo: "DP-2", TaskID: 102, Status: "dispatched", EffectiveStatus: "dispatched", Origin: "状态", Dest: "B"},
		{TaskNo: "DP-3", TaskID: 103, Status: "enroute", EffectiveStatus: "enroute", Origin: "状态", Dest: "B"},
		{TaskNo: "DP-4", TaskID: 104, Status: "arrived", EffectiveStatus: "arrived", Origin: "状态", Dest: "B"},
		{TaskNo: "DP-5", TaskID: 105, Status: "unloaded", EffectiveStatus: "unloaded", Origin: "状态", Dest: "B"},
		{TaskNo: "DP-6", TaskID: 106, Status: "completed", EffectiveStatus: "completed", Origin: "状态", Dest: "B"},
		{TaskNo: "DP-7", TaskID: 107, Status: "settled", EffectiveStatus: "settled", Origin: "状态", Dest: "B"},
		{TaskNo: "DP-8", TaskID: 108, Status: "cancelled", EffectiveStatus: "cancelled", Origin: "状态", Dest: "B"},
		{TaskNo: "DP-9", TaskID: 109, Status: "abnormal", EffectiveStatus: "abnormal", Origin: "状态", Dest: "B"},
		{TaskNo: "DP-10", TaskID: 110, Status: "weird", EffectiveStatus: "weird", Origin: "状态", Dest: "B"},
	}
	cosUnmannedSt = &cosUnmannedState{
		tenant: "TEN-X",
		tasks: &cosPlatformTasks{
			Day: "2026-12-31", Total: 10,
			Counts:          map[string]int{"planned": 2, "enroute": 1, "arrived": 1, "completed": 4, "cancelled": 2},
			EffectiveCounts: map[string]int{"planned": 1, "dispatched": 1, "enroute": 2, "arrived": 1, "unloaded": 1, "completed": 1, "settled": 1, "cancelled": 1, "abnormal": 1, "weird": 1},
			Items:           items, Source: "platform",
		},
		veh: &cosVehicleSummary{Total: 1, Counts: map[string]int{"online": 1}},
	}
	cosOpsAlertsSt = &cosOpsAlertsState{tenant: "TEN-X", data: &cosOpsAlerts{}, at: time.Now()}
	cosOpsSt = &cosOpsState{tenant: "TEN-X", openSet: true}
	panel := cosB1Panel()
	a := &App{}

	render := func() string {
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1100).Height(4000).Children(func() {
				a.cosUnmannedBriefContent(c, panel, themeLightForTest())
			})
		}, 1120, 4020)
		tt.Frame()
		return strings.Join(tt.Texts(), "\n")
	}

	// 1) 默认「进行中与待发」：含 6 个非终态 + 未知（不藏），不含已完成/已取消/已结算；
	//    有效态 enroute 为主，落库态以中文小字诊断；口径与图例可见；顶部用有效计数。
	texts := render()
	for _, want := range []string{
		"进行中与待发任务 · 7 条（今日共 10）",
		"待发车", "已发车", "在途", "已到站", "已卸货", "异常", "weird",
		"落库状态：待发车",
		"平台标记已完成 1 · 已取消 1",
		"统计方式：按平台最新状态",
		"与平台原始记录不同",
		"状态口径：源平台任务状态",
		"「已完成」≠「已卸货」",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("今日运营默认视图缺 %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{"DP-6", "DP-7", "DP-8"} {
		if strings.Contains(texts, bad) {
			t.Errorf("默认进行中列表不应出现终态任务 %q\n%s", bad, texts)
		}
	}
	// 可访问文本必须带源平台归属与 raw（不只靠颜色）；可见标签是中文。
	if !strings.Contains(texts, "源平台任务状态：在途（enroute）") || !strings.Contains(texts, "▶ 在途") {
		t.Errorf("状态徽标缺可访问文本/中文+图标\n%s", texts)
	}
	for _, line := range strings.Split(texts, "\n") {
		switch strings.TrimSpace(line) {
		case "planned", "dispatched", "enroute", "arrived", "unloaded", "completed", "settled", "cancelled", "abnormal":
			t.Errorf("已知状态不应把英文 raw 当可见标签：%q", line)
		}
	}

	// 2) 搜索命中全部 10 条：9 态中文标签全部出现 + 未知 raw 可见；不是把 raw 英文当标签。
	cosUnmannedSt.search = "状态"
	all := render()
	for _, want := range []string{
		"今日任务 · 匹配 10 条（今日共 10）",
		"待发车", "已发车", "在途", "已到站", "已卸货", "已完成", "已结算", "已取消", "异常", "weird",
		"DP-1", "DP-10",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("搜索全量缺 %q\n%s", want, all)
		}
	}
	for _, line := range strings.Split(all, "\n") {
		switch strings.TrimSpace(line) {
		case "planned", "dispatched", "enroute", "arrived", "unloaded", "completed", "settled", "cancelled", "abnormal":
			t.Errorf("已知状态不应把英文 raw 当可见标签：%q", line)
		}
	}
}

func TestCosUnmannedBriefTaskCopyButtonCopiesRawAndID(t *testing.T) {
	oldUnmanned, oldAlerts, oldOps := cosUnmannedSt, cosOpsAlertsSt, cosOpsSt
	t.Cleanup(func() { cosUnmannedSt, cosOpsAlertsSt, cosOpsSt = oldUnmanned, oldAlerts, oldOps })
	cosUnmannedSt = &cosUnmannedState{
		tenant: "TEN-X",
		tasks: &cosPlatformTasks{
			Day: "2026-12-31", Total: 1, Counts: map[string]int{"planned": 1},
			Items:  []cosPlatformTask{{TaskNo: "DP-COPY-1", TaskID: 278499, Status: "planned", EffectiveStatus: "enroute", Origin: "状态", Dest: "B"}},
			Source: "platform",
		},
		veh:    &cosVehicleSummary{Total: 1, Counts: map[string]int{"online": 1}},
		search: "DP-COPY-1",
	}
	cosOpsAlertsSt = &cosOpsAlertsState{tenant: "TEN-X", data: &cosOpsAlerts{}, at: time.Now()}
	cosOpsSt = &cosOpsState{tenant: "TEN-X", openSet: true}
	cosListTextPrev = map[*string]string{}
	panel := cosB1Panel()
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(1600).Children(func() {
			a.cosUnmannedBriefContent(c, panel, themeLightForTest())
		})
	}, 1120, 1620)
	tt.Frame()
	rects := cosUXDistinctCenters(tt.FindAll("复制"))
	if len(rects) == 0 {
		t.Fatalf("任务行应有复制按钮：%s", strings.Join(tt.Texts(), "\n"))
	}
	tt.ClickAt(rects[0].X+rects[0].W/2, rects[0].Y+rects[0].H/2)
	tt.Frame()
	got := tt.Clipboard()
	for _, want := range []string{"任务号 DP-COPY-1", "任务ID 278499", "源平台落库状态 待发车（planned）", "有效状态 在途（enroute）"} {
		if !strings.Contains(got, want) {
			t.Errorf("剪贴板缺 %q：%q", want, got)
		}
	}
}

func TestCosUnmannedDailyStatsNoMutationAndEffectiveCounts(t *testing.T) {
	tasks := &cosPlatformTasks{
		Total: 12,
		Counts: map[string]int{
			"completed": 6, "cancelled": 2, "planned": 3, "enroute": 1,
		},
		EffectiveCounts: map[string]int{
			"completed": 5, "cancelled": 2, "planned": 2, "dispatched": 1, "enroute": 1, "arrived": 1,
		},
		Items: []cosPlatformTask{
			{TaskNo: "T1", Status: "arrived"},
			{TaskNo: "T2", Status: "arrived", UnloadedAt: "2026-12-31T10:00:00+08:00"},
		},
	}
	st := cosUnmannedDailyStats(tasks, &cosVehicleSummary{Total: 1, Counts: map[string]int{"online": 1}})
	if !st.UsesEffective || st.Completed != 5 || st.Cancelled != 2 || st.Planned != 2 || st.Dispatched != 1 || st.Enroute != 1 || st.Arrived != 1 || st.PendingUnload != 1 {
		t.Fatalf("effective stats = %+v", st)
	}
	if tasks.Counts["completed"] != 6 || tasks.Counts["planned"] != 3 || tasks.Counts["enroute"] != 1 {
		t.Fatalf("raw Counts 被 stats 改写：%+v", tasks.Counts)
	}
	if tasks.EffectiveCounts["completed"] != 5 || tasks.EffectiveCounts["planned"] != 2 {
		t.Fatalf("EffectiveCounts 被 stats 改写：%+v", tasks.EffectiveCounts)
	}
	d := &cosMyWorkData{Scope: "unmanned", UnmannedTasks: tasks, UnmannedVeh: &cosVehicleSummary{Total: 1}}
	joined := ""
	for _, sg := range cosWorkSuggestions(d) {
		joined += sg.Title + " " + sg.Detail + "\n"
	}
	if strings.Contains(joined, "计划中") {
		t.Errorf("建议文案不应再用旧词「计划中」：\n%s", joined)
	}
	if !strings.Contains(joined, "待发车") {
		t.Errorf("建议文案应使用统一状态词「待发车」：\n%s", joined)
	}
	// 异常任务应有专门建议。
	ab := &cosPlatformTasks{Total: 1, Counts: map[string]int{"abnormal": 1}}
	joinedAb := ""
	for _, sg := range cosWorkSuggestions(&cosMyWorkData{Scope: "unmanned", UnmannedTasks: ab}) {
		joinedAb += sg.Title + " " + sg.Detail + "\n"
	}
	if !strings.Contains(joinedAb, "异常") {
		t.Errorf("异常任务应进入今日异常建议：\n%s", joinedAb)
	}
}

func TestCosPlanStatusUsesNineStateContract(t *testing.T) {
	cases := []struct {
		name string
		row  cosPlanTaskRow
		want string
	}{
		{"落库优先于旧投影(unloaded)", cosPlanTaskRow{Status: "unloaded", SurfaceStatusLabel: "已完成"}, "已卸货"},
		{"落库优先于旧投影(settled)", cosPlanTaskRow{Status: "settled", SurfaceStatusLabel: "已完成"}, "已结算"},
		{"落库优先于旧投影(abnormal)", cosPlanTaskRow{Status: "abnormal", SurfaceStatusLabel: "待发"}, "异常"},
		{"新 9 态(dispatched)", cosPlanTaskRow{Status: "dispatched"}, "已发车"},
		{"新 9 态(arrived)", cosPlanTaskRow{Status: "arrived"}, "已到站"},
		{"未知原样 raw", cosPlanTaskRow{Status: "weird"}, "weird"},
		{"仅 surface_status 英文码→中文", cosPlanTaskRow{SurfaceStatus: "awaiting_unload"}, "待卸"},
		{"仅 surface_status_label 中文原样", cosPlanTaskRow{SurfaceStatusLabel: "已记录发车"}, "已记录发车"},
		{"仅有 surface_status 未知原样", cosPlanTaskRow{SurfaceStatus: "mystery"}, "mystery"},
		{"空", cosPlanTaskRow{}, ""},
	}
	for _, tc := range cases {
		if got := cosPlanStatusLabel(tc.row); got != tc.want {
			t.Errorf("%s: cosPlanStatusLabel = %q want %q", tc.name, got, tc.want)
		}
	}
	row := cosPlanTaskRow{TaskNo: "DP-1", TaskID: 88, Status: "abnormal", SurfaceStatusLabel: "待发"}
	cp := cosPlanTaskCopyText(row)
	for _, want := range []string{"任务号 DP-1", "任务ID 88", "源平台落库状态 异常（abnormal）", "平台汇总视图 待发"} {
		if !strings.Contains(cp, want) {
			t.Errorf("plan copy 缺 %q：%q", want, cp)
		}
	}
	// 渲染：异常落库态显示中文徽标 + 平台汇总视图小字（不拿旧投影盖掉）。
	old := cosplanSt
	cosplanSt = &cosplanState{}
	t.Cleanup(func() { cosplanSt = old })
	panel := cosB1Panel()
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(480).Height(400).Children(func() {
			a.cosPlanRowCard(c, panel, themeLightForTest(), row, &cosplanState{})
		})
	}, 500, 420)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"DP-1", "⚠ 异常", "平台汇总视图：待发", "源平台任务状态：异常（abnormal）"} {
		if !strings.Contains(texts, want) {
			t.Errorf("plan row render 缺 %q\n%s", want, texts)
		}
	}
}

func TestCosOpsPlanTaskCopyTextAndApprovalWording(t *testing.T) {
	r := cosOpsPlanRow{TaskID: 7, TaskNo: "DP-7", Status: "arrived", SurfaceStatusLabel: "待卸"}
	cp := cosOpsPlanTaskCopyText(r)
	for _, want := range []string{"任务号 DP-7", "任务ID 7", "源平台落库状态 已到站（arrived）", "平台汇总视图 待卸"} {
		if !strings.Contains(cp, want) {
			t.Errorf("ops plan copy 缺 %q：%q", want, cp)
		}
	}
	if got := cosGroupSwapApprovalStatusText("pending"); got != "待审批" {
		t.Errorf("approval status pending = %q", got)
	}
	line := cosGroupSwapResultLine(&cosGroupSwapSubmitResp{
		Status: "pending", ApprovalID: "APV-9", IdempotentReplay: true, HumanModified: true, RevisedFrom: "APV-1",
	})
	for _, want := range []string{"审批状态=待审批", "审批号=APV-9", "幂等重放", "人工修改", "原审批 APV-1"} {
		if !strings.Contains(line, want) {
			t.Errorf("approval result line 缺 %q：%q", want, line)
		}
	}
	for _, bad := range []string{"status=", "approval_id=", "pending"} {
		if strings.Contains(line, bad) {
			t.Errorf("审批结果不应露英文/字段名 %q：%q", bad, line)
		}
	}
	unk := cosGroupSwapApprovalStatusText("weird")
	if strings.Contains(unk, "weird") || !cosHumanHasHan(unk) {
		t.Errorf("未知审批状态应给中文兜底，got %q", unk)
	}
	if got := cosGroupSwapResultLine(nil); got != "" {
		t.Errorf("nil result line = %q", got)
	}
}

func TestCosUVDUnloadCopyTextAndBadge(t *testing.T) {
	x := cosOpsPendingUnload{
		TaskID: float64(301), TaskNo: "T-ORIG", ConfirmTaskID: float64(302), ConfirmTaskNo: "T-CONF",
		Status: "arrived", Proxy: true,
	}
	got := cosUVDUnloadCopyText(x)
	for _, want := range []string{"任务号 T-CONF", "任务ID 302", "源平台落库状态 已到站（arrived）", "原任务号 T-ORIG"} {
		if !strings.Contains(got, want) {
			t.Errorf("unload copy 缺 %q：%q", want, got)
		}
	}
	if got := cosUVDTaskIDText(nil); got != "" {
		t.Errorf("nil task id = %q", got)
	}
	if got := cosUVDTaskIDText(float64(0)); got != "" {
		t.Errorf("zero task id = %q", got)
	}
	if got := cosUVDTaskIDText(float64(278499)); got != "278499" {
		t.Errorf("float task id = %q", got)
	}
	if got := cosUVDTaskIDText("abc"); got != "abc" {
		t.Errorf("string task id = %q", got)
	}
	// 未知 raw 在待卸复制文案里原样保留。
	x.Status = "unloading"
	if got := cosUVDUnloadCopyText(x); !strings.Contains(got, "unloading") {
		t.Errorf("unknown raw 丢失：%q", got)
	}
	_ = fmt.Sprintf("%v", x)
}
