package app

import "testing"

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
		Total               int `json:"total"`
	}{LowBattery: 17, LowBatteryOnline: 2, LowBatteryExecuting: 1, TaskDelay: 3, Total: 20}}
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
