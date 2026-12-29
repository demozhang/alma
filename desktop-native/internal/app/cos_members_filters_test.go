package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosMemberMatches(t *testing.T) {
	u := cosMember{
		ID: "USR-1", Email: "owner@x.com", DisplayName: "张雷", Name: "张雷",
		Role: "owner", Status: "active",
	}
	roles := map[string]cosConsoleRole{}
	cases := []struct {
		q, roleF, statusF string
		want              bool
	}{
		{"", "", "", true},
		{"张雷", "", "", true},
		{"owner@x", "", "", true},
		{"owner", "owner", "", true}, // 关键词撞角色名 + 角色 chip
		{"李四", "", "", false},
		{"张雷", "ops", "", false}, // 角色不匹配
		{"张雷", "owner", "active", true},
		{"张雷", "owner", "disabled", false},
		{"", "", "active", true},
		{"", "", "disabled", false},
	}
	for _, c := range cases {
		if got := cosMemberMatches(u, roles, c.q, c.roleF, c.statusF); got != c.want {
			t.Errorf("cosMemberMatches(%q,%q,%q) = %v, want %v", c.q, c.roleF, c.statusF, got, c.want)
		}
	}
	// 停用成员 + 未知状态
	u2 := cosMember{ID: "USR-2", Email: "v@x.com", DisplayName: "访客", Role: "guest", Status: "disabled"}
	if !cosMemberMatches(u2, roles, "", "", "disabled") || cosMemberMatches(u2, roles, "", "", "active") {
		t.Errorf("disabled status match wrong")
	}
	// 多词 AND
	if !cosMemberMatches(u, roles, "张雷 owner", "", "") || cosMemberMatches(u, roles, "张雷 ops", "", "") {
		t.Errorf("multi-word search wrong")
	}
}

// TestCosMembersFilterRender 成员页筛选行渲染守卫：搜索 + 角色 chips + 状态 chips + 清空 + 本地过滤标注；
// 主文案无英文残留；筛选后计数与行过滤生效。
func TestCosMembersFilterRender(t *testing.T) {
	old := cosmembersSt
	st := &cosmembersState{
		tenant: "TEN-X",
		data: &cosMembersData{
			Users: &cosMembersResp{Users: []cosMember{
				{ID: "USR-1", Email: "owner@x.com", DisplayName: "张雷", Role: "owner", Status: "active"},
				{ID: "USR-2", Email: "ops@x.com", DisplayName: "运营甲", Role: "ops", Status: "active"},
			}},
			Console: &cosConsoleRolesResp{Roles: []cosConsoleRole{}},
		},
		search: "张雷",
		ws:     &cosmembersWriteState{tab: "members"},
	}
	cosmembersSt = st
	t.Cleanup(func() { cosmembersSt = old })
	cosListTextPrev = map[*string]string{}
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}, prefix: "cosm-"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(1800).Children(func() {
			a.cosmembersContent(c, panel, themeLightForTest())
		})
	}, 1220, 1820)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "members filters", texts, []string{
		"搜索", "全部角色", "所有者", "运营", "只读", "外部访客", "全部状态", "启用", "停用", "清空筛选",
		"后端成员接口没有筛选参数——仅当前页本地过滤。",
		"成员清单 · 2 人（筛选后 1）",
	})
	cosBatch2NoLeak(t, "members filters", texts, []string{
		"roleF", "statusF", "USR-2", "ops@x.com", "{", "}",
	})
	if !strings.Contains(texts, "张雷") || strings.Contains(texts, "运营甲") {
		t.Fatalf("member search filter broken:\n%s", texts)
	}
}
