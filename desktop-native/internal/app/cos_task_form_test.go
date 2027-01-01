package app

// 任务生成单纯函数测试：本地预筛正/反例、幂等单号、报价/建单/调车 payload、
// 到达时间重算、跳过原因映射、距离来源口径、目录过滤/默认车型、容错解码。

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestCosTaskFormPrefilter(t *testing.T) {
	positive := []string{
		// 多站 + 数量（阿拉伯数字）
		"FN4 辆 Z036 来3辆 BH来3辆。BE来1辆，Z070 来1辆 BG来2辆，Z065来1辆",
		// 中文数量 + 无人车 + 多站
		"Z036两辆大方无人车/BH两辆/FN四辆/Z070一辆",
		// 中文数量 + 无人车（单站）
		"DA来三个无人车",
		"来两台无人车",
		"需要安排三个无人车",
		"无人车两辆",
		// 车号清单 + @站点
		"冀316FN0630 316W\n冀316FN0630 316W\n@赵希奎 FN",
		// 单站 + 数量 + 叫车动作
		"FN来2辆",
		"Z070 来1辆",
		// 全角数字/大写编码
		"ＦＮ来２辆",
		"316DA 来 3 台",
	}
	for _, text := range positive {
		if !cosTaskFormPrefilter(text) {
			t.Errorf("叫车文本应命中预筛：%q", text)
		}
	}
	negative := []string{
		"今天在线多少车",
		"316DA是什么",
		"316DA 是什么？",
		"今天有几辆车在途",
		"R10 还有多少没确认？",
		"Z036 今天跑了几趟？",
		"316Z065 是哪家门店",
		"帮我查一下今天各站点的订单",
		"车号 冀316FN0630 今天在线吗",
		"今天在线有三台无人车",
		"昨天用了三台无人车",
		"汇总一下BH的3辆车状态",
		"316BG 和 316DA 是什么关系",
		"今天订单有多少？",
		"",
		"   ",
	}
	for _, text := range negative {
		if cosTaskFormPrefilter(text) {
			t.Errorf("普通提问/状态文本不应命中预筛：%q", text)
		}
	}
}

func TestCosTaskFormOrderNo(t *testing.T) {
	now := time.Date(2027, 1, 1, 9, 5, 6, 0, time.UTC)
	got := cosTaskFormOrderNo(now, "ab12cd34", 3)
	if got != "TMP-270101-ab12cd34-03" {
		t.Fatalf("order_no = %q", got)
	}
	if got := cosTaskFormOrderNo(now, "ab12cd34", 15); got != "TMP-270101-ab12cd34-15" {
		t.Fatalf("order_no unit15 = %q", got)
	}
	long := strings.Repeat("x", 120)
	if n := len(cosTaskFormOrderNo(now, long, 1)); n > 80 {
		t.Fatalf("order_no 长度 %d > 80", n)
	}
	bid := cosTaskFormNewBatchID(now)
	if len(bid) != 8 {
		t.Fatalf("batchID 长度 = %d（%q）", len(bid), bid)
	}
	bid2 := cosTaskFormNewBatchID(now.Add(time.Second))
	if bid == bid2 {
		t.Fatalf("不同批次不应生成相同 batchID：%q", bid)
	}
	// 重试沿用同一 batchID 时单号稳定不变
	if a, b := cosTaskFormOrderNo(now, bid, 2), cosTaskFormOrderNo(now.Add(time.Hour), bid, 2); a != b {
		t.Fatalf("同批次重试单号应稳定：%q vs %q", a, b)
	}
}

func TestCosTaskFormArrivalAndPayloads(t *testing.T) {
	now := time.Date(2027, 1, 1, 2, 0, 0, 0, time.UTC) // 10:00+08
	travel := 32
	arrival := cosTaskFormArrivalAt(now, travel)
	if got := arrival.Format(time.RFC3339); got != "2027-01-01T02:32:00Z" {
		t.Fatalf("arrival = %s", got)
	}
	u := cosTaskFormSubmitUnit{
		UnitNo: 1, OrderNo: "TMP-270101-ab12cd34-01",
		OriginCode: "316DA", OriginName: "顺丰速运（花园道店）",
		DestCode: "316FN", DestName: "顺丰速运（后屯店）",
		DistanceKM: 15.9, TravelMinutes: travel, VehicleModel: "X6",
		Billable: true, OrderType: "临时需求", VehicleCode: "X6T0001",
	}
	q := cosTaskFormQuoteBody(u)
	if q["vehicle"] != "X6" || q["trips"] != 1 || q["distance_km"] != 15.9 {
		t.Errorf("报价 payload 基础字段不对：%+v", q)
	}
	if q["route_from"] != "316DA 顺丰速运（花园道店）" || q["route_to"] != "316FN 顺丰速运（后屯店）" {
		t.Errorf("报价 route_from/route_to 不对：%+v", q)
	}
	if q["billable"] != true {
		t.Errorf("报价 billable 应为 true：%+v", q)
	}
	if _, ok := q["customer_id"]; ok {
		t.Errorf("报价不应带 customer_id（不把货名塞客户字段）：%+v", q)
	}
	if len(q) != 6 {
		t.Errorf("报价 payload 字段数 = %d，want 6：%+v", len(q), q)
	}

	d := cosTaskFormDispatchBody(now, "QT-1", u)
	if d["quote_id"] != "QT-1" || d["order_no"] != u.OrderNo || d["plate_hint"] != "X6T0001" {
		t.Errorf("建单 payload 基础字段不对：%+v", d)
	}
	if d["role"] != "operations" || d["boxes"] != "1" || d["order_type"] != "临时需求" {
		t.Errorf("建单 payload role/boxes/order_type 不对：%+v", d)
	}
	if d["window_start"] != "2027-01-01T02:00:00Z" {
		t.Errorf("window_start 应为提交时刻：%v", d["window_start"])
	}
	if d["promised_at"] != "2027-01-01T02:32:00Z" || d["window_end"] != "2027-01-01T02:32:00Z" {
		t.Errorf("promised_at/window_end 应按提交时刻+行程重算：%v / %v", d["promised_at"], d["window_end"])
	}
	ws, _ := time.Parse(time.RFC3339, d["window_start"].(string))
	we, _ := time.Parse(time.RFC3339, d["window_end"].(string))
	if we.Sub(ws) != time.Duration(travel)*time.Minute {
		t.Errorf("到达窗时长 = %v，want %d 分钟", we.Sub(ws), travel)
	}
	if _, ok := d["customer_id"]; ok {
		t.Errorf("建单不应带 customer_id：%+v", d)
	}
	if len(d) != 9 {
		t.Errorf("建单 payload 字段数 = %d，want 9：%+v", len(d), d)
	}
	// 不指定车辆时 plate_hint 为空字符串，仍按契约调用自动调车
	u2 := u
	u2.VehicleCode = ""
	if d2 := cosTaskFormDispatchBody(now, "QT-1", u2); d2["plate_hint"] != "" {
		t.Errorf("不指定车辆 plate_hint 应为空串：%v", d2["plate_hint"])
	}
	if a := cosTaskFormAutoDispatchBody("TSK-1"); a["task_id"] != "TSK-1" || len(a) != 1 {
		t.Errorf("auto-dispatch payload 不对：%+v", a)
	}
}

func TestCosTaskFormSkipReasonText(t *testing.T) {
	cases := []struct {
		reason, plate, want string
	}{
		{"no_vehicle", "", "当前没有合适车辆（不硬排）"},
		{"over_capacity", "", "今日趟数或里程已达上限"},
		{"not_due_yet", "", "还没到出发时间窗"},
		{"approval_required", "", "预排被治理闸拦下，待审批"},
		{"plate_hint_unavailable", "X6T0001", "指定车辆 X6T0001 当前不可用（不换车）"},
		{"plate_hint_unavailable", "", "指定车辆当前不可用（不换车）"},
		{"already_auto_dispatched", "", "这张任务已经预排过"},
		{"daily_ramp_limit", "", "今日预排额度已用完"},
		{"receipt_failed", "", "内部预排回执失败，任务保留待排"},
		{"missing_trips", "", "任务缺少趟次信息，未预排"},
		{"unknown_future_reason", "", "未预排（原因：unknown_future_reason）"},
	}
	for _, c := range cases {
		if got := cosTaskFormSkipReasonText(c.reason, c.plate); got != c.want {
			t.Errorf("skip reason %q = %q, want %q", c.reason, got, c.want)
		}
	}
	for _, s := range []string{"no_vehicle", "over_capacity", "not_due_yet", "approval_required", "plate_hint_unavailable", "daily_ramp_limit", "receipt_failed"} {
		got := cosTaskFormSkipReasonText(s, "X6T0001")
		if strings.Contains(got, "已派车") || strings.Contains(got, "成功") {
			t.Errorf("跳过原因 %q 不能写成成功派车：%q", s, got)
		}
	}
}

func TestCosTaskFormDistanceSourceAndStationLabel(t *testing.T) {
	if got := cosTaskFormDistanceSourceLabel("history_avg", 3); got != "历史均距（3 趟）" {
		t.Errorf("history_avg = %q", got)
	}
	if got := cosTaskFormDistanceSourceLabel("history_avg", 0); got != "历史均距" {
		t.Errorf("history_avg no trips = %q", got)
	}
	est := cosTaskFormDistanceSourceLabel("coordinate_estimate", 0)
	if !strings.Contains(est, "坐标估算") || !strings.Contains(est, "非实测") {
		t.Errorf("coordinate_estimate 必须标明坐标估算/非实测：%q", est)
	}
	if strings.Contains(cosTaskFormDistanceSourceLabel("coordinate_estimate", 92), "实测（") {
		t.Errorf("坐标估算不能写成实测")
	}
	if got := cosTaskFormStationLabel("316DA", "顺丰速运（花园道店）"); got != "316DA 顺丰速运（花园道店）" {
		t.Errorf("station label = %q", got)
	}
	if got := cosTaskFormStationLabel("316FN", ""); got != "316FN" {
		t.Errorf("station label empty name = %q", got)
	}
	if got := cosTaskFormStationLabel("316FN", "316FN 顺丰速运（后屯店）"); got != "316FN 顺丰速运（后屯店）" {
		t.Errorf("station label should not duplicate code: %q", got)
	}
	if !cosTaskFormIsEstimateSource("coordinate_estimate") || cosTaskFormIsEstimateSource("history_avg") {
		t.Errorf("估算来源判定错误")
	}
}

const cosTaskFormTestCatalogJSON = `{
  "origin_default": {"code":"316DA","name":"顺丰速运（花园道店）","city_area":"廊坊"},
  "stations": [
    {"code":"316BH","name":"顺丰速运（北昌新苑店）","city_area":"廊坊","aliases":["BH"],"source":"alias","lat":39.5,"lng":116.6,"trip_count":3},
    {"code":"316BG","name":"顺丰速运（固安分店）","city_area":"廊坊","aliases":["BG"],"source":"alias"},
    {"code":"316FN","name":"顺丰速运（后屯店）","city_area":"廊坊","aliases":["FN"],"source":"alias"},
    {"code":"316Z036","name":"顺丰速运（永清分店）","city_area":"廊坊","aliases":["Z036"],"source":"alias"},
    {"code":"316Z065","name":"顺丰速运（永清同场营业分店）","city_area":"廊坊","aliases":["Z065"],"source":"alias","coord_source":"same_name_upstream"}
  ],
  "models": [
    {"code":"X6","label":"新石器 X6","fleet_count":15},
    {"code":"X3","label":"新石器 X3","fleet_count":0},
    {"code":"A","label":"A（未在计价表）","fleet_count":2,"quotable":false},
    {"code":"X6TMAX","label":"X6TMAX（未在计价表）","fleet_count":2,"quotable":false}
  ],
  "note": "站点目录测试"
}`

func TestCosTaskFormCatalogFilterAndDefaultModel(t *testing.T) {
	var cat cosTaskFormCatalog
	if err := json.Unmarshal([]byte(cosTaskFormTestCatalogJSON), &cat); err != nil {
		t.Fatalf("catalog 解码失败：%v", err)
	}
	// 默认选 fleet_count 最大的可报价车型（X6=15；A/X6TMAX 不可报价不参与）
	if got := cosTaskFormDefaultModel(cat.Models); got != "X6" {
		t.Fatalf("默认车型 = %q，want X6", got)
	}
	// 编码/名称/别名过滤（大小写不敏感）
	for _, q := range []string{"316Z065", "z065", "Z065", "永清同场"} {
		list := cosTaskFormFilterStations(&cat, q, false)
		if len(list) != 1 || list[0].Code != "316Z065" {
			t.Errorf("搜索 %q 应找到 316Z065，got %+v", q, list)
		}
	}
	for _, q := range []string{"316BG", "bg", "固安"} {
		list := cosTaskFormFilterStations(&cat, q, false)
		if len(list) != 1 || list[0].Code != "316BG" {
			t.Errorf("搜索 %q 应找到 316BG，got %+v", q, list)
		}
	}
	// 默认起点也可作为候选被搜索到
	if list := cosTaskFormFilterStations(&cat, "DA", true); len(list) != 1 || list[0].Code != "316DA" {
		t.Errorf("includeOrigin 搜索 DA 应找到 316DA，got %+v", list)
	}
	if list := cosTaskFormFilterStations(&cat, "不存在的站", false); len(list) != 0 {
		t.Errorf("无匹配应返回空：%+v", list)
	}
	if stn, ok := cosTaskFormFindStation(&cat, "FN"); !ok || stn.Code != "316FN" {
		t.Errorf("按别名 FN 解析失败：%+v %v", stn, ok)
	}
	// 对象映射形态的车型目录也兼容
	var alt struct {
		Models cosTaskFormModelList `json:"models"`
	}
	if err := json.Unmarshal([]byte(`{"models":{"X6":{"label":"X6","fleet_count":15},"W":{"label":"W","fleet_count":4}}}`), &alt); err != nil {
		t.Fatalf("对象映射 models 解码失败：%v", err)
	}
	if len(alt.Models) != 2 || cosTaskFormDefaultModel(alt.Models) != "X6" {
		t.Errorf("models map 解码不对：%+v", alt.Models)
	}
	// 弹性列表：单字符串/对象项都不丢
	var parsed cosTaskFormParseResp
	if err := json.Unmarshal([]byte(`{"kind":"multi_station","warnings":"只有一条提醒","unresolved":[{"token":"XX","quantity":2},"未知站点"],"note":"说明"}`), &parsed); err != nil {
		t.Fatalf("parse 弹性字段解码失败：%v", err)
	}
	if len(parsed.Warnings) != 1 || parsed.Warnings[0] != "只有一条提醒" {
		t.Errorf("warnings 单字符串兼容失败：%+v", parsed.Warnings)
	}
	if len(parsed.Unresolved) != 2 || !strings.Contains(parsed.Unresolved[0], "XX") || parsed.Unresolved[1] != "未知站点" {
		t.Errorf("unresolved 对象项应保留：%+v", parsed.Unresolved)
	}
}

func TestCosTaskFormPlanGroupsAndPossibleUnassigned(t *testing.T) {
	plan := &cosTaskFormPlanResp{
		Units: []cosTaskFormUnit{
			{UnitNo: 1, DestCode: "316FN", DestName: "顺丰速运（后屯店）", DistanceKM: 12.3, DistanceSource: "coordinate_estimate", TravelMinutes: 25, ArrivalAt: "2027-01-01T02:25:00Z", VehicleCode: "X6T0002"},
			{UnitNo: 2, DestCode: "316FN", DestName: "顺丰速运（后屯店）", DistanceKM: 12.3, DistanceSource: "coordinate_estimate", TravelMinutes: 25, ArrivalAt: "2027-01-01T02:25:00Z", VehicleCode: "X6T0001"},
			{UnitNo: 3, DestCode: "316BG", DestName: "顺丰速运（固安分店）", DistanceKM: 10.2, DistanceSource: "history_avg", HistoryTrips: 2, TravelMinutes: 21, ArrivalAt: "2027-01-01T02:21:00Z", Verdict: "no_vehicle"},
		},
		Vehicles: []cosTaskFormVehicle{
			{VehicleCode: "X6T0001", PlateNo: "冀A10001", Model: "X6", Status: "online", TodayTrips: 0},
			{VehicleCode: "X6T0002", PlateNo: "冀A10002", Model: "X6", Status: "online", TodayTrips: 1},
			{VehicleCode: "X6T0090", PlateNo: "冀A10090", Model: "X6", Status: "online", TodayTrips: 3, BlockedReason: "over_trip_limit"},
		},
	}
	groups := cosTaskFormStationGroups(plan)
	if len(groups) != 2 || groups[0].Code != "316FN" || groups[0].Count != 2 || groups[1].Code != "316BG" || groups[1].Count != 1 {
		t.Fatalf("站点分组不对：%+v", groups)
	}
	if groups[0].Source != "coordinate_estimate" || groups[0].Travel != 25 {
		t.Errorf("分组距离/行程不对：%+v", groups[0])
	}
	st := &cosTaskFormState{plan: plan, selected: map[int]string{1: "X6T0090", 2: "", 3: "X6T0001"}}
	if n := cosTaskFormPossibleUnassigned(st); n != 2 {
		t.Fatalf("可能未派 = %d，want 2（#1 指定超限车 + #2 不指定）", n)
	}
	// 短选项只留车牌与一句状态；车型由上方统一选择，超限车不重复趟数。
	lbl := cosTaskFormVehicleOptionLabel(plan.Vehicles[2])
	if lbl != "冀A10090 · 今日已排满 3 趟" {
		t.Errorf("超限车选项 = %q", lbl)
	}
	if lbl := cosTaskFormVehicleOptionLabel(plan.Vehicles[0]); lbl != "冀A10001 · 已排 0 趟" {
		t.Errorf("可用车选项 = %q", lbl)
	}
	for _, unwanted := range []string{"选择 ", "X6", "不可派："} {
		if strings.Contains(lbl, unwanted) {
			t.Errorf("车辆短选项不应含 %q：%s", unwanted, lbl)
		}
	}
}

func TestCosTaskFormReadbackAndStatusText(t *testing.T) {
	d := &cosTaskFormDispatchOut{
		Commitment: cosTaskFormCommitmentOut{ID: "CMT-1", Status: "in_progress"},
		Task:       &cosTaskFormTaskOut{ID: "TSK-1", Status: "planned", Context: map[string]any{"plate_hint": "X6T0001"}},
		Received:   1,
		Receipts:   []cosTaskFormReceiptOut{{TripNo: 1, PlateNo: "冀A10001"}},
	}
	txt := cosTaskFormReadbackText(d)
	for _, want := range []string{"回读：", "承诺 CMT-1", "任务 TSK-1", "回执 1 条", "实际车辆 冀A10001"} {
		if !strings.Contains(txt, want) {
			t.Errorf("回读文案缺 %q：%s", want, txt)
		}
	}
	if got := cosTaskFormResultStatusText(&cosTaskFormUnitResult{Status: cosTaskFormStatusSkipped}); got != "已建单 · 未预排" {
		t.Errorf("skipped 状态文案 = %q（不能写成功派车）", got)
	}
	if got := cosTaskFormResultStatusText(&cosTaskFormUnitResult{Status: cosTaskFormStatusDispatched}); got != "已建单 · 已预排" {
		t.Errorf("dispatched 状态文案 = %q", got)
	}
	if got := cosTaskFormResultStatusText(&cosTaskFormUnitResult{Status: cosTaskFormStatusConflict}); !strings.Contains(got, "单号已存在") {
		t.Errorf("conflict 状态文案 = %q", got)
	}
	// 后端回执未齐时任务状态是 working（transport.record_receipt），不能把 raw 英文直接回给运营。
	for _, st := range []string{"working", "in_progress", "running", "executing"} {
		if got := cosTaskFormStatusText(st); got != "执行中" {
			t.Errorf("状态 %q 文案 = %q，want 执行中", st, got)
		}
	}
	// 无回执时：task.context.vehicle 是报价车型（X6）、plate_hint 是指定提示，都不是实际车辆。
	noReceipt := &cosTaskFormDispatchOut{
		Commitment: cosTaskFormCommitmentOut{ID: "CMT-31", Status: "active"},
		Task: &cosTaskFormTaskOut{ID: "TSK-31", Status: "queued",
			Context: map[string]any{"vehicle": "X6", "plate_hint": "X6T31EE"}},
		Received: 0,
	}
	got := cosTaskFormReadbackText(noReceipt)
	if strings.Contains(got, "实际车辆") {
		t.Errorf("无回执不能显示「实际车辆」：%s", got)
	}
	if strings.Contains(got, "实际车辆 X6") || strings.Contains(got, "实际车辆 X6T31EE") {
		t.Errorf("不能把车型/指定车写成实际车辆：%s", got)
	}
	if !strings.Contains(got, "指定 X6T31EE（未派）") {
		t.Errorf("无回执可展示指定提示（未派），got：%s", got)
	}
	// 只有 context.vehicle（报价车型，且不是 plate_hint）：既没有实际车辆，也不编指定车
	onlyModel := &cosTaskFormDispatchOut{
		Commitment: cosTaskFormCommitmentOut{ID: "CMT-32", Status: "active"},
		Task:       &cosTaskFormTaskOut{ID: "TSK-32", Status: "queued", Context: map[string]any{"vehicle": "X6"}},
		Received:   0,
	}
	gotModel := cosTaskFormReadbackText(onlyModel)
	if strings.Contains(gotModel, "实际车辆") || strings.Contains(gotModel, "X6") {
		t.Errorf("只剩报价车型时不能把它显示成车辆/实际车辆：%s", gotModel)
	}
	// 有回执时以回执车牌为实际车辆（即使 context.vehicle 是报价车型）
	withReceipt := &cosTaskFormDispatchOut{
		Commitment: cosTaskFormCommitmentOut{ID: "CMT-33", Status: "active"},
		Task: &cosTaskFormTaskOut{ID: "TSK-33", Status: "done",
			Context: map[string]any{"vehicle": "X6", "plate_hint": "X6T31EE"}},
		Received: 1,
		Receipts: []cosTaskFormReceiptOut{{TripNo: 1, PlateNo: "冀A10001"}},
	}
	gotReceipt := cosTaskFormReadbackText(withReceipt)
	if !strings.Contains(gotReceipt, "实际车辆 冀A10001") {
		t.Errorf("有回执应显示回执车牌为实际车辆：%s", gotReceipt)
	}
	if strings.Contains(gotReceipt, "实际车辆 X6") || strings.Contains(gotReceipt, "指定 ") {
		t.Errorf("有回执时不应把车型/指定提示写进实际车辆：%s", gotReceipt)
	}
	if p := cosTaskFormDispatchPlate(noReceipt); p != "" {
		t.Errorf("无回执时 DispatchPlate 应为空，got %q", p)
	}
	if p := cosTaskFormDispatchPlate(withReceipt); p != "冀A10001" {
		t.Errorf("有回执时 DispatchPlate 应为回执车牌，got %q", p)
	}
	// 后端实际 blocked_reason 全量映射（含 retire/台账缺失/实时状态未知等）
	blocked := []string{"offline", "charging", "maintenance", "retired", "db_status_unavailable", "db_not_registered", "dormant", "in_transit", "over_trip_limit", "live_status_unknown"}
	for _, r := range blocked {
		got := cosTaskFormBlockedReasonText(r)
		if got == "" || got == r && r != "" {
			t.Errorf("blocked_reason %q 未映射成中文：%q", r, got)
		}
	}
}
