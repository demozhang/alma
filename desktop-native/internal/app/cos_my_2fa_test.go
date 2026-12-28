package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCosMy2FAClient(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/auth/2fa/status":
			fmt.Fprint(w, `{"enabled":false,"setup_pending":false,"recovery_codes_remaining":0}`)
		case "/auth/2fa/setup":
			fmt.Fprint(w, `{"ok":true,"secret":"SECRET","otpauth_uri":"otpauth://totp/CommitmentOS:a@x.com?secret=SECRET"}`)
		case "/auth/2fa/enable":
			fmt.Fprint(w, `{"ok":true,"enabled":true,"recovery_codes":["c1","c2"]}`)
		case "/auth/2fa/disable":
			fmt.Fprint(w, `{"ok":true,"enabled":false}`)
		case "/auth/2fa/recovery/regenerate":
			fmt.Fprint(w, `{"ok":true,"recovery_codes":["r1"]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	var st cosMy2FAStatus
	if err := c.cos2FACall("GET", "/auth/2fa/status", nil, &st); err != nil || st.Enabled || st.RecoveryCodesRemaining != 0 {
		t.Fatalf("status=%+v err=%v", st, err)
	}
	var setup struct {
		Secret string `json:"secret"`
		URI    string `json:"otpauth_uri"`
	}
	if err := c.cos2FACall("POST", "/auth/2fa/setup", map[string]any{}, &setup); err != nil {
		t.Fatal(err)
	}
	if setup.Secret != "SECRET" {
		t.Fatalf("setup=%+v", setup)
	}
	var en struct {
		Enabled       bool     `json:"enabled"`
		RecoveryCodes []string `json:"recovery_codes"`
	}
	if err := c.cos2FACall("POST", "/auth/2fa/enable", map[string]any{"code": "123456"}, &en); err != nil || !en.Enabled || len(en.RecoveryCodes) != 2 {
		t.Fatalf("enable=%+v err=%v", en, err)
	}
	var out map[string]any
	if err := c.cos2FACall("POST", "/auth/2fa/disable", map[string]any{"code": "123456"}, &out); err != nil {
		t.Fatal(err)
	}
	if err := c.cos2FACall("POST", "/auth/2fa/recovery/regenerate", map[string]any{"code": "123456"}, &out); err != nil {
		t.Fatal(err)
	}
	if len(paths) != 5 {
		t.Fatalf("paths=%v", paths)
	}
}
