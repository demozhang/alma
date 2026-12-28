package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCosPluginWorkLedgerModeClient(t *testing.T) {
	var putBody map[string]any
	var gotMethod, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "GET" {
			fmt.Fprint(w, `{"ok":true,"mode":"enforce","config_mode":"enforce","env_mode":"off","reason":"shadow 对账通过","updated_by":"盛包","updated_at":"2026-12-27T09:26:34Z"}`)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &putBody)
		fmt.Fprint(w, `{"ok":true,"mode":"shadow","config_mode":"shadow","env_mode":"off","reason":"先灰度","updated_by":"老板","updated_at":"2026-12-29T03:00:00Z"}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	m, err := c.cosPluginWorkLedgerModeFor("TEN-X", "p1")
	if err != nil || m.Mode != "enforce" || m.ConfigMode != "enforce" || m.UpdatedBy != "盛包" {
		t.Fatalf("get = %+v err=%v", m, err)
	}
	if gotMethod != "GET" || gotPath != "/v1/tenants/TEN-X/app-plugins/p1/work-ledger-mode" {
		t.Fatalf("get path = %s %s", gotMethod, gotPath)
	}
	m2, err := c.cosSetPluginWorkLedgerModeFor("TEN-X", "p1", " shadow ", " 先灰度 ")
	if err != nil || m2.Mode != "shadow" || m2.Reason != "先灰度" {
		t.Fatalf("put = %+v err=%v", m2, err)
	}
	if gotMethod != "PUT" || gotPath != "/v1/tenants/TEN-X/app-plugins/p1/work-ledger-mode" {
		t.Fatalf("put path = %s %s", gotMethod, gotPath)
	}
	if putBody["mode"] != "shadow" || putBody["reason"] != "先灰度" {
		t.Fatalf("put body = %v", putBody)
	}
	// owner-only 403 透传
	srvErr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(403)
		fmt.Fprint(w, `{"detail":"只有所有者可以切换 Work Ledger 模式"}`)
	}))
	defer srvErr.Close()
	cErr := &cosClient{base: srvErr.URL, hc: srvErr.Client()}
	_, err = cErr.cosSetPluginWorkLedgerModeFor("TEN-X", "p1", "shadow", "")
	var he *cosHTTPError
	if !errors.As(err, &he) || he.Status != 403 || !strings.Contains(he.Msg, "只有所有者") {
		t.Fatalf("403 err = %#v", err)
	}
}

func TestCosWorkLedgerModeHelpers(t *testing.T) {
	if got := cosWorkLedgerModeLabel("off"); !strings.Contains(got, "off") {
		t.Errorf("off = %q", got)
	}
	if got := cosWorkLedgerModeLabel("shadow"); !strings.Contains(got, "shadow") {
		t.Errorf("shadow = %q", got)
	}
	if got := cosWorkLedgerModeLabel("enforce"); !strings.Contains(got, "enforce") {
		t.Errorf("enforce = %q", got)
	}
	if m, r, err := cosWorkLedgerModeValidate(" shadow ", " 原因 "); err != nil || m != "shadow" || r != "原因" {
		t.Fatalf("valid = %q %q %v", m, r, err)
	}
	if _, _, err := cosWorkLedgerModeValidate("bad", ""); err == nil {
		t.Fatal("bad mode should fail")
	}
	if _, _, err := cosWorkLedgerModeValidate("off", strings.Repeat("长", 201)); err == nil {
		t.Fatal("long reason should fail")
	}
}
