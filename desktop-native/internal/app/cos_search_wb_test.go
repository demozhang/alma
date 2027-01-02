package app

// 2026-12-31 盛包工作台右栏「待办」本地搜索：
//   - cosWBSearchItems 只匹配接口已返回字段（多词 AND、大小写不敏感），不发请求、不搜掩码值；
//   - cosWBRightLoadedLabel 保留「已加载 / 共」后端计数，不拿过滤数冒充总数；
//   - 渲染时只筛待办事项（需要你选择/进行中/等待中/已关闭），已计划/自动化保持不变；
//   - 搜索词在切岗位/切租户时清空。

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCosWBSearchItemsMatchesLoadedFieldsAndMultiTerm(t *testing.T) {
	items := []cosWorkInboxItem{
		{ID: "delegation:1", Kind: "delegation", Title: "核查 SO-2614 的 R4", Summary: "需跟进",
			OrderNo: "SO-2614", Customer: "二胖家", RuleID: "R4", RoleKey: "运营经理", RoleLabel: "运营经理"},
		{ID: "flow:2", Kind: "flow", Title: "第2件待确认：SO-9999", OrderNo: "SO-9999",
			Customer: "石器时代", RuleID: "R10", RoleKey: "财务经理", RoleLabel: "财务经理"},
	}
	if got := cosWBSearchItems(items, "   "); len(got) != 2 {
		t.Fatalf("空查询应原样返回全部 %d 项", len(got))
	}
	for _, q := range []string{"2614", "二胖家", "r4", "运营经理", "delegation"} {
		got := cosWBSearchItems(items, q)
		if len(got) != 1 || got[0].ID != "delegation:1" {
			t.Errorf("查询 %q 应只命中 delegation:1，得到 %+v", q, got)
		}
	}
	if got := cosWBSearchItems(items, "二胖家 R4"); len(got) != 1 {
		t.Errorf("多词跨字段应 AND 命中 1 项，得到 %d", len(got))
	}
	if got := cosWBSearchItems(items, "二胖家 R10"); len(got) != 0 {
		t.Errorf("多词 AND 不应命中（二胖家在第一条、R10 在第二条），得到 %d", len(got))
	}
	if got := cosWBSearchItems(items, "不存在的词"); len(got) != 0 {
		t.Errorf("不存在的词应 0 命中，得到 %d", len(got))
	}
	if got := cosWBSearchItems(items, "***"); len(got) != 0 {
		t.Errorf("掩码后的值不应被命中，得到 %d", len(got))
	}
}

func TestCosWBRightLoadedLabelKeepsTotals(t *testing.T) {
	cases := []struct {
		name                 string
		total, loaded, match int
		query                string
		want                 string
	}{
		{"搜索且有未加载", 20, 12, 3, "SO", "已加载 12 / 共 20 · 匹配 3"},
		{"搜索且全部已加载", 12, 12, 3, "SO", "已加载 12 项 · 匹配 3 项"},
		{"搜索空格视为无查询且有未加载", 20, 12, 3, "  ", "已加载 12 / 共 20"},
		{"无搜索且全部已加载不占位", 12, 12, 3, "", ""},
	}
	for _, tc := range cases {
		if got := cosWBRightLoadedLabel(tc.total, tc.loaded, tc.match, tc.query); got != tc.want {
			t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}

func TestCosWBTodoSearchFiltersLoadedItemsAndClearRestores(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbsrch-"}
	wi, _ := cosWBTestGlobals(t, panel, cosWBTestData(4))
	wi.todoQuery = "SO-10002"
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"SO-10002", "已加载 4 项 · 匹配 1 项", "只筛选待办", "没有符合搜索条件的等结果事项（只搜了已加载的待办）"} {
		if !strings.Contains(texts, want) {
			t.Errorf("搜索渲染缺少 %q\n%s", want, texts)
		}
	}
	for _, gone := range []string{"SO-10001", "SO-10003", "SO-WAIT-1"} {
		if strings.Contains(texts, gone) {
			t.Errorf("搜索后不应显示未命中项 %q\n%s", gone, texts)
		}
	}
	if err := tt.Click("清空"); err != nil {
		t.Fatalf("click 清空: %v", err)
	}
	tt.Frame()
	if wi.todoQuery != "" {
		t.Fatalf("清空后 todoQuery = %q，want 空", wi.todoQuery)
	}
	texts = strings.Join(tt.Texts(), "\n")
	// 等待中分组默认折叠是既有行为；清空后恢复显示全部进行中项即可，等待中计数由分组头展示。
	for _, want := range []string{"SO-10001", "SO-10002", "SO-10003", "等结果"} {
		if !strings.Contains(texts, want) {
			t.Errorf("清空搜索后应恢复显示 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "已加载 4 项 · 匹配") {
		t.Errorf("清空后不应保留搜索计数\n%s", texts)
	}
}

func TestCosWBTodoSearchEmptyStateKeepsPlannedRows(t *testing.T) {
	data := cosWBTestData(4)
	// 已计划来自未关闭事项的未来提醒/升级时间，不随「待办事项」搜索收窄。
	data.Items = append(data.Items, cosWorkInboxItem{
		ID: "flow:PLAN-77", Kind: "flow", State: "todo", RoleKey: "运营经理",
		Title: "跟进计划：SO-PLAN-77", Subject: "SO-PLAN-77", ObjectID: "SO-PLAN-77",
		Customer: "计划客户", RuleID: "R9", RemindAt: time.Now().Add(2 * time.Hour).Format(time.RFC3339),
	})
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbsrch-empty-"}
	wi, _ := cosWBTestGlobals(t, panel, data)
	wi.todoQuery = "不存在的关键词"
	tt := cosWBRenderTester(t, &App{}, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"没有符合搜索条件的待决定事项（只搜了已加载的待办）",
		"没有符合搜索条件的处理中事项（只搜了已加载的待办）",
		"已计划和自动化不会跟着变",
		"SO-PLAN-77",
		"已加载 5 项 · 匹配 0 项",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("空结果/已计划渲染缺少 %q\n%s", want, texts)
		}
	}
}

func TestCosWBTodoSearchClearedOnRoleSwitch(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbsrch-role-"}
	wi, _ := cosWBTestGlobals(t, panel, cosWBTestData(4))
	wi.todoQuery = "SO-10002"
	cosWBSelectRole(panel, "财务经理")
	if wi.role != "财务经理" {
		t.Fatalf("岗位未切换: %q", wi.role)
	}
	if wi.todoQuery != "" {
		t.Fatalf("切岗位后搜索词应清空，got %q", wi.todoQuery)
	}
}

func TestCosWBTodoSearchClearedOnTenantSwitch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"generated_at":"2026-12-31T12:00:00Z","as_of_label":"20:00",
			"roles":[{"key":"运营经理","label":"运营经理","todo":0,"waiting":0,"done_today":0}],
			"items":[],"done_items":[],"counts":{"todo":0,"waiting":0,"done_today":0},"note":""}`)
	}))
	defer srv.Close()
	oldWI, oldWB := cosWISt, cosWBSt
	t.Cleanup(func() { cosWISt, cosWBSt = oldWI, oldWB })
	wi := &cosWorkInboxState{tenant: "TEN-OLD", role: "运营经理", todoQuery: "上一条租户的搜索词",
		busy: map[string]bool{}, actErr: map[string]string{}, notes: map[string]string{}}
	cosWISt = wi
	panel := &cosPanel{prefix: "wbsrch-tenant-", client: &cosClient{
		base: srv.URL, hc: srv.Client(), tenant: "TEN-NEW", role: "ops", userID: "USR-OPS",
	}}
	(&App{}).cosWIFetch(panel)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if wi.tenant == "TEN-NEW" && !wi.fetching && wi.data != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if wi.tenant != "TEN-NEW" {
		t.Fatalf("租户未切换: tenant=%q fetching=%v err=%q", wi.tenant, wi.fetching, wi.err)
	}
	if wi.todoQuery != "" || wi.role != "" {
		t.Fatalf("切租户后应清空搜索词与岗位: query=%q role=%q", wi.todoQuery, wi.role)
	}
	if wi.data == nil || wi.data.AsOfLabel != "20:00" {
		t.Fatalf("新租户数据未加载: %+v", wi.data)
	}
}
