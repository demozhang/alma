package app

import (
	"testing"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func cosAskTestMsg(role string, parts ...api.Part) api.Message {
	return api.Message{Message: api.UIMessage{Role: role, Parts: parts}}
}

// 2026-12-30 真机报障：助手消息只有 reasoning / tool 分片、没有正文时，
// 旧逻辑因为「最后一条是 assistant」把生成提示藏了，用户只看到自己的气泡。
func TestCosAskHasAssistantTextAfterLastUser(t *testing.T) {
	user := cosAskTestMsg("user", api.Part{Type: "text", Text: "2190189123974041-02_A"})
	thinking := cosAskTestMsg("assistant",
		api.Part{Type: "reasoning", Text: "让我查一下"},
		api.Part{Type: "tool-Bash"},
	)
	answer := cosAskTestMsg("assistant", api.Part{Type: "text", Text: "我这边没有这笔单的数据。"})

	if cosAskHasAssistantTextAfterLastUser([]api.Message{user, thinking}) {
		t.Fatal("只有思考/工具分片的助手消息不应算已有正文（生成提示必须显示）")
	}
	if !cosAskHasAssistantTextAfterLastUser([]api.Message{user, thinking, answer}) {
		t.Fatal("助手已有正文后不应再显示「正在思考」")
	}
	if cosAskHasAssistantTextAfterLastUser([]api.Message{user, answer, user, thinking}) {
		t.Fatal("新一轮用户消息发出后、助手尚无正文时应显示生成提示")
	}
	if cosAskHasAssistantTextAfterLastUser([]api.Message{user}) {
		t.Fatal("只有用户消息时应显示生成提示")
	}
	if cosAskHasAssistantTextAfterLastUser(nil) {
		t.Fatal("空消息列表不应算已有助手正文")
	}
}

// 抽屉标题与线程标题：新 IA 分区不能露出 workbench/followup/rules 这类内部键。
func TestCosAskSectionLabelNewIA(t *testing.T) {
	cases := map[string]string{
		cosSecWorkbench:    "我的工作",
		cosSecWork:         "我的工作",
		cosSecFollow:       "跟单",
		cosSecRules:        "资料与规则",
		cosSecOrderMonitor: "订单监控",
		cosSecOrders:       "订单监控",
	}
	for sec, want := range cases {
		if got := cosAskSectionLabel(sec); got != want {
			t.Errorf("cosAskSectionLabel(%q) = %q, want %q", sec, got, want)
		}
	}
}
