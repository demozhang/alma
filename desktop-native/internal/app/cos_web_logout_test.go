package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestCosWebLogoutCallsAuthLogoutAndRedirects(t *testing.T) {
	var gotMethod, gotPath atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod.Store(r.Method)
		gotPath.Store(r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":true}`)
	}))
	defer srv.Close()
	redirected := make(chan struct{}, 1)
	cosWebModeOverride = true
	cosWebGoLoginHook = func() { redirected <- struct{}{} }
	defer func() { cosWebModeOverride = false; cosWebGoLoginHook = nil }()
	panel := &cosPanel{client: &cosClient{base: srv.URL, hc: srv.Client(), cookie: "cos_session=x"}, authed: true, prefix: "cos-"}
	(&App{}).cosLogout(panel)
	select {
	case <-redirected:
	case <-time.After(3 * time.Second):
		t.Fatal("web logout did not redirect to login")
	}
	if gotMethod.Load() != http.MethodPost || gotPath.Load() != "/auth/logout" {
		t.Fatalf("logout request = %v %v", gotMethod.Load(), gotPath.Load())
	}
	if !panel.authed {
		t.Fatal("web logout must not flash in-app login view (authed should stay until full-page redirect)")
	}
}

func TestCosWebAuthGoneRedirectsLogin(t *testing.T) {
	redirected := make(chan struct{}, 1)
	cosWebModeOverride = true
	cosWebGoLoginHook = func() { redirected <- struct{}{} }
	defer func() { cosWebModeOverride = false; cosWebGoLoginHook = nil }()
	panel := &cosPanel{client: &cosClient{cookie: "cos_session=x"}, authed: true, prefix: "cos-"}
	handled := (&App{}).cosAuthGone(panel, cosErrf(401, "expired"))
	select {
	case <-redirected:
	case <-time.After(2 * time.Second):
		t.Fatal("web 401 did not redirect to login")
	}
	if !handled {
		t.Fatal("cosAuthGone should report handled")
	}
	if !panel.authed {
		t.Fatal("web 401 must not show in-app login view")
	}
}

func TestCosDesktopLogoutKeepsInApp(t *testing.T) {
	cosWebModeOverride = false
	cosWebGoLoginHook = nil
	panel := &cosPanel{client: &cosClient{base: "http://127.0.0.1:1", hc: http.DefaultClient, cookie: "c"}, authed: true, prefix: "cos-"}
	(&App{}).cosLogout(panel)
	if panel.authed {
		t.Fatal("desktop logout should clear authed (in-app login view)")
	}
}
