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
