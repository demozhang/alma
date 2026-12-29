package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosScopeSwitchAndPillsRender(t *testing.T) {
	oldMain := cosMainSt
	cosMainSt = nil
	defer func() { cosMainSt = oldMain }()
	app := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(300).Height(220).Children(func() {
			app.cosScopeSwitch(c, themeLightForTest())
			app.cosWorkspaceSidebarHeader(c, themeLightForTest())
			app.cosScopePill(c, themeLightForTest(), true)
			app.cosScopePill(c, themeLightForTest(), false)
		})
	}, 320, 240)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"个人", "工作区", "企业工作区"} {
		if !strings.Contains(texts, want) {
			t.Errorf("scope ui missing %q\n%s", want, texts)
		}
	}
	if strings.Count(texts, "工作区") < 3 {
		t.Errorf("expected workspace label in switch/header/pill, got:\n%s", texts)
	}
}

func TestCosScopeIsWorkspace(t *testing.T) {
	app := &App{}
	if cosScopeIsWorkspace(app) {
		t.Fatal("new chat route must be personal")
	}
	app.cv.page = cosRoute
	if !cosScopeIsWorkspace(app) {
		t.Fatal("cos route must be workspace")
	}
	app.cv.page = "/agents"
	if cosScopeIsWorkspace(app) {
		t.Fatal("other route must be personal")
	}
}

func TestCosWorkspaceSidebarHeaderUsesTenantNameNotID(t *testing.T) {
	oldMain := cosMainSt
	cosMainSt = &cosPanel{client: &cosClient{
		role: "owner", tenant: "TEN-39A1D2B883C44122", tenantName: "无人车运营台账",
	}}
	defer func() { cosMainSt = oldMain }()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(300).Height(120).Children(func() {
			(&App{}).cosWorkspaceSidebarHeader(c, themeLightForTest())
		})
	}, 320, 140)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "无人车运营台账") {
		t.Fatalf("workspace header missing tenant name:\n%s", texts)
	}
	if strings.Contains(texts, "TEN-39A1D2B883C44122") {
		t.Fatalf("workspace header leaked tenant id:\n%s", texts)
	}
}

func TestCosScopePersonalAlwaysGoesHome(t *testing.T) {
	app := &App{}
	app.cv.page = cosRoute
	app.cosScopeSwitchTo(true)
	if got := app.cvRoute(); got != "" {
		t.Fatalf("个人 should go to personal home (empty route), got %q", got)
	}
	if app.cv.page != "" {
		t.Fatalf("个人 should clear workspace page route, got %q", app.cv.page)
	}
}

func TestCosScopeWorkspaceStillOpensWorkspace(t *testing.T) {
	app := &App{}
	app.current = "thread-1"
	app.cosScopeSwitchTo(false)
	if got := app.cvRoute(); got != cosRoute {
		t.Fatalf("工作区 should open %q, got %q", cosRoute, got)
	}
}
