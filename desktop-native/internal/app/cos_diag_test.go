package app

// AI 诊断守卫：解析/找回复/分桶/采纳选择（纯函数，不连网）。

import (
	"strings"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func TestCosDiagParse(t *testing.T) {
	cases := []struct {
		name         string
		reply        string
		wantV, wantE string
		wantVEmpty   bool
	}{
		{"标准两行", "建议：批准\n依据：候选车在线电量 56%，超时未发车 219 分钟", "批准", "候选车在线电量 56%，超时未发车 219 分钟", false},
		{"带粗体与列表符", "**建议**：驳回\n- **依据**：风险高且候选车已离线", "驳回", "风险高且候选车已离线", false},
		{"单行带前缀空格", "  建议: 验收\n  依据: 证据齐全", "验收", "证据齐全", false},
		{"只有建议无依据", "建议：批准", "批准", "", false},
		{"没按格式回：原文首行兜底不编建议", "这条是 R4 超期未签收，建议人工核对物流轨迹。", "", "这条是 R4 超期未签收，建议人工核对物流轨迹。", true},
		{"空回复", "", "", "", true},
		{"有建议 + 前置说明行", "分析如下：\n建议：批准\n依据：无冲突", "批准", "无冲突", false},
		{"有建议 + 前置行无依据行 → 前置行兜底", "分析如下：\n建议：批准", "批准", "分析如下：", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, e := cosDiagParse(tc.reply)
			if v != tc.wantV || e != tc.wantE {
				t.Fatalf("parse(%q) = (%q, %q), want (%q, %q)", tc.reply, v, e, tc.wantV, tc.wantE)
			}
			if tc.wantVEmpty && v != "" {
				t.Fatalf("兜底场景不该编出 verdict：%q", v)
			}
		})
	}
}

func TestCosDiagFindReply(t *testing.T) {
	msg := func(role, text string) api.Message {
		return api.Message{Message: api.UIMessage{Role: role, Parts: []api.Part{{Type: "text", Text: text}}}}
	}
	msgs := []api.Message{
		msg("user", "旧问题"),
		msg("assistant", "旧回答"),
		msg("user", "【AI 诊断】新问题"),
		msg("assistant", "建议：批准\n依据：x"),
	}
	if got, ok := cosDiagFindReply(msgs, "【AI 诊断】新问题"); !ok || !strings.Contains(got, "建议：批准") {
		t.Fatalf("应找到新回复，got (%q,%v)", got, ok)
	}
	if _, ok := cosDiagFindReply(msgs, "不存在的提问"); ok {
		t.Fatal("没有对应提问应 false")
	}
	// 提问后还没有助手消息 → false
	if _, ok := cosDiagFindReply(msgs[:3], "【AI 诊断】新问题"); ok {
		t.Fatal("回复未到应 false")
	}
}

func TestCosDiagBucket(t *testing.T) {
	cases := []struct {
		status, verdict, want string
	}{
		{"", "", ""},
		{"running", "", ""},
		{"done", "批准", "auto"},
		{"done", "驳回", "auto"},
		{"done", "验收", "auto"},
		{"done", "需核对", "check"},
		{"done", "补客户名", "check"},
		{"done", "要你判断", "judge"},
		{"done", "", "judge"}, // 诊断完但无明确建议 → 仍归人要判断
	}
	for _, tc := range cases {
		if got := cosDiagBucket(tc.status, tc.verdict); got != tc.want {
			t.Fatalf("bucket(%q,%q) = %q, want %q", tc.status, tc.verdict, got, tc.want)
		}
	}
}

func TestCosTodoDiagAccept(t *testing.T) {
	it := cosInboxItem{RefID: "TSK-1", Actions: []cosInboxAction{
		{Label: "验收", Method: "POST", Endpoint: "/x/accept"},
		{Label: "返工", Method: "POST", Endpoint: "/x/rework"},
	}}
	if act, ok := cosTodoDiagAccept(it, "返工"); !ok || act.Label != "返工" {
		t.Fatalf("verdict 点名返工应选返工，got %q %v", act.Label, ok)
	}
	if act, ok := cosTodoDiagAccept(it, "批准"); !ok || act.Label != "验收" {
		t.Fatalf("没点名应回落第一个动作，got %q %v", act.Label, ok)
	}
	if _, ok := cosTodoDiagAccept(cosInboxItem{RefID: "x"}, "验收"); ok {
		t.Fatal("没有可用动作不该给采纳")
	}
}

func TestCosDiagClip(t *testing.T) {
	if got := cosDiagClip("一二三四五", 3); got != "一二三…" {
		t.Fatalf("clip = %q", got)
	}
	if got := cosDiagClip("短", 10); got != "短" {
		t.Fatalf("clip short = %q", got)
	}
}
