package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestCosOpsAlertKeysAndNewGate(t *testing.T) {
	d := &cosOpsAlerts{
		LowBattery: []cosOpsLowBattery{{VehicleCode: "V1", Online: true}, {VehicleCode: "V2", Online: true}, {VehicleCode: "V3", Online: false}},
		TaskDelay:  []cosOpsTaskDelay{{TaskNo: "T-LATE"}},
	}
	keys := cosOpsAlertKeys(d)
	if len(keys) != 3 { // online V1/V2 + T-LATE; offline V3 does not notify
		t.Fatalf("keys = %v", keys)
	}
	if got := cosNewOpsAlertKeys(nil, keys); got != nil {
		t.Fatalf("first poll must only build baseline, got %v", got)
	}
	prev := map[string]bool{"low_battery:V1": true, "low_battery:V2": true}
	newKeys := cosNewOpsAlertKeys(prev, keys)
	if len(newKeys) != 1 || newKeys[0] != "task_delay:T-LATE" {
		t.Fatalf("new keys = %v", newKeys)
	}
	// 已有 key 不重复通知
	prev["task_delay:T-LATE"] = true
	if got := cosNewOpsAlertKeys(prev, keys); len(got) != 0 {
		t.Fatalf("no new alert expected, got %v", got)
	}
	// 空数据 key 不产生垃圾 key
	if got := cosOpsAlertKeys(&cosOpsAlerts{}); len(got) != 0 {
		t.Fatalf("empty keys = %v", got)
	}
}

func TestCosOpsAlertsBadgeCountOnlyUnmannedTenant(t *testing.T) {
	cosOpsAlertsSt.mu.Lock()
	prevTenant, prevData := cosOpsAlertsSt.tenant, cosOpsAlertsSt.data
	cosOpsAlertsSt.tenant = "T-UVD"
	cosOpsAlertsSt.data = &cosOpsAlerts{Counts: struct {
		LowBattery          int `json:"low_battery"`
		LowBatteryOnline    int `json:"low_battery_online"`
		LowBatteryExecuting int `json:"low_battery_executing"`
		TaskDelay           int `json:"task_delay"`
		PendingUnload       int `json:"pending_unload"`
		Total               int `json:"total"`
	}{LowBattery: 17, LowBatteryOnline: 2, LowBatteryExecuting: 1, TaskDelay: 3, PendingUnload: 0, Total: 20}}
	cosOpsAlertsSt.mu.Unlock()
	defer func() {
		cosOpsAlertsSt.mu.Lock()
		cosOpsAlertsSt.tenant, cosOpsAlertsSt.data = prevTenant, prevData
		cosOpsAlertsSt.mu.Unlock()
	}()
	uvd := &cosPanel{client: &cosClient{tenant: "T-UVD", tenantName: "无人车运营台账"}}
	if n := cosOpsAlertsBadgeCount(uvd); n != 5 { // 在线低电量 2 + 任务延误 3
		t.Fatalf("unmanned badge = %d want 5", n)
	}
	sb := &cosPanel{client: &cosClient{tenant: "T-UVD", tenantName: "盛包"}}
	if n := cosOpsAlertsBadgeCount(sb); n != 0 {
		t.Fatalf("business tenant badge must be 0, got %d", n)
	}
}

func TestCosOpsAlertsBadgeCountIncludesUnload(t *testing.T) {
	cosOpsAlertsSt.mu.Lock()
	prevTenant, prevData := cosOpsAlertsSt.tenant, cosOpsAlertsSt.data
	cosOpsAlertsSt.tenant = "T-UVD"
	cosOpsAlertsSt.data = &cosOpsAlerts{
		Counts: struct {
			LowBattery          int `json:"low_battery"`
			LowBatteryOnline    int `json:"low_battery_online"`
			LowBatteryExecuting int `json:"low_battery_executing"`
			TaskDelay           int `json:"task_delay"`
			PendingUnload       int `json:"pending_unload"`
			Total               int `json:"total"`
		}{LowBattery: 17, LowBatteryOnline: 2, LowBatteryExecuting: 1, TaskDelay: 3, PendingUnload: 4, Total: 20},
		PendingUnload: []cosOpsPendingUnload{{}, {}, {}, {}},
	}
	cosOpsAlertsSt.mu.Unlock()
	defer func() {
		cosOpsAlertsSt.mu.Lock()
		cosOpsAlertsSt.tenant, cosOpsAlertsSt.data = prevTenant, prevData
		cosOpsAlertsSt.mu.Unlock()
	}()
	uvd := &cosPanel{client: &cosClient{tenant: "T-UVD", tenantName: "无人车运营台账"}}
	if n := cosOpsAlertsBadgeCount(uvd); n != 9 { // 在线低电 2 + 任务延误 3 + 待卸货 4
		t.Fatalf("unmanned badge = %d want 9", n)
	}
}

func TestCosOpsAlertKeysUnloadAndOfflineWithTasks(t *testing.T) {
	// 离线但挂任务的低电要发（修掉只看 x.Online 的漏报）；纯离线无任务仍不发。
	d := &cosOpsAlerts{
		LowBattery: []cosOpsLowBattery{
			{VehicleCode: "V1", Online: false, PendingTaskCount: 1, TaskNos: []string{"T-1"}},
			{VehicleCode: "V2", Online: false},
		},
		PendingUnload: []cosOpsPendingUnload{
			{ConfirmTaskID: float64(101)},
			{ConfirmTaskID: "102"},
			{ConfirmTaskID: nil},
		},
	}
	keys := cosOpsAlertKeys(d)
	got := map[string]bool{}
	for _, k := range keys {
		got[k] = true
	}
	for _, want := range []string{"low_battery:V1", "unload_notice:101", "unload_notice:102"} {
		if !got[want] {
			t.Fatalf("missing key %s in %v", want, keys)
		}
	}
	if got["low_battery:V2"] || len(keys) != 3 {
		t.Fatalf("keys = %v want exactly 3", keys)
	}
	// 旧服务端缺 pending_unload 字段 → 列表空 → 不产生卸货 key（优雅降级）。
	old := cosOpsAlertKeys(&cosOpsAlerts{LowBattery: d.LowBattery})
	if len(old) != 1 || old[0] != "low_battery:V1" {
		t.Fatalf("degraded keys = %v want [low_battery:V1]", old)
	}
}

func TestCosOpsUnloadConfirmIDInt(t *testing.T) {
	for _, tc := range []struct {
		in   any
		want int
		ok   bool
	}{
		{float64(101), 101, true},
		{float64(101.5), 0, false},
		{int(7), 7, true},
		{"102", 102, true},
		{" 9 ", 9, true},
		{"abc", 0, false},
		{nil, 0, false},
		{float64(0), 0, false},
	} {
		got, ok := cosOpsUnloadConfirmIDInt(&cosOpsPendingUnload{ConfirmTaskID: tc.in})
		if got != tc.want || ok != tc.ok {
			t.Fatalf("cosOpsUnloadConfirmIDInt(%v) = %d,%v want %d,%v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
	if _, ok := cosOpsUnloadConfirmIDInt(nil); ok {
		t.Fatal("nil item must not parse")
	}
}

func TestCosOpsBaselinePersistRoundTrip(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	cosOpsBaselineSave("T1", "2026-12-29", []string{"low_battery:V2", "task_delay:T9", "low_battery:V1"})
	e, ok := cosOpsBaselineLoad("T1")
	if !ok || e.Day != "2026-12-29" {
		t.Fatalf("load = %+v ok=%v", e, ok)
	}
	if len(e.Keys) != 3 || e.Keys[0] != "low_battery:V1" || e.Keys[1] != "low_battery:V2" || e.Keys[2] != "task_delay:T9" {
		t.Fatalf("keys = %v want sorted 3", e.Keys)
	}
	if _, ok := cosOpsBaselineLoad("T2"); ok {
		t.Fatal("absent tenant must not load")
	}
	// 重启首轮（内存基线空）同天 → 用持久化基线补发，不静默：prev 非 nil。
	prev := cosOpsBaselinePrev("T1", "2026-12-29", "T1", "2026-12-29", nil)
	if prev == nil || !prev["low_battery:V1"] || !prev["task_delay:T9"] {
		t.Fatalf("same-day persisted baseline should be used, got %v", prev)
	}
	// 换天：昨天的基线不压制今天的告警（prev=nil 只建基线，不拿昨天 key 轰炸）。
	if p := cosOpsBaselinePrev("T1", "2026-12-30", "T1", "2026-12-29", nil); p != nil {
		t.Fatalf("stale-day baseline must not be used, got %v", p)
	}
	// 会话内同租户同天：内存基线优先。
	mem := map[string]bool{"low_battery:V1": true}
	if got := cosOpsBaselinePrev("T1", "2026-12-29", "T1", "2026-12-29", mem); got == nil || !got["low_battery:V1"] || got["task_delay:T9"] {
		t.Fatalf("in-session memory baseline should win, got %v", got)
	}
	// 覆盖保存：同租户同天新基线替换旧 key，不重复轰炸。
	cosOpsBaselineSave("T1", "2026-12-29", []string{"low_battery:V1", "unload_notice:101"})
	e2, ok := cosOpsBaselineLoad("T1")
	if !ok || len(e2.Keys) != 2 || e2.Keys[1] != "unload_notice:101" {
		t.Fatalf("overwrite load = %+v ok=%v", e2, ok)
	}
}

// TestCosOpsAlertsBannerUnloadSectionRenderDegrade 卸货分区渲染与降级守卫：
// 后端有 pending_unload → 渲染「卸货通知」分区与确认按钮（owner/ops）；缺字段（旧服务端）
// → 不渲染分区，也不渲染按钮；viewer 角色只读（无确认按钮）。
func TestCosOpsAlertsBannerUnloadSectionRenderDegrade(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	withAlerts := func(t *testing.T, role string, d *cosOpsAlerts, fn func(tt *ui.Tester, a *App)) {
		t.Helper()
		cosOpsAlertBannerResetTab()
		t.Cleanup(cosOpsAlertBannerResetTab)
		cosOpsAlertsSt.mu.Lock()
		cosOpsAlertsSt.tenant = "T-UVD"
		cosOpsAlertsSt.loading = false
		cosOpsAlertsSt.err = ""
		cosOpsAlertsSt.data = d
		cosOpsAlertsSt.at = time.Now()
		cosOpsAlertsSt.unloadArmed, cosOpsAlertsSt.unloadBusy, cosOpsAlertsSt.unloadMsg = "", "", ""
		cosOpsAlertsSt.mu.Unlock()
		a := New()
		s := &cosPanel{client: &cosClient{tenant: "T-UVD", tenantName: "无人车运营台账", role: role}}
		tt := ui.NewTester(func(c *ui.Context) {
			a.cosOpsAlertsBanner(c, s, a.palette(c))
		}, 460, 900)
		tt.SetScale(2)
		tt.Frame()
		fn(tt, a)
	}
	t.Run("有字段渲染分区与按钮", func(t *testing.T) {
		d := &cosOpsAlerts{
			Day: "2026-12-29",
			Thresholds: struct {
				LowBatteryPct     float64 `json:"low_battery_pct"`
				TaskDelayMinutes  int     `json:"task_delay_minutes"`
				UnloadWaitMinutes float64 `json:"unload_wait_minutes"`
			}{LowBatteryPct: 15, TaskDelayMinutes: 10, UnloadWaitMinutes: 60},
			Counts: struct {
				LowBattery          int `json:"low_battery"`
				LowBatteryOnline    int `json:"low_battery_online"`
				LowBatteryExecuting int `json:"low_battery_executing"`
				TaskDelay           int `json:"task_delay"`
				PendingUnload       int `json:"pending_unload"`
				Total               int `json:"total"`
			}{PendingUnload: 1, Total: 0}, // total 不含待卸货：只有待卸货也必须 ⚠️ 不显示 ✅
			PendingUnload: []cosOpsPendingUnload{{
				Kind: "pending_unload", TaskID: float64(301), TaskNo: "T-301", ConfirmTaskID: float64(301),
				ConfirmTaskNo: "T-301", PlateNo: "鲁B001", Status: "arrived",
				Origin: "A", Dest: "B",
				WaitingMinutes: fptr(45), Severity: "warning",
				Text: "车辆 鲁B001 任务 T-301 已到站待卸（A → B），已等待 45 分钟",
			}},
		}
		withAlerts(t, "ops", d, func(tt *ui.Tester, _ *App) {
			if !tt.HasText("无人车报警") || !tt.HasText("需关注") {
				t.Fatalf("unload-only (warning) banner must show status 需关注, texts: %q", tt.Texts())
			}
			if !tt.HasText("截至 2026-12-29 · 车辆平台数据 · 低电共 0 台") {
				t.Fatalf("banner meta mismatch, texts: %q", tt.Texts())
			}
			if !tt.HasText("待卸货（1 条 · 等待超 60 分钟标红）") {
				t.Fatalf("unload detail heading must render, texts: %q", tt.Texts())
			}
			for _, want := range []string{"任务 T-301", "车牌 鲁B001", "路线 A → B", "已等待 45 分钟"} {
				if !tt.HasText(want) {
					t.Fatalf("unload card missing %q, texts: %q", want, tt.Texts())
				}
			}
			if tt.HasText("正常") {
				t.Fatalf("unload-only day must not show all-clear, texts: %q", tt.Texts())
			}
			if err := tt.Click("确认已卸货"); err != nil {
				t.Fatalf("click 确认已卸货: %v", err)
			}
			tt.Frame()
			for _, want := range []string{"确认这单已经卸完了吗？", "先不确认"} {
				if !tt.HasText(want) {
					t.Fatalf("first click must show confirm card %q, texts: %q", want, tt.Texts())
				}
			}
		})
	})
	t.Run("旧服务端缺字段降级不渲染", func(t *testing.T) {
		d := &cosOpsAlerts{
			Day: "2026-12-29",
			Thresholds: struct {
				LowBatteryPct     float64 `json:"low_battery_pct"`
				TaskDelayMinutes  int     `json:"task_delay_minutes"`
				UnloadWaitMinutes float64 `json:"unload_wait_minutes"`
			}{LowBatteryPct: 15, TaskDelayMinutes: 10}, // UnloadWaitMinutes 缺 → 0
			Counts: struct {
				LowBattery          int `json:"low_battery"`
				LowBatteryOnline    int `json:"low_battery_online"`
				LowBatteryExecuting int `json:"low_battery_executing"`
				TaskDelay           int `json:"task_delay"`
				PendingUnload       int `json:"pending_unload"`
				Total               int `json:"total"`
			}{Total: 0},
		}
		withAlerts(t, "ops", d, func(tt *ui.Tester, _ *App) {
			if tt.HasText("确认已卸货") || tt.HasText("先不确认") || tt.HasText("待卸货（") {
				t.Fatalf("old backend must not render unload detail/actions, texts: %q", tt.Texts())
			}
			if !tt.HasText("正常") || !tt.HasText("当前没有低电量车辆，也没有任务延误或待卸货") {
				t.Fatalf("no alerts at all must still show all-clear, texts: %q", tt.Texts())
			}
		})
	})
	t.Run("viewer只读无按钮", func(t *testing.T) {
		d := &cosOpsAlerts{
			Day: "2026-12-29",
			Counts: struct {
				LowBattery          int `json:"low_battery"`
				LowBatteryOnline    int `json:"low_battery_online"`
				LowBatteryExecuting int `json:"low_battery_executing"`
				TaskDelay           int `json:"task_delay"`
				PendingUnload       int `json:"pending_unload"`
				Total               int `json:"total"`
			}{PendingUnload: 1, Total: 0},
			PendingUnload: []cosOpsPendingUnload{{
				Kind: "pending_unload", TaskID: float64(302), TaskNo: "T-302", ConfirmTaskID: float64(302),
				Status: "completed", Severity: "error",
				Text: "车辆 鲁B002 任务 T-302 已完成但缺卸货确认（A → B），待补卸货确认",
			}},
		}
		withAlerts(t, "viewer", d, func(tt *ui.Tester, _ *App) {
			if !tt.HasText("有紧急项 · 需立即处理") {
				t.Fatalf("unload error-only banner must show urgent status, texts: %q", tt.Texts())
			}
			if !tt.HasText("任务 T-302") || !tt.HasText("待卸货（1 条）") {
				t.Fatalf("viewer still sees the unload detail, texts: %q", tt.Texts())
			}
			if tt.HasText("确认已卸货") || tt.HasText("先不确认") {
				t.Fatalf("viewer must be read-only (no confirm button), texts: %q", tt.Texts())
			}
		})
	})
}
