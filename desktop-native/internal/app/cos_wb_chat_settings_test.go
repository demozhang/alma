package app

import (
	"strings"
	"testing"
)

func TestCosWBChatAppearanceHelpers(t *testing.T) {
	wb := &cosWBState{}
	if got := cosWBChatFontSize(wb); got != 13 {
		t.Fatalf("默认字号 = %d，want 13（Orca 源码默认）", got)
	}
	if got := cosWBChatMaxWidth(wb); got != 736 {
		t.Fatalf("默认宽 = %v，want 736", got)
	}
	cosWBChatFontStep(wb, 1)
	if got := cosWBChatFontSize(wb); got != 14 {
		t.Fatalf("+1 字号 = %d，want 14", got)
	}
	wb.chatFontSize = 99
	if got := cosWBChatFontSize(wb); got != 28 {
		t.Fatalf("字号上限 = %d，want 28", got)
	}
	wb.chatFontSize = 1
	if got := cosWBChatFontSize(wb); got != 12 {
		t.Fatalf("字号下限 = %d，want 12", got)
	}
	cosWBChatFontReset(wb)
	if got := cosWBChatFontSize(wb); got != 13 {
		t.Fatalf("重置字号 = %d，want 13", got)
	}
	for width, want := range map[string]float32{
		"":            736,
		"comfortable": 736,
		"wide":        960,
		"full":        100000,
		"bogus":       736,
	} {
		wb.chatWidth = width
		if got := cosWBChatMaxWidth(wb); got != want {
			t.Errorf("width %q max = %v，want %v", width, got, want)
		}
	}
	// Orca --text-xs = min(正文, --chat-ui-size * 12/14)；默认 13 时 UI 14 → meta 12。
	wb.chatFontSize = 13
	if got := cosWBChatMetaSize(wb); got != 12 {
		t.Fatalf("默认 13px meta = %v，want 12", got)
	}
	wb.chatFontSize = 14
	if got := cosWBChatMetaSize(wb); got != 12 {
		t.Fatalf("14px meta = %v，want 12", got)
	}
	wb.chatFontSize = 28
	if got, want := cosWBChatMetaSize(wb), float32(20*12.0/14.0); got != want {
		t.Fatalf("28px meta = %v，want %v", got, want)
	}
	wb.chatFontSize = 12
	if got, want := cosWBChatMetaSize(wb), float32(12*12.0/14.0); got != want {
		t.Fatalf("12px meta = %v，want %v", got, want)
	}
}

func TestCosWBChatAppearancePersistsInUIState(t *testing.T) {
	old := cosWBSt
	cosWBSt = &cosWBState{}
	t.Cleanup(func() { cosWBSt = old })
	tree := map[string]any{"ui": map[string]any{}}
	a := &App{settingsTree: tree}
	cosWBLoadChatAppearanceFromUI(map[string]any{"ui": map[string]any{
		"cosWorkbenchChatFontSize": float64(18),
		"cosWorkbenchChatWidth":    "wide",
	}})
	wb := cosWBGet()
	if got := cosWBChatFontSize(wb); got != 18 {
		t.Fatalf("load font = %d，want 18", got)
	}
	if got := cosWBChatWidth(wb); got != "wide" {
		t.Fatalf("load width = %q，want wide", got)
	}
	wb.chatFontSize = 99
	wb.chatWidth = "full"
	cosWBSaveChatAppearanceUI(a, wb)
	u, _ := tree["ui"].(map[string]any)
	if got, _ := u["cosWorkbenchChatFontSize"].(float64); got != 28 {
		t.Fatalf("saved clamp font = %v，want 28 (ui=%v)", u["cosWorkbenchChatFontSize"], u)
	}
	if got, _ := u["cosWorkbenchChatWidth"].(string); got != "full" {
		t.Fatalf("saved width = %q，want full", got)
	}
	// 非法值忽略，不写坏状态。
	cosWBLoadChatAppearanceFromUI(map[string]any{"ui": map[string]any{
		"cosWorkbenchChatFontSize": float64(2),
		"cosWorkbenchChatWidth":    "bogus",
	}})
	if got := cosWBChatFontSize(wb); got != 12 {
		t.Fatalf("undersize clamp = %d，want 12", got)
	}
	if got := cosWBChatWidth(wb); got != "full" {
		t.Fatalf("非法 width 不应覆盖原值：%q", got)
	}
}

func TestCosWBChatSettingsMenuRendersAndApplies(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "chatset-", section: cosSecInbox}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(2))
	_ = wi
	a := &App{settingsTree: map[string]any{"ui": map[string]any{}}}
	tt := cosWBRenderTester(t, a, panel)
	if err := tt.Click("聊天设置"); err != nil {
		t.Fatalf("找不到聊天设置按钮: %v", err)
	}
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"文字大小", "13 px", "增大字体大小", "减小字体大小", "重置", "仅影响聊天区字号", "宽度", "舒适", "宽", "全宽"} {
		if !strings.Contains(texts, want) {
			t.Errorf("聊天设置菜单缺 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("增大字体大小"); err != nil {
		t.Fatalf("点击增大字体大小失败: %v", err)
	}
	tt.Frame()
	if got := cosWBChatFontSize(wb); got != 14 {
		t.Fatalf("增大后字号 = %d，want 14", got)
	}
	u, _ := a.settingsTree["ui"].(map[string]any)
	if got, _ := u["cosWorkbenchChatFontSize"].(float64); got != 14 {
		t.Fatalf("字号未持久化: ui=%v", u)
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "14 px") {
		t.Fatalf("菜单未刷新为 14 px\n%s", strings.Join(tt.Texts(), "\n"))
	}
	// 宽度切换（若点字号后菜单仍开；若被 popover 关掉则重新打开）。
	if err := tt.Click("宽"); err != nil {
		_ = tt.Click("聊天设置")
		tt.Frame()
		if err2 := tt.Click("宽"); err2 != nil {
			t.Fatalf("点击宽度「宽」失败: %v / %v", err, err2)
		}
	}
	tt.Frame()
	if got := cosWBChatWidth(wb); got != "wide" {
		t.Fatalf("宽度 = %q，want wide", got)
	}
	// sbSaveUI 会替换 settingsTree["ui"]，重新取当前 map 断言写入结果。
	u2, _ := a.settingsTree["ui"].(map[string]any)
	if got, _ := u2["cosWorkbenchChatWidth"].(string); got != "wide" {
		t.Fatalf("宽度未持久化: ui=%v", u2)
	}
}
