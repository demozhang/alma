package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestCosReconcileDayParam 对账 day 参数透传（后端真值：platform-compare/ops-compare 都吃 day）。
func TestCosReconcileDayParam(t *testing.T) {
	var days []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		days = append(days, r.URL.Query().Get("day"))
		switch {
		case strings.HasSuffix(r.URL.Path, "/platform-compare"):
			fmt.Fprint(w, `{"compare":{"day":"2026-12-28","source":"platform","platform_cents":0,"system_cents":0}}`)
		case strings.HasSuffix(r.URL.Path, "/ops-compare"):
			fmt.Fprint(w, `{"generated_at":"2026-12-28T01:00:00Z","days":[],"system_label":"系统账","day_basis":"Asia/Shanghai"}`)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-U"}
	if _, err := c.cosReconcileDataForDay("TEN-U", "2026-12-28"); err != nil {
		t.Fatalf("cosReconcileDataForDay: %v", err)
	}
	if len(days) != 2 || days[0] != "2026-12-28" || days[1] != "2026-12-28" {
		t.Fatalf("day param not passed to both endpoints: %v", days)
	}
	days = nil
	if _, err := c.cosReconcileDataFor("TEN-U"); err != nil {
		t.Fatalf("cosReconcileDataFor: %v", err)
	}
	for _, d := range days {
		if d != "" {
			t.Fatalf("empty day should not be sent: %v", days)
		}
	}
}

// TestCosReconFareClaimsFilteredParams 催办多维筛选参数透传（后端真值钉死）。
func TestCosReconFareClaimsFilteredParams(t *testing.T) {
	var got url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		got = r.URL.Query()
		fmt.Fprint(w, `{"items":[],"summary":{"open_total":0,"open_by_duty_aging":{},"open_stale_count":0}}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-U"}
	if _, err := c.cosReconFareClaimsFilteredFor("TEN-U", "open", "carrier_unmetered", "carrier", "stale", 50); err != nil {
		t.Fatalf("cosReconFareClaimsFilteredFor: %v", err)
	}
	want := map[string]string{
		"status": "open", "duty": "carrier_unmetered", "owner_side": "carrier",
		"aging": "stale", "offset": "50", "limit": "50",
	}
	for k, v := range want {
		if got.Get(k) != v {
			t.Fatalf("param %s = %q, want %q (all: %v)", k, got.Get(k), v, got)
		}
	}
	// 空筛选不传
	if _, err := c.cosReconFareClaimsFor("TEN-U"); err != nil {
		t.Fatalf("cosReconFareClaimsFor: %v", err)
	}
	for _, k := range []string{"status", "duty", "owner_side", "aging", "offset"} {
		if got.Get(k) != "" {
			t.Fatalf("param %s should be empty, got %q", k, got.Get(k))
		}
	}
}

func TestCosReconClaimMenuLabels(t *testing.T) {
	if got := cosReconClaimMenuLabel("责任", "carrier_unmetered", cosReconClaimDutyOpts()); got != "责任：承运方未计费" {
		t.Fatalf("duty menu label = %q", got)
	}
	if got := cosReconClaimMenuLabel("账龄", "weird_bucket", cosReconClaimAgingOpts()); got != "账龄：其他" {
		t.Fatalf("unknown aging menu label = %q", got)
	}
	if got := cosReconClaimMenuLabel("状态", "", cosReconClaimStatusOpts()); got != "状态：全部" {
		t.Fatalf("empty menu label = %q", got)
	}
	st := &cosReconOpsState{}
	if cosReconClaimSig(st) != "|||" {
		t.Fatalf("empty sig = %q", cosReconClaimSig(st))
	}
	st.claimDuty = "unmanned"
	if !strings.Contains(cosReconClaimSig(st), "unmanned") {
		t.Fatalf("sig should contain duty")
	}
}

// TestCosReconcileDayBarRender 对账业务日筛选条渲染守卫：预设 + 标注；主文案无英文残留。
func TestCosReconcileDayBarRender(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/dispositions") {
			fmt.Fprint(w, `{"items":[]}`)
			return
		}
		fmt.Fprint(w, `{}`)
	}))
	defer srv.Close()
	old := cosreconcileSt
	st := &cosreconcileState{
		tenant: "TEN-X", fetchedDay: "",
		data: &cosReconcileData{
			Platform: &cosPlatformCompareResp{Compare: cosPlatformCompare{Day: "2026-12-29", PlatformDone: 1, SystemDone: 1, Matched: 1}},
			Ops:      &cosOpsCompareResp{GeneratedAt: "2026-12-29T01:00:00Z", Days: []cosReconDay{}, DayBasis: "Asia/Shanghai"},
		},
		day: cosListFilterState{DatePreset: cosDatePresetToday, DateFrom: cosOpsToday(), DateTo: cosOpsToday()},
	}
	st.fetchedDay = st.day.cosListFilterDay()
	cosreconcileSt = st
	t.Cleanup(func() { cosreconcileSt = old })
	cosListTextPrev = map[*string]string{}
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X", base: srv.URL, hc: srv.Client()}, prefix: "cosm-"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(1500).Children(func() {
			a.cosreconcileContent(c, panel, themeLightForTest())
		})
	}, 1120, 1520)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "reconcile day bar", texts, []string{
		"日期", "今天", "昨天", "自定义", "清空筛选",
		"对账日走后端参数（平台账与运营账都按该业务日口径）。",
	})
	cosBatch2NoLeak(t, "reconcile day bar", texts, []string{
		"platform-compare", "ops-compare", "day=", "YYYY-MM-DD", "{", "}",
	})
}
