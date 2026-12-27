package app

import "testing"

// 报警通知分区纯函数：排序（失败在前 / 严重度在前）与时间展示。

func TestCosAlertsSortNotesFailedFirst(t *testing.T) {
	in := []cosWfNote{
		{ID: "a", Status: "ok"},
		{ID: "b", Status: "error"},
		{ID: "c", Status: "ok"},
		{ID: "d", Status: "failed"},
	}
	out := cosalertsSortNotes(in)
	if out[0].ID != "b" || out[1].ID != "d" || out[2].ID != "a" || out[3].ID != "c" {
		t.Fatalf("失败在前且同级保持后端顺序，实得 %v", []string{out[0].ID, out[1].ID, out[2].ID, out[3].ID})
	}
	if len(in) != 4 || in[0].ID != "a" {
		t.Fatalf("不得修改入参")
	}
}

func TestCosAlertsSortRulesSeverityThenCount(t *testing.T) {
	in := []cosAlertRule{
		{Rule: "R5", Severity: "info", Count: 9},
		{Rule: "R1", Severity: "error", Count: 5},
		{Rule: "R2", Severity: "warn", Count: 2},
		{Rule: "R3", Severity: "warn", Count: 7},
		{Rule: "R9", Severity: "weird", Count: 1},
	}
	out := cosalertsSortRules(in)
	want := []string{"R1", "R3", "R2", "R5", "R9"}
	for i, w := range want {
		if out[i].Rule != w {
			t.Fatalf("位置 %d 期望 %s，实得 %s", i, w, out[i].Rule)
		}
	}
}

func TestCosAlertsTimeLocalOrRaw(t *testing.T) {
	if got := cosalertsTime("not-a-time"); got != "not-a-time" {
		t.Fatalf("解不出应原样返回，实得 %q", got)
	}
	if got := cosalertsTime("2026-12-26T17:09:52.425597+00:00"); len(got) != len("01-02 15:04") {
		t.Fatalf("RFC3339 应转成本地 月-日 时:分，实得 %q", got)
	}
}

func TestCosAlertsAgentLabel(t *testing.T) {
	if got := cosalertsAgentLabel(&cosWfOverview{}); got != "巡检 Agent 未运行" {
		t.Fatalf("latest_run 为 null 应如实说未运行，实得 %q", got)
	}
}
