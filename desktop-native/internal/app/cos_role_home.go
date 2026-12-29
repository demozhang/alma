package app

// COS 岗位首页「我的工作」（cos_role_home.go）：非 owner 岗位在工作台分区
// （cosSecWorkbench）看到的首页——【订单任务闭环台】（创始人 2026-12-30 总原则拍板）：
//
// agent + 人协调跟踪订单任务到闭单是根本目的；本页不是展示/解释页，是可操作的任务台：
//
//	① 需要你处理/拍板：当前步骤是人的 manual/审批且归当前账号的任务——
//	   待批审批（批准/驳回）+ 我名下可推进流程（确认并推进）+ R5 数据质量卡（平台无
//	   补录口 → 通知盛包数据运维在源端补名，等回读）。
//	② Agent 跟进中：我名下进行中但当前步骤无人工动作（等源端回读/等别人）——显示
//	   等谁/等什么/多久；可 @催办（发 #订单·履约，人点才发）。
//	③ 已回读闭单：只认源端回读关单的我名下流程（关闭原因/时间，只读）。
//
// 每张任务卡：源单号（Order.OrderNo；非订单对象如应收/客户/对账行用业务 object_id）
// + 客户/商品 → 问题短名（规则/流程名）+ 关键参数 chips（从命中规则的 sample.status/
// reason 解析，拿不到不编）→ 谁做什么（一句短动作）→ 真实按钮（确认并推进/催办/
// 批准/驳回/复制单号/看详情）；不放假按钮。Agent 巡检报告、规则长解释、流程步骤、
// 催办记录全部降为详情/折叠证据，不铺首屏。没有单号/对象的汇总只做背景与入口。
//
// 过滤口径：审批用 cosWbApprovalVisible（过期排除 + cosCanDecideApproval 分工判定）；
// 异常按岗位规则 cosWorkRuleForRole；流程 workflows?mine=true 拉回后必须再用
// cosBoardMineMatch(in, uid, email) 前端兜底（staging/prod 新版服务端过滤、本地 8010
// 旧版回全量），不猜文字 owner。写口全部复用既有 helper：cosDecide（批准/驳回）、
// cosBoardAdvance（确认并推进）、cosBoardPostMessage+提及面板（催办/通知）、
// cosOrderMonitorSelect（看单详情）。
//
// 首屏只拉这三块数据（approval-settings / approvals / alerts / workflows?mine=true）：
// 不拉「今日工作」的逐单变化 / 7 日交付计划 / 全量流程板 / operations-brief。
// 只改本文件与 cos_role_home_test.go。

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosRoleHomeContent 工作台分区按岗位分流（底座契约，cos_sections.go cosMainShell 调用）。
// owner / platform 走现有全局工作台，语义不变；其余岗位走「我的工作」。
func (a *App) cosRoleHomeContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	switch cosRoleProfileOf(s) {
	case cosProfileOwner, cosProfilePlatform:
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
	// 上一轮成功拉到的报警快照（「已不命中」对比基线；换租户/账号清空，拉取失败保留旧基线不误报）。
	prevAlerts []cosAlertRule
}

var cosRoleHomeSt *cosRoleHomeState

func cosRoleHomeGet() *cosRoleHomeState {
	if cosRoleHomeSt == nil {
		cosRoleHomeSt = &cosRoleHomeState{advBusy: map[string]bool{}, advErr: map[string]string{}}
	}
	return cosRoleHomeSt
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
		st.prevAlerts = nil // 换租户/换账号：报警「已不命中」基线重来
	}
	st.loading, st.err, st.sig, st.dirty = true, "", sig, false
	st.apprErr, st.alertsErr, st.flowsErr = "", "", ""
	go func() {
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
			// 三块全失败 → 整页错误（部分失败只进对应块，不整页报错）。
			if data.Pending == nil && data.Alerts == nil && data.Flows == nil {
				st.err = "审批、异常与流程数据都拉取失败，请重试"
			}
		})
	}()
}

// cosRoleHomePull 顺序拉本页三块数据（设置先行，审批分工过滤依赖它）。
// 纯客户端读方法（测试可 httptest 断言只调这四个端点）。
func (c *cosClient) cosRoleHomePull() (d *cosRoleHomeData, apprErr, alertsErr, flowsErr error) {
	c.fetchApprovalSettings()
	d = &cosRoleHomeData{}
	if p, err := c.pending(); err == nil {
		d.Pending = p
	} else {
		apprErr = err
	}
	if al, err := c.cosAlerts(); err == nil && al != nil {
		d.Alerts = al.Alerts
	} else if err != nil {
		alertsErr = err
	}
	if mine, err := c.cosWorkflowsMine(200); err == nil {
		d.Flows = mine
	} else {
		flowsErr = err
	}
	return d, apprErr, alertsErr, flowsErr
}

// cosRoleHomeRefresh 「刷新」/各块「重试」共用：清 sig 重拉三块。
func (a *App) cosRoleHomeRefresh(s *cosPanel) {
	st := cosRoleHomeGet()
	st.sig = ""
	a.cosRoleHomeEnsure(s)
}

// ---- 过滤口径（纯函数，测试靶）----

// cosRoleHomeApprovalsSplit 全量待批按「当前账号能否确认」分两组：
// mine = cosWbApprovalVisible（过期排除 + cosCanDecideApproval 审批分工判定，与工作台
// 同一口径）；others = 其余（他人分工/已过期），只如实计数提示，绝不冒充「待我确认」。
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

// cosRoleHomeAlertsFor 本岗异常过滤+排序：按岗位规则（cosWorkRuleForRole，与今日工作
// cosWorkAlertsFor 同口径）过滤；error→warn→info 排序，同档按命中条数降序。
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

// cosRoleHomeRuleHint 异常相关口径标注（R5 无平台补录口等，后台小字用）。
func cosRoleHomeRuleHint(roleLabel string) string {
	if rules, ok := cosWorkRoleRules[roleLabel]; ok && len(rules) > 0 {
		return "按岗位职责过滤：" + roleLabel + " → " + strings.Join(rules, "/")
	}
	return "岗位未配置规则映射，显示全部异常"
}

// cosRoleHomeFlowView 流程过滤结果（三栏口径：需要你处理 / Agent 跟进中 / 已回读闭单）。
type cosRoleHomeFlowView struct {
	Action         []cosBoardInstance // 需要你处理：我名下 · 本岗规则内 · in_progress 且可推进
	Waiting        []cosBoardInstance // Agent 跟进中：我名下 · 本岗规则内 · in_progress 但无人工步
	Closed         []cosBoardInstance // 已回读闭单：我名下 · 本岗规则内 · 关单且关闭原因是源端回读
	OtherClosed    int                // 我名下关单但非源端回读（不认闭环，只如实计数）
	MineTotal      int                // 我名下流程总数（cosBoardMineMatch 账号口径）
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

// cosRoleHomeFlows 流程过滤（前端兜底）：服务端 mine=true 新旧两版行为不同
// （staging/prod 按账号过滤、本地 8010 旧版回全量），拿到后必须再按
// cosBoardMineMatch(in, uid, email) 精确过滤（没绑 owner_account 的不算我的）；
// 再过岗位规则 cosWorkRuleForRole；然后按状态分三栏。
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
	// 等待栏按更新时间倒序（解析不了的保持后端顺序）；闭环栏按关单时间倒序。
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
// 单号口径（创始人钉死）：订单规则用 Order.OrderNo（不用内部 ObjectID）；
// 非订单对象（R12 应收 / R14 客户 / R15 对账行）ObjectID 即业务单号才可用。
type cosRoleHomeFlowCard struct {
	Name       string // 流程名（空则 RuleID，再空「流程」）
	OrderNo    string // 源单号（Order.OrderNo | 非订单对象 ObjectID | 未关联单号）
	Detail     string // 客户 · 商品 · 业务日 · 当前步骤 · 状态 · 更新时间
	Owner      string // 负责人（owner_account.display_name | owner 文本）
	WaitText   string // 等待多久（UpdatedAt 距今，解析不了为空）
	ClosedText string // 闭环文案：关闭原因 + 关单时间（closed 卡；解析不了如实略过）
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
		fc.OrderNo = strings.TrimSpace(in.ObjectID) // 非订单对象：ObjectID 即业务单号（应收/客户/对账行）
	}
	if fc.OrderNo == "" {
		fc.OrderNo = "未关联单号"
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

// cosRoleHomeNotHit 上一轮还命中、这一轮已不再命中的规则（背景计数用，不做主卡）。纯函数，测试靶。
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

// cosRoleHomeApprovalSubject 审批行的「对象/单号」：payload 里有单号就显示单号
// （order_no / platform_task_no / task_no / external_id，含 params 嵌套与批量 task_nos），
// 没有就写清申请对象（清理快照/整组换车/对账补漏）；都取不到返回空（渲染侧如实不编）。
// 纯函数，测试靶。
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

// cosRoleHomeApprovalCount 审批涉及的数量（payload count / summary eligible_count·task_count /
// external_ids 条数）；取不到返回 0（不编）。纯函数，测试靶。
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

// cosRoleHomeApprovalWhat 审批「要批什么」：业务动作按 payload.params.kind 细化
// （cosApprovalActionText 对 shengbao.business_action 只给「业务操作」，这里补 kind 口径，
// kind 值来自后端 approval_settings 固定动作目录，不编）；其余动作沿用既有文案。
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

// cosRoleHomeApprovalChips 审批卡的关键参数小标签：对象/单号、金额、数量、风险等级。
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

// cosRoleHomeSampleLine 样例订单一行：单号 + 客户 + 商品 + 状态
// （缺字段如实略过；敏感租户 external_id 被后端掩码为 *** 时原样显示不编）。纯函数，测试靶。
func cosRoleHomeSampleLine(sp cosAlertSample) string {
	parts := make([]string, 0, 5)
	if id := strings.TrimSpace(sp.ExternalID); id != "" {
		parts = append(parts, "单号 "+id)
	}
	for _, v := range []string{sp.Customer, sp.Goods, sp.Status} {
		if s := strings.TrimSpace(v); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " · ")
}

// cosRoleHomeSampleClickable 样例订单能否点开单详情（external_id 存在且未被掩码）。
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

// cosRoleHomeSampleChips 某规则某条样例订单的关键参数小标签：从 sample 的 status/reason
// 解析（R9 应拣/实拣/少拣、R10 计划/已拣/已发/批次/尚差、R11 异常单/数量、R12 未收/到期、
// R15 送货/系统下单/差异、其余规则业务日+状态）；解析不到就只给能拿到的，不编。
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

// cosRoleHomeAlertChips 规则级 chips = 首条样例的 chips（R5 卡等汇总卡用）。
func cosRoleHomeAlertChips(r cosAlertRule) []string {
	if len(r.Samples) == 0 {
		return nil
	}
	return cosRoleHomeSampleChips(r.Rule, r.Samples[0])
}

// cosRoleHomeNextStep 规则级一句短动作（谁做什么）。参数能从样例解析就带具体数字，
// 拿不到就用不含数字的口径文案；R5 如实写平台无补录口（创始人核实）。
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
		return "平台无补录口，通知盛包数据运维在源端补名，等回读"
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
	Rule  cosAlertRule // 命中的规则（零值=无匹配，如实不编）
	Chips []string     // 该单关键参数（匹配样例解析；无样例为空）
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

// ---- 视图 ----

// cosMyWorkHomeContent 岗位「我的工作」页：订单任务闭环台三栏。
func (a *App) cosMyWorkHomeContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosRoleHomeEnsure(s)
	st := cosRoleHomeGet()
	ui.Column(c.Key("cos-role-home")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 12).AlignItems(ui.Center).Children(func() {
			title := "我的工作"
			if s.client != nil {
				if rl := strings.TrimSpace(s.client.cosRoleDisplay()); rl != "" {
					title = "我的工作 · " + rl
				}
			}
			ui.Text(c, title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
			ui.Button(c.Key(s.key("rh-refresh")), "刷新").Shrink(0).OnClick(func() { a.cosRoleHomeRefresh(s) })
		})
		ui.Text(c, "订单任务闭环：需要你处理/拍板 → Agent 跟进中 → 已回读闭单；每卡给真实动作，Agent 报告收进详情").
			FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Padding(0, 12, 4, 12).MaxLines(1).Ellipsis("…")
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
		roleLabel := ""
		if s.client != nil {
			_, _, _, roleLabel, _ = s.client.myIdentity()
		}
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
		// 需要你处理：审批（拍板）+ 可推进流程 + R5 数据质量卡（平台无补录口 → 通知数据运维）。
		nAction := len(mine) + len(view.Action)
		if r5 := cosRoleHomeFindRule(alertRows, "R5"); r5 != nil {
			nAction++
		}
		nWaiting := len(view.Waiting)
		nClosed := len(view.Closed)
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(10).Padding(12).Children(func() {
				a.cosRoleHomeCol(c, s, p, fmt.Sprintf("需要你处理/拍板（%d）", nAction), func() {
					a.cosRoleHomeActionColumn(c, s, p, st, mine, others, alertRows, view, now)
				})
				a.cosRoleHomeCol(c, s, p, fmt.Sprintf("Agent 跟进中（%d）", nWaiting), func() {
					a.cosRoleHomeWaitingColumn(c, s, p, st, view, d.Alerts, now)
				})
				a.cosRoleHomeCol(c, s, p, fmt.Sprintf("已回读闭单（%d）", nClosed), func() {
					a.cosRoleHomeClosedColumn(c, s, p, st, view, notHitN, now)
				})
			})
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

// cosRoleHomeFindRule 找一条规则（nil=无）。
func cosRoleHomeFindRule(rows []cosAlertRule, rule string) *cosAlertRule {
	for i := range rows {
		if rows[i].Rule == rule {
			return &rows[i]
		}
	}
	return nil
}

// roleLabelOf 当前账号岗位中文名（空则空串）。
func roleLabelOf(s *cosPanel) string {
	if s == nil || s.client == nil {
		return ""
	}
	_, _, _, rl, _ := s.client.myIdentity()
	return rl
}

// cosRoleHomeActionColumn ① 需要你处理/拍板：审批卡 + 可推进任务卡 + R5 数据质量卡。
func (a *App) cosRoleHomeActionColumn(c *ui.Context, s *cosPanel, p *theme.Palette,
	st *cosRoleHomeState, mine, others []cosApproval, alertRows []cosAlertRule, view cosRoleHomeFlowView, now time.Time) {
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
	// R5 数据质量卡：平台无补录口 → 通知盛包数据运维在源端补名，等回读（真实动作=发频道）。
	if r5 := cosRoleHomeFindRule(alertRows, "R5"); r5 != nil {
		a.cosRoleHomeR5Card(c, s, p, *r5)
		shown++
	}
	// 可推进流程任务卡。
	if st.flowsErr != "" {
		cosErrLine(c, p, st.flowsErr)
		ui.Button(c.Key(s.key("rh-flow-retry")), "重试").Shrink(0).OnClick(func() { a.cosRoleHomeRefresh(s) })
	} else {
		for i := range view.Action {
			a.cosRoleHomeTaskActionRow(c, s, p, cosRoleHomeTaskOf(view.Action[i], alertRows, now))
			shown++
		}
	}
	// 命中规则但没有你的任务卡的：背景 + 入口（不做主卡）。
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
	if shown == 0 && st.apprErr == "" && st.alertsErr == "" && st.flowsErr == "" {
		cosEmptyLine(c, p, "当前没有需要你处理的订单任务 ✓")
	}
}

// cosRoleHomeRuleHasTask 该规则是否已有任务卡覆盖（我名下任一流程属于该规则）。
func cosRoleHomeRuleHasTask(rule string, view cosRoleHomeFlowView) bool {
	for _, in := range append(append(append([]cosBoardInstance{}, view.Action...), view.Waiting...), view.Closed...) {
		if in.RuleID == rule {
			return true
		}
	}
	return false
}

// cosRoleHomeWaitingColumn ② Agent 跟进中：等源端或别人，显示等谁/等什么/多久；可 @催办。
func (a *App) cosRoleHomeWaitingColumn(c *ui.Context, s *cosPanel, p *theme.Palette,
	st *cosRoleHomeState, view cosRoleHomeFlowView, alerts []cosAlertRule, now time.Time) {
	if st.flowsErr != "" {
		cosErrLine(c, p, st.flowsErr)
		ui.Button(c.Key(s.key("rh-flow-retry")), "重试").Shrink(0).OnClick(func() { a.cosRoleHomeRefresh(s) })
		return
	}
	if len(view.Waiting) == 0 {
		cosEmptyLine(c, p, "没有 Agent 跟进中的订单任务 ✓")
		return
	}
	for i := range view.Waiting {
		a.cosRoleHomeTaskWaitingRow(c, s, p, cosRoleHomeTaskOf(view.Waiting[i], alerts, now))
	}
}

// cosRoleHomeClosedColumn ③ 已回读闭单：只认源端回读（关闭原因/时间，只读）。
func (a *App) cosRoleHomeClosedColumn(c *ui.Context, s *cosPanel, p *theme.Palette,
	st *cosRoleHomeState, view cosRoleHomeFlowView, notHitN int, now time.Time) {
	n := 0
	if st.flowsErr != "" {
		cosErrLine(c, p, st.flowsErr)
		ui.Button(c.Key(s.key("rh-flow-retry")), "重试").Shrink(0).OnClick(func() { a.cosRoleHomeRefresh(s) })
		n++
	}
	for i := range view.Closed {
		a.cosRoleHomeTaskClosedRow(c, s, p, cosRoleHomeFlowCardOf(view.Closed[i], now))
		n++
	}
	// 背景计数（不做主卡）：本轮已不命中的规则 + 非回读关单。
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
	if n == 0 && len(extra) == 0 {
		cosEmptyLine(c, p, "没有已回读闭单的订单任务 ✓")
	}
}

// cosRoleHomeApprovalRow 审批卡（待你拍板）：标题=要批什么 + 风险/超期；chips（对象/
// 金额/数量/风险）；真实按钮 批准/驳回 + 复制单号 + 去处理。
func (a *App) cosRoleHomeApprovalRow(c *ui.Context, s *cosPanel, p *theme.Palette, ap *cosApproval, now time.Time) {
	st := cosRoleHomeGet()
	row := cosWbRowBase(c, s.key("rh-ap-"+ap.ID), p)
	row.Children(func() {
		title := cosHumanWorkbenchText(cosApprovalDisplayTitle(*ap))
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
			g2Badge(c, "拍板", cvIndAmber(p), ui.Color{}, p.Border)
			ui.Text(c, title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if r := ap.risk(); r != "" {
				g2Badge(c, riskLabel(r), cosRiskColor(p, r), ui.Color{}, p.Border)
			}
			if cosApprOverdue(*ap, now) {
				ui.Text(c, "已超时").FontSize(textXs).TextColor(p.Destructive).Shrink(0).MaxLines(1)
			} else if age := cosApprAgeMinutes(*ap, now); age > 0 {
				ui.Text(c, "等了 "+cosAgeLabel(age)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			}
		})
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
			ui.Button(c.Key(s.key("rh-ap-go-"+ap.ID)), "去处理").Shrink(0).OnClick(func() {
				st.dirty = true
				cosapprUI().selected = ap.ID
				a.cosEnterSection(s, cosSecApprovals)
			})
		})
	})
}

// cosRoleHomeDecide 批准/驳回：复用 cosDecide（既有写口+反馈+错误处理）；
// POST 异步落库后重拉本页三块，让结果落回「我的工作」（幂等，重复点击无害）。
func (a *App) cosRoleHomeDecide(s *cosPanel, id string, approve bool) {
	a.cosDecide(s, id, approve)
	time.AfterFunc(1200*time.Millisecond, func() {
		if cur, _ := s.client.tenantInfo(); cur == "" {
			return
		}
		a.cosRoleHomeRefresh(s)
	})
}

// cosRoleHomeR5Card R5 数据质量卡（创始人口径）：平台无补录口，补名在源端 WayLink 由
// 盛包数据运维做，回读自动销项——真实动作 = 通知数据运维（发 #订单·履约），不放假按钮。
func (a *App) cosRoleHomeR5Card(c *ui.Context, s *cosPanel, p *theme.Palette, r cosAlertRule) {
	st := cosRoleHomeGet()
	mentionRule := r
	mentionRule.Owner = "盛包数据运维"
	mentionRule.Title = "订单缺客户名（源端 WayLink 补名）"
	row := cosWbRowBase(c, s.key("rh-alert-"+r.Rule), p)
	row.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
			cosStatusPill(c, p, "提示")
			ui.Text(c, "R5 订单缺客户名").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			ui.Text(c, fmt.Sprintf("%d 条命中", r.Count)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
		})
		cosRoleHomeChips(c, p, cosRoleHomeAlertChips(r))
		ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "下一步："+cosRoleHomeNextStep(r)).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
		})
		ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			a.cosAlertMentionBtn(c, s, p, mentionRule) // 一键催办（草稿 @盛包数据运维）
			ui.Button(c.Key(s.key("rh-alert-go-"+r.Rule)), "去异常页").Shrink(0).OnClick(func() {
				st.dirty = true
				a.cosEnterSection(s, cosSecAlerts)
			})
		})
		a.cosAlertMentionPanel(c, s, p, mentionRule)
		// 样例订单列表（2-3 条，可点开单详情）。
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
						a.cosOrderMonitorSelect(s, sp.ExternalID)
						a.cosEnterSection(s, cosSecOrderMonitor)
					}
				} else {
					ui.Text(c, "· "+line).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).MaxLines(1).Ellipsis("…")
				}
				shown++
			}
		}
	})
}

// cosRoleHomeTaskActionRow ① 栏任务卡：源单号+客户/商品 + 问题短名 + 关键参数 chips +
// 真实动作「确认并推进」（cosBoardAdvance）+ 复制单号 + 看详情；Agent 报告/步骤收进折叠。
func (a *App) cosRoleHomeTaskActionRow(c *ui.Context, s *cosPanel, p *theme.Palette, t cosRoleHomeTask) {
	st := cosRoleHomeGet()
	in, fc := t.In, t.Card
	row := cosWbRowBase(c, s.key("rh-flow-"+in.ID), p)
	row.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
			g2Badge(c, "推进", p.Primary, ui.Color{}, p.Border)
			ui.Text(c, "单号 "+fc.OrderNo+" · "+fc.Name).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		})
		if fc.Detail != "" {
			ui.Text(c, fc.Detail).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(2).Wrap()
		}
		cosRoleHomeChips(c, p, t.Chips)
		ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			if s.client != nil && s.client.cosCanOperate() {
				if st.advBusy[in.ID] {
					ui.Text(c, "推进中…").FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
				} else {
					lbl := strings.TrimSpace(cosHumanWorkbenchText(in.AdvanceLabel))
					if lbl == "" {
						lbl = "本步已完成"
					}
					ui.PrimaryButton(c, "确认并推进").Key(s.key("rh-flow-adv-" + in.ID)).Shrink(0).
						OnClick(func() { a.cosRoleHomeAdvance(s, in) })
					ui.Text(c, "下一步："+lbl).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				}
			}
			cb := ui.Button(c.Key(s.key("rh-flow-copy-"+in.ID)), "复制单号").Shrink(0)
			cb.OnClick(func() {
				c.WriteClipboard(fc.OrderNo)
				s.note = "已复制单号 " + fc.OrderNo
			})
			ui.Button(c.Key(s.key("rh-flow-go-"+in.ID)), "看详情").Shrink(0).OnClick(func() {
				st.dirty = true
				if t.Rule.Rule != "" {
					a.cosboardOpenRule(s, t.Rule.Rule)
				} else {
					a.cosEnterSection(s, cosSecBoard)
				}
			})
		})
		if e := st.advErr[in.ID]; e != "" {
			cosHumanErrorBlock(c, p, "rh-flow-err-"+in.ID, e)
		}
	})
}

// cosRoleHomeTaskWaitingRow ② 栏任务卡：Agent 跟进中——等谁/等什么/多久；
// 真实动作：@催办（发频道）+ 复制单号 + 看详情。本栏不给推进按钮（无人工步，不放假按钮）。
func (a *App) cosRoleHomeTaskWaitingRow(c *ui.Context, s *cosPanel, p *theme.Palette, t cosRoleHomeTask) {
	st := cosRoleHomeGet()
	in, fc := t.In, t.Card
	row := cosWbRowBase(c, s.key("rh-flow-"+in.ID), p)
	row.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
			g2Badge(c, "跟进", cvIndAmber(p), ui.Color{}, p.Border)
			ui.Text(c, "单号 "+fc.OrderNo+" · "+fc.Name).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if fc.WaitText != "" {
				ui.Text(c, "已等 "+fc.WaitText).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			}
		})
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
			a.cosboardMentionBox(c, s, p, in) // @催办（发 #订单·履约，人点才发）
			cb := ui.Button(c.Key(s.key("rh-flow-copy-"+in.ID)), "复制单号").Shrink(0)
			cb.OnClick(func() {
				c.WriteClipboard(fc.OrderNo)
				s.note = "已复制单号 " + fc.OrderNo
			})
			ui.Button(c.Key(s.key("rh-flow-go-"+in.ID)), "看详情").Shrink(0).OnClick(func() {
				st.dirty = true
				if t.Rule.Rule != "" {
					a.cosboardOpenRule(s, t.Rule.Rule)
				} else {
					a.cosEnterSection(s, cosSecBoard)
				}
			})
		})
	})
}

// cosRoleHomeTaskClosedRow ③ 栏任务卡：已回读闭单——单号 + 关闭原因 + 关单时间（只读）。
func (a *App) cosRoleHomeTaskClosedRow(c *ui.Context, s *cosPanel, p *theme.Palette, fc cosRoleHomeFlowCard) {
	st := cosRoleHomeGet()
	row := cosWbRowBase(c, s.key("rh-flow-"+fc.OrderNo+"-closed"), p)
	row.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
			g2Badge(c, "已闭单", cosIndGreen(p), ui.Color{}, p.Border)
			ui.Text(c, "单号 "+fc.OrderNo+" · "+fc.Name).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		})
		if fc.ClosedText != "" {
			ui.Text(c, fc.ClosedText).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(2).Wrap()
		} else {
			ui.Text(c, "已关单（关闭原因未记录）").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		}
		ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Button(c.Key(s.key("rh-flow-closed-go-"+fc.OrderNo)), "看详情").Shrink(0).OnClick(func() {
				st.dirty = true
				a.cosEnterSection(s, cosSecBoard)
			})
		})
	})
}

// cosRoleHomeAdvance 确认并推进：复用 cosBoardAdvance（既有写口）；成功 toast + 重拉本页，
// 失败错误原样显示在行内（不静默）。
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
			} else {
				s.note = "已推进（" + lbl + "）"
			}
			a.cosRoleHomeRefresh(s)
		})
	}()
}
