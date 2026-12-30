package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosWorkInboxClient(t *testing.T) {
	var gotURI string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotURI = r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"generated_at":"2026-12-30T08:40:00Z","as_of_label":"16:40",
			"roles":[{"key":"运营经理","label":"运营经理","todo":2,"waiting":1,"done_today":5}],
			"items":[{"id":"card:CC-1","kind":"card","state":"todo","role_key":"运营经理","role_label":"运营经理",
				"title":"10720 申请改期到 12-31","subject":"SO-10720","object_id":"10720","action_kind":"card_decide",
				"actions":["approve","reject"],"ref_id":"CC-1","rule_id":"R10","waited_minutes":42},
				{"id":"flow:SWF-1","kind":"flow","state":"waiting","role_key":"运营经理","title":"等待源端发齐回读",
				"actions":[],"ref_id":"SWF-1","rule_id":"R10"}],
			"counts":{"todo":2,"waiting":1,"done_today":5},"note":"只读聚合"}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	c.tenant = "TEN-WI"
	out, err := c.cosWorkInbox()
	if err != nil {
		t.Fatalf("cosWorkInbox err = %v", err)
	}
	if gotURI != "/v1/tenants/TEN-WI/work-inbox?limit=300" {
		t.Fatalf("uri = %q", gotURI)
	}
	if out.AsOfLabel != "16:40" || out.Counts.Todo != 2 || out.Counts.Waiting != 1 || len(out.Roles) != 1 {
		t.Fatalf("resp = %+v", out)
	}
	if len(out.Items) != 2 || out.Items[0].Kind != "card" || len(out.Items[0].Actions) != 2 ||
		out.Items[0].Actions[0] != "approve" || out.Items[0].WaitedMinutes != 42 {
		t.Fatalf("items = %+v", out.Items)
	}
	c2 := &cosClient{}
	if _, err := c2.cosWorkInbox(); err == nil {
		t.Fatal("未登录应报错")
	}
	srv403 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"detail":"no"}`, http.StatusForbidden)
	}))
	defer srv403.Close()
	c3 := &cosClient{base: srv403.URL, hc: srv403.Client()}
	c3.tenant = "TEN-WI"
	if _, err := c3.cosWorkInbox(); err == nil || !strings.Contains(err.Error(), "岗位收件箱") {
		t.Fatalf("403 err = %v", err)
	}
}

func cosWorkInboxTestData() *cosWorkInboxResp {
	return &cosWorkInboxResp{
		AsOfLabel: "16:40",
		Counts:    cosWorkInboxCounts{Todo: 3, Waiting: 1, DoneToday: 3},
		Roles: []cosWorkInboxRole{
			{Key: "运营经理", Label: "运营经理", Todo: 2, Waiting: 1, DoneToday: 2},
			{Key: "财务经理", Label: "财务经理", Todo: 1, Waiting: 0, DoneToday: 1},
			{Key: "数据运维", Label: "数据运维", Todo: 0, Waiting: 0, DoneToday: 0},
		},
		Items: []cosWorkInboxItem{
			{ID: "card:CC-1", Kind: "card", State: "todo", RoleKey: "运营经理", Title: "10720 申请改期到 12-31",
				Subject: "SO-10720", ObjectID: "10720", Customer: "石器时代", RuleID: "R10",
				Actions: []string{"approve", "reject"}, RefID: "CC-1", WaitedMinutes: 42},
			{ID: "flow:SWF-1", Kind: "flow", State: "todo", RoleKey: "运营经理",
				Title: "运营确认剩余发货/拆批计划：SO-10720", Subject: "SO-10720", ObjectID: "10720",
				RuleID: "R10", Actions: []string{"advance"}, RefID: "SWF-1", WaitedMinutes: 3},
			{ID: "card:CC-2", Kind: "card", State: "todo", RoleKey: "财务经理", Title: "9785 补应收",
				Subject: "SO-9785", ObjectID: "9785", RuleID: "R2", Actions: []string{"approve", "reject"},
				RefID: "CC-2", WaitedMinutes: 10},
			{ID: "flow:SWF-2", Kind: "flow", State: "waiting", RoleKey: "运营经理",
				Title: "等待源端发齐回读：SO-WAIT-1", Subject: "SO-WAIT-1", ObjectID: "SO-WAIT-1",
				RuleID: "R10", WaitedMinutes: 130},
		},
		Note: "只读聚合",
	}
}

func cosWorkInboxRender(t *testing.T, panel *cosPanel, st *cosWorkInboxState) string {
	t.Helper()
	old := cosWISt
	cosWISt = st
	t.Cleanup(func() { cosWISt = old })
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1500).Height(1000).Children(func() {
			a.cosWorkInboxContent(c, panel, themeLightForTest())
		})
	}, 1520, 1020)
	tt.Frame()
	return strings.Join(tt.Texts(), "\n")
}

func TestCosWorkInboxRenderOpsAndActions(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wit-"}
	st := &cosWorkInboxState{tenant: "TEN-WI", data: cosWorkInboxTestData(),
		busy: map[string]bool{}, actErr: map[string]string{}}
	texts := cosWorkInboxRender(t, panel, st)
	for _, want := range []string{
		"岗位收件箱", "截至 16:40 · 需要你处理 3 · 等待中 1 · 今日完成 3",
		"岗位频道", "全部岗位  · 待办 3 / 等待 1", "运营经理  · 待办 2 / 等待 1", "财务经理  · 待办 1 / 等待 0",
		"需要你处理（3）", "等待中（1）",
		"10720 申请改期到 12-31", "运营确认剩余发货/拆批计划：SO-10720", "9785 补应收",
		"待确认卡 · 客户 石器时代 · R10 · 负责 运营经理 · 已等 42 分钟 · 对象 SO-10720",
		"批准", "驳回", "标记本步完成", "看订单", "去流程看板",
		"等待源端发齐回读：SO-WAIT-1", "已等 2 小时",
		"需要你处理  3", "等待中      1", "今日完成    3", "今日完成 · 按岗位",
		"R5 数据质量不进本收件箱", "不自动批准、不改源端，闭单只认源端回读",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("岗位收件箱缺 %q\n%s", want, texts)
		}
	}
}

// 「做不了的事」不能只放一句说明：流程项要能一键到真落点（流程看板按规则过滤），
// 并且跳过去真的带上这条规则的过滤条件（不是假按钮）。
func TestCosWorkInboxFlowBoardLink(t *testing.T) {
	oldBoard, oldWI := cosboardSt, cosWISt
	t.Cleanup(func() { cosboardSt, cosWISt = oldBoard, oldWI })
	cosWISt = &cosWorkInboxState{tenant: "TEN-WI", data: cosWorkInboxTestData(),
		busy: map[string]bool{}, actErr: map[string]string{}}
	// fetching=true 阻断进入看板后的自动重拉：本测试只验跳转与规则过滤。
	cosboardSt = &cosboardState{fetching: true}
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wit-", section: cosSecWorkbench}
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(1500).Height(1000).Children(func() {
			a.cosWorkInboxContent(ctx, panel, themeLightForTest())
		})
	}, 1520, 1020)
	tt.Frame()
	if err := tt.Click("去流程看板"); err != nil {
		t.Fatalf("点「去流程看板」失败: %v", err)
	}
	if got := cosboardGetState().rule; got != "R10" {
		t.Fatalf("流程看板规则过滤 = %q，want R10（流程项必须带规则跳转）", got)
	}
	if panel.section != cosSecBoard {
		t.Fatalf("section = %q，want %q", panel.section, cosSecBoard)
	}
}

func TestCosWorkInboxRoleFilterEmptyAndViewer(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wit-"}
	st := &cosWorkInboxState{tenant: "TEN-WI", data: cosWorkInboxTestData(), role: "财务经理",
		busy: map[string]bool{}, actErr: map[string]string{}}
	texts := cosWorkInboxRender(t, panel, st)
	if !strings.Contains(texts, "9785 补应收") || strings.Contains(texts, "10720 申请改期到 12-31") {
		t.Errorf("岗位过滤没生效\n%s", texts)
	}
	if !strings.Contains(texts, "需要你处理（1）") {
		t.Errorf("过滤后计数应=1\n%s", texts)
	}
	// 空岗位：给出人话空态
	st.role = "数据运维"
	empty := cosWorkInboxRender(t, panel, st)
	if !strings.Contains(empty, "这个岗位现在没有需要你处理的事 ✓") || !strings.Contains(empty, "没有等待中的 ✓") {
		t.Errorf("空态缺\n%s", empty)
	}
	// viewer 只读：不出现批准/驳回/推进按钮，只提示等待
	cv := &cosClient{tenant: "TEN-WI", role: "viewer", roleLabel: "销售经理", userID: "USR-V"}
	stv := &cosWorkInboxState{tenant: "TEN-WI", data: cosWorkInboxTestData(),
		busy: map[string]bool{}, actErr: map[string]string{}}
	tv := cosWorkInboxRender(t, &cosPanel{client: cv, prefix: "wit-"}, stv)
	if !strings.Contains(tv, "只读账号：等待审批人/负责人处理") {
		t.Errorf("viewer 应提示只读\n%s", tv)
	}
	for _, bad := range []string{"标记本步完成"} {
		if strings.Contains(tv, bad) {
			t.Errorf("viewer 不应出现动作 %q\n%s", bad, tv)
		}
	}
}

func TestCosWorkInboxActionLabels(t *testing.T) {
	for act, want := range map[string]string{"approve": "批准", "reject": "驳回", "advance": "标记本步完成", "nudge": "催一下"} {
		if got := cosWIActionLabel(act); got != want {
			t.Errorf("cosWIActionLabel(%q) = %q, want %q", act, got, want)
		}
	}
	if got := cosWIWaitedText(130); got != "已等 2 小时" {
		t.Errorf("waited = %q", got)
	}
	if got := cosWIWaitedText(42); got != "已等 42 分钟" {
		t.Errorf("waited = %q", got)
	}
}
