package app

import "testing"

// 2026-12-30 创始人真机报障：AI 助手页出现两个对话框。
// 小诺助手对话页自带输入条时，底部常驻 COS 助手对话框必须隐藏；目录页和其它分区不受影响。
func TestCosAskDockVisibleOnAIAssistant(t *testing.T) {
	cat := &cosAICatalog{Assistants: []cosAIAssistant{{ID: "receipt", Name: "回单验收助手"}}}
	chatting := &cosAIState{catalog: cat, activeID: "receipt"}

	if cosAskDockVisible(cosSecAI, chatting) {
		t.Fatal("AI 助手对话页不应再显示底部 COS 助手对话框（会出现两个输入框）")
	}
	if !cosAskDockVisible(cosSecAI, &cosAIState{catalog: cat}) {
		t.Fatal("AI 助手目录页（未选助手）应保留底部 COS 助手对话框")
	}
	if !cosAskDockVisible(cosSecAI, &cosAIState{}) {
		t.Fatal("AI 助手目录未加载时应保留底部 COS 助手对话框")
	}
	if !cosAskDockVisible(cosSecAI, nil) {
		t.Fatal("AI 状态为空时应保留底部 COS 助手对话框")
	}
	if !cosAskDockVisible(cosSecOrders, chatting) {
		t.Fatal("其它分区不应受 AI 助手选中状态影响")
	}
	if cosAskDockVisible(cosSecInbox, nil) {
		t.Fatal("统一工作台自带输入区，不应再显示底部 COS 助手输入框（会出现两个输入框）")
	}
}
