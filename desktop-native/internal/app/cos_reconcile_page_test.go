package app

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCosReconcileDataForDecodesCompareAndOps(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/tenants/TEN-U/reconcile/platform-compare":
			fmt.Fprint(w, `{"compare":{"day":"2026-12-29","source":"platform","platform_cents":22825,
				"platform_done":10,"platform_no_fare":0,"system_cents":0,"system_done":0,"delta_cents":22825,
				"platform_only":["DP-1","DP-2"],"system_only":[],"platform_only_count":10,"system_only_count":0,"matched":0}}`)
		case "/v1/tenants/TEN-U/reconcile/ops-compare":
			fmt.Fprint(w, `{"generated_at":"2026-12-28T17:50:21Z","system_label":"在册全量承诺",
				"day_basis":"Asia/Shanghai","note":"运营 0 条=还没贴表，属正常空",
				"days":[{"day":"2026-12-28","system":{"count":212,"amount_cents":418993,"label":"在册全量承诺"},
					"ops":{"count":0,"amount_cents":0},"ops_uploaded":false,"delta_cents":418993,"tolerance_ok":false,
					"only_in_system":["DP-261228-000","DP-261228-002"],"only_in_ops":[]},
					{"day":"2026-12-27","system":{"count":10,"amount_cents":10000},"ops":{"count":10,"amount_cents":10000},
					"ops_uploaded":true,"delta_cents":0,"tolerance_ok":true,"only_in_system":[],"only_in_ops":[]}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-U"}
	d, err := c.cosReconcileDataFor("TEN-U")
	if err != nil {
		t.Fatalf("cosReconcileDataFor: %v", err)
	}
	if d.Platform == nil || d.Ops == nil {
		t.Fatalf("nil sections: %+v", d)
	}
	pc := d.Platform.Compare
	if pc.Day != "2026-12-29" || pc.PlatformCents != 22825 || pc.PlatformDone != 10 || pc.DeltaCents != 22825 || pc.PlatformOnlyCount != 10 || len(pc.PlatformOnly) != 2 {
		t.Fatalf("platform compare decode: %+v", pc)
	}
	if len(d.Ops.Days) != 2 || d.Ops.Days[0].Day != "2026-12-28" || d.Ops.Days[0].OpsUploaded || !d.Ops.Days[1].OpsUploaded || !d.Ops.Days[1].ToleranceOK {
		t.Fatalf("ops compare decode: %+v", d.Ops.Days)
	}
	if d.Ops.DayBasisOrDash() != "Asia/Shanghai" {
		t.Fatalf("day basis = %q", d.Ops.DayBasisOrDash())
	}
	if err := c.cosReconcileAvailableProbe(); err != nil {
		t.Fatalf("probe should be nil: %v", err)
	}
}

func TestCosReconcile403HidesNav(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(403)
		fmt.Fprint(w, `{"detail":"FEATURE_NOT_AVAILABLE: 当前工作区未启用该功能。"}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-SB"}
	_, err := c.cosReconcileDataFor("TEN-SB")
	var he *cosHTTPError
	if !errors.As(err, &he) || he.Status != 403 || !cosAvailHiddenByErr(err) {
		t.Fatalf("err = %#v", err)
	}
}

func TestCosReconcileFormatters(t *testing.T) {
	cases := map[int]string{0: "¥0.00", 1: "¥0.01", 100: "¥1.00", 22825: "¥228.25", 418993: "¥4,189.93", 100000000: "¥1,000,000.00", -123456: "-¥1,234.56"}
	for cents, want := range cases {
		if got := cosMoneyCentsText(cents); got != want {
			t.Errorf("money %d = %q, want %q", cents, got, want)
		}
	}
	if got := cosDeltaMoneyText(22825); got != "+¥228.25" {
		t.Errorf("delta positive = %q", got)
	}
	if got := cosDeltaMoneyText(-500); got != "-¥5.00" {
		t.Errorf("delta negative = %q", got)
	}
	if got := cosDeltaMoneyText(0); got != "¥0.00" {
		t.Errorf("delta zero = %q", got)
	}
	if label, balanced := cosReconcileDiffLabel(0, 0, 0); label != "平账" || !balanced {
		t.Errorf("balanced = %q/%v", label, balanced)
	}
	if label, balanced := cosReconcileDiffLabel(1, 0, 100); label != "有差异" || balanced {
		t.Errorf("diff = %q/%v", label, balanced)
	}
	if got := cosReconDayLabel(cosReconDay{OpsUploaded: false}); got != "运营未贴表" {
		t.Errorf("day unuploaded = %q", got)
	}
	if got := cosReconDayLabel(cosReconDay{OpsUploaded: true, ToleranceOK: true, DeltaCents: 0}); got != "平账" {
		t.Errorf("day balanced = %q", got)
	}
	if got := cosReconDayLabel(cosReconDay{OpsUploaded: true, ToleranceOK: true, DeltaCents: 5}); got != "容差内" {
		t.Errorf("day tolerance = %q", got)
	}
	if got := cosReconDayLabel(cosReconDay{OpsUploaded: true, ToleranceOK: false, DeltaCents: 5}); got != "有差异" {
		t.Errorf("day diff = %q", got)
	}
	if got := cosReconIDsPreview([]string{"A", "B", "C", "D"}, 2); got != "A、B 等 4 单" {
		t.Errorf("ids preview = %q", got)
	}
	if got := cosReconIDsPreview(nil, 3); got != "" {
		t.Errorf("ids empty = %q", got)
	}
	if got := (&cosOpsCompareResp{}).DayBasisOrDash(); got != "—" {
		t.Errorf("day basis empty = %q", got)
	}
	if strings.TrimSpace(cosMoneyCentsText(0)) == "" {
		t.Error("money empty")
	}
}
