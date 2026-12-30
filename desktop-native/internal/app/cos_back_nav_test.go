package app

import "testing"

// /cos 内的返回箭头（设置等仍走旧壳的页面会出现）只回到 COS，不退到进 /cos 之前的旧 Alma 页面。
func TestCosBackFromSettingsReturnsCOSSection(t *testing.T) {
	oldMain := cosMainSt
	t.Cleanup(func() { cosMainSt = oldMain })
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理"}
	panel := &cosPanel{client: c, prefix: "backtest-", section: cosSecOrders}
	cosMainSt = panel
	a := &App{}
	a.cv.page = cosRoute

	// 从订单进设置：记住来源分区；再进设置成员页也不覆盖来源。
	a.cosEnterSection(panel, cosSecSettings)
	if panel.section != cosSecSettings || panel.settingsFrom != cosSecOrders {
		t.Fatalf("进设置后 section=%q from=%q，want settings/orders", panel.section, panel.settingsFrom)
	}
	panel.section = cosSecRules // 模拟从设置中心点进设置成员页（不触发其网络拉取）
	if panel.settingsFrom != cosSecOrders {
		t.Fatalf("设置成员页不应覆盖 settingsFrom：%q", panel.settingsFrom)
	}
	if got := cosBackTarget(panel); got != cosSecOrders {
		t.Fatalf("设置成员页返回应回来源分区 %q，got %q", cosSecOrders, got)
	}

	// 没有来源（深链/旧壳进入）时，回统一工作台而不是旧 Alma 页面。
	panel.section, panel.settingsFrom = cosSecSettings, ""
	if got := cosBackTarget(panel); got != cosSecInbox {
		t.Fatalf("无来源设置页返回应回工作台 %q，got %q", cosSecInbox, got)
	}

	// 普通 COS 工具分区（非设置）返回也回工作台，不退出 /cos。
	panel.section = cosSecConnectors
	if got := cosBackTarget(panel); got != cosSecInbox {
		t.Fatalf("工具分区返回应回工作台 %q，got %q", cosSecInbox, got)
	}
}
