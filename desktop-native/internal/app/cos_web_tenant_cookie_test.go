package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCosPlatformAdminCookieTenantPreferred(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/auth/me":
			fmt.Fprint(w, `{"authenticated":true,"user":{"id":"ADMIN","tenant_id":"","email":"admin@cos.local","display_name":"张雷","role":"owner","role_label":"所有者"}}`)
		case "/v1/tenants", "/v1/tenants/":
			fmt.Fprint(w, `[{"id":"T-SB","name":"盛包"},{"id":"T-UVD","name":"无人车运营台账"}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cosWebModeOverride = true
	cosWebReadCookieHook = func(name string) string {
		if name == cosAlmaTenantCookie {
			return "T-UVD"
		}
		return ""
	}
	defer func() { cosWebModeOverride = false; cosWebReadCookieHook = nil }()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	if err := c.whoami(); err != nil {
		t.Fatal(err)
	}
	if c.tenant != "T-UVD" || c.tenantName != "无人车运营台账" {
		t.Fatalf("cookie tenant = %q / %q, want T-UVD / 无人车运营台账", c.tenant, c.tenantName)
	}
	// 无效 cookie 回退第一个租户
	cosWebReadCookieHook = func(string) string { return "T-NOT-FOUND" }
	c2 := &cosClient{base: srv.URL, hc: srv.Client()}
	if err := c2.whoami(); err != nil {
		t.Fatal(err)
	}
	if c2.tenant != "T-SB" || c2.tenantName != "盛包" {
		t.Fatalf("fallback = %q / %q", c2.tenant, c2.tenantName)
	}
}

func TestCosWebWriteTenantCookieAndNavigateHooks(t *testing.T) {
	cosWebModeOverride = true
	var gotName, gotVal string
	var gotAge int
	var nav string
	cosWebWriteCookieHook = func(name, value string, maxAge int) { gotName, gotVal, gotAge = name, value, maxAge }
	cosWebNavigateHook = func(path string) { nav = path }
	defer func() { cosWebModeOverride = false; cosWebWriteCookieHook = nil; cosWebNavigateHook = nil }()
	cosWebWriteCookie(cosAlmaTenantCookie, "T-UVD", 28800)
	cosWebNavigate("/")
	if gotName != "cos_alma_tenant" || gotVal != "T-UVD" || gotAge != 28800 || nav != "/" {
		t.Fatalf("cookie/nav = %s=%s age=%d nav=%q", gotName, gotVal, gotAge, nav)
	}
}
