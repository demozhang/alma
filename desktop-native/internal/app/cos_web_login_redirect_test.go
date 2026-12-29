package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosPageWebDoesNotRenderInAppLogin(t *testing.T) {
	oldMain := cosMainSt
	oldMode, oldHook := cosWebModeOverride, cosWebGoLoginHook
	t.Cleanup(func() {
		cosMainSt = oldMain
		cosWebModeOverride, cosWebGoLoginHook = oldMode, oldHook
	})
	cosWebModeOverride = true
	cosWebGoLoginHook = func() {}

	for _, tc := range []struct {
		name    string
		loading bool
		want    string
	}{
		{"checking", true, "正在检查登录状态…"},
		{"redirecting", false, "正在前往登录页…"},
	} {
		cosMainSt = &cosPanel{client: &cosClient{}, authed: false, loading: tc.loading, prefix: "cosm-"}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(600).Height(400).Children(func() {
				(&App{}).cosPage(c, themeLightForTest())
			})
		}, 620, 420)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		if !strings.Contains(texts, tc.want) {
			t.Fatalf("%s: want %q, got:\n%s", tc.name, tc.want, texts)
		}
		if strings.Contains(texts, "登录承诺 OS") {
			t.Fatalf("%s: web shell must not render in-app login form:\n%s", tc.name, texts)
		}
	}
}

func TestCosPageDesktopKeepsInAppLogin(t *testing.T) {
	oldMain := cosMainSt
	oldMode := cosWebModeOverride
	t.Cleanup(func() {
		cosMainSt = oldMain
		cosWebModeOverride = oldMode
	})
	cosWebModeOverride = false
	cosMainSt = &cosPanel{client: &cosClient{}, authed: false, loading: false, prefix: "cosm-"}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(600).Height(400).Children(func() {
			(&App{}).cosPage(c, themeLightForTest())
		})
	}, 620, 420)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "登录承诺 OS") {
		t.Fatalf("desktop should keep in-app login form, got:\n%s", texts)
	}
}
