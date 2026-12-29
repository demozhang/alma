package app

// COS 岗位首页「我的工作」（cos_role_home.go）：非 owner 岗位在工作台分区
// （cosSecWorkbench）看到的首页——只放今天要办的三块：
//
//  1. 待我确认的审批：全量 /approvals?status=pending 拉回后按当前账号审批分工过滤
//     （cosWbApprovalVisible = 过期排除 + cosCanDecideApproval 分工判定），绝不把
//     全量待批当「待我确认」；行内给确定性下一步「批准 / 驳回」（cosDecide）+ 去处理
//     （选中该张进审批分区）。
//  2. 待处理异常（本岗）：/alerts 只有 owner 自由文本、没有负责账号结构化字段，
//     只能按岗位规则 cosWorkRuleForRole(rule, roleLabel) 过滤（与「今日工作」
//     cosWorkAlertsFor 同口径），页面上如实标注口径；异常本身只读，只给「去处理」。
//  3. 待我推进的流程：workflows?mine=true 一页 200 条；staging/prod 新版服务端按账号
//     过滤、本地 8010 旧版忽略 mine 回全量——拿到后必须再用 cosBoardMineMatch(in, uid,
//     email) 前端兜底过滤（不猜文字 owner），再过岗位规则，只显示 in_progress；
//     可推进（CanAdvance && in_progress）给「推进」按钮（cosBoardAdvance，成功重拉本页）。
//
// 首屏只拉这三块数据（approval-settings / approvals / alerts / workflows?mine=true）：
// 不拉「今日工作」的逐单变化 / 7 日交付计划 / 全量流程板 / operations-brief。
// 只改本文件与 cos_role_home_test.go；跳转与写口全部复用既有 helper（cosEnterSection /
// cosDecide / cosBoardAdvance / cosWbApprovalVisible / cosWorkRuleForRole / cosBoardMineMatch）。

import (
	"fmt"
	"sort"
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

// cosRoleHomeRuleHint 异常块的口径标注：有岗位规则映射列出规则号；没有/未知角色
// 如实写「显示全部异常」（cosWorkRuleForRole 对未知 label 全放行，口径一致）。
func cosRoleHomeRuleHint(roleLabel string) string {
	if rules, ok := cosWorkRoleRules[roleLabel]; ok && len(rules) > 0 {
		return "按岗位职责过滤：" + roleLabel + " → " + strings.Join(rules, "/")
	}
	return "岗位未配置规则映射，显示全部异常"
}

// cosRoleHomeFlowView 流程块过滤结果。
type cosRoleHomeFlowView struct {
	Rows           []cosBoardInstance // 我名下 · 本岗规则内 · 进行中（可推进的排前）
	MineTotal      int                // 我名下流程总数（cosBoardMineMatch 账号口径）
	MineInProgress int                // 我名下进行中流程数
}

// cosRoleHomeFlows 流程过滤（前端兜底）：服务端 mine=true 新旧两版行为不同
// （staging/prod 按账号过滤、本地 8010 旧版回全量），拿到后必须再按
// cosBoardMineMatch(in, uid, email) 精确过滤（没绑 owner_account 的不算我的）；
// 再过岗位规则 cosWorkRuleForRole；只显示 in_progress（关单/已作废不进待办）。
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
	// 可推进（CanAdvance && in_progress）排前；稳定排序不破坏后端顺序。
	sort.SliceStable(mine, func(i, j int) bool {
		pi := mine[i].CanAdvance && mine[i].Status == "in_progress"
		pj := mine[j].CanAdvance && mine[j].Status == "in_progress"
		return pi && !pj
	})
	for _, in := range mine {
		if in.Status == "in_progress" {
			v.Rows = append(v.Rows, in)
		}
	}
	return v
}

// ---- 视图 ----

// cosMyWorkHomeContent 岗位「我的工作」页：三块 + 各自空态/错误态。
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
		ui.Text(c, "这里只办今天要你办的三件事：确认审批 / 处理本岗异常 / 推进你名下的流程").
			FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Padding(0, 12, 4, 12).MaxLines(1).Ellipsis("…")
		if strings.TrimSpace(s.err) != "" {
			// 审批写动作（批准/驳回）失败时 cosDecide 把错误写进 s.err——本页如实显示，不静默。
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
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				a.cosRoleHomeApprovals(c, s, p, d)
				a.cosRoleHomeAlerts(c, s, p, d)
				a.cosRoleHomeFlows(c, s, p, d)
			})
		})
	})
}

// cosRoleHomeApprovals 第一块：待我确认的审批。
func (a *App) cosRoleHomeApprovals(c *ui.Context, s *cosPanel, p *theme.Palette, d *cosRoleHomeData) {
	st := cosRoleHomeGet()
	mine, others := cosRoleHomeApprovalsSplit(d.Pending, s, time.Now())
	a.cosMyWorkSection(c, p, fmt.Sprintf("待我确认的审批（%d）", len(mine)), "")
	a.cosMyWorkCard(c, p, func() {
		if st.apprErr != "" {
			cosErrLine(c, p, st.apprErr)
			ui.Button(c.Key(s.key("rh-appr-retry")), "重试").Shrink(0).OnClick(func() { a.cosRoleHomeRefresh(s) })
			return
		}
		if len(mine) == 0 {
			switch {
			case s.client != nil && !s.client.cosCanDecide():
				cosEmptyLine(c, p, "你的角色只读，无待确认审批")
			case len(others) > 0:
				cosEmptyLine(c, p, "没有待你确认的审批 ✓")
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
					ui.Text(c, fmt.Sprintf("另有 %d 张待批不归你确认（他人分工或已过期）", len(others))).
						FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
					ui.Button(c.Key(s.key("rh-appr-all")), "去审批看全部").Shrink(0).OnClick(func() {
						st.dirty = true
						a.cosEnterSection(s, cosSecApprovals)
					})
				})
			default:
				cosEmptyLine(c, p, "没有待你确认的审批 ✓")
			}
			return
		}
		now := time.Now()
		for i := range mine {
			a.cosRoleHomeApprovalRow(c, s, p, &mine[i], now)
		}
	})
}

// cosRoleHomeApprovalRow 审批行：标题/风险/摘要 + 等了多久 + 确定性下一步
// 「批准 / 驳回」（cosDecide）+「去处理」（选中进审批分区）。
func (a *App) cosRoleHomeApprovalRow(c *ui.Context, s *cosPanel, p *theme.Palette, ap *cosApproval, now time.Time) {
	st := cosRoleHomeGet()
	row := cosWbRowBase(c, s.key("rh-ap-"+ap.ID), p)
	row.Children(func() {
		title := firstLine(ap.describe())
		if strings.TrimSpace(title) == "" {
			title = "待批审批"
		}
		title = cosHumanWorkbenchText(title)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
			g2Badge(c, "审批", cvIndAmber(p), ui.Color{}, p.Border)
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
		if facts := cosApprovalFacts(*ap); strings.TrimSpace(facts) != "" {
			ui.Text(c, facts).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
		} else if act := cosApprovalActionText(*ap); strings.TrimSpace(act) != "" {
			ui.Text(c, act).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
		}
		ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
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

// cosRoleHomeAlerts 第二块：待处理异常（本岗，只读）。
func (a *App) cosRoleHomeAlerts(c *ui.Context, s *cosPanel, p *theme.Palette, d *cosRoleHomeData) {
	st := cosRoleHomeGet()
	roleLabel := ""
	if s.client != nil {
		_, _, _, roleLabel, _ = s.client.myIdentity()
	}
	rows := cosRoleHomeAlertsFor(d.Alerts, roleLabel)
	hint := cosRoleHomeRuleHint(roleLabel)
	a.cosMyWorkSection(c, p, fmt.Sprintf("待处理异常（本岗）（%d 条）", len(rows)), "")
	a.cosMyWorkCard(c, p, func() {
		if st.alertsErr != "" {
			cosErrLine(c, p, st.alertsErr)
			ui.Button(c.Key(s.key("rh-alert-retry")), "重试").Shrink(0).OnClick(func() { a.cosRoleHomeRefresh(s) })
			return
		}
		ui.Text(c, hint+"；owner 为规则配置文本而非精确负责账号（精确到账号需后端 /alerts 加 owner_user_id）").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 6, 0).Wrap()
		if len(rows) == 0 {
			cosEmptyLine(c, p, "本岗暂无异常 ✓")
			return
		}
		for i := range rows {
			a.cosRoleHomeAlertRow(c, s, p, rows[i])
		}
	})
}

// cosRoleHomeAlertRow 异常行：规则号+标题、严重度、命中条数、摘要、负责人；
// 下一步只有「去处理」（异常本身只读，进异常分区处理/查看规则）。
func (a *App) cosRoleHomeAlertRow(c *ui.Context, s *cosPanel, p *theme.Palette, r cosAlertRule) {
	st := cosRoleHomeGet()
	sev := "提示"
	switch r.Severity {
	case "error":
		sev = "错误"
	case "warn":
		sev = "警告"
	}
	row := cosWbRowBase(c, s.key("rh-alert-"+r.Rule), p)
	row.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
			cosStatusPill(c, p, sev)
			ui.Text(c, r.Rule+" "+r.Title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			ui.Text(c, fmt.Sprintf("%d 条命中", r.Count)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
		})
		ui.Text(c, fmt.Sprintf("负责人：%s", orDash(r.Owner))).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
		if sum := strings.TrimSpace(r.Summary); sum != "" {
			ui.Text(c, sum).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
		}
		ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Button(c.Key(s.key("rh-alert-go-"+r.Rule)), "去处理").Shrink(0).OnClick(func() {
				st.dirty = true
				a.cosEnterSection(s, cosSecAlerts)
			})
		})
	})
}

// cosRoleHomeFlows 第三块：待我推进的流程。
func (a *App) cosRoleHomeFlows(c *ui.Context, s *cosPanel, p *theme.Palette, d *cosRoleHomeData) {
	st := cosRoleHomeGet()
	resp := d.Flows
	var view cosRoleHomeFlowView
	if resp != nil && s.client != nil {
		uid, email, _, roleLabel, _ := s.client.myIdentity()
		view = cosRoleHomeFlows(resp.Instances, uid, email, roleLabel)
	}
	a.cosMyWorkSection(c, p, fmt.Sprintf("待我推进的流程（%d）", len(view.Rows)), "")
	a.cosMyWorkCard(c, p, func() {
		if st.flowsErr != "" {
			cosErrLine(c, p, st.flowsErr)
			ui.Button(c.Key(s.key("rh-flow-retry")), "重试").Shrink(0).OnClick(func() { a.cosRoleHomeRefresh(s) })
			return
		}
		if resp == nil {
			cosEmptyLine(c, p, "名下没有要推进的流程 ✓")
			return
		}
		if strings.TrimSpace(resp.Note) != "" {
			ui.Text(c, resp.Note).FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 0).Wrap()
		}
		if len(view.Rows) == 0 {
			switch {
			case view.MineTotal == 0:
				cosEmptyLine(c, p, "名下没有要推进的流程 ✓")
			case view.MineInProgress == 0:
				cosEmptyLine(c, p, fmt.Sprintf("名下有 %d 条流程，当前没有进行中的待推进项 ✓", view.MineTotal))
			default:
				cosEmptyLine(c, p, fmt.Sprintf("名下有 %d 条进行中流程，但都不在你岗位职责的规则里", view.MineInProgress))
			}
		} else {
			for i := range view.Rows {
				a.cosRoleHomeFlowRow(c, s, p, view.Rows[i])
			}
		}
		if extra := view.MineTotal - len(view.Rows); extra > 0 {
			ui.Text(c, fmt.Sprintf("名下另有 %d 条流程不在本岗规则或非进行中，去流程看板看全部", extra)).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		}
		if resp.Total > len(resp.Instances) {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.Text(c, fmt.Sprintf("流程接口共 %d 条，本页只拉了前 %d 条", resp.Total, len(resp.Instances))).
					FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				ui.Button(c.Key(s.key("rh-flow-board")), "去流程看板").Shrink(0).OnClick(func() {
					st.dirty = true
					a.cosEnterSection(s, cosSecBoard)
				})
			})
		}
	})
}

// cosRoleHomeFlowRow 流程行：流程名/订单摘要/当前步骤/状态/更新时间；
// 可推进（CanAdvance && in_progress && 可操作角色）给「推进：<advance_label>」，
// 否则只给「去流程看板」（等源端回读/待确认类步骤本页不给写按钮，不猜动作）。
func (a *App) cosRoleHomeFlowRow(c *ui.Context, s *cosPanel, p *theme.Palette, in cosBoardInstance) {
	st := cosRoleHomeGet()
	row := cosWbRowBase(c, s.key("rh-flow-"+in.ID), p)
	row.Children(func() {
		name := strings.TrimSpace(cosHumanWorkbenchText(in.WorkflowName))
		if name == "" {
			name = strings.TrimSpace(in.RuleID)
		}
		if name == "" {
			name = "流程"
		}
		line2 := []string{}
		if in.Order != nil {
			for _, v := range []string{in.Order.Customer, in.Order.Goods, in.Order.BusinessDate} {
				if s := strings.TrimSpace(v); s != "" {
					line2 = append(line2, s)
				}
			}
		}
		step := strings.TrimSpace(cosHumanWorkbenchText(in.CurrentStepName))
		if step == "" {
			step = strings.TrimSpace(in.CurrentStep)
		}
		if step != "" {
			line2 = append(line2, step)
		}
		if lbl := strings.TrimSpace(cosHumanWorkbenchText(in.StatusLabel)); lbl != "" {
			line2 = append(line2, lbl)
		}
		if ts := strings.TrimSpace(cosalertsTime(in.UpdatedAt)); ts != "" {
			line2 = append(line2, "更新于 "+ts)
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
			g2Badge(c, "流程", p.MutedForeground, ui.Color{}, p.Border)
			ui.Text(c, name).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		})
		if len(line2) > 0 {
			ui.Text(c, strings.Join(line2, " · ")).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
		}
		ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			if in.CanAdvance && in.Status == "in_progress" && s.client != nil && s.client.cosCanOperate() {
				if st.advBusy[in.ID] {
					ui.Text(c, "推进中…").FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
				} else {
					lbl := strings.TrimSpace(cosHumanWorkbenchText(in.AdvanceLabel))
					if lbl == "" {
						lbl = "下一步"
					}
					ui.PrimaryButton(c, "推进："+lbl).Key(s.key("rh-flow-adv-" + in.ID)).Shrink(0).
						OnClick(func() { a.cosRoleHomeAdvance(s, in) })
				}
			}
			ui.Button(c.Key(s.key("rh-flow-go-"+in.ID)), "去流程看板").Shrink(0).OnClick(func() {
				st.dirty = true
				a.cosEnterSection(s, cosSecBoard)
			})
		})
		if e := st.advErr[in.ID]; e != "" {
			cosHumanErrorBlock(c, p, "rh-flow-err-"+in.ID, e)
		}
	})
}

// cosRoleHomeAdvance 推进流程：复用 cosBoardAdvance（既有写口）；成功 toast + 重拉本页，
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
