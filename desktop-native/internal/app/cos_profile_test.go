package app

import (
	"os"
	"strings"
	"testing"
)

func TestCosRoleProfileFor(t *testing.T) {
	cases := []struct {
		role, label string
		platform    bool
		want        cosRoleProfile
	}{
		{"owner", "", true, cosProfilePlatform},
		{"ops", "运营经理", true, cosProfilePlatform},
		{"owner", "", false, cosProfileOwner},
		{"owner", "财务经理", false, cosProfileOwner}, // 自定义角色名不覆盖 owner
		{"ops", "运营经理", false, cosProfileOps},
		{"ops", "财务经理", false, cosProfileFinance},
		{"ops", "财务", false, cosProfileFinance},
		{"ops", "供应经理", false, cosProfileSupply},
		{"ops", "仓管", false, cosProfileWarehouse},
		{"ops", "仓储主管", false, cosProfileWarehouse},
		{"ops", "销售经理", false, cosProfileSales},
		{"viewer", "", false, cosProfileSales},
		{"viewer", "销售经理", false, cosProfileSales},
		{"guest", "", false, cosProfileSales},
		{"ops", "", false, cosProfileOps},
		{"ops", "数据运维", false, cosProfileOps}, // 未知自定义角色兜底 → 运营岗
		{"", "", false, cosProfileOps},
		{"OPS", " 财务经理 ", false, cosProfileFinance}, // 大小写 / 空白归一
		{" OPS ", " 运营经理 ", false, cosProfileOps},
	}
	for _, tc := range cases {
		if got := cosRoleProfileFor(tc.role, tc.label, tc.platform); got != tc.want {
			t.Errorf("cosRoleProfileFor(%q, %q, %v) = %q, want %q", tc.role, tc.label, tc.platform, got, tc.want)
		}
	}
}

func TestCosRoleProfileOfPanel(t *testing.T) {
	if got := cosRoleProfileOf(nil); got != cosProfileOwner {
		t.Fatalf("nil panel = %q, want owner (旧全量行为)", got)
	}
	if got := cosRoleProfileOf(&cosPanel{}); got != cosProfileOwner {
		t.Fatalf("nil client = %q, want owner", got)
	}
	s := &cosPanel{client: &cosClient{role: "ops", roleLabel: "财务经理"}}
	if got := cosRoleProfileOf(s); got != cosProfileFinance {
		t.Fatalf("panel profile = %q, want finance", got)
	}
	s.client.platform = true
	if got := cosRoleProfileOf(s); got != cosProfilePlatform {
		t.Fatalf("platform panel = %q, want platform", got)
	}
}

func TestCosProfileNavTables(t *testing.T) {
	wantTop := map[cosRoleProfile][]string{
		cosProfileOps:       {cosSecWorkbench, cosSecBrief, cosSecAlerts, cosSecOrders, cosSecBoard},
		cosProfileFinance:   {cosSecWorkbench, cosSecAlerts, cosSecApprovals, cosSecKPI},
		cosProfileSupply:    {cosSecWorkbench, cosSecAlerts, cosSecBoard, cosSecApprovals},
		cosProfileWarehouse: {cosSecWorkbench, cosSecAlerts, cosSecBoard},
		cosProfileSales:     {cosSecWorkbench, cosSecAlerts, cosSecOrders},
	}
	for p, want := range wantTop {
		nav := ProfileNav(p)
		var got []string
		for _, e := range nav {
			if e.Label == "" {
				t.Errorf("%s: empty label for %s", p, e.Sec)
			}
			got = append(got, e.Sec)
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s top = %v, want %v", p, got, want)
		}
		if nav[0].Sec != cosSecWorkbench || nav[0].Label != "我的工作" {
			t.Errorf("%s first entry = %+v, want 我的工作 首项", p, nav[0])
		}
		// More 不与 Top 重复、section 都存在于旧导航全集。
		seen := map[string]bool{}
		for _, sec := range want {
			seen[sec] = true
		}
		for _, e := range ProfileMore(p) {
			if e.Label == "" {
				t.Errorf("%s: empty more label for %s", p, e.Sec)
			}
			if seen[e.Sec] {
				t.Errorf("%s: %s both in Top 与 More", p, e.Sec)
			}
			seen[e.Sec] = true
		}
		// Hides = 全集 − (Top ∪ More)，且与 Top/More 不相交。
		hides := ProfileHides(p)
		hid := map[string]bool{}
		for _, sec := range hides {
			if seen[sec] {
				t.Errorf("%s: %s is both shown and hidden", p, sec)
			}
			hid[sec] = true
		}
		for _, sec := range cosProfileAllSections {
			if seen[sec] == hid[sec] {
				t.Errorf("%s: %s not exactly one of shown/hidden (shown=%v hidden=%v)", p, sec, seen[sec], hid[sec])
			}
		}
		// 导航可见性口径：Top/More 放行、隐藏拒绝、设置始终可达。
		for sec := range seen {
			if !ProfileAllows(p, sec) {
				t.Errorf("%s: ProfileAllows(%s) = false, want true", p, sec)
			}
		}
		for sec := range hid {
			if ProfileAllows(p, sec) {
				t.Errorf("%s: ProfileAllows(%s) = true, want false", p, sec)
			}
		}
		if !ProfileAllows(p, cosSecSettings) {
			t.Errorf("%s: 设置 必须始终可达", p)
		}
	}
}

func TestCosProfileRoleGuards(t *testing.T) {
	has := func(list []string, sec string) bool {
		for _, x := range list {
			if x == sec {
				return true
			}
		}
		return false
	}
	moreSecs := func(p cosRoleProfile) []string {
		var out []string
		for _, e := range ProfileMore(p) {
			out = append(out, e.Sec)
		}
		return out
	}

	// 运营：看不到车辆运营/平台管理/审批/审批分工类入口；工作账本/决策账/专有智能账/学习闭环进「更多」。
	opsHides := ProfileHides(cosProfileOps)
	for _, sec := range []string{cosSecVehicles, cosSecPlan, cosSecReconcile, cosSecBilling, cosSecVehicleOps, cosSecPlatformAdmin, cosSecApprovals, cosSecTodo, cosSecMentions} {
		if !has(opsHides, sec) {
			t.Errorf("ops should hide %s", sec)
		}
	}
	opsMore := moreSecs(cosProfileOps)
	for _, sec := range []string{cosSecWorkLedger, cosSecLedger, cosSecProprietary, cosSecLearning} {
		if !has(opsMore, sec) {
			t.Errorf("ops 更多 missing %s", sec)
		}
	}

	// 财务：审批 与 运营 KPI 在顶层；车辆/工作账本/学习闭环/决策账/专有智能账 不进顶层。
	finTop := ProfileNav(cosProfileFinance)
	if finTop[2].Label != "审批" || finTop[3].Label != "运营 KPI（只读）" {
		t.Errorf("finance top labels = %+v", finTop)
	}
	if !ProfileAllows(cosProfileFinance, cosSecKPI) {
		t.Error("finance should see 运营 KPI")
	}
	for _, sec := range []string{cosSecLedger, cosSecProprietary, cosSecLearning, cosSecVehicles} {
		if ProfileAllows(cosProfileFinance, sec) {
			t.Errorf("finance should not allow %s", sec)
		}
	}

	// 仓管：不出现审批（顶层/更多都没有）。
	if ProfileAllows(cosProfileWarehouse, cosSecApprovals) {
		t.Error("warehouse must not see 审批")
	}

	// 销售：只读三入口，没有「更多」；办理类入口全部隐藏。
	if len(ProfileMore(cosProfileSales)) != 0 {
		t.Errorf("sales more = %+v, want empty", ProfileMore(cosProfileSales))
	}
	salesTop := ProfileNav(cosProfileSales)
	if salesTop[2].Label != "订单查询" {
		t.Errorf("sales orders label = %q, want 订单查询", salesTop[2].Label)
	}
	for _, sec := range []string{cosSecApprovals, cosSecBoard, cosSecWorkLedger, cosSecLearning, cosSecProprietary} {
		if ProfileAllows(cosProfileSales, sec) {
			t.Errorf("sales should not allow %s", sec)
		}
	}

	// owner / platform：不裁剪（全量旧行为）。
	for _, p := range []cosRoleProfile{cosProfileOwner, cosProfilePlatform} {
		if ProfileNav(p) != nil || ProfileMore(p) != nil || ProfileHides(p) != nil {
			t.Errorf("%s must not shrink nav (nav=%v more=%v hides=%v)", p, ProfileNav(p), ProfileMore(p), ProfileHides(p))
		}
		if !ProfileAllows(p, cosSecVehicles) || !ProfileAllows(p, cosSecWorkLedger) {
			t.Errorf("%s should allow every section", p)
		}
	}
}

func TestCosProfileLandingAndChrome(t *testing.T) {
	for _, p := range []cosRoleProfile{cosProfileOwner, cosProfileOps, cosProfileFinance, cosProfileSupply, cosProfileWarehouse, cosProfileSales} {
		if got := ProfileHome(p); got != cosSecWorkbench {
			t.Errorf("ProfileHome(%s) = %q, want %q", p, got, cosSecWorkbench)
		}
		if ProfileCanSwitchTenant(p) {
			t.Errorf("ProfileCanSwitchTenant(%s) = true, want false (/v1/tenants 租户账号只有自己一个租户)", p)
		}
	}
	if got := ProfileHome(cosProfilePlatform); got != cosSecPlatformAdmin {
		t.Errorf("ProfileHome(platform) = %q, want %q", got, cosSecPlatformAdmin)
	}
	if !ProfileCanSwitchTenant(cosProfilePlatform) {
		t.Error("ProfileCanSwitchTenant(platform) = false, want true")
	}
	if !ProfileShowsAlmaChrome(cosProfileOwner) {
		t.Error("ProfileShowsAlmaChrome(owner) = false, want true")
	}
	for _, p := range []cosRoleProfile{cosProfilePlatform, cosProfileOps, cosProfileFinance, cosProfileSupply, cosProfileWarehouse, cosProfileSales} {
		if ProfileShowsAlmaChrome(p) {
			t.Errorf("ProfileShowsAlmaChrome(%s) = true, want false", p)
		}
	}
}

// 钩子守卫：cosMainShell 的工作台分区必须走 cosRoleHomeContent（岗位分流入口），
// 不能再直接调 cosWorkbenchContent（否则岗位首页接不进来）。
func TestCosRoleHomeHookWired(t *testing.T) {
	b, err := os.ReadFile("cos_sections.go")
	if err != nil {
		t.Fatalf("read cos_sections.go: %v", err)
	}
	src := string(b)
	if !strings.Contains(src, "case cosSecWorkbench:\n\t\t\t\t\t\ta.cosRoleHomeContent(c, s, p)") {
		t.Fatal("cosMainShell 的 cosSecWorkbench 分支未走 cosRoleHomeContent")
	}
	if strings.Contains(src, "case cosSecWorkbench:\n\t\t\t\t\t\ta.cosWorkbenchContent(c, s, p)") {
		t.Fatal("cosMainShell 仍直接调 cosWorkbenchContent（岗位分流被绕过）")
	}
	rb, err := os.ReadFile("cos_role_home.go")
	if err != nil {
		t.Fatalf("read cos_role_home.go: %v", err)
	}
	rsrc := string(rb)
	if !strings.Contains(rsrc, "func (a *App) cosRoleHomeContent(") || !strings.Contains(rsrc, "func (a *App) cosMyWorkHomeContent(") {
		t.Fatal("cos_role_home.go 缺 cosRoleHomeContent / cosMyWorkHomeContent")
	}
}
