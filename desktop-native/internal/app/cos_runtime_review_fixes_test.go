package app

// 独立评审 257409（PR #413 + Alma PR #17）M1–M4 修复回归测试 + N 项补测。
// 命名纳入 TestCosRT*（完整验收 pattern Cos|Sidebar|BdFetchFailure|BdPickBoard 覆盖）。

import (
	"errors"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func cosRTHooks(t *testing.T, hash string, query map[string]string) *[]string {
	t.Helper()
	oldHash, oldQuery, oldReplace := cosWebHashHook, cosWebQueryHook, cosWebReplaceHashHook
	replaced := []string{}
	cosWebHashHook = func() string { return hash }
	cosWebQueryHook = func(k string) string { return query[k] }
	cosWebReplaceHashHook = func(h string) { replaced = append(replaced, h) }
	t.Cleanup(func() {
		cosWebHashHook, cosWebQueryHook, cosWebReplaceHashHook = oldHash, oldQuery, oldReplace
	})
	return &replaced
}

// ---- M1：?open=&id= query 深链消费一次，关闭后不被残留 query 重开 ----

func TestCosRTDeepLinkQueryCloseDoesNotReopen(t *testing.T) {
	m := NewCosRTMockAdapter()
	st := cosRTResetForTest(m, m.DefaultActor())
	oldEntry := cosRTRuntimeEntryOverride
	cosRTRuntimeEntryOverride = cosRTBoolPtr(true)
	t.Cleanup(func() { cosRTRuntimeEntryOverride = oldEntry })

	q := map[string]string{"open": "approval", "id": "APV-20270102-001"}
	replaced := cosRTHooks(t, "", q)

	if !st.ApplyURL() {
		t.Fatal("query 深链应首次打开审批")
	}
	if st.Approval.Data == nil || st.Approval.Data.ID != "APV-20270102-001" || !st.Open {
		t.Fatalf("query 深链打开失败：%+v", st.Approval.Data)
	}
	// 打开后对象内切换（仍是同一 query 来源）：切到报警再关闭，不应弹回 query 原对象
	if !st.ApplyDeepLink("#/alert/AL-20270102-001") {
		t.Fatal("对象内切换失败")
	}
	st.CloseOverlay()
	if st.Open || st.Approval.Data != nil || st.AlertOpen {
		t.Fatalf("关闭后仍打开：open=%v ap=%v alert=%v", st.Open, st.Approval.Data, st.AlertOpen)
	}
	// 下一帧主壳同步：同一 query 不得重开
	a := &App{}
	a.cosRTSyncDeepLink(nil)
	if st.Open || st.Approval.Data != nil {
		t.Fatalf("残留 query 重开了原对象：%+v", st.Approval.Data)
	}
	if st.ApplyURL() {
		t.Fatal("同一 query 不应二次应用")
	}
	if got := (*replaced)[len(*replaced)-1]; got != "" {
		t.Errorf("关闭后 hash 应清空：%q", got)
	}
	// query 变化（新 id）仍应可打开新对象
	q["id"] = "APV-20270102-002"
	if !st.ApplyURL() {
		t.Fatal("query 变化后应重新应用")
	}
	if st.Approval.Data == nil || st.Approval.Data.ID != "APV-20270102-002" {
		t.Fatalf("新 query 打开失败：%+v", st.Approval.Data)
	}
	st.CloseOverlay()
	if st.ApplyURL() || st.Open {
		t.Fatal("新 query 关闭后不应重开")
	}
	// hash 路径行为不变：关闭后不重开（replaceState 后浏览器 hash 已清）
	oldHash, oldQuery, oldReplace := cosWebHashHook, cosWebQueryHook, cosWebReplaceHashHook
	h := "#/work-item/WI-20270102-001"
	cosWebHashHook = func() string { return h }
	cosWebQueryHook = func(string) string { return "" }
	cosWebReplaceHashHook = func(x string) {
		if x == "" {
			h = ""
		} else {
			h = x
		}
	}
	t.Cleanup(func() { cosWebHashHook, cosWebQueryHook, cosWebReplaceHashHook = oldHash, oldQuery, oldReplace })
	if !st.ApplyURL() {
		t.Fatal("hash 深链应打开")
	}
	st.CloseOverlay()
	if st.ApplyURL() || st.Open {
		t.Fatal("hash 深链关闭后不应重开")
	}
}

// ---- M2：审批卡/工作项详情内嵌未知回执的只读对账两击可用 ----

func TestCosRTInlineReceiptReconcileFromApprovalAndDetail(t *testing.T) {
	st, m := cosRTTestStore(t)
	st.OpenInbox()
	st.OpenApproval("APV-20270102-005")
	if st.Approval.Data == nil || st.Approval.Receipt == nil || st.Approval.Receipt.ID != "RC-20270102-008" {
		t.Fatalf("内嵌回执未加载：%+v", st.Approval.Receipt)
	}
	if _, ok := st.persisted["RC-20270102-008"]; !ok {
		t.Fatal("OpenApproval 载入的回执应写入会话缓存（persisted）")
	}
	render := func() *ui.Tester {
		return cosRTTestRender(t, 900, 2400, func(c *ui.Context) {
			cosRTApprovalCard(c, themeLightForTest(), st, false)
		})
	}
	tt := render()
	cosRTWantTexts(t, tt, "审批卡", "结果待核验（未确认成功）", "只读对账核验", "外部平台写不可回滚")
	// 第一击：只武装，不调用 adapter；提示显示在审批卡内嵌回执里
	if err := tt.Click("只读对账核验"); err != nil {
		t.Fatalf("click 只读对账核验 1: %v", err)
	}
	tt.Frame()
	if m.Calls()["reconcile"] != 0 {
		t.Fatalf("第一击不应调用 reconcile：%v", m.Calls())
	}
	cosRTWantTexts(t, tt, "再次点击确认执行只读对账")
	// 第二击：只读对账真调用一次；不调用审批写口
	if err := tt.Click("只读对账核验"); err != nil {
		t.Fatalf("click 只读对账核验 2: %v", err)
	}
	tt.Frame()
	if m.Calls()["reconcile"] != 1 || m.Calls()["decide_approval"] != 0 {
		t.Fatalf("内嵌回执对账应只调用 reconcile 一次：%v", m.Calls())
	}
	if st.Approval.Receipt == nil || st.Approval.Receipt.State != "verified" {
		t.Fatalf("审批内嵌回执未更新为 verified：%+v", st.Approval.Receipt)
	}
	cosRTWantTexts(t, tt, "已回读（已验证）", "回执未知，回读证实")
	// 会话缓存/重载后保持：ReloadTransient 后重新打开同一审批仍是 verified
	st.ReloadTransient()
	st.OpenApproval("APV-20270102-005")
	if st.Approval.Receipt == nil || st.Approval.Receipt.State != "verified" {
		t.Fatalf("重载后内嵌回执未保持 verified：%+v", st.Approval.Receipt)
	}
	tt = render()
	cosRTWantTexts(t, tt, "已回读（已验证）", "回执未知，回读证实")

	// 工作项详情内嵌未知回执（真实路径：WI-20270102-008 → RC-20270102-008）
	st2, m2 := cosRTTestStore(t)
	st2.OpenInbox()
	st2.OpenWorkItem("WI-20270102-008")
	if st2.Detail.Receipt == nil || st2.Detail.Receipt.ID != "RC-20270102-008" {
		t.Fatalf("详情未加载内嵌回执：%+v", st2.Detail.Receipt)
	}
	if _, ok := st2.persisted["RC-20270102-008"]; !ok {
		t.Fatal("OpenWorkItem 载入的回执应写入会话缓存（persisted）")
	}
	renderDetail := func() *ui.Tester {
		return cosRTTestRender(t, 900, 2600, func(c *ui.Context) {
			cosRTWorkItemDetailView(c, themeLightForTest(), st2)
		})
	}
	tt = renderDetail()
	cosRTWantTexts(t, tt, "工作项详情", "结果待核验（未确认成功）", "只读对账核验")
	if err := tt.Click("只读对账核验"); err != nil {
		t.Fatalf("detail click 只读对账核验 1: %v", err)
	}
	tt.Frame()
	if m2.Calls()["reconcile"] != 0 {
		t.Fatalf("detail 第一击不应调用 reconcile：%v", m2.Calls())
	}
	cosRTWantTexts(t, tt, "再次点击确认执行只读对账")
	if err := tt.Click("只读对账核验"); err != nil {
		t.Fatalf("detail click 只读对账核验 2: %v", err)
	}
	tt.Frame()
	if m2.Calls()["reconcile"] != 1 {
		t.Fatalf("detail 内嵌回执对账应调用 reconcile 一次：%v", m2.Calls())
	}
	if st2.Detail.Receipt == nil || st2.Detail.Receipt.State != "verified" {
		t.Fatalf("detail 内嵌回执未更新为 verified：%+v", st2.Detail.Receipt)
	}
	cosRTWantTexts(t, tt, "已回读（已验证）", "回执未知，回读证实", "只读对账完成：未二次调用平台写口")
}

// ---- M3：审批/回执加载失败后重试保留原 ID ----

func TestCosRTApprovalReceiptErrorRetry(t *testing.T) {
	// 审批：首读失败 → 点重试 → 恢复同一审批（不是空 ID「未找到审批 」）
	m := NewCosRTMockAdapter()
	fault := &cosRTFaultAdapter{cosRTMockAdapter: m, approvalErr: errors.New("平台暂不可用")}
	st := cosRTResetForTest(fault, m.DefaultActor())
	st.OpenApproval("APV-20270102-001")
	if st.Approval.Err == "" {
		t.Fatal("应进入审批错误态")
	}
	if got := st.ApprovalRetryID(); got != "APV-20270102-001" {
		t.Fatalf("审批重试 ID 丢失：%q", got)
	}
	tt := cosRTTestRender(t, 900, 1200, func(c *ui.Context) {
		cosRTApprovalCard(c, themeLightForTest(), st, false)
	})
	cosRTWantTexts(t, tt, "读取审批失败", "平台暂不可用", "重试")
	fault.approvalErr = nil
	if err := tt.Click("重试"); err != nil {
		t.Fatalf("click 审批重试: %v", err)
	}
	tt.Frame()
	if st.Approval.Err != "" || st.Approval.Data == nil || st.Approval.Data.ID != "APV-20270102-001" {
		t.Fatalf("审批重试未恢复原审批：err=%q data=%+v", st.Approval.Err, st.Approval.Data)
	}
	cosRTWantTexts(t, tt, "审批卡", "确认卸货", "改什么")
	cosRTNotWantTexts(t, tt, "未找到审批")

	// 回执：首读失败 → 点重试 → 恢复同一回执
	fault2 := &cosRTFaultAdapter{cosRTMockAdapter: NewCosRTMockAdapter(), receiptErr: errors.New("回执服务暂不可用")}
	st2 := cosRTResetForTest(fault2, fault2.cosRTMockAdapter.DefaultActor())
	st2.OpenReceipt("RC-20270102-001")
	if st2.Receipt.Err == "" {
		t.Fatal("应进入回执错误态")
	}
	if got := st2.ReceiptRetryID(); got != "RC-20270102-001" {
		t.Fatalf("回执重试 ID 丢失：%q", got)
	}
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) {
		cosRTOverlayView(c, themeLightForTest(), st2)
	})
	cosRTWantTexts(t, tt, "读取回执失败", "回执服务暂不可用", "重试")
	fault2.receiptErr = nil
	if err := tt.Click("重试"); err != nil {
		t.Fatalf("click 回执重试: %v", err)
	}
	tt.Frame()
	if st2.Receipt.Err != "" || st2.Receipt.Data == nil || st2.Receipt.Data.ID != "RC-20270102-001" {
		t.Fatalf("回执重试未恢复原回执：err=%q data=%+v", st2.Receipt.Err, st2.Receipt.Data)
	}
	cosRTWantTexts(t, tt, "回执详情", "已回读（已验证）")
	cosRTNotWantTexts(t, tt, "未找到回执")
}

// ---- M4：审批动作仅 owner/ops 可批/驳（warehouse/finance/supply/未知角色拒绝） ----

func TestCosRTApprovalRoleGuard(t *testing.T) {
	m := NewCosRTMockAdapter()
	ap, err := m.Approval("APV-20270102-001")
	if err != nil {
		t.Fatal(err)
	}
	// 可写角色：owner/ops 且非本人/pending/未过期 → 允许
	for _, role := range []string{"owner", "ops"} {
		actor := cosRTActor{UserID: "U-3001", Name: "审批人", Role: role}
		if ok, why := cosRTApprovalCanAct(actor, *ap, "approve"); !ok {
			t.Errorf("%s 应可批准：%s", role, why)
		}
		if ok, why := cosRTApprovalCanAct(actor, *ap, "reject"); !ok {
			t.Errorf("%s 应可驳回：%s", role, why)
		}
	}
	// 非写角色（非 viewer/非平台管理员）必须被角色闸拒绝
	for _, role := range []string{"warehouse", "finance", "supply", "dataops", "viewer", "unknown", ""} {
		actor := cosRTActor{UserID: "U-WH", Name: "仓库账号", Role: role}
		if role == "viewer" {
			actor.Viewer = true
		}
		okA, whyA := cosRTApprovalCanAct(actor, *ap, "approve")
		okR, whyR := cosRTApprovalCanAct(actor, *ap, "reject")
		if okA || okR {
			t.Errorf("角色 %q 不应可审批：approve=%v reject=%v", role, okA, okR)
		}
		if role != "viewer" && role != "" && !strings.Contains(whyA, "没有该操作的权限") {
			t.Errorf("角色 %q 拒绝原因应说明无权限：%q", role, whyA)
		}
		if role != "viewer" && !strings.Contains(whyR, "没有该操作的权限") {
			t.Errorf("角色 %q 驳回原因应说明无权限：%q", role, whyR)
		}
	}
	// mock 也拒绝非写角色，且 decide_approval 调用计数为 0
	warehouse := cosRTActor{UserID: "U-WH", Name: "仓库账号", Role: "warehouse"}
	if _, _, err := m.DecideApproval("APV-20270102-001", "approve", "", warehouse); err == nil {
		t.Fatal("mock DecideApproval 应拒绝 warehouse")
	}
	if m.Calls()["decide_approval"] != 0 {
		t.Fatalf("warehouse 被拒不应用调用计数：%v", m.Calls())
	}
	if cur, _ := m.Approval("APV-20270102-001"); cur == nil || cur.Status != "pending" || cur.H23State != "proposed" {
		t.Fatalf("warehouse 被拒后审批不应变化：%+v", cur)
	}
	// 审批卡呈现：warehouse 不渲染批准/驳回按钮 + 中文原因
	st := cosRTResetForTest(m, warehouse)
	st.OpenInbox()
	st.OpenApproval("APV-20270102-001")
	tt := cosRTTestRender(t, 900, 1200, func(c *ui.Context) {
		cosRTApprovalCard(c, themeLightForTest(), st, false)
	})
	cosRTWantTexts(t, tt, "当前账号没有该操作的权限")
	if cosRTHasExact(tt, "批准") || cosRTHasExact(tt, "驳回") {
		t.Error("非写角色不应渲染批准/驳回按钮")
	}
	st.ApprovalApproveClick()
	if m.Calls()["decide_approval"] != 0 {
		t.Fatal("非写角色 store 点击也不应调用 adapter")
	}
}

// ---- N1/N3/N7：默认隐藏、远程占位不伪造、筛选词表来自 adapter、会话隔离 ----

func TestCosRTDefaultHiddenAndDeepLinkSuppressed(t *testing.T) {
	m := NewCosRTMockAdapter()
	st := cosRTResetForTest(m, m.DefaultActor())
	oldEntry := cosRTRuntimeEntryOverride
	cosRTRuntimeEntryOverride = nil
	t.Cleanup(func() { cosRTRuntimeEntryOverride = oldEntry })
	if st.AdapterReady() {
		t.Fatal("mock adapter 不应 Ready（入口默认隐藏）")
	}
	if cosRTRuntimeEntryVisible() {
		t.Fatal("默认入口应隐藏")
	}
	if m.FilterMeta().Groups == nil || len(m.FilterMeta().Groups) == 0 {
		t.Fatal("mock FilterMeta 应提供筛选词表")
	}
	replaced := cosRTHooks(t, "#/work-item/WI-20270102-001", nil)
	a := &App{}
	a.cosRTSyncDeepLink(nil)
	if st.Open || st.Detail.Item != nil {
		t.Fatalf("入口隐藏时深链不应打开覆盖层：open=%v detail=%+v", st.Open, st.Detail.Item)
	}
	if len(*replaced) != 0 {
		t.Fatalf("入口隐藏时不应 replaceState：%v", *replaced)
	}
}

func TestCosRTRemoteAdapterPlaceholder(t *testing.T) {
	var ad cosRuntimeAdapter = cosRuntimeRemoteAdapter{}
	if ad.Name() != "remote" || ad.Ready() {
		t.Fatalf("remote 占位 Name/Ready = %q/%v（应 remote/false）", ad.Name(), ad.Ready())
	}
	if ad.DefaultActor().UserID != "" || ad.DefaultActor().Role != "" {
		t.Fatalf("remote 不得带固定默认 actor：%+v", ad.DefaultActor())
	}
	if len(ad.FilterMeta().Groups) != 0 {
		t.Fatal("remote 占位不应自带样例筛选词表")
	}
	for name, err := range map[string]error{
		"WorkItems":        func() error { _, e := ad.WorkItems(); return e }(),
		"WorkItem":         func() error { _, e := ad.WorkItem("X"); return e }(),
		"Decision":         func() error { _, e := ad.Decision("X"); return e }(),
		"Approvals":        func() error { _, e := ad.Approvals(); return e }(),
		"Approval":         func() error { _, e := ad.Approval("X"); return e }(),
		"Receipt":          func() error { _, e := ad.Receipt("X"); return e }(),
		"Alerts":           func() error { _, e := ad.Alerts(); return e }(),
		"Dashboard":        func() error { _, e := ad.Dashboard(); return e }(),
		"SubmitProposal":   func() error { _, e := ad.SubmitProposal("X", cosRTDefaultActor()); return e }(),
		"DecideApproval":   func() error { _, _, e := ad.DecideApproval("X", "approve", "", cosRTDefaultActor()); return e }(),
		"ReconcileReceipt": func() error { _, e := ad.ReconcileReceipt("X", cosRTDefaultActor()); return e }(),
		"BreakerTrip":      func() error { return ad.BreakerTrip("原因", cosRTDefaultActor()) }(),
		"AlertAct":         func() error { _, _, e := ad.AlertAct("X", "ack", "", cosRTDefaultActor()); return e }(),
	} {
		if err == nil || !strings.Contains(err.Error(), "尚未接后端契约") {
			t.Errorf("remote.%s 应返回中文未接后端错误：%v", name, err)
		}
	}
	if len(ad.Calls()) != 0 {
		t.Errorf("remote 占位 Calls 应为空：%v", ad.Calls())
	}
	// 即使把 remote 设为全局 store，入口仍因 Ready=false 隐藏（不是仅按 Name 判断）
	st := cosRTResetForTest(ad, cosRTActor{})
	oldEntry := cosRTRuntimeEntryOverride
	cosRTRuntimeEntryOverride = nil
	t.Cleanup(func() { cosRTRuntimeEntryOverride = oldEntry })
	if st.AdapterName() != "remote" || st.AdapterReady() || cosRTRuntimeEntryVisible() {
		t.Fatalf("remote 占位不应让入口可见：name=%q ready=%v visible=%v", st.AdapterName(), st.AdapterReady(), cosRTRuntimeEntryVisible())
	}
}

type cosRTMetaAdapter struct {
	*cosRTMockAdapter
	meta cosRTFilterMeta
}

func (a *cosRTMetaAdapter) FilterMeta() cosRTFilterMeta { return a.meta }

func TestCosRTFilterMetaFromAdapterAndSessionScope(t *testing.T) {
	baseAd := NewCosRTMockAdapter()
	ad := &cosRTMetaAdapter{cosRTMockAdapter: baseAd, meta: cosRTFilterMeta{Groups: []cosRTFilterGroup{
		{Key: "city", Label: "城市", Options: []cosRTOption{{Value: "", Label: "全部"}, {Value: "测试城", Label: "测试城"}}},
		{Key: "priority", Label: "优先级", Options: []cosRTOption{{Value: "", Label: "全部"}, {Value: "1", Label: "高"}}},
	}}}
	st := cosRTResetForTest(ad, baseAd.DefaultActor())
	st.OpenInbox()
	tt := cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTInboxView(c, themeLightForTest(), st) })
	cosRTWantTexts(t, tt, "城市 测试城", "优先级 高")
	cosRTNotWantTexts(t, tt, "城市 青岛", "城市 廊坊")
	// 未知筛选组 key 不改任何字段（纯函数）
	f := cosRTApplyFilterGroup(cosRTInboxFilter{Tab: cosRTTabTodo, City: "甲"}, "unknown", "x")
	if f.City != "甲" {
		t.Errorf("未知组不应清空已有筛选：%+v", f)
	}
	if got := cosRTApplyFilterGroup(cosRTInboxFilter{Tab: cosRTTabTodo}, "city", "测试城"); got.City != "测试城" {
		t.Errorf("city 组应用失败：%+v", got)
	}

	// 会话隔离：切租户/账号作用域重置会话态与草稿，不串数据；同作用域只更新 actor
	st.Dock.Input = "甲账号草稿"
	st.Dock.Open = true
	st.savedViews = append(st.savedViews, cosRTSavedView{Name: "v1", Filter: cosRTInboxFilter{Tab: cosRTTabTodo}})
	st.persisted["RC-X"] = cosRTReceiptVM{ID: "RC-X", State: "verified"}
	st.SetSessionScope("tenantA|U-1|owner|tenant", cosRTActor{UserID: "U-1", Role: "owner", TenantKey: "tenantA"})
	if st.Dock.Input != "" || len(st.savedViews) != 0 || len(st.persisted) != 0 || st.Dock.Open {
		t.Fatalf("切会话作用域应清空会话态：%+v", st.Dock)
	}
	if st.Actor.UserID != "U-1" || !strings.Contains(st.Dock.ThreadID, "U-1") {
		t.Fatalf("新会话 actor/线程键未更新：%+v / %q", st.Actor, st.Dock.ThreadID)
	}
	st.Dock.Input = "甲草稿"
	st.SetSessionScope("tenantA|U-1|owner|tenant", cosRTActor{UserID: "U-1", Name: "新显示名", Role: "owner", TenantKey: "tenantA"})
	if st.Dock.Input != "甲草稿" || st.Actor.Name != "新显示名" {
		t.Fatal("同一作用域不应重置会话草稿，且应更新 actor 显示")
	}
	st.SetSessionScope("tenantB|U-2|ops|tenant", cosRTActor{UserID: "U-2", Role: "ops", TenantKey: "tenantB"})
	if st.Dock.Input != "" || st.Actor.UserID != "U-2" {
		t.Fatal("切换到另一账号应重置草稿与 actor")
	}
	if strings.Contains(st.Dock.ThreadID, "U-1") || !strings.Contains(st.Dock.ThreadID, "U-2") {
		t.Fatalf("线程键应按账号派生：%q", st.Dock.ThreadID)
	}
}

// ---- N2：mock 转工作项按 fingerprint 去重 ----

func TestCosRTAlertFingerprintDedupeMock(t *testing.T) {
	st, m := cosRTTestStore(t)
	st.OpenInbox()
	m.mu.Lock()
	m.alerts = append(m.alerts, cosRTAlertVM{
		ID: "AL-20270102-099", Kind: "task_delay", Severity: "warning", Level: "L1",
		EntityType: "task", EntityID: "DP-20270102-0008", EntityName: "任务 DP-20270102-0008",
		Title: "同指纹重复报警", DedupeKey: "task_delay:DP-20270102-0008:20270102",
		Fingerprint: "fp-delay-0008", OccurredAt: "2027-01-02T02:09:00Z", DataAsOf: "2027-01-02T02:09:00Z",
		WhyZH: "同 fingerprint", OwnerRole: "运营经理", State: "open",
		Ackable: true, Ignorable: true, Linkable: true,
	})
	m.mu.Unlock()
	st.OpenAlerts("")
	before := len(st.Inbox.Data)
	st.AlertAction("AL-20270102-007", "to_workitem") // fp-delay-0008 → 建 WI-AL-20270102-007
	afterFirst := len(st.Inbox.Data)
	if afterFirst != before+1 {
		t.Fatalf("首个指纹应新建 1 条工作项：%d -> %d", before, afterFirst)
	}
	st.AlertAction("AL-20270102-099", "to_workitem") // 同 fingerprint → 只关联同一工作项
	if len(st.Inbox.Data) != afterFirst {
		t.Fatalf("同指纹第二个报警不应重复建单：%d -> %d", afterFirst, len(st.Inbox.Data))
	}
	dup := st.findAlert("AL-20270102-099")
	if dup == nil || dup.WorkItemID != "WI-AL-20270102-007" || dup.State != "linked" {
		t.Fatalf("同指纹报警未关联同一工作项：%+v", dup)
	}
	if !strings.Contains(st.Alerts.Notes["AL-20270102-099"], "未重复建单") {
		t.Errorf("去重提示缺失：%q", st.Alerts.Notes["AL-20270102-099"])
	}
}

// ---- N4/N5/N6：viewer 只读导航、报警两击确认、提交态、L0 深链拒绝 ----

func TestCosRTReceiptSubmittedAndSevenStates(t *testing.T) {
	want := map[string]string{
		"submitted": "已提交（待执行）",
		"executing": "处理中（未确认成功）",
		"verifying": "回读中（未确认成功）",
		"verified":  "已回读（已验证）",
		"failed":    "失败",
		"unknown":   "结果待核验（未确认成功）",
		"mismatch":  "回读不符（失败）",
	}
	seen := map[string]bool{}
	for st, label := range want {
		if got := cosRTReceiptStateLabel(st); got != label {
			t.Errorf("state %q label = %q, want %q", st, got, label)
		}
		seen[label] = true
	}
	if len(seen) != 7 {
		t.Fatalf("7 态文案应互不相同：%v", seen)
	}
	// fixture 覆盖 7 态
	st, m := cosRTTestStore(t)
	rcs, _ := m.Approvals()
	_ = rcs
	covered := map[string]bool{}
	for _, id := range []string{"RC-20270102-001", "RC-20270102-002", "RC-20270102-003", "RC-20270102-004", "RC-20270102-005", "RC-20270102-006", "RC-20270102-009"} {
		r, err := m.Receipt(id)
		if err != nil {
			t.Fatalf("fixture %s: %v", id, err)
		}
		covered[strings.ToLower(r.State)] = true
	}
	for _, stName := range []string{"submitted", "executing", "verifying", "verified", "failed", "unknown", "mismatch"} {
		if !covered[stName] {
			t.Errorf("mock fixture 缺 %s 态", stName)
		}
	}
	// submitted 渲染：不写成处理中/已回读/成功
	st.OpenReceipt("RC-20270102-009")
	tt := cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTOverlayView(c, themeLightForTest(), st) })
	cosRTWantTexts(t, tt, "已提交（待执行）", "已提交：等待服务端执行（不代表成功）", "等待服务端受理与回读")
	cosRTNotWantTexts(t, tt, "处理中（未确认成功）", "已回读（已验证）", "已成功")
}

func TestCosRTAlertTwoStepAckAndCloseFlow(t *testing.T) {
	st, m := cosRTTestStore(t)
	st.OpenInbox()
	st.OpenAlerts("AL-20270102-007")
	tt := cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTAlertDrawerView(c, themeLightForTest(), st) })
	if err := tt.Click("确认报警"); err != nil {
		t.Fatalf("click 确认报警 1: %v", err)
	}
	tt.Frame()
	if m.Calls()["alert_ack"] != 0 {
		t.Fatalf("报警确认第一击不应调用 adapter：%v", m.Calls())
	}
	cosRTWantTexts(t, tt, "再次点击确认报警", "再次点击确认报警：结果会写入本租户台账/审计")
	if err := tt.Click("再次点击确认报警"); err != nil {
		t.Fatalf("click 再次点击确认报警: %v", err)
	}
	tt.Frame()
	if m.Calls()["alert_ack"] != 1 {
		t.Fatalf("第二击应确认报警一次：%v", m.Calls())
	}
	cosRTWantTexts(t, tt, "已确认该报警")
	// 升级：同样两击确认
	if err := tt.Click("升级"); err != nil {
		t.Fatalf("click 升级 1: %v", err)
	}
	tt.Frame()
	if m.Calls()["alert_escalate"] != 0 {
		t.Fatalf("升级第一击不应调用 adapter：%v", m.Calls())
	}
	cosRTWantTexts(t, tt, "再次点击升级：")
	if err := tt.Click("再次点击升级"); err != nil {
		t.Fatalf("click 再次点击升级: %v", err)
	}
	tt.Frame()
	if m.Calls()["alert_escalate"] != 1 {
		t.Fatalf("升级第二击应调用一次：%v", m.Calls())
	}
	// 转工作项：两击 + fingerprint 去重
	if err := tt.Click("转工作项"); err != nil {
		t.Fatalf("click 转工作项 1: %v", err)
	}
	tt.Frame()
	if m.Calls()["alert_to_workitem"] != 0 {
		t.Fatalf("转工作项第一击不应调用 adapter：%v", m.Calls())
	}
	cosRTWantTexts(t, tt, "再次点击转工作项：按 fingerprint 去重")
	if err := tt.Click("再次点击转工作项"); err != nil {
		t.Fatalf("click 再次点击转工作项: %v", err)
	}
	tt.Frame()
	if m.Calls()["alert_to_workitem"] != 1 {
		t.Fatalf("第二击应转工作项一次：%v", m.Calls())
	}
	// 忽略仍为「展开原因 → 确认忽略」两击
	if err := tt.Click("忽略"); err != nil {
		t.Fatalf("click 忽略: %v", err)
	}
	tt.Frame()
	cosRTWantTexts(t, tt, "原因 / 结论（必填，中文）", "确认忽略")
	*st.AlertReason("AL-20270102-007") = "现场已确认恢复"
	tt.Frame()
	if err := tt.Click("确认忽略"); err != nil {
		t.Fatalf("click 确认忽略: %v", err)
	}
	tt.Frame()
	if m.Calls()["alert_ignore"] != 1 {
		t.Fatalf("确认忽略应调用一次：%v", m.Calls())
	}
}

func TestCosRTL0DeepLinkRejectedAndDockNoEvidence(t *testing.T) {
	st, _ := cosRTTestStore(t)
	st.OpenInbox()
	if !st.ApplyDeepLink("#/work-item/WI-20270102-L0") {
		t.Fatal("L0 深链应被解析后拒绝打开内容")
	}
	if st.Detail.Item != nil {
		t.Fatalf("L0 静默项不应打开详情：%+v", st.Detail.Item)
	}
	if !strings.Contains(st.Detail.Err, "L0 静默项不进收件箱") {
		t.Fatalf("L0 拒绝原因 = %q", st.Detail.Err)
	}
	tt := cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTOverlayView(c, themeLightForTest(), st) })
	cosRTWantTexts(t, tt, "L0 静默项不进收件箱，仅审计可查")
	cosRTNotWantTexts(t, tt, "L0 静默空跑记录（不进收件箱）")

	// Dock 引用 L0 也不给内容/不编证据（OpenInbox 加载后走 Inbox.Data 查找路径，N8 回归）
	st2, _ := cosRTTestStore(t)
	st2.OpenInbox()
	if len(st2.Inbox.Data) == 0 {
		t.Fatal("OpenInbox 应加载样例数据")
	}
	st2.Dock.Open = true
	st2.DockSetReference("work_item", "WI-20270102-L0", "L0 静默空跑记录（不进收件箱）")
	st2.Dock.Input = "这单什么情况？"
	st2.DockSubmit()
	if len(st2.Dock.Messages) < 2 {
		t.Fatal("dock 应有回答")
	}
	last := st2.Dock.Messages[len(st2.Dock.Messages)-1]
	if !last.Refusal || !strings.Contains(last.Text, "没有可引用的真实证据") {
		t.Fatalf("Dock 引用 L0 应拒答不编：%+v", last)
	}
	// 不得泄露 L0 的 ID/标题/状态/下一步等元信息
	for _, leak := range []string{"WI-20270102-L0", "L0 静默空跑记录", "待处理", "等待分诊"} {
		if strings.Contains(last.Text, leak) {
			t.Errorf("Dock 引用 L0 泄露元信息 %q：%s", leak, last.Text)
		}
	}
	if len(last.EvidenceRefs) != 0 || last.WorkItem != nil {
		t.Errorf("Dock 引用 L0 不应带卡片/证据：%+v", last)
	}
}

func TestCosRTHumanOnlyScopeTimelineAndReceiptClose(t *testing.T) {
	if got := cosRTScopeText(cosRTScope{}); got != "未提供" {
		t.Errorf("空作用域应显示未提供：%q", got)
	}
	if got := cosRTScopeText(cosRTScope{Org: "运营中心", Site: "青岛站"}); got != "运营中心 · 青岛站" {
		t.Errorf("作用域拼接 = %q", got)
	}
	// 时间线倒序：最新在前
	st, _ := cosRTTestStore(t)
	st.OpenInbox()
	st.OpenWorkItem("WI-20270102-001")
	tt := cosRTTestRender(t, 900, 1600, func(c *ui.Context) { cosRTWorkItemDetailView(c, themeLightForTest(), st) })
	all := cosRTTextAll(tt)
	iLatest := strings.Index(all, "规则引擎：生成只读决策")
	iOldest := strings.Index(all, "报警规则：产生待卸超时报警")
	if iLatest < 0 || iOldest < 0 || iLatest > iOldest {
		t.Errorf("时间线应倒序（最新在前）：latest=%d oldest=%d", iLatest, iOldest)
	}

	// HUMAN_ONLY：即使 allowed_actions 带 open_approval 也不渲染审批按钮（只读回执可查看）
	wi := cosRTWorkItemVM{
		ID: "WI-HO", Type: "auto_dispatch_watch", Title: "自动调度监督（HUMAN_ONLY）", Source: "platform_event",
		Status: cosRTStatusAnalyzing, Priority: 2, HumanOnly: true, DataAsOf: "2027-01-02T02:10:00Z",
		AllowedActions: []string{"open_approval"}, ApprovalID: "APV-20270102-001",
		EvidenceCount: cosRTIntPtr(1),
	}
	stH := cosRTResetForTest(NewCosRTMockAdapter(), cosRTDefaultActor())
	stH.Detail = cosRTDetailState{Item: &wi}
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTWorkItemDetailView(c, themeLightForTest(), stH) })
	cosRTWantTexts(t, tt, "仅监督：该事项为 HUMAN_ONLY，不提供写入口。")
	if cosRTHasExact(tt, "打开审批") {
		t.Error("HUMAN_ONLY 不应渲染打开审批写入口")
	}

	// 回执抽屉点「关闭」：同帧使用快照不闪「尚无回执」，下一帧回收件箱
	stR, _ := cosRTTestStore(t)
	stR.OpenInbox()
	stR.OpenReceipt("RC-20270102-001")
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTOverlayView(c, themeLightForTest(), stR) })
	if err := tt.Click("关闭回执"); err != nil {
		t.Fatalf("click 关闭回执: %v", err)
	}
	// 点击同步清空回执并回收件箱；同帧用快照不闪「尚无回执」
	cosRTNotWantTexts(t, tt, "尚无回执")
	if stR.Receipt.Data != nil {
		t.Fatal("关闭后回执状态应清空")
	}
	cosRTWantTexts(t, tt, "统一工作收件箱")
	tt.Frame()
	cosRTNotWantTexts(t, tt, "尚无回执")
	cosRTWantTexts(t, tt, "统一工作收件箱")
}

// ---- M5：会话作用域绑定不能把刚打开的覆盖层/深链首帧重置 ----

type cosRTReadyAdapter struct{ *cosRTMockAdapter }

func (a *cosRTReadyAdapter) Ready() bool { return true }

func TestCosRTNativeOpenSurvivesFirstFrameAndScopeBind(t *testing.T) {
	m := NewCosRTMockAdapter()
	ad := &cosRTReadyAdapter{cosRTMockAdapter: m}
	st := cosRTResetForTest(ad, cosRTActor{}) // 类似原生桌面刚登录：SessionScope 尚为空
	oldEntry := cosRTRuntimeEntryOverride
	cosRTRuntimeEntryOverride = nil
	t.Cleanup(func() { cosRTRuntimeEntryOverride = oldEntry })
	replaced := cosRTHooks(t, "", nil) // 原生无 hash/query
	s := &cosPanel{client: &cosClient{userID: "U-1001", userName: "张三", role: "owner", tenant: "T-A"}}
	a := &App{}
	if !cosRTRuntimeEntryVisible() {
		t.Fatal("Ready adapter 入口应可见")
	}
	// 注意：这里不预先调用 cosRTBindSession —— cosRTOpenFromTopbar 必须自己先绑定作用域（M5）
	a.cosRTOpenFromTopbar(s)
	if !st.Open || st.Mode != "inbox" || !st.Inbox.Loaded || len(st.Inbox.Data) == 0 {
		t.Fatalf("打开后状态被重置/未加载：open=%v mode=%q loaded=%v data=%d", st.Open, st.Mode, st.Inbox.Loaded, len(st.Inbox.Data))
	}
	if st.SessionScope != "T-A|U-1001|owner|tenant" || st.Actor.UserID != "U-1001" {
		t.Fatalf("打开前未绑定会话作用域：scope=%q actor=%+v", st.SessionScope, st.Actor)
	}
	// 主壳下一帧：绑定（同作用域幂等）+ 深链同步（无 hash）不能退出覆盖层
	a.cosRTSyncDeepLink(s)
	if !st.Open || st.Mode != "inbox" || !st.Inbox.Loaded || len(st.Inbox.Data) == 0 {
		t.Fatalf("主壳下一帧重置了覆盖层：open=%v mode=%q loaded=%v", st.Open, st.Mode, st.Inbox.Loaded)
	}
	// 首帧渲染覆盖层：cosRTOverlay 内幂等 bind 不得清状态
	tt := cosRTTestRender(t, 900, 1200, func(c *ui.Context) { a.cosRTOverlay(c, s, themeLightForTest()) })
	if !st.Open || !st.Inbox.Loaded || len(st.Inbox.Data) == 0 {
		t.Fatalf("覆盖层首帧重置了状态：open=%v loaded=%v data=%d", st.Open, st.Inbox.Loaded, len(st.Inbox.Data))
	}
	cosRTWantTexts(t, tt, "统一工作收件箱", "待卸货超时：任务 DP-20270102-0001")
	// 再来一帧：无 hash 也能保持打开（原生桌面不会永久退出）
	a.cosRTSyncDeepLink(s)
	tt.Frame()
	cosRTWantTexts(t, tt, "统一工作收件箱", "待卸货超时：任务 DP-20270102-0001")
	_ = replaced
}

func TestCosRTDeepLinkFirstFrameAfterScopeBind(t *testing.T) {
	m := NewCosRTMockAdapter()
	ad := &cosRTReadyAdapter{cosRTMockAdapter: m}
	st := cosRTResetForTest(ad, cosRTActor{})
	oldEntry := cosRTRuntimeEntryOverride
	cosRTRuntimeEntryOverride = nil
	t.Cleanup(func() { cosRTRuntimeEntryOverride = oldEntry })
	_ = cosRTHooks(t, "#/approval/APV-20270102-001", nil)
	s := &cosPanel{client: &cosClient{userID: "U-1002", userName: "李四", role: "ops", tenant: "T-B"}}
	a := &App{}
	// 模拟主壳首帧：先绑定会话作用域（prev="" 首次绑定不清深链），再应用地址栏深链
	a.cosRTSyncDeepLink(s)
	if st.SessionScope != "T-B|U-1002|ops|tenant" {
		t.Fatalf("首帧未绑定作用域：%q", st.SessionScope)
	}
	if !st.Open || st.Approval.Data == nil || st.Approval.Data.ID != "APV-20270102-001" {
		t.Fatalf("深链首帧被清掉：open=%v ap=%+v", st.Open, st.Approval.Data)
	}
	// 首帧渲染覆盖层（cosRTOverlay 幂等 bind 同作用域）→ 审批卡仍在
	tt := cosRTTestRender(t, 900, 1200, func(c *ui.Context) { a.cosRTOverlay(c, s, themeLightForTest()) })
	if !st.Open || st.Approval.Data == nil || st.Approval.Data.ID != "APV-20270102-001" {
		t.Fatalf("深链首帧渲染被重置：open=%v ap=%+v", st.Open, st.Approval.Data)
	}
	cosRTWantTexts(t, tt, "审批卡", "确认卸货", "改什么")
	// 再一帧仍保持
	a.cosRTSyncDeepLink(s)
	tt.Frame()
	if !st.Open || st.Approval.Data == nil {
		t.Fatal("深链次帧丢失对象")
	}
	cosRTWantTexts(t, tt, "审批卡", "确认卸货")
}

func TestCosRTTenantSwitchClearsOldHashAndDoesNotReplay(t *testing.T) {
	m := NewCosRTMockAdapter()
	ad := &cosRTReadyAdapter{cosRTMockAdapter: m}
	st := cosRTResetForTest(ad, cosRTActor{})
	oldEntry := cosRTRuntimeEntryOverride
	cosRTRuntimeEntryOverride = nil
	t.Cleanup(func() { cosRTRuntimeEntryOverride = oldEntry })

	// 子场景 1：真实浏览器 replaceState 会清 hash → 切租户后旧 hash 清空、旧对象不重放、新链接可打开
	oldHash, oldQuery, oldReplace := cosWebHashHook, cosWebQueryHook, cosWebReplaceHashHook
	h := ""
	replaced := []string{}
	cosWebHashHook = func() string { return h }
	cosWebQueryHook = func(string) string { return "" }
	cosWebReplaceHashHook = func(x string) {
		replaced = append(replaced, x)
		if x == "" {
			h = ""
		} else {
			h = x
		}
	}
	t.Cleanup(func() { cosWebHashHook, cosWebQueryHook, cosWebReplaceHashHook = oldHash, oldQuery, oldReplace })
	sA := &cosPanel{client: &cosClient{userID: "U-1001", userName: "甲", role: "owner", tenant: "T-A"}}
	a := &App{}
	a.cosRTOpenFromTopbar(sA)
	if !st.Open || st.SessionScope != "T-A|U-1001|owner|tenant" {
		t.Fatalf("A 作用域打开失败：open=%v scope=%q", st.Open, st.SessionScope)
	}
	h = "#/work-item/WI-20270102-001"
	a.cosRTSyncDeepLink(sA)
	if st.Detail.Item == nil || st.Detail.Item.ID != "WI-20270102-001" {
		t.Fatalf("A 作用域打开工作项失败：%+v", st.Detail.Item)
	}
	// 切到 B 租户账号：作用域真变化 → 清旧 hash + 关覆盖层 + 不重放旧对象
	sB := &cosPanel{client: &cosClient{userID: "U-2001", userName: "乙", role: "ops", tenant: "T-B"}}
	replaced = nil
	a.cosRTSyncDeepLink(sB)
	if st.SessionScope != "T-B|U-2001|ops|tenant" || st.Actor.UserID != "U-2001" {
		t.Fatalf("切租户后作用域/actor 未更新：scope=%q actor=%+v", st.SessionScope, st.Actor)
	}
	if st.Open || st.Detail.Item != nil || st.Approval.Data != nil || st.Receipt.Data != nil {
		t.Fatalf("切租户后旧对象被重放：open=%v detail=%+v", st.Open, st.Detail.Item)
	}
	if h != "" {
		t.Fatalf("切租户后旧 hash 未清：%q", h)
	}
	if len(replaced) == 0 || replaced[len(replaced)-1] != "" {
		t.Fatalf("切租户应 replaceState 清 hash：%v", replaced)
	}
	// 新作用域的新深链仍可打开
	h = "#/approval/APV-20270102-001"
	a.cosRTSyncDeepLink(sB)
	if !st.Open || st.Approval.Data == nil || st.Approval.Data.ID != "APV-20270102-001" {
		t.Fatalf("新作用域新链接应可打开：open=%v ap=%+v", st.Open, st.Approval.Data)
	}

	// 子场景 2：若地址栏钩子未即时刷新（仍返回旧 hash），stale 守卫也不得在新作用域重放旧对象
	st2 := cosRTResetForTest(ad, cosRTActor{})
	h2 := "#/work-item/WI-20270102-001"
	cosWebHashHook = func() string { return h2 }
	cosWebReplaceHashHook = func(string) {} // 静态钩子：不清值
	a.cosRTSyncDeepLink(sA)
	if st2.Detail.Item == nil || st2.Detail.Item.ID != "WI-20270102-001" {
		t.Fatalf("A 作用域应打开旧对象（首次绑定合法）：%+v", st2.Detail.Item)
	}
	a.cosRTSyncDeepLink(sB)
	if st2.Open || st2.Detail.Item != nil {
		t.Fatalf("静态旧 hash 在新作用域被重放：open=%v detail=%+v", st2.Open, st2.Detail.Item)
	}
	if st2.ApplyURL() || st2.Open || st2.Detail.Item != nil {
		t.Fatal("旧 hash 残留时 ApplyURL 不应在新作用域重放")
	}
	// 新 hash 不同 → 允许并释放 stale 守卫
	h2 = "#/work-item/WI-20270102-002"
	a.cosRTSyncDeepLink(sB)
	if st2.Detail.Item == nil || st2.Detail.Item.ID != "WI-20270102-002" {
		t.Fatalf("新作用域新 hash 应可打开：%+v", st2.Detail.Item)
	}
}

// ---- N9：OpenReceipt 优先 adapter 最新状态（失败回退会话缓存并标注可能过期） ----

type cosRTCountingReceiptAdapter struct {
	*cosRTMockAdapter
	receiptReads int
	failReceipt  error
}

func (a *cosRTCountingReceiptAdapter) Receipt(id string) (*cosRTReceiptVM, error) {
	a.receiptReads++
	if a.failReceipt != nil {
		return nil, a.failReceipt
	}
	return a.cosRTMockAdapter.Receipt(id)
}

func TestCosRTReceiptPrefersFreshAdapterAndFallsBackToCache(t *testing.T) {
	m := NewCosRTMockAdapter()
	ad := &cosRTCountingReceiptAdapter{cosRTMockAdapter: m}
	st := cosRTResetForTest(ad, m.DefaultActor())
	// 首次读取 unknown → 写入会话缓存
	st.OpenReceipt("RC-20270102-002")
	if ad.receiptReads != 1 || st.Receipt.Data == nil || st.Receipt.Data.State != "unknown" {
		t.Fatalf("首读 unknown 失败：reads=%d data=%+v", ad.receiptReads, st.Receipt.Data)
	}
	if cached, ok := st.persisted["RC-20270102-002"]; !ok || cached.State != "unknown" {
		t.Fatalf("首读应写入会话缓存：%+v", cached)
	}
	// 后端状态推进 unknown → verified（模拟真实后端/对账后状态变化）
	if _, err := m.ReconcileReceipt("RC-20270102-002", m.DefaultActor()); err != nil {
		t.Fatal(err)
	}
	// 再次打开必须重读 adapter 拿最新状态，而不是命中旧缓存
	st.OpenReceipt("RC-20270102-002")
	if ad.receiptReads != 2 {
		t.Fatalf("OpenReceipt 命中缓存未调 adapter：reads=%d", ad.receiptReads)
	}
	if st.Receipt.Data == nil || st.Receipt.Data.State != "verified" {
		t.Fatalf("应显示最新 verified，而不是旧 unknown 缓存：%+v", st.Receipt.Data)
	}
	if cached := st.persisted["RC-20270102-002"]; cached.State != "verified" {
		t.Fatalf("缓存应随最新读取更新：%+v", cached)
	}
	// adapter 读取失败 → 回退会话缓存（不空白/不假最新），提示可能过期
	ad.failReceipt = errors.New("回执服务暂不可用")
	st.OpenReceipt("RC-20270102-002")
	if st.Receipt.Err != "" || st.Receipt.Data == nil {
		t.Fatalf("adapter 失败应回退缓存：err=%q data=%+v", st.Receipt.Err, st.Receipt.Data)
	}
	if st.Receipt.Data.State != "verified" {
		t.Fatalf("回退缓存状态 = %+v", st.Receipt.Data)
	}
	if !strings.Contains(st.receiptNote("RC-20270102-002"), "上次缓存") {
		t.Fatalf("回退缓存应标注可能过期：%q", st.receiptNote("RC-20270102-002"))
	}
	tt := cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTOverlayView(c, themeLightForTest(), st) })
	cosRTWantTexts(t, tt, "已回读（已验证）", "上次缓存", "可能已过期")
	// 无缓存 + adapter 失败 → 错误态（保留 retryID，不伪造回执）
	st.OpenReceipt("RC-NOT-CACHED")
	if st.Receipt.Err == "" || st.Receipt.Data != nil {
		t.Fatalf("无缓存失败应进错误态：err=%q data=%+v", st.Receipt.Err, st.Receipt.Data)
	}
	if st.ReceiptRetryID() != "RC-NOT-CACHED" {
		t.Fatalf("错误态 retryID 丢失：%q", st.ReceiptRetryID())
	}
}
