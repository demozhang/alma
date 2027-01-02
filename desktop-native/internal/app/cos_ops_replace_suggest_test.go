package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
)

func cosReplaceTestAlerts() *cosOpsAlerts {
	d := &cosOpsAlerts{ReadOnly: true, Source: "platform_live", Day: "2027-01-01"}
	d.Thresholds.LowBatteryPct = 15
	d.Thresholds.TaskDelayMinutes = 10
	d.Thresholds.UnloadWaitMinutes = 60
	b12 := 12.0
	d.LowBattery = []cosOpsLowBattery{
		{
			Kind: "low_battery", VehicleCode: "V1", PlateNo: "鲁B30001T", BatteryPercent: b12,
			Status: "online", Online: true, Executing: true, PendingTaskCount: 2, TaskNos: []string{"DP-1", "DP-2"},
		},
		// 离线无任务：不是「正在执行」，不出换车建议。
		{Kind: "low_battery", VehicleCode: "V9", PlateNo: "鲁B30009T", BatteryPercent: b12, Status: "offline"},
	}
	d.TaskDelay = []cosOpsTaskDelay{{
		Kind: "task_delay", TaskNo: "DP-200", TaskID: 278499, PlateNo: "鲁B10000T", VehicleCode: "V0",
		PlannedDepartAt: "2027-01-01T15:00:00", Origin: "甲", Dest: "乙", LateMinutes: 30, Severity: "error",
	}}
	return d
}

func TestCosReplaceSuggestionsPure(t *testing.T) {
	if got := cosReplaceSuggestions(nil, nil); len(got) != 0 {
		t.Fatalf("nil alerts 不应出建议：%+v", got)
	}
	d := cosReplaceTestAlerts()
	board := &cosOpsPlanBoard{Rows: []cosOpsPlanRow{
		{TaskID: 1, TaskNo: "DP-1", VehicleCode: "V1", PlannedDepartAt: "2027-01-01T15:00:00"},
		{TaskID: 2, TaskNo: "DP-3", VehicleCode: "V2", PlannedDepartAt: "2027-01-01T16:00:00"},
	}}
	sg := cosReplaceSuggestions(d, board)
	if len(sg) != 2 {
		t.Fatalf("应出 2 条建议（1 低电换车 + 1 延误改车），实际 %d：%+v", len(sg), sg)
	}
	swap := sg[0]
	if swap.Kind != "swap" || swap.Title != "换车建议：低电车仍在执行任务" ||
		swap.Who != "鲁B30001T → 换在线车接替" ||
		swap.Reason != "电量 12%（低电阈值 15%），在线且正在执行任务" ||
		swap.Impact != "影响 1 个任务：DP-1（计划 2027-01-01 15:00）" ||
		swap.ActionLabel != "选新车接替" || swap.VehicleCode != "V1" {
		t.Fatalf("低电换车建议不对：%+v", swap)
	}
	pick := sg[1]
	if pick.Kind != "pick" || pick.TaskID != 278499 || pick.TaskNo != "DP-200" ||
		pick.Title != "接替建议：任务还未发车" ||
		pick.Who != "DP-200 改派在线车接替（原计划车 鲁B10000T）" ||
		pick.Reason != "已过计划发车 30 分钟仍未发车" ||
		pick.Impact != "计划发车 2027-01-01 15:00 · 甲 → 乙 · 已延误 30 分钟" ||
		pick.ActionLabel != "改车接替" {
		t.Fatalf("延误改车建议不对：%+v", pick)
	}
	// 没排班板时用报警里的 task_nos 说明影响，不编计划时间。
	sg2 := cosReplaceSuggestions(d, nil)
	if len(sg2) != 2 || sg2[0].Impact != "涉及任务：DP-1、DP-2" {
		t.Fatalf("无排班板的影响说明不对：%+v", sg2)
	}
}

// 建议卡：文案（谁换谁/原因/影响）齐备；只读账号没有可点写入；
// owner 点「改车接替」只进候选车（GET），选车后仍不写，点「确认派车」才发一次 set-vehicle。
func TestCosOpsReplaceSectionRenderAndWriteGate(t *testing.T) {
	oldOps, oldAlerts := cosOpsSt, cosOpsAlertsSt
	t.Cleanup(func() { cosOpsSt, cosOpsAlertsSt = oldOps, oldAlerts })

	var mu sync.Mutex
	writes := 0
	var lastPath string
	var lastBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/candidates"):
			_, _ = w.Write([]byte(`{"candidates":[{"vin":"VIN2","plate_no":"鲁B30002T","vehicle_status":"online","battery_pct":88}]}`))
		case strings.HasSuffix(r.URL.Path, "/set-vehicle"):
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			writes++
			lastPath = r.URL.Path
			lastBody = map[string]any{}
			_ = json.Unmarshal(b, &lastBody)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodPost:
			mu.Lock()
			writes++
			lastPath = r.URL.Path
			mu.Unlock()
			_, _ = w.Write([]byte(`{}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	d := cosReplaceTestAlerts()
	board := &cosOpsPlanBoard{Rows: []cosOpsPlanRow{
		{TaskID: 1, TaskNo: "DP-1", VehicleCode: "V1", PlannedDepartAt: "2027-01-01T15:00:00"},
	}}
	cosOpsAlertsSt = &cosOpsAlertsState{tenant: "TEN-UVD", data: d}
	cosOpsSt = &cosOpsState{
		tenant: "TEN-UVD", day: "2027-01-01", board: board,
		vehicles: []cosOpsVehicle{{Code: "V2", PlateNo: "鲁B30002T", Status: "online"}},
	}
	panel := &cosPanel{
		client: &cosClient{tenant: "TEN-UVD", role: "owner", base: srv.URL, hc: srv.Client()},
		prefix: "uvd-",
	}
	a := New()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(640).Children(func() {
			a.cosOpsReplaceSection(c, panel, themeLightForTest())
		})
	}, 660, 700)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"换车 / 接替建议（2 条）",
		"换车建议：低电车仍在执行任务", "换：鲁B30001T → 换在线车接替",
		"原因：电量 12%（低电阈值 15%），在线且正在执行任务",
		"影响：影响 1 个任务：DP-1（计划 2027-01-01 15:00）",
		"选新车接替",
		"接替建议：任务还未发车", "换：DP-200 改派在线车接替（原计划车 鲁B10000T）",
		"原因：已过计划发车 30 分钟仍未发车",
		"影响：计划发车 2027-01-01 15:00 · 甲 → 乙 · 已延误 30 分钟",
		"改车接替",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("建议卡缺 %q\n%s", want, texts)
		}
	}

	// 点「选新车接替」：只进入整组换车选择态，不发任何写请求。
	if err := tt.Click("选新车接替"); err != nil {
		t.Fatalf("点选新车接替失败：%v", err)
	}
	tt.Frame()
	if cosOpsSt.swapOldCode != "V1" || cosOpsSt.swapOldPlate != "鲁B30001T" {
		t.Fatalf("换车选择态未设置：%+v", cosOpsSt)
	}
	mu.Lock()
	if writes != 0 {
		t.Fatalf("未确认前不应发写请求，实际 %d（%s）", writes, lastPath)
	}
	mu.Unlock()

	// 点「改车接替」：只拉候选车（GET），进入候选车选择卡；仍不写。
	if err := tt.Click("改车接替"); err != nil {
		t.Fatalf("点改车接替失败：%v", err)
	}
	tt.Frame()
	if cosOpsSt.pickTaskID != 278499 || cosOpsSt.pickTaskNo != "DP-200" {
		t.Fatalf("改车选择态未设置：pickTaskID=%d pickTaskNo=%q", cosOpsSt.pickTaskID, cosOpsSt.pickTaskNo)
	}
	cosWaitFor(t, "候选车返回", func() bool {
		cosOpsSt = cosOpsGet()
		return len(cosOpsSt.cands) == 1
	})
	mu.Lock()
	if writes != 0 {
		t.Fatalf("拉候选车不应写，实际写 %d", writes)
	}
	mu.Unlock()

	pk := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(600).Children(func() {
			a.cosOpsPickerBlock(c, panel, themeLightForTest())
		})
	}, 620, 600)
	pk.Frame()
	if err := pk.Click("选它"); err != nil {
		t.Fatalf("点选它失败：%v", err)
	}
	pk.Frame()
	mu.Lock()
	if writes != 0 {
		t.Fatalf("选车确认前不应写，实际写 %d", writes)
	}
	mu.Unlock()
	if err := pk.Click("确认派车"); err != nil {
		t.Fatalf("点确认派车失败：%v", err)
	}
	pk.Frame()
	cosWaitFor(t, "set-vehicle 写入完成", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return writes == 1 && cosOpsGet().pickTaskID == 0
	})
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(lastPath, "/platform/tasks/278499/set-vehicle") {
		t.Fatalf("写口路径不对：%s", lastPath)
	}
	if lastBody["vehicle_code"] != "VIN2" || lastBody["task_no"] != "DP-200" {
		t.Fatalf("写口 body 不对：%+v", lastBody)
	}

	// 只读账号：不渲染可点写入按钮，给中性提示。
	cosOpsSt = &cosOpsState{tenant: "TEN-UVD", day: "2027-01-01", board: board}
	viewer := &cosPanel{client: &cosClient{tenant: "TEN-UVD", role: "viewer"}, prefix: "uvd-"}
	vt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(640).Children(func() {
			a.cosOpsReplaceSection(c, viewer, themeLightForTest())
		})
	}, 660, 700)
	vt.Frame()
	vtexts := strings.Join(vt.Texts(), "\n")
	if !strings.Contains(vtexts, "只读账号：等待负责人或运营处理") {
		t.Fatalf("只读账号缺中性提示\n%s", vtexts)
	}
	for _, forbidden := range []string{"选新车接替", "改车接替"} {
		if strings.Contains(vtexts, forbidden) {
			t.Fatalf("只读账号不应出现可点写入 %q\n%s", forbidden, vtexts)
		}
	}
}
