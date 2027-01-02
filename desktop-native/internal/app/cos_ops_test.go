package app

// 无人车运营作业（排车/派车/换车/装卸确认）守卫：
// 分组纯函数、到站待卸筛选、实时单 matched 筛选、换车候选排序、客户端代理请求形状/错误透传。

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func fptr(v float64) *float64 { return &v }

func TestCosOpsGroupBoard(t *testing.T) {
	board := &cosOpsPlanBoard{
		Counts: map[string]any{"total": float64(3), "unassigned_live": float64(1)},
		ByVehicle: []cosOpsPlanVehicle{
			{VehicleCode: "V1", VehiclePlate: "鲁B002", BatteryPct: fptr(77)},
			{VehicleCode: "V2", VehiclePlate: "鲁B001", BatteryPct: fptr(60)},
		},
		Rows: []cosOpsPlanRow{
			{TaskID: 1, TaskNo: "T-B", VehicleCode: "", PlannedDepartAt: "2026-12-28T09:00:00"},
			{TaskID: 2, TaskNo: "T-C", VehicleCode: "V1", PlannedDepartAt: "2026-12-28T10:00:00"},
			{TaskID: 3, TaskNo: "T-A", VehicleCode: "V1", PlannedDepartAt: "2026-12-28T08:00:00"},
			{TaskID: 4, TaskNo: "T-D", VehicleCode: "V2", PlannedDepartAt: "2026-12-28T07:00:00"},
		},
	}
	gs := cosOpsGroupBoard(board)
	if len(gs) != 3 {
		t.Fatalf("groups=%d want 3", len(gs))
	}
	// 有车组按车牌升序：鲁B001 → 鲁B002 → 待派最后
	if gs[0].VehicleCode != "V2" || gs[1].VehicleCode != "V1" || !gs[2].Unassigned {
		t.Fatalf("分组顺序不对：%+v", []string{gs[0].VehiclePlate, gs[1].VehiclePlate, gs[2].VehicleCode})
	}
	if gs[1].VehiclePlate != "鲁B002" || gs[1].BatteryPct == nil || *gs[1].BatteryPct != 77 {
		t.Fatalf("by_vehicle 元数据没挂上：%+v", gs[1])
	}
	// 同车任务按计划发车升序
	if len(gs[1].Tasks) != 2 || gs[1].Tasks[0].TaskNo != "T-A" || gs[1].Tasks[1].TaskNo != "T-C" {
		t.Fatalf("任务排序不对：%+v", gs[1].Tasks)
	}
	if len(gs[2].Tasks) != 1 || gs[2].Tasks[0].TaskNo != "T-B" || !gs[2].Unassigned {
		t.Fatalf("待派组不对：%+v", gs[2])
	}
	if cosOpsCountInt(board.Counts, "total") != 3 || cosOpsCountInt(board.Counts, "unassigned_live") != 1 {
		t.Fatal("counts 读取不对")
	}
	if cosOpsCountInt(nil, "x") != 0 {
		t.Fatal("nil counts 应为 0")
	}
}

func TestCosOpsUnloadTargets(t *testing.T) {
	// 真实数据口径（2026-12-29 本地无人车租户实测）：平台 raw status=arrived 的任务
	// effective_status 可能是 completed/enroute，旧实现用 effective_status 会把全部待卸滤成 0。
	trueP := true
	falseP := false
	items := []cosPlatformTask{
		// 到站待卸：raw arrived、effective 各异 → 都应是候选（旧实现会把 C/D 滤掉）
		{TaskNo: "A", EffectiveStatus: "arrived", Status: "arrived", TaskID: 1, Billing: 1},
		{TaskNo: "B", EffectiveStatus: "arrived", Status: "arrived", TaskID: 2, Billing: 1, UnloadedAt: "2026-12-28T08:00:00"},
		{TaskNo: "C", EffectiveStatus: "completed", Status: "arrived", TaskID: 3, Billing: 1},
		{TaskNo: "D", EffectiveStatus: "enroute", Status: "arrived", TaskID: 4, Billing: 1},
		// 已完成但缺卸货确认：DP- 带货单 → 候选；OP- 空车（billing=0）→ 排除；OP- 带货单 → 候选
		{TaskNo: "E", EffectiveStatus: "completed", Status: "completed", TaskID: 5, Billing: 1},
		{TaskNo: "OP-50068888", EffectiveStatus: "completed", Status: "completed", TaskID: 6, Billing: 0},
		{TaskNo: "OP-50068889", EffectiveStatus: "completed", Status: "completed", TaskID: 7, Billing: 1},
		// 代点标记：有货单代点自身 → 候选；代点目标分支 → 候选；其余状态 → 排除
		{TaskNo: "F", Status: "unloading", TaskID: 8, Billing: 1, CanProxyUnload: &trueP},
		{TaskNo: "G", Status: "dispatched", TaskID: 9, Billing: 1, UnloadTargetCanProxyUnload: &trueP, UnloadTargetTaskID: 90},
		{TaskNo: "H", Status: "enroute", TaskID: 10, Billing: 1, UnloadTargetCanProxyUnload: &falseP, UnloadTargetTaskID: 0},
		// 无 task_id → 排除；unloaded_at 非空 → 排除；cancelled → 排除
		{TaskNo: "I", EffectiveStatus: "arrived", Status: "arrived", TaskID: 0, Billing: 1},
		{TaskNo: "J", Status: "completed", TaskID: 11, Billing: 1, UnloadedAt: "2026-12-28T09:00:00"},
		{TaskNo: "K", Status: "cancelled", TaskID: 12, Billing: 1},
	}
	got := cosOpsUnloadTargets(items)
	want := []string{"A", "C", "D", "E", "OP-50068889", "F", "G"}
	if len(got) != len(want) {
		t.Fatalf("到站待卸筛选条数不对：got=%d want=%d (%+v)", len(got), len(want), got)
	}
	for i, w := range want {
		if got[i].TaskNo != w {
			t.Fatalf("第 %d 条不对：got=%s want=%s", i, got[i].TaskNo, w)
		}
	}
}

func TestCosOpsUnloadConfirmTarget(t *testing.T) {
	trueP := true
	falseP := false
	cases := []struct {
		name      string
		tk        cosPlatformTask
		wantID    int
		wantProxy bool
	}{
		{"代点目标分支", cosPlatformTask{TaskID: 1, UnloadTargetCanProxyUnload: &trueP, UnloadTargetTaskID: 90}, 90, true},
		{"代点目标标记 false", cosPlatformTask{TaskID: 1, UnloadTargetCanProxyUnload: &falseP, UnloadTargetTaskID: 90}, 1, false},
		{"代点自身", cosPlatformTask{TaskID: 2, CanProxyUnload: &trueP}, 2, true},
		{"普通到站", cosPlatformTask{TaskID: 3, Status: "arrived"}, 3, false},
		{"已完成缺确认", cosPlatformTask{TaskID: 4, Status: "completed", Billing: 1}, 4, false},
	}
	for _, tc := range cases {
		id, proxy := cosOpsUnloadConfirmTarget(tc.tk)
		if id != tc.wantID || proxy != tc.wantProxy {
			t.Fatalf("%s: got id=%d proxy=%v want id=%d proxy=%v", tc.name, id, proxy, tc.wantID, tc.wantProxy)
		}
	}
}

func TestCosOpsShouldAutoOpenCard(t *testing.T) {
	if cosOpsShouldAutoOpenCard(false, false, 5) != true {
		t.Fatal("未手动收起 + 有待卸 → 应默认展开")
	}
	if cosOpsShouldAutoOpenCard(false, true, 5) {
		t.Fatal("已展开 → 不应重复展开")
	}
	if cosOpsShouldAutoOpenCard(true, false, 5) {
		t.Fatal("用户手动收起过 → 不自动展开")
	}
	if cosOpsShouldAutoOpenCard(false, false, 0) {
		t.Fatal("无待卸 → 不自动展开")
	}
}

// TestCosOpsUnloadSectionRender：真实数据形态（raw arrived / effective completed）下确认卸货按钮必须可见，
// 代点条目显示「有货单代点确认」，OP- 空车不显示（否则又是「0 条」假象）。
func TestCosOpsUnloadSectionRender(t *testing.T) {
	trueP := true
	cosOpsSt = &cosOpsState{}
	defer func() { cosOpsSt = &cosOpsState{} }()
	tk := &cosPlatformTasks{Items: []cosPlatformTask{
		{TaskNo: "DP-261229-170", TaskID: 278499, Status: "arrived", EffectiveStatus: "completed", Billing: 1,
			PlateNo: "鲁B20130T", Origin: "上马", Dest: "青岛华骏", ArrivedAt: "2026-12-29T21:28:28"},
		{TaskNo: "DP-261229-173", TaskID: 278502, Status: "arrived", EffectiveStatus: "enroute", Billing: 1,
			PlateNo: "鲁B80005T", CanProxyUnload: &trueP},
		{TaskNo: "OP-50068888", TaskID: 6, Status: "completed", EffectiveStatus: "completed", Billing: 0,
			PlateNo: "鲁B9"},
	}}
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(900).Children(func() {
			(&App{}).cosOpsUnloadSection(c, panel, themeLightForTest(), tk)
		})
	}, 1120, 920)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, w := range []string{"2 条", "确认卸货", "DP-261229-170", "DP-261229-173", "有货单代点确认"} {
		if !strings.Contains(texts, w) {
			t.Fatalf("待卸分区缺 %q\n--- texts ---\n%s", w, texts)
		}
	}
	if strings.Contains(texts, "OP-50068888") {
		t.Fatalf("OP- 空车不应出现在待卸分区\n--- texts ---\n%s", texts)
	}
	// 两击确认：第一击变「再点确认」
	if err := tt.Click("确认卸货"); err != nil {
		t.Fatalf("点确认卸货失败：%v", err)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "再点确认") {
		t.Fatal("第一击后应显示「再点确认」")
	}
}

func TestCosOpsMatchedRealtime(t *testing.T) {
	got := cosOpsMatchedRealtime([]cosOpsRealtimeOrder{
		{ID: 1, OrderNo: "RT-1", Status: "matched"},
		{ID: 2, OrderNo: "RT-2", Status: "completed"},
		{ID: 3, OrderNo: "RT-3", Status: "MATCHED"},
		{ID: 4, OrderNo: "RT-4", Status: "cancelled"},
	})
	if len(got) != 2 || got[0].OrderNo != "RT-1" || got[1].OrderNo != "RT-3" {
		t.Fatalf("matched 筛选不对：%+v", got)
	}
}

func TestCosOpsSwapVehicles(t *testing.T) {
	vs := []cosOpsVehicle{
		{Code: "V-OLD", PlateNo: "鲁B001", Status: "online", BatteryPercent: fptr(99)},
		{Code: "V-OFF", PlateNo: "鲁B002", Status: "offline", BatteryPercent: fptr(95)},
		{Code: "V-MNT", PlateNo: "鲁B003", Status: "online", BatteryPercent: fptr(90), InMaintenance: true},
		{Code: "V-LOW", PlateNo: "鲁B004", Status: "online", BatteryPercent: fptr(30)},
		{Code: "V-HI", PlateNo: "鲁B005", Status: "online", BatteryPercent: fptr(80)},
	}
	got := cosOpsSwapVehicles(vs, "V-OLD", "鲁B001")
	if len(got) != 2 || got[0].Code != "V-HI" || got[1].Code != "V-LOW" {
		t.Fatalf("换车候选过滤/排序不对：%+v", got)
	}
}

func TestCosClientOpsRequests(t *testing.T) {
	var methods, paths []string
	var lastBody map[string]any
	var unloadBodies []map[string]any
	var unloadKeys []string
	c, done := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method)
		paths = append(paths, r.URL.Path)
		if strings.HasSuffix(r.URL.Path, "/set-vehicle") || strings.HasSuffix(r.URL.Path, "/confirm-unload") || strings.HasSuffix(r.URL.Path, "/confirm-load") || strings.HasSuffix(r.URL.Path, "/agent-intents/preview") || strings.HasSuffix(r.URL.Path, "/agent-intents") {
			b, _ := io.ReadAll(r.Body)
			lastBody = map[string]any{}
			_ = json.Unmarshal(b, &lastBody)
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/platform/plan-tasks"):
			if r.URL.Query().Get("day") != "2026-12-28" {
				t.Errorf("day 参数丢了：%s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"day":"2026-12-28","counts":{"total":1},"rows":[{"task_id":7,"task_no":"DP-1"}],"by_vehicle":[]}`))
		case strings.HasSuffix(r.URL.Path, "/candidates"):
			if r.URL.Query().Get("task_no") != "DP-1" {
				t.Errorf("task_no 参数丢了")
			}
			_, _ = w.Write([]byte(`{"candidates":[{"vin":"VIN1","plate_no":"鲁B001","vehicle_status":"online","battery_pct":77}]}`))
		case strings.HasSuffix(r.URL.Path, "/set-vehicle"):
			if lastBody["vehicle_code"] == "BAD" {
				w.WriteHeader(409)
				_, _ = w.Write([]byte(`{"code":"PLATFORM_REJECTED","detail":"HOLD_A_NO_CONFIRM_SAME_VEHICLE_PRIOR_DP"}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true}`))
		case strings.HasSuffix(r.URL.Path, "/confirm-unload"):
			unloadBodies = append(unloadBodies, lastBody)
			unloadKeys = append(unloadKeys, r.Header.Get("Idempotency-Key"))
			_, _ = w.Write([]byte(`{"ok":true}`))
		case strings.HasSuffix(r.URL.Path, "/platform/vehicles"):
			_, _ = w.Write([]byte(`{"items":[{"code":"VIN1","plate_no":"鲁B001","status":"online"}]}`))
		case strings.HasSuffix(r.URL.Path, "/platform/realtime/orders"):
			_, _ = w.Write([]byte(`{"items":[{"id":9,"order_no":"RT-9","status":"matched"}]}`))
		case strings.HasSuffix(r.URL.Path, "/confirm-load"):
			_, _ = w.Write([]byte(`{"ok":true}`))
		case strings.HasSuffix(r.URL.Path, "/agent-intents/preview"):
			if lastBody["type"] != "platform.group_swap" {
				t.Errorf("preview type 不对：%v", lastBody["type"])
			}
			_, _ = w.Write([]byte(`{"intent_type":"platform.group_swap","eligible":true,"summary":{"task_count":2,"conflict_count":0,"eligible":true},"warnings":[]}`))
		case strings.HasSuffix(r.URL.Path, "/agent-intents"):
			_, _ = w.Write([]byte(`{"intent_type":"platform.group_swap","approval_id":"APV-1","status":"pending","message":"已生成待审批"}`))
		default:
			w.WriteHeader(404)
		}
	})
	defer done()

	bd, err := c.platformPlanTasks("2026-12-28")
	if err != nil || bd == nil || len(bd.Rows) != 1 || bd.Rows[0].TaskNo != "DP-1" {
		t.Fatalf("plan-tasks 解析不对：%+v err=%v", bd, err)
	}
	cands, err := c.platformTaskCandidates(7, "DP-1")
	if err != nil || len(cands) != 1 || cands[0].VIN != "VIN1" {
		t.Fatalf("candidates 解析不对：%+v err=%v", cands, err)
	}
	if err := c.platformSetVehicle(7, "DP-1", "VIN1", ""); err != nil {
		t.Fatalf("set-vehicle 失败：%v", err)
	}
	// 409 必须带 HOLD 码供 UI 弹「填理由强制改派」
	err = c.platformSetVehicle(7, "DP-1", "BAD", "")
	if err == nil || !strings.Contains(err.Error(), "HOLD_A_NO_CONFIRM_SAME_VEHICLE_PRIOR_DP") {
		t.Fatalf("409 应透出 HOLD 码：%v", err)
	}
	if err := c.platformSetVehicle(7, "DP-1", "VIN1", "同车上一单已确认"); err != nil {
		t.Fatalf("带理由重试失败：%v", err)
	}
	if err := c.platformConfirmUnloadTask(7); err != nil {
		t.Fatalf("confirm-unload 失败：%v", err)
	}
	if err := c.platformConfirmUnload(7, true); err != nil {
		t.Fatalf("confirm-unload(proxy=true) 失败：%v", err)
	}
	if len(unloadBodies) != 2 || unloadBodies[0]["proxy"] != false || unloadBodies[1]["proxy"] != true {
		t.Fatalf("confirm-unload proxy 标记传错：%+v", unloadBodies)
	}
	// Gate C：每次逻辑确认带唯一 Idempotency-Key（非空、≤120、两次不同）
	if len(unloadKeys) != 2 || unloadKeys[0] == "" || unloadKeys[1] == "" {
		t.Fatalf("confirm-unload 必须带 Idempotency-Key：%+v", unloadKeys)
	}
	if unloadKeys[0] == unloadKeys[1] {
		t.Fatalf("两次确认的 Idempotency-Key 不能复用：%+v", unloadKeys)
	}
	for _, k := range unloadKeys {
		if len(k) > 120 {
			t.Fatalf("Idempotency-Key 超长：%d", len(k))
		}
	}
	vs, err := c.platformVehicles()
	if err != nil || len(vs) != 1 || vs[0].Code != "VIN1" {
		t.Fatalf("vehicles 解析不对：%+v err=%v", vs, err)
	}
	rt, err := c.platformRealtimeOrders(30)
	if err != nil || len(rt) != 1 || rt[0].Status != "matched" {
		t.Fatalf("realtime orders 解析不对：%+v err=%v", rt, err)
	}
	if err := c.platformRealtimeConfirmLoad(9); err != nil {
		t.Fatalf("confirm-load 失败：%v", err)
	}
	pv, err := c.groupSwapPreview("2026-12-28", "V-OLD", "V-NEW", false)
	if err != nil || pv == nil || !pv.Eligible || pv.Summary.TaskCount != 2 {
		t.Fatalf("group swap preview 解析不对：%+v err=%v", pv, err)
	}
	out, err := c.groupSwapSubmit("2026-12-28", "V-OLD", "V-NEW", false)
	if err != nil || out == nil || out.ApprovalID != "APV-1" {
		t.Fatalf("group swap submit 解析不对：%+v err=%v", out, err)
	}
	// 所有请求都带租户前缀
	for _, p := range paths {
		if !strings.HasPrefix(p, "/v1/tenants/TEN-TEST/") {
			t.Fatalf("请求没走租户前缀：%s", p)
		}
	}
	_ = methods
}

func TestCosOpsConfirmUnloadIdempotencyKeyAndErrorText(t *testing.T) {
	k1, k2 := cosNewIdempotencyKey(), cosNewIdempotencyKey()
	if k1 == "" || k2 == "" || k1 == k2 {
		t.Fatalf("幂等键必须唯一非空：k1=%q k2=%q", k1, k2)
	}
	if len(k1) > 120 {
		t.Fatalf("幂等键超长：%d", len(k1))
	}
	msg500 := cosOpsConfirmUnloadErrorText(cosErrf(502, "失败（HTTP 502 PLATFORM_UNAVAILABLE）：read timed out"))
	if !strings.Contains(msg500, "确认卸货失败：") || !strings.Contains(msg500, "人工核验") {
		t.Fatalf("5xx 失败应中文提示人工核验：%q", msg500)
	}
	if strings.Contains(msg500, "失败（HTTP 502") == false {
		t.Fatalf("5xx 原文应保留：%q", msg500)
	}
	msg500b := cosOpsConfirmUnloadErrorText(cosErrf(500, "外部平台写不可回滚，未记录成功，请人工核验（待核验）"))
	if strings.Count(msg500b, "人工核验") != 1 {
		t.Fatalf("已有「人工核验」不应重复追加：%q", msg500b)
	}
	msg400 := cosOpsConfirmUnloadErrorText(cosErrf(400, "失败（HTTP 400 PLATFORM_REJECTED）：不能代点卸货"))
	if strings.Contains(msg400, "人工核验") {
		t.Fatalf("4xx 业务拒绝不应提示人工核验/盲重试：%q", msg400)
	}
	msgNet := cosOpsConfirmUnloadErrorText(errors.New("dial tcp: i/o timeout"))
	if !strings.Contains(msgNet, "人工核验") || !strings.Contains(msgNet, "结果未知") {
		t.Fatalf("网络错误（非 HTTP）也应提示人工核验：%q", msgNet)
	}
}
