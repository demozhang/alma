package app

// 对话转任务 M0 合成样例守卫（脱敏/合成数据，不含任何真实姓名/群内容/手机号）：
//   - 字典动态（GET /dictionary）+ 运营群合成意图（天气应急/电量救援/雪天路况/班次线路/加车取消/任务改派/现场问题）；
//   - 公告/噪声/客服运营回复不显示「确认并生成待办」；应急类高优提示但只生成候选/待办；
//   - 重复「已卸完」卸货确认防御性聚合（不逐条）；缺少发送人/时间不显示假值且可本地修正；
//   - 手机号全链路掩码（预览/候选/证据/批次/原文/PATCH body/反馈账本/本地 prefs）；
//   - PATCH 类型：amount_cents 保持整数分、只回传变更字段、missing task_type 不当普通字段；
//   - 合并面板只用短码（不回显完整内部 ID），同批次校验；
//   - 窄屏（390/768）编辑/合并/忽略/多会话面板无横向溢出 + 44 触控。

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func cosChatImportSyntheticCandidate(id, kind, domain, taskType, title, status string) cosChatImportCandidate {
	return cosChatImportCandidate{
		ID: id, BatchID: "batch-synth-1", Domain: domain, CandidateKind: kind,
		TaskType: taskType, Title: title, Summary: "合成摘要", Status: status,
		Fields: map[string]any{}, Priority: "normal", Confidence: 0.8, RiskLevel: "read_only",
		SuggestedAction: cosChatImportSuggestedAction{Kind: "read_only_check", Label: "核对证据"},
		Evidence:        []cosChatImportEvidence{},
	}
}

func TestCosChatImportDictionaryDynamicAndSyntheticIntents(t *testing.T) {
	cosChatImportTestReset(t)
	srv := newCosChatImportTestSrv(t)
	srv.list = func(q url.Values) (int, string) { return 200, `{"items":[]}` }
	srv.dictionary = func() (int, string) {
		return 200, `{"active_version":"tenant-v2","source":"tenant","entries":[
			{"task_type":"uvd.order","domain":"uvd","label":"用车需求"},
			{"task_type":"uvd.unload_confirm","domain":"uvd","label":"卸货确认"},
			{"task_type":"uvd.request_vehicle","domain":"uvd","label":"要车/派车"},
			{"task_type":"uvd.dispatch_plan","domain":"uvd","label":"发车计划"},
			{"task_type":"uvd.shift_plan","domain":"uvd","label":"班次/线路计划"},
			{"task_type":"uvd.add_vehicle","domain":"uvd","label":"大客户加车"},
			{"task_type":"uvd.reassign","domain":"uvd","label":"改车"},
			{"task_type":"uvd.task_control","domain":"uvd","label":"任务/车门/码控制"},
			{"task_type":"uvd.weather_emergency","domain":"uvd","label":"天气/道路应急"},
			{"task_type":"uvd.battery_charging","domain":"uvd","label":"电量/充电/预热"},
			{"task_type":"uvd.rescue","domain":"uvd","label":"救援/报修"},
			{"task_type":"uvd.weather_incident","domain":"uvd","label":"雪天路况异常"},
			{"task_type":"uvd.onsite_issue","domain":"uvd","label":"现场/门禁/道路障碍"},
			{"task_type":"uvd.task_status","domain":"uvd","label":"任务同步/状态"},
			{"task_type":"uvd.service_notice","domain":"uvd","label":"客服公告"},
			{"task_type":"uvd.typhoon","domain":"uvd","label":"台风应急(租户)"},
			{"task_type":"shengbao.order","domain":"shengbao","label":"补货/下单"},
			{"task_type":"other","domain":"unknown","label":"其他"},
			{"task_type":"unknown","domain":"unknown","label":"未分类"}
		]}`
	}
	base := cosChatImportSyntheticCandidate("cand_patch_111", "task", "uvd", "uvd.weather_emergency", "天气应急：测试区域道路结冰禁行", "pending")
	var patchBodies []map[string]any
	srv.patch = func(id string, body map[string]any) (int, string) {
		patchBodies = append(patchBodies, body)
		return cosChatImportTestPatchResp(base, body)
	}
	panel := cosChatImportTestPanel(srv.srv, "TEN-SYN", "ops", "运营经理")
	a := &App{}
	st := cosChatImportGet()

	weather := base
	weather.ID = "cand_weather_11111111"
	weather.Priority = "urgent"
	weather.RiskLevel = "requires_approval"
	weather.Fields = map[string]any{
		"scope": "测试区域", "action": "停止使用", "vehicle_code": "TEST-A1", "area_code": "网点甲",
		"depart_time": "2030-01-02T08:30:00+08:00",
	}
	weather.MissingFields = []string{"task_no", "task_type"}
	weather.Evidence = []cosChatImportEvidence{{MessageID: "m1", Seq: 1, Sender: "测试甲", SentAt: "2030-01-02T08:00:00+08:00", Quote: "测试区域道路结冰，车辆无法通行（合成样例）"}}

	battery := cosChatImportSyntheticCandidate("cand_batt_22222222", "task", "uvd", "uvd.battery_charging", "电量救援：测试车辆B1 电量不足", "pending")
	battery.Fields = map[string]any{"vehicle_code": "TEST-B1", "action": "rescue"}
	battery.MissingFields = []string{"task_no"}

	snow := cosChatImportSyntheticCandidate("cand_snow_33333333", "task", "uvd", "uvd.weather_incident", "雪天路况：测试车辆B2 打滑严重", "pending")
	snow.Fields = map[string]any{"vehicle_code": "TEST-B2"}
	shift := cosChatImportSyntheticCandidate("cand_shift_44444444", "task", "uvd", "uvd.shift_plan", "班次线路：测试班次1 线路甲→线路乙", "pending")
	shift.Fields = map[string]any{"shift": "测试班次1", "depart_time": "08:30", "route_from": "线路甲", "route_to": "线路乙"}
	addV := cosChatImportSyntheticCandidate("cand_add_55555555", "task", "uvd", "uvd.add_vehicle", "加车取消：测试客户甲 加1辆", "pending")
	addV.Fields = map[string]any{"customer": "测试客户甲", "area_code": "网点甲", "count": 1, "action": "add"}
	reassign := cosChatImportSyntheticCandidate("cand_reassign_66666666", "task", "uvd", "uvd.reassign", "任务改派：测试车辆B3 改派线路丙", "pending")
	reassign.Fields = map[string]any{"vehicle_code": "TEST-B3", "action": "reassign", "route_to": "线路丙"}
	onsite := cosChatImportSyntheticCandidate("cand_onsite_77777777", "task", "uvd", "uvd.onsite_issue", "现场问题：测试车辆B4 门口道闸无法抬起", "pending")
	onsite.Fields = map[string]any{"vehicle_code": "TEST-B4", "location": "测试园区门口", "incident_kind": "道闸", "action": "现场处理"}
	notice := cosChatImportSyntheticCandidate("cand_notice_88888888", "task", "uvd", "uvd.service_notice", "客服公告：测试服务时间调整", "pending")
	noise := cosChatImportSyntheticCandidate("cand_noise_99999999", "task", "uvd", "uvd.noise", "噪声：收到", "pending")
	reply := cosChatImportSyntheticCandidate("cand_reply_aaaaaaaa", "task", "uvd", "manual", "已安排，在路上", "pending")
	mystery := cosChatImportSyntheticCandidate("cand_mystery_bbbbbbbb", "task", "uvd", "uvd.mystery_x", "未识别类型候选", "pending")
	linked := cosChatImportSyntheticCandidate("cand_linked_cccccccc", "task", "uvd", "uvd.request_vehicle", "已关联任务候选", "accepted")
	linkedID := "WI-LINKED-12345678"
	linked.LinkedWorkItemID = &linkedID
	top := cosChatImportSyntheticCandidate("cand_top_dddddddd", "task", "uvd", "uvd.task_control", "顶层字段候选", "pending")
	top.Fields = map[string]any{"amount_cents": 12345, "priority": "high"}
	top.OwnerName = "测试负责人"
	top.OwnerUserID = "USR-INTERNAL-999999"
	top.OwnerStatus = "matched"
	top.DueAt = "2030-01-05T09:00:00+08:00"
	top.EntityMatches = []cosChatImportEntityMatch{
		{Kind: "vehicle", Value: "TEST-A5", Matched: true, MatchStatus: "matched"},
		{Kind: "area", Value: "网点乙", Matched: false, MatchStatus: "unmatched"},
		{Kind: "customer", Value: "测试客户乙", Matched: false, MatchStatus: "pending"},
	}
	needsClar := true
	top.NeedsClarification = &needsClar

	all := []cosChatImportCandidate{weather, battery, snow, shift, addV, reassign, onsite, notice, noise, reply, mystery, linked, top}
	cosChatImportSeed(st, "TEN-SYN", all)
	tt := cosChatImportRender(t, a, panel, 1440, 7200)
	cosWaitFor(t, "字典加载", func() bool { return cosChatImportGet().dict != nil })
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"意图：天气/道路应急", "意图：电量/充电/预热", "意图：雪天路况异常", "意图：班次/线路计划",
		"意图：大客户加车", "意图：改车", "意图：现场/门禁/道路障碍", "意图：客服公告",
		"意图：uvd.mystery_x（未识别）",
		"应急高优：仅生成候选/待办，需人工确认；不会自动写平台", "高优应急",
		"客服公告：只归档，不生成待办", "噪声：不建任务", "客服/运营回复：不建新任务",
		"缺失字段：任务号、任务类型", "缺失字段：任务号",
		"车辆代码", "网点/区域代码", "发车时间", "班次", "起点线路", "终点线路", "客户", "动作", "位置", "异常类型",
		"金额（分）", "12345",
		"负责人 已匹配", "车辆 已匹配", "网点 未匹配", "客户 待确认",
		"需要澄清：请补充缺失字段或备注",
		"负责人", "测试负责人", "截止时间", "2030-01-05 09:00",
		"已生成任务", "编号", "#" + cosChatImportShortCode(linkedID),
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("合成意图渲染缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
	cosChatImportAssertNoRawIDs(t, texts, "USR-INTERNAL-999999", linkedID, "cand_top_dddddddd")
	// 负责人账号显示为短码而非内部 ID。
	if !strings.Contains(texts, "#"+cosChatImportShortCode("USR-INTERNAL-999999")) {
		t.Errorf("owner_user_id 应以短码显示")
	}
	// 字典里新增的租户自定义意图在字典/兜底标签里可用。
	if got := cosChatImportTaskTypeLabel("uvd.weather_emergency"); got != "天气/道路应急" {
		t.Errorf("fallback label weather_emergency = %q", got)
	}
	if got := cosChatImportTaskTypeLabel("shengbao.reconcile"); got != "对账回款" {
		t.Errorf("fallback label shengbao.reconcile = %q", got)
	}

	// 公告/噪声/客服运营回复：不显示「确认并生成待办」主按钮。
	cosChatImportSeed(cosChatImportGet(), "TEN-SYN", []cosChatImportCandidate{notice, noise, reply})
	ttNo := cosChatImportRender(t, a, panel, 1440, 2000)
	textsNo := strings.Join(ttNo.Texts(), "\n")
	for _, want := range []string{"客服公告：只归档，不生成待办", "噪声：不建任务", "客服/运营回复：不建新任务"} {
		if !strings.Contains(textsNo, want) {
			t.Errorf("公告/噪声/回复提示缺 %q\n%s", want, textsNo)
		}
	}
	if strings.Contains(textsNo, "确认并生成待办") {
		t.Errorf("公告/噪声/客服回复不应出现「确认并生成待办」\n%s", textsNo)
	}
	// 应急类：高优提示 + 可生成 COS 待办，但绝不出现平台写主按钮。
	cosChatImportSeed(cosChatImportGet(), "TEN-SYN", []cosChatImportCandidate{weather})
	ttEm := cosChatImportRender(t, a, panel, 1440, 2000)
	textsEm := strings.Join(ttEm.Texts(), "\n")
	if !strings.Contains(textsEm, "应急高优：仅生成候选/待办，需人工确认；不会自动写平台") {
		t.Errorf("应急高优提示缺失\n%s", textsEm)
	}
	if _, ok := ttEm.Find("确认并生成待办"); !ok {
		t.Errorf("应急任务应可生成 COS 待办候选")
	}
	for _, bad := range []string{"封车", "解除禁行", "自动放行", "写平台", "打开任务"} {
		if _, ok := ttEm.Find(bad); ok {
			t.Errorf("应急卡不应出现平台写/动作按钮 %q", bad)
		}
	}

	// candidate_kind=任务 筛选排除公告/噪声/回复。
	cosChatImportSeed(cosChatImportGet(), "TEN-SYN", all)
	ttAll := cosChatImportRender(t, a, panel, 1440, 7200)
	cosWaitFor(t, "字典重载", func() bool { return cosChatImportGet().dict != nil })
	ttAll.Frame()
	if err := ttAll.Click("任务"); err != nil {
		t.Fatalf("click kind 任务: %v", err)
	}
	ttAll.Frame()
	textsTask := strings.Join(ttAll.Texts(), "\n")
	if !strings.Contains(textsTask, "天气应急：测试区域道路结冰禁行") || !strings.Contains(textsTask, "现场问题：测试车辆B4 门口道闸无法抬起") {
		t.Errorf("任务筛选应保留真实任务候选\n%s", textsTask)
	}
	for _, hidden := range []string{"客服公告：测试服务时间调整", "噪声：收到", "已安排，在路上"} {
		if strings.Contains(textsTask, hidden) {
			t.Errorf("任务筛选不应包含公告/噪声/回复 %q\n%s", hidden, textsTask)
		}
	}
	if err := ttAll.Click("全部类型"); err != nil {
		t.Fatalf("click 全部类型: %v", err)
	}
	ttAll.Frame()

	// 任务类型筛选下拉：覆盖新增意图 + 租户自定义字典。
	if err := ttAll.Click("任务类型：全部"); err != nil {
		t.Fatalf("open task type filter: %v\n%s", err, strings.Join(ttAll.Texts(), "\n"))
	}
	ttAll.Frame()
	menu := strings.Join(ttAll.Texts(), "\n")
	for _, want := range []string{
		"任务类型：天气/道路应急", "任务类型：电量/充电/预热", "任务类型：雪天路况异常",
		"任务类型：班次/线路计划", "任务类型：大客户加车", "任务类型：改车",
		"任务类型：现场/门禁/道路障碍", "任务类型：台风应急(租户)", "任务类型：客服公告",
	} {
		if !strings.Contains(menu, want) {
			t.Errorf("任务类型筛选下拉缺 %q\n%s", want, menu)
		}
	}
	if err := ttAll.Click("任务类型：天气/道路应急"); err != nil {
		t.Fatalf("choose filter 天气/道路应急: %v", err)
	}
	ttAll.Frame()
	textsFiltered := strings.Join(ttAll.Texts(), "\n")
	if !strings.Contains(textsFiltered, "天气应急：测试区域道路结冰禁行") {
		t.Errorf("按任务类型筛选后缺目标候选\n%s", textsFiltered)
	}
	if strings.Contains(textsFiltered, "电量救援：测试车辆B1 电量不足") || strings.Contains(textsFiltered, "现场问题：测试车辆B4 门口道闸无法抬起") {
		t.Errorf("按任务类型筛选不应显示其他意图\n%s", textsFiltered)
	}
	if !strings.Contains(textsFiltered, "全部 1") {
		t.Errorf("按任务类型筛选后计数应更新\n%s", textsFiltered)
	}
	if err := ttAll.Click("任务类型：天气/道路应急"); err != nil {
		t.Fatalf("reopen task type filter: %v", err)
	}
	ttAll.Frame()
	if err := ttAll.Click("任务类型：全部"); err != nil {
		t.Fatalf("clear task type filter: %v", err)
	}
	ttAll.Frame()
	if !strings.Contains(strings.Join(ttAll.Texts(), "\n"), "电量救援：测试车辆B1 电量不足") {
		t.Errorf("清空任务类型筛选后应恢复全部候选")
	}

	// 编辑面板：动态字典意图下拉 + 租户自定义 uvd.typhoon；missing task_type 用下拉而非普通字段。
	cur := cosChatImportGet()
	cur.candidates = []cosChatImportCandidate{weather}
	cur.filterKind, cur.filterTaskType = "", ""
	ttEdit := cosChatImportRender(t, a, panel, 1440, 2600)
	if err := ttEdit.Click("补充/编辑"); err != nil {
		t.Fatalf("click 补充/编辑: %v\n%s", err, strings.Join(ttEdit.Texts(), "\n"))
	}
	ttEdit.Frame()
	editTexts := strings.Join(ttEdit.Texts(), "\n")
	if !strings.Contains(editTexts, "任务类型待确认：请用上方意图下拉选择") {
		t.Errorf("missing task_type 应有下拉提示\n%s", editTexts)
	}
	if _, ok := ttEdit.Find("编辑字段 任务类型"); ok {
		t.Errorf("missing task_type 不应作为普通字段输入")
	}
	if err := ttEdit.Click("意图类型：天气/道路应急"); err != nil {
		t.Fatalf("open intent dropdown: %v", err)
	}
	ttEdit.Frame()
	if !strings.Contains(strings.Join(ttEdit.Texts(), "\n"), "意图类型：台风应急(租户)") {
		t.Fatalf("动态字典自定义意图缺失\n%s", strings.Join(ttEdit.Texts(), "\n"))
	}
	if err := ttEdit.Click("意图类型：台风应急(租户)"); err != nil {
		t.Fatalf("choose custom intent: %v", err)
	}
	ttEdit.Frame()
	if err := ttEdit.Click("纠正并保存"); err != nil {
		t.Fatalf("click 纠正并保存: %v", err)
	}
	cosWaitFor(t, "动态意图 PATCH", func() bool {
		s := cosChatImportGet()
		return s.receipts[weather.ID] != "" && !s.actBusy[weather.ID]
	})
	ttEdit.Frame()
	if len(patchBodies) == 0 || patchBodies[len(patchBodies)-1]["task_type"] != "uvd.typhoon" {
		t.Errorf("PATCH body task_type 应为 uvd.typhoon: %+v", patchBodies)
	}
	if !strings.Contains(strings.Join(ttEdit.Texts(), "\n"), "意图：台风应急(租户)") {
		t.Errorf("PATCH 后应使用动态字典标签\n%s", strings.Join(ttEdit.Texts(), "\n"))
	}
	srv.assertOnlyChatImports(t)
}

func TestCosChatImportConfirmUnloadAggregation(t *testing.T) {
	cosChatImportTestReset(t)
	srv := newCosChatImportTestSrv(t)
	panel := cosChatImportTestPanel(srv.srv, "TEN-AGG", "ops", "运营经理")
	a := &App{}
	c1 := cosChatImportSyntheticCandidate("cand_unload_11111111", "task", "uvd", "uvd.unload_confirm", "卸货确认 网点一区 测试车辆A1", "pending")
	c1.Fields = map[string]any{"vehicle_code": "TEST-A1", "area_code": "一区"}
	c1.Evidence = []cosChatImportEvidence{{MessageID: "m1", Seq: 1, Sender: "测试甲", SentAt: "2030-01-02T09:00:00+08:00", Quote: "已卸完"}}
	c2 := c1
	c2.ID = "cand_unload_22222222"
	c2.Evidence = []cosChatImportEvidence{{MessageID: "m2", Seq: 2, Sender: "测试乙", SentAt: "2030-01-02T09:01:00+08:00", Quote: "已卸完"}}
	c3 := cosChatImportSyntheticCandidate("cand_unload_33333333", "task", "uvd", "uvd.unload_confirm", "卸货确认 网点二区 测试车辆A2", "pending")
	c3.Fields = map[string]any{"vehicle_code": "TEST-A2", "area_code": "二区"}
	c3.Evidence = []cosChatImportEvidence{{MessageID: "m3", Seq: 3, Sender: "测试丙", SentAt: "2030-01-02T09:05:00+08:00", Quote: "已卸完"}}
	cosChatImportSeed(cosChatImportGet(), "TEN-AGG", []cosChatImportCandidate{c1, c2, c3})
	tt := cosChatImportRender(t, a, panel, 1440, 2600)
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "全部 2") {
		t.Errorf("重复卸货确认应聚合后计数 2\n%s", texts)
	}
	if !strings.Contains(texts, "聚合 2 条") || !strings.Contains(texts, "证据 2") {
		t.Errorf("聚合候选应显示 聚合 2 条 / 证据 2\n%s", texts)
	}
	if n := len(tt.FindAll("卸货确认 网点一区 测试车辆A1")); n > 2 {
		t.Errorf("重复「已卸完」不应逐条渲染多个同标题卡片（找到 %d 个文本）", n)
	}
	if err := tt.Click("证据 2"); err != nil {
		t.Fatalf("click 证据 2: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if strings.Count(texts, "已卸完") < 2 {
		t.Errorf("聚合证据应保留两条原文\n%s", texts)
	}
	if err := tt.Click("证据 2"); err != nil {
		t.Fatalf("collapse 证据 2: %v", err)
	}
	tt.Frame()
	// 不同车辆/区域的卸货确认仍分别显示。
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "卸货确认 网点二区 测试车辆A2") {
		t.Errorf("不同车辆/区域不应被误合并")
	}
	srv.assertOnlyChatImports(t)
}

func TestCosChatImportPhoneMaskAllChainsSynthetic(t *testing.T) {
	// 纯函数：手机号掩码。
	cases := map[string]string{
		"13800001234":             "138****1234",
		"电话13800001234。":          "电话138****1234。",
		"138-0000-1234":           "138****1234",
		"+8613800001234":          "138****1234",
		"138 0000 1234":           "138****1234",
		"编号13800001234结束":         "编号138****1234结束",
		"13800001234 13912345678": "138****1234 139****5678",
		"123456789012":            "123456789012", // 12 位长数字不误伤
		"没有手机号":                   "没有手机号",
		"":                        "",
	}
	for in, want := range cases {
		if got := cosChatImportMaskPhone(in); got != want {
			t.Errorf("maskPhone(%q) = %q, want %q", in, got, want)
		}
	}

	cosChatImportTestReset(t)
	artPrefDel(cosChatImportFeedbackPrefKey)
	t.Cleanup(func() { artPrefDel(cosChatImportFeedbackPrefKey) })
	srv := newCosChatImportTestSrv(t)
	srv.list = func(q url.Values) (int, string) { return 200, `{"items":[]}` }
	base := cosChatImportSyntheticCandidate("cand_phone_111111", "task", "uvd", "uvd.request_vehicle", "要车 回电13800001234", "pending")
	base.Summary = "联系 13912345678"
	base.Fields = map[string]any{"task_no": "13800001234", "owner_name": "测试员13912345678", "area_code": "网点甲"}
	base.MissingFields = []string{"vehicle_code"}
	base.Evidence = []cosChatImportEvidence{{MessageID: "m1", Seq: 1, Sender: "测试值班员13800001234", SentAt: "2030-01-02T09:15:00+08:00", Quote: "电话 138-0000-1234 请回电"}}
	patchCount := 0
	srv.patch = func(id string, body map[string]any) (int, string) {
		patchCount++
		return cosChatImportTestPatchResp(base, body)
	}
	panel := cosChatImportTestPanel(srv.srv, "TEN-PH", "ops", "运营经理")
	a := &App{}
	st := cosChatImportGet()
	cosChatImportSeed(st, "TEN-PH", []cosChatImportCandidate{base})
	st.rawText = "测试值班员13800001234: 车辆测试A1 到站，回电13912345678"
	st.batch = &cosChatImportBatch{ID: "batch_phone_1", Status: "parsed", Source: "wechat", ChatName: "测试群13800001234", MessageCount: 2, ParsedCount: 2, UnparsedCount: 0, CreatedAt: "2030-01-02T09:15:00+08:00"}
	st.messages = []cosChatImportMessage{
		{ID: "m1", Seq: 1, Sender: "测试值班员13800001234", SentAt: "2030-01-02T09:15:00+08:00", Text: "车辆测试A1 到站 电话13800001234", QuotedText: "引用 139-1234-5678"},
		{ID: "m2", Seq: 2, Sender: "", SentAt: "", Text: "没时间消息 回电 13800001234"},
	}
	tt := cosChatImportRender(t, a, panel, 1440, 3600)
	if err := tt.Click("展开预览"); err != nil {
		t.Fatalf("展开预览: %v", err)
	}
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "138****1234") || !strings.Contains(texts, "139****5678") {
		t.Errorf("预览/候选/证据应显示掩码手机号\n%s", texts)
	}
	for _, raw := range []string{"13800001234", "13912345678", "139-1234-5678", "138-0000-1234"} {
		if strings.Contains(texts, raw) {
			t.Errorf("界面出现明文手机号 %q\n%s", raw, texts)
		}
	}
	// 无发送人/时间：不显示假值，显示「发言人未知」+「无时间」；可本地修正。
	if !strings.Contains(texts, "发言人未知") || !strings.Contains(texts, "无时间") {
		t.Errorf("缺发送人/时间应显示 发言人未知/无时间\n%s", texts)
	}
	// 原文 tab 掩码。
	if err := tt.Click("原文"); err != nil {
		t.Fatalf("click 原文: %v", err)
	}
	tt.Frame()
	rawTexts := strings.Join(tt.Texts(), "\n")
	if strings.Contains(rawTexts, "13800001234") || strings.Contains(rawTexts, "13912345678") {
		t.Errorf("原文预览泄露明文手机号\n%s", rawTexts)
	}
	if !strings.Contains(rawTexts, "138****1234") {
		t.Errorf("原文预览应掩码手机号\n%s", rawTexts)
	}
	// 批次 tab 会话名掩码。
	if err := tt.Click("批次"); err != nil {
		t.Fatalf("click 批次: %v", err)
	}
	tt.Frame()
	batchTexts := strings.Join(tt.Texts(), "\n")
	if strings.Contains(batchTexts, "13800001234") || !strings.Contains(batchTexts, "测试群138****1234") {
		t.Errorf("批次预览会话名应掩码\n%s", batchTexts)
	}
	// 证据展开掩码。
	if err := tt.Click("消息列表"); err != nil {
		t.Fatalf("click 消息列表: %v", err)
	}
	tt.Frame()
	if err := tt.Click("证据 1"); err != nil {
		t.Fatalf("click 证据 1: %v", err)
	}
	tt.Frame()
	evTexts := strings.Join(tt.Texts(), "\n")
	for _, raw := range []string{"13800001234", "13912345678", "139-1234-5678", "138-0000-1234"} {
		if strings.Contains(evTexts, raw) {
			t.Errorf("证据展开泄露明文手机号 %q\n%s", raw, evTexts)
		}
	}
	// 本地修正消息（含手机号）：保存前掩码。
	if err := tt.Click("修正 #2"); err != nil {
		t.Fatalf("click 修正 #2: %v", err)
	}
	tt.Frame()
	if err := tt.Click("消息发送人 #2"); err != nil {
		t.Fatalf("click 消息发送人 #2: %v", err)
	}
	tt.Frame()
	tt.Type("测试调度员")
	if err := tt.Click("消息时间 #2"); err != nil {
		t.Fatalf("click 消息时间 #2: %v", err)
	}
	tt.Frame()
	tt.Type("2030-01-02 09:30")
	if err := tt.Click("消息文本 #2"); err != nil {
		t.Fatalf("click 消息文本 #2: %v", err)
	}
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("回电 13800001234")
	tt.Frame()
	if err := tt.Click("保存修正"); err != nil {
		t.Fatalf("click 保存修正: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "测试调度员") || !strings.Contains(texts, "2030-01-02 09:30") || !strings.Contains(texts, "回电 138****1234") {
		t.Errorf("本地修正（含手机号掩码）未生效\n%s", texts)
	}
	if strings.Contains(texts, "13800001234") {
		t.Errorf("消息本地修正后界面泄露明文手机号")
	}
	if ed := cosChatImportGet().msgEdits["m2"]; strings.Contains(ed.Text, "13800001234") || !strings.Contains(ed.Text, "138****1234") {
		t.Errorf("本地消息修正状态应掩码存储: %q", ed.Text)
	}
	// 候选编辑备注含手机号 → PATCH body 也掩码，不写明文进任务/事件。
	if err := tt.Click("补充/编辑"); err != nil {
		t.Fatalf("click 补充/编辑: %v", err)
	}
	tt.Frame()
	if err := tt.Click("编辑备注"); err != nil {
		t.Fatalf("click 编辑备注: %v", err)
	}
	tt.Frame()
	tt.Type("回电13800001234")
	tt.Frame()
	if err := tt.Click("纠正并保存"); err != nil {
		t.Fatalf("click 纠正并保存: %v", err)
	}
	cosWaitFor(t, "PATCH 掩码完成", func() bool {
		s := cosChatImportGet()
		return patchCount == 1 && !s.actBusy[base.ID]
	})
	call, ok := srv.last("PATCH", "/candidates/"+base.ID)
	if !ok {
		t.Fatalf("未发 PATCH")
	}
	if strings.Contains(call.Body, "13800001234") {
		t.Errorf("PATCH body 泄露明文手机号: %s", call.Body)
	}
	if !strings.Contains(call.Body, "138****1234") {
		t.Errorf("PATCH body 应携带掩码手机号: %s", call.Body)
	}
	// 反馈账本与本地 prefs 不含手机号明文。
	fb := cosChatImportFeedbackSnapshot()
	rawFB, _ := json.Marshal(fb)
	if strings.Contains(string(rawFB), "13800001234") || strings.Contains(string(rawFB), "13912345678") || strings.Contains(string(rawFB), "回电") {
		t.Errorf("反馈账本不应含手机号/原文: %s", string(rawFB))
	}
	var saved any
	if artPrefGet(cosChatImportFeedbackPrefKey, &saved) {
		rawSaved, _ := json.Marshal(saved)
		if strings.Contains(string(rawSaved), "13800001234") || strings.Contains(string(rawSaved), "13912345678") || strings.Contains(string(rawSaved), "回电") {
			t.Errorf("本地存储反馈账本泄露手机号/原文: %s", string(rawSaved))
		}
	} else {
		t.Errorf("反馈账本应已持久化")
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, raw := range []string{"13800001234", "13912345678"} {
		if strings.Contains(texts, raw) {
			t.Errorf("编辑后界面仍泄露明文手机号 %q", raw)
		}
	}
	srv.assertOnlyChatImports(t)
}

func TestCosChatImportAmountCentsTaskTypeMissingAndMergeShortCode(t *testing.T) {
	cosChatImportTestReset(t)
	srv := newCosChatImportTestSrv(t)
	srv.list = func(q url.Values) (int, string) { return 200, `{"items":[]}` }
	base := cosChatImportSyntheticCandidate("cand_amt_111111", "task", "uvd", "other", "金额候选", "needs_info")
	base.Fields = map[string]any{"amount_cents": 12345, "priority": "high", "owner_name": "测试负责人", "due_at": "2030-01-05T09:00:00+08:00"}
	base.MissingFields = []string{"task_type"}
	var patchBodies []map[string]any
	srv.patch = func(id string, body map[string]any) (int, string) {
		patchBodies = append(patchBodies, body)
		return cosChatImportTestPatchResp(base, body)
	}
	panel := cosChatImportTestPanel(srv.srv, "TEN-AMT", "ops", "运营经理")
	a := &App{}
	cosChatImportSeed(cosChatImportGet(), "TEN-AMT", []cosChatImportCandidate{base})
	tt := cosChatImportRender(t, a, panel, 1440, 2800)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"缺失字段：任务类型", "需要澄清", "金额（分）", "12345"} {
		if !strings.Contains(texts, want) {
			t.Errorf("金额/缺失任务类型卡片缺 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("补充/编辑"); err != nil {
		t.Fatalf("click 补充/编辑: %v\n%s", err, strings.Join(tt.Texts(), "\n"))
	}
	tt.Frame()
	editTexts := strings.Join(tt.Texts(), "\n")
	if _, ok := tt.Find("编辑字段 任务类型"); ok {
		t.Errorf("missing task_type 不应渲染成普通字段输入")
	}
	if !strings.Contains(editTexts, "任务类型待确认：请用上方意图下拉选择") {
		t.Errorf("missing task_type 提示缺失\n%s", editTexts)
	}
	// 只改 task_type：PATCH 不应带 fields（保留 amount_cents 等原值），并刷新 needs_info 提示。
	if err := tt.Click("意图类型：其他"); err != nil {
		t.Fatalf("open intent dropdown: %v", err)
	}
	tt.Frame()
	if err := tt.Click("意图类型：发车计划"); err != nil {
		t.Fatalf("choose 发车计划: %v", err)
	}
	tt.Frame()
	if err := tt.Click("纠正并保存"); err != nil {
		t.Fatalf("click save task_type: %v", err)
	}
	cosWaitFor(t, "task_type PATCH", func() bool { return len(patchBodies) == 1 && !cosChatImportGet().actBusy[base.ID] })
	tt.Frame()
	if patchBodies[0]["task_type"] != "uvd.dispatch_plan" {
		t.Errorf("PATCH task_type = %+v", patchBodies[0])
	}
	if _, hasFields := patchBodies[0]["fields"]; hasFields {
		t.Errorf("仅改 task_type 不应回传 fields: %+v", patchBodies[0])
	}
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "已记录纠正，用于后续优化") || !strings.Contains(texts, "已刷新字段/状态，请核对") {
		t.Errorf("needs_info 编辑后应提示已刷新字段/状态\n%s", texts)
	}
	if !strings.Contains(texts, "意图：发车计划") {
		t.Errorf("PATCH 后意图未刷新\n%s", texts)
	}
	// 改 amount_cents：保持整数分（JSON number），只回传该变更字段。
	if err := tt.Click("补充/编辑"); err != nil {
		t.Fatalf("click 补充/编辑 again: %v", err)
	}
	tt.Frame()
	if err := tt.Click("编辑字段 金额（分）"); err != nil {
		t.Fatalf("click 金额 input: %v", err)
	}
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("23456")
	tt.Frame()
	if err := tt.Click("纠正并保存"); err != nil {
		t.Fatalf("click save amount: %v", err)
	}
	cosWaitFor(t, "amount PATCH", func() bool { return len(patchBodies) == 2 && !cosChatImportGet().actBusy[base.ID] })
	tt.Frame()
	fm, _ := patchBodies[1]["fields"].(map[string]any)
	if len(fm) != 1 {
		t.Errorf("只改了 amount_cents，fields 应只含该字段: %+v", fm)
	}
	if n, ok := fm["amount_cents"].(float64); !ok || n != 23456 {
		t.Errorf("amount_cents 应为整数数字 23456（不是字符串）: %#v", fm["amount_cents"])
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "23456") {
		t.Errorf("PATCH 后金额应刷新")
	}
	// 非法 amount_cents：前端中文报错且不发 PATCH。
	if err := tt.Click("补充/编辑"); err != nil {
		t.Fatalf("click 补充/编辑 third: %v", err)
	}
	tt.Frame()
	if err := tt.Click("编辑字段 金额（分）"); err != nil {
		t.Fatalf("click 金额 input again: %v", err)
	}
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("12.5")
	tt.Frame()
	if err := tt.Click("纠正并保存"); err != nil {
		t.Fatalf("click save bad amount: %v", err)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "金额（分）必须是整数") {
		t.Errorf("非法 amount_cents 应中文校验报错\n%s", strings.Join(tt.Texts(), "\n"))
	}
	if len(patchBodies) != 2 {
		t.Errorf("非法 amount_cents 不应发 PATCH，got %d", len(patchBodies))
	}

	// 合并只用短码：错误短码中文报错不发 PATCH；正确短码映射为同批次内部 ID。
	cosChatImportTestReset(t)
	srvM := newCosChatImportTestSrv(t)
	srvM.list = func(q url.Values) (int, string) { return 200, `{"items":[]}` }
	m1 := cosChatImportSyntheticCandidate("cand_merge_111111", "task", "uvd", "uvd.request_vehicle", "合并候选甲", "pending")
	m2 := cosChatImportSyntheticCandidate("cand_merge_222222", "task", "uvd", "uvd.request_vehicle", "合并候选乙", "pending")
	m1.BatchID, m2.BatchID = "batch-merge", "batch-merge"
	var mergeBodies []map[string]any
	srvM.patch = func(id string, body map[string]any) (int, string) {
		mergeBodies = append(mergeBodies, body)
		return cosChatImportTestPatchResp(m1, body)
	}
	panelM := cosChatImportTestPanel(srvM.srv, "TEN-MG", "ops", "运营经理")
	cosChatImportSeed(cosChatImportGet(), "TEN-MG", []cosChatImportCandidate{m1, m2})
	ttM := cosChatImportRender(t, a, panelM, 1440, 2000)
	cosChatImportClickNth(t, ttM, "合并", 0)
	ttM.Frame()
	texts = strings.Join(ttM.Texts(), "\n")
	if !strings.Contains(texts, "合并目标短码") {
		t.Errorf("合并面板应使用短码输入\n%s", texts)
	}
	cosChatImportAssertNoRawIDs(t, texts, m1.ID, m2.ID)
	if err := ttM.Click("合并目标短码"); err != nil {
		t.Fatalf("click 合并目标短码: %v", err)
	}
	ttM.Frame()
	ttM.Type("BADCODE")
	ttM.Frame()
	if err := ttM.Click("确认合并"); err != nil {
		t.Fatalf("click confirm bad merge: %v", err)
	}
	ttM.Frame()
	if !strings.Contains(strings.Join(ttM.Texts(), "\n"), "未找到该短码对应的同批次候选，请从列表选择") {
		t.Errorf("错误短码应中文报错\n%s", strings.Join(ttM.Texts(), "\n"))
	}
	if len(mergeBodies) != 0 {
		t.Errorf("错误短码不应发 PATCH")
	}
	if err := ttM.Click("合并目标短码"); err != nil {
		t.Fatalf("click merge input again: %v", err)
	}
	ttM.Frame()
	ttM.Key(ui.Cmd, ui.KeyA)
	code2 := cosChatImportShortCode(m2.ID)
	ttM.Type(code2)
	ttM.Frame()
	if err := ttM.Click("确认合并"); err != nil {
		t.Fatalf("click confirm valid merge: %v", err)
	}
	cosWaitFor(t, "merge shortcode PATCH", func() bool { return len(mergeBodies) == 1 && !cosChatImportGet().actBusy[m1.ID] })
	ttM.Frame()
	if mergeBodies[0]["merged_into"] != m2.ID || mergeBodies[0]["status"] != "merged" {
		t.Errorf("短码应映射为同批次内部 ID: %+v", mergeBodies[0])
	}
	texts = strings.Join(ttM.Texts(), "\n")
	if !strings.Contains(texts, "已合并到 #"+code2) {
		t.Errorf("合并回执应显示短码: %s", texts)
	}
	cosChatImportAssertNoRawIDs(t, texts, m1.ID, m2.ID)
	srv.assertOnlyChatImports(t)
	srvM.assertOnlyChatImports(t)
}

func TestCosChatImportResponsivePanelsAndMultiSessions(t *testing.T) {
	cosChatImportTestReset(t)
	srv := newCosChatImportTestSrv(t)
	srv.list = func(q url.Values) (int, string) { return 200, `{"items":[]}` }
	panel := cosChatImportTestPanel(srv.srv, "TEN-RP", "ops", "运营经理")
	a := &App{}
	mk := func() (cosChatImportCandidate, cosChatImportCandidate) {
		c1 := cosChatImportSyntheticCandidate("cand_resp_111111", "task", "uvd", "uvd.dispatch_plan", "响应式候选甲", "pending")
		c1.Fields = map[string]any{"owner_name": "测试负责人", "depart_time": "08:30", "routes": "线路甲→线路乙"}
		c1.MissingFields = []string{"vehicle_code"}
		c2 := cosChatImportSyntheticCandidate("cand_resp_222222", "task", "uvd", "uvd.request_vehicle", "响应式候选乙", "pending")
		return c1, c2
	}
	for _, width := range []int{768, 390} {
		h := 3600
		// 编辑面板
		cosChatImportSeed(cosChatImportGet(), "TEN-RP", func() []cosChatImportCandidate { c1, _ := mk(); return []cosChatImportCandidate{c1} }())
		tt := cosChatImportRender(t, a, panel, width, h)
		if err := tt.Click("补充/编辑"); err != nil {
			t.Fatalf("width %d click 补充/编辑: %v", width, err)
		}
		tt.Frame()
		if over := cosUXOverflowTexts(tt, float32(width)); len(over) > 0 {
			t.Errorf("width %d 编辑面板横向溢出：%v", width, over)
		}
		for _, label := range []string{"纠正并保存", "标记需补充", "取消"} {
			r, ok := cosChatImportFindMaxRect(tt, label)
			if !ok || r.H < 44 || r.W < 44 {
				t.Errorf("width %d 编辑面板触控 %q 命中不足: ok=%v r=%+v", width, label, ok, r)
			}
		}
		if width == 390 {
			cosP0MaybeShot(t, tt, "chat-import-edit-390.png")
		}
		// 合并面板
		cosChatImportSeed(cosChatImportGet(), "TEN-RP", func() []cosChatImportCandidate { c1, c2 := mk(); return []cosChatImportCandidate{c1, c2} }())
		ttM := cosChatImportRender(t, a, panel, width, h)
		cosChatImportClickNth(t, ttM, "合并", 0)
		ttM.Frame()
		if over := cosUXOverflowTexts(ttM, float32(width)); len(over) > 0 {
			t.Errorf("width %d 合并面板横向溢出：%v", width, over)
		}
		cosChatImportAssertNoRawIDs(t, strings.Join(ttM.Texts(), "\n"), "cand_resp_111111", "cand_resp_222222")
		for _, label := range []string{"确认合并", "取消"} {
			r, ok := cosChatImportFindMaxRect(ttM, label)
			if !ok || r.H < 44 || r.W < 44 {
				t.Errorf("width %d 合并面板触控 %q 命中不足: ok=%v r=%+v", width, label, ok, r)
			}
		}
		// 忽略面板
		cosChatImportSeed(cosChatImportGet(), "TEN-RP", func() []cosChatImportCandidate { c1, c2 := mk(); return []cosChatImportCandidate{c1, c2} }())
		ttI := cosChatImportRender(t, a, panel, width, h)
		cosChatImportClickNth(t, ttI, "忽略", 0)
		ttI.Frame()
		if over := cosUXOverflowTexts(ttI, float32(width)); len(over) > 0 {
			t.Errorf("width %d 忽略面板横向溢出：%v", width, over)
		}
		for _, label := range []string{"确认忽略", "取消"} {
			r, ok := cosChatImportFindMaxRect(ttI, label)
			if !ok || r.H < 44 || r.W < 44 {
				t.Errorf("width %d 忽略面板触控 %q 命中不足: ok=%v r=%+v", width, label, ok, r)
			}
		}
		// 多会话导出包列表
		st := cosChatImportGet()
		cosChatImportResetState(st)
		st.tenant = "TEN-RP"
		st.loaded = true
		st.flowKind = "package"
		st.stepImport, st.stepParse, st.stepList = "ok", "ok", "ok"
		st.pkgFile = &cosChatImportFile{Name: "测试导出包-含多个很长的会话名称用于验证窄屏不会横向溢出.zip", Size: 20480}
		st.pkg = &cosChatImportExportPackage{
			SourceFormat: "zip", SourceTool: "测试导出工具", FileName: st.pkgFile.Name,
			Chats: []cosChatImportExportChat{
				{Index: 0, ChatKey: "chat_long_a", ChatName: "测试会话甲-很长很长的群聊名称用于窄屏截断验证", FileName: "a.txt", SourceFormat: "txt", MessageCount: 120, DateMin: "2026-01-01", DateMax: "2027-01-02"},
				{Index: 1, ChatKey: "chat_long_b", ChatName: "测试会话乙-另一个很长的群聊名称用于窄屏换行验证", FileName: "b.txt", SourceFormat: "jsonl", MessageCount: 50, DateMin: "2027-01-01", DateMax: "2027-01-02"},
			},
		}
		st.pkgChats = st.pkg.Chats
		st.pkgSelected = map[string]bool{"chat_long_a": true}
		st.pkgImported = map[string]bool{}
		ttP := cosChatImportRender(t, a, panel, width, h)
		ttP.Frame()
		if over := cosUXOverflowTexts(ttP, float32(width)); len(over) > 0 {
			t.Errorf("width %d 多会话列表横向溢出：%v", width, over)
		}
		for _, label := range []string{"选择导出包", "解析导出包", "导入所选会话"} {
			r, ok := cosChatImportFindMaxRect(ttP, label)
			if !ok || r.H < 44 || r.W < 44 {
				t.Errorf("width %d 多会话触控 %q 命中不足: ok=%v r=%+v", width, label, ok, r)
			}
		}
		if width == 390 {
			cosP0MaybeShot(t, ttP, "chat-import-package-390.png")
		}
	}
	srv.assertOnlyChatImports(t)
}
