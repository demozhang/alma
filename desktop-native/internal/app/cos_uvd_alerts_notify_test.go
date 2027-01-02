package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestCosUVDAlertsNotifyNavAndPalette(t *testing.T) {
	uvd := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-UV", tenantName: "无人车运营台账"}}
	nav := cosNavList(uvd)
	if len(nav) != len(cosUVDNavItems) {
		t.Fatalf("uvd nav count = %d, want %d", len(nav), len(cosUVDNavItems))
	}
	labels := map[string]string{}
	for _, e := range nav {
		labels[e.sec] = e.label
	}
	if labels[cosSecOpsAlerts] != "报警 / 待卸确认" || labels[cosSecNotify] != "通知" {
		t.Fatalf("uvd labels = %q / %q, want 报警 / 待卸确认 / 通知", labels[cosSecOpsAlerts], labels[cosSecNotify])
	}
	for _, sec := range []string{cosSecWorkbench, cosSecBrief, cosSecOpsAlerts, cosSecNotify, cosSecReconcile, cosSecVehicles, cosSecPlan, cosSecBilling, cosSecVehicleOps, cosSecWorkLedger, cosSecWorkspaceFiles} {
		if labels[sec] == "" {
			t.Fatalf("uvd nav lost real section %s", sec)
		}
	}
	for _, sec := range []string{cosSecOrders, cosSecCustomers, cosSecInventory, cosSecAnalysis, cosSecBoard, cosSecKPI, cosSecAlerts, cosSecFollow, cosSecOrderMonitor} {
		if labels[sec] != "" {
			t.Fatalf("uvd nav must not contain shengbao-only section %s", sec)
		}
	}

	sb := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-SB", tenantName: "盛包"}}
	sbNav := cosNavList(sb)
	if len(sbNav) != 11 {
		t.Fatalf("盛包 nav count = %d, want 11 (2026-12-30 新 IA)", len(sbNav))
	}
	for _, e := range sbNav {
		if e.sec == cosSecOpsAlerts || e.sec == cosSecNotify {
			t.Fatalf("盛包 nav must not contain uvd-only section %s", e.sec)
		}
	}

	a := &App{}
	keys := map[string]bool{}
	for _, it := range a.cosPaletteItems(uvd) {
		keys[it.key] = true
	}
	if !keys["uvd-alerts"] || !keys["notifications"] {
		t.Fatalf("uvd palette missing restored entries: %v", keys)
	}
	for _, it := range a.cosPaletteItems(sb) {
		if it.key == "uvd-alerts" || it.key == "notifications" {
			t.Fatalf("盛包 palette must not contain uvd-only entry %s", it.key)
		}
	}
}

func TestCosNotifyItemsAndBadge(t *testing.T) {
	in := &cosInbox{Items: []cosInboxItem{
		{Bucket: "stuck", Title: "卡住"},
		{Bucket: "reply", Title: "待回复"},
		{Bucket: "learning", Title: "学习"},
		{Bucket: "review", Title: "待复核"},
		{Bucket: "relay_gate", Title: "接力闸"},
	}}
	got := cosNotifyItems(in)
	if len(got) != 3 {
		t.Fatalf("notify items = %d, want 3", len(got))
	}
	var buckets []string
	for _, it := range got {
		buckets = append(buckets, it.Bucket)
	}
	if strings.Join(buckets, ",") != "reply,review,relay_gate" {
		t.Fatalf("buckets = %v", buckets)
	}
	if n := cosNotifyBadgeCount(&cosPanel{inbox: in}); n != 3 {
		t.Fatalf("badge from inbox = %d, want 3", n)
	}
	if n := cosNotifyBadgeCount(&cosPanel{notify: &cosInbox{Items: got[:1]}, inbox: in}); n != 1 {
		t.Fatalf("badge should prefer loaded notify page, got %d", n)
	}
	if n := cosNotifyBadgeCount(nil); n != 0 {
		t.Fatalf("nil panel badge = %d", n)
	}
}

func TestCosNotifyContentRender(t *testing.T) {
	in := &cosInbox{Items: []cosInboxItem{{
		Bucket: "reply", RefType: "approval", RefID: "APV-TEST-1",
		Title: "对账补漏审批", Summary: "有一笔补漏待确认", AgeMinutes: 20, Priority: 1,
	}}}
	panel := &cosPanel{
		client: &cosClient{role: "owner", tenant: "TEN-UV", tenantName: "无人车运营台账"},
		notify: in, notifyTenant: "TEN-UV",
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(800).Children(func() {
			(&App{}).cosNotifyContent(c, panel, themeLightForTest())
		})
	}, 1020, 820)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"待回复 / 接力闸 / 待复核 1 条", "对账补漏审批", "待回复", "展开全文"} {
		if !strings.Contains(texts, want) {
			t.Errorf("notify page missing %q\n%s", want, texts)
		}
	}
}

func TestCosOpsAlertsContentRender(t *testing.T) {
	var d cosOpsAlerts
	raw := `{"day":"2026-12-29","thresholds":{"low_battery_pct":15,"task_delay_minutes":10},
		"counts":{"low_battery":1,"task_delay":1,"total":2},
		"low_battery":[{"kind":"low_battery","plate_no":"鲁B30054T","vehicle_code":"V1","battery_percent":12,"status":"在线","executing":true,"pending_task_count":2,"task_nos":["DP-1","DP-2"],"text":"鲁B30054T 电量 12%（执行任务）"}],
		"task_delay":[{"task_no":"DP-1","plate_no":"鲁B30054T","planned_depart_at":"2026-12-29T11:00:00+08:00","origin":"甲","dest":"乙","late_minutes":30,"text":"DP-1 已过计划发车 30 分钟仍未发车"}]}`
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		t.Fatal(err)
	}
	old := cosOpsAlertsSt
	cosOpsAlertsSt = &cosOpsAlertsState{tenant: "TEN-UV", data: &d, at: time.Now()}
	defer func() {
		cosOpsAlertsSt = old
	}()
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-UV", tenantName: "无人车运营台账"}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(800).Children(func() {
			(&App{}).cosOpsAlertsContent(c, panel, themeLightForTest())
		})
	}, 1020, 820)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"截至 2026-12-29 · 来自车辆平台",
		"低电量车辆", "在线执行低电", "低电 <15% · 在线 1 · 离线/充电 0",
		"重点：在线且执行任务（1 台）", "任务延误（1 条）", "计划发车已过",
		"DP-1 已过计划发车 30 分钟仍未发车",
		"这里不会派车，也不会改动任务；「交看板」只是放进跟进看板继续跟踪。确认卸货需要负责人或运营核对车牌后点两次，确认后会再向车辆平台核实。",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("alerts page missing %q\n%s", want, texts)
		}
	}
}

func TestCosOpsAlertHumanText(t *testing.T) {
	got := cosOpsAlertHumanText("车辆 X60597 电量 0%，离线/无任务（offline）；车辆 鲁B20113T 离线/无任务（charging）")
	if strings.Contains(got, "offline") || strings.Contains(got, "charging") {
		t.Fatalf("raw status leaked: %s", got)
	}
	for _, want := range []string{"（离线）", "（充电中）"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %s", want, got)
		}
	}
	if got := cosOpsAlertTime("2026-12-29T12:30:00"); got != "2026-12-29 12:30" {
		t.Fatalf("raw ISO time = %q, want 2026-12-29 12:30", got)
	}
}

func TestCosOpsLowBatteryStatusLabel(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"online", "在线"},
		{"offline", "离线"},
		{"idle", "空闲"},
		{"charging", "充电中"},
		{"executing", "执行中"},
		{"maintenance", "维修中"},
		{"fault", "故障"},
		{"在线", "在线"},
		{"", ""},
		{"weird-state", "未知"},
	} {
		if got := cosOpsLowBatteryStatusLabel(tc.in); got != tc.want {
			t.Errorf("cosOpsLowBatteryStatusLabel(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// 真实数据里车辆状态为 online/idle/offline；页面主视图不得显示“状态 online”。
func TestCosOpsAlertsPageHumanizesEnglishStatus(t *testing.T) {
	d := cosOpsTestData("2026-12-29")
	d.LowBattery = []cosOpsLowBattery{{
		Kind: "low_battery", PlateNo: "鲁B-ON", VehicleCode: "V-ON", BatteryPercent: 9,
		Status: "online", Online: true, Executing: true, PendingTaskCount: 1, TaskNos: []string{"T-1"},
		Text: "车辆 鲁B-ON 电量 9%，有任务低电（在线执行中，仍挂 1 趟未完成）",
	}}
	_, texts := cosOpsPageRender(t, "owner", d, 1000, 1200)
	if !strings.Contains(texts, "状态 在线") {
		t.Errorf("报警页车辆状态未人话化，缺「状态 在线」\n%s", texts)
	}
	if strings.Contains(texts, "状态 online") {
		t.Errorf("报警页不应显示英文状态码\n%s", texts)
	}
}
