package app

// 订单监控原生页（2026-12-29 P1，批10；盛包 waylink 租户专属只读组合）：
// 组合既有只读接口（不新增写口）：
//   GET .../shengbao-waylink/operations-brief（今日结论/优先级）
//   GET .../shengbao-waylink/order-lifecycle（今日新单/存量阶段/任务）
//   GET .../shengbao-waylink/workflows?limit=50（流程 counts/instances）
//   GET /approvals?status=pending、GET .../alerts
//   GET /events?limit=150、events?entity=shengbao_workflow_instance&limit=15、
//       events?entity=approval&limit=10
//   GET .../alerts/order-progress?limit=100（订单列表）+
//       GET .../orders/order/{orderNo}/lifecycle（单订单生命周期）
// 只读；盛包无插件租户探针 404/403 → 导航隐藏（cos_avail.go）。

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecOrderMonitor = "order-monitor"

const cosOMPlugin = "shengbao-waylink"

type cosOMBrief struct {
	GeneratedAt string `json:"generated_at"`
	BusinessDay string `json:"business_day"`
	Overall     struct {
		State        string `json:"state"`
		Headline     string `json:"headline"`
		Summary      string `json:"summary"`
		Verdict      string `json:"verdict"`
		VerdictLabel string `json:"verdict_label"`
	} `json:"overall"`
	Priorities []map[string]any `json:"priorities"`
	Caveats    []string         `json:"caveats"`
}

type cosOMWorkflows struct {
	Counts    map[string]int   `json:"counts"`
	Instances []map[string]any `json:"instances"`
	Note      string           `json:"note"`
}

type cosOMEvent struct {
	ID        string `json:"id"`
	Entity    string `json:"entity"`
	EntityID  string `json:"entity_id"`
	Op        string `json:"op"`
	Actor     string `json:"actor"`
	Source    string `json:"source"`
	CreatedAt string `json:"created_at"`
}

type cosOrderMonitorState struct {
	tenant         string
	fetching       bool
	loading        bool
	err            string
	brief          *cosOMBrief
	briefErr       string
	board          *cosOrdersBoard
	boardErr       string
	workflows      *cosOMWorkflows
	wfErr          string
	approvals      []cosApproval
	apprErr        string
	alerts         *cosAlertsResp
	alertsErr      string
	progress       *cosOrderProgress
	progErr        string
	events         []cosOMEvent
	eventsErr      string
	wfEvents       []cosOMEvent
	apprEvents     []cosOMEvent
	eventsExtraErr string
	selOrder       string
	selLife        *cosOrderLifecycle
	selLoading     bool
	selErr         string
}

var cosOrderMonitorSt *cosOrderMonitorState

func cosOrderMonitorGetState() *cosOrderMonitorState {
	if cosOrderMonitorSt == nil {
		cosOrderMonitorSt = &cosOrderMonitorState{}
	}
	return cosOrderMonitorSt
}

func (c *cosClient) cosOMBriefFor(tenant string) (*cosOMBrief, error) {
	b, err := c.cosTenantGetBytesFor(tenant, "/app-plugins/"+cosOMPlugin+"/operations-brief")
	if err != nil {
		return nil, err
	}
	r, err := cosDecodeSource[cosOMBrief](b)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (c *cosClient) cosOMWorkflowsFor(tenant string) (*cosOMWorkflows, error) {
	b, err := c.cosTenantGetBytesFor(tenant, "/app-plugins/"+cosOMPlugin+"/workflows?limit=50")
	if err != nil {
		return nil, err
	}
	var out cosOMWorkflows
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosOMEventsFor(tenant, entity string, limit int) ([]cosOMEvent, error) {
	path := fmt.Sprintf("/events?limit=%d", limit)
	if strings.TrimSpace(entity) != "" {
		path += "&entity=" + entity
	}
	b, err := c.cosTenantGetBytesFor(tenant, path)
	if err != nil {
		return nil, err
	}
	var out []cosOMEvent
	if err := json.Unmarshal(b, &out); err != nil {
		var wrap struct {
			Items []cosOMEvent `json:"items"`
		}
		if werr := json.Unmarshal(b, &wrap); werr != nil {
			return nil, err
		}
		out = wrap.Items
	}
	return out, nil
}

func (c *cosClient) cosOrderMonitorAvailableProbe() error {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	_, err := c.cosOMBriefFor(tenant)
	return err
}

func cosOMPriorityLine(p map[string]any) string {
	parts := []string{}
	for _, k := range []string{"title", "label", "headline", "summary", "message", "reason", "detail", "rule", "severity", "owner"} {
		if v, ok := p[k]; ok && v != nil {
			s := strings.TrimSpace(fmt.Sprint(v))
			if s != "" && s != "<nil>" && s != "<map[]>" {
				parts = append(parts, s)
			}
		}
	}
	if len(parts) == 0 {
		return cosWLCompact(p)
	}
	return strings.Join(parts, " · ")
}

func cosOMInstanceLine(inst map[string]any) string {
	parts := []string{}
	for _, k := range []string{"id", "title", "order_no", "status", "current_step", "stage_name", "rule_id", "owner"} {
		if v, ok := inst[k]; ok && v != nil {
			s := strings.TrimSpace(fmt.Sprint(v))
			if s != "" && s != "<nil>" && s != "<map[]>" {
				parts = append(parts, k+"="+s)
			}
		}
	}
	if len(parts) == 0 {
		return cosWLCompact(inst)
	}
	return strings.Join(parts, " · ")
}

func cosOMEventLine(ev cosOMEvent) string {
	line := ""
	if ev.CreatedAt != "" {
		line = cosalertsTime(ev.CreatedAt) + " · "
	}
	if ev.Entity != "" {
		line += ev.Entity
	}
	if ev.EntityID != "" {
		line += "/" + ev.EntityID
	}
	if ev.Op != "" {
		line += " · " + ev.Op
	}
	if ev.Actor != "" {
		line += " · " + ev.Actor
	}
	return line
}

func (a *App) cosOrderMonitorEnsure(s *cosPanel) {
	st := cosOrderMonitorGetState()
	cur, _ := s.client.tenantInfo()
	if st.fetching || st.loading {
		return
	}
	if st.brief != nil && st.tenant == cur && st.err == "" {
		return
	}
	a.cosOrderMonitorFetch(s)
}

func (a *App) cosOrderMonitorFetch(s *cosPanel) {
	st := cosOrderMonitorGetState()
	if st.fetching {
		return
	}
	cur, _ := s.client.tenantInfo()
	if strings.TrimSpace(cur) == "" {
		st.err = "未登录或没有可用租户"
		return
	}
	st.fetching, st.loading, st.err = true, true, ""
	go func() {
		brief, berr := s.client.cosOMBriefFor(cur)
		if berr != nil && a.cosAuthGone(s, berr) {
			a.cosMutateState(s, func() { st.fetching, st.loading = false, false })
			return
		}
		board, boerr := s.client.orderLifecycle()
		wf, wferr := s.client.cosOMWorkflowsFor(cur)
		apprs, apverr := s.client.pending()
		alerts, alerr := s.client.cosAlerts()
		prog, prerr := s.client.orderProgress(100, 0, "", "", false)
		events, everr := s.client.cosOMEventsFor(cur, "", 150)
		wfEv, wfeverr := s.client.cosOMEventsFor(cur, "shengbao_workflow_instance", 15)
		apEv, apeverr := s.client.cosOMEventsFor(cur, "approval", 10)
		a.cosMutateState(s, func() {
			st.fetching, st.loading = false, false
			if st.tenant != cur {
				st.selOrder, st.selLife, st.selErr = "", nil, ""
			}
			st.tenant = cur
			st.err = ""
			st.brief, st.briefErr = brief, ""
			if berr != nil {
				st.briefErr = berr.Error()
				st.brief = nil
			}
			st.board, st.boardErr = board, ""
			if boerr != nil {
				st.boardErr = boerr.Error()
				st.board = nil
			}
			st.workflows, st.wfErr = wf, ""
			if wferr != nil {
				st.wfErr = wferr.Error()
				st.workflows = nil
			}
			st.approvals, st.apprErr = apprs, ""
			if apverr != nil {
				st.apprErr = apverr.Error()
				st.approvals = nil
			}
			st.alerts, st.alertsErr = alerts, ""
			if alerr != nil {
				st.alertsErr = alerr.Error()
				st.alerts = nil
			}
			st.progress, st.progErr = prog, ""
			if prerr != nil {
				st.progErr = prerr.Error()
				st.progress = nil
			}
			st.events, st.eventsErr = events, ""
			if everr != nil {
				st.eventsErr = everr.Error()
				st.events = nil
			}
			st.wfEvents, st.apprEvents = wfEv, apEv
			st.eventsExtraErr = ""
			if wfeverr != nil {
				st.eventsExtraErr += "流程事件：" + wfeverr.Error() + " "
			}
			if apeverr != nil {
				st.eventsExtraErr += "审批事件：" + apeverr.Error()
			}
			if berr != nil && boerr != nil {
				st.err = berr.Error()
			}
		})
	}()
}

func (a *App) cosOrderMonitorSelect(s *cosPanel, orderNo string) {
	st := cosOrderMonitorGetState()
	if st.selOrder == orderNo {
		st.selOrder, st.selLife, st.selErr = "", nil, ""
		return
	}
	st.selOrder, st.selLife, st.selErr, st.selLoading = strings.TrimSpace(orderNo), nil, "", true
	go func() {
		life, err := s.client.orderLifecycleOf(orderNo)
		a.cosMutateState(s, func() {
			if st.selOrder != orderNo {
				return
			}
			st.selLoading = false
			if err != nil {
				st.selErr = err.Error()
				return
			}
			st.selLife = life
		})
	}()
}

func (a *App) cosOrderMonitorContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosOrderMonitorGetState()
	cur, _ := s.client.tenantInfo()
	if !st.fetching && (st.tenant != cur || (st.brief == nil && st.err == "")) {
		a.cosOrderMonitorFetch(s)
	}
	if st.tenant == cur && st.err != "" && st.brief == nil && st.board == nil {
		ui.Column(c).Children(func() {
			cosErrLine(c, p, st.err)
			ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
				ui.Button(c, "重试").Key(s.key("om-retry")).Shrink(0).OnClick(func() { a.cosOrderMonitorFetch(s) })
			})
		})
		return
	}
	if st.tenant != cur || (st.brief == nil && st.board == nil && st.err == "") {
		cosLoadingLine(c, p)
		return
	}
	ui.Column(c.Key("cos-order-monitor")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 6).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "订单监控 · 今日新单/存量链路/任务/关注/实时动态（只读组合）").
				FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
			ui.Button(c, "刷新").Key(s.key("om-refresh")).Shrink(0).OnClick(func() { a.cosOrderMonitorFetch(s) })
		})
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				a.cosOMOverview(c, p, st)
				a.cosOMFocus(c, p, st)
				a.cosOMLifecycle(c, p, st)
				a.cosOMTasks(c, p, st)
				a.cosOMOrders(c, s, p, st)
				a.cosOMEvents(c, p, st)
			})
		})
	})
}

func (a *App) cosOMSectionErr(c *ui.Context, p *theme.Palette, msg string) {
	if msg != "" {
		ui.Text(c, "读取失败："+cosHumanErrorText(msg)).FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
	}
}

func (a *App) cosOMOverview(c *ui.Context, p *theme.Palette, st *cosOrderMonitorState) {
	ui.Text(c, "今日结论").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(0, 0, 4, 0)
	if st.briefErr != "" {
		a.cosOMSectionErr(c, p, st.briefErr)
	}
	if st.brief != nil {
		b := st.brief
		if b.BusinessDay != "" || b.GeneratedAt != "" {
			verdict := strings.TrimSpace(b.Overall.VerdictLabel)
			if verdict == "" {
				verdict = cosHumanTerm(b.Overall.Verdict)
			}
			if verdict == "" {
				verdict = "已生成"
			}
			ui.Text(c, fmt.Sprintf("业务日 %s · 生成于 %s · 结论：%s", b.BusinessDay, cosalertsTime(b.GeneratedAt), verdict)).
				FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		}
		if b.Overall.Headline != "" {
			ui.Text(c, "总体："+b.Overall.Headline).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
		}
		if b.Overall.Summary != "" {
			ui.Text(c, b.Overall.Summary).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
	}
	if st.boardErr != "" {
		a.cosOMSectionErr(c, p, st.boardErr)
	}
	if st.board != nil {
		b := st.board
		line := fmt.Sprintf("今日新单 %d（昨日 %d）· 存量 %d · 流程 %d 条（人工待处理 %d）· 待审批 %d · 报警规则 %d",
			b.Today.OrderCount, b.Today.PreviousDayCount, b.Stock.Total, b.Workflow.TotalOpen, b.Workflow.ManualPending, len(st.approvals), len(ruleHitsOfAlerts(st.alerts)))
		ui.Text(c, line).FontSize(textXs).TextColor(p.Foreground).Margin(4, 0, 0, 0).Wrap()
	}
	if st.apprErr != "" {
		a.cosOMSectionErr(c, p, st.apprErr)
	}
	if st.alertsErr != "" {
		a.cosOMSectionErr(c, p, st.alertsErr)
	}
	if st.brief == nil && st.board == nil && st.briefErr == "" && st.boardErr == "" {
		ui.Text(c, "暂无数据。").FontSize(textXs).TextColor(p.MutedForeground)
	}
}

func ruleHitsOfAlerts(a *cosAlertsResp) []cosAlertRule {
	if a == nil {
		return nil
	}
	return a.Alerts
}

func (a *App) cosOMFocus(c *ui.Context, p *theme.Palette, st *cosOrderMonitorState) {
	ui.Text(c, "现在最该关注").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(12, 0, 4, 0)
	any := false
	if st.brief != nil && len(st.brief.Priorities) > 0 {
		any = true
		for _, pr := range st.brief.Priorities {
			ui.Text(c, "• "+cosOMPriorityLine(pr)).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
		}
	}
	if st.alerts != nil && len(st.alerts.Alerts) > 0 {
		any = true
		for i, al := range st.alerts.Alerts {
			if i >= 6 {
				break
			}
			line := al.Rule + " " + al.Title
			if al.Owner != "" {
				line += " · 负责人 " + al.Owner
			}
			if al.Severity != "" {
				sev := cosHumanTerm(al.Severity)
				if sev == "" {
					sev = "提示"
				}
				line += " · " + sev
			}
			ui.Text(c, "报警 "+line).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
	}
	if len(st.approvals) > 0 {
		any = true
		for i, ap := range st.approvals {
			if i >= 5 {
				break
			}
			line := "待审批 " + ap.ID + " · " + cosApprovalActionText(ap)
			if ap.AgentID != "" {
				line += " · " + ap.AgentID
			}
			if ap.RequestedAt != "" {
				line += " · " + cosalertsTime(ap.RequestedAt)
			}
			ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
	}
	if !any {
		ui.Text(c, "暂无关注项。").FontSize(textXs).TextColor(p.MutedForeground)
	}
	if st.brief != nil && len(st.brief.Caveats) > 0 {
		ui.Text(c, "口径说明："+strings.Join(st.brief.Caveats, "；")).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).MaxLines(4).Wrap()
	}
}

func (a *App) cosOMLifecycle(c *ui.Context, p *theme.Palette, st *cosOrderMonitorState) {
	ui.Text(c, "订单全链路 · 存量").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(12, 0, 4, 0)
	if st.board == nil {
		if st.boardErr == "" {
			ui.Text(c, "暂无数据。").FontSize(textXs).TextColor(p.MutedForeground)
		}
		return
	}
	b := st.board
	parts := make([]string, 0, len(b.Stock.Stages)+2)
	for _, sg := range b.Stock.Stages {
		parts = append(parts, fmt.Sprintf("%s=%d", sg.Label, sg.Count))
	}
	line := fmt.Sprintf("存量 %d 单", b.Stock.Total)
	if len(parts) > 0 {
		line += " · " + strings.Join(parts, " · ")
	}
	ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
	ui.Text(c, fmt.Sprintf("今日已完成：拣货 %d · 回单上传 %d · 待审 %d · 回写完成 %d · 关单 %d",
		b.TodayDone.PickedOrders, b.TodayDone.ReceiptsUploaded, b.TodayDone.ReceiptsReviewPending, b.TodayDone.ReceiptsWritebackDone, b.TodayDone.WorkflowsClosed)).
		FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	if st.workflows != nil {
		wparts := []string{}
		for k, v := range st.workflows.Counts {
			wparts = append(wparts, fmt.Sprintf("%s=%d", k, v))
		}
		ui.Text(c, fmt.Sprintf("流程实例统计：%s", strings.Join(wparts, " · "))).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	if st.wfErr != "" {
		a.cosOMSectionErr(c, p, st.wfErr)
	}
}

func (a *App) cosOMTasks(c *ui.Context, p *theme.Palette, st *cosOrderMonitorState) {
	ui.Text(c, "今天要完成 · 跟进的任务").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(12, 0, 4, 0)
	if st.board == nil {
		return
	}
	if len(st.board.Tasks) == 0 {
		ui.Text(c, "暂无任务。").FontSize(textXs).TextColor(p.MutedForeground)
		return
	}
	for _, t := range st.board.Tasks {
		line := fmt.Sprintf("%s：%d 条（今日到期 %d · 超期 %d · 未排期 %d）", t.Label, t.Count, t.DueToday, t.Overdue, t.Unscheduled)
		ui.Text(c, line).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
		if t.ActionHint != "" {
			ui.Text(c, "  "+t.ActionHint).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(2).Wrap()
		}
		for i, sm := range t.Samples {
			if i >= 2 {
				break
			}
			sline := "  · " + orDash(sm.OrderNo) + " " + orDash(sm.Customer) + " " + orDash(sm.Goods) + " · " + cosOrdersTaskDueText(sm)
			ui.Text(c, sline).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Wrap()
		}
	}
}

func (a *App) cosOMOrders(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosOrderMonitorState) {
	ui.Text(c, "订单列表").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(12, 0, 4, 0)
	if st.progErr != "" {
		a.cosOMSectionErr(c, p, st.progErr)
	}
	if st.progress == nil {
		if st.progErr == "" {
			ui.Text(c, "暂无订单数据。").FontSize(textXs).TextColor(p.MutedForeground)
		}
		return
	}
	pr := st.progress
	ui.Text(c, fmt.Sprintf("共 %d 单（筛选后 %d · 显示 %d · 业务日 %s）", pr.TotalOrders, pr.FilteredTotal, len(pr.Orders), pr.BusinessDay)).
		FontSize(textXs).TextColor(p.MutedForeground).Wrap()
	if len(pr.Orders) == 0 {
		ui.Text(c, "暂无订单。").FontSize(textXs).TextColor(p.MutedForeground)
		return
	}
	show := pr.Orders
	if len(show) > 20 {
		show = show[:20]
	}
	for _, o := range show {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(2, 0, 0, 0).Children(func() {
			line := fmt.Sprintf("%s · %s · %s · %s · 规则 %d", o.ExternalID, orDash(o.Customer), orDash(o.Goods), orDash(o.FulfillmentStatus), o.RuleCount)
			if o.MaxOverdueDays > 0 {
				line += fmt.Sprintf(" · 超期 %d 天", o.MaxOverdueDays)
			}
			ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
			if st.selOrder == o.ExternalID {
				ui.Button(c, "收起").Key(s.key("om-order-close-" + o.ExternalID)).Shrink(0).OnClick(func() { a.cosOrderMonitorSelect(s, o.ExternalID) })
			} else {
				ui.Button(c, "查看生命周期").Key(s.key("om-order-open-" + o.ExternalID)).Shrink(0).OnClick(func() { a.cosOrderMonitorSelect(s, o.ExternalID) })
			}
		})
		if st.selOrder == o.ExternalID {
			ui.Column(c.Key("cos-om-life-"+o.ExternalID)).FillWidth().Padding(8).Margin(2, 0, 4, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
				if st.selLoading {
					ui.Text(c, "生命周期加载中…").FontSize(textXs).TextColor(p.MutedForeground)
					return
				}
				if st.selErr != "" {
					cosErrLine(c, p, "生命周期读取失败："+st.selErr)
					return
				}
				l := st.selLife
				if l == nil {
					return
				}
				ui.Text(c, fmt.Sprintf("当前节点 %s · 状态 %s · 业务日 %s · 账龄 %d 天", orDash(l.CurrentNode), orDash(l.CurrentStatus), orDash(l.BusinessDate), l.AgeDays)).
					FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
				if l.RecommendedAction != "" {
					ui.Text(c, "建议："+l.RecommendedAction).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				}
				for _, n := range l.Nodes {
					rule := ""
					if n.Rule != "" {
						rule = " · " + n.Rule
					}
					ui.Text(c, fmt.Sprintf("  %s %s [%s]%s", n.Node, n.Label, n.State, rule)).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
				}
				for _, al := range l.Alerts {
					ui.Text(c, "  报警 "+al.Rule+" "+al.Verdict+" "+al.Note).FontSize(textXs).TextColor(cvIndAmber(p)).Wrap()
				}
			})
		}
	}
	if pr.TotalOrders > len(show) {
		ui.Text(c, fmt.Sprintf("仅显示前 %d / %d 单。", len(show), pr.TotalOrders)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
	}
}

func (a *App) cosOMEvents(c *ui.Context, p *theme.Palette, st *cosOrderMonitorState) {
	ui.Text(c, "实时动态").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(12, 0, 4, 0)
	if st.eventsErr != "" {
		a.cosOMSectionErr(c, p, st.eventsErr)
	}
	if st.eventsExtraErr != "" {
		a.cosOMSectionErr(c, p, st.eventsExtraErr)
	}
	if len(st.events) == 0 {
		ui.Text(c, "暂无事件。").FontSize(textXs).TextColor(p.MutedForeground)
	}
	show := st.events
	if len(show) > 30 {
		show = show[:30]
	}
	for _, ev := range show {
		ui.Text(c, cosOMEventLine(ev)).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).Wrap()
	}
	if len(st.wfEvents) > 0 {
		ui.Text(c, fmt.Sprintf("流程事件（最近 %d 条）", len(st.wfEvents))).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(8, 0, 4, 0)
		for i, ev := range st.wfEvents {
			if i >= 8 {
				break
			}
			ui.Text(c, cosOMEventLine(ev)).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		}
	}
	if len(st.apprEvents) > 0 {
		ui.Text(c, fmt.Sprintf("审批事件（最近 %d 条）", len(st.apprEvents))).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(8, 0, 4, 0)
		for i, ev := range st.apprEvents {
			if i >= 6 {
				break
			}
			ui.Text(c, cosOMEventLine(ev)).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		}
	}
}
