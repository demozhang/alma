package app

// 任务生成单入口/UI 测试：
//   - cosWBSend 预筛命中 → 异步 parse → 预填 7 站 15 台并拦截 AI；手动「识别群消息」兜底
//   - parse 失败/无结果 → 恢复输入 + 同文再次发送照常走 AI（不丢消息）；viewer 不拦截
//   - 车辆改选（阻塞/超限车警示 + 不指定待调车）、二次确认、进度文案（ui.Tester）

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// cosTaskFormPostQueue 模拟生产 cosMutateState 的异步入队：事件处理器先同步返回，
// 回调稍后才在主线程落定（测试里由 drain 在测试 goroutine 执行）。
type cosTaskFormPostQueue struct {
	mu  sync.Mutex
	fns []func()
}

func (q *cosTaskFormPostQueue) post(fn func()) {
	q.mu.Lock()
	q.fns = append(q.fns, fn)
	q.mu.Unlock()
}

func (q *cosTaskFormPostQueue) pending() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.fns)
}

func (q *cosTaskFormPostQueue) drain() int {
	q.mu.Lock()
	fns := q.fns
	q.fns = nil
	q.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
	return len(fns)
}

func cosTaskFormTestHasChatText(wb *cosWBState, text string) bool {
	if wb == nil {
		return false
	}
	for _, msgs := range wb.chat {
		for _, m := range msgs {
			if m.Text == text {
				return true
			}
		}
	}
	return false
}

func cosTaskFormTestHasAssistant(wb *cosWBState, contains string) bool {
	if wb == nil {
		return false
	}
	for _, msgs := range wb.chat {
		for _, m := range msgs {
			if m.Role == "assistant" && strings.Contains(m.Text, contains) {
				return true
			}
		}
	}
	return false
}

func TestCosTaskFormParseInterceptPrefillAndManualFallback(t *testing.T) {
	cosTaskFormTestReset(t)
	f := newCosTaskFormFixture(t)
	panel := f.panel("ops")
	a := &App{}
	_, wb := cosTaskFormWBGlobals(t)
	booking := "FN4 辆 Z036 来3辆 BH来3辆。BE来1辆，Z070 来1辆 BG来2辆，Z065来1辆"
	if !cosTaskFormPrefilter(booking) {
		t.Fatal("测试前提：7 站叫车消息应命中本地预筛")
	}
	wb.input = booking
	if !a.cosWBSend(panel, booking) {
		t.Fatal("预筛命中应拦截本次 AI 发送（返回 true）")
	}
	wb.input = "" // 模拟 Enter 处理器在返回 true 后清空输入框
	cosTaskFormWait(t, "解析预填完成", func() bool {
		st := cosTaskFormGet()
		return st.open && !st.parsing && st.parsed != nil && st.parseErr == ""
	})
	st := cosTaskFormGet()
	cosTaskFormWait(t, "站点目录加载", func() bool { return st.catalog != nil && !st.catalogLoading })
	if f.countCalls("POST", "/chat/stream") != 0 {
		t.Fatalf("命中叫车消息不应把原文发给 AI：chat/stream=%d", f.countCalls("POST", "/chat/stream"))
	}
	if cosTaskFormTestHasChatText(wb, booking) {
		t.Fatalf("不应把叫车消息写进会话")
	}
	parseCalls := f.callsTo("POST", "/transport/task-form/parse")
	if len(parseCalls) != 1 || cosTaskFormStr(parseCalls[0].Body, "text") != booking {
		t.Fatalf("parse 请求应带原文：%+v", parseCalls)
	}
	if st.text != booking {
		t.Errorf("表单应保留原文：%q", st.text)
	}
	if st.origin != "316DA" {
		t.Errorf("起点默认 316DA，got %q", st.origin)
	}
	wantSites := []string{"316FN", "316Z036", "316BH", "316BE", "316Z070", "316BG", "316Z065"}
	wantQty := []int{4, 3, 3, 1, 1, 2, 1}
	if len(st.rows) != len(wantSites) {
		t.Fatalf("预填行数 = %d，want %d：%+v", len(st.rows), len(wantSites), st.rows)
	}
	total := 0
	for i, r := range st.rows {
		if r.Site != wantSites[i] || r.Quantity != wantQty[i] {
			t.Errorf("第 %d 行 = (%s,%d)，want (%s,%d)", i+1, r.Site, r.Quantity, wantSites[i], wantQty[i])
		}
		total += r.Quantity
	}
	if total != 15 {
		t.Errorf("合计 = %d，want 15", total)
	}
	if st.vehicleModel != "X6" {
		t.Errorf("默认车型应选 fleet_count 最大的可报价 X6，got %q", st.vehicleModel)
	}
	if st.billable != true || st.orderType != "临时需求" {
		t.Errorf("默认计费/单类型不对：billable=%v orderType=%q", st.billable, st.orderType)
	}
	if st.plan != nil || st.batchID != "" {
		t.Errorf("预填后不应有旧 plan/batch")
	}

	// 渲染：预填 7 站数量、无到达时间输入、预览按钮、warnings/notes 不隐藏
	tt := cosTaskFormTestTester(t, a, panel, 1200, 2200)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"任务生成单", "已识别 7 站共 15 台", "解析类型：多站叫车",
		"提醒：316FN 无历史均距，按坐标估算（非实测）", "说明：测试解析说明",
		"316DA 顺丰速运（花园道店）",
		"316FN 顺丰速运（后屯店）", "316Z036 顺丰速运（永清分店）", "316BH 顺丰速运（北昌新苑店）",
		"316BE 顺丰速运（东湾分店）", "316Z070 顺丰速运（杨税务1店）",
		"316BG 顺丰速运（固安分店）", "316Z065 顺丰速运（永清同场营业分店）",
		"4 台", "3 台", "2 台", "1 台",
		"X6 · 15 台 · 已选", "计费：开",
		"临时需求", "计划需求", "测算并生成预览", "添加终点", "识别",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("预填浮层缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "到达时间由后端按路程测算") {
		t.Errorf("测算口径默认应收起，不铺在表单上")
	}
	// 到达时间不可手填：不存在「到达时间」输入框标签/占位符
	for _, tx := range tt.Texts() {
		if tx == "到达时间" || tx == "输入到达时间" || strings.Contains(tx, "到达时间（") && strings.Contains(tx, "输入") {
			t.Errorf("不应出现到达时间输入框：%q", tx)
		}
	}

	// 表单内「识别」兜底：改文本后点识别，解析结果重新预填（不丢原文）
	st.text = "DA来三个无人车"
	tt.Frame()
	if err := tt.Click("识别"); err != nil {
		t.Fatalf("点击识别失败：%v", err)
	}
	cosTaskFormWait(t, "手动识别完成", func() bool {
		return f.countCalls("POST", "/transport/task-form/parse") == 2 && !st.parsing
	})
	if st.parseErr != "" {
		t.Errorf("手动识别失败：%s", st.parseErr)
	}
	lastParse := f.callsTo("POST", "/transport/task-form/parse")
	if got := cosTaskFormStr(lastParse[len(lastParse)-1].Body, "text"); got != "DA来三个无人车" {
		t.Errorf("手动识别应发送当前文本，got %q", got)
	}
}

func TestCosTaskFormParseFailureRestoresInputAndFallsBackToAI(t *testing.T) {
	cases := []struct {
		name   string
		status int
		raw    string
		want   string
	}{
		{"http_500", 500, "", "解析服务暂不可用"},
		{"empty_result", 0, `{"kind":"unknown","requests":[],"origin":null,"warnings":["未识别为叫车"],"unresolved":["FN"],"note":""}`, "未识别出可建单的站点/数量"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cosTaskFormTestReset(t)
			f := newCosTaskFormFixture(t)
			if tc.status != 0 {
				f.parseStatus = tc.status
			}
			if tc.raw != "" {
				f.parseOverride = tc.raw
			}
			panel := f.panel("ops")
			q := &cosTaskFormPostQueue{}
			a := &App{post: q.post}
			_, wb := cosTaskFormWBGlobals(t)
			booking := "DA来三个无人车"
			wb.input = booking
			if !a.cosWBSend(panel, booking) {
				t.Fatal("预筛命中应先拦截并尝试解析")
			}
			// 模拟 Enter 处理器同步清空输入；解析回调此时还没在主线程落定（生产语义）
			wb.input = ""
			cosTaskFormWait(t, "解析失败回调入队", func() bool { return q.pending() > 0 })
			q.drain()
			a.post = nil
			st := cosTaskFormGet()
			if st.parsing || st.parseErr == "" {
				t.Fatalf("解析失败回调执行后应落定：parsing=%v parseErr=%q", st.parsing, st.parseErr)
			}
			if !strings.Contains(st.parseErr, tc.want) {
				t.Errorf("parseErr = %q，want 含 %q", st.parseErr, tc.want)
			}
			if wb.input != booking {
				t.Errorf("解析失败必须恢复用户输入：input=%q，want %q", wb.input, booking)
			}
			if !strings.Contains(wb.attachErr, "已恢复输入") {
				t.Errorf("应提示已恢复输入：%q", wb.attachErr)
			}
			if st.open {
				t.Errorf("自动弹出的浮层在解析失败后应收起")
			}
			if st.parsed != nil {
				t.Errorf("失败时不应预填解析结果")
			}
			if f.countCalls("POST", "/chat/stream") != 0 {
				t.Errorf("解析失败不能擅自把消息发给 AI（等用户确认/再发）")
			}
			// 同文再次 Enter：绕过预筛，照常发送 AI，不重复 parse
			// （cosWBSend 正常发送也返回 true，所以这里用真实调用计数判定走了 AI）
			a.cosWBSend(panel, booking)
			cosTaskFormWait(t, "AI 发送完成", func() bool { return !wb.busy && cosTaskFormTestHasAssistant(wb, "普通问答照常回复") })
			if f.countCalls("POST", "/chat/stream") != 1 {
				t.Errorf("chat/stream 调用数 = %d，want 1", f.countCalls("POST", "/chat/stream"))
			}
			if f.countCalls("POST", "/transport/task-form/parse") != 1 {
				t.Errorf("回退 AI 后不应再次调用 parse：%d", f.countCalls("POST", "/transport/task-form/parse"))
			}
		})
	}
}

func TestCosTaskFormViewerNotIntercepted(t *testing.T) {
	cosTaskFormTestReset(t)
	f := newCosTaskFormFixture(t)
	panel := f.panel("viewer")
	a := &App{}
	_, wb := cosTaskFormWBGlobals(t)
	if cosTaskFormCanUse(panel) {
		t.Fatal("viewer 不具备建单权限")
	}
	booking := "DA来三个无人车"
	a.cosWBSend(panel, booking)
	cosTaskFormWait(t, "viewer 消息照常发 AI", func() bool { return !wb.busy && cosTaskFormTestHasAssistant(wb, "普通问答照常回复") })
	if cosTaskFormGet().open {
		t.Error("viewer 不应打开任务生成单")
	}
	if f.countCalls("POST", "/transport/task-form/parse") != 0 {
		t.Errorf("viewer 不应调用 parse")
	}
	if f.countCalls("POST", "/chat/stream") != 1 {
		t.Errorf("viewer 消息应照常发 AI：chat/stream=%d", f.countCalls("POST", "/chat/stream"))
	}
}

func TestCosTaskFormVehicleOverrideConfirmAndProgress(t *testing.T) {
	cosTaskFormTestReset(t)
	f := newCosTaskFormFixture(t)
	panel := f.panel("ops")
	a := &App{}
	st := cosTaskFormSeedForm(t, a, panel, []cosTaskFormRow{{Site: "316FN", Quantity: 2}})
	a.cosTaskFormPlanRun(panel)
	cosTaskFormWait(t, "测算完成", func() bool { return st.plan != nil && !st.planLoading })
	if len(st.plan.Units) != 2 {
		t.Fatalf("units = %d，want 2", len(st.plan.Units))
	}
	tt := cosTaskFormTestTester(t, a, panel, 1200, 1800)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"2 台 · X6 · ", "出发", "改选 #01", "改选 #02", "里程 · 预计到达"} {
		if !strings.Contains(texts, want) {
			t.Errorf("预览缺 %q\n%s", want, texts)
		}
	}
	// 改选 #01：点开车辆列表（展示车牌/车型/状态/今日已排趟数/不可用原因）
	if err := tt.Click("改选 #01"); err != nil {
		t.Fatalf("点击改选 #01 失败：%v", err)
	}
	tt.Frame()
	if st.vehiclePicker != 1 {
		t.Fatalf("vehiclePicker = %d，want 1", st.vehiclePicker)
	}
	pickTexts := strings.Join(tt.Texts(), "\n")
	blocked := cosTaskFormVehicle{VehicleCode: "X6T9002", PlateNo: "冀A90002", Model: "X6", Status: "charging",
		DBStatus: "offline", TodayTrips: 0, DerivedStatus: "charging", BlockedReason: "charging"}
	blockedLabel := cosTaskFormVehicleOptionLabel(blocked)
	for _, want := range []string{"不指定，待排", "冀A10001 · 已排 1 趟", "不可用车辆（3）"} {
		if !strings.Contains(pickTexts, want) {
			t.Errorf("车辆列表缺 %q\n%s", want, pickTexts)
		}
	}
	if blockedLabel != "冀A90002 · 充电中" {
		t.Fatalf("不可用车辆短选项 = %q，want 冀A90002 · 充电中", blockedLabel)
	}
	if strings.Contains(pickTexts, blockedLabel) || strings.Contains(pickTexts, "选择 ") || strings.Contains(pickTexts, "X6 · 今日已排") {
		t.Errorf("不可派车辆默认应收起\n%s", pickTexts)
	}
	if err := tt.Click("不可用车辆（3）"); err != nil {
		t.Fatalf("展开不可用车辆失败：%v", err)
	}
	tt.Frame()
	pickTexts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"不指定，待排", blockedLabel, "冀A90001 · 今日已排满 3 趟", "冀A90003 · 离线", "收起不可派"} {
		if !strings.Contains(pickTexts, want) {
			t.Errorf("展开后车辆列表缺 %q\n%s", want, pickTexts)
		}
	}
	if strings.Contains(pickTexts, "charging") {
		t.Errorf("不可派原因不应显示后端英文原值\n%s", pickTexts)
	}
	// 指定充电车：允许指定，行内只写车牌、手动指定和短原因；不在这里重复一段长警示。
	if err := tt.Click(blockedLabel); err != nil {
		t.Fatalf("点击候选车失败：%v（label=%q）", err, blockedLabel)
	}
	tt.Frame()
	if st.selected[1] != "X6T9002" {
		t.Fatalf("指定车辆后 selected[1] = %q，want X6T9002", st.selected[1])
	}
	if st.plan == nil || st.batchID == "" {
		t.Fatalf("改选车辆不应让预览失效")
	}
	afterPick := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"冀A90002 · 手动指定 · 充电中"} {
		if !strings.Contains(afterPick, want) {
			t.Errorf("指定不可派车后缺警示 %q\n%s", want, afterPick)
		}
	}
	if strings.Contains(afterPick, "以调车结果为准") {
		t.Errorf("短版行内不应再铺长段调车承诺\n%s", afterPick)
	}
	// 改选 #02 → 不指定，待排
	if err := tt.Click("改选 #02"); err != nil {
		t.Fatalf("点击改选 #02 失败：%v", err)
	}
	tt.Frame()
	if err := tt.Click("不指定，待排"); err != nil {
		t.Fatalf("点击不指定失败：%v", err)
	}
	tt.Frame()
	if st.selected[2] != "" {
		t.Fatalf("选不指定后 selected[2] = %q", st.selected[2])
	}
	if got := cosTaskFormPossibleUnassigned(st); got != 2 {
		t.Fatalf("可能未派 = %d，want 2（#01 充电车 + #02 不指定）", got)
	}
	// 二次确认：短列台账列出每台站点+车辆+预计到达+估算标记，并说明只做系统内预排。
	if err := tt.Click("确认建单"); err != nil {
		t.Fatalf("点击确认建单失败：%v", err)
	}
	tt.Frame()
	if !st.confirming {
		t.Fatal("应进入确认区")
	}
	confirmTexts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"确认提交", "确认建单", "2 台 · 1 站 · X6 · 临时需求 · 计费：开", "可能未预排：2 台",
		"返回修改", "（估算）", "只建单和系统内预排，不会给无人车下发任务。",
		"#", "站点", "车辆", "预计到达", "316FN", "冀A90002 · 手动指定 · 充电中", "待排",
		"到达时间按提交时重算；估算距离不是实测。",
	} {
		if !strings.Contains(confirmTexts, want) {
			t.Errorf("确认区缺 %q\n%s", want, confirmTexts)
		}
	}
	for _, gone := range []string{"确认建单并调车", "可能未派：", "以调车结果为准", "提交后自动调车", "车辆：", "共 2 台"} {
		if strings.Contains(confirmTexts, gone) {
			t.Errorf("确认区仍有旧长文或真实调车承诺 %q\n%s", gone, confirmTexts)
		}
	}
	if strings.Contains(confirmTexts, "no_vehicle") || strings.Contains(confirmTexts, "charging") {
		t.Errorf("确认区不应出现内部枚举原值\n%s", confirmTexts)
	}
	if f.countCalls("POST", "/transport/quotes") != 0 {
		t.Fatal("确认区阶段不应提交任何写请求")
	}
	// 二次确认 → 提交
	if err := tt.Click("确认建单"); err != nil {
		t.Fatalf("点击确认建单失败：%v", err)
	}
	cosTaskFormWait(t, "提交完成", func() bool {
		return !st.submitting && len(st.resultOrder) == 2 &&
			st.results[st.resultOrder[0]] != nil && st.results[st.resultOrder[0]].Status != cosTaskFormStatusPending &&
			st.results[st.resultOrder[1]] != nil && st.results[st.resultOrder[1]].Status != cosTaskFormStatusPending
	})
	r1 := st.results[st.resultOrder[0]]
	r2 := st.results[st.resultOrder[1]]
	if r1.Status != cosTaskFormStatusSkipped || r1.Skipped == nil || r1.Skipped.Reason != "plate_hint_unavailable" || r1.Skipped.PlateHint != "X6T9002" {
		t.Errorf("指定充电车应如实 skipped plate_hint_unavailable：%+v", r1)
	}
	if r2.Status != cosTaskFormStatusDispatched || r2.Dispatched == nil {
		t.Errorf("不指定车辆应调用 auto-dispatch 并由后端派车：%+v", r2)
	}
	tt.Frame()
	resTexts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"建单结果", "已建单 · 已预排", "已建单 · 未预排", "未预排（skipped）：指定车辆 X6T9002 当前不可用（不换车）",
		"（plate_hint_unavailable）", "仅建单并系统内预排，不会给无人车下发任务。", "内部预排车辆：", "回读：",
	} {
		if !strings.Contains(resTexts, want) {
			t.Errorf("提交结果缺 %q\n%s", want, resTexts)
		}
	}
	// 进度文案：正在建单 x/N（由 UI 渲染提交态）
	st.confirming = false
	st.submitting = true
	st.progressCur = 2
	st.progressTotal = 3
	tt.Frame()
	progTexts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(progTexts, "正在建单 2/3…") {
		t.Errorf("进度文案缺「正在建单 2/3…」\n%s", progTexts)
	}
	st.submitting = false
	st.progressCur = 2
	st.progressTotal = 2
	tt.Frame()
}

// 任务生成单是表单弹窗：点输入框/空白处不能关掉弹窗（否则鼠标定位、右键粘贴都无从谈起）。
// DialogBase 把面板本身当可点击区，遮罩只接面板外点击；点遮罩/Esc 仍关闭。
func TestCosTaskFormOverlayClicksInsideDoNotClose(t *testing.T) {
	cosTaskFormTestReset(t)
	f := newCosTaskFormFixture(t)
	panel := f.panel("ops")
	a := &App{}
	st := cosTaskFormSeedForm(t, a, panel, []cosTaskFormRow{{Site: "316FN", Quantity: 1}})
	tt := cosTaskFormTestTester(t, a, panel, 1200, 900)
	tt.Frame()
	// 面板居中 960 宽；点弹窗内上方的群消息文本框区域（标题 258、文本区约 300–390）。
	tt.ClickAt(600, 340)
	tt.Frame()
	if !st.open {
		t.Fatal("点击任务生成单内部输入区不应关闭弹窗")
	}
	// 点遮罩（面板外）仍应关闭。
	tt.ClickAt(8, 8)
	tt.Frame()
	if st.open {
		t.Fatal("点击遮罩应关闭任务生成单")
	}
}

// 入口可见性：无人车租户 + 可写角色才出现 composer「建单」按钮（viewer 不出现，不新增按钮守卫项）。
func TestCosTaskFormComposerEntryVisibility(t *testing.T) {
	cases := []struct {
		role string
		want bool
	}{{"owner", true}, {"ops", true}, {"viewer", false}}
	for _, tc := range cases {
		t.Run(tc.role, func(t *testing.T) {
			oldUnmanned, oldOps, oldMain := cosUnmannedSt, cosOpsAlertsSt, cosMainSt
			oldWB, oldWI, oldTF := cosWBSt, cosWISt, cosTaskFormSt
			t.Cleanup(func() {
				cosUnmannedSt, cosOpsAlertsSt, cosMainSt = oldUnmanned, oldOps, oldMain
				cosWBSt, cosWISt, cosTaskFormSt = oldWB, oldWI, oldTF
			})
			cosUnmannedSt = &cosUnmannedState{
				tenant: "TEN-UVD",
				tasks:  &cosPlatformTasks{Day: "2026-12-30", Total: 1, Counts: map[string]int{"enroute": 1}, Source: "platform"},
				veh:    &cosVehicleSummary{Total: 1, Counts: map[string]int{"online": 1}},
			}
			cosOpsAlertsSt = &cosOpsAlertsState{tenant: "TEN-UVD", data: &cosOpsAlerts{}, at: time.Now()}
			c := &cosClient{tenant: "TEN-UVD", tenantName: "无人车运营台账", role: tc.role, userID: "USR-UVD"}
			panel := &cosPanel{client: c, prefix: "uvdtf-", section: cosSecWorkbench}
			cosMainSt = panel
			cosWISt = &cosWorkInboxState{tenant: "TEN-UVD", role: cosUVDChatRoleKey, busy: map[string]bool{}, actErr: map[string]string{}}
			cosWBSt = &cosWBState{tenant: "TEN-UVD", roleTenant: "TEN-UVD", rolePinned: true, chat: map[string][]cosWorkChatMsg{}}
			cosTaskFormSt = &cosTaskFormState{billable: true, orderType: cosTaskFormOrderTypeTemp}
			a := &App{}
			tt := ui.NewTester(func(ctx *ui.Context) {
				ui.Column(ctx).Width(1400).Height(1200).Children(func() {
					a.cosUVDWorkbenchContent(ctx, panel, themeLightForTest())
				})
			}, 1420, 1220)
			tt.Frame()
			texts := strings.Join(tt.Texts(), "\n")
			_, has := tt.Find("建单")
			if tc.want && !has {
				t.Errorf("role %s 应看到「建单」入口\n%s", tc.role, texts)
			}
			if !tc.want && has {
				t.Errorf("role %s 不应看到「建单」入口\n%s", tc.role, texts)
			}
			if st := cosTaskFormGet(); st.open {
				t.Errorf("仅渲染工作台不应自动打开任务生成单")
			}
		})
	}
}

// 后端对「DA来三个无人车」返回 kind=single_station、origin=316DA、requests=[]、
// unresolved 带「仅识别起点与 3 台」：前端不丢给 AI，打开表单预填起点并提示补终点（不猜方向）。
func TestCosTaskFormOriginOnlyParseOpensFormToCompleteDestinations(t *testing.T) {
	cosTaskFormTestReset(t)
	f := newCosTaskFormFixture(t)
	f.parseOverride = `{"original":"DA来三个无人车","kind":"single_station","requests":[],"origin":{"code":"316DA","name":"顺丰速运（花园道店）","city_area":"廊坊"},"vehicle_lines":[],"unresolved":[{"token":"DA","site_code":"316DA","site_name":"顺丰速运（花园道店）","quantity":3,"text":"DA 来三个无人车","reason":"仅识别到起点 316DA 与 3 台，未指定终点"}],"warnings":[],"note":"只识别到起点 316DA 与台数，未指定终点；已列入 unresolved，不猜方向。解析只读，需运营确认后再提交建单。"}`
	panel := f.panel("ops")
	a := &App{}
	_, wb := cosTaskFormWBGlobals(t)
	booking := "DA来三个无人车"
	if !cosTaskFormPrefilter(booking) {
		t.Fatal("「DA来三个无人车」应命中本地预筛")
	}
	wb.input = booking
	if !a.cosWBSend(panel, booking) {
		t.Fatal("命中预筛应拦截 AI 发送并异步解析")
	}
	wb.input = ""
	cosTaskFormWait(t, "解析预填完成", func() bool {
		st := cosTaskFormGet()
		return st.open && !st.parsing && st.parsed != nil && st.parseErr == ""
	})
	st := cosTaskFormGet()
	if f.countCalls("POST", "/chat/stream") != 0 {
		t.Fatal("只识别到起点也是叫车消息，不应丢给 AI")
	}
	if st.origin != "316DA" {
		t.Errorf("起点应预填 316DA，got %q", st.origin)
	}
	if len(st.rows) != 0 {
		t.Errorf("未指定终点不应猜行：%+v", st.rows)
	}
	tt := cosTaskFormTestTester(t, a, panel, 1200, 1800)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"已识别起点：316DA 顺丰速运（花园道店）；未识别到终点站点，请点下方「添加终点」补充站点（不猜方向）。",
		"未识别：DA 来三个无人车 · 站点 316DA · 3 台 · 仅识别到起点 316DA 与 3 台，未指定终点",
		"说明：只识别到起点 316DA 与台数，未指定终点；已列入 unresolved，不猜方向。",
		"还没有终点，点「添加终点」。",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("仅起点解析浮层缺 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("添加终点"); err != nil {
		t.Fatalf("点击添加终点失败：%v", err)
	}
	tt.Frame()
	if len(st.rows) != 1 || st.pickFor != "row:0" {
		t.Fatalf("添加终点应新增一行并打开站点搜索：rows=%+v pickFor=%q", st.rows, st.pickFor)
	}
	pickTexts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"选择 316Z065 顺丰速运（永清同场营业分店）", "选择 316BG 顺丰速运（固安分店）", "选择 316FN 顺丰速运（后屯店）",
	} {
		if !strings.Contains(pickTexts, want) {
			t.Errorf("添加终点后的站点选择列表缺 %q\n%s", want, pickTexts)
		}
	}
}

// 粘性进度/结果条：固定在标题与滚动区之间，提交中显示「正在建单 x/N…」、结束后显示
// 「建单完成：已预排 A · 未预排 B · 失败/冲突 C」，附「查看结果」滚到底部；关闭后下次打开是新单，不再带上一单结果。
func TestCosTaskFormStickyProgressBarAndViewResults(t *testing.T) {
	cosTaskFormTestReset(t)
	f := newCosTaskFormFixture(t)
	panel := f.panel("ops")
	a := &App{}
	st := cosTaskFormSeedForm(t, a, panel, []cosTaskFormRow{
		{Site: "316FN", Quantity: 1}, {Site: "316Z036", Quantity: 1}, {Site: "316BH", Quantity: 1},
	})
	a.cosTaskFormPlanRun(panel)
	cosTaskFormWait(t, "测算完成", func() bool { return st.plan != nil && !st.planLoading })
	if len(st.plan.Units) != 3 {
		t.Fatalf("units = %d，want 3", len(st.plan.Units))
	}
	// 3 台结果：1 已派车、1 未派车（no_vehicle）、1 单号冲突（409）
	f.autoFn = func(body map[string]any, n int) (int, string) {
		if n == 2 {
			taskID := cosTaskFormStr(body, "task_id")
			f.mu.Lock()
			if rec := f.recByTask[taskID]; rec != nil {
				rec.AutoDone = true
				rec.AutoSkipped = "no_vehicle"
			}
			f.mu.Unlock()
			return 200, `{"dispatched":[],"skipped":[{"task_id":"` + taskID + `","reason":"no_vehicle"}],"run_id":"ADR-1"}`
		}
		return f.defaultAuto(body, n)
	}
	f.dispatchFn = func(body map[string]any, n int) (int, string) {
		if n == 3 {
			return 409, `{"code":"ORDER_ALREADY_DISPATCHED","detail":"客户单号已派过车，不要重复派。"}`
		}
		return f.defaultDispatch(body, n)
	}
	cosTaskFormConfirmOpen(st)
	if !st.confirming {
		t.Fatal("应进入确认区")
	}
	// 窗口较矮：内容超出滚动区，验证粘性条始终可见 + 查看结果真的滚到底
	tt := cosTaskFormTestTester(t, a, panel, 1200, 900)
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "确认建单") {
		t.Fatal("确认区未渲染")
	}
	st.scroll = &ui.ScrollState{} // 从顶部开始
	if err := tt.Click("确认建单"); err != nil {
		t.Fatalf("点击确认建单失败：%v", err)
	}
	cosTaskFormWait(t, "提交完成", func() bool {
		return !st.submitting && len(st.resultOrder) == 3 &&
			st.results[st.resultOrder[2]] != nil && st.results[st.resultOrder[2]].Status != cosTaskFormStatusPending
	})
	tt.Frame()
	if st.scroll == nil || st.scroll.MaxY <= 0 {
		t.Fatalf("结果内容应超出可视区（有滚动空间）：%+v", st.scroll)
	}
	// 提交开始时自动滚到结果区/底部一次
	if st.scroll.Y <= 0 {
		t.Errorf("提交开始应自动滚到底部一次：Y=%v MaxY=%v", st.scroll.Y, st.scroll.MaxY)
	}
	wantSummary := "建单完成：已预排 1 · 未预排 1 · 失败/冲突 1"
	if got := cosTaskFormProgressText(st); got != wantSummary {
		t.Errorf("进度/结果条文案 = %q，want %q", got, wantSummary)
	}
	cnt := cosTaskFormResultCounts(st)
	if cnt.Dispatched != 1 || cnt.Skipped != 1 || cnt.Conflict != 1 || cnt.Failed != 0 || cnt.Created != 0 {
		t.Errorf("结果计数不对：%+v", cnt)
	}
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, wantSummary) {
		t.Errorf("粘性结果条缺 %q\n%s", wantSummary, texts)
	}
	// 粘性条在可视窗口内（不随内容滚动消失）
	barRect, ok := tt.Find(wantSummary)
	if !ok {
		t.Fatal("找不到粘性结果条文案")
	}
	if barRect.Y < 0 || barRect.Y > 900 {
		t.Errorf("粘性结果条不在可视窗口内：%+v", barRect)
	}
	// 「查看结果」：先人为滚回顶部，再点按钮应滚到底
	st.scroll.Y = 0
	tt.Frame()
	if err := tt.Click("查看结果"); err != nil {
		t.Fatalf("点击查看结果失败：%v", err)
	}
	tt.Frame()
	if st.scroll.Y <= 0 {
		t.Errorf("点查看结果应滚到底部：Y=%v MaxY=%v", st.scroll.Y, st.scroll.MaxY)
	}
	// 关闭 overlay 再点建单：这次是空白新单，上一单的结果条/汇总/输入都不能带过来。
	cosTaskFormClose(st)
	tt.Frame()
	if _, ok := tt.Find("查看结果"); ok {
		t.Errorf("关闭浮层后不应再画进度/结果条")
	}
	a.cosTaskFormOpen(panel)
	tt.Frame()
	reTexts := strings.Join(tt.Texts(), "\n")
	for _, gone := range []string{wantSummary, "查看结果", "建单结果"} {
		if strings.Contains(reTexts, gone) {
			t.Errorf("重开浮层后不应残留上一单 %q\n%s", gone, reTexts)
		}
	}
	if st.plan != nil || len(st.resultOrder) != 0 || st.batchID != "" || st.text != "" || len(st.results) != 0 {
		t.Errorf("重开应是空白新单：plan=%v results=%d batch=%q text=%q", st.plan != nil, len(st.results), st.batchID, st.text)
	}
	// 提交中：顶部显示「正在建单 x/N…」，不显示完成汇总
	st.submitting = true
	st.progressCur = 2
	st.progressTotal = 3
	tt.Frame()
	progTexts := strings.Join(tt.Texts(), "\n")
	if _, ok := tt.Find("正在建单 2/3…"); !ok {
		t.Errorf("提交中顶部缺「正在建单 2/3…」\n%s", progTexts)
	}
	if strings.Contains(progTexts, wantSummary) {
		t.Errorf("提交中不应显示完成汇总\n%s", progTexts)
	}
	if err := tt.Click("查看结果"); err != nil {
		t.Errorf("提交中「查看结果」也应可点：%v", err)
	}
	st.submitting = false
}
