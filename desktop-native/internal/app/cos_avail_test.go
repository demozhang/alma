package app

// 数据源可用性裁剪守卫：探测错误三态 → 显示/隐藏判定；导航裁剪；提示文案。

import (
	"errors"
	"strings"
	"testing"
)

func TestCosAvailHiddenByErr(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"200 / nil → 可见", nil, false},
		{"404 盛包插件专属 → 隐藏", cosErrf(404, "当前租户没有该数据源（盛包插件专属）"), true},
		{"403 非租户成员 → 隐藏", cosErrf(403, "当前账号不是该租户成员，「提及我」仅对租户成员可见"), true},
		{"500 服务端故障 → 可见（不藏功能）", cosErrf(500, "拉取失败（HTTP 500）"), false},
		{"网络错（无状态码）→ 可见", errors.New("dial tcp: connection refused"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := cosAvailHiddenByErr(tc.err); got != tc.want {
				t.Fatalf("hidden=%v want %v (err=%v)", got, tc.want, tc.err)
			}
		})
	}
}

func TestCosNavFilter(t *testing.T) {
	entries := []cosNavEntry{
		{sec: cosSecWorkbench, label: "工作台"},
		{sec: cosSecBrief, label: "今日运营"},
		{sec: cosSecAlerts, label: "异常"},
		{sec: cosSecOrders, label: "订单"},
		{sec: cosSecKPI, label: "运营 KPI", group: "分析"},
		{sec: cosSecLearning, label: "学习闭环", group: "分析"},
		{sec: cosSecLedger, label: "决策账", group: "分析"},
	}
	// 无人车租户：盛包专属 4 项 404 → 隐藏 → 只剩 工作台 + 分析（学习闭环/决策账）
	hidden := map[string]bool{cosSecBrief: true, cosSecAlerts: true, cosSecOrders: true, cosSecKPI: true}
	out := cosNavFilter(entries, hidden)
	want := []string{cosSecWorkbench, cosSecLearning, cosSecLedger}
	if len(out) != len(want) {
		t.Fatalf("裁剪后 %d 项，want %d: %+v", len(out), len(want), out)
	}
	for i := range want {
		if out[i].sec != want[i] {
			t.Fatalf("out[%d]=%q want %q", i, out[i].sec, want[i])
		}
	}
	// 盛包租户：hidden 空 → 全保留
	if len(cosNavFilter(entries, map[string]bool{})) != len(entries) {
		t.Fatal("无隐藏时应全保留")
	}
}

func TestCosAvailHiddenForAndHint(t *testing.T) {
	cosAvailReset()
	defer cosAvailReset()
	// 未探完 → 不隐藏
	if cosAvailHiddenFor("TEN-UV", cosSecBrief) {
		t.Fatal("未探完不该隐藏")
	}
	cosAvailByTenant["TEN-UV"] = &cosAvailEntry{hidden: map[string]bool{cosSecBrief: true, cosSecMentions: true}}
	if !cosAvailHiddenFor("TEN-UV", cosSecBrief) {
		t.Fatal("探完隐藏应生效")
	}
	if cosAvailHiddenFor("TEN-SB", cosSecBrief) {
		t.Fatal("另一租户不受影响（按租户键控）")
	}
	if cosAvailHasShengbaoHidden("TEN-SB") {
		t.Fatal("盛包租户不该有盛包隐藏")
	}
	if !cosAvailHasShengbaoHidden("TEN-UV") {
		t.Fatal("无人车租户应有盛包隐藏")
	}
	if h := cosAvailHiddenHint(cosSecMentions); h == "" {
		t.Fatal("提及我提示文案空")
	}
	if h := cosAvailHiddenHint(cosSecBrief); h == "" || h == cosAvailHiddenHint(cosSecMentions) {
		t.Fatal("盛包专属提示文案应不同且非空")
	}
}

func TestCosAvailUnloadHidden(t *testing.T) {
	// 真值形状：盛包 → 403 FEATURE_NOT_AVAILABLE「当前工作区未启用该功能。」→ 隐藏
	e403 := cosIntentErr(403, []byte(`{"code":"FEATURE_NOT_AVAILABLE","detail":"当前工作区未启用该功能。"}`))
	if !cosAvailUnloadHidden(e403) {
		t.Fatal("403 FEATURE_NOT_AVAILABLE 应隐藏卸货入口")
	}
	// 无人车 → 200（err=nil）→ 可见
	if cosAvailUnloadHidden(nil) {
		t.Fatal("200 应可见")
	}
	// 5xx → 可见（瞬时故障不藏功能）
	if cosAvailUnloadHidden(cosErrf(500, "失败（HTTP 500）")) {
		t.Fatal("500 不该隐藏")
	}
	// 网络错 → 可见
	if cosAvailUnloadHidden(errors.New("dial tcp: connection refused")) {
		t.Fatal("网络错不该隐藏")
	}
	// 404 与三态同规则 → 隐藏
	if !cosAvailUnloadHidden(cosErrf(404, "x")) {
		t.Fatal("404 按同规则应隐藏")
	}
	// 与 cosAvailHiddenByErr 同一判定（不是第二套）
	for _, err := range []error{nil, e403, cosErrf(500, "x"), errors.New("x")} {
		if cosAvailUnloadHidden(err) != cosAvailHiddenByErr(err) {
			t.Fatalf("应与 cosAvailHiddenByErr 一致：%v", err)
		}
	}
	// 缓存键可用：hidden 带 unload 键 → cosAvailHiddenFor 生效（按租户键控）
	cosAvailReset()
	defer cosAvailReset()
	cosAvailByTenant["TEN-SB"] = &cosAvailEntry{hidden: map[string]bool{cosAvailKeyUnload: true}}
	if !cosAvailHiddenFor("TEN-SB", cosAvailKeyUnload) {
		t.Fatal("盛包租户应隐藏 unload")
	}
	if cosAvailHiddenFor("TEN-UV", cosAvailKeyUnload) {
		t.Fatal("另一租户不受影响")
	}
}

func TestCosAvailHiddenHintAccurateAndEntryHidden(t *testing.T) {
	if got := cosAvailHiddenHint(cosSecVehicles); !strings.Contains(got, "无人车") || strings.Contains(got, "盛包") {
		t.Errorf("vehicle hint = %q", got)
	}
	if got := cosAvailHiddenHint(cosSecBrief); !strings.Contains(got, "盛包") {
		t.Errorf("brief hint = %q", got)
	}
	if got := cosAvailHiddenHint(cosSecMentions); !strings.Contains(got, "成员") {
		t.Errorf("mentions hint = %q", got)
	}
	cosAvailMu.Lock()
	old := cosAvailByTenant["TEN-NAV-T"]
	cosAvailByTenant["TEN-NAV-T"] = &cosAvailEntry{hidden: map[string]bool{cosSecVehicles: true, cosSecOrders: true}}
	cosAvailMu.Unlock()
	defer func() {
		cosAvailMu.Lock()
		if old == nil {
			delete(cosAvailByTenant, "TEN-NAV-T")
		} else {
			cosAvailByTenant["TEN-NAV-T"] = old
		}
		cosAvailMu.Unlock()
	}()
	if !cosNavEntryHidden("TEN-NAV-T", cosSecVehicles) {
		t.Error("vehicles should be hidden")
	}
	if !cosNavEntryHidden("TEN-NAV-T", cosSecFollow) {
		t.Error("follow should follow orders hidden")
	}
	if cosNavEntryHidden("TEN-NAV-T", cosSecWorkbench) {
		t.Error("workbench must stay visible")
	}
	if cosNavEntryHidden("TEN-NAV-T", cosSecMembers) {
		t.Error("members must stay visible")
	}
}
