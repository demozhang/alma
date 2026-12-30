package app

// 工作台左侧「岗位 Agent」侧栏对齐 Orca Bot 侧栏的守卫测试（2026-12-31）：
// ① 头像用 Lucide 线条图标，不再用 emoji；
// ② 第二行有动态才显示等待/今日完成，没有动态显示岗位职责（purpose），不堆 0；
// ③ 右端数字胶囊只在有待办时出现，0 不显示；
// ④ 「全部岗位」第二行不再重复「全部岗位」，标题右侧不再重复「自动调度」。

import (
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func cosWBSidebarRoles() []cosWorkInboxRole {
	return []cosWorkInboxRole{
		{Key: "运营经理", Label: "运营经理"},
		{Key: "供应经理", Label: "供应经理"},
		{Key: "财务经理", Label: "财务经理"},
		{Key: "销售经理", Label: "销售经理"},
		{Key: "数据运维", Label: "数据运维"},
		{Key: "所有者", Label: "所有者"},
	}
}

func cosWBSidebarRender(t *testing.T, data *cosWorkInboxResp) (string, []string) {
	t.Helper()
	oldMain := cosMainSt
	t.Cleanup(func() { cosMainSt = oldMain })
	panel := &cosPanel{
		client:  &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"},
		prefix:  "wbsb-",
		section: cosSecInbox,
	}
	cosMainSt = panel
	cosWBTestGlobals(t, panel, data)
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(300).Height(900).Children(func() {
			a.cosWorkbenchSidebarHeader(ctx, themeLightForTest())
			a.cosWorkbenchSidebarNav(ctx, themeLightForTest())
		})
	}, 320, 920)
	tt.Frame()
	texts := tt.Texts()
	return strings.Join(texts, "\n"), texts
}

func cosWBHasExactText(texts []string, want string) bool {
	for _, s := range texts {
		if strings.TrimSpace(s) == want {
			return true
		}
	}
	return false
}

func TestCosWorkbenchSidebarOrcaCopyAndBadges(t *testing.T) {
	roles := cosWBSidebarRoles()
	roles[0].Todo, roles[0].Waiting, roles[0].DoneToday = 3, 1, 2 // 运营：两行动态 + 3 个待办
	roles[2].Waiting = 2                                          // 财务：只有等待
	roles[3].DoneToday = 4                                        // 销售：只有今日完成
	// 供应/数据运维/所有者 全 0：应显示岗位职责，不出现“等待 0/今日完成 0/0”胶囊。
	data := &cosWorkInboxResp{
		AsOfLabel: "16:40",
		Counts:    cosWorkInboxCounts{Todo: 3},
		Roles:     roles,
	}
	texts, list := cosWBSidebarRender(t, data)

	for _, want := range []string{
		"岗位 Agent", "6 个岗位", "运营经理", "自动调度", "全部岗位",
		"共 3 件需要你", "等待 1 · 今日完成 2", "等待 2", "今日完成 4",
		"系统 · 派单 / 催办 / 回读",
		"供应 · 采购核对", "数据 · 同步巡检", "总览 · 拍板升级",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("侧栏缺 %q\n%s", want, texts)
		}
	}
	if !cosWBHasExactText(list, "3") {
		t.Errorf("运营经理有待办 3 件，应画数字胶囊 3\n%s", texts)
	}
	if cosWBHasExactText(list, "0") {
		t.Errorf("待办为 0 的岗位/全部岗位不应画数字胶囊 0\n%s", texts)
	}
	for _, bad := range []string{
		"个岗位 · 自动调度", "全部岗位 ·", "等待 0", "今日完成 0",
		"当前没有需要你处理的事",
	} {
		if strings.Contains(texts, bad) {
			t.Errorf("侧栏不应出现旧文案/0 噪音 %q\n%s", bad, texts)
		}
	}
}

func TestCosWorkbenchSidebarZeroCountsShowPurpose(t *testing.T) {
	data := &cosWorkInboxResp{
		AsOfLabel: "16:40",
		Counts:    cosWorkInboxCounts{},
		Roles:     cosWBSidebarRoles(),
	}
	texts, list := cosWBSidebarRender(t, data)
	for _, want := range []string{
		"6 个岗位", "当前没有需要你处理的事",
		"值班 · 订单跟进", "供应 · 采购核对", "财务 · 对账核验",
		"销售 · 客户交付", "数据 · 同步巡检", "总览 · 拍板升级",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("空数侧栏缺 %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{"共 0 件需要你", "等待 0", "今日完成 0", "全部岗位 ·"} {
		if strings.Contains(texts, bad) {
			t.Errorf("空数侧栏不应出现 %q\n%s", bad, texts)
		}
	}
	if cosWBHasExactText(list, "0") {
		t.Errorf("空数侧栏不应出现数字 0 文本节点\n%s", texts)
	}
}

func TestCosWorkbenchSidebarBadgeCapsAt999(t *testing.T) {
	roles := cosWBSidebarRoles()
	roles[0].Todo = 1234
	data := &cosWorkInboxResp{
		AsOfLabel: "16:40",
		Counts:    cosWorkInboxCounts{Todo: 1234},
		Roles:     roles,
	}
	texts, list := cosWBSidebarRender(t, data)
	// 行内说明保留完整数量；胶囊对齐 Orca BotNeedsYouBadge，超过 999 显示 999+。
	if !strings.Contains(texts, "共 1234 件需要你") {
		t.Errorf("全部岗位第二行应保留完整数量 1234\n%s", texts)
	}
	n := 0
	for _, s := range list {
		if strings.TrimSpace(s) == "999+" {
			n++
		}
	}
	if n != 2 {
		t.Errorf("运营经理与全部岗位各应显示 999+ 胶囊，实际 %d 个\n%s", n, texts)
	}
	if cosWBHasExactText(list, "1234") {
		t.Errorf("胶囊不应直接显示四位数 1234\n%s", texts)
	}
}

func TestCosWorkbenchSidebarUsesLucideIconsNotEmoji(t *testing.T) {
	for _, role := range []string{
		"运营经理", "供应经理", "财务经理", "销售经理", "数据运维", "所有者", "未知岗位",
	} {
		if cosWBRoleIcon(role) == nil {
			t.Errorf("岗位 %q 缺少图标", role)
		}
	}
	src, err := os.ReadFile("cos_unified_workbench.go")
	if err != nil {
		t.Fatal(err)
	}
	s := string(src)
	for _, bad := range []string{
		"cosWBRoleAvatar", "👷", "🚚", "💰", "📈", "🛠", "🧭", "⚙", "🤖",
	} {
		if strings.Contains(s, bad) {
			t.Errorf("侧栏相关源码仍含旧 emoji/旧头像函数 %q", bad)
		}
	}
	for _, want := range []string{
		"func cosWBRoleIcon(", "cosWBRoleIcon(r.Key)", "cosWBRoleIcon(role)",
		"cosWBRoleIcon(cosWBRoleKey(wi))", "func cosWBRolePurpose(",
		"cosWBRolePurpose(r.Key)", "luCog", "luUsers",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("侧栏相关源码缺图标接线 %q", want)
		}
	}
}
