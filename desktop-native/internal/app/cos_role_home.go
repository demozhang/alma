package app

// COS 岗位首页「我的工作」（cos_role_home.go）：非 owner 岗位在工作台分区
// （cosSecWorkbench）看到的首页——【订单任务闭环台】（创始人 2026-12-30 原型 v1 确认）：
//
// agent + 人协调跟踪订单任务到闭单是根本目的；本页不是展示/解释页，是可操作的任务台：
//
//	① 待你处理·拍板：当前步骤是人的 manual/审批且归当前账号的任务——待批审批
//	   （批准/驳回）+ 我名下可推进流程（确认并推进）+ R5 数据质量卡（平台无补录口 →
//	   「已核对并通知 IT」，等盛包数据运维在源端 WayLink 补名回读；2026-12-30 起流程看板可先登记客户名）。
//	② Agent 跟进中：我名下进行中但当前步骤无人工动作（等源端回读/等别人）——显示
//	   等谁/等什么/多久；可 @催办（发 #订单·履约，人点才发）。
//	③ 已回读闭单：只认源端回读关单（关闭原因/时间，只读）。
//
// 每张任务卡：源单号（Order.OrderNo；内部 ObjectID 仅行号副注）+ 客户/商品 →
// 问题短名 + 关键参数 chips（从命中规则的 sample.status/reason 解析，拿不到不编）→
// 谁做什么（一句短动作）→ 真实按钮（确认并推进/催办/批准/驳回/复制单号/看详情）。
// 点卡片进任务详情：单号+问题+状态 → chips → 下一步 → 真实按钮 → 折叠
// 「原因、规则口径与催办记录」→【智能体团队】会话（人机交接时间线）/ 开始（按流程
// 步骤：Agent 已做/轮到你/待回读 + 开始团队会话）/ 团队（专家在做什么/等什么/已完成）。
// Agent 巡检报告、规则长解释、流程步骤、催办记录全部降为详情/折叠证据，不铺首屏。
//
// 过滤口径：审批用 cosWbApprovalVisible（过期排除 + cosCanDecideApproval 分工判定）；
// 异常按岗位规则 cosWorkRuleForRole；流程 workflows?mine=true 拉回后必须再用
// cosBoardMineMatch(in, uid, email) 前端兜底（staging/prod 新版服务端过滤、本地 8010
// 旧版回全量），不猜文字 owner。写口全部复用既有 helper：cosDecide（批准/驳回）、
// cosBoardAdvance（确认并推进）、cosBoardPostMessage+提及面板（催办/通知）、
// cosOrderMonitorSelect（看单详情）。
//
// 首屏只拉这三块数据（approval-settings / approvals / alerts / workflows?mine=true）。
// 无人车/非盛包租户：alerts 与 workflows 是盛包插件专属数据源，后端 404（「当前租户
// 没有该数据源」）按空列表静默降级为三栏中性空态，不显示红字/假重试（创始人 2026-12-30：
// 给无人车没关系的错误不要显示）；真实 5xx/网络/权限错误仍中文错误+重试。
// 只改本文件与 cos_role_home_test.go。

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosRoleHomeContent 工作台分区按岗位分流（底座契约，cos_sections.go cosMainShell 调用）。
func (a *App) cosRoleHomeContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	switch cosRoleProfileOf(s) {
	case cosProfileOwner:
		// 原型 v1：owner 的「我的工作」默认也进订单任务台三栏；保留「全局工作台」页签（审批/待办/
		// 提及的全局视图不丢）。平台管理员仍直接进全局工作台。
		st := cosRoleHomeGet()
		tab := strings.TrimSpace(st.ownerTab)
		if tab == "" {
			tab = "tasks"
		}
		ui.Column(c).Key("cos-owner-home").FillWidth().Grow(1).MinHeight(0).Children(func() {
			cosIATabBar(c, s, p, "rh-owner", tab, []cosIATab{
				{"tasks", "订单任务"}, {"global", "全局工作台"},
			}, func(id string) { st.ownerTab = id })
			if tab == "global" {
				a.cosWorkbenchContent(c, s, p)
			} else {
				a.cosMyWorkHomeContent(c, s, p)
			}
		})
	case cosProfilePlatform:
		a.cosWorkbenchContent(c, s, p)
	default:
		a.cosMyWorkHomeContent(c, s, p)
	}
}

// ---- 页面状态（包级单例；只存本页数据，不碰 cosMyWorkSt）----

type cosRoleHomeData struct {
	Pending []cosApproval  // 租户全量待批（渲染时按分工过滤）
	Alerts  []cosAlertRule // 租户全量报警（渲染时按岗位规则过滤）
	Flows   *cosBoardResp  // workflows?mine=true 原始响应（渲染时按账号+岗位过滤）
}

// cosRoleHomeSessionEntry 会话时间线一条（人机交接）。
type cosRoleHomeSessionEntry struct {
	At   string
	Who  string
	Text string
	Tone string // agent | human | done | wait
}

type cosRoleHomeState struct {
	sig       string // 数据属于哪个租户+账号（换租户/换账号重拉）
	loading   bool
	err       string // 三块全失败时的整页错误（部分失败只进对应块的错误行）
	data      *cosRoleHomeData
	apprErr   string            // 待批审批块错误
	alertsErr string            // 本岗异常块错误
	flowsErr  string            // 待推进流程块错误
	dirty     bool              // 置位后下次 ensure 重拉（去处理离开本页时置位，回来能看到最新状态）
	advBusy   map[string]bool   // 推进中的流程实例 id
	advErr    map[string]string // 推进失败的流程实例 id → 错误
	decBusy   map[string]bool   // 审批处理中（批准/驳回防重复提交）
	// 上一轮成功拉到的报警快照（「已不命中」对比基线；换租户/账号清空，拉取失败保留旧基线不误报）。
	prevAlerts []cosAlertRule
	// 任务详情：选中的卡（"flow:<id>" / "ap:<id>" / "r5"）+ 团队 tab。
	selected string
	teamTab  string // session | start | team
	ownerTab string // owner 的「我的工作」页签：tasks(默认) | global(全局工作台)
	// 本地动作记录（人点确认/推进/催办/批准后追加到会话时间线；刷新重拉后保留本页记忆）。
	sessionLog map[string][]cosRoleHomeSessionEntry
	// R5 已核对并通知 IT（本地记忆：点过后本页移到「等源端回读」；刷新后回到待处理，如实不冒充持久化）。
	r5Notified   bool
	r5NotifiedAt time.Time
	r5Busy       bool
	r5Err        string
}

var cosRoleHomeSt *cosRoleHomeState

// cosRoleHomeBusy 「我的工作」首屏取数在途（原子标志，供可用性探针让路：
// 2026-12-30 实测探针并发时 alerts 由 2.7s 拖到 5.9s，整页 8.5s；让路后 ~5s）。
var cosRoleHomeBusy atomic.Bool

func cosRoleHomeGet() *cosRoleHomeState {
	if cosRoleHomeSt == nil {
		cosRoleHomeSt = &cosRoleHomeState{
			advBusy: map[string]bool{}, advErr: map[string]string{},
			decBusy:    map[string]bool{},
			sessionLog: map[string][]cosRoleHomeSessionEntry{},
		}
	}
	return cosRoleHomeSt
}

// cosRoleHomeLog 追加一条本页会话记录（人点动作后）。
func cosRoleHomeLog(st *cosRoleHomeState, id, who, text string) {
	if st.sessionLog == nil {
		st.sessionLog = map[string][]cosRoleHomeSessionEntry{}
	}
	st.sessionLog[id] = append(st.sessionLog[id], cosRoleHomeSessionEntry{
		At: cosalertsTime(time.Now().Format(time.RFC3339)), Who: who, Text: text, Tone: "human",
	})
}

// ---- 拉取（幂等；只在首次进入/换租户/换账号/刷新/dirty 时拉）----

func (a *App) cosRoleHomeEnsure(s *cosPanel) {
	st := cosRoleHomeGet()
	if s == nil || s.client == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	uid, _, role, _, _ := s.client.myIdentity()
	sig := cur + "|" + uid + "|" + role
	if st.loading || (st.sig == sig && !st.dirty &&
		(st.data != nil || st.err != "" || st.apprErr != "" || st.alertsErr != "" || st.flowsErr != "")) {
		return
	}
	if st.sig != sig {
		// 换租户/换账号：报警基线、R5 本页记忆、会话时间线与选中态全部重来，避免上一账号的痕迹。
		st.prevAlerts = nil
		st.sessionLog = map[string][]cosRoleHomeSessionEntry{}
		st.r5Notified, st.r5NotifiedAt, st.r5Busy, st.r5Err = false, time.Time{}, false, ""
		st.selected, st.teamTab = "", ""
		st.ownerTab = ""
		st.advBusy, st.advErr = map[string]bool{}, map[string]string{}
		st.decBusy = map[string]bool{}
	}
	st.loading, st.err, st.sig, st.dirty = true, "", sig, false
	st.apprErr, st.alertsErr, st.flowsErr = "", "", ""
	cosRoleHomeBusy.Store(true)
	go func() {
		defer cosRoleHomeBusy.Store(false)
		data, apprErr, alertsErr, flowsErr := s.client.cosRoleHomePull()
		if a.cosAuthGone(s, apprErr) || a.cosAuthGone(s, alertsErr) || a.cosAuthGone(s, flowsErr) {
			return // 阶段三：401 自愈回登录页
		}
		a.cosMutateState(s, func() {
			if cur2, _ := s.client.tenantInfo(); cur2 != cur {
				return // 租户守卫：切走后旧结果不回写
			}
			st.loading = false
			st.data = data
			if data.Alerts != nil {
				st.prevAlerts = append([]cosAlertRule(nil), data.Alerts...)
			}
			if apprErr != nil {
				st.apprErr = apprErr.Error()
			}
			if alertsErr != nil {
				st.alertsErr = alertsErr.Error()
			}
			if flowsErr != nil {
				st.flowsErr = flowsErr.Error()
			}
			if data.Pending == nil && data.Alerts == nil && data.Flows == nil {
				st.err = "审批、异常与流程数据都拉取失败，请重试"
			}
		})
	}()
}

// cosRoleHomeQuietErr 判定该数据源错误是否应按「当前租户没有该数据源」静默降级为空：
// 只认明确语义——*cosHTTPError 404 且文案是「当前租户没有…数据源/插件专属」（如
// 「当前租户没有「流程看板」数据源（盛包插件专属）」）。网络/5xx/403 权限等其他错误
// 一律不吞（真实故障仍显示中文错误+重试）。纯函数，测试靶。
// 刻意不用 cosAvail 探针缓存：探针在首屏取数完成后才发（延迟 1.5s+让路），且其 hidden
// 含 403 派生——吞 403 违反「权限错误仍显示」口径；这两个端点的 404 本身就只可能是
// 插件/数据源不存在，语义已足够明确。
func cosRoleHomeQuietErr(err error) bool {
	if err == nil {
		return false
	}
	var he *cosHTTPError
	if !errors.As(err, &he) || he.Status != 404 {
		return false
	}
	return cosHumanTenantUnavailable(he.Msg)
}

// cosRoleHomeQuietErrText 文本版（委托小节状态只存了 error 文案，无类型）：只认
// 「当前租户没有…数据源」语义（如「当前租户没有委托数据源」）；「拉取失败（HTTP 5xx）」/
// 网络错/权限错不含该语义，不吞。纯函数，测试靶。
func cosRoleHomeQuietErrText(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.Contains(raw, "当前租户没有") {
		return false
	}
	return cosHumanTenantUnavailable(raw)
}

// cosRoleHomePull 并发拉本页数据（2026-12-30 性能：原顺序链 settings→pending→alerts→
// workflows，首屏 ~13.5s；四块互不依赖——审批设置只在渲染过滤时读，数据齐了才用——
// 并发后首屏 = 最慢单请求（实测 1.5~3s）。各 goroutine 只写自己的字段，WaitGroup 汇合。
func (c *cosClient) cosRoleHomePull() (d *cosRoleHomeData, apprErr, alertsErr, flowsErr error) {
	d = &cosRoleHomeData{}
	var wg sync.WaitGroup
	wg.Add(4)
	go func() {
		defer wg.Done()
		c.fetchApprovalSettings()
	}()
	go func() {
		defer wg.Done()
		if p, err := c.pending(); err == nil {
			d.Pending = p
		} else {
			apprErr = err
		}
	}()
	go func() {
		defer wg.Done()
		if al, err := c.cosAlerts(); err == nil && al != nil {
			d.Alerts = al.Alerts
		} else if err != nil {
			if cosRoleHomeQuietErr(err) {
				// 当前租户没有「报警与通知」数据源（盛包插件专属）：按空列表静默降级，
				// 不设置错误——三栏正常渲染中性空态，不显示无关红字/假重试。
				d.Alerts = []cosAlertRule{}
				return
			}
			alertsErr = err
		}
	}()
	go func() {
		defer wg.Done()
		if mine, err := c.cosWorkflowsMine(200); err == nil {
			d.Flows = mine
		} else if err != nil {
			if cosRoleHomeQuietErr(err) {
				// 当前租户没有「流程看板」数据源（盛包插件专属）：按空看板静默降级。
				d.Flows = &cosBoardResp{}
				return
			}
			flowsErr = err
		}
	}()
	wg.Wait()
	return d, apprErr, alertsErr, flowsErr
}

// cosRoleHomeRefresh 「刷新」/各块「重试」共用：用 dirty 触发重拉，不清 sig。
// 2026-12-30 审阅 P1：原先 st.sig="" 会被 cosRoleHomeEnsure 当成换账号，清掉
// selected/sessionLog/r5Notified/advBusy/decBusy，导致详情页点推进/批准后跳回三栏、
// 在途审批防重入失效。dirty 只重拉数据、保留本页身份与选中态。
func (a *App) cosRoleHomeRefresh(s *cosPanel) {
	a.cosWorkbenchRefresh(s)
	st := cosRoleHomeGet()
	st.dirty = true
	a.cosRoleHomeEnsure(s)
}

// ---- 过滤口径（纯函数，测试靶）----

func cosRoleHomeApprovalsSplit(pending []cosApproval, s *cosPanel, now time.Time) (mine, others []cosApproval) {
	for i := range pending {
		ap := &pending[i]
		if cosWbApprovalVisible(s, ap, now) {
			mine = append(mine, *ap)
		} else {
			others = append(others, *ap)
		}
	}
	return mine, others
}

func cosRoleHomeAlertsFor(alerts []cosAlertRule, roleLabel string) []cosAlertRule {
	out := make([]cosAlertRule, 0, len(alerts))
	for _, r := range alerts {
		if cosWorkRuleForRole(r.Rule, roleLabel) {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		si, sj := cosSeverityRank(out[i].Severity), cosSeverityRank(out[j].Severity)
		if si != sj {
			return si < sj
		}
		return out[i].Count > out[j].Count
	})
	return out
}

func cosRoleHomeRuleHint(roleLabel string) string {
	if rules, ok := cosWorkRoleRules[cosWorkRoleAlias(roleLabel)]; ok && len(rules) > 0 {
		return "按岗位职责过滤：" + roleLabel + " → " + strings.Join(rules, "/")
	}
	return "岗位未配置规则映射，显示全部异常"
}

// cosRoleHomeFlowView 流程过滤结果（三栏口径）。
type cosRoleHomeFlowView struct {
	Action         []cosBoardInstance // 待你处理：我名下 · 本岗规则内 · in_progress 且可推进
	Waiting        []cosBoardInstance // Agent 跟进中：我名下 · 本岗规则内 · in_progress 但无人工步
	Closed         []cosBoardInstance // 已回读闭单：我名下 · 本岗规则内 · 关单且关闭原因是源端回读
	OtherClosed    int                // 我名下关单但非源端回读（不认闭环，只如实计数）
	MineTotal      int                // 我名下流程总数
	MineInProgress int                // 我名下进行中流程数
}

// cosRoleHomeReadbackClosed 是否源端回读闭单：已关单且关闭原因含「回读/源端」；
// 关闭原因缺失不算（只认源端回读，不猜）。纯函数，测试靶。
func cosRoleHomeReadbackClosed(in cosBoardInstance) bool {
	if in.Status == "in_progress" {
		return false
	}
	reason := strings.TrimSpace(in.CloseReasonLabel + " " + in.CloseReason)
	return strings.Contains(reason, "回读") || strings.Contains(reason, "源端")
}

// cosRoleHomeFlows 流程过滤（前端兜底）+ 三栏分组。
func cosRoleHomeFlows(insts []cosBoardInstance, uid, email, roleLabel string) cosRoleHomeFlowView {
	var v cosRoleHomeFlowView
	mine := make([]cosBoardInstance, 0, len(insts))
	for _, in := range insts {
		if !cosBoardMineMatch(in, uid, email) {
			continue
		}
		v.MineTotal++
		if in.Status == "in_progress" {
			v.MineInProgress++
		}
		if cosWorkRuleForRole(in.RuleID, roleLabel) {
			mine = append(mine, in)
		}
	}
	for _, in := range mine {
		switch {
		case in.Status == "in_progress" && in.CanAdvance:
			v.Action = append(v.Action, in)
		case in.Status == "in_progress":
			v.Waiting = append(v.Waiting, in)
		case cosRoleHomeReadbackClosed(in):
			v.Closed = append(v.Closed, in)
		default:
			v.OtherClosed++
		}
	}
	sort.SliceStable(v.Waiting, func(i, j int) bool {
		ti, ei := time.Parse(time.RFC3339, strings.TrimSpace(v.Waiting[i].UpdatedAt))
		tj, ej := time.Parse(time.RFC3339, strings.TrimSpace(v.Waiting[j].UpdatedAt))
		if ei != nil || ej != nil {
			return false
		}
		return ti.After(tj)
	})
	sort.SliceStable(v.Closed, func(i, j int) bool {
		ti, ei := time.Parse(time.RFC3339, strings.TrimSpace(v.Closed[i].ClosedAt))
		tj, ej := time.Parse(time.RFC3339, strings.TrimSpace(v.Closed[j].ClosedAt))
		if ei != nil || ej != nil {
			return false
		}
		return ti.After(tj)
	})
	return v
}

// cosRoleHomeFlowCard 流程卡基础字段（三栏共用；纯函数，测试靶）。
// 单号口径（创始人钉死）：订单规则用 Order.OrderNo（不用内部 ObjectID）；非订单对象
// （R12 应收 / R14 客户 / R15 对账行）ObjectID 即业务单号才可用。
type cosRoleHomeFlowCard struct {
	Name       string // 流程名（空则 RuleID，再空「流程」）
	OrderNo    string // 源单号（Order.OrderNo | 非订单对象 ObjectID | 未关联单号）
	RowNote    string // 内部行号副注（ObjectID 与源单号不同才显示）
	Detail     string // 客户 · 商品 · 业务日 · 当前步骤 · 状态 · 更新时间
	Owner      string // 负责人（owner_account.display_name | owner 文本）
	WaitText   string // 等待多久（UpdatedAt 距今，解析不了为空）
	ClosedText string // 闭环文案：关闭原因 + 关单时间
}

func cosRoleHomeFlowCardOf(in cosBoardInstance, now time.Time) cosRoleHomeFlowCard {
	var fc cosRoleHomeFlowCard
	fc.Name = strings.TrimSpace(cosHumanWorkbenchText(in.WorkflowName))
	if fc.Name == "" {
		fc.Name = strings.TrimSpace(in.RuleID)
	}
	if fc.Name == "" {
		fc.Name = "流程"
	}
	fc.OrderNo = ""
	if in.Order != nil {
		fc.OrderNo = strings.TrimSpace(in.Order.OrderNo)
	}
	if fc.OrderNo == "" && !cosRuleHasOrderRows(in.RuleID) && strings.TrimSpace(in.RuleID) != "" {
		fc.OrderNo = strings.TrimSpace(in.ObjectID)
	}
	if fc.OrderNo == "" {
		fc.OrderNo = "未关联单号"
	}
	if oid := strings.TrimSpace(in.ObjectID); oid != "" && oid != fc.OrderNo && in.Order != nil {
		fc.RowNote = "行号 " + oid // 内部行号仅副注
	}
	detail := []string{}
	if in.Order != nil {
		for _, v := range []string{in.Order.Customer, in.Order.Goods, in.Order.BusinessDate} {
			if s := strings.TrimSpace(v); s != "" {
				detail = append(detail, s)
			}
		}
	}
	step := strings.TrimSpace(cosHumanWorkbenchText(in.CurrentStepName))
	if step == "" {
		step = strings.TrimSpace(in.CurrentStep)
	}
	if step != "" {
		detail = append(detail, step)
	}
	if lbl := strings.TrimSpace(cosHumanWorkbenchText(in.StatusLabel)); lbl != "" {
		detail = append(detail, lbl)
	}
	if ts := strings.TrimSpace(cosalertsTime(in.UpdatedAt)); ts != "" {
		detail = append(detail, "更新于 "+ts)
	}
	fc.Detail = strings.Join(detail, " · ")
	fc.Owner = strings.TrimSpace(in.Owner)
	if in.OwnerAccount != nil {
		if d := strings.TrimSpace(in.OwnerAccount.DisplayName); d != "" {
			fc.Owner = d
		}
	}
	if t, err := time.Parse(time.RFC3339, strings.TrimSpace(in.UpdatedAt)); err == nil {
		if m := int(now.Sub(t).Minutes()); m > 0 {
			fc.WaitText = cosAgeLabel(m)
		}
	}
	if in.Status != "in_progress" {
		parts := []string{}
		if lbl := strings.TrimSpace(cosHumanWorkbenchText(in.CloseReasonLabel)); lbl != "" {
			parts = append(parts, lbl)
		} else if r := strings.TrimSpace(cosHumanWorkbenchText(in.CloseReason)); r != "" {
			parts = append(parts, r)
		}
		if ts := strings.TrimSpace(cosalertsTime(in.ClosedAt)); ts != "" {
			parts = append(parts, "关单于 "+ts)
		}
		fc.ClosedText = strings.Join(parts, " · ")
	}
	return fc
}

func cosRoleHomeNotHit(prev, cur []cosAlertRule) []cosAlertRule {
	curSet := map[string]bool{}
	for _, r := range cur {
		curSet[r.Rule] = true
	}
	out := make([]cosAlertRule, 0)
	for _, r := range prev {
		if !curSet[r.Rule] {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		si, sj := cosSeverityRank(out[i].Severity), cosSeverityRank(out[j].Severity)
		if si != sj {
			return si < sj
		}
		return out[i].Count > out[j].Count
	})
	return out
}

// cosRoleHomeApprovalSubject 审批「对象/单号」。纯函数，测试靶。
func cosRoleHomeApprovalSubject(ap cosApproval) string {
	for _, k := range []string{"order_no", "platform_task_no", "task_no", "external_id"} {
		if v := cosApprovalStr(ap.Payload, k); v != "" {
			return "单号 " + v
		}
		p := ap.params()
		if v := cosApprovalStr(p, k); v != "" {
			return "单号 " + v
		}
	}
	if p := ap.params(); p != nil {
		if list, ok := p["task_nos"].([]any); ok && len(list) > 0 {
			first := strings.TrimSpace(fmt.Sprintf("%v", list[0]))
			if first != "" {
				if len(list) > 1 {
					return fmt.Sprintf("单号 %s 等 %d 张", first, len(list))
				}
				return "单号 " + first
			}
		}
	}
	switch {
	case ap.Action == "shengbao.purge_objects":
		return fmt.Sprintf("对象：清理待删除订单快照 %d 条", cosPurgeCount(ap))
	case strings.Contains(ap.Action, "swap"):
		return "对象：整组换车（车牌见标题）"
	case strings.Contains(ap.Action, "backfill") || strings.Contains(ap.Action, "reconcile"),
		strings.Contains(ap.Action, "align_day"):
		return "对象：对账补漏/对齐（条数与业务日见摘要）"
	}
	if v := cosApprovalStr(ap.Payload, "object_id", "object_type"); v != "" {
		return "对象：" + v
	}
	return ""
}

func cosRoleHomeApprovalCount(ap cosApproval) int {
	if n, ok := cosApprovalNum(ap.Payload, "count"); ok {
		return int(n)
	}
	if s, ok := ap.Payload["summary"].(map[string]any); ok {
		for _, k := range []string{"eligible_count", "task_count", "total_count"} {
			if n, ok := cosApprovalNum(s, k); ok {
				return int(n)
			}
		}
	}
	if ids, ok := ap.Payload["external_ids"].([]any); ok {
		return len(ids)
	}
	return 0
}

func cosRoleHomeApprovalWhat(ap cosApproval) string {
	if strings.TrimSpace(ap.Action) == "shengbao.business_action" {
		switch strings.TrimSpace(cosApprovalStr(ap.params(), "kind")) {
		case "receivable_adjust":
			return "补应收/改账"
		case "external_followup":
			return "对外发送/跟进"
		case "delivery_change":
			return "改交期"
		}
	}
	return cosApprovalActionText(ap)
}

func cosRoleHomeApprovalChips(ap cosApproval) []string {
	var chips []string
	if subj := cosRoleHomeApprovalSubject(ap); subj != "" {
		chips = append(chips, subj)
	}
	if amt := ap.amountCents(); amt > 0 {
		chips = append(chips, fmt.Sprintf("金额 ¥%.2f", float64(amt)/100))
	}
	if n := cosRoleHomeApprovalCount(ap); n > 0 {
		chips = append(chips, fmt.Sprintf("数量 %d", n))
	}
	if r := strings.TrimSpace(ap.risk()); r != "" {
		chips = append(chips, "风险 "+riskLabel(r))
	}
	return chips
}

func cosRoleHomeSampleLine(sp cosAlertSample) string {
	parts := make([]string, 0, 6)
	orderNo := strings.TrimSpace(sp.OrderNo)
	id := strings.TrimSpace(sp.ExternalID)
	if orderNo != "" {
		parts = append(parts, "单号 "+orderNo)
	}
	if id != "" && id != "***" && id != orderNo {
		parts = append(parts, "行号 "+id)
	}
	if st := strings.TrimSpace(sp.Status); st != "" {
		parts = append(parts, cosFSLabel(st))
	}
	for _, v := range []string{sp.Customer, sp.Goods} {
		if s := strings.TrimSpace(v); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " · ")
}

func cosRoleHomeSampleClickable(sp cosAlertSample) bool {
	id := strings.TrimSpace(sp.ExternalID)
	return id != "" && id != "***"
}

// ---- 关键参数解析（从 sample.status/reason 解析，拿不到不编）----

var (
	cosRoleHomeR10Plan  = regexp.MustCompile(`计划\s*([\d.]+)\s*件`)
	cosRoleHomeR10Pick  = regexp.MustCompile(`已拣\s*([\d.]+)\s*件`)
	cosRoleHomeR10Ship  = regexp.MustCompile(`已发\s*([\d.]+)\s*件`)
	cosRoleHomeR10Batch = regexp.MustCompile(`([\d]+)\s*个发货批次`)
	cosRoleHomeR10Left  = regexp.MustCompile(`尚差\s*([\d.]+)\s*件`)
	cosRoleHomeR9Pick   = regexp.MustCompile(`应拣\s*([\d.]+)\s*/\s*实拣\s*([\d.]+)`)
	cosRoleHomeR9Manual = regexp.MustCompile(`待人工处理\s*([\d.]+)\s*件`)
	cosRoleHomeR11Exc   = regexp.MustCompile(`官方异常\s*(\S+?)\s*（[^）]*）：\s*([\d.]+)\s*件`)
	cosRoleHomeR12Due   = regexp.MustCompile(`未收\s*¥([\d,]+(?:\.\d+)?)（到期\s*([^）]+)）`)
	cosRoleHomeR12Amt   = regexp.MustCompile(`未收\s*¥([\d,]+(?:\.\d+)?)`)
)

func cosRoleHomeSampleChips(rule string, sp cosAlertSample) []string {
	var chips []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		for _, c := range chips {
			if c == s {
				return
			}
		}
		chips = append(chips, s)
	}
	reason := strings.TrimSpace(sp.Reason)
	status := strings.TrimSpace(sp.Status)
	biz := strings.TrimSpace(sp.BusinessDay)
	addBiz := func() {
		if biz != "" {
			add("业务日 " + biz)
		}
	}
	switch rule {
	case "R9":
		if m := cosRoleHomeR9Pick.FindStringSubmatch(reason); len(m) == 3 {
			add("应拣 " + m[1])
			add("实拣 " + m[2])
			if a, e1 := strconv.ParseFloat(m[1], 64); e1 == nil {
				if b, e2 := strconv.ParseFloat(m[2], 64); e2 == nil && a-b > 0 {
					add("少拣 " + strconv.FormatFloat(a-b, 'g', -1, 64))
				}
			}
		}
		if m := cosRoleHomeR9Manual.FindStringSubmatch(reason); len(m) == 2 {
			add("待人工处理 " + m[1] + " 件")
		}
		if m := cosRoleHomeR11Exc.FindStringSubmatch(reason); len(m) == 3 {
			add("异常单 " + m[1] + " · " + m[2] + " 件")
		}
		addBiz()
	case "R10":
		for _, pr := range []struct {
			re    *regexp.Regexp
			label string
		}{
			{cosRoleHomeR10Plan, "计划"}, {cosRoleHomeR10Pick, "已拣"},
			{cosRoleHomeR10Ship, "已发"}, {cosRoleHomeR10Left, "尚差"},
		} {
			if m := pr.re.FindStringSubmatch(reason); len(m) == 2 {
				add(pr.label + " " + m[1] + " 件")
			}
		}
		if m := cosRoleHomeR10Batch.FindStringSubmatch(reason); len(m) == 2 {
			add("批次 " + m[1])
		}
		addBiz()
	case "R11":
		if m := cosRoleHomeR11Exc.FindStringSubmatch(reason); len(m) == 3 {
			add("异常单 " + m[1])
			add("异常数量 " + m[2] + " 件")
		}
		addBiz()
	case "R12":
		if m := cosRoleHomeR12Due.FindStringSubmatch(status); len(m) == 3 {
			add("未收 ¥" + m[1])
			add("到期 " + m[2])
		} else if m := cosRoleHomeR12Amt.FindStringSubmatch(reason); len(m) == 2 {
			add("未收 ¥" + m[1])
		}
	case "R15":
		for _, seg := range strings.Split(status, "，") {
			for _, part := range strings.Split(seg, "/") {
				add(strings.TrimSpace(part))
			}
		}
	case "R14":
		if status != "" {
			add(status)
		}
	default:
		addBiz()
		if status != "" {
			if lbl := cosFSLabel(status); lbl != "" && lbl != status {
				add("状态 " + lbl)
			} else {
				add("状态 " + status)
			}
		}
	}
	return chips
}

func cosRoleHomeAlertChips(r cosAlertRule) []string {
	if len(r.Samples) == 0 {
		return nil
	}
	return cosRoleHomeSampleChips(r.Rule, r.Samples[0])
}

// cosRoleHomeNextStep 规则级一句短动作（谁做什么）。R5 如实写平台无补录口（创始人核实）。
func cosRoleHomeNextStep(r cosAlertRule) string {
	reason := ""
	if len(r.Samples) > 0 {
		reason = strings.TrimSpace(r.Samples[0].Reason)
	}
	switch r.Rule {
	case "R1":
		return "核实源端是否真无/过期，确认不用后走清理审批"
	case "R2":
		return "财务核对签收单并补应收"
	case "R3":
		return "仓管安排自仓拣配，运营盯当天进度"
	case "R4":
		return "催签收/查物流"
	case "R5":
		return "在流程看板登记核对后的客户名（先记平台），通知盛包数据运维在源端补名，等回读"
	case "R7":
		return "供应经理跟工厂交期，必要时提改交期审批"
	case "R8":
		return "核对父子单是否拆批或状态未同步"
	case "R9":
		if m := cosRoleHomeR9Pick.FindStringSubmatch(reason); len(m) == 3 {
			if a, e1 := strconv.ParseFloat(m[1], 64); e1 == nil {
				if b, e2 := strconv.ParseFloat(m[2], 64); e2 == nil && a-b > 0 {
					return fmt.Sprintf("仓管核实少拣 %s 件，确认补拣/取消后回读", strconv.FormatFloat(a-b, 'g', -1, 64))
				}
			}
		}
		return "仓管核实少拣/差异，确认补拣/取消后回读"
	case "R10":
		if m := cosRoleHomeR10Left.FindStringSubmatch(reason); len(m) == 2 {
			return fmt.Sprintf("跟仓管确认剩余 %s 件发出时间，发齐回读关单", m[1])
		}
		return "跟仓管确认剩余件数发出时间，发齐回读关单"
	case "R11":
		return "运营+司机核实签收异常并处置，源端 RESOLVED 后关单"
	case "R12":
		if m := cosRoleHomeR12Amt.FindStringSubmatch(reason); len(m) == 2 {
			return fmt.Sprintf("财务催收未收 ¥%s，回款后回读销项", m[1])
		}
		return "财务催收逾期应收，回款后回读销项"
	case "R14":
		return "运营补齐客户档案字段，回读销项"
	case "R15":
		return "运营核对送货/签收证据，财务确认调账或补送"
	}
	return ""
}

// cosRoleHomeChips 关键参数小标签行（一行可换行）。
func cosRoleHomeChips(c *ui.Context, p *theme.Palette, chips []string) {
	if len(chips) == 0 {
		return
	}
	ui.Row(c).FillWidth().Wrap().Gap(4).Margin(3, 0, 0, 0).Children(func() {
		for _, chip := range chips {
			ui.Text(c, chip).FontSize(textXs).TextColor(p.MutedForeground).Padding(2, 7).Radius(999).
				Border(1, p.Border.Alpha(0.7)).Background(p.Muted.Alpha(0.25)).Shrink(0).MaxLines(1)
		}
	})
}

// cosRoleHomeTask 订单任务卡：我名下流程实例 + 命中的规则与其样例（chips 来源）。
type cosRoleHomeTask struct {
	In    cosBoardInstance
	Card  cosRoleHomeFlowCard
	Rule  cosAlertRule
	Chips []string
}

// cosRoleHomeTaskOf 把流程实例组装成任务卡：按 RuleID 找命中规则，再按单号匹配该单的
// 样例解析 chips（拿不到不编）。纯函数，测试靶。
func cosRoleHomeTaskOf(in cosBoardInstance, alerts []cosAlertRule, now time.Time) cosRoleHomeTask {
	t := cosRoleHomeTask{In: in, Card: cosRoleHomeFlowCardOf(in, now)}
	orderNo := t.Card.OrderNo
	for _, r := range alerts {
		if r.Rule != in.RuleID {
			continue
		}
		t.Rule = r
		for _, sp := range r.Samples {
			if strings.TrimSpace(sp.OrderNo) != "" && sp.OrderNo == orderNo {
				t.Chips = cosRoleHomeSampleChips(r.Rule, sp)
				break
			}
			if id := strings.TrimSpace(sp.ExternalID); id != "" &&
				(id == orderNo || id == strings.TrimSpace(in.ObjectID)) {
				t.Chips = cosRoleHomeSampleChips(r.Rule, sp)
				break
			}
		}
		break
	}
	return t
}

// ---- 智能体团队（详情页三 tab 的只读呈现；纯函数，测试靶）----

// cosRoleHomeSessionOf 会话时间线：巡检命中（派生自规则）+ 真实 History（催办/推进记录，
// actor/at/action/note）+ 闭单记录；本页人点动作由 cosRoleHomeLog 追加。
func cosRoleHomeSessionOf(in cosBoardInstance, rule cosAlertRule) []cosRoleHomeSessionEntry {
	var out []cosRoleHomeSessionEntry
	if rule.Rule != "" {
		text := fmt.Sprintf("巡检命中 %s %s（%d 条），生成订单任务。", rule.Rule, rule.Title, rule.Count)
		out = append(out, cosRoleHomeSessionEntry{At: cosalertsTime(in.CreatedAt), Who: "履约值班 Agent", Text: text, Tone: "agent"})
	}
	for i := 0; i < len(in.History); i++ {
		h := in.History[i]
		if strings.EqualFold(strings.TrimSpace(h.Action), "agent_chased") {
			j := cosTasksHistoryChasedSpan(in.History, i)
			latest := in.History[j]
			who := cosTasksHistoryActorName(latest.Actor)
			out = append(out, cosRoleHomeSessionEntry{
				At: cosalertsTime(latest.At), Who: who,
				Text: cosTasksHistoryChasedText(latest.Note, j-i+1),
				Tone: cosTasksHistoryTone(latest, in, who),
			})
			i = j
			continue
		}
		who := cosTasksHistoryActorName(h.Actor)
		text := cosTasksHistoryEntryText(h, in)
		tone := cosTasksHistoryTone(h, in, who)
		out = append(out, cosRoleHomeSessionEntry{At: cosalertsTime(h.At), Who: who, Text: text, Tone: tone})
	}
	if in.Status == "in_progress" && !in.CanAdvance {
		step := strings.TrimSpace(cosHumanWorkbenchText(in.CurrentStepName))
		if step == "" {
			step = "源端回读"
		}
		out = append(out, cosRoleHomeSessionEntry{
			At: cosalertsTime(in.UpdatedAt), Who: "履约值班 Agent",
			Text: "跟进中：等「" + step + "」回读。", Tone: "wait"})
	}
	if in.Status != "in_progress" && cosRoleHomeReadbackClosed(in) {
		out = append(out, cosRoleHomeSessionEntry{
			At: cosalertsTime(in.ClosedAt), Who: "系统", Text: "源端回读满足，自动闭单。", Tone: "done"})
	}
	return out
}

// cosRoleHomeHbStep 「开始」tab 一步（按流程真实步骤：Agent 已做 / 轮到你 / 待回读）。
type cosRoleHomeHbStep struct {
	Text  string
	By    string
	State string // done | current | todo
}

// cosRoleHomeHandbookOf 按 in.Steps 推导：当前步之前=已完成；当前步=轮到你（manual 且可推进）
// 或待回读；之后=待回读。步骤缺失返回空（开始 tab 如实显示无手册）。
func cosRoleHomeHandbookOf(in cosBoardInstance, roleLabel string) []cosRoleHomeHbStep {
	steps := in.Steps
	if len(steps) == 0 {
		return nil
	}
	cur := -1
	for i, st := range steps {
		if st.Key == in.CurrentStep {
			cur = i
			break
		}
	}
	out := make([]cosRoleHomeHbStep, 0, len(steps))
	for i, st := range steps {
		name := strings.TrimSpace(cosHumanWorkbenchText(st.Name))
		if name == "" {
			name = strings.TrimSpace(st.Key)
		}
		if name == "" {
			continue
		}
		by := strings.TrimSpace(st.Owner)
		if by == "" {
			by = "履约值班 Agent"
		}
		state := "todo"
		switch {
		case cur >= 0 && i < cur:
			state = "done"
		case i == cur:
			if in.Status == "in_progress" && in.CanAdvance {
				state = "current"
			} else if in.Status != "in_progress" {
				state = "done"
			} else {
				state = "todo"
			}
		}
		if state == "current" {
			if roleLabel != "" {
				by = roleLabel + "（你）"
			}
		}
		out = append(out, cosRoleHomeHbStep{Text: name, By: by, State: state})
	}
	return out
}

// cosRoleHomeTeamMember 「团队」tab 一员：谁 + 在做什么 + 状态。
type cosRoleHomeTeamMember struct {
	Name  string
	Role  string
	State string // 运行中 | 待你确认 | 已通知 | 待回读 | 已完成 | 未涉及
}

// cosRoleHomeTeamRoster 每规则的对接专家（在做什么；与规则动作同口径，不编造成员）。
var cosRoleHomeTeamRoster = map[string][]struct{ Name, Role string }{
	"R1":  {{"数据运维", "核实源端是否真无/过期"}},
	"R2":  {{"财务经理", "核对签收单并补应收"}},
	"R3":  {{"盛包仓管", "安排自仓拣配"}},
	"R4":  {{"运营+司机", "催签收/查物流"}},
	"R5":  {{"盛包数据运维", "源端 WayLink 补客户名"}},
	"R7":  {{"供应经理", "跟工厂交期"}},
	"R8":  {{"运营", "核对父子单状态"}},
	"R9":  {{"盛包仓管", "核实少拣/差异"}},
	"R10": {{"盛包仓管", "发出剩余货"}},
	"R11": {{"运营+司机", "核实签收异常"}},
	"R12": {{"财务经理", "催收逾期应收"}},
	"R14": {{"运营", "补齐客户档案"}},
	"R15": {{"财务经理", "确认调账或补送"}},
}

// cosRoleHomeTeamOf 团队呈现：Agent + 你 + 规则对接专家 + 系统；状态按实例状态推导
// （不做纯摆设：在做什么/等什么/已完成都有确定性来源）。
func cosRoleHomeTeamOf(in cosBoardInstance, rule cosAlertRule, roleLabel string) []cosRoleHomeTeamMember {
	you := "你"
	if roleLabel != "" {
		you = roleLabel + "（你）"
	}
	members := []cosRoleHomeTeamMember{
		{Name: "履约值班 Agent", Role: "巡检 · 拟稿 · 催办 · 跟踪回读", State: "运行中"},
		{Name: you, Role: "确认推进/拍板", State: "待你确认"},
	}
	closed := in.Status != "in_progress"
	waiting := in.Status == "in_progress" && !in.CanAdvance
	for _, m := range cosRoleHomeTeamRoster[rule.Rule] {
		state := "未涉及"
		switch {
		case closed:
			state = "已完成"
		case waiting:
			state = "已通知"
		case in.Status == "in_progress" && in.CanAdvance:
			state = "待通知"
		}
		members = append(members, cosRoleHomeTeamMember{Name: m.Name, Role: m.Role, State: state})
	}
	sys := cosRoleHomeTeamMember{Name: "系统", Role: "回读闭单", State: "待回读"}
	switch {
	case closed:
		sys.State = "已完成"
	case waiting:
		sys.State = "待回读"
	}
	members = append(members, sys)
	switch {
	case closed:
		members[0].State = "已完成"
		members[1].State = "已完成"
		members[1].Role = "已确认/已拍板"
	case waiting:
		members[1].State = "已完成"
		members[1].Role = "已确认并推进"
	}
	return members
}

// ---- 视图 ----

// cosMyWorkHomeContent 岗位「我的工作」页：订单任务闭环台三栏 + 点卡详情。
func (a *App) cosMyWorkHomeContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosRoleHomeEnsure(s)
	a.cosWorkbenchEnsure(s)
	a.cosWorkbenchAutoRefresh(s)
	st := cosRoleHomeGet()
	wb := cosWorkbenchGet()
	ui.Column(c.Key("cos-role-home")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 12).AlignItems(ui.Center).Children(func() {
			title := "我的工作"
			if s.client != nil {
				if rl := strings.TrimSpace(s.client.cosRoleDisplay()); rl != "" {
					title = "我的工作 · " + rl
				}
			}
			ui.Text(c, title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
			if txt, stale := cosWorkbenchHeader(wb); txt != "" {
				ink := p.MutedForeground
				if stale {
					ink = cvIndAmber(p)
				}
				ui.Text(c, txt).FontSize(textXs).TextColor(ink).Shrink(0).MaxLines(1)
			}
			if mgBtn(c.Key(s.key("rh-agent-improve")), p, btnOpt{
				V: btnGhost, Sm: true, Label: "Agent 改进",
			}).Shrink(0).Clicked() {
				a.cosEnterSection(s, cosSecBoard)
				// cosEnterSection 会按分区默认把 tasksTab 重置为 tasks；必须在它之后切到 Agent 改进。
				ia := cosIAGetState()
				// 首次进全部任务时 cosIASyncTenant 还会按“换租户”重置一次 tab；先把租户同步好再设 tab。
				cosIASyncTenant(ia, s)
				ia.tasksTab = "agent"
			}
			ui.Button(c.Key(s.key("rh-refresh")), "刷新").Shrink(0).OnClick(func() { a.cosRoleHomeRefresh(s) })
		})
		// 财务日报短卡（原型 v1）：不按岗位硬编码——谁被财务日报 @ 到（有结构化 digest 提及）
		// 谁看到；未被 @ 的账号本组件不占位。prod 的角色账号共用基础标签「运营」，
		// 若只在 finance profile 显示，财务账号（R2 负责人）反而看不到日报卡。
		if s != nil && s.client != nil && s.client.hc != nil && strings.TrimSpace(s.client.base) != "" {
			ui.Column(c).FillWidth().Shrink(0).Padding(0, 12, 0, 0).Children(func() {
				a.cosFinanceDigestStrip(c, s, p)
			})
		}
		if strings.TrimSpace(s.err) != "" {
			ui.Column(c).FillWidth().Shrink(0).Padding(0, 12, 0, 12).Children(func() {
				cosHumanErrorBlock(c, p, "rh-act-err", "审批："+s.err)
			})
		}
		if st.err != "" {
			ui.Column(c).Padding(12).Children(func() {
				cosErrLine(c, p, st.err)
				ui.Row(c).FillWidth().Padding(0, 8, 0, 0).Children(func() {
					ui.Button(c.Key(s.key("rh-retry")), "重试").Shrink(0).OnClick(func() { a.cosRoleHomeRefresh(s) })
				})
			})
			return
		}
		if st.loading && st.data == nil {
			cosLoadingLine(c, p)
			return
		}
		d := st.data
		if d == nil {
			cosLoadingLine(c, p)
			return
		}
		now := time.Now()
		roleLabel := roleLabelOf(s)
		mine, others := cosRoleHomeApprovalsSplit(d.Pending, s, now)
		alertRows := cosRoleHomeAlertsFor(d.Alerts, roleLabel)
		var view cosRoleHomeFlowView
		if d.Flows != nil && s.client != nil {
			uid, email, _, rl, _ := s.client.myIdentity()
			view = cosRoleHomeFlows(d.Flows.Instances, uid, email, rl)
		}
		var notHitN int
		if d.Alerts != nil {
			for _, r := range cosRoleHomeNotHit(st.prevAlerts, d.Alerts) {
				if cosWorkRuleForRole(r.Rule, roleLabel) {
					notHitN++
				}
			}
		}
		r5 := cosRoleHomeFindRule(alertRows, "R5")
		nAction := len(mine) + len(view.Action)
		if r5 != nil && !st.r5Notified && s.client != nil && s.client.cosCanOperate() {
			nAction++
		}
		nWaiting := len(view.Waiting)
		if r5 != nil && st.r5Notified {
			nWaiting++
		}
		nClosed := len(view.Closed)
		var delegItems []cosDelegation
		if wb.data != nil {
			delegItems = wb.data.Delegations
		}
		// 委托数据源 404（「当前租户没有委托数据源」）在无人车/未开通租户也静默降级为
		// 空小节；真实 5xx/网络错误仍显示「委托：…」（与主三块同一口径）。workbench
		// 快照把委托/待确认卡/计数/价值流合并为一次拉取，wb.err 即该拉取的错误文案。
		delegErr := wb.err
		if cosRoleHomeQuietErrText(delegErr) {
			delegErr = ""
		}
		if wb.nudgeErr != "" {
			if delegErr == "" {
				delegErr = wb.nudgeErr
			} else {
				delegErr += " · " + wb.nudgeErr
			}
		}
		delegPending, delegWaiting, delegClosed := cosDelegationGroups(delegItems)
		var pendingCards []cosConfirmationCard
		if wb.data != nil {
			pendingCards = wb.data.Cards
		}
		nAction += len(delegPending) + len(pendingCards)
		nWaiting += len(delegWaiting)
		nClosed += len(delegClosed)
		truncNote := ""
		if d.Flows != nil && d.Flows.Total > len(d.Flows.Instances) {
			truncNote = fmt.Sprintf("本页只载入最近 %d 条 / 共 %d 条任务；三栏计数仅基于已载入部分，完整列表请到「全部任务」。",
				len(d.Flows.Instances), d.Flows.Total)
		}
		board := func() {
			a.cosRoleHomeCol(c, s, p, fmt.Sprintf("待你处理·拍板（%d）", nAction), func() {
				a.cosRoleHomeActionColumn(c, s, p, st, mine, others, alertRows, view, now, delegPending, delegErr, pendingCards, wb.cardErr)
			})
			a.cosRoleHomeCol(c, s, p, fmt.Sprintf("Agent 跟进中（%d）", nWaiting), func() {
				a.cosRoleHomeWaitingColumn(c, s, p, st, view, d.Alerts, r5, now, delegWaiting)
			})
			a.cosRoleHomeCol(c, s, p, fmt.Sprintf("已回读闭单（%d）", nClosed), func() {
				a.cosRoleHomeClosedColumn(c, s, p, st, view, notHitN, now, delegClosed)
			})
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			if truncNote != "" {
				ui.Text(c, truncNote).FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 12, 2, 12).Wrap()
			}
			if st.selected != "" {
				// 2026-12-30 创始人：任意一栏点「看详情」直接进任务详情，
				// 不再同时渲染被挤窄的三栏（看完点「返回三栏」再回列表）。
				ui.Row(c).FillWidth().Justify(ui.Center).Padding(12).Children(func() {
					a.cosRoleHomeDetail(c, s, p, st, mine, view, alertRows, r5, now)
				})
				return
			}
			// 2026-12-30 UI 友好化第一批（参考创始人截图「今天要做什么？」）：
			// 一句话入口 + 人话摘要 + 快捷入口；不用记规则号，先看第一栏。
			ui.Column(c).FillWidth().Shrink(0).Padding(2, 12, 6, 12).Children(func() {
				ui.Text(c, "今天要做什么？").FontSize(16).FontWeight(600).TextColor(p.Foreground)
				ui.Text(c, fmt.Sprintf("有 %d 件需要你处理、%d 件正在跟进、%d 件已结束。不用记规则号——先看下面第一栏，每张卡只做一件事；不确定就点「问 COS」。",
					nAction, nWaiting, nClosed)).FontSize(textSm).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(8, 0, 0, 0).Children(func() {
					if mgBtn(c.Key(s.key("rh-quick-ask")), p, btnOpt{V: btnPrimary, Sm: true, Label: "问 COS"}).Shrink(0).Clicked() {
						a.cosAskOpenData(s, s.section, "今天哪些订单最急？")
					}
					if mgBtn(c.Key(s.key("rh-quick-brief")), p, btnOpt{V: btnGhost, Sm: true, Label: "看今日总览"}).Shrink(0).Clicked() {
						a.cosEnterSection(s, cosSecBrief)
					}
					if mgBtn(c.Key(s.key("rh-quick-orders")), p, btnOpt{V: btnGhost, Sm: true, Label: "去订单"}).Shrink(0).Clicked() {
						a.cosEnterSection(s, cosSecOrders)
					}
					ui.Text(c, "不知道怎么问？试试：今天哪些订单最急？").FontSize(textXs).TextColor(p.MutedForeground).
						Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				})
			})
			ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(10).Padding(12).Children(board)
		})
	})
}

// cosRoleHomeCol 一栏外壳：标题 + 卡片流。
func (a *App) cosRoleHomeCol(c *ui.Context, s *cosPanel, p *theme.Palette, title string, fn func()) {
	ui.Column(c).Grow(1).MinWidth(0).Children(func() {
		ui.Text(c, title).FontSize(textBody).FontWeight(600).TextColor(p.Foreground).
			Margin(0, 0, 8, 0).MaxLines(1).Ellipsis("…")
		fn()
	})
}

func cosRoleHomeFindRule(rows []cosAlertRule, rule string) *cosAlertRule {
	for i := range rows {
		if rows[i].Rule == rule {
			return &rows[i]
		}
	}
	return nil
}

func roleLabelOf(s *cosPanel) string {
	if s == nil || s.client == nil {
		return ""
	}
	_, _, _, rl, _ := s.client.myIdentity()
	return rl
}

// cosRoleHomeCardHead 卡片可点头部（pill + 源单号 + 行号副注 + 问题短名）→ 选中进详情。
func (a *App) cosRoleHomeCardHead(c *ui.Context, s *cosPanel, p *theme.Palette, key, selID, pill string,
	pillInk ui.Color, orderNo, rowNote, title string) {
	st := cosRoleHomeGet()
	noLabel := orderNo
	if !strings.HasPrefix(orderNo, "单号") && !strings.HasPrefix(orderNo, "对象") {
		noLabel = "单号 " + orderNo
	}
	hb := ui.ButtonBase(c.Key(s.key(key))).FillWidth().AlignItems(ui.Center).Label(title)
	hb.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
			g2Badge(c, pill, pillInk, ui.Color{}, p.Border)
			ui.Text(c, noLabel).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			ui.Text(c, title).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1).Ellipsis("…")
		})
	})
	if hb.Clicked() {
		st.selected = selID
		st.teamTab = "session"
	}
	if rowNote != "" {
		ui.Text(c, rowNote).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).MaxLines(1).Ellipsis("…")
	}
}

// cosRoleHomeActionColumn ① 待你处理·拍板。
func (a *App) cosRoleHomeActionColumn(c *ui.Context, s *cosPanel, p *theme.Palette,
	st *cosRoleHomeState, mine, others []cosApproval, alertRows []cosAlertRule, view cosRoleHomeFlowView, now time.Time,
	delegs []cosDelegation, delegErr string, cards []cosConfirmationCard, cardErr string) {
	shown := 0
	if st.apprErr != "" {
		cosErrLine(c, p, st.apprErr)
		ui.Button(c.Key(s.key("rh-appr-retry")), "重试").Shrink(0).OnClick(func() { a.cosRoleHomeRefresh(s) })
	} else if len(mine) == 0 {
		if s.client != nil && !s.client.cosCanDecide() {
			ui.Text(c, "你的角色只读，当前没有需要你处理的审批单").FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		} else if len(others) > 0 {
			ui.Text(c, fmt.Sprintf("另有 %d 张待批不归你确认（他人分工或已过期）", len(others))).
				FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			ui.Button(c.Key(s.key("rh-appr-all")), "去审批看全部").Shrink(0).Margin(2, 0, 4, 0).OnClick(func() {
				st.dirty = true
				a.cosEnterSection(s, cosSecApprovals)
			})
		}
	} else {
		for i := range mine {
			a.cosRoleHomeApprovalRow(c, s, p, &mine[i], now)
			shown++
		}
		if len(others) > 0 {
			ui.Text(c, fmt.Sprintf("另有 %d 张待批不归你确认（他人分工或已过期）", len(others))).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 6, 0).Wrap()
		}
	}
	if r5 := cosRoleHomeFindRule(alertRows, "R5"); r5 != nil && !st.r5Notified && s.client != nil && s.client.cosCanOperate() {
		a.cosRoleHomeR5Card(c, s, p, *r5)
		shown++
	}
	if st.flowsErr != "" {
		cosErrLine(c, p, st.flowsErr)
		ui.Button(c.Key(s.key("rh-flow-retry")), "重试").Shrink(0).OnClick(func() { a.cosRoleHomeRefresh(s) })
	} else {
		for i := range view.Action {
			a.cosRoleHomeTaskActionRow(c, s, p, cosRoleHomeTaskOf(view.Action[i], alertRows, now))
			shown++
		}
	}
	if st.alertsErr == "" && st.flowsErr == "" && len(alertRows) > 0 {
		rest := 0
		for _, r := range alertRows {
			if r.Rule == "R5" || cosRoleHomeRuleHasTask(r.Rule, view) {
				continue
			}
			rest++
		}
		if rest > 0 {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(0, 0, 6, 0).Children(func() {
				ui.Text(c, fmt.Sprintf("另有 %d 类规则命中（无你的任务卡）", rest)).
					FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				ui.Button(c.Key(s.key("rh-alert-rest")), "去异常页").Shrink(0).OnClick(func() {
					st.dirty = true
					a.cosEnterSection(s, cosSecAlerts)
				})
			})
		}
	}
	if st.alertsErr != "" {
		cosErrLine(c, p, st.alertsErr)
		ui.Button(c.Key(s.key("rh-alert-retry")), "重试").Shrink(0).OnClick(func() { a.cosRoleHomeRefresh(s) })
	}
	a.cosRoleHomeCardSection(c, s, p, cards, cardErr, "我的工作")
	shown += len(cards)
	a.cosRoleHomeDelegationSection(c, s, p, "委托 · 待你处理", delegs, now, delegErr)
	shown += len(delegs)
	if shown == 0 && st.apprErr == "" && st.alertsErr == "" && st.flowsErr == "" {
		cosEmptyLine(c, p, "现在没有需要你处理的事 ✓ 可以点上方「问 COS」或「看今日总览」，也可以去订单里逛逛。")
	}
}

func cosRoleHomeRuleHasTask(rule string, view cosRoleHomeFlowView) bool {
	for _, in := range append(append(append([]cosBoardInstance{}, view.Action...), view.Waiting...), view.Closed...) {
		if in.RuleID == rule {
			return true
		}
	}
	return false
}

// cosRoleHomeWaitingColumn ② Agent 跟进中。
func (a *App) cosRoleHomeWaitingColumn(c *ui.Context, s *cosPanel, p *theme.Palette,
	st *cosRoleHomeState, view cosRoleHomeFlowView, alerts []cosAlertRule, r5 *cosAlertRule, now time.Time,
	delegs []cosDelegation) {
	n := 0
	if st.flowsErr != "" {
		cosErrLine(c, p, st.flowsErr)
		ui.Button(c.Key(s.key("rh-flow-retry")), "重试").Shrink(0).OnClick(func() { a.cosRoleHomeRefresh(s) })
		n++
	}
	if r5 != nil && st.r5Notified {
		a.cosRoleHomeR5WaitingCard(c, s, p, *r5)
		n++
	}
	for i := range view.Waiting {
		a.cosRoleHomeTaskWaitingRow(c, s, p, cosRoleHomeTaskOf(view.Waiting[i], alerts, now))
		n++
	}
	a.cosRoleHomeDelegationSection(c, s, p, "委托 · 等回读/受托", delegs, now, "")
	n += len(delegs)
	if n == 0 {
		cosEmptyLine(c, p, "没有 Agent 跟进中的订单任务 ✓")
	}
}

// cosRoleHomeClosedColumn ③ 已回读闭单：只认源端回读（关闭原因/时间，只读）。
func (a *App) cosRoleHomeClosedColumn(c *ui.Context, s *cosPanel, p *theme.Palette,
	st *cosRoleHomeState, view cosRoleHomeFlowView, notHitN int, now time.Time,
	delegs []cosDelegation) {
	n := 0
	if st.flowsErr != "" {
		cosErrLine(c, p, st.flowsErr)
		ui.Button(c.Key(s.key("rh-flow-retry")), "重试").Shrink(0).OnClick(func() { a.cosRoleHomeRefresh(s) })
		n++
	}
	for i := range view.Closed {
		a.cosRoleHomeTaskClosedRow(c, s, p, cosRoleHomeTaskOf(view.Closed[i], nil, now))
		n++
	}
	extra := []string{}
	if notHitN > 0 {
		extra = append(extra, fmt.Sprintf("%d 类规则本轮已不命中", notHitN))
	}
	if view.OtherClosed > 0 {
		extra = append(extra, fmt.Sprintf("%d 条关单非源端回读（不计入闭环）", view.OtherClosed))
	}
	if len(extra) > 0 {
		ui.Text(c, strings.Join(extra, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 4, 0, 0).Wrap()
	}
	a.cosRoleHomeDelegationSection(c, s, p, "委托 · 已回读闭单", delegs, now, "")
	n += len(delegs)
	if n == 0 && len(extra) == 0 {
		cosEmptyLine(c, p, "没有已回读闭单的订单任务 ✓")
	}
}

// cosRoleHomeApprovalRow 审批卡（拍板）：标题=要批什么 + 风险/超期；chips；真实按钮
// 批准/驳回 + 复制单号 + 详情（点头部进详情）。
func (a *App) cosRoleHomeApprovalRow(c *ui.Context, s *cosPanel, p *theme.Palette, ap *cosApproval, now time.Time) {
	st := cosRoleHomeGet()
	row := cosWbRowBase(c, s.key("rh-ap-"+ap.ID), p)
	row.Children(func() {
		title := cosHumanWorkbenchText(cosApprovalDisplayTitle(*ap))
		subj := cosRoleHomeApprovalSubject(*ap)
		if subj == "" {
			subj = "未关联单号"
		}
		a.cosRoleHomeCardHead(c, s, p, "rh-ap-head-"+ap.ID, "ap:"+ap.ID, "拍板", cvIndAmber(p),
			subj, "", title)
		if r := ap.risk(); r != "" {
			g2Badge(c, riskLabel(r), cosRiskColor(p, r), ui.Color{}, p.Border)
		}
		if cosApprOverdue(*ap, now) {
			ui.Text(c, "已超时").FontSize(textXs).TextColor(p.Destructive).Shrink(0).MaxLines(1)
		} else if age := cosApprAgeMinutes(*ap, now); age > 0 {
			ui.Text(c, "等了 "+cosAgeLabel(age)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
		}
		cosRoleHomeChips(c, p, cosRoleHomeApprovalChips(*ap))
		ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			what := cosRoleHomeApprovalWhat(*ap)
			if strings.TrimSpace(what) != "" {
				ui.Text(c, "要批："+what).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			}
			ui.PrimaryButton(c, "批准").Key(s.key("rh-ap-ok-" + ap.ID)).Shrink(0).
				OnClick(func() { a.cosRoleHomeDecide(s, ap.ID, true) })
			ui.Button(c.Key(s.key("rh-ap-no-"+ap.ID)), "驳回").Shrink(0).
				OnClick(func() { a.cosRoleHomeDecide(s, ap.ID, false) })
			ui.Button(c.Key(s.key("rh-ap-copy-"+ap.ID)), "复制单号").Shrink(0).OnClick(func() {
				if subj := cosRoleHomeApprovalSubject(*ap); subj != "" {
					c.WriteClipboard(subj)
					s.note = "已复制 " + subj
				}
			})
			ui.Button(c.Key(s.key("rh-ap-go-"+ap.ID)), "去处理").Shrink(0).OnClick(func() {
				st.dirty = true
				cosapprUI().selected = ap.ID
				a.cosEnterSection(s, cosSecApprovals)
			})
		})
	})
}

// cosRoleHomeApprovalSubjectOrDash 审批对象/单号（取不到给「未关联单号」，不编）。
func cosRoleHomeApprovalSubjectOrDash(ap cosApproval) string {
	if subj := cosRoleHomeApprovalSubject(ap); subj != "" {
		return strings.TrimPrefix(subj, "单号 ")
	}
	return "未关联单号"
}

// cosRoleHomeDecide 批准/驳回：校验权限 + 防重复提交；只有成功后才追加会话记录并重拉本页，
// 失败只在页面报错，不写「已批准/已驳回」假记录。
func (a *App) cosRoleHomeDecide(s *cosPanel, id string, approve bool) {
	st := cosRoleHomeGet()
	if s == nil || s.client == nil {
		return
	}
	if !s.client.cosCanDecide() {
		a.cosMutateState(s, func() {
			s.note = "当前账号角色不能审批——审批需 owner 或被审批分工点名的运营账号"
		})
		return
	}
	if st.decBusy == nil {
		st.decBusy = map[string]bool{}
	}
	if st.decBusy[id] {
		return
	}
	st.decBusy[id] = true
	verb := map[bool]string{true: "批准", false: "驳回"}[approve]
	s.note = verb + "中…"
	reason := cosApprReasonText(id)
	if reason == "" {
		reason = s.origin + verb
	} else {
		cosapprUI().lastReason = reason
	}
	client := s.client
	go func() {
		err := client.decide(id, approve, reason)
		a.cosMutateState(s, func() {
			st.decBusy[id] = false
			if err != nil {
				s.note = err.Error()
				s.err = err.Error()
				return
			}
			cosRoleHomeLog(st, "ap:"+id, "你", verb+"了该审批")
			s.note = "已" + verb
			a.cosRoleHomeRefresh(s)
		})
	}()
}

// cosRoleHomeR5Card R5 数据质量卡（创始人口径）：平台无补录口，补名在源端 WayLink 由
// 盛包数据运维做——真实动作「已核对并通知 IT」（发 #订单·履约 + 本页记等回读）。
func (a *App) cosRoleHomeR5Card(c *ui.Context, s *cosPanel, p *theme.Palette, r cosAlertRule) {
	st := cosRoleHomeGet()
	row := cosWbRowBase(c, s.key("rh-alert-"+r.Rule), p)
	row.Children(func() {
		a.cosRoleHomeCardHead(c, s, p, "rh-r5-head", "r5", "待你处理", cvIndAmber(p),
			cosRoleHomeR5FirstOrder(r), "", "R5 订单缺客户名")
		ui.Text(c, fmt.Sprintf("%d 条命中 · 客户名缺失", r.Count)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
		cosRoleHomeChips(c, p, cosRoleHomeAlertChips(r))
		ui.Text(c, "下一步："+cosRoleHomeNextStep(r)).FontSize(textXs).TextColor(p.Foreground).Margin(4, 0, 0, 0).Wrap()
		ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			if s.client != nil && s.client.cosCanOperate() {
				if st.r5Busy {
					ui.Text(c, "发送中…").FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
				} else {
					ui.PrimaryButton(c, "已核对并通知 IT").Key(s.key("rh-r5-notify")).Shrink(0).
						OnClick(func() { a.cosRoleHomeR5Notify(s, r) })
				}
			}
			a.cosAlertMentionBtn(c, s, p, cosRoleHomeR5MentionRule(r)) // 发给数据运维（草稿可改）
			// 2026-12-30 先能写：去流程看板 R5 展开卡登记核对后的客户名（先记平台）。
			ui.Button(c.Key(s.key("rh-r5-board")), "去流程看板登记客户名").Shrink(0).OnClick(func() {
				a.cosboardOpenRule(s, "R5")
			})
			ui.Button(c.Key(s.key("rh-r5-copy")), "复制单号").Shrink(0).OnClick(func() {
				if no := cosRoleHomeR5FirstOrder(r); no != "" {
					c.WriteClipboard(no)
					s.note = "已复制单号 " + no
				}
			})
		})
		a.cosAlertMentionPanel(c, s, p, cosRoleHomeR5MentionRule(r))
		if st.r5Err != "" {
			cosHumanErrorBlock(c, p, "rh-r5-err", st.r5Err)
		}
		shown := 0
		for _, sp := range r.Samples {
			if shown >= 3 {
				break
			}
			if line := cosRoleHomeSampleLine(sp); line != "" {
				if cosRoleHomeSampleClickable(sp) {
					sb := ui.ButtonBase(c.Key(s.key("rh-alert-order-" + r.Rule + "-" + itoa(shown)))).FillWidth().AlignItems(ui.Center).Label(line)
					sb.Children(func() {
						ui.Text(c, "· "+line).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
					})
					if sb.Clicked() {
						st.dirty = true
						ost := cosOCGetState()
						ost.tab = cosOCTabCenter
						a.cosOrderCenterSelect(s, ost, sp.ExternalID)
						a.cosEnterSection(s, cosSecOrders)
					}
				} else {
					ui.Text(c, "· "+line).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).MaxLines(1).Ellipsis("…")
				}
				shown++
			}
		}
	})
}

// cosRoleHomeR5FirstOrder R5 卡源单号 = 首条样例 source order_no（缺失才回退行号；
// 都取不到给「未关联单号」）。2026-12-30 审阅：原先把内部行号 external_id 当单号展示/复制/
// 发通知，数据运维在 WayLink 按源单号找不到。
func cosRoleHomeR5FirstOrder(r cosAlertRule) string {
	if len(r.Samples) > 0 {
		if no := strings.TrimSpace(r.Samples[0].OrderNo); no != "" {
			return no
		}
		if id := strings.TrimSpace(r.Samples[0].ExternalID); id != "" {
			return id
		}
	}
	return "未关联单号"
}

// cosRoleHomeR5MentionRule R5 催办草稿的负责人覆写（盛包数据运维；创始人口径）。
func cosRoleHomeR5MentionRule(r cosAlertRule) cosAlertRule {
	r.Owner = "盛包数据运维"
	r.Title = "订单缺客户名（源端 WayLink 补名）"
	return r
}

// cosRoleHomeR5Notify 「已核对并通知 IT」：发 #订单·履约 草稿 + 本页记「等源端回读」
// （真实发频道；本页状态是本地记忆，刷新后回到待处理——如实不冒充持久化）。
func (a *App) cosRoleHomeR5Notify(s *cosPanel, r cosAlertRule) {
	st := cosRoleHomeGet()
	if st.r5Busy {
		return
	}
	st.r5Busy, st.r5Err = true, ""
	text := cosRoleHomeR5NotifyText(r)
	client := s.client
	go func() {
		err := client.cosBoardPostMessage("orders", text)
		a.cosMutateState(s, func() {
			st.r5Busy = false
			if err != nil {
				st.r5Err = err.Error()
				return
			}
			st.r5Notified, st.r5NotifiedAt = true, time.Now()
			cosRoleHomeLog(st, "r5", "你", "已核对并通知 IT：源端 WayLink 补客户名，等回读。")
			s.note = "已登记核对并通知 IT，等源端补名回读"
		})
	}()
}

// cosRoleHomeR5NotifyText R5「已核对并通知 IT」的真实频道消息文本。
// 必须带 "@盛包数据运维"：后端 mention 识别靠 "@display_name"，不带 @ 不会进对方提及/通知。
func cosRoleHomeR5NotifyText(r cosAlertRule) string {
	text := "@盛包数据运维 已核对客户归属，请补客户名：缺客户名订单请在源端 WayLink 补名（平台无补录口）"
	if no := cosRoleHomeR5FirstOrder(r); no != "" {
		text += "，首单 " + no
	}
	return text
}

// cosRoleHomeR5WaitingCard R5 已通知后落 ② 栏：等盛包数据运维在源端 WayLink 补名。
func (a *App) cosRoleHomeR5WaitingCard(c *ui.Context, s *cosPanel, p *theme.Palette, r cosAlertRule) {
	st := cosRoleHomeGet()
	row := cosWbRowBase(c, s.key("rh-alert-wait-"+r.Rule), p)
	row.Children(func() {
		a.cosRoleHomeCardHead(c, s, p, "rh-r5-wait-head", "r5", "跟进", cvIndAmber(p),
			cosRoleHomeR5FirstOrder(r), "", "R5 订单缺客户名")
		wait := ""
		if !st.r5NotifiedAt.IsZero() {
			if m := int(time.Since(st.r5NotifiedAt).Minutes()); m > 0 {
				wait = " · 已等 " + cosAgeLabel(m)
			}
		}
		ui.Text(c, fmt.Sprintf("已通知 IT：等盛包数据运维在源端 WayLink 补齐客户名%s，回读后自动销项", wait)).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			a.cosAlertMentionBtn(c, s, p, cosRoleHomeR5MentionRule(r))
			ui.Button(c.Key(s.key("rh-r5-wait-copy")), "复制单号").Shrink(0).OnClick(func() {
				if no := cosRoleHomeR5FirstOrder(r); no != "" {
					c.WriteClipboard(no)
					s.note = "已复制单号 " + no
				}
			})
		})
		a.cosAlertMentionPanel(c, s, p, cosRoleHomeR5MentionRule(r))
	})
}

// cosRoleHomeTaskActionRow ① 栏任务卡：源单号+客户/商品 + 问题短名 + chips + 真实动作。
func (a *App) cosRoleHomeTaskActionRow(c *ui.Context, s *cosPanel, p *theme.Palette, t cosRoleHomeTask) {
	st := cosRoleHomeGet()
	in, fc := t.In, t.Card
	row := cosWbRowBase(c, s.key("rh-flow-"+in.ID), p)
	row.Children(func() {
		a.cosRoleHomeCardHead(c, s, p, "rh-flow-head-"+in.ID, "flow:"+in.ID, "待你处理", p.Primary,
			fc.OrderNo, fc.RowNote, fc.Name)
		if fc.Detail != "" {
			ui.Text(c, fc.Detail).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(2).Wrap()
		}
		cosRoleHomeChips(c, p, t.Chips)
		ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			if s.client != nil && s.client.cosCanOperate() {
				if st.advBusy[in.ID] {
					ui.Text(c, "推进中…").FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
				} else {
					ui.PrimaryButton(c, "确认并推进").Key(s.key("rh-flow-adv-" + in.ID)).Shrink(0).
						OnClick(func() { a.cosRoleHomeAdvance(s, in) })
				}
			}
			ui.Button(c.Key(s.key("rh-flow-copy-"+in.ID)), "复制单号").Shrink(0).OnClick(func() {
				c.WriteClipboard(fc.OrderNo)
				s.note = "已复制单号 " + fc.OrderNo
			})
			ui.Button(c.Key(s.key("rh-flow-go-"+in.ID)), "看详情").Shrink(0).OnClick(func() {
				st.selected = "flow:" + in.ID
				st.teamTab = "session"
			})
		})
		if e := st.advErr[in.ID]; e != "" {
			cosHumanErrorBlock(c, p, "rh-flow-err-"+in.ID, e)
		}
	})
}

// cosRoleHomeTaskWaitingRow ② 栏任务卡：Agent 跟进中——等谁/等什么/多久；可 @催办。
func (a *App) cosRoleHomeTaskWaitingRow(c *ui.Context, s *cosPanel, p *theme.Palette, t cosRoleHomeTask) {
	st := cosRoleHomeGet()
	in, fc := t.In, t.Card
	row := cosWbRowBase(c, s.key("rh-flow-"+in.ID), p)
	row.Children(func() {
		waitTxt := ""
		if fc.WaitText != "" {
			waitTxt = " · 已等 " + fc.WaitText
		}
		a.cosRoleHomeCardHead(c, s, p, "rh-flow-head-"+in.ID, "flow:"+in.ID, "跟进", cvIndAmber(p),
			fc.OrderNo, fc.RowNote, fc.Name+waitTxt)
		if fc.Detail != "" {
			ui.Text(c, fc.Detail).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(2).Wrap()
		}
		cosRoleHomeChips(c, p, t.Chips)
		ui.Text(c, "Agent 跟进中：当前步骤等源端/别人回读，本页无人工推进步").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
		ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			if fc.Owner != "" {
				ui.Text(c, "跟进："+fc.Owner).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			}
			a.cosboardMentionBox(c, s, p, in)
			ui.Button(c.Key(s.key("rh-flow-copy-"+in.ID)), "复制单号").Shrink(0).OnClick(func() {
				c.WriteClipboard(fc.OrderNo)
				s.note = "已复制单号 " + fc.OrderNo
			})
			ui.Button(c.Key(s.key("rh-flow-go-"+in.ID)), "看详情").Shrink(0).OnClick(func() {
				st.selected = "flow:" + in.ID
				st.teamTab = "session"
			})
		})
	})
}

// cosRoleHomeTaskClosedRow ③ 栏任务卡：已回读闭单——单号 + 关闭原因 + 关单时间（只读）。
func (a *App) cosRoleHomeTaskClosedRow(c *ui.Context, s *cosPanel, p *theme.Palette, t cosRoleHomeTask) {
	st := cosRoleHomeGet()
	fc := t.Card
	row := cosWbRowBase(c, s.key("rh-flow-"+t.In.ID), p)
	row.Children(func() {
		a.cosRoleHomeCardHead(c, s, p, "rh-flow-head-"+t.In.ID, "flow:"+t.In.ID, "已回读闭单", cosIndGreen(p),
			fc.OrderNo, fc.RowNote, fc.Name)
		if fc.ClosedText != "" {
			ui.Text(c, fc.ClosedText).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(2).Wrap()
		} else {
			ui.Text(c, "已关单（关闭原因未记录）").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		}
		ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Button(c.Key(s.key("rh-flow-copy-"+t.In.ID)), "复制单号").Shrink(0).OnClick(func() {
				c.WriteClipboard(fc.OrderNo)
				s.note = "已复制单号 " + fc.OrderNo
			})
			ui.Button(c.Key(s.key("rh-flow-go-"+t.In.ID)), "看详情").Shrink(0).OnClick(func() {
				st.selected = "flow:" + t.In.ID
				st.teamTab = "session"
			})
		})
	})
}

// ---- 任务详情（点卡看详情：单号+问题+状态 → chips → 下一步 → 按钮 → 折叠证据 → 智能体团队）----

// cosRoleHomeDetail 右侧详情面板：flow:<id> / ap:<id> / r5。
func (a *App) cosRoleHomeDetail(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosRoleHomeState,
	mine []cosApproval, view cosRoleHomeFlowView, alertRows []cosAlertRule, r5 *cosAlertRule, now time.Time) {
	ui.Column(c.Key("cos-role-home-detail")).Grow(1).MaxWidth(920).MinWidth(0).Background(p.Card).Radius(radiusMd).
		Border(1, p.Border.Alpha(0.85)).Padding(16).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Button(c.Key(s.key("rh-detail-close")), "← 返回三栏").Shrink(0).OnClick(func() { st.selected = "" })
			ui.Text(c, "任务详情").FontSize(textBody).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
		})
		switch {
		case strings.HasPrefix(st.selected, "ap:"):
			a.cosRoleHomeApprovalDetail(c, s, p, st, mine)
		case st.selected == "r5" && r5 != nil:
			a.cosRoleHomeR5Detail(c, s, p, st, *r5)
		case strings.HasPrefix(st.selected, "flow:"):
			a.cosRoleHomeFlowDetail(c, s, p, st, view, alertRows, now)
		default:
			ui.Text(c, "点一张任务卡查看详情").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
		}
	})
}

// cosRoleHomeFlowDetail 流程任务详情。
func (a *App) cosRoleHomeFlowDetail(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosRoleHomeState,
	view cosRoleHomeFlowView, alertRows []cosAlertRule, now time.Time) {
	id := strings.TrimPrefix(st.selected, "flow:")
	in, ok := cosRoleHomeFindFlow(view, id)
	if !ok {
		ui.Text(c, "该任务已不在当前列表（刷新后消失）").FontSize(textXs).TextColor(p.MutedForeground)
		return
	}
	t := cosRoleHomeTaskOf(in, alertRows, now)
	fc := t.Card
	ui.Text(c, fc.Name).FontSize(textBody).FontWeight(700).TextColor(p.Foreground).Margin(4, 0, 0, 0).Wrap()
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		ui.Text(c, "单号 "+fc.OrderNo).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0).MaxLines(1)
		ui.Button(c.Key(s.key("rh-d-copy")), "复制").Shrink(0).OnClick(func() {
			c.WriteClipboard(fc.OrderNo)
			s.note = "已复制单号 " + fc.OrderNo
		})
		ui.Text(c, cosRoleHomeFlowStatusLabel(in)).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
	})
	if fc.RowNote != "" {
		ui.Text(c, fc.RowNote).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
	}
	if fc.Detail != "" {
		ui.Text(c, fc.Detail).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	cosRoleHomeChips(c, p, t.Chips)
	// 下一步（谁做）nextbox。
	ui.Column(c).FillWidth().Padding(8, 10).Radius(radiusSm).Margin(8, 0, 0, 0).
		Border(1, p.Border.Alpha(0.7)).Background(p.Muted.Alpha(0.25)).Children(func() {
		switch {
		case in.Status == "in_progress" && in.CanAdvance:
			lbl := strings.TrimSpace(cosHumanWorkbenchText(in.AdvanceLabel))
			if lbl == "" {
				lbl = "本步已完成"
			}
			ui.Text(c, "下一步：你确认并推进（"+lbl+"）").FontSize(textXs).TextColor(p.Foreground).Wrap()
		case in.Status == "in_progress":
			ui.Text(c, "Agent 跟进中：等源端/别人回读，本页无人工推进步").FontSize(textXs).TextColor(p.Foreground).Wrap()
		default:
			ui.Text(c, "已回读闭单（只读）").FontSize(textXs).TextColor(p.Foreground).Wrap()
		}
		if fc.Owner != "" {
			ui.Text(c, "负责人："+fc.Owner).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		}
		if t.Rule.Rule != "" {
			if next := cosRoleHomeNextStep(t.Rule); strings.TrimSpace(next) != "" {
				ui.Text(c, "规则动作："+next).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
		}
	})
	// 真实按钮。
	ui.Row(c).FillWidth().Margin(8, 0, 0, 0).AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
		if in.Status == "in_progress" && in.CanAdvance && s.client != nil && s.client.cosCanOperate() {
			if st.advBusy[in.ID] {
				ui.Text(c, "推进中…").FontSize(textXs).TextColor(p.MutedForeground)
			} else {
				ui.PrimaryButton(c, "确认并推进").Key(s.key("rh-d-adv-" + in.ID)).Shrink(0).
					OnClick(func() { a.cosRoleHomeAdvance(s, in) })
			}
		}
		if in.Status == "in_progress" {
			a.cosboardMentionBox(c, s, p, in)
		}
		ui.Button(c.Key(s.key("rh-d-go-"+in.ID)), "去流程看板").Shrink(0).OnClick(func() {
			st.dirty = true
			if t.Rule.Rule != "" {
				a.cosboardOpenRule(s, t.Rule.Rule)
			} else {
				a.cosEnterSection(s, cosSecBoard)
			}
		})
	})
	if e := st.advErr[in.ID]; e != "" {
		cosHumanErrorBlock(c, p, "rh-d-err-"+in.ID, e)
	}
	// 折叠：原因、规则口径与催办记录。
	ev := cosRoleHomeEvidenceOf(in, t.Rule)
	if strings.TrimSpace(ev) != "" {
		cosHumanTechFoldWithLabel(c, p, "rh-d-ev-"+in.ID, "原因、规则口径与催办记录", ev)
	}
	// 智能体团队：会话 / 开始 / 团队。
	a.cosRoleHomeTeamTabs(c, s, p, st, in, t.Rule)
}

// cosRoleHomeFlowStatusLabel 任务状态短标（待你处理 / Agent 跟进中 / 已回读闭单）。
func cosRoleHomeFlowStatusLabel(in cosBoardInstance) string {
	switch {
	case in.Status == "in_progress" && in.CanAdvance:
		return "待你处理"
	case in.Status == "in_progress":
		return "Agent 跟进中"
	}
	return "已回读闭单"
}

// cosRoleHomeFindFlow 从三栏找实例。
func cosRoleHomeFindFlow(view cosRoleHomeFlowView, id string) (cosBoardInstance, bool) {
	for _, in := range append(append(append([]cosBoardInstance{}, view.Action...), view.Waiting...), view.Closed...) {
		if in.ID == id {
			return in, true
		}
	}
	return cosBoardInstance{}, false
}

// cosRoleHomeEvidenceOf 折叠证据：原因（规则摘要）+ 规则口径（负责人/动作/只认回读）+
// 催办记录（History）。纯函数，测试靶。
func cosRoleHomeEvidenceOf(in cosBoardInstance, rule cosAlertRule) string {
	var lines []string
	if strings.TrimSpace(rule.Summary) != "" {
		lines = append(lines, "原因："+strings.TrimSpace(rule.Summary))
	}
	if rule.Rule != "" {
		lines = append(lines, fmt.Sprintf("规则口径：%s %s · 负责人 %s · 只认源端回读关单",
			rule.Rule, rule.Title, orDash(rule.Owner)))
	}
	for _, h := range in.History {
		actor := strings.TrimSpace(h.Actor)
		if actor == "" {
			actor = "系统"
		}
		line := fmt.Sprintf("催办记录 · %s %s：%s（%s）", cosalertsTime(h.At), actor,
			strings.TrimSpace(h.Action), strings.TrimSpace(h.Note))
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// cosRoleHomeTeamTabs 【智能体团队】三 tab：会话 / 开始 / 团队。
func (a *App) cosRoleHomeTeamTabs(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosRoleHomeState,
	in cosBoardInstance, rule cosAlertRule) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(12, 0, 0, 0).Children(func() {
		ui.Text(c, "智能体团队").FontSize(textBody).FontWeight(700).TextColor(p.Foreground).Shrink(0)
		ui.Row(c).Shrink(0).Gap(2).Background(p.Muted.Alpha(0.5)).Radius(radiusSm).Padding(2).Children(func() {
			for _, tab := range []struct{ key, label string }{
				{"session", "会话"}, {"start", "开始"}, {"team", "团队"},
			} {
				active := st.teamTab == tab.key
				bg := p.Background
				if active {
					bg = p.Primary
				}
				tb := ui.ButtonBase(c.Key(s.key("rh-tab-"+tab.key))).Shrink(0).Padding(2, 8).Radius(radiusSm).
					Background(bg).Label(tab.label)
				fg := p.MutedForeground
				if active {
					fg = p.Background
				}
				tb.Children(func() { ui.Text(c, tab.label).FontSize(textXs).TextColor(fg).MaxLines(1) })
				if tb.Clicked() {
					st.teamTab = tab.key
				}
			}
		})
	})
	switch st.teamTab {
	case "start":
		a.cosRoleHomeStartTab(c, s, p, st, in, rule)
	case "team":
		a.cosRoleHomeTeamTab(c, s, p, in, rule)
	default:
		a.cosRoleHomeSessionTab(c, s, p, st, in, rule)
	}
}

// cosRoleHomeSessionTab 会话：人机交接时间线（派生 + 真实 History + 本页人点记录）。
func (a *App) cosRoleHomeSessionTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosRoleHomeState,
	in cosBoardInstance, rule cosAlertRule) {
	entries := cosRoleHomeSessionOf(in, rule)
	if st.sessionLog != nil {
		entries = append(entries, st.sessionLog["flow:"+in.ID]...)
	}
	if len(entries) == 0 {
		ui.Text(c, "暂无任务动态（Agent 巡检记录在详情折叠里；你在本页的操作会记在这里）").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
		return
	}
	ui.Text(c, "任务动态（系统自动记录）。本页点的「开始团队会话」只记在这里，不会通知或启动 Agent。").
		FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 2, 0).Wrap()
	ui.Column(c).FillWidth().Margin(4, 0, 0, 0).Children(func() {
		for _, e := range entries {
			ink := p.MutedForeground
			switch e.Tone {
			case "agent":
				ink = cvIndAmber(p)
			case "human":
				ink = p.Primary
			case "done":
				ink = cosIndGreen(p)
			}
			ui.Text(c, e.Who+" · "+e.At).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).MaxLines(1)
			ui.Text(c, e.Text).FontSize(textXs).TextColor(ink).Margin(0, 0, 0, 2).Wrap()
		}
	})
}

// cosRoleHomeStartTab 开始：按流程步骤（Agent 已做 / 轮到你 / 待回读）+ 开始团队会话。
func (a *App) cosRoleHomeStartTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosRoleHomeState,
	in cosBoardInstance, rule cosAlertRule) {
	steps := cosRoleHomeHandbookOf(in, roleLabelOf(s))
	if len(steps) == 0 {
		ui.Text(c, "该任务没有流程步骤手册（开始页按规则手册在后续补齐）").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
	} else {
		ui.Column(c).FillWidth().Margin(4, 0, 0, 0).Children(func() {
			for _, hb := range steps {
				dot := p.MutedForeground
				stateTxt := "待回读"
				switch hb.State {
				case "done":
					dot = cosIndGreen(p)
					stateTxt = "已完成"
				case "current":
					dot = p.Primary
					stateTxt = "轮到你"
				}
				ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Margin(0, 0, 4, 0).Children(func() {
					ui.Box(c).Width(7).Height(7).Radius(999).Background(dot).Margin(3, 0, 0, 0).Shrink(0)
					ui.Column(c).Grow(1).MinWidth(0).Children(func() {
						ui.Text(c, hb.Text).FontSize(textXs).TextColor(p.Foreground).Wrap()
						ui.Text(c, hb.By+" · "+stateTxt).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
					})
				})
			}
		})
	}
	ui.Row(c).FillWidth().Margin(8, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Button(c.Key(s.key("rh-start-session")), "开始团队会话").Shrink(0).OnClick(func() {
			// 只记在本页：不写后端、不通知或启动 Agent，也不推进任务。
			cosRoleHomeLog(st, "flow:"+in.ID, "你", "点了「开始团队会话」。仅在本页记录，不会通知或启动 Agent，也不会推进任务。")
			st.teamTab = "session"
		})
		ui.Text(c, "仅在本页留一条记录，不会通知或启动 Agent").FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
	})
}

// cosRoleHomeTeamTab 团队：专家在做什么/等什么/已完成/未涉及。
func (a *App) cosRoleHomeTeamTab(c *ui.Context, s *cosPanel, p *theme.Palette, in cosBoardInstance, rule cosAlertRule) {
	// P0-1：原「成员名单」改为资源池五字段卡（A-agent §8.3）；不展示假的执行者形象。
	_ = in
	_ = rule
	ui.Text(c, "资源池状态").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(4, 0, 0, 0)
	a.cosResourcePoolCard(c, s, p)
}

// cosRoleHomeApprovalDetail 审批任务详情（单号+问题+chips+批准/驳回+依据折叠）。
func (a *App) cosRoleHomeApprovalDetail(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosRoleHomeState,
	mine []cosApproval) {
	id := strings.TrimPrefix(st.selected, "ap:")
	var ap *cosApproval
	for i := range mine {
		if mine[i].ID == id {
			ap = &mine[i]
			break
		}
	}
	if ap == nil {
		ui.Text(c, "该审批已不在待你确认列表（可能已处理/过期）").FontSize(textXs).TextColor(p.MutedForeground)
		return
	}
	ui.Text(c, cosHumanWorkbenchText(cosApprovalDisplayTitle(*ap))).FontSize(textBody).FontWeight(700).TextColor(p.Foreground).Margin(4, 0, 0, 0).Wrap()
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		ui.Text(c, cosRoleHomeApprovalSubjectOrDash(*ap)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		ui.Button(c.Key(s.key("rh-d-ap-copy")), "复制").Shrink(0).OnClick(func() {
			c.WriteClipboard(cosRoleHomeApprovalSubjectOrDash(*ap))
			s.note = "已复制"
		})
	})
	cosRoleHomeChips(c, p, cosRoleHomeApprovalChips(*ap))
	ui.Column(c).FillWidth().Padding(8, 10).Radius(radiusSm).Margin(8, 0, 0, 0).
		Border(1, p.Border.Alpha(0.7)).Background(p.Muted.Alpha(0.25)).Children(func() {
		ui.Text(c, "下一步：你拍板（批准后写源端并回读；驳回退回补充依据）").FontSize(textXs).TextColor(p.Foreground).Wrap()
		if fact := strings.TrimSpace(cosApprovalFacts(*ap)); fact != "" {
			ui.Text(c, "依据："+fact).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
	})
	ui.Row(c).FillWidth().Margin(8, 0, 0, 0).AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
		ui.PrimaryButton(c, "批准").Key(s.key("rh-d-ap-ok-" + ap.ID)).Shrink(0).
			OnClick(func() { a.cosRoleHomeDecide(s, ap.ID, true) })
		ui.Button(c.Key(s.key("rh-d-ap-no-"+ap.ID)), "驳回").Shrink(0).
			OnClick(func() { a.cosRoleHomeDecide(s, ap.ID, false) })
		ui.Button(c.Key(s.key("rh-d-ap-go-"+ap.ID)), "去处理").Shrink(0).OnClick(func() {
			st.dirty = true
			cosapprUI().selected = ap.ID
			a.cosEnterSection(s, cosSecApprovals)
		})
	})
	ev := strings.TrimSpace(ap.describe())
	if fact := strings.TrimSpace(cosApprovalFacts(*ap)); fact != "" {
		if ev != "" {
			ev += "\n"
		}
		ev += "依据：" + fact
	}
	if strings.TrimSpace(ev) != "" {
		cosHumanTechFoldWithLabel(c, p, "rh-d-ap-ev-"+ap.ID, "原因与依据", ev)
	}
	// 会话（审批也走人机交接：提交 → 你拍板 → 回读）。
	a.cosRoleHomeApprovalSession(c, s, p, st, *ap)
}

// cosRoleHomeApprovalSession 审批详情的时间线（真实字段 + 本页人点记录）。
func (a *App) cosRoleHomeApprovalSession(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosRoleHomeState,
	ap cosApproval) {
	ui.Text(c, "智能体团队").FontSize(textBody).FontWeight(700).TextColor(p.Foreground).Margin(12, 0, 0, 0)
	entries := []cosRoleHomeSessionEntry{{
		At: cosalertsTime(ap.RequestedAt), Who: orDash(ap.AgentID),
		Text: "提交「" + cosRoleHomeApprovalWhat(ap) + "」待你拍板。", Tone: "agent",
	}}
	if strings.TrimSpace(ap.DecidedBy) != "" {
		entries = append(entries, cosRoleHomeSessionEntry{
			At: cosalertsTime(ap.DecidedAt), Who: ap.DecidedBy, Text: "已拍板。", Tone: "done"})
	}
	if st.sessionLog != nil {
		entries = append(entries, st.sessionLog["ap:"+ap.ID]...)
	}
	ui.Column(c).FillWidth().Margin(4, 0, 0, 0).Children(func() {
		for _, e := range entries {
			ink := p.MutedForeground
			if e.Tone == "human" {
				ink = p.Primary
			}
			ui.Text(c, e.Who+" · "+e.At).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).MaxLines(1)
			ui.Text(c, e.Text).FontSize(textXs).TextColor(ink).Margin(0, 0, 0, 2).Wrap()
		}
	})
}

// cosRoleHomeR5Detail R5 详情：口径 + 真实动作（已核对并通知 IT / 发给数据运维）。
func (a *App) cosRoleHomeR5Detail(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosRoleHomeState,
	r cosAlertRule) {
	ui.Text(c, "R5 订单缺客户名").FontSize(textBody).FontWeight(700).TextColor(p.Foreground).Margin(4, 0, 0, 0)
	ui.Text(c, fmt.Sprintf("%d 条命中 · 平台无补录口：补名在源端 WayLink，由盛包数据运维处理，回读自动销项", r.Count)).
		FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
	cosRoleHomeChips(c, p, cosRoleHomeAlertChips(r))
	ui.Column(c).FillWidth().Padding(8, 10).Radius(radiusSm).Margin(8, 0, 0, 0).
		Border(1, p.Border.Alpha(0.7)).Background(p.Muted.Alpha(0.25)).Children(func() {
		ui.Text(c, "下一步："+cosRoleHomeNextStep(r)).FontSize(textXs).TextColor(p.Foreground).Wrap()
		ui.Text(c, "负责人：盛包数据运维（源端 WayLink）").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
	})
	ui.Row(c).FillWidth().Margin(8, 0, 0, 0).AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
		if s.client != nil && s.client.cosCanOperate() {
			if st.r5Busy {
				ui.Text(c, "发送中…").FontSize(textXs).TextColor(p.MutedForeground)
			} else {
				ui.PrimaryButton(c, "已核对并通知 IT").Key(s.key("rh-d-r5-notify")).Shrink(0).
					OnClick(func() { a.cosRoleHomeR5Notify(s, r) })
			}
		}
		a.cosAlertMentionBtn(c, s, p, cosRoleHomeR5MentionRule(r))
		ui.Button(c.Key(s.key("rh-d-r5-alerts")), "去异常页").Shrink(0).OnClick(func() {
			st.dirty = true
			a.cosEnterSection(s, cosSecAlerts)
		})
	})
	a.cosAlertMentionPanel(c, s, p, cosRoleHomeR5MentionRule(r))
	if st.r5Err != "" {
		cosHumanErrorBlock(c, p, "rh-d-r5-err", st.r5Err)
	}
	// 样例订单（可点开单详情）。
	shown := 0
	for _, sp := range r.Samples {
		if shown >= 5 {
			break
		}
		if line := cosRoleHomeSampleLine(sp); line != "" {
			if cosRoleHomeSampleClickable(sp) {
				sb := ui.ButtonBase(c.Key(s.key("rh-d-r5-order-" + itoa(shown)))).FillWidth().AlignItems(ui.Center).Label(line)
				sb.Children(func() {
					ui.Text(c, "· "+line).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
				})
				if sb.Clicked() {
					st.dirty = true
					a.cosOrderMonitorSelect(s, sp.ExternalID)
					a.cosEnterSection(s, cosSecOrderMonitor)
				}
			} else {
				ui.Text(c, "· "+line).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).MaxLines(1).Ellipsis("…")
			}
			shown++
		}
	}
	// 会话（通知 IT → 等源端回读 → 闭单）。
	ui.Text(c, "智能体团队").FontSize(textBody).FontWeight(700).TextColor(p.Foreground).Margin(12, 0, 0, 0)
	entries := []cosRoleHomeSessionEntry{{
		At: cosalertsTime(time.Now().Format(time.RFC3339)), Who: "履约值班 Agent",
		Text: fmt.Sprintf("巡检命中 R5：%d 条订单缺客户名，平台无补录口，需通知盛包数据运维在源端 WayLink 补名。", r.Count),
		Tone: "agent",
	}}
	if st.sessionLog != nil {
		entries = append(entries, st.sessionLog["r5"]...)
	}
	ui.Column(c).FillWidth().Margin(4, 0, 0, 0).Children(func() {
		for _, e := range entries {
			ink := p.MutedForeground
			if e.Tone == "human" {
				ink = p.Primary
			}
			ui.Text(c, e.Who+" · "+e.At).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).MaxLines(1)
			ui.Text(c, e.Text).FontSize(textXs).TextColor(ink).Margin(0, 0, 0, 2).Wrap()
		}
	})
}

// cosRoleHomeAdvance 确认并推进：复用 cosBoardAdvance；成功追加会话记录 + toast + 重拉本页。
func (a *App) cosRoleHomeAdvance(s *cosPanel, in cosBoardInstance) {
	st := cosRoleHomeGet()
	if s.client == nil || !s.client.cosCanOperate() || st.advBusy[in.ID] {
		return
	}
	lbl := strings.TrimSpace(cosHumanWorkbenchText(in.AdvanceLabel))
	if lbl == "" {
		lbl = "推进"
	}
	st.advBusy[in.ID] = true
	delete(st.advErr, in.ID)
	client, id := s.client, in.ID
	go func() {
		res, err := client.cosBoardAdvance(id, cosboardAdvanceAction(in), "")
		a.cosMutateState(s, func() {
			st.advBusy[id] = false
			if err != nil {
				st.advErr[id] = err.Error()
				return
			}
			next := ""
			if res != nil && res.Instance != nil {
				next = cosHumanWorkbenchText(res.Instance.CurrentStepName)
			}
			if next != "" {
				s.note = "已推进（" + lbl + "）→ " + next
				cosRoleHomeLog(st, "flow:"+id, "你", "确认并推进（"+lbl+"）→ "+next)
			} else {
				s.note = "已推进（" + lbl + "）"
				cosRoleHomeLog(st, "flow:"+id, "你", "确认并推进（"+lbl+"）")
			}
			a.cosRoleHomeRefresh(s)
		})
	}()
}
