package app

// COS「全部任务」任务中心（原型 v1）守卫：
//   - 纯函数：角色可见规则 / 「我的」账号兜底 / 状态/规则/搜索过滤 / 参数 chips 不编 /
//     状态映射 / 会话/开始/团队派生 / 折叠证据；
//   - 渲染：顶部筛选、左列表、点行右侧详情、证据默认折叠、团队三 tab、开始团队会话
//     仅记本页、只读角色无写按钮；
//   - 深链：cosboardOpenRule 规则过滤仍进入 cosSecBoard 并带到任务中心；
//   - 数据：/workflows 查询参数（q/status/rule_id/mine/tab_counts）、加载更多 offset、租户守卫。

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func cosTasksTestState(tenant, uid, role string, platform bool, insts []cosBoardInstance, total int) *cosTasksCenterState {
	if total <= 0 {
		total = len(insts)
	}
	st := &cosTasksCenterState{
		tenant:        tenant,
		identity:      tenant + "|" + uid + "|" + role,
		data:          &cosBoardResp{Instances: insts, Total: total, Limit: 50, Counts: map[string]int{}},
		loaded:        len(insts),
		nextOff:       len(insts),
		tasksFoldOpen: map[string]bool{},
		evidenceOpen:  map[string]bool{},
		sessionLog:    map[string][]cosTasksSessionEntry{},
		adv:           map[string]*cosboardAdv{},
		mention:       map[string]*cosboardMention{},
		seenRules:     map[string]bool{},
		teamTab:       "session",
	}
	for i := range insts {
		if r := strings.TrimSpace(insts[i].RuleID); r != "" {
			st.seenRules[r] = true
		}
	}
	st.fetchedSig = cosTasksSig(st)
	return st
}

func cosTasksTestInstances() []cosBoardInstance {
	return []cosBoardInstance{
		{
			ID: "W-101", RuleID: "R10", WorkflowName: "R10 部分发货未发齐闭环", Status: "in_progress",
			CanAdvance: true, AdvanceLabel: "确认剩余发出时间",
			CurrentStep: "confirm_rest", CurrentStepName: "待确认剩余发货",
			CreatedAt: "2026-12-29T08:00:00Z", UpdatedAt: "2026-12-30T01:00:00Z",
			OwnerAccount: &cosBoardOwnerAcct{ID: "USR-OPS", DisplayName: "盛包运营", Email: "ops@cos.local"},
			Order: &cosBoardOrderBrief{
				OrderNo: "SO-101", Customer: "客户甲", Goods: "餐盒",
				BusinessDate: "2026-12-28", FulfillmentStatus: "SHIPPED",
			},
			BreakInfo: &cosBoardBreak{Rule: "R10", Reason: "计划 4 件，已拣 4 件，已发 3 件（2 个发货批次），尚差 1 件"},
			Steps: []cosBoardStep{
				{Key: "s1", Name: "巡检命中", Owner: "履约值班 Agent"},
				{Key: "confirm_rest", Name: "确认剩余发货", Owner: "运营履约"},
				{Key: "wait_readback", Name: "等源端回读", Owner: "系统"},
			},
			History: []cosBoardHistoryItem{{At: "2026-12-30T00:30:00Z", Actor: "履约值班 Agent", Action: "催办", Note: "已拟草稿"}},
		},
		{
			ID: "W-102", RuleID: "R4", WorkflowName: "R4 发货后长期未签收跟进", Status: "in_progress",
			CanAdvance: false, CurrentStep: "wait_readback", CurrentStepName: "等签收回读",
			CreatedAt: "2026-12-25T08:00:00Z", UpdatedAt: "2026-12-29T08:00:00Z",
			OwnerAccount: &cosBoardOwnerAcct{ID: "USR-OTHER", DisplayName: "司机小王"},
			Order: &cosBoardOrderBrief{
				OrderNo: "SO-102", Customer: "客户乙", Goods: "箱子",
				BusinessDate: "2026-12-23", FulfillmentStatus: "SHIPPED",
			},
			Steps: []cosBoardStep{{Key: "wait_readback", Name: "等签收回读", Owner: "系统"}},
		},
		{
			ID: "W-103", RuleID: "R5", WorkflowName: "R5 缺客户名补录流程", Status: "closed",
			CloseReason: "readback_signed", CloseReasonLabel: "源端回读关单",
			ClosedAt: "2026-12-29T09:00:00Z", CreatedAt: "2026-12-28T08:00:00Z", UpdatedAt: "2026-12-29T09:00:00Z",
			OwnerAccount: &cosBoardOwnerAcct{ID: "USR-OPS", DisplayName: "盛包运营", Email: "ops@cos.local"},
			Order: &cosBoardOrderBrief{
				OrderNo: "SO-103", Customer: "", Goods: "面单",
				BusinessDate: "2026-12-27", FulfillmentStatus: "SIGNED",
			},
			History: []cosBoardHistoryItem{{At: "2026-12-29T09:00:00Z", Actor: "系统", Action: "回读闭单", Note: "客户名已补齐"}},
		},
		{
			ID: "W-104", RuleID: "R2", WorkflowName: "R2 应收回款核对", Status: "in_progress",
			CanAdvance: true, AdvanceLabel: "确认应收", CurrentStep: "confirm", CurrentStepName: "核对签收单",
			OwnerAccount: &cosBoardOwnerAcct{ID: "USR-FIN", DisplayName: "财务小李"},
			Order: &cosBoardOrderBrief{
				OrderNo: "SO-104", Customer: "客户丁", Goods: "餐盒",
				BusinessDate: "2026-12-26", FulfillmentStatus: "SIGNED",
			},
			Steps: []cosBoardStep{{Key: "confirm", Name: "核对签收单", Owner: "财务经理"}},
		},
		{
			ID: "W-105", RuleID: "R11", WorkflowName: "R11 签收异常跟进", Status: "superseded",
			CloseReasonLabel: "已人工关闭", ClosedAt: "2026-12-28T09:00:00Z",
			CreatedAt: "2026-12-26T08:00:00Z", UpdatedAt: "2026-12-28T09:00:00Z",
			OwnerAccount: &cosBoardOwnerAcct{ID: "USR-OTHER", DisplayName: "司机小王"},
			Order: &cosBoardOrderBrief{
				OrderNo: "SO-105", Customer: "客户戊", Goods: "餐盒",
				BusinessDate: "2026-12-25", FulfillmentStatus: "SIGNED",
			},
		},
	}
}

func cosTasksFindBySubject(list []cosBoardInstance, subject string) bool {
	for i := range list {
		if cosTasksSubject(list[i]) == subject {
			return true
		}
	}
	return false
}

func TestCosTasksFilteredRoleMineStatusRuleQuery(t *testing.T) {
	insts := cosTasksTestInstances()
	st := cosTasksTestState("TEN-X", "USR-OPS", "ops", false, insts, 0)

	// 运营经理角色：R2（财务）被角色可见规则挡掉，其余可见。
	got := cosTasksFiltered(insts, st, "ops", "运营经理", false, "USR-OPS", "ops@cos.local")
	if len(got) != 4 || !cosTasksFindBySubject(got, "SO-101") || !cosTasksFindBySubject(got, "SO-102") ||
		!cosTasksFindBySubject(got, "SO-103") || !cosTasksFindBySubject(got, "SO-105") {
		t.Fatalf("ops filtered = %+v，期望 4 条且不含 R2", got)
	}
	if cosTasksFindBySubject(got, "SO-104") {
		t.Fatalf("运营经理不应看到财务规则 R2 的 SO-104")
	}
	// owner：全量。
	ownerGot := cosTasksFiltered(insts, st, "owner", "", false, "", "")
	if len(ownerGot) != 5 {
		t.Fatalf("owner filtered = %d，期望 5", len(ownerGot))
	}
	// 财务经理：只看 R2/R12/R15。
	finGot := cosTasksFiltered(insts, st, "ops", "财务经理", false, "USR-FIN", "")
	if len(finGot) != 1 || cosTasksSubject(finGot[0]) != "SO-104" {
		t.Fatalf("财务经理 filtered = %+v，期望仅 SO-104", finGot)
	}
	// 销售经理：R5 可见，R10/R4/R11 隐藏。
	salesGot := cosTasksFiltered(insts, st, "viewer", "销售经理", false, "USR-VIEW", "")
	if len(salesGot) != 1 || cosTasksSubject(salesGot[0]) != "SO-103" {
		t.Fatalf("销售经理 filtered = %+v，期望仅 R5 的 SO-103", salesGot)
	}

	// 「我的」本地兜底：owner_account.id / email 匹配当前账号；不猜文字 owner。
	st.mine = true
	mine := cosTasksFiltered(insts, st, "ops", "运营经理", false, "USR-OPS", "ops@cos.local")
	if len(mine) != 2 || !cosTasksFindBySubject(mine, "SO-101") || !cosTasksFindBySubject(mine, "SO-103") {
		t.Fatalf("我的 filtered = %+v，期望 SO-101/SO-103", mine)
	}
	// email 兜底（owner_account.id 不同，email 相同）。
	mineByEmail := cosTasksFiltered(insts, st, "ops", "运营经理", false, "OTHER-ID", "ops@cos.local")
	if len(mineByEmail) != 2 {
		t.Fatalf("我的 email 兜底 = %+v，期望 2 条", mineByEmail)
	}
	st.mine = false

	// 规则过滤。
	st.rule = "R10"
	byRule := cosTasksFiltered(insts, st, "ops", "运营经理", false, "USR-OPS", "")
	if len(byRule) != 1 || cosTasksSubject(byRule[0]) != "SO-101" {
		t.Fatalf("规则 R10 filtered = %+v", byRule)
	}
	st.rule = ""
	// 状态过滤：已关闭只 matching closed；已替代只 superseded；未知状态不冒充。
	st.status = "closed"
	if r := cosTasksFiltered(insts, st, "ops", "运营经理", false, "USR-OPS", ""); len(r) != 1 || cosTasksSubject(r[0]) != "SO-103" {
		t.Fatalf("已关闭 filtered = %+v", r)
	}
	st.status = "superseded"
	if r := cosTasksFiltered(insts, st, "ops", "运营经理", false, "USR-OPS", ""); len(r) != 1 || cosTasksSubject(r[0]) != "SO-105" {
		t.Fatalf("已替代 filtered = %+v", r)
	}
	st.status = "weird"
	if r := cosTasksFiltered(insts, st, "ops", "运营经理", false, "USR-OPS", ""); len(r) != 0 {
		t.Fatalf("未知状态不应匹配任何实例：%+v", r)
	}
	st.status = ""
	// 搜索：单号 / 客户 / 流程名 / 负责人 / 内部对象号。
	for q, want := range map[string]string{
		"SO-103": "SO-103", "客户乙": "SO-102", "等签收回读": "SO-102",
		"R11 签收异常": "SO-105", "W-101-ROW": "",
	} {
		st.q = q
		r := cosTasksFiltered(insts, st, "ops", "运营经理", false, "USR-OPS", "")
		if want == "" {
			if len(r) != 0 {
				t.Fatalf("搜索 %q 不应命中：%+v", q, r)
			}
			continue
		}
		if len(r) != 1 || cosTasksSubject(r[0]) != want {
			t.Fatalf("搜索 %q → %+v，期望 %s", q, r, want)
		}
	}
	// 负责人搜索可命中多条（司机小王 → SO-102/SO-105）。
	st.q = "司机小王"
	if r := cosTasksFiltered(insts, st, "ops", "运营经理", false, "USR-OPS", ""); len(r) != 2 {
		t.Fatalf("搜索 司机小王 → %d 条，期望 2", len(r))
	}
	st.q = ""
	// 状态映射口径。
	cases := []struct {
		in   cosBoardInstance
		want string
	}{
		{cosBoardInstance{Status: "in_progress", CanAdvance: true}, "待你处理"},
		{cosBoardInstance{Status: "in_progress"}, "Agent 跟进中"},
		{cosBoardInstance{Status: "closed", CloseReasonLabel: "源端回读关单"}, "已回读闭单"},
		{cosBoardInstance{Status: "closed", CloseReasonLabel: "人工取消"}, "已关闭"},
		{cosBoardInstance{Status: "superseded"}, "已替代"},
	}
	for _, tc := range cases {
		if got := cosTasksStatusLabel(tc.in); got != tc.want {
			t.Errorf("状态映射 %+v = %q，want %q", tc.in, got, tc.want)
		}
	}
}

func TestCosTasksRuleChipsByRole(t *testing.T) {
	insts := cosTasksTestInstances()
	st := cosTasksTestState("TEN-X", "USR-OPS", "ops", false, insts, 0)
	join := func(rs []string) string { return "," + strings.Join(rs, ",") + "," }
	owner := join(cosTasksRuleChips(st, "owner", "", false))
	for _, want := range []string{"R2", "R3", "R4", "R5", "R10", "R11"} {
		if !strings.Contains(owner, ","+want+",") {
			t.Errorf("owner 规则 chips 缺 %s：%v", want, owner)
		}
	}
	if strings.Contains(owner, "审批") {
		t.Errorf("规则 chips 不应伪造「审批」（审批不在 /workflows）：%v", owner)
	}
	ops := join(cosTasksRuleChips(st, "ops", "运营经理", false))
	if !strings.Contains(ops, ",R10,") || strings.Contains(ops, ",R2,") {
		t.Errorf("运营经理规则 chips 应含 R10 不含 R2：%v", ops)
	}
	fin := join(cosTasksRuleChips(st, "ops", "财务经理", false))
	if !strings.Contains(fin, ",R2,") || strings.Contains(fin, ",R4,") {
		t.Errorf("财务经理规则 chips 应含 R2 不含 R4：%v", fin)
	}
	sales := join(cosTasksRuleChips(st, "viewer", "销售经理", false))
	if !strings.Contains(sales, ",R5,") || strings.Contains(sales, ",R10,") {
		t.Errorf("销售经理规则 chips 应含 R5 不含 R10：%v", sales)
	}
}

func TestCosTasksChipsDoNotFabricate(t *testing.T) {
	now := time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC)
	insts := cosTasksTestInstances()
	chips := cosTasksChipsOf(insts[0], now)
	text := make([]string, 0, len(chips))
	for _, c := range chips {
		text = append(text, c.Label+" "+c.Value)
	}
	joined := strings.Join(text, " | ")
	for _, want := range []string{"计划 4 件", "已拣 4 件", "已发 3 件", "尚差 1 件", "发货批次 2 个", "业务日 2026-12-28", "账龄 2 天", "记录 1 条"} {
		if !strings.Contains(joined, want) {
			t.Errorf("R10 关键参数缺 %q：%s", want, joined)
		}
	}
	// 没有 break/reason/order/history 的实例：不编任何数字/chips。
	if got := cosTasksChipsOf(cosBoardInstance{ID: "W-X", RuleID: "R10", CreatedAt: "not-a-time"}, now); len(got) != 0 {
		t.Fatalf("空实例不应出 chips（取不到不出）：%+v", got)
	}
	// R5 缺客户名来自真实空客户字段；有客户名就不出「缺失」。
	r5 := cosBoardInstance{RuleID: "R5", Order: &cosBoardOrderBrief{Customer: ""}}
	foundMissing := false
	for _, c := range cosTasksChipsOf(r5, now) {
		if c.Label == "客户名" && c.Value == "缺失" {
			foundMissing = true
		}
	}
	if !foundMissing {
		t.Fatalf("R5 空客户名应出「客户名 缺失」")
	}
	r5.Order.Customer = "客户甲"
	for _, c := range cosTasksChipsOf(r5, now) {
		if c.Label == "客户名" && c.Value == "缺失" {
			t.Fatalf("R5 有客户名不应再出「缺失」")
		}
	}
}

func TestCosTasksDerivedTeamSessionHandbookEvidence(t *testing.T) {
	insts := cosTasksTestInstances()
	in := insts[0]

	// 会话：真实 History + 状态派生；不伪造巡检命中。
	sess := cosTasksSessionOf(in)
	if len(sess) != 1 {
		t.Fatalf("R10 会话 = %+v，期望 History 1 条", sess)
	}
	if sess[0].Who != "履约值班 Agent" || !strings.Contains(sess[0].Text, "催办") || !strings.Contains(sess[0].Text, "已拟草稿") {
		t.Errorf("会话 History 映射不对：%+v", sess[0])
	}
	waiting := cosTasksSessionOf(insts[1])
	if len(waiting) != 1 || waiting[0].Tone != "wait" || !strings.Contains(waiting[0].Text, "等「等签收回读」回读") {
		t.Errorf("等待派生不对：%+v", waiting)
	}
	closed := cosTasksSessionOf(insts[2])
	if len(closed) != 2 || closed[1].Tone != "done" || !strings.Contains(closed[1].Text, "自动闭单") {
		t.Errorf("已回读闭单会话 = %+v", closed)
	}
	sup := cosTasksSessionOf(insts[4])
	for _, e := range sup {
		if strings.Contains(e.Text, "自动闭单") {
			t.Errorf("已替代不应冒充自动闭单：%+v", sup)
		}
	}

	// 开始：按后端 steps 推导 done/current/todo；空 steps 不编。
	hb := cosTasksHandbookOf(in, "运营经理")
	if len(hb) != 3 || hb[0].State != "done" || hb[1].State != "current" || hb[2].State != "todo" {
		t.Fatalf("handbook = %+v", hb)
	}
	if hb[1].By != "运营经理（你）" {
		t.Errorf("current by = %q", hb[1].By)
	}
	if got := cosTasksHandbookOf(cosBoardInstance{ID: "W-EMPTY"}, "运营经理"); len(got) != 0 {
		t.Fatalf("无 steps 不应编手册：%+v", got)
	}

	// 团队：owner + 当前步骤负责人 + 规则专家 + 系统；不编后端不存在的成员。
	team := cosTasksTeamOf(in, "运营经理")
	names := ""
	for _, m := range team {
		names += "|" + m.Name + ":" + m.State
	}
	for _, want := range []string{"履约值班 Agent:运行中", "运营经理（你）:待你确认", "盛包运营:待命（等你确认）", "运营履约:当前步骤负责人", "盛包仓管:待命", "系统:待回读"} {
		if !strings.Contains(names, want) {
			t.Errorf("团队缺 %q：%s", want, names)
		}
	}
	unknown := cosTasksTeamOf(cosBoardInstance{ID: "W-U", RuleID: "R99", Status: "in_progress", Owner: "某人"}, "")
	if strings.Contains(fmt.Sprintf("%+v", unknown), "盛包仓管") {
		t.Errorf("未知规则不应编造规则专家：%+v", unknown)
	}
	closedTeam := cosTasksTeamOf(insts[2], "运营经理")
	for _, m := range closedTeam {
		if m.State != "已完成" {
			t.Errorf("闭单成员 %s = %q，want 已完成", m.Name, m.State)
		}
	}

	// 证据折叠内容：原因/步骤/规则口径/历史都来自真实字段。
	ev := cosTasksEvidenceOf(in)
	for _, want := range []string{"原因（R10）", "计划 4 件", "步骤：", "▶ 确认剩余发货（运营履约）", "规则口径：", "历史：", "履约值班 Agent：催办：已拟草稿"} {
		if !strings.Contains(ev, want) {
			t.Errorf("证据缺 %q：\n%s", want, ev)
		}
	}
}

func cosTasksRenderTester(t *testing.T, panel *cosPanel, st *cosTasksCenterState) *ui.Tester {
	t.Helper()
	old := cosTasksSt
	cosTasksSt = st
	oldIA := cosIASt
	cosIASt = nil
	t.Cleanup(func() { cosTasksSt = old })
	t.Cleanup(func() { cosIASt = oldIA })
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1500).Height(1700).Children(func() {
			// 渲染「全部任务」整页：列表态看分段 tabs，详情态看统一标题带（← 全部任务 + 标题 + meta）。
			a.cosIATasksContent(c, panel, themeLightForTest())
		})
	}, 1520, 1720)
	tt.Frame()
	return tt
}

func cosTasksTestPanel(role, roleLabel, uid string) *cosPanel {
	return &cosPanel{
		client: &cosClient{role: role, roleLabel: roleLabel, userID: uid, tenant: "TEN-X", tenantName: "盛包"},
		prefix: "tc-",
	}
}

func TestCosTasksCenterRenderAndFilters(t *testing.T) {
	panel := cosTasksTestPanel("ops", "运营经理", "USR-OPS")
	st := cosTasksTestState("TEN-X", "USR-OPS", "ops", false, cosTasksTestInstances(), 0)
	tt := cosTasksRenderTester(t, panel, st)
	if st.fetching {
		t.Fatalf("初始渲染不应触发拉取（fetchedSig=%q sig=%q）", st.fetchedSig, cosTasksSig(st))
	}
	texts := strings.Join(tt.Texts(), "\n")

	// 列表态断言：Orca 工具条（状态下划线视图/搜索/刷新）、紧凑筛选行、真实计数提示带、
	// Orca BotItemsList 式状态分组 + 精简 BotItemRow 式行（状态图标/编号列/标题/账龄 + 一行 meta）；
	// 不再画六列表头。不自动选中第一条，也不同屏画详情。
	for _, want := range []string{
		"全部规则", "R10", "R4", "R11",
		"进行中", "已关闭", "已替代",
		"范围", "全部", "我的",
		"已加载 5 / 共 5 条 · 当前可见 4 条",
		"SO-101", "SO-102", "SO-103", "SO-105",
		"部分发货未发齐闭环", "账龄 ", "客户 客户甲",
		"下一步：确认剩余发出时间", "等「等签收回读」回读",
		"待你处理", "Agent 跟进中", "已回读闭单", "已替代",
		"口径：Agent 已自动建流程/催办/回读；进行中 = 待你确认（人工步骤，Agent 不代批）+ Agent 跟进中（等回读）；已关闭 / 已替代按流程状态；闭单只认源端回读。",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("任务中心渲染缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
	// 默认行只保留「标题 + 单号 · 客户 · 下一步」：商品/业务日/阈值/参数/记录数/
	// 负责人/当前步骤不进默认列表（详情和折叠展开子行仍保留，分别由其它测试守卫）。
	for _, gone := range []string{"商品 餐盒", "业务日 2026-12-28", "阈值 ", "记录 1 条", "计划 4 件", "尚差 1 件", "负责人：", "当前："} {
		if strings.Contains(texts, gone) {
			t.Errorf("精简列表不应显示详情级字段 %q：\n%s", gone, texts)
		}
	}
	// Orca BotItemsList 不画表头列：旧的六列表头必须消失，改由状态分组 + 行内层级表达。
	for _, gone := range []string{"单号 / 问题", "客户 / 商品", "账龄 · 参数", "下一步 / 负责人"} {
		if strings.Contains(texts, gone) {
			t.Errorf("Orca 式分组行列表不应再有旧表头 %q\n--- texts ---\n%s", gone, texts)
		}
	}
	// 状态下划线四档都在（「全部」在工具条状态与范围筛选行各有一处，所以用精确 label 查）。
	for _, want := range []string{"全部", "进行中", "已关闭", "已替代"} {
		if len(tt.FindAll(want)) == 0 {
			t.Errorf("状态视图缺 label %q：\n%s", want, texts)
		}
	}
	if st.openID != "" {
		t.Fatalf("列表态不应自动选中第一条：openID=%q", st.openID)
	}
	for _, gone := range []string{"单号 SO-101", "确认并推进", "复制单号", "去流程看板", "智能体团队"} {
		if strings.Contains(texts, gone) {
			t.Errorf("列表态不应同屏渲染详情 %q：\n%s", gone, texts)
		}
	}
	// 角色过滤：运营经理看不到财务 R2。
	if strings.Contains(texts, "SO-104") {
		t.Errorf("运营经理不应看到 R2 的 SO-104：\n%s", texts)
	}

	// 列表态 → 点 SO-101 行进入详情页 → 断言详情文案（统一标题带由外层画）→ 点返回回列表。
	if err := tt.Click("SO-101"); err != nil {
		t.Fatalf("click row SO-101: %v", err)
	}
	tt.Frame()
	if st.openID != "W-101" {
		t.Fatalf("openID = %q，want W-101", st.openID)
	}
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"← 全部任务", "单号 SO-101", "确认并推进", "复制单号", "去流程看板"} {
		if !strings.Contains(texts, want) {
			t.Errorf("SO-101 详情页缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "Agent 改进") {
		t.Errorf("详情态外层不应再画「全部任务」分段 tabs：\n%s", texts)
	}
	if err := tt.Click("← 全部任务"); err != nil {
		t.Fatalf("click back: %v", err)
	}
	tt.Frame()
	if st.openID != "" {
		t.Fatalf("返回后 openID 应清空，got %q", st.openID)
	}
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"已加载 5 / 共 5 条 · 当前可见 4 条", "SO-101", "SO-102", "Agent 改进"} {
		if !strings.Contains(texts, want) {
			t.Errorf("返回列表后缺 %q\n%s", want, texts)
		}
	}
	for _, gone := range []string{"单号 SO-101", "确认并推进", "复制单号", "去流程看板"} {
		if strings.Contains(texts, gone) {
			t.Errorf("返回列表后不应还显示详情 %q：\n%s", gone, texts)
		}
	}

	// 以下筛选都在列表态验证。
	clickLabel := func(label string) {
		t.Helper()
		// tt.Click 内部会连续跑帧；交互改筛选后内容会在同一帧按新签名触发重拉。
		// 单测不连网：先把签名对齐到即将生效的筛选态，再点。
		cp := *st
		switch label {
		case "R4":
			cp.rule = "R4"
		case "全部规则":
			cp.rule = ""
		case "已关闭":
			cp.status = "closed"
		case "已替代":
			cp.status = "superseded"
		case "进行中":
			cp.status = "in_progress"
		case "我的":
			cp.mine = true
		default:
			t.Fatalf("clickLabel 未登记的筛选 label：%q", label)
		}
		st.fetchedSig = cosTasksSig(&cp)
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %s: %v", label, err)
		}
		st.fetchedSig = cosTasksSig(st)
		tt.Frame()
	}
	// 工具条「全部」状态 tab 与筛选行「全部」范围 chip 文案相同（Orca 视图约定）：
	// 按渲染顺序取第一个（工具条）与最后一个（筛选行）。
	clickAll := func(scope bool) {
		t.Helper()
		rects := tt.FindAll("全部")
		if len(rects) < 2 {
			t.Fatalf("找不到工具条状态「全部」与范围「全部」：%v", rects)
		}
		r := rects[0]
		cp := *st
		if scope {
			r = rects[len(rects)-1]
			cp.mine = false
		} else {
			cp.status = ""
		}
		st.fetchedSig = cosTasksSig(&cp)
		tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
		st.fetchedSig = cosTasksSig(st)
		tt.Frame()
	}
	assertOnly := func(want, absent []string) {
		t.Helper()
		cur := strings.Join(tt.Texts(), "\n")
		for _, w := range want {
			if !strings.Contains(cur, w) {
				t.Errorf("筛选结果缺 %q\n%s", w, cur)
			}
		}
		for _, a := range absent {
			if strings.Contains(cur, a) {
				t.Errorf("筛选结果不应含 %q\n%s", a, cur)
			}
		}
	}
	// 规则筛选：R4。
	clickLabel("R4")
	assertOnly([]string{"SO-102", "当前可见 1 条"}, []string{"SO-101", "SO-103", "SO-105"})
	// 清除规则。
	clickLabel("全部规则")
	assertOnly([]string{"SO-101", "SO-102", "SO-103", "SO-105", "当前可见 4 条"}, []string{"SO-104"})
	// 状态筛选：已关闭 / 已替代 / 进行中 / 全部。
	clickLabel("已关闭")
	assertOnly([]string{"SO-103", "当前可见 1 条"}, []string{"SO-101", "SO-102", "SO-105"})
	clickLabel("已替代")
	assertOnly([]string{"SO-105", "当前可见 1 条"}, []string{"SO-101", "SO-102", "SO-103"})
	clickLabel("进行中")
	assertOnly([]string{"SO-101", "SO-102", "当前可见 2 条"}, []string{"SO-103", "SO-105"})
	clickAll(false)
	// 范围：我的（owner_account == 当前账号）。
	clickLabel("我的")
	assertOnly([]string{"SO-101", "SO-103", "当前可见 2 条", "「我的」按 owner_account（当前账号）做了本地兜底过滤"}, []string{"SO-102", "SO-105"})
	clickAll(true)
	assertOnly([]string{"SO-101", "SO-102", "SO-103", "SO-105", "当前可见 4 条"}, []string{"SO-104"})
	// 点行进入详情：SO-102（Agent 跟进中，无人工推进步）。
	if err := tt.Click("SO-102"); err != nil {
		t.Fatalf("click row SO-102: %v", err)
	}
	tt.Frame()
	if st.openID != "W-102" {
		t.Fatalf("openID = %q，want W-102", st.openID)
	}
	cur := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"单号 SO-102", "Agent 跟进中 · 等「等签收回读」回读", "负责人：司机小王"} {
		if !strings.Contains(cur, want) {
			t.Errorf("详情页缺 %q\n%s", want, cur)
		}
	}
	if strings.Contains(cur, "确认并推进") {
		t.Errorf("无人工推进步的实例不应出「确认并推进」：\n%s", cur)
	}
}

func TestCosTasksDetailEvidenceTeamAndStartSession(t *testing.T) {
	panel := cosTasksTestPanel("ops", "运营经理", "USR-OPS")
	st := cosTasksTestState("TEN-X", "USR-OPS", "ops", false, cosTasksTestInstances(), 0)
	st.openID = "W-101"
	tt := cosTasksRenderTester(t, panel, st)
	texts := strings.Join(tt.Texts(), "\n")

	for _, want := range []string{
		"← 全部任务", "R10 · 待你处理 · 负责人 盛包运营",
		"单号 SO-101", "R10 部分发货未发齐闭环", "待你处理",
		"计划 4 件", "已拣 4 件", "已发 3 件", "尚差 1 件", "业务日 2026-12-28",
		"下一步 · 运营经理（你）", "确认剩余发出时间",
		"确认并推进", "@盛包运营 催办（发到 #订单·履约）", "复制单号", "去流程看板",
		"查看原因、步骤、断点与历史",
		"智能体团队", "会话", "开始", "团队",
		"催办", "已拟草稿",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("详情渲染缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
	// 证据默认折叠。
	if strings.Contains(texts, "原因（R10）") || strings.Contains(texts, "历史：") {
		t.Fatalf("证据应默认折叠：\n%s", texts)
	}
	// 展开证据 → 显示真实原因/步骤/规则口径/历史；再收起。
	if err := tt.Click("查看原因、步骤、断点与历史"); err != nil {
		t.Fatalf("click evidence: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"原因（R10）", "计划 4 件，已拣 4 件，已发 3 件（2 个发货批次），尚差 1 件",
		"步骤：", "▶ 确认剩余发货（运营履约）", "规则口径：", "历史：", "已拟草稿",
		"收起原因、步骤、断点与历史",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("展开证据缺 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("收起原因、步骤、断点与历史"); err != nil {
		t.Fatalf("click collapse evidence: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "原因（R10）") {
		t.Fatalf("收起后不应还显示证据：\n%s", texts)
	}

	// 团队 tab 切换：开始 → 按流程步骤 + 开始团队会话（仅记本页）。
	if err := tt.Click("开始"); err != nil {
		t.Fatalf("click 开始 tab: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"巡检命中", "确认剩余发货", "等源端回读", "轮到你", "开始团队会话", "仅在本页留一条记录，不会通知或启动 Agent"} {
		if !strings.Contains(texts, want) {
			t.Errorf("开始 tab 缺 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("开始团队会话"); err != nil {
		t.Fatalf("click 开始团队会话: %v", err)
	}
	tt.Frame()
	if st.teamTab != "session" {
		t.Fatalf("开始团队会话后 teamTab = %q，want session", st.teamTab)
	}
	logs := st.sessionLog["W-101"]
	if len(logs) != 1 || !strings.Contains(logs[0].Text, "开始团队会话") {
		t.Fatalf("sessionLog = %+v，期望记录开始团队会话", logs)
	}
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "点了「开始团队会话」。仅在本页记录") {
		t.Errorf("会话时间线缺开始团队会话记录：\n%s", texts)
	}
	// 再切回开始：按钮变「继续团队会话」，不重复追加记录。
	if err := tt.Click("开始"); err != nil {
		t.Fatalf("click 开始 tab again: %v", err)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "继续团队会话") {
		t.Errorf("已开始后按钮应显示「继续团队会话」")
	}

	// 团队 tab：成员由 owner/当前步骤/规则/系统派生。
	if err := tt.Click("团队"); err != nil {
		t.Fatalf("click 团队 tab: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"履约值班 Agent", "运营经理（你）", "盛包运营", "运营履约", "盛包仓管", "系统",
		"待你确认", "待命", "待回读", "未涉及当前步骤的标「未涉及 / 待命」",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("团队 tab 缺 %q\n%s", want, texts)
		}
	}

	// 切回会话 tab。
	if err := tt.Click("会话"); err != nil {
		t.Fatalf("click 会话 tab: %v", err)
	}
	tt.Frame()

	// 两步确认：先「确认并推进」→ 显示确认后果 + 确认推进/取消；取消不发请求。
	if err := tt.Click("确认并推进"); err != nil {
		t.Fatalf("click 确认并推进: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"确认「确认并推进」？", "确认推进", "取消"} {
		if !strings.Contains(texts, want) {
			t.Errorf("两步确认缺 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("click cancel advance: %v", err)
	}
	tt.Frame()
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "确认推进") {
		t.Errorf("取消后不应保留确认推进按钮")
	}

	// 催办：展开草稿（复用真实频道草稿），取消不发请求。
	if err := tt.Click("@盛包运营 催办（发到 #订单·履约）"); err != nil {
		t.Fatalf("click 催办: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"发送", "发到 #订单·履约 · 提及：盛包运营 · 发布人=你（人点才发）"} {
		if !strings.Contains(texts, want) {
			t.Errorf("催办草稿缺 %q\n%s", want, texts)
		}
	}
	mt := st.mention["W-101"]
	if mt == nil || !mt.open || mt.text != "@盛包运营 请跟进：R10 部分发货未发齐闭环 · 单号 SO-101（当前步骤：待确认剩余发货） —— 承诺 OS 流程看板" {
		t.Errorf("催办草稿文本不对：%+v", mt)
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("click cancel mention: %v", err)
	}
	tt.Frame()
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "要发到 #订单·履约 的消息") {
		// placeholder may not be in Texts; 只确认发送按钮已收起。
	}
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "发布人=你（人点才发）") {
		t.Errorf("取消后催办表单应关闭")
	}
}

func TestCosTasksReadOnlyHasNoWriteButtons(t *testing.T) {
	panel := cosTasksTestPanel("viewer", "销售经理", "USR-VIEW")
	insts := []cosBoardInstance{
		{
			ID: "W-201", RuleID: "R5", WorkflowName: "R5 缺客户名补录流程", Status: "in_progress",
			CanAdvance: true, AdvanceLabel: "已核对并通知 IT，等源端回读",
			CurrentStep: "ops_fix_customer", CurrentStepName: "补客户名",
			CreatedAt: "2026-12-29T08:00:00Z", UpdatedAt: "2026-12-30T01:00:00Z",
			OwnerAccount: &cosBoardOwnerAcct{ID: "USR-VIEW", DisplayName: "销售小张"},
			Order: &cosBoardOrderBrief{
				OrderNo: "SO-201", Customer: "", Goods: "餐盒",
				BusinessDate: "2026-12-28", FulfillmentStatus: "SIGNED",
			},
			Steps: []cosBoardStep{
				{Key: "ops_fix_customer", Name: "补客户名", Owner: "运营履约"},
				{Key: "wait_readback", Name: "等回读", Owner: "系统"},
			},
		},
		{
			ID: "W-202", RuleID: "R10", WorkflowName: "R10 部分发货未发齐闭环", Status: "in_progress",
			CanAdvance: true, OwnerAccount: &cosBoardOwnerAcct{ID: "USR-VIEW"},
			Order: &cosBoardOrderBrief{OrderNo: "SO-202", Customer: "客户甲"},
		},
	}
	st := cosTasksTestState("TEN-X", "USR-VIEW", "viewer", false, insts, 0)
	tt := cosTasksRenderTester(t, panel, st)
	texts := strings.Join(tt.Texts(), "\n")
	// 列表态：角色可见性（销售经理只看到 R5，R10 不出现），且不自动选中/画详情。
	if !strings.Contains(texts, "SO-201") || strings.Contains(texts, "SO-202") {
		t.Fatalf("销售经理列表应只看到 R5 的 SO-201：\n%s", texts)
	}
	if st.openID != "" || strings.Contains(texts, "单号 SO-201") {
		t.Fatalf("列表态不应自动打开详情：openID=%q\n%s", st.openID, texts)
	}
	// 点行进入只读详情（直接置 openID 渲染同一详情页）。
	st.openID = "W-201"
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"← 全部任务",
		"SO-201", "R5 缺客户名补录流程", "客户名 缺失",
		"下一步 · 待有操作权限的负责人", "当前角色只读，不显示写按钮",
		"复制单号", "去流程看板", "查看原因、步骤、断点与历史",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("只读角色渲染缺 %q\n%s", want, texts)
		}
	}
	// 角色可见性：销售经理看不到 R10 的 SO-202。
	if strings.Contains(texts, "SO-202") {
		t.Errorf("销售经理不应看到 R10 的 SO-202：\n%s", texts)
	}
	for _, bad := range []string{"确认并推进", "确认推进", "催办", "发送", "开始团队会话"} {
		if strings.Contains(texts, bad) {
			t.Errorf("只读角色不应出现写按钮 %q：\n%s", bad, texts)
		}
	}
	// 开始 tab：步骤可见，但无开始团队会话按钮。
	if err := tt.Click("开始"); err != nil {
		t.Fatalf("click 开始 tab: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"补客户名", "等回读", "当前角色只读：不能发起团队会话（仅可查看步骤与会话）"} {
		if !strings.Contains(texts, want) {
			t.Errorf("只读开始 tab 缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "开始团队会话") || strings.Contains(texts, "确认并推进") {
		t.Errorf("只读角色开始 tab 不应出现写按钮：\n%s", texts)
	}
}

func TestCosTasksDeepLinkOpenRuleAdoptsFilter(t *testing.T) {
	oldBoard, oldTasks, oldIA := cosboardSt, cosTasksSt, cosIASt
	t.Cleanup(func() { cosboardSt, cosTasksSt, cosIASt = oldBoard, oldTasks, oldIA })
	cosIASt = nil
	cosboardSt = &cosboardState{fetching: true}
	panel := cosTasksTestPanel("owner", "", "")
	panel.section = cosSecBoard
	cosTasksSt = cosTasksTestState("TEN-X", "", "owner", false, cosTasksTestInstances(), 0)
	cosTasksSt.rule = ""
	cosTasksSt.fetchedSig = cosTasksSig(cosTasksSt)

	(&App{}).cosboardOpenRule(panel, "R2")
	if got := cosboardGetState().rule; got != "R2" {
		t.Fatalf("cosboardOpenRule rule = %q，want R2", got)
	}
	if panel.section != cosSecBoard {
		t.Fatalf("section = %q，want cosSecBoard", panel.section)
	}
	if got := cosIAGetState().tasksTab; got != "tasks" {
		t.Fatalf("tasksTab = %q，want tasks（默认任务中心）", got)
	}
	if got := cosTasksSt.rule; got != "R2" {
		t.Fatalf("任务中心应采纳深链规则过滤 R2，got %q", got)
	}
	// 深链后的任务中心只显示 R2 任务（不显示 R10/R4）。
	// （深链会重置任务中心旧数据触发重拉；单测预置数据并对其签名，避免网络。）
	cosTasksSt.data = &cosBoardResp{Instances: cosTasksTestInstances(), Total: 5, Limit: 50, Counts: map[string]int{}}
	cosTasksSt.loaded, cosTasksSt.nextOff = 5, 5
	cosTasksSt.fetchedSig = cosTasksSig(cosTasksSt)
	tt := cosTasksRenderTester(t, panel, cosTasksSt)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"SO-104", "应收回款核对"} {
		if !strings.Contains(texts, want) {
			t.Errorf("深链过滤后缺 %q\n%s", want, texts)
		}
	}
	for _, absent := range []string{"SO-101", "SO-102", "SO-103", "SO-105"} {
		if strings.Contains(texts, absent) {
			t.Errorf("深链 rule=R2 不应显示 %s：\n%s", absent, texts)
		}
	}
}

func TestCosTasksFetchParamsLoadMoreAndTenantGuard(t *testing.T) {
	old := cosTasksSt
	t.Cleanup(func() { cosTasksSt = old })

	var queries []url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.Query())
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("offset") == "1" {
			fmt.Fprint(w, `{"instances":[{"id":"W-2","rule_id":"R10","status":"in_progress","order":{"order_no":"SO-2"}}],"total":2,"offset":1,"limit":50,"counts":{}}`)
			return
		}
		fmt.Fprint(w, `{"instances":[{"id":"W-1","rule_id":"R10","status":"in_progress","order":{"order_no":"SO-1"}}],"total":2,"offset":0,"limit":50,"counts":{}}`)
	}))
	defer srv.Close()

	client := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: client, prefix: "tc-fetch-"}
	cosTasksSt = &cosTasksCenterState{}
	st := cosTasksGet()
	st.q = "订单"
	st.rule = "R10"
	st.status = "in_progress"
	st.mine = true
	a := &App{}
	a.cosTasksFetch(panel)
	cosTasksWaitFor(t, func() bool { return !st.fetching && st.data != nil })
	if len(queries) != 1 {
		t.Fatalf("fetch 请求数 = %d，want 1", len(queries))
	}
	q := queries[0]
	for k, want := range map[string]string{
		"limit": "50", "offset": "0", "q": "订单", "rule_id": "R10", "status": "in_progress",
		"mine": "true", "tab_counts": "true",
	} {
		if got := q.Get(k); got != want {
			t.Errorf("查询参数 %s = %q，want %q（all=%v）", k, got, want, q)
		}
	}
	if st.loaded != 1 || cosTasksTotal(st) != 2 || st.rule != "R10" {
		t.Fatalf("fetch 状态不对：loaded=%d total=%d rule=%q", st.loaded, cosTasksTotal(st), st.rule)
	}
	if !st.seenRules["R10"] {
		t.Fatalf("seenRules 应记下数据中出现的 R10：%v", st.seenRules)
	}
	// 加载更多：offset=1 续拉并去重追加。
	a.cosTasksLoadMore(panel)
	cosTasksWaitFor(t, func() bool { return !st.moreBusy && st.loaded == 2 })
	if len(queries) != 2 || queries[1].Get("offset") != "1" {
		t.Fatalf("加载更多 offset 不对：%+v", queries)
	}
	if st.loaded != 2 || len(st.data.Instances) != 2 || cosTasksSubject(st.data.Instances[1]) != "SO-2" {
		t.Fatalf("加载更多后实例不对：%+v", st.data.Instances)
	}

	// 租户守卫：请求在途时切租户，旧响应不回写。
	started := make(chan struct{})
	release := make(chan struct{})
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"instances":[{"id":"W-OLD","rule_id":"R10","status":"in_progress"}],"total":1}`)
	}))
	defer srv2.Close()
	client2 := &cosClient{base: srv2.URL, hc: srv2.Client(), tenant: "TEN-OLD", role: "ops", roleLabel: "运营经理"}
	panel2 := &cosPanel{client: client2, prefix: "tc-guard-"}
	cosTasksSt = &cosTasksCenterState{}
	st2 := cosTasksGet()
	a.cosTasksFetch(panel2)
	<-started
	client2.tenant = "TEN-NEW"
	close(release)
	cosTasksWaitFor(t, func() bool { return !st2.fetching })
	if st2.data != nil {
		t.Fatalf("切租户后旧响应不应回写：%+v", st2.data)
	}
}

// 详情态标题带 provider：列表态返回 false（外层画「全部任务 + 分段 tabs」）；详情态
// 返回单号/问题短名 + 规则·状态·负责人真实 meta + 清详情态的返回。
func TestCosTasksDetailProviderTitleMetaAndBack(t *testing.T) {
	old := cosTasksSt
	t.Cleanup(func() { cosTasksSt = old })
	st := cosTasksTestState("TEN-X", "USR-OPS", "ops", false, cosTasksTestInstances(), 0)
	cosTasksSt = st
	if _, ok := cosTasksDetailBand(); ok {
		t.Fatalf("列表态 provider 应返回 false")
	}
	st.openID = "W-102"
	d, ok := cosTasksDetailBand()
	if !ok {
		t.Fatalf("详情态 provider 应返回 true")
	}
	if d.title != "SO-102" {
		t.Errorf("详情标题应取单号，got %q", d.title)
	}
	for _, want := range []string{"R4", "Agent 跟进中", "负责人 司机小王"} {
		if !strings.Contains(d.meta, want) {
			t.Errorf("详情 meta 缺 %q：%q", want, d.meta)
		}
	}
	if d.back == nil {
		t.Fatalf("详情 provider 必须提供返回")
	}
	d.back()
	if st.openID != "" {
		t.Fatalf("back 应清详情态，got openID=%q", st.openID)
	}
	// 实例已不在已加载数据里：仍返回可返回的标题带，不 panic。
	st.openID = "W-GONE"
	d, ok = cosTasksDetailBand()
	if !ok || strings.TrimSpace(d.title) == "" || d.back == nil {
		t.Fatalf("找不到实例时也应给出可返回的详情标题带：%+v ok=%v", d, ok)
	}
	d.back()
	if st.openID != "" {
		t.Fatalf("找不到实例时 back 也应清详情态")
	}
}

// 切租户 / 切账号 / 切角色时清详情态（openID），不把旧租户的详情页带过去。
func TestCosTasksIdentitySwitchClearsOpenDetail(t *testing.T) {
	st := cosTasksTestState("TEN-X", "USR-OPS", "ops", false, cosTasksTestInstances(), 0)
	st.openID = "W-101"
	panel := cosTasksTestPanel("ops", "运营经理", "USR-OPS")
	panel.client.tenant = "TEN-Y"
	(&App{}).cosTasksSyncIdentity(st, panel)
	if st.openID != "" {
		t.Fatalf("切租户应清详情态：openID=%q", st.openID)
	}
	st.openID = "W-101"
	panel2 := cosTasksTestPanel("ops", "运营经理", "USR-OTHER")
	(&App{}).cosTasksSyncIdentity(st, panel2)
	if st.openID != "" {
		t.Fatalf("切账号应清详情态：openID=%q", st.openID)
	}
}

// 列表态保留「加载更多」真实入口（服务端总数 > 已加载时）。
func TestCosTasksListLoadMoreStillShown(t *testing.T) {
	panel := cosTasksTestPanel("ops", "运营经理", "USR-OPS")
	st := cosTasksTestState("TEN-X", "USR-OPS", "ops", false, cosTasksTestInstances(), 8)
	tt := cosTasksRenderTester(t, panel, st)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"已加载 5 / 共 8 条 · 当前可见 4 条", "加载更多（已加载 5 / 共 8）"} {
		if !strings.Contains(texts, want) {
			t.Errorf("列表态缺 %q\n%s", want, texts)
		}
	}
	if st.openID != "" {
		t.Fatalf("列表态不应自动打开详情：openID=%q", st.openID)
	}
}

func cosTasksWaitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("等待条件超时")
}

func TestCosTasksFoldGroupsByVisibleFields(t *testing.T) {
	now := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	base := cosTasksTestInstances()[0]
	hidden := base
	hidden.ID = "W-201"
	hidden.BreakInfo = &cosBoardBreak{Rule: "R10", Reason: "另一条参数不同：记录 3 条"}
	hidden.OwnerAccount = &cosBoardOwnerAcct{ID: "USR-OTHER", DisplayName: "另一位运营"}
	otherCustomer := base
	otherCustomer.ID = "W-202"
	otherCustomer.Order = &cosBoardOrderBrief{OrderNo: "SO-202", Customer: "客户乙", Goods: "餐盒", BusinessDate: "2026-12-27"}
	otherNext := base
	otherNext.ID = "W-204"
	otherNext.AdvanceLabel = "确认其他动作"
	closed := base
	closed.ID = "W-203"
	closed.Status = "closed"
	closed.CanAdvance = false

	if cosTasksFoldKey(base, now) != cosTasksFoldKey(hidden, now) {
		t.Fatalf("隐藏的参数/负责人不同不应拆开折叠组：\nbase=%q\nhidden=%q", cosTasksFoldKey(base, now), cosTasksFoldKey(hidden, now))
	}
	if cosTasksFoldKey(base, now) != cosTasksFoldKey(otherCustomer, now) {
		t.Fatalf("不同单号/客户但同规则同标题同下一步应同组：\nbase=%q\nother=%q", cosTasksFoldKey(base, now), cosTasksFoldKey(otherCustomer, now))
	}
	groups := cosTasksFoldGroups([]cosBoardInstance{base, otherCustomer, hidden, otherNext, closed}, now)
	if len(groups) != 3 {
		t.Fatalf("折叠组数 = %d，want 3：%+v", len(groups), groups)
	}
	if len(groups[0].Items) != 3 || groups[0].Items[0].ID != "W-101" || groups[0].Items[1].ID != "W-202" || groups[0].Items[2].ID != "W-201" {
		t.Fatalf("首组应跨单号合并 W-101+W-202+W-201 并保持出现顺序：%+v", groups[0].Items)
	}
	if got := cosTasksFoldMeta(groups[0]); !strings.Contains(got, "2 个单号") || !strings.Contains(got, "下一步：确认剩余发出时间") {
		t.Fatalf("折叠头 meta = %q，应报 2 个单号 + 共同下一步", got)
	}
	if len(groups[1].Items) != 1 || groups[1].Items[0].ID != "W-204" {
		t.Fatalf("下一步不同应单独成组：%+v", groups[1].Items)
	}
	if len(groups[2].Items) != 1 || groups[2].Items[0].ID != "W-203" {
		t.Fatalf("状态不同应单独成组：%+v", groups[2].Items)
	}
}

func TestCosTasksFoldRowsExpandAndOpenChild(t *testing.T) {
	panel := cosTasksTestPanel("ops", "运营经理", "USR-OPS")
	insts := cosTasksTestInstances()
	extra1 := insts[0]
	extra1.ID = "W-201"
	extra1.Order = &cosBoardOrderBrief{OrderNo: "SO-201", Customer: "客户乙", Goods: "餐盒", BusinessDate: "2026-12-28", FulfillmentStatus: "SHIPPED"}
	extra1.BreakInfo = &cosBoardBreak{Rule: "R10", Reason: "另一条参数不同"}
	extra2 := insts[0]
	extra2.ID = "W-202"
	extra2.OwnerAccount = &cosBoardOwnerAcct{ID: "USR-OTHER", DisplayName: "另一位运营"}
	insts = append(insts, extra1, extra2)
	st := cosTasksTestState("TEN-X", "USR-OPS", "ops", false, insts, 0)
	tt := cosTasksRenderTester(t, panel, st)
	texts := strings.Join(tt.Texts(), "\n")

	for _, want := range []string{"同类任务已合并显示", "▸ 3 条", "2 个单号", "已加载 7 / 共 7 条 · 当前可见 6 条"} {
		if !strings.Contains(texts, want) {
			t.Errorf("默认折叠列表缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "SO-101 同类第 1 条") {
		t.Errorf("同类组默认应折叠，不应显示子行：\n%s", texts)
	}
	if st.openID != "" {
		t.Fatalf("默认折叠不应打开详情：openID=%q", st.openID)
	}

	// 点折叠头只展开/收起，不进入详情。
	if err := tt.Click("部分发货未发齐闭环"); err != nil {
		t.Fatalf("click fold row title: %v", err)
	}
	tt.Frame()
	if st.openID != "" {
		t.Fatalf("点折叠头不应进入详情：openID=%q", st.openID)
	}
	if len(st.tasksFoldOpen) != 1 {
		t.Fatalf("展开态应记下 1 组：%+v", st.tasksFoldOpen)
	}
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"▾ 3 条", "SO-101 同类第 1 条", "SO-101 同类第 3 条",
		"SO-201 同类第 2 条", "商品 餐盒", "业务日 2026-12-28", "负责人：", "当前："} {
		if !strings.Contains(texts, want) {
			t.Errorf("展开子行缺 %q\n%s", want, texts)
		}
	}

	// 展开后的子行点开，进入该实例详情（不是组首条）。
	if err := tt.Click("SO-201 同类第 2 条"); err != nil {
		t.Fatalf("click child row: %v", err)
	}
	tt.Frame()
	if st.openID != "W-201" {
		t.Fatalf("子行详情 openID = %q，want W-201", st.openID)
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "单号 SO-201") {
		t.Errorf("子行应进入 SO-201 详情页：\n%s", strings.Join(tt.Texts(), "\n"))
	}

	// 返回列表后折叠展开态保留（人展开看过，不应被重置）。
	if err := tt.Click("← 全部任务"); err != nil {
		t.Fatalf("click back: %v", err)
	}
	tt.Frame()
	if st.openID != "" || len(st.tasksFoldOpen) != 1 {
		t.Fatalf("返回列表后应保留折叠展开态：openID=%q fold=%+v", st.openID, st.tasksFoldOpen)
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "SO-101 同类第 1 条") {
		t.Errorf("返回列表后应仍展开同组子行：\n%s", strings.Join(tt.Texts(), "\n"))
	}
}
