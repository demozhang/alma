package app

import "testing"

func TestCosDeepLinkSectionParsing(t *testing.T) {
	cases := []struct {
		raw  string
		sec  string
		want bool
	}{
		{"alma://cos", cosSecWorkbench, true},
		{"alma://cos/", cosSecWorkbench, true},
		{"alma://cos/brief", cosSecBrief, true},
		{"alma://cos/alerts", cosSecAlerts, true},
		{"cos://workbench", cosSecWorkbench, true},
		{"cos://board", cosSecBoard, true},
		{"alma://team", "", false},
		{"https://example.com/cos", "", false},
		{"alma://cos/not-a-section", "", false},
	}
	for _, tc := range cases {
		sec, ok := cosDeepLinkSection(tc.raw)
		if ok != tc.want || sec != tc.sec {
			t.Fatalf("%q → (%q,%v) want (%q,%v)", tc.raw, sec, ok, tc.sec, tc.want)
		}
	}
}

func TestCosWebURLTargetMapping(t *testing.T) {
	cases := []struct {
		raw, sec, tenant string
		ok               bool
	}{
		{"http://127.0.0.1:8010/?tenant=TEN-2304A003CD164EDC#tasks", cosSecBrief, "TEN-2304A003CD164EDC", true},
		{"http://127.0.0.1:8010/?tenant=TEN-39A1D2B883C44122#inbox", cosSecWorkbench, "TEN-39A1D2B883C44122", true},
		{"http://localhost:8010/console/slack.html#approval=APV-ABC", cosSecApprovals, "", true},
		{"https://cos.ccme.cc/console/slack.html#alerts", cosSecAlerts, "", true},
		{"https://agent.ccme.cc/console/slack.html#board", cosSecBoard, "", true},
		{"http://127.0.0.1:8010/m?tenant=TEN-39A1D2B883C44122", cosSecWorkbench, "TEN-39A1D2B883C44122", true},
		{"https://example.com/#tasks", "", "", false},
		{"http://127.0.0.1:8010/api/health", "", "", false},
		{"http://127.0.0.1:8010/", "", "", false},
	}
	for _, tc := range cases {
		sec, tenant, ok := cosWebURLTarget(tc.raw)
		if ok != tc.ok || sec != tc.sec || tenant != tc.tenant {
			t.Fatalf("%q → (%q,%q,%v) want (%q,%q,%v)", tc.raw, sec, tenant, ok, tc.sec, tc.tenant, tc.ok)
		}
	}
}

func TestCosConsoleDeepURL(t *testing.T) {
	base := "http://127.0.0.1:8010/console/slack.html"
	if got := cosConsoleDeepURL(base, "approval=APV-1", "TEN-1"); got != base+"?tenant=TEN-1#approval=APV-1" {
		t.Fatalf("approval deep url: %q", got)
	}
	if got := cosConsoleDeepURL(base+"?x=1", "rule=R4", "TEN-1"); got != base+"?x=1&tenant=TEN-1#rule=R4" {
		t.Fatalf("existing query: %q", got)
	}
	if got := cosConsoleDeepURL(base+"?tenant=OLD&x=1", "rule=R4", "NEW"); got != base+"?x=1&tenant=NEW#rule=R4" {
		t.Fatalf("replace tenant: %q", got)
	}
	if got := cosConsoleDeepURL(base, "", ""); got != base {
		t.Fatalf("empty: %q", got)
	}
}

func TestCosAlmaSkillForRule(t *testing.T) {
	if sk, ok := cosAlmaSkillForRule("R4"); !ok || sk.ID != "sop-r4-overdue-sign" {
		t.Fatalf("R4 skill: %+v %v", sk, ok)
	}
	if _, ok := cosAlmaSkillForRule("R15"); ok {
		t.Fatalf("R15 没有独立 SOP 不该编")
	}
}

func TestCosNewErrorAlertRules(t *testing.T) {
	got := cosNewErrorAlertRules([]string{"R1"}, []string{"R1", "R2", "R1"})
	if len(got) != 1 || got[0] != "R2" {
		t.Fatalf("new error alert rules: %v", got)
	}
	if len(cosNewErrorAlertRules(nil, []string{"R1"})) != 1 {
		t.Fatalf("first poll should treat all as new (caller uses baseline first-run guard)")
	}
}
