package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 2026-12-30 创始人真机：在 Herdr/Alma 侧栏模式下点「承诺 OS」，左菜单消失，
// 只剩 Alma 侧栏和顶部「运营」角色胶囊。承诺 OS 路由下左栏必须始终显示 COS 分区菜单
// （sidebar_gtd.go / sidebar_project.go 早已如此，默认 sidebar() 漏了这一个分支）。
func TestCosWorkspaceSidebarAlwaysListsSections(t *testing.T) {
	old := cosMainSt
	t.Cleanup(func() { cosMainSt = old })
	cosMainSt = &cosPanel{
		authed: true,
		client: &cosClient{tenant: "TEN-X", role: "ops", roleLabel: "运营", userID: "USR-OPS"},
	}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(300).Height(900).Children(func() {
			a.cosSidebarNav(c, themeLightForTest())
		})
	}, 320, 920)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"我的工作", "全部任务", "订单", "总览", "分析", "资料与规则", "通知归档", "AI 助手"} {
		if !strings.Contains(texts, want) {
			t.Errorf("COS 左栏缺分区入口 %q：\n%s", want, texts)
		}
	}
}

// 默认 sidebar() 的选择条件：在承诺 OS 页面上，无论是否处于 Herdr/Alma 侧栏模式，
// 只要侧栏展开就必须显示 COS 分区菜单；折叠/非承诺 OS 页面才走线程列表。
func TestCosSidebarShowsSectionsCondition(t *testing.T) {
	if !cosSidebarShowsSections(true, false) {
		t.Fatal("承诺 OS 页面侧栏展开时必须显示 COS 分区菜单")
	}
	if cosSidebarShowsSections(true, true) {
		t.Fatal("侧栏折叠时不显示")
	}
	if cosSidebarShowsSections(false, false) {
		t.Fatal("非承诺 OS 页面不显示 COS 分区菜单")
	}
}
