package app

// 统一 Runtime 共享壳（H-20270102-02）· 前端状态仓 + 适配器调用 + 深链/返回保留。
//
// 设计：
//   - 只持有前端视图状态（加载/错误/筛选/滚动/草稿/两击确认武装态）；业务事实一律来自 adapter；
//   - 不按租户写分支、不读租户 ID；mock 适配器默认启用（本地只读样例，未接后端）；
//   - 两击确认：第一次点击只武装（armed），不调用 adapter；第二次才提交；
//   - 写动作全部有权限/状态守卫（viewer/平台管理员/申请人本人/AI/过期/非 pending 拒绝）；
//   - 深链：#/work-item/:id、#/approval/:id、#/alert/:id、#/receipt/:id、#/work-inbox?筛选；
//     打开/关闭只改前端状态 + replaceState hash，不跳页；
//   - 返回保留筛选/滚动/草稿：列表状态从不因打开详情清空；滚动用 ScrollState 持久；
//   - 回执持久：审批/对账更新的回执写入 persisted，瞬态清空（模拟刷新）后仍可读回。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosRTSavedView struct {
	Name   string
	Filter cosRTInboxFilter
}

type cosRTRef struct {
	Kind string // task/vehicle/work_item/approval/alert/receipt
	ID   string
	Name string
}

type cosRTInboxState struct {
	Loading  bool
	Err      string
	Loaded   bool
	Data     []cosRTWorkItemVM
	Filter   cosRTInboxFilter
	Scroll   ui.ScrollState
	DataNote string
}

type cosRTDetailState struct {
	retryID     string
	Loading     bool
	Err         string
	Item        *cosRTWorkItemVM
	Decision    *cosRTDecisionVM
	DecisionErr string
	Receipt     *cosRTReceiptVM
	ReceiptErr  string
	Note        string
}

type cosRTApprovalState struct {
	retryID      string
	Loading      bool
	Err          string
	Data         *cosRTApprovalVM
	Receipt      *cosRTReceiptVM
	RejectOpen   bool
	RejectReason string
	Note         string
}

type cosRTReceiptState struct {
	retryID string
	Loading bool
	Err     string
	Data    *cosRTReceiptVM
	Note    string
	NoteID  string // 最近一次提示所属回执（审批/详情内嵌回执按 ID 取提示，避免串到其它回执）
}

type cosRTAlertState struct {
	Loading      bool
	Err          string
	Data         []cosRTAlertVM
	FocusID      string
	EvidenceOpen map[string]bool
	ActionOpen   map[string]string // id -> "ignore"/"close"
	Notes        map[string]string
	Reasons      map[string]string
	Note         string
}

type cosRTDashboardState struct {
	Loading bool
	Err     string
	Data    *cosRTDashboardVM
}

type cosRTAgentDockState struct {
	Open      bool
	ThreadID  string
	ScopeKey  string
	Reference *cosRTRef
	Input     string
	Messages  []cosRTAgentMessage
	// HostThread 由集成壳注入：非 nil 时直接渲染 cosWorkbenchThread 全链路（同一线程/同一 composer）。
	HostThread func(c *ui.Context, p *theme.Palette) bool
}

type cosRTStore struct {
	adapter      cosRuntimeAdapter
	Actor        cosRTActor
	SessionScope string // 租户+账号+岗位+来源（切换时重置会话态；空=本地未绑定）
	FilterMeta   cosRTFilterMeta

	Open            bool
	Mode            string // inbox / dashboard
	Inbox           cosRTInboxState
	Detail          cosRTDetailState
	Approval        cosRTApprovalState
	Receipt         cosRTReceiptState
	AlertOpen       bool
	Alerts          cosRTAlertState
	alertReasonPtrs map[string]*string
	Dash            cosRTDashboardState
	Dock            cosRTAgentDockState
	BreakerOpen     bool
	BreakerReason   string
	BreakerNote     string

	armed          map[string]bool
	savedViews     []cosRTSavedView
	persisted      map[string]cosRTReceiptVM
	appliedLink    string
	consumedQuery  string // 已消费的 ?open=&id= 原始 query（关闭/返回后不再重复打开）
	staleDeepLink  string // 作用域切换前的旧深链（新作用域不重放；URL 清空/换新链接后释放）
	lastSyncedHash string
	Note           string
	// OpenApprovalCenter 由集成壳注入：审批卡「去审批中心」入口（既有审批中心页面；非原地写动作）。
	OpenApprovalCenter func()
}

func newCosRTStore(adapter cosRuntimeAdapter, actor cosRTActor) *cosRTStore {
	if adapter == nil {
		adapter = NewCosRTMockAdapter()
	}
	dk := cosRTDockThreadKey(actor)
	return &cosRTStore{
		adapter:   adapter,
		Actor:     actor,
		Inbox:     cosRTInboxState{Filter: cosRTInboxFilter{Tab: cosRTTabTodo}.Normalized()},
		Alerts:    cosRTAlertState{EvidenceOpen: map[string]bool{}, ActionOpen: map[string]string{}, Notes: map[string]string{}, Reasons: map[string]string{}},
		Dock:      cosRTAgentDockState{ScopeKey: dk, ThreadID: dk},
		armed:     map[string]bool{},
		persisted: map[string]cosRTReceiptVM{},
	}
}

// cosRTDockThreadKey 常驻侧栏线程/草稿键按账号+角色派生（不再用固定线程键；切换账号/租户由 SetSessionScope 重置）。
func cosRTDockThreadKey(actor cosRTActor) string {
	u := strings.TrimSpace(actor.UserID)
	if u == "" {
		u = "anonymous"
	}
	r := strings.TrimSpace(actor.Role)
	if r == "" {
		r = "none"
	}
	return "dock:" + u + ":" + r
}

var cosRTSt *cosRTStore

// cosRTEnsure 取（首次创建）全局统一壳状态仓（本地 mock 适配器；不写真实后端）。
// 真实 adapter 接好后由集成壳调用 SetSessionScope 注入登录会话 actor/租户作用域。
func cosRTEnsure() *cosRTStore {
	if cosRTSt == nil {
		ad := NewCosRTMockAdapter()
		cosRTSt = newCosRTStore(ad, ad.DefaultActor())
	}
	return cosRTSt
}

// SetSessionScope 绑定/切换登录会话作用域（租户+账号+岗位+来源）与 actor：
// 作用域变化时重置所有会话态（列表/详情/草稿/保存视图/持久回执/消息/深链消费），不串租户/账号；
// actor 仅用于前端呈现与 mock，真实授权始终由服务端按登录会话硬校验。
func (st *cosRTStore) SetSessionScope(scopeKey string, actor cosRTActor) {
	if st == nil {
		return
	}
	scopeKey = strings.TrimSpace(scopeKey)
	if scopeKey == st.SessionScope {
		st.Actor = actor
		return
	}
	prev := st.SessionScope
	// 作用域真变化（非首次绑定）：记下旧地址栏深链，清旧 hash 再关覆盖层，避免新租户作用域重放旧对象 ID。
	oldDeep := ""
	if prev != "" {
		if h := strings.TrimSpace(cosWebURLHash()); h != "" {
			if _, ok := cosRTDeepLinkParse(h); ok {
				oldDeep = h
			}
		}
		if oldDeep == "" {
			open := strings.TrimSpace(cosWebURLQuery("open"))
			id := strings.TrimSpace(cosWebURLQuery("id"))
			if open != "" {
				raw := "?open=" + open
				if id != "" {
					raw += "&id=" + id
				}
				if _, ok := cosRTDeepLinkParse(raw); ok {
					oldDeep = raw
				}
			}
		}
	}
	ad := st.adapter
	fresh := newCosRTStore(ad, actor)
	fresh.SessionScope = scopeKey
	dk := "dock:" + scopeKey + ":" + cosRTDockThreadKey(actor)
	fresh.Dock.ScopeKey = dk
	fresh.Dock.ThreadID = dk
	*st = *fresh
	if prev != "" {
		st.staleDeepLink = oldDeep
		st.lastSyncedHash = ""
		cosWebReplaceHash("") // 只 replaceState 清 hash/query，不导航
	}
}

// cosRTResetForTest 测试用：重建全局状态仓（不触碰真实 home/网络）。
func cosRTResetForTest(adapter cosRuntimeAdapter, actor cosRTActor) *cosRTStore {
	st := newCosRTStore(adapter, actor)
	cosRTSt = st
	return st
}

func (st *cosRTStore) AdapterName() string {
	if st == nil || st.adapter == nil {
		return ""
	}
	return st.adapter.Name()
}

// AdapterReady 是否已接真实后端（mock/占位 remote 均为 false → 入口默认隐藏）。
func (st *cosRTStore) AdapterReady() bool {
	return st != nil && st.adapter != nil && st.adapter.Ready()
}

// SourceNote 数据来源说明：mock 明说本地只读样例，避免把样例当真数据。
func (st *cosRTStore) SourceNote() string {
	if st != nil && st.AdapterName() == "mock" {
		return "本地只读样例（未接后端聚合）；不代表真实业务数据"
	}
	if st != nil && st.AdapterName() == "remote" {
		return "统一 Runtime 后端（只读查询）"
	}
	return "数据源未提供"
}

// ---- 收件箱 ----

func (st *cosRTStore) LoadInbox() {
	st.Inbox.Loading = true
	st.Inbox.Err = ""
	items, err := st.adapter.WorkItems()
	if err != nil {
		st.Inbox.Loading = false
		st.Inbox.Err = err.Error()
		return
	}
	st.Inbox.Loading = false
	st.Inbox.Loaded = true
	st.Inbox.Data = items
	st.FilterMeta = st.adapter.FilterMeta()
	if strings.TrimSpace(st.Inbox.Filter.Tab) == "" {
		st.Inbox.Filter.Tab = cosRTTabTodo
	}
}

func (st *cosRTStore) OpenInbox() {
	st.Open = true
	st.Mode = "inbox"
	st.Detail = cosRTDetailState{}
	st.Approval = cosRTApprovalState{}
	st.Receipt = cosRTReceiptState{}
	st.AlertOpen = false
	if !st.Inbox.Loaded && !st.Inbox.Loading {
		st.LoadInbox()
	}
	st.syncHash()
}

func (st *cosRTStore) SetFilter(f cosRTInboxFilter) {
	st.Inbox.Filter = f.Normalized()
	st.syncHash()
}

func (st *cosRTStore) SetTab(tab string) {
	f := st.Inbox.Filter
	f.Tab = tab
	f.View = ""
	st.Inbox.Filter = f.Normalized()
	st.syncHash()
}

func (st *cosRTStore) ClearFilters() {
	f := st.Inbox.Filter
	f.City, f.Type, f.Priority, f.Source, f.Owner, f.Overdue, f.Query, f.View = "", "", "", "", "", "", "", ""
	st.Inbox.Filter = f.Normalized()
	st.syncHash()
}

func (st *cosRTStore) SaveCurrentView() string {
	name := fmt.Sprintf("我的视图 %d", len(st.savedViews)+1)
	st.savedViews = append(st.savedViews, cosRTSavedView{Name: name, Filter: st.Inbox.Filter.Normalized()})
	return name
}

func (st *cosRTStore) ApplySavedView(idx int) {
	if idx < 0 || idx >= len(st.savedViews) {
		return
	}
	st.Inbox.Filter = st.savedViews[idx].Filter.Normalized()
	st.Inbox.Filter.View = st.savedViews[idx].Name
	st.syncHash()
}

func (st *cosRTStore) SavedViews() []cosRTSavedView {
	return append([]cosRTSavedView(nil), st.savedViews...)
}

// ---- WorkItem 详情 ----

func (st *cosRTStore) OpenWorkItem(id string) {
	st.Open = true
	st.Mode = "inbox"
	st.Detail = cosRTDetailState{Loading: true, retryID: id}
	st.Approval = cosRTApprovalState{}
	st.Receipt = cosRTReceiptState{}
	st.AlertOpen = false
	w, err := st.adapter.WorkItem(id)
	if err != nil {
		st.Detail.Loading = false
		st.Detail.Err = err.Error()
		st.syncHash()
		return
	}
	if !cosRTInboxEligible(*w) {
		// L0 静默项只留审计，不经收件箱/深链/Dock 打开详情（不在收件箱暴露）。
		st.Detail.Loading = false
		st.Detail.Err = "L0 静默项不进收件箱，仅审计可查"
		st.syncHash()
		return
	}
	st.Detail.Item = w
	if w.DecisionID != "" {
		d, derr := st.adapter.Decision(w.DecisionID)
		if derr != nil {
			st.Detail.DecisionErr = derr.Error()
		} else {
			st.Detail.Decision = d
		}
	}
	if w.ReceiptID != "" {
		// 优先 adapter 最新回执（状态会推进 executing→verified）；失败才回退会话缓存（可能过期）。
		if r, rerr := st.adapter.Receipt(w.ReceiptID); rerr == nil && r != nil {
			st.Detail.Receipt = r
			st.persisted[r.ID] = *r // 会话缓存：内嵌回执可被只读对账/重试命中
		} else if rc, ok := st.persisted[w.ReceiptID]; ok {
			r := rc
			st.Detail.Receipt = &r
		}
	}
	st.Detail.Loading = false
	if st.Dock.Reference == nil || st.Dock.Reference.Kind == "work_item" {
		st.Dock.Reference = &cosRTRef{Kind: "work_item", ID: w.ID, Name: w.Title}
	}
	st.syncHash()
}

func (st *cosRTStore) CloseWorkItem() {
	st.Detail = cosRTDetailState{}
	st.syncHash()
}

// ---- 审批 ----

func (st *cosRTStore) OpenApproval(id string) {
	st.Open = true
	st.Mode = "inbox"
	st.Detail = cosRTDetailState{}
	st.Receipt = cosRTReceiptState{}
	st.AlertOpen = false
	st.Approval = cosRTApprovalState{Loading: true, retryID: id}
	delete(st.armed, "approve:"+id)
	delete(st.armed, "reject:"+id)
	ap, err := st.adapter.Approval(id)
	if err != nil {
		st.Approval.Loading = false
		st.Approval.Err = err.Error()
		st.syncHash()
		return
	}
	st.Approval.Data = ap
	st.Approval.Loading = false
	if ap.ReceiptID != "" {
		// 优先 adapter 最新回执（状态会推进）；失败才回退会话缓存。
		if r, rerr := st.adapter.Receipt(ap.ReceiptID); rerr == nil && r != nil {
			st.Approval.Receipt = r
			st.persisted[r.ID] = *r // 会话缓存：内嵌回执可被只读对账命中
		} else if rc, ok := st.persisted[ap.ReceiptID]; ok {
			r := rc
			st.Approval.Receipt = &r
		}
	}
	st.Dock.Reference = &cosRTRef{Kind: "approval", ID: ap.ID, Name: ap.ActionLabelZH + " · " + ap.Change.Whom}
	st.syncHash()
}

func (st *cosRTStore) CloseApproval() {
	st.Approval = cosRTApprovalState{}
	st.syncHash()
}

func (st *cosRTStore) SubmitDecisionTwoClick(decisionID string) {
	if st.Detail.Decision == nil || st.Detail.Decision.ID != decisionID {
		st.Detail.Note = "当前没有可提交的决策草稿"
		return
	}
	d := *st.Detail.Decision
	pa := d.ProposedAction
	if pa == nil || !pa.DraftOnly {
		st.Detail.Note = "当前结论没有可提交的动作草稿"
		return
	}
	if !pa.Wired {
		st.Detail.Note = "仅建议：该动作尚未接写口，未写源端"
		return
	}
	if st.Actor.Viewer || st.Actor.PlatformDrill || !cosRTActorCanWrite(st.Actor) {
		st.Detail.Note = cosRTReadonlyNote(st.Actor)
		return
	}
	key := "submit:" + decisionID
	if !st.armed[key] {
		st.armed[key] = true
		target := strings.TrimSpace(pa.TargetLabel)
		if target == "" {
			target = "目标对象"
		}
		st.Detail.Note = "再次点击确认提交审批：" + pa.ActionLabelZH + " · " + target + "（提交后需另一位有审批权限的人审批）"
		return
	}
	delete(st.armed, key)
	ap, err := st.adapter.SubmitProposal(decisionID, st.Actor)
	if err != nil {
		st.Detail.Note = "提交审批未完成：" + err.Error()
		return
	}
	cp := ap
	st.Approval = cosRTApprovalState{Data: &cp, Note: "已提交审批：等待另一位有审批权限的人处理（申请人不可自批）"}
	st.Detail = cosRTDetailState{}
	st.Dock.Reference = &cosRTRef{Kind: "approval", ID: ap.ID, Name: ap.ActionLabelZH + " · " + ap.Change.Whom}
	// 刷新列表，让同一工作项状态从待办变为待审批（真实数据源同样回读）。
	if items, err := st.adapter.WorkItems(); err == nil {
		st.Inbox.Data = items
	}
	st.syncHash()
}

// ApprovalApproveClick 两击确认批准：第一击只武装；第二击调用服务端。
func (st *cosRTStore) ApprovalApproveClick() {
	ap := st.Approval.Data
	if ap == nil {
		return
	}
	a := *ap
	if ok, why := cosRTApprovalCanAct(st.Actor, a, "approve"); !ok {
		st.Approval.Note = why
		delete(st.armed, "approve:"+a.ID)
		return
	}
	key := "approve:" + a.ID
	if !st.armed[key] {
		st.armed[key] = true
		st.Approval.Note = "再次点击确认批准：" + a.ActionLabelZH + " · " + a.Change.Whom + "（批准后由服务端执行并回读；外部写不可回滚）"
		return
	}
	delete(st.armed, key)
	out, rc, err := st.adapter.DecideApproval(a.ID, "approve", "", st.Actor)
	if err != nil {
		st.Approval.Note = "批准未完成：" + err.Error()
		return
	}
	st.Approval.Data = &out
	st.Approval.RejectOpen = false
	st.Approval.RejectReason = ""
	if rc != nil {
		st.Approval.Receipt = rc
		st.persisted[rc.ID] = *rc
	}
	switch out.H23State {
	case "confirmed":
		st.Approval.Note = "已批准并回读确认：已看到回执（外部写不可回滚，如误写需在源平台人工修复）"
	case "unknown_reconcile":
		st.Approval.Note = "已提交执行：结果待核验（未确认成功），请在回执中只读对账，切勿重复提交"
	case "failed_readback", "failed_rejected":
		st.Approval.Note = "执行失败：" + cosRTH23StateLabel(out.H23State) + "；请查看回执与下一步"
	default:
		st.Approval.Note = "已提交审批决定，当前状态：" + out.StatusLabelZH()
	}
	if items, err := st.adapter.WorkItems(); err == nil {
		st.Inbox.Data = items
	}
}

func (st *cosRTStore) ApprovalRejectOpen() {
	if st.Approval.Data == nil {
		return
	}
	if ok, why := cosRTApprovalCanAct(st.Actor, *st.Approval.Data, "reject"); !ok {
		st.Approval.Note = why
		return
	}
	st.Approval.RejectOpen = true
	st.Approval.Note = ""
}

func (st *cosRTStore) ApprovalRejectCancel() {
	st.Approval.RejectOpen = false
	st.Approval.Note = ""
	delete(st.armed, "reject:"+st.approvalID())
}

func (st *cosRTStore) approvalID() string {
	if st.Approval.Data != nil {
		return st.Approval.Data.ID
	}
	return ""
}

// ApprovalRejectClick 驳回：必须填写中文原因 + 两击确认。
func (st *cosRTStore) ApprovalRejectClick() {
	ap := st.Approval.Data
	if ap == nil {
		return
	}
	a := *ap
	if ok, why := cosRTApprovalCanAct(st.Actor, a, "reject"); !ok {
		st.Approval.Note = why
		return
	}
	reason := strings.TrimSpace(st.Approval.RejectReason)
	if reason == "" {
		st.Approval.RejectOpen = true
		st.Approval.Note = "驳回必须填写中文原因"
		return
	}
	key := "reject:" + a.ID
	if !st.armed[key] {
		st.armed[key] = true
		st.Approval.Note = "再次点击确认驳回：原因「" + reason + "」（不会调用平台，申请将变为已驳回）"
		return
	}
	delete(st.armed, key)
	out, _, err := st.adapter.DecideApproval(a.ID, "reject", reason, st.Actor)
	if err != nil {
		st.Approval.Note = "驳回未完成：" + err.Error()
		return
	}
	st.Approval.Data = &out
	st.Approval.RejectOpen = false
	st.Approval.Note = "已驳回：原因已记录（未调用平台写口）"
	if items, err := st.adapter.WorkItems(); err == nil {
		st.Inbox.Data = items
	}
}

// ---- 回执 ----

func (st *cosRTStore) OpenReceipt(id string) {
	st.Open = true
	st.Mode = "inbox"
	st.Detail = cosRTDetailState{}
	st.Approval = cosRTApprovalState{}
	st.AlertOpen = false
	st.Receipt = cosRTReceiptState{Loading: true, retryID: id}
	// 优先 adapter 最新回执（真实后端状态会推进 executing→verified）；失败才回退会话缓存并标注可能过期。
	rc, err := st.adapter.Receipt(id)
	if err == nil && rc != nil {
		st.Receipt.Loading = false
		st.Receipt.Data = rc
		st.persisted[rc.ID] = *rc
		st.syncHash()
		return
	}
	if err == nil {
		err = fmt.Errorf("回执服务未返回内容")
	}
	if cached, ok := st.persisted[id]; ok {
		cp := cached
		st.Receipt.Loading = false
		st.Receipt.Data = &cp
		st.SetReceiptNote(id, "读取最新回执失败，显示上次缓存（可能已过期）："+err.Error())
		st.syncHash()
		return
	}
	st.Receipt.Loading = false
	st.Receipt.Err = err.Error()
	st.syncHash()
}

// SetReceiptNote 记录回执相关提示并标明所属回执 ID（抽屉/审批/详情内嵌卡片都按 ID 取）。
func (st *cosRTStore) SetReceiptNote(id, msg string) {
	st.Receipt.Note = msg
	st.Receipt.NoteID = strings.TrimSpace(id)
}

// receiptNote 当前回执提示：仅当 NoteID 为空或匹配该回执 ID 时返回（不串到别的回执）。
func (st *cosRTStore) receiptNote(id string) string {
	if st == nil {
		return ""
	}
	if st.Receipt.NoteID != "" && strings.TrimSpace(id) != "" && st.Receipt.NoteID != strings.TrimSpace(id) {
		return ""
	}
	return st.Receipt.Note
}

// findReceiptForReconcile 回执对账查找顺序：抽屉回执 → 会话持久缓存 → 审批内嵌 → 详情内嵌。
func (st *cosRTStore) findReceiptForReconcile(id string) *cosRTReceiptVM {
	id = strings.TrimSpace(id)
	if st.Receipt.Data != nil && st.Receipt.Data.ID == id {
		return st.Receipt.Data
	}
	if r, ok := st.persisted[id]; ok {
		cp := r
		return &cp
	}
	if st.Approval.Receipt != nil && st.Approval.Receipt.ID == id {
		return st.Approval.Receipt
	}
	if st.Detail.Receipt != nil && st.Detail.Receipt.ID == id {
		return st.Detail.Receipt
	}
	return nil
}

func (st *cosRTStore) CloseReceipt() {
	st.Receipt = cosRTReceiptState{}
	st.syncHash()
}

func (st *cosRTStore) ReconcileReceiptTwoClick(id string) {
	id = strings.TrimSpace(id)
	rc := st.findReceiptForReconcile(id)
	if rc == nil {
		st.SetReceiptNote(id, "当前没有可对账的回执")
		return
	}
	key := "reconcile:" + id
	if !st.armed[key] {
		// 对账是只读核验，不是重发写；一次确认说明即可（仍不盲重试）。
		st.armed[key] = true
		st.SetReceiptNote(id, "再次点击确认执行只读对账：只查询平台与事件，不会二次调用写口")
		return
	}
	delete(st.armed, key)
	if st.Actor.Viewer || st.Actor.PlatformDrill || !cosRTActorCanWrite(st.Actor) {
		st.SetReceiptNote(id, cosRTReadonlyNote(st.Actor))
		return
	}
	out, err := st.adapter.ReconcileReceipt(id, st.Actor)
	if err != nil {
		st.SetReceiptNote(id, "对账未完成："+err.Error())
		return
	}
	st.persisted[out.ID] = out
	cp := out
	if st.Receipt.Data != nil && st.Receipt.Data.ID == out.ID {
		st.Receipt.Data = &cp
	}
	if st.Approval.Data != nil && st.Approval.Data.ReceiptID == out.ID {
		st.Approval.Receipt = &cp
	}
	if st.Approval.Receipt != nil && st.Approval.Receipt.ID == out.ID {
		st.Approval.Receipt = &cp
	}
	if st.Detail.Receipt != nil && st.Detail.Receipt.ID == out.ID {
		st.Detail.Receipt = &cp
	}
	if st.Receipt.NoteID == "" || st.Receipt.NoteID == out.ID {
		st.SetReceiptNote(out.ID, "只读对账完成：未二次调用平台写口")
	}
}

// ReloadTransient 模拟应用刷新：清空列表/详情/审批/回执内存态与武装态；
// 保留本地保存的视图、草稿，以及已回执的持久副本（重载后可读回）。
func (st *cosRTStore) ReloadTransient() {
	st.Inbox.Loaded = false
	st.Inbox.Data = nil
	st.Inbox.Err = ""
	st.Detail = cosRTDetailState{}
	st.Approval = cosRTApprovalState{}
	st.Receipt = cosRTReceiptState{}
	st.AlertOpen = false
	st.Alerts.Loading = false
	st.Alerts.Data = nil
	st.Alerts.FocusID = ""
	st.Dash = cosRTDashboardState{}
	st.armed = map[string]bool{}
}

// ---- 报警 ----

func (st *cosRTStore) LoadAlerts() {
	st.Alerts.Loading = true
	st.Alerts.Err = ""
	list, err := st.adapter.Alerts()
	if err != nil {
		st.Alerts.Loading = false
		st.Alerts.Err = err.Error()
		return
	}
	st.Alerts.Loading = false
	st.Alerts.Data = list
	if st.Alerts.EvidenceOpen == nil {
		st.Alerts.EvidenceOpen = map[string]bool{}
	}
	if st.Alerts.Notes == nil {
		st.Alerts.Notes = map[string]string{}
	}
	if st.Alerts.Reasons == nil {
		st.Alerts.Reasons = map[string]string{}
	}
	if st.Alerts.ActionOpen == nil {
		st.Alerts.ActionOpen = map[string]string{}
	}
}

func (st *cosRTStore) OpenAlerts(focusID string) {
	st.Open = true
	st.Mode = "inbox"
	st.Detail = cosRTDetailState{}
	st.Approval = cosRTApprovalState{}
	st.Receipt = cosRTReceiptState{}
	st.AlertOpen = true
	st.Alerts.FocusID = strings.TrimSpace(focusID)
	if !st.Alerts.Loading && st.Alerts.Data == nil {
		st.LoadAlerts()
	}
	st.syncHash()
}

func (st *cosRTStore) CloseAlerts() {
	st.AlertOpen = false
	st.Alerts.FocusID = ""
	st.Alerts.Note = ""
	st.syncHash()
}

func (st *cosRTStore) AlertToggleEvidence(id string) {
	if st.Alerts.EvidenceOpen == nil {
		st.Alerts.EvidenceOpen = map[string]bool{}
	}
	st.Alerts.EvidenceOpen[id] = !st.Alerts.EvidenceOpen[id]
}

func (st *cosRTStore) AlertReason(id string) *string {
	if st.Alerts.Reasons == nil {
		st.Alerts.Reasons = map[string]string{}
	}
	// 返回可写指针（map 值不能直接取址）：通过临时字段 + 回写不便，改用外部 map 指针表。
	if st.alertReasonPtrs == nil {
		st.alertReasonPtrs = map[string]*string{}
	}
	if p, ok := st.alertReasonPtrs[id]; ok {
		return p
	}
	v := st.Alerts.Reasons[id]
	p := &v
	st.alertReasonPtrs[id] = p
	return p
}

// AlertTap UI 两击确认：ack/escalate/to_workitem 第一击只武装并说明后果，第二击才调用 adapter；
// ignore/close 走原因输入 + 确认按钮（AlertOpenAction/AlertAction 既有流程）。
func (st *cosRTStore) AlertTap(id, action string) {
	if action == "ignore" || action == "close" {
		if st.Alerts.ActionOpen[id] == action {
			st.AlertAction(id, action)
		} else {
			st.AlertOpenAction(id, action)
		}
		return
	}
	if st.Actor.Viewer || st.Actor.PlatformDrill || !cosRTActorCanWrite(st.Actor) {
		note := cosRTReadonlyNote(st.Actor)
		st.Alerts.Notes[id] = note
		st.Alerts.Note = note
		return
	}
	key := "alert-tap:" + id + ":" + action
	if !st.armed[key] {
		st.armed[key] = true
		verb := map[string]string{"ack": "确认报警", "escalate": "升级", "to_workitem": "转工作项"}[action]
		if verb == "" {
			verb = "该操作"
		}
		msg := "再次点击" + verb + "：结果会写入本租户台账/审计（不直接写源平台）"
		if action == "to_workitem" {
			msg = "再次点击转工作项：按 fingerprint 去重，已有工作项只关联不重复建单"
		}
		st.Alerts.Notes[id] = msg
		st.Alerts.Note = msg
		return
	}
	delete(st.armed, key)
	st.AlertAction(id, action)
}

func (st *cosRTStore) alertTapped(id, action string) bool {
	return st != nil && st.armed["alert-tap:"+id+":"+action]
}

// AlertOpenAction 忽略/关单前先展开原因输入（不直接提交）。
func (st *cosRTStore) AlertOpenAction(id, action string) {
	if st.Actor.Viewer || st.Actor.PlatformDrill || !cosRTActorCanWrite(st.Actor) {
		st.Alerts.Notes[id] = cosRTReadonlyNote(st.Actor)
		st.Alerts.Note = st.Alerts.Notes[id]
		return
	}
	if st.Alerts.ActionOpen == nil {
		st.Alerts.ActionOpen = map[string]string{}
	}
	if st.Alerts.ActionOpen[id] == action {
		return
	}
	st.Alerts.ActionOpen[id] = action
	if action == "close" {
		st.Alerts.Notes[id] = "关单须填写结论（含恢复依据/证据）；填写后点「确认关单」"
	} else {
		st.Alerts.Notes[id] = "忽略须填写原因；填写后点「确认忽略」"
	}
}

func (st *cosRTStore) AlertAction(id, action string) {
	a := st.findAlert(id)
	if a == nil {
		st.Alerts.Note = "未找到该报警（可能已恢复或不在当前范围）"
		return
	}
	if st.Actor.Viewer || st.Actor.PlatformDrill || !cosRTActorCanWrite(st.Actor) {
		note := cosRTReadonlyNote(st.Actor)
		st.Alerts.Notes[id] = note
		st.Alerts.Note = note
		return
	}
	note := ""
	if action == "ignore" || action == "close" {
		if p := st.alertReasonPtrs[id]; p != nil {
			note = strings.TrimSpace(*p)
		} else {
			note = strings.TrimSpace(st.Alerts.Reasons[id])
		}
		if note == "" {
			msg := "忽略报警必须填写原因"
			if action == "close" {
				msg = "关单必须填写结论（含证据 / 恢复依据）"
			}
			st.Alerts.Notes[id] = msg
			st.Alerts.Note = msg
			return
		}
	}
	out, wi, err := st.adapter.AlertAct(id, action, note, st.Actor)
	if err != nil {
		st.Alerts.Notes[id] = "操作未完成：" + err.Error()
		st.Alerts.Note = st.Alerts.Notes[id]
		return
	}
	st.replaceAlert(out)
	if wi != nil {
		st.upsertWorkItem(*wi)
	}
	var msg string
	switch action {
	case "ack":
		msg = "已确认该报警"
	case "ignore":
		msg = "已忽略（原因已留痕）"
	case "escalate":
		msg = "已升级（等待负责人接管）"
	case "close":
		msg = "已关单（结论文本已留痕）"
	case "to_workitem":
		if out.WorkItemID != "" {
			// 去重：已有工作项只关联，不重复建单。
			msg = "该报警已关联工作项 " + out.WorkItemID + "（未重复建单），可点「去处理」打开同一工作项"
		}
	}
	st.Alerts.Notes[id] = msg
	st.Alerts.Note = msg
	if p := st.alertReasonPtrs[id]; p != nil && action != "to_workitem" {
		*p = ""
		delete(st.Alerts.Reasons, id)
	}
	if st.Alerts.ActionOpen != nil {
		delete(st.Alerts.ActionOpen, id)
	}
}

func (st *cosRTStore) findAlert(id string) *cosRTAlertVM {
	for i := range st.Alerts.Data {
		if st.Alerts.Data[i].ID == id {
			return &st.Alerts.Data[i]
		}
	}
	return nil
}

func (st *cosRTStore) replaceAlert(a cosRTAlertVM) {
	for i := range st.Alerts.Data {
		if st.Alerts.Data[i].ID == a.ID {
			st.Alerts.Data[i] = a
			return
		}
	}
	st.Alerts.Data = append(st.Alerts.Data, a)
}

func (st *cosRTStore) upsertWorkItem(w cosRTWorkItemVM) {
	for i := range st.Inbox.Data {
		if st.Inbox.Data[i].ID == w.ID {
			st.Inbox.Data[i] = w
			return
		}
	}
	st.Inbox.Data = append(st.Inbox.Data, w)
}

// ---- 看板 ----

func (st *cosRTStore) OpenDashboard() {
	st.Open = true
	st.Mode = "dashboard"
	st.Detail = cosRTDetailState{}
	st.Approval = cosRTApprovalState{}
	st.Receipt = cosRTReceiptState{}
	st.AlertOpen = false
	st.Dash.Loading = true
	st.Dash.Err = ""
	d, err := st.adapter.Dashboard()
	if err != nil {
		st.Dash.Loading = false
		st.Dash.Err = err.Error()
		return
	}
	st.Dash.Loading = false
	st.Dash.Data = d
}

func (st *cosRTStore) DashboardDrill(tab string) {
	st.Open = true
	st.Mode = "inbox"
	st.Detail = cosRTDetailState{}
	st.Approval = cosRTApprovalState{}
	st.Receipt = cosRTReceiptState{}
	st.AlertOpen = false
	if !st.Inbox.Loaded && !st.Inbox.Loading {
		st.LoadInbox()
	}
	st.Inbox.Filter = cosRTInboxFilter{Tab: tab}.Normalized()
	st.syncHash()
}

func (st *cosRTStore) OpenInboxTab(tab string) {
	st.Open = true
	st.Mode = "inbox"
	if !st.Inbox.Loaded && !st.Inbox.Loading {
		st.LoadInbox()
	}
	st.Inbox.Filter = cosRTInboxFilter{Tab: tab}.Normalized()
	st.syncHash()
}

// ---- 熔断 / 一键停用 ----

func (st *cosRTStore) BreakerOpenConfirm() {
	st.BreakerOpen = true
	st.BreakerNote = ""
}

func (st *cosRTStore) BreakerCancel() {
	st.BreakerOpen = false
	st.BreakerNote = ""
	delete(st.armed, "breaker:trip")
}

func (st *cosRTStore) BreakerTripClick() {
	if st.Actor.Viewer || st.Actor.PlatformDrill || !cosRTActorCanWrite(st.Actor) {
		st.BreakerNote = cosRTReadonlyNote(st.Actor)
		return
	}
	reason := strings.TrimSpace(st.BreakerReason)
	if reason == "" {
		st.BreakerNote = "停用/熔断必须填写原因"
		return
	}
	if !st.armed["breaker:trip"] {
		st.armed["breaker:trip"] = true
		st.BreakerNote = "再次点击确认停用（熔断）：立即阻断写动作并转只读；原因「" + reason + "」"
		return
	}
	delete(st.armed, "breaker:trip")
	if err := st.adapter.BreakerTrip(reason, st.Actor); err != nil {
		st.BreakerNote = "停用未完成：" + err.Error()
		return
	}
	st.BreakerOpen = false
	st.BreakerReason = ""
	st.BreakerNote = ""
	msg := "已触发一键停用（熔断）：写动作转只读，重置需 owner 填写原因"
	st.Note = msg
	// 可见反馈：给当前回执（抽屉内嵌/详情内嵌）或审批卡写提示，卡片内会渲染。
	if st.Receipt.Data != nil {
		st.SetReceiptNote(st.Receipt.Data.ID, msg)
	}
	if st.Approval.Receipt != nil {
		st.SetReceiptNote(st.Approval.Receipt.ID, msg)
	}
	if st.Detail.Receipt != nil {
		st.SetReceiptNote(st.Detail.Receipt.ID, msg)
	}
	if st.Approval.Data != nil {
		st.Approval.Note = msg
	}
	if d, err := st.adapter.Dashboard(); err == nil {
		st.Dash.Data = d
	}
}

// ---- 常驻对话侧栏 ----

func (st *cosRTStore) DockToggle() {
	st.Dock.Open = !st.Dock.Open
}

func (st *cosRTStore) DockClose() { st.Dock.Open = false }

func (st *cosRTStore) DockSetReference(kind, id, name string) {
	st.Dock.Reference = &cosRTRef{Kind: kind, ID: id, Name: name}
}

func (st *cosRTStore) DockClearReference() {
	st.Dock.Reference = nil
}

func (st *cosRTStore) DockDraftKey() string {
	return "dock:" + st.Dock.ThreadID
}

// DockSubmit 常驻侧栏发送：写请求只拒答指引（不调任何写口、不创建审批）；
// 只读问题仅在找到可引用证据时回答（带 [E#]/来源/数据截至），否则明确「无证据不编」。
func (st *cosRTStore) DockSubmit() {
	text := strings.TrimSpace(st.Dock.Input)
	if text == "" {
		return
	}
	st.Dock.Messages = append(st.Dock.Messages, cosRTAgentMessage{Role: "user", Text: text})
	st.Dock.Input = ""
	if cosRTDockLooksLikeWrite(text) {
		st.Dock.Messages = append(st.Dock.Messages, cosRTAgentMessage{
			Role: "assistant", Text: cosRTDockRefusalText(), Refusal: true, Code: "READONLY_FORBIDDEN",
		})
		return
	}
	// 只读取证回答：只引用已授权/已加载对象的真实字段。
	st.Dock.Messages = append(st.Dock.Messages, st.dockAnswer(text))
}

func (st *cosRTStore) dockAnswer(text string) cosRTAgentMessage {
	ref := st.Dock.Reference
	if ref == nil {
		return cosRTAgentMessage{Role: "assistant", Text: cosRTDockNoEvidenceText(), Refusal: true, Code: "INSUFFICIENT_EVIDENCE"}
	}
	switch ref.Kind {
	case "work_item":
		var w *cosRTWorkItemVM
		if st.Detail.Item != nil && st.Detail.Item.ID == ref.ID && cosRTInboxEligible(*st.Detail.Item) {
			w = st.Detail.Item
		} else {
			for i := range st.Inbox.Data {
				if st.Inbox.Data[i].ID == ref.ID && cosRTInboxEligible(st.Inbox.Data[i]) {
					x := st.Inbox.Data[i]
					w = &x
					break
				}
			}
			if w == nil {
				if x, err := st.adapter.WorkItem(ref.ID); err == nil && cosRTInboxEligible(*x) {
					w = x
				}
			}
		}
		if w == nil {
			return cosRTAgentMessage{Role: "assistant", Text: cosRTDockNoEvidenceText(), Refusal: true, Code: "INSUFFICIENT_EVIDENCE"}
		}
		if len(w.EvidenceRefs) == 0 {
			msg := "工作项 " + w.ID + "（" + w.TypeLabelZH() + "，" + w.StatusLabelZH() + "）：" + w.NextStep() + "。当前没有可引用的证据（待补），不编造数字。"
			return cosRTAgentMessage{Role: "assistant", Text: msg, AsOf: cosRTFormatAsOf(w.DataAsOf, w.DataAsOfBasis), Refusal: true, Code: "INSUFFICIENT_EVIDENCE"}
		}
		ev := w.EvidenceRefs[0]
		msg := "依据工作项 " + w.ID + "（" + w.TypeLabelZH() + "，" + w.StatusLabelZH() + "）：" + w.NextStep() +
			" 证据 [E1] 来自" + cosRTEvidenceSourceLabel(ev.Source) + "，数据截至 " + cosRTFormatAsOf(w.DataAsOf, w.DataAsOfBasis) + "；详见工作项证据链。"
		return cosRTAgentMessage{
			Role: "assistant", Text: msg, EvidenceRefs: w.EvidenceRefs,
			SourceLabel: cosRTEvidenceSourceLabel(ev.Source), AsOf: cosRTFormatAsOf(w.DataAsOf, w.DataAsOfBasis),
			WorkItem: w,
		}
	case "approval":
		var ap *cosRTApprovalVM
		if st.Approval.Data != nil && st.Approval.Data.ID == ref.ID {
			ap = st.Approval.Data
		} else if a, err := st.adapter.Approval(ref.ID); err == nil {
			ap = a
		}
		if ap == nil {
			return cosRTAgentMessage{Role: "assistant", Text: cosRTDockNoEvidenceText(), Refusal: true, Code: "INSUFFICIENT_EVIDENCE"}
		}
		msg := "审批 " + ap.ID + "（" + ap.ActionLabelZH + "）：" + ap.StatusLabelZH() + "。改什么：" + ap.Change.What + "；申请人 " + cosRTPartyName(ap.RequesterName, ap.RequesterID, ap.RequesterKind) + "。数据截至 " + cosRTFormatAsOf(ap.DataAsOf, "") + "。"
		if len(ap.EvidenceRefs) == 0 {
			msg += " 当前没有可引用的证据（待补），不编造数字。"
			return cosRTAgentMessage{Role: "assistant", Text: msg, Refusal: true, Code: "INSUFFICIENT_EVIDENCE", Approval: ap}
		}
		ev := ap.EvidenceRefs[0]
		return cosRTAgentMessage{Role: "assistant", Text: msg + " 证据 [E1] 来自" + cosRTEvidenceSourceLabel(ev.Source) + "。",
			EvidenceRefs: ap.EvidenceRefs, SourceLabel: cosRTEvidenceSourceLabel(ev.Source),
			AsOf: cosRTFormatAsOf(ap.DataAsOf, ""), Approval: ap}
	case "receipt":
		var rc *cosRTReceiptVM
		if st.Receipt.Data != nil && st.Receipt.Data.ID == ref.ID {
			rc = st.Receipt.Data
		} else if r, err := st.adapter.Receipt(ref.ID); err == nil && r != nil {
			rc = r
		} else if r, ok := st.persisted[ref.ID]; ok {
			rc = &r
		}
		if rc == nil {
			return cosRTAgentMessage{Role: "assistant", Text: cosRTDockNoEvidenceText(), Refusal: true, Code: "INSUFFICIENT_EVIDENCE"}
		}
		msg := "回执 " + rc.ID + "（" + rc.ActionLabelZH + "）：" + cosRTReceiptStateLabel(rc.State) + "。" + rc.MessageZH
		return cosRTAgentMessage{Role: "assistant", Text: msg, AsOf: cosRTFormatAsOf(rc.UpdatedAt, ""), Receipt: rc, Refusal: rc.State != "verified"}
	default:
		return cosRTAgentMessage{Role: "assistant", Text: cosRTDockNoEvidenceText(), Refusal: true, Code: "INSUFFICIENT_EVIDENCE"}
	}
}

// ---- 深链 / URL hash ----

func (st *cosRTStore) currentDeepLink() cosRTDeepLink {
	switch {
	case st.Detail.Item != nil:
		return cosRTDeepLink{Kind: "workitem", ID: st.Detail.Item.ID}
	case st.Approval.Data != nil:
		return cosRTDeepLink{Kind: "approval", ID: st.Approval.Data.ID}
	case st.Receipt.Data != nil:
		return cosRTDeepLink{Kind: "receipt", ID: st.Receipt.Data.ID}
	case st.AlertOpen:
		return cosRTDeepLink{Kind: "alert", ID: st.Alerts.FocusID}
	case st.Open && st.Mode == "inbox":
		return cosRTDeepLink{Kind: "inbox", Filter: st.Inbox.Filter}
	}
	return cosRTDeepLink{}
}

// syncHash 只 replaceState 当前 hash（不整页导航、不清空页面）。
func (st *cosRTStore) syncHash() {
	h := st.currentDeepLink().Hash()
	if h == st.lastSyncedHash {
		return
	}
	st.lastSyncedHash = h
	cosWebReplaceHash(h)
}

// ApplyDeepLink 深链入口：只切前端状态（打开抽屉/列表筛选），不跳页、不刷新。
func (st *cosRTStore) ApplyDeepLink(raw string) bool {
	link, ok := cosRTDeepLinkParse(raw)
	if !ok {
		return false
	}
	st.appliedLink = strings.TrimSpace(raw)
	switch link.Kind {
	case "inbox":
		st.Open = true
		st.Mode = "inbox"
		st.Detail = cosRTDetailState{}
		st.Approval = cosRTApprovalState{}
		st.Receipt = cosRTReceiptState{}
		st.AlertOpen = false
		if !st.Inbox.Loaded {
			st.LoadInbox()
		}
		st.Inbox.Filter = link.Filter.Normalized()
		st.syncHash()
		return true
	case "workitem":
		if !st.Inbox.Loaded {
			st.LoadInbox()
		}
		st.OpenWorkItem(link.ID)
		return true
	case "approval":
		if !st.Inbox.Loaded {
			st.LoadInbox()
		}
		st.OpenApproval(link.ID)
		return true
	case "alert":
		if !st.Inbox.Loaded {
			st.LoadInbox()
		}
		st.OpenAlerts(link.ID)
		return true
	case "receipt":
		if !st.Inbox.Loaded {
			st.LoadInbox()
		}
		st.OpenReceipt(link.ID)
		return true
	}
	return false
}

// ApplyURL 从 Web 地址栏（#hash 或 ?open=&id=）读取并应用深链；返回是否应用。
// ?open=&id= query 只消费一次：记录 consumedQuery，关闭/返回后同一 query 不再自动重开（直到 query 变化）。
func (st *cosRTStore) ApplyURL() bool {
	raw := ""
	fromQuery := false
	if h := strings.TrimSpace(cosWebURLHash()); h != "" {
		if _, ok := cosRTDeepLinkParse(h); ok {
			raw = h
		}
	}
	if raw == "" {
		open := strings.TrimSpace(cosWebURLQuery("open"))
		id := strings.TrimSpace(cosWebURLQuery("id"))
		if open != "" {
			if id != "" {
				raw = "?open=" + open + "&id=" + id
			} else {
				raw = "?open=" + open
			}
			// 筛选参数也带上（?open=runtime 时）
			if open == "runtime" || open == "work-inbox" || open == "inbox" {
				f := cosRTInboxFilterFromValues(func(k string) string { return cosWebURLQuery(k) })
				raw = "#/work-inbox?" + cosRTInboxFilterQuery(f)
			}
			if _, ok := cosRTDeepLinkParse(raw); ok {
				fromQuery = true
			}
		}
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		st.staleDeepLink = "" // URL 已清空（浏览器 replaceState 生效）：释放旧作用域深链守卫
		return false
	}
	if st.staleDeepLink != "" {
		if raw == st.staleDeepLink {
			// 作用域切换后旧深链仍在地址栏（如钩子/浏览器尚未刷新）：不重放旧租户对象 ID
			return false
		}
		st.staleDeepLink = ""
	}
	if fromQuery && raw == st.consumedQuery {
		return false
	}
	if raw == st.appliedLink {
		return false
	}
	ok := st.ApplyDeepLink(raw)
	if ok && fromQuery {
		st.consumedQuery = raw
		st.appliedLink = raw
	}
	return ok
}

// CloseOverlay 关闭统一壳覆盖层，回到来源页原位置（筛选/滚动/草稿保留）。
func (st *cosRTStore) CloseOverlay() {
	st.Open = false
	st.Mode = "inbox"
	st.Detail = cosRTDetailState{}
	st.Approval = cosRTApprovalState{}
	st.Receipt = cosRTReceiptState{}
	st.AlertOpen = false
	st.Alerts.FocusID = ""
	st.appliedLink = ""
	st.syncHash()
}

// CloseObject 关闭对象抽屉，回到收件箱（筛选/滚动不变）。
func (st *cosRTStore) CloseObject() {
	st.Detail = cosRTDetailState{}
	st.Approval = cosRTApprovalState{}
	st.Receipt = cosRTReceiptState{}
	st.AlertOpen = false
	st.Alerts.FocusID = ""
	st.syncHash()
}

// BackToInbox 返回收件箱列表（若在看板/报警抽屉也切回）。
func (st *cosRTStore) BackToInbox() {
	st.Mode = "inbox"
	st.CloseObject()
}
