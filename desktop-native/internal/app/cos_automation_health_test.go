package app

// 2026-12-31 第 2 批：自动化规则“不会触发/可能不触发”提示只用真实字段（停用/warnings/未接线触发），
// 没有运行历史数据时不编“健康/最近运行”。

import (
	"strings"
	"testing"
)

func TestCosAutomationHealthNoteTruth(t *testing.T) {
	if got := cosAutomationHealthNote(cosAutomationRule{Enabled: false}); !strings.Contains(got, "不会触发") {
		t.Errorf("停用规则应提示不会触发: %q", got)
	}
	got := cosAutomationHealthNote(cosAutomationRule{Enabled: true, TriggerType: "keyword", Warnings: []string{"runtime rule has no keyword"}})
	if !strings.Contains(got, "可能不会触发") || !strings.Contains(got, "runtime rule has no keyword") {
		t.Errorf("真实 warnings 应显示: %q", got)
	}
	for _, tt := range []string{"schedule.cron", "app.webhook"} {
		got := cosAutomationHealthNote(cosAutomationRule{Enabled: true, TriggerType: tt})
		if !strings.Contains(got, "尚未接线") || !strings.Contains(got, "不会触发") {
			t.Errorf("未接线触发 %s 应提示不会触发: %q", tt, got)
		}
	}
	// 启用的 keyword/mention 规则没有 warnings 时不得编造“不会触发/健康”提示。
	for _, trig := range []string{"keyword", "mention", "app.action", "app.intake"} {
		if got := cosAutomationHealthNote(cosAutomationRule{Enabled: true, TriggerType: trig}); got != "" {
			t.Errorf("无真实依据的 %s 规则不应出健康提示: %q", trig, got)
		}
	}
}
