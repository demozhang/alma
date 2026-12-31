package app

// 2026-12-31 搜索入口：顶栏「搜索」→ 统一 ⌘K 面板；设置中心（盛包旧壳 + 无人车新壳）设置项搜索。

import (
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestCosPaletteOpenResetsState(t *testing.T) {
	old := cosPalSt
	t.Cleanup(func() { cosPalSt = old })
	cosPalSt = &cosPalState{open: false, query: "残留", sel: 3, selQuery: "残留"}
	(&App{}).cosPaletteOpen(nil)
	st := cosPalGet()
	if !st.open || st.query != "" || st.sel != 0 || st.selQuery != "" {
		t.Fatalf("打开搜索面板应清空上次查询并聚焦第一项: %+v", *st)
	}
}

func TestCosTopbarSearchEntryOpensPalette(t *testing.T) {
	b, err := os.ReadFile("cos_sections.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	for _, want := range []string{
		`cosTopGhostButton(c, s.key("topbar-search"), "搜索", false, luSearch, p, func() {`,
		"a.cosPaletteOpen(s)",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("cos_sections.go 顶栏缺少搜索入口片段 %q", want)
		}
	}
	si := strings.Index(src, `s.key("topbar-search")`)
	ri := strings.Index(src[si:], `s.key("refresh")`)
	if si < 0 || ri < 0 {
		t.Errorf("顶栏搜索入口应在刷新按钮之前: search=%d refresh_after=%d", si, ri)
	}
}

func cosSettingsSearchSecs(groups []cosSettingsGroup) map[string]bool {
	out := map[string]bool{}
	for _, g := range groups {
		for _, it := range g.Items {
			out[it.Sec] = true
		}
	}
	return out
}

func TestCosSettingsSearchGroupsMatchFields(t *testing.T) {
	cases := []struct {
		q      string
		has    []string
		hasNot []string
	}{
		{"成员", []string{cosSecMembers}, []string{cosSecRules}},
		{"审计", []string{cosSecSystem}, []string{cosSecMembers}},
		{"模型", []string{cosSecSysExtra, cosSecOpsIntel}, []string{cosSecMembers}},
		{"规则与审批", []string{cosSecRules, cosSecApprovalCenter, cosSecOnboarding}, []string{cosSecMembers}},
		{"2FA", []string{cosSecMy2FA}, []string{cosSecMembers}},
		{"members", []string{cosSecMembers}, nil},
		{"绝对不存在的设置词", nil, []string{cosSecRules, cosSecMembers}},
	}
	for _, tc := range cases {
		got := cosSettingsSearchSecs(cosSettingsSearchGroups("", tc.q))
		for _, sec := range tc.has {
			if !got[sec] {
				t.Errorf("搜索 %q 应命中 %s；got=%v", tc.q, sec, got)
			}
		}
		for _, sec := range tc.hasNot {
			if got[sec] {
				t.Errorf("搜索 %q 不应命中 %s；got=%v", tc.q, sec, got)
			}
		}
	}
	all := 0
	for _, g := range cosSettingsSearchGroups("", "") {
		all += len(g.Items)
	}
	if all != cosSettingsCount() {
		t.Errorf("空查询应保留全部设置项：got=%d want=%d", all, cosSettingsCount())
	}
}

func TestCosSettingsSearchGroupsRespectsAvailability(t *testing.T) {
	const tenant = "TEN-SEARCH-HIDDEN"
	cosAvailMu.Lock()
	old, had := cosAvailByTenant[tenant]
	cosAvailByTenant[tenant] = &cosAvailEntry{hidden: map[string]bool{cosSecRules: true}}
	cosAvailMu.Unlock()
	t.Cleanup(func() {
		cosAvailMu.Lock()
		if had {
			cosAvailByTenant[tenant] = old
		} else {
			delete(cosAvailByTenant, tenant)
		}
		cosAvailMu.Unlock()
	})

	if got := cosSettingsSearchSecs(cosSettingsSearchGroups(tenant, "业务规则")); got[cosSecRules] {
		t.Fatalf("隐藏的「业务规则」不应被搜索命中: %v", got)
	}
	got := cosSettingsSearchSecs(cosSettingsSearchGroups(tenant, "规则与审批"))
	if got[cosSecRules] {
		t.Fatalf("搜组名「规则与审批」也不应带回隐藏的业务规则: %v", got)
	}
	if !got[cosSecApprovalCenter] || !got[cosSecOnboarding] {
		t.Fatalf("搜组名「规则与审批」应命中同组仍可见的审批分工/开通向导: %v", got)
	}
}

func TestCosSettingsSearchRenderAndClickClearsQuery(t *testing.T) {
	panel := &cosPanel{client: &cosClient{role: "owner"}}
	panel.settingsQuery = "2FA"
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Children(func() { (&App{}).cosSettingsContent(c, panel, themeLightForTest()) })
	}, 920, 1400)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"我的 2FA", "找到 1 项（共 18 项）", "清空搜索"} {
		if !strings.Contains(texts, want) {
			t.Errorf("设置搜索渲染缺 %q\n%s", want, texts)
		}
	}
	for _, gone := range []string{"成员与角色", "业务规则"} {
		if strings.Contains(texts, gone) {
			t.Errorf("设置搜索过滤后不应显示 %q\n%s", gone, texts)
		}
	}
	if err := tt.Click("我的 2FA"); err != nil {
		t.Fatalf("click 我的 2FA: %v", err)
	}
	tt.Frame()
	if panel.section != cosSecMy2FA {
		t.Fatalf("点击搜索结果应进入设置项: section=%q want=%q", panel.section, cosSecMy2FA)
	}
	if panel.settingsQuery != "" {
		t.Fatalf("点击设置项后应清空搜索词: %q", panel.settingsQuery)
	}
}

func TestCosSettingsSearchEmptyState(t *testing.T) {
	panel := &cosPanel{client: &cosClient{role: "owner"}}
	panel.settingsQuery = "绝对不存在的设置词"
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Children(func() { (&App{}).cosSettingsContent(c, panel, themeLightForTest()) })
	}, 920, 1400)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"找到 0 项（共 18 项）", "没有匹配的设置项"} {
		if !strings.Contains(texts, want) {
			t.Errorf("设置搜索空态缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "成员与角色") {
		t.Errorf("无匹配时不应显示设置项\n%s", texts)
	}
}

func TestCosUVDSettingsSearchFiltersCards(t *testing.T) {
	const tenant = "TEN-UVD-SEARCH-CARDS"
	cosUVDSettingsTestCleanupAvail(t, tenant)
	panel := &cosPanel{
		client: &cosClient{tenant: tenant, tenantName: "无人车运营台账", role: "owner", userID: "USR-UVD-SEARCH", hc: &http.Client{Timeout: 2 * time.Second}},
		prefix: "uvd-search-",
	}
	panel.settingsQuery = "成员"
	tt, texts := cosRenderUVDSettingsPage(t, panel, 1120, 2000)
	for _, want := range []string{"成员与角色", "找到 1 项（共 18 项）", "清空搜索"} {
		if !strings.Contains(texts, want) {
			t.Errorf("无人车设置搜索缺 %q\n%s", want, texts)
		}
	}
	for _, gone := range []string{"业务规则", "我的 2FA"} {
		if strings.Contains(texts, gone) {
			t.Errorf("无人车设置搜索不应显示 %q\n%s", gone, texts)
		}
	}
	if err := tt.Click("我的 2FA"); err == nil {
		// 过滤后该项不在页面上；只是防止搜索失效导致误点成功（不影响后续断言）。
		t.Errorf("过滤后不应还能点到「我的 2FA」")
	}
	if err := tt.Click("成员与角色"); err != nil {
		t.Fatalf("click 成员与角色: %v", err)
	}
	tt.Frame()
	if panel.section != cosSecMembers || panel.settingsQuery != "" {
		t.Fatalf("点击卡片应进成员与角色并清空搜索: section=%q query=%q", panel.section, panel.settingsQuery)
	}
}
