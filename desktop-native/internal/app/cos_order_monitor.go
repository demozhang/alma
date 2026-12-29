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
	"net/url"
	"sort"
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
	filters        cosListFilterState // 日期范围 + 关键词（后端 q/date_from/date_to/day 真参数）
	fetchedSig     string             // 已按此筛选签名拉过（变化→只重拉支持参数的三个区块）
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
	return c.cosOMWorkflowsFilteredFor(tenant, "", "", "")
}

// cosOMWorkflowsFilteredFor 流程 counts/instances（后端真值：workflows 支持 q/date_from/date_to）。
func (c *cosClient) cosOMWorkflowsFilteredFor(tenant, q, dateFrom, dateTo string) (*cosOMWorkflows, error) {
	path := "/app-plugins/" + cosOMPlugin + "/workflows?limit=50"
	if s := strings.TrimSpace(q); s != "" {
		path += "&q=" + url.QueryEscape(s)
	}
	if s := strings.TrimSpace(dateFrom); s != "" {
		path += "&date_from=" + url.QueryEscape(s)
	}
	if s := strings.TrimSpace(dateTo); s != "" {
		path += "&date_to=" + url.QueryEscape(s)
	}
	b, err := c.cosTenantGetBytesFor(tenant, path)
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

func cosOMNodeLabel(node string) string {
	s := strings.TrimSpace(node)
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "pick", "picking", "prepare":
		return "备货"
	case "ship", "shipping", "deliver":
		return "发货"
	case "accept", "acceptance", "sign":
		return "验收"
	case "close", "closing", "done":
		return "关单"
	case "upload_receipt", "receipt":
		return "回单上传"
	}
	if cosHumanHasHan(s) {
		return cosHumanOrderMonitorText(s)
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "处理节点"
}

func cosOMOrderStatusLabel(st string) string {
	s := strings.TrimSpace(st)
	if s == "" {
		return "未知状态"
	}
	if l := cosFSLabel(s); l != s && l != "—" {
		return l
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	if cosHumanHasHan(s) {
		return s
	}
	return "其他状态"
}

func cosOMWorkflowCountLabel(k string) string {
	key := strings.TrimSpace(k)
	switch strings.ToLower(key) {
	case "open":
		return "未关闭"
	case "in_progress":
		return "进行中"
	case "closed":
		return "已关闭"
	case "done":
		return "已完成"
	case "pending":
		return "待处理"
	case "manual_pending":
		return "人工待处理"
	case "waiting":
		return "等待中"
	case "failed":
		return "失败"
	case "total":
		return "合计"
	}
	if v := cosHumanTerm(key); v != "" {
		return v
	}
	if cosHumanHasHan(key) {
		return key
	}
	return "其他状态"
}

func cosOMPriorityLine(p map[string]any) string {
	parts := []string{}
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || s == "暂无" || s == "详见技术详情" || s == "<nil>" || s == "<map[]>" || seen[s] {
			return
		}
		seen[s] = true
		parts = append(parts, s)
	}
	for _, k := range []string{"title", "label", "headline", "summary", "message", "reason", "detail"} {
		if v, ok := p[k]; ok && v != nil {
			add(cosHumanOrderMonitorText(fmt.Sprint(v)))
		}
	}
	handled := map[string]bool{"title": true, "label": true, "headline": true, "summary": true, "message": true, "reason": true, "detail": true}
	if v, ok := p["severity"]; ok && v != nil {
		handled["severity"] = true
		add("严重程度：" + cosHumanOrderMonitorText(fmt.Sprint(v)))
	}
	if v, ok := p["rule"]; ok && v != nil {
		handled["rule"] = true
		if s := cosHumanOrderMonitorText(fmt.Sprint(v)); s != "" {
			add("规则 " + s)
		}
	}
	if v, ok := p["owner"]; ok && v != nil {
		handled["owner"] = true
		if s := cosHumanOperatorLabel(fmt.Sprint(v)); s != "" {
			add("负责人：" + s)
		}
	}
	if len(parts) == 0 {
		if s := cosHumanMapText(p); s != "" && s != "暂无" {
			return s
		}
		return "关注事项"
	}
	return strings.Join(parts, " · ")
}

func cosOMInstanceLine(inst map[string]any) string {
	labels := map[string]string{
		"id": "编号", "title": "标题", "order_no": "订单号", "status": "状态",
		"current_step": "当前步骤", "stage_name": "阶段", "rule_id": "规则", "owner": "负责人",
	}
	parts := []string{}
	for _, k := range []string{"id", "title", "order_no", "status", "current_step", "stage_name", "rule_id", "owner"} {
		v, ok := inst[k]
		if !ok || v == nil {
			continue
		}
		raw := strings.TrimSpace(fmt.Sprint(v))
		if raw == "" || raw == "<nil>" || raw == "<map[]>" {
			continue
		}
		var val string
		switch k {
		case "status":
			val = cosOMOrderStatusLabel(raw)
		case "owner":
			val = cosHumanOperatorLabel(raw)
		default:
			val = cosHumanOrderMonitorText(raw)
		}
		if val == "" {
			continue
		}
		parts = append(parts, labels[k]+"："+val)
	}
	if len(parts) == 0 {
		if s := cosHumanMapText(inst); s != "" && s != "暂无" {
			return s
		}
		return "流程实例"
	}
	return strings.Join(parts, " · ")
}

func cosOMEventEntityLabel(entity string) string {
	s := strings.TrimSpace(entity)
	switch strings.ToLower(s) {
	case "shengbao_workflow_instance", "workflow_instance":
		return "流程实例"
	case "approval", "approvals":
		return "审批"
	case "order", "orders":
		return "订单"
	case "order_item":
		return "订单条目"
	case "task":
		return "任务"
	case "vehicle":
		return "车辆"
	case "alert":
		return "报警"
	case "workflow":
		return "流程"
	case "":
		return "业务事件"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "业务事件"
}

func cosOMEventOpLabel(op string) string {
	s := strings.TrimSpace(op)
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "approved", "accepted":
		return "已通过"
	case "rejected":
		return "已驳回"
	case "advanced":
		return "已推进"
	case "created":
		return "已创建"
	case "updated", "changed":
		return "已更新"
	case "deleted":
		return "已删除"
	case "recorded":
		return "已记录"
	case "sent":
		return "已发送"
	case "failed", "error":
		return "失败"
	case "completed", "done":
		return "已完成"
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	if cosHumanHasHan(s) {
		return cosHumanOrderMonitorText(s)
	}
	return "状态更新"
}

func cosOMEventLine(ev cosOMEvent) string {
	parts := []string{}
	if ev.CreatedAt != "" {
		parts = append(parts, cosalertsTime(ev.CreatedAt))
	}
	entity := cosOMEventEntityLabel(ev.Entity)
	if strings.TrimSpace(ev.EntityID) != "" {
		entity += " " + strings.TrimSpace(ev.EntityID)
	}
	if entity != "" {
		parts = append(parts, entity)
	}
	if op := cosOMEventOpLabel(ev.Op); op != "" {
		parts = append(parts, op)
	}
	if ev.Actor != "" {
		parts = append(parts, cosHumanOperatorLabel(ev.Actor))
	}
	if len(parts) == 0 {
		return "业务事件"
	}
	return strings.Join(parts, " · ")
}

// cosOMFilterSig 当前筛选签名（日期+关键词）；无筛选时返回空串（与零值 fetchedSig 一致，
// 避免未筛选状态误判成「要重拉」）。筛选栏变化后与 fetchedSig 对照触发重拉。
func cosOMFilterSig(st *cosOrderMonitorState) string {
	if !st.filters.cosListActive() {
		return ""
	}
	f := &st.filters
	return strings.TrimSpace(f.Search) + "|" + strings.TrimSpace(f.DateFrom) + "|" + strings.TrimSpace(f.DateTo)
}

// cosOMFilterFetch 只重拉支持筛选参数的三个区块（全链路看板 day、流程 q/日期、订单列表 q/日期）；
// 今日结论/报警/审批/动态没有筛选参数，不重拉。
func (a *App) cosOMFilterFetch(s *cosPanel) {
	st := cosOrderMonitorGetState()
	if st.fetching {
		return
	}
	cur, _ := s.client.tenantInfo()
	if strings.TrimSpace(cur) == "" || st.tenant != cur {
		return
	}
	sig := cosOMFilterSig(st)
	q := strings.TrimSpace(st.filters.Search)
	dateFrom, dateTo := "", ""
	if cosDateIsValid(st.filters.DateFrom) {
		dateFrom = strings.TrimSpace(st.filters.DateFrom)
	}
	if cosDateIsValid(st.filters.DateTo) {
		dateTo = strings.TrimSpace(st.filters.DateTo)
	}
	// 全链路看板只有单日参数：起止同天才传；范围口径留默认今天并如实标注
	day := ""
	if dateFrom != "" && dateFrom == dateTo {
		day = dateFrom
	}
	st.fetching = true
	go func() {
		board, boerr := s.client.orderLifecycleDay(day)
		wf, wferr := s.client.cosOMWorkflowsFilteredFor(cur, q, dateFrom, dateTo)
		prog, prerr := s.client.orderProgressFiltered(100, 0, "", q, dateFrom, dateTo, false)
		a.cosMutateState(s, func() {
			st.fetching = false
			st.fetchedSig = sig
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
			st.progress, st.progErr = prog, ""
			if prerr != nil {
				st.progErr = prerr.Error()
				st.progress = nil
			}
		})
	}()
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
		sig := cosOMFilterSig(st)
		q := strings.TrimSpace(st.filters.Search)
		dateFrom, dateTo := "", ""
		if cosDateIsValid(st.filters.DateFrom) {
			dateFrom = strings.TrimSpace(st.filters.DateFrom)
		}
		if cosDateIsValid(st.filters.DateTo) {
			dateTo = strings.TrimSpace(st.filters.DateTo)
		}
		day := ""
		if dateFrom != "" && dateFrom == dateTo {
			day = dateFrom
		}
		board, boerr := s.client.orderLifecycleDay(day)
		wf, wferr := s.client.cosOMWorkflowsFilteredFor(cur, q, dateFrom, dateTo)
		apprs, apverr := s.client.pending()
		alerts, alerr := s.client.cosAlerts()
		prog, prerr := s.client.orderProgressFiltered(100, 0, "", q, dateFrom, dateTo, false)
		events, everr := s.client.cosOMEventsFor(cur, "", 150)
		wfEv, wfeverr := s.client.cosOMEventsFor(cur, "shengbao_workflow_instance", 15)
		apEv, apeverr := s.client.cosOMEventsFor(cur, "approval", 10)
		a.cosMutateState(s, func() {
			st.fetching, st.loading = false, false
			if st.tenant != cur {
				st.selOrder, st.selLife, st.selErr = "", nil, ""
			}
			st.tenant = cur
			st.fetchedSig = sig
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
	// 筛选签名变化 → 只重拉支持参数的三个区块（今日结论等不重拉）
	if !st.fetching && st.tenant == cur && cosOMFilterSig(st) != st.fetchedSig {
		a.cosOMFilterFetch(s)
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
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 4).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "订单监控 · 今日单量、库存链路、任务与动态（只读）").
				FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
			ui.Button(c, "刷新").Key(s.key("om-refresh")).Shrink(0).OnClick(func() { a.cosOrderMonitorFetch(s) })
		})
		// 筛选条：日期范围 + 关键词（后端 q/日期参数）；今日结论/报警/动态不随筛选变化
		ui.Row(c).FillWidth().Wrap().Gap(4).AlignItems(ui.Center).Padding(0, 12, 4, 4).Children(func() {
			cosDateRangeBar(c, p, s.key("om"), &st.filters, cosDateRangePresets(), nil)
			cosListSearchInput(c, p, s.key("om"), "搜索", "搜订单 / 客户 / 商品 / 流程对象", &st.filters.Search, nil)
			cosClearFiltersLink(c, p, s.key("om-clear"), &st.filters, nil)
		})
		if st.filters.cosListActive() {
			note := "筛选对「全链路看板 / 流程 / 订单列表」生效（走后端参数）；今日结论、报警与动态没有筛选参数，仍按今天全量。"
			if f, t := strings.TrimSpace(st.filters.DateFrom), strings.TrimSpace(st.filters.DateTo); cosDateIsValid(f) && cosDateIsValid(t) && f != t {
				note += "全链路看板只有单日参数，日期范围时看板仍按今天口径。"
			}
			cosLocalFilterNote(c, p, note)
		}
		a.cosOMMetrics(c, p, st)
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				a.cosOMOverview(c, p, st)
				a.cosOMFocus(c, s, p, st)
				a.cosOMLifecycle(c, p, st)
				a.cosOMTasks(c, p, st)
				a.cosOMOrders(c, s, p, st)
			})
		})
	})
	a.cosOrdersDueDetailOverlay(c, s, p)
}

func (a *App) cosOMSectionErr(c *ui.Context, p *theme.Palette, msg string) {
	if strings.TrimSpace(msg) != "" {
		cosHumanErrorBlock(c, p, "om-err-"+cosHumanKeyHash(msg), msg)
	}
}

// cosOMStockCoverMetric 库存覆盖/预售摘要：从存量阶段里找库存/覆盖/预售项，没拆分时回落存量合计。
func cosOMStockCoverMetric(b *cosOrdersBoard) (string, string) {
	if b == nil {
		return "—", "暂无数据"
	}
	n := 0
	labels := []string{}
	for _, stg := range b.Stock.Stages {
		low := strings.ToLower(stg.Key + " " + stg.Label)
		if strings.Contains(low, "库存") || strings.Contains(low, "覆盖") || strings.Contains(low, "预售") ||
			strings.Contains(low, "presale") || strings.Contains(low, "cover") || strings.Contains(low, "stock") {
			n += stg.Count
			lbl := strings.TrimSpace(cosHumanOrderMonitorText(stg.Label))
			if lbl == "" {
				lbl = "库存覆盖/预售"
			}
			labels = append(labels, fmt.Sprintf("%s %d", lbl, stg.Count))
		}
	}
	if len(labels) > 0 {
		return fmt.Sprintf("%d 单", n), strings.Join(labels, " · ")
	}
	if b.Stock.Total > 0 {
		return fmt.Sprintf("%d 单", b.Stock.Total), "存量合计（暂无覆盖/预售拆分）"
	}
	return "—", "暂无库存覆盖/预售数据"
}

func (a *App) cosOMMetrics(c *ui.Context, p *theme.Palette, st *cosOrderMonitorState) {
	metrics := make([]cosMetric, 0, 6)
	// 1. 今日单量
	todayVal, todayDelta := "—", "暂无数据"
	if st.board != nil {
		todayVal = fmt.Sprintf("%d 单", st.board.Today.OrderCount)
		todayDelta = fmt.Sprintf("昨日 %d 单", st.board.Today.PreviousDayCount)
	} else if st.progress != nil {
		todayVal = fmt.Sprintf("%d 单", st.progress.TotalOrders)
		todayDelta = "来自订单列表"
	}
	metrics = append(metrics, cosMetric{Label: "今日单量", Value: todayVal, Delta: todayDelta})
	// 2. 库存覆盖/预售
	covVal, covDelta := cosOMStockCoverMetric(st.board)
	metrics = append(metrics, cosMetric{Label: "库存覆盖/预售", Value: covVal, Delta: covDelta})
	// 3. 超期未签收
	overVal, overDelta := "—", "暂无数据"
	if st.board != nil {
		n := 0
		for _, t := range st.board.Tasks {
			low := strings.ToLower(t.Key + " " + t.Label)
			if strings.Contains(t.Key, "accept") || strings.Contains(low, "验收") || strings.Contains(low, "签收") {
				n += t.Overdue
			}
		}
		overVal = fmt.Sprintf("%d 单", n)
		overDelta = "验收超期未签收"
	}
	metrics = append(metrics, cosMetric{Label: "超期未签收", Value: overVal, Delta: overDelta})
	// 4. 流程中
	flowVal, flowDelta := "—", "暂无数据"
	if st.board != nil {
		flowVal = fmt.Sprintf("%d 条", st.board.Workflow.TotalOpen)
		flowDelta = fmt.Sprintf("人工待处理 %d 条", st.board.Workflow.ManualPending)
	} else if st.workflows != nil {
		total := 0
		for _, v := range st.workflows.Counts {
			total += v
		}
		flowVal = fmt.Sprintf("%d 条", total)
		flowDelta = "流程实例合计"
	}
	metrics = append(metrics, cosMetric{Label: "流程中", Value: flowVal, Delta: flowDelta})
	// 5. 待审批
	apprVal, apprDelta := "—", "暂无数据"
	if st.apprErr != "" {
		apprVal, apprDelta = "读取失败", "详见技术详情"
	} else if st.approvals != nil || st.brief != nil || st.board != nil {
		apprVal = fmt.Sprintf("%d 条", len(st.approvals))
		apprDelta = "待处理审批"
	}
	metrics = append(metrics, cosMetric{Label: "待审批", Value: apprVal, Delta: apprDelta})
	// 6. 报警规则
	alertVal, alertDelta := "—", "暂无数据"
	if st.alertsErr != "" {
		alertVal, alertDelta = "读取失败", "详见技术详情"
	} else if st.alerts != nil || st.brief != nil || st.board != nil {
		alertVal = fmt.Sprintf("%d 条", len(ruleHitsOfAlerts(st.alerts)))
		alertDelta = "命中报警规则"
	}
	metrics = append(metrics, cosMetric{Label: "报警规则", Value: alertVal, Delta: alertDelta})
	a.cosMetricStrip(c, p, metrics)
}

func cosOMCard(c *ui.Context, p *theme.Palette, title string, children func()) {
	card := cvCard(c, p)
	card.Margin(0, 0, 8, 0)
	card.Children(func() {
		ui.Column(c).FillWidth().Children(func() {
			ui.Text(c, title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Margin(0, 0, 4, 0)
			children()
		})
	})
}

func (a *App) cosOMOverview(c *ui.Context, p *theme.Palette, st *cosOrderMonitorState) {
	cosOMCard(c, p, "今日结论", func() {
		if st.briefErr != "" {
			a.cosOMSectionErr(c, p, st.briefErr)
		}
		if st.brief != nil {
			b := st.brief
			verdict := strings.TrimSpace(b.Overall.VerdictLabel)
			if verdict == "" {
				verdict = cosHumanTerm(b.Overall.Verdict)
			}
			if verdict == "" {
				verdict = "已生成"
			}
			verdict = cosHumanOrderMonitorText(verdict)
			meta := []string{}
			if b.BusinessDay != "" {
				meta = append(meta, "业务日 "+b.BusinessDay)
			}
			if b.GeneratedAt != "" {
				meta = append(meta, "生成于 "+cosalertsTime(b.GeneratedAt))
			}
			meta = append(meta, "结论："+verdict)
			ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			if b.Overall.Headline != "" {
				ui.Text(c, "总体："+cosHumanOrderMonitorText(b.Overall.Headline)).FontSize(textSm).
					TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
			}
			if b.Overall.Summary != "" {
				ui.Text(c, cosHumanOrderMonitorText(b.Overall.Summary)).FontSize(textXs).
					TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
		}
		if st.boardErr != "" {
			a.cosOMSectionErr(c, p, st.boardErr)
		}
		if st.board != nil {
			b := st.board
			line := fmt.Sprintf("今日新单 %d 单（昨日 %d 单）· 存量 %d 单 · 流程 %d 条（人工待处理 %d 条）· 待审批 %d 条 · 报警规则 %d 条",
				b.Today.OrderCount, b.Today.PreviousDayCount, b.Stock.Total, b.Workflow.TotalOpen,
				b.Workflow.ManualPending, len(st.approvals), len(ruleHitsOfAlerts(st.alerts)))
			ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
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
		raw := map[string]any{
			"brief": st.brief, "board": st.board,
			"approvals": st.approvals, "alerts": st.alerts,
		}
		cosHumanTechFoldWithLabel(c, p, "om-overview-raw", "查看技术详情", cosHumanJSON(raw))
	})
}

func ruleHitsOfAlerts(a *cosAlertsResp) []cosAlertRule {
	if a == nil {
		return nil
	}
	return a.Alerts
}

// cosOMFoldOpen 经营提示/口径说明/系统动态的展开状态（按 key；默认收起）。
var cosOMFoldOpen = map[string]bool{}

// cosOMFold 轻量折叠区：首屏不铺文字，展开才显示完整内容。
func cosOMFold(c *ui.Context, p *theme.Palette, key, closedLabel, openLabel, raw string) {
	k := "omfold-" + key
	open := cosOMFoldOpen[k]
	lbl := closedLabel
	if open {
		lbl = openLabel
	}
	btn := ui.ButtonBase(c.Key(k)).Shrink(0).Margin(6, 0, 0, 0).Label(lbl)
	btn.Children(func() {
		ui.Text(c, lbl).FontSize(textXs).TextColor(p.MutedForeground)
	})
	if btn.Clicked() {
		cosOMFoldOpen[k] = !open
		open = !open
	}
	if open {
		ui.Text(c, raw).FontSize(textXs).TextColor(p.MutedForeground).
			Margin(4, 0, 0, 0).Padding(8).Radius(radiusXs).
			Background(p.Muted.Alpha(0.35)).Wrap()
	}
}

// cosOMFocus 把「现在最该关注」从结论文字改成具体对象：每条规则给命中的样例订单，
// 点单查看该单节点、断点和下一步；非订单对象（对账行/客户）如实展示不硬跳。
func (a *App) cosOMFocus(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosOrderMonitorState) {
	cosOMCard(c, p, "现在最该关注", func() {
		alerts := ruleHitsOfAlerts(st.alerts)
		totalHits := 0
		for _, r := range alerts {
			if r.Count > 0 {
				totalHits += r.Count
			}
		}
		rules, hiddenRules, hiddenHits := cosOMFocusRules(alerts, 4, 2)
		empty := true
		if len(st.approvals) > 0 {
			empty = false
			ui.Text(c, fmt.Sprintf("待你审批 %d 条", len(st.approvals))).FontSize(textXs).FontWeight(600).
				TextColor(p.Foreground).Margin(2, 0, 0, 0)
			for i, ap := range st.approvals {
				if i >= 3 {
					break
				}
				ap := ap
				row := ui.ButtonBase(c.Key(s.key("om-focus-appr-"+ap.ID))).FillWidth().Shrink(0).Radius(radiusXs).
					Padding(4, 6).Margin(2, 0, 0, 0).AlignItems(ui.Center).Label(ap.ID)
				if row.Hovered() {
					row.Background(p.Muted.Alpha(0.4))
				}
				row.Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Text(c, cosApprovalActionText(ap)).FontSize(textXs).TextColor(p.Foreground).
							Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
						if ap.RequestedAt != "" {
							ui.Text(c, cosalertsTime(ap.RequestedAt)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
						}
						ui.Text(c, "去审批 ›").FontSize(textXs).TextColor(p.Primary).Shrink(0).MaxLines(1)
					})
				})
				if row.Clicked() {
					a.cosEnterSection(s, cosSecApprovals)
				}
			}
		}
		if len(rules) > 0 {
			empty = false
			ui.Text(c, fmt.Sprintf("规则命中 %d 条，按严重度和数量排序；点订单看该单的节点、断点和下一步。", totalHits)).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		}
		for _, r := range rules {
			a.cosIssueRuleBlock(c, s, p, r, "om")
		}
		if empty {
			msg := "当前没有命中订单。"
			if st.alerts == nil && st.alertsErr == "" {
				msg = "正在加载报警规则…"
			}
			ui.Text(c, msg).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
		}
		if len(rules) > 0 || hiddenRules > 0 {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(8, 0, 0, 0).Children(func() {
				more := "报警规则已全部展示"
				if hiddenRules > 0 {
					more = fmt.Sprintf("另有 %d 条规则（共 %d 条命中）未展开", hiddenRules, hiddenHits)
				}
				ui.Text(c, more).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				ab := ui.ButtonBase(c.Key(s.key("om-focus-all-alerts"))).Shrink(0).Label("查看全部报警规则 ›")
				ab.Children(func() {
					ui.Text(c, "查看全部报警规则 ›").FontSize(textXs).TextColor(p.Primary)
				})
				if ab.Clicked() {
					a.cosEnterSection(s, cosSecAlerts)
				}
			})
		}
		if st.brief != nil && len(st.brief.Priorities) > 0 {
			lines := make([]string, 0, len(st.brief.Priorities))
			for _, pr := range st.brief.Priorities {
				lines = append(lines, "• "+cosOMPriorityLine(pr))
			}
			cosOMFold(c, p, "hints", fmt.Sprintf("经营提示（%d 条）", len(st.brief.Priorities)), "收起经营提示", strings.Join(lines, "\n"))
		}
		if st.brief != nil && len(st.brief.Caveats) > 0 {
			caveats := make([]string, 0, len(st.brief.Caveats))
			for _, cv := range st.brief.Caveats {
				caveats = append(caveats, strings.TrimSpace(cosHumanOrderMonitorText(cv)))
			}
			cosOMFold(c, p, "caveats", fmt.Sprintf("口径说明（%d 条）", len(st.brief.Caveats)), "收起口径说明", strings.Join(caveats, "\n"))
		}
		raw := map[string]any{"priorities": map[string]any(nil), "alerts": st.alerts, "approvals": st.approvals}
		if st.brief != nil {
			raw["priorities"] = st.brief.Priorities
			raw["caveats"] = st.brief.Caveats
		}
		cosHumanTechFoldWithLabel(c, p, "om-focus-raw", "查看技术详情", cosHumanJSON(raw))
	})
}

// cosOMFocusSampleRow 一条具体对象：订单可点开只读生命周期详情；对账行/客户只展示。
func (a *App) cosOMFocusSampleRow(c *ui.Context, s *cosPanel, p *theme.Palette, r cosOMFocusRule, sm cosOMFocusSample) {
	id := sm.DisplayID()
	who := strings.TrimSpace(sm.Customer)
	goods := strings.TrimSpace(cosHumanOrderMonitorText(sm.Goods))
	if goods != "" {
		if who != "" {
			who += " · " + goods
		} else {
			who = goods
		}
	}
	if who == "" {
		who = "—"
	}
	detail := cosOMFocusSampleDetail(sm)
	params := cosIssueParamsOf(r.Rule, sm.Reason, sm.Status)
	if strings.TrimSpace(sm.BusinessDate) != "" {
		params = append(params, cosIssueParam{Label: "业务日", Value: strings.TrimSpace(sm.BusinessDate)})
	}
	clickable := sm.Clickable()
	label := sm.StatusLabel()
	drawLine := func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, id).FontSize(textXs).TextColor(p.Primary).Shrink(0).MaxLines(1)
			ui.Text(c, who).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if !clickable {
				ui.Text(c, sm.ObjectLabel()).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			}
			if label != "" && label != "—" {
				ui.Text(c, label).FontSize(textXs).TextColor(cosFSInk(p, strings.ToUpper(strings.TrimSpace(sm.Status)))).Shrink(0).MaxLines(1)
			}
			if clickable {
				ui.Text(c, "详情 ›").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			}
		})
	}
	if clickable {
		row := ui.ButtonBase(c.Key(s.key("om-focus-order-"+r.Rule+"-"+sm.ExternalID))).FillWidth().Shrink(0).
			Radius(radiusXs).Padding(4, 6).Margin(2, 0, 0, 0).AlignItems(ui.Center).Label(id)
		if row.Hovered() {
			row.Background(p.Muted.Alpha(0.4))
		}
		row.Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				drawLine()
				if len(params) > 0 {
					cosIssueParamChips(c, p, params)
				} else if detail != "" {
					ui.Text(c, detail).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
				}
			})
		})
		if row.Clicked() {
			notes := []string{fmt.Sprintf("命中 %s %s", r.Rule, strings.TrimSpace(cosHumanOrderMonitorText(r.Title)))}
			if ow := strings.TrimSpace(cosHumanOperatorLabel(r.Owner)); ow != "" {
				notes = append(notes, "负责人："+ow)
			}
			a.cosOrdersDueDetailOpenNotes(s, cosOrdersTaskSample{
				OrderNo:      sm.ExternalID, // 生命周期接口认 external_id（实测），不传源单号
				Customer:     sm.Customer,
				Goods:        sm.Goods,
				StatusLabel:  label,
				BusinessDate: sm.BusinessDate,
			}, notes)
		}
		return
	}
	ui.Column(c).FillWidth().Margin(2, 0, 0, 0).Padding(4, 6).Children(func() {
		drawLine()
		if len(params) > 0 {
			cosIssueParamChips(c, p, params)
		} else if detail != "" {
			ui.Text(c, detail).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		}
	})
}

// cosIssueRuleBlock 一条规则的「问题单」块：规则/问题、负责人、下一步短动作、参数化样例；
// 完整规则说明/原因默认收起。订单监控与今日运营共用。scope 区分同页不同入口的 key。
func (a *App) cosIssueRuleBlock(c *ui.Context, s *cosPanel, p *theme.Palette, r cosOMFocusRule, scope string) {
	ui.Column(c).FillWidth().Margin(8, 0, 0, 0).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			cosStatusPill(c, p, cosOMFocusSeverityLabel(r.Severity))
			ui.Text(c, strings.TrimSpace(r.Rule+" "+cosHumanOrderMonitorText(r.Title))).FontSize(textSm).FontWeight(600).
				TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			ui.Text(c, fmt.Sprintf("命中 %d 条", r.Count)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
		})
		if ow := strings.TrimSpace(cosHumanOperatorLabel(r.Owner)); ow != "" {
			ui.Text(c, "负责人 "+ow).FontSize(textXs).TextColor(p.MutedForeground)
		}
		if hint := cosWorkRuleHint(r.Rule); hint != "" {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
				ui.Text(c, "下一步："+hint).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
				if cosRuleHasFlow(r.Rule) {
					bb := ui.ButtonBase(c.Key(s.key("issue-board-" + scope + "-" + r.Rule))).Shrink(0).Label("去流程看板 ›")
					bb.Children(func() { ui.Text(c, "去流程看板 ›").FontSize(textXs).TextColor(p.Primary) })
					if bb.Clicked() {
						a.cosboardOpenRule(s, r.Rule)
					}
				}
			})
		}
		for _, sm := range r.Samples {
			a.cosOMFocusSampleRow(c, s, p, r, sm)
		}
		// 完整规则说明 + 每条样例的完整原因/备注默认折叠，首屏不再铺长句。
		lines := make([]string, 0, len(r.Samples)+1)
		if sum := strings.TrimSpace(cosHumanOrderMonitorText(r.Summary)); sum != "" {
			lines = append(lines, "规则说明："+sum)
		}
		for _, sm := range r.Samples {
			detail := cosOMFocusSampleDetail(sm)
			if detail == "" {
				detail = strings.TrimSpace(cosHumanOrderMonitorText(sm.Status))
			}
			if detail != "" {
				lines = append(lines, "· "+sm.DisplayID()+"："+detail)
			}
		}
		if len(lines) > 0 {
			cosOMFold(c, p, "issue-"+scope+"-"+r.Rule, "查看完整说明", "收起完整说明", strings.Join(lines, "\n"))
		}
	})
}

func (a *App) cosOMLifecycle(c *ui.Context, p *theme.Palette, st *cosOrderMonitorState) {
	cosOMCard(c, p, "库存与链路", func() {
		if st.board == nil {
			if st.boardErr == "" {
				ui.Text(c, "暂无数据。").FontSize(textXs).TextColor(p.MutedForeground)
			}
		} else {
			b := st.board
			parts := make([]string, 0, len(b.Stock.Stages))
			for _, sg := range b.Stock.Stages {
				lbl := strings.TrimSpace(cosHumanOrderMonitorText(sg.Label))
				if lbl == "" || !cosHumanHasHan(lbl) {
					lbl = cosOMWorkflowCountLabel(sg.Key)
				}
				parts = append(parts, fmt.Sprintf("%s %d", lbl, sg.Count))
			}
			line := fmt.Sprintf("存量 %d 单", b.Stock.Total)
			if len(parts) > 0 {
				line += " · " + strings.Join(parts, " · ")
			}
			ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			ui.Text(c, fmt.Sprintf("验收：已发货待验收 %d · 部分签收 %d · 已签收 %d · 有回单 %d · 缺回单 %d",
				b.Stock.Acceptance.ShippedWaiting, b.Stock.Acceptance.PartialSigned, b.Stock.Acceptance.Signed,
				b.Stock.Acceptance.SignedWithReceipt, b.Stock.Acceptance.SignedWithoutRcpt)).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			ui.Text(c, fmt.Sprintf("今日已完成：拣货 %d · 回单上传 %d · 待审 %d · 回写完成 %d · 关单 %d",
				b.TodayDone.PickedOrders, b.TodayDone.ReceiptsUploaded, b.TodayDone.ReceiptsReviewPending,
				b.TodayDone.ReceiptsWritebackDone, b.TodayDone.WorkflowsClosed)).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		if st.workflows != nil {
			keys := make([]string, 0, len(st.workflows.Counts))
			for k := range st.workflows.Counts {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			wparts := make([]string, 0, len(keys))
			for _, k := range keys {
				wparts = append(wparts, fmt.Sprintf("%s %d 条", cosOMWorkflowCountLabel(k), st.workflows.Counts[k]))
			}
			if len(wparts) > 0 {
				ui.Text(c, "流程实例统计："+strings.Join(wparts, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
			if note := strings.TrimSpace(cosHumanOrderMonitorText(st.workflows.Note)); note != "" {
				ui.Text(c, "流程说明："+note).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
		}
		if st.wfErr != "" {
			a.cosOMSectionErr(c, p, st.wfErr)
		}
		a.cosOMEvents(c, p, st)
		raw := map[string]any{"stock": nil, "workflow": nil, "workflows": st.workflows, "events": st.events, "wf_events": st.wfEvents, "appr_events": st.apprEvents}
		if st.board != nil {
			raw["stock"] = st.board.Stock
			raw["today_done"] = st.board.TodayDone
			raw["workflow"] = st.board.Workflow
		}
		cosHumanTechFoldWithLabel(c, p, "om-lifecycle-raw", "查看技术详情", cosHumanJSON(raw))
	})
}

func (a *App) cosOMTasks(c *ui.Context, p *theme.Palette, st *cosOrderMonitorState) {
	cosOMCard(c, p, "今天要完成", func() {
		if st.board == nil {
			ui.Text(c, "暂无数据。").FontSize(textXs).TextColor(p.MutedForeground)
			return
		}
		if len(st.board.Tasks) == 0 {
			ui.Text(c, "暂无任务。").FontSize(textXs).TextColor(p.MutedForeground)
			return
		}
		for _, t := range st.board.Tasks {
			label := strings.TrimSpace(cosHumanOrderMonitorText(t.Label))
			if label == "" || !cosHumanHasHan(label) {
				label = cosOMNodeLabel(t.Key)
			}
			line := fmt.Sprintf("%s：%d 条（今日到期 %d · 超期 %d · 未排期 %d）", label, t.Count, t.DueToday, t.Overdue, t.Unscheduled)
			ui.Text(c, line).FontSize(textXs).TextColor(p.Foreground).Margin(4, 0, 0, 0).Wrap()
			if hint := strings.TrimSpace(cosHumanOrderMonitorText(t.ActionHint)); hint != "" {
				ui.Text(c, "  "+hint).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(2).Wrap()
			}
			for i, sm := range t.Samples {
				if i >= 2 {
					break
				}
				sline := "  · " + orDash(sm.OrderNo) + " " + orDash(cosHumanOrderMonitorText(sm.Customer)) +
					" " + orDash(cosHumanOrderMonitorText(sm.Goods)) + " · " + cosOrdersTaskDueText(sm)
				ui.Text(c, sline).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Wrap()
			}
		}
	})
}

func (a *App) cosOMOrders(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosOrderMonitorState) {
	cosOMCard(c, p, "订单列表", func() {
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
			ui.Column(c.Key("cos-om-order-"+o.ExternalID)).FillWidth().Padding(8).Margin(4, 0, 0, 0).
				Radius(radiusSm).Border(1, p.Border).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, orDash(o.ExternalID)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Shrink(0).MaxLines(1)
					g2Badge(c, cosOMOrderStatusLabel(o.FulfillmentStatus), cosFSInk(p, o.FulfillmentStatus), ui.Color{}, p.Border)
					ui.Text(c, "门店："+orDash(cosHumanOrderMonitorText(o.Customer))).FontSize(textXs).
						TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
					ui.Text(c, fmt.Sprintf("规则 %d", o.RuleCount)).FontSize(textXs).
						TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
					if st.selOrder == o.ExternalID {
						ui.Button(c, "收起").Key(s.key("om-order-close-" + o.ExternalID)).Shrink(0).OnClick(func() { a.cosOrderMonitorSelect(s, o.ExternalID) })
					} else {
						ui.Button(c, "查看生命周期").Key(s.key("om-order-open-" + o.ExternalID)).Shrink(0).OnClick(func() { a.cosOrderMonitorSelect(s, o.ExternalID) })
					}
				})
				meta := make([]string, 0, 4)
				if g := strings.TrimSpace(cosHumanOrderMonitorText(o.Goods)); g != "" {
					meta = append(meta, g)
				}
				if o.BusinessDate != "" {
					meta = append(meta, "业务日期 "+o.BusinessDate)
				}
				if o.AgeDays > 0 {
					meta = append(meta, fmt.Sprintf("已过 %d 天", o.AgeDays))
				}
				if o.MaxOverdueDays > 0 {
					meta = append(meta, fmt.Sprintf("超期 %d 天", o.MaxOverdueDays))
				}
				if len(meta) > 0 {
					ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				}
				if len(o.RuleHits) > 0 {
					ui.Row(c).FillWidth().Wrap().Gap(4).Margin(2, 0, 0, 0).Children(func() {
						for _, h := range o.RuleHits {
							txt := strings.TrimSpace(cosHumanOrderMonitorText(h.Rule) + " " + cosHumanOrderMonitorText(h.Title))
							if h.OverdueDays != nil {
								txt += fmt.Sprintf(" · 超期 %d 天", *h.OverdueDays)
							}
							ink := p.MutedForeground
							switch strings.ToLower(strings.TrimSpace(h.Severity)) {
							case "error":
								ink = p.Destructive
							case "warn", "warning":
								ink = cvIndAmber(p)
							}
							g2Badge(c, txt, ink, ui.Color{}, p.Border)
						}
					})
				}
				if st.selOrder == o.ExternalID {
					ui.Column(c.Key("cos-om-life-"+o.ExternalID)).FillWidth().Padding(8).Margin(4, 0, 0, 0).Radius(radiusSm).
						Border(1, p.Border).Background(p.Muted.Alpha(0.25)).Children(func() {
						if st.selLoading {
							ui.Text(c, "生命周期加载中…").FontSize(textXs).TextColor(p.MutedForeground)
							return
						}
						if st.selErr != "" {
							cosHumanErrorBlock(c, p, "om-life-err-"+o.ExternalID, "生命周期读取失败："+st.selErr)
							return
						}
						l := st.selLife
						if l == nil {
							return
						}
						ui.Text(c, fmt.Sprintf("当前节点 %s · 状态 %s · 业务日 %s · 账龄 %d 天",
							orDash(cosOMNodeLabel(l.CurrentNode)), cosOMOrderStatusLabel(l.CurrentStatus),
							orDash(l.BusinessDate), l.AgeDays)).
							FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
						if l.RecommendedAction != "" {
							ui.Text(c, "建议："+cosHumanOrderMonitorText(l.RecommendedAction)).FontSize(textXs).
								TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
						}
						for _, n := range l.Nodes {
							label := strings.TrimSpace(cosHumanOrderMonitorText(n.Label))
							if label == "" {
								label = cosOMNodeLabel(n.Node)
							}
							state := cosOMNodeStateLabel(n.State)
							line := "  " + label
							if state != "" {
								line += " · " + state
							}
							if n.Rule != "" {
								line += " · 规则 " + strings.TrimSpace(cosHumanOrderMonitorText(n.Rule))
							}
							if ts := strings.TrimSpace(n.EnteredAt); ts != "" {
								line += " · " + cosalertsTime(ts)
							}
							ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
						}
						for _, al := range l.Alerts {
							parts := []string{}
							if r := strings.TrimSpace(cosHumanOrderMonitorText(al.Rule)); r != "" {
								parts = append(parts, r)
							}
							if v := strings.TrimSpace(cosHumanOrderMonitorText(al.Verdict)); v != "" {
								parts = append(parts, v)
							}
							if n := strings.TrimSpace(cosHumanOrderMonitorText(al.Note)); n != "" {
								parts = append(parts, n)
							}
							ui.Text(c, "  报警 "+strings.Join(parts, " · ")).FontSize(textXs).TextColor(cvIndAmber(p)).Wrap()
						}
						cosHumanTechFoldWithLabel(c, p, "om-life-raw-"+o.ExternalID, "查看技术详情", cosHumanJSON(l))
					})
				}
				cosHumanTechFoldWithLabel(c, p, "om-order-raw-"+o.ExternalID, "查看技术详情", cosHumanJSON(o))
			})
		}
		if pr.TotalOrders > len(show) {
			ui.Text(c, fmt.Sprintf("仅显示前 %d / %d 单。", len(show), pr.TotalOrders)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		}
	})
}

func cosOMNodeStateLabel(st string) string {
	s := strings.TrimSpace(st)
	switch strings.ToLower(s) {
	case "done", "completed", "ok":
		return "已完成"
	case "warn", "warning":
		return "警告"
	case "error", "failed":
		return "异常"
	case "pending", "todo":
		return "待处理"
	case "active", "running", "in_progress":
		return "进行中"
	case "skipped":
		return "已跳过"
	case "":
		return ""
	}
	if cosHumanHasHan(s) {
		return cosHumanOrderMonitorText(s)
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "待处理"
}

func (a *App) cosOMEvents(c *ui.Context, p *theme.Palette, st *cosOrderMonitorState) {
	if st.eventsErr != "" {
		a.cosOMSectionErr(c, p, st.eventsErr)
	}
	if st.eventsExtraErr != "" {
		a.cosOMSectionErr(c, p, st.eventsExtraErr)
	}
	if len(st.events) == 0 && len(st.wfEvents) == 0 && len(st.apprEvents) == 0 {
		return
	}
	// 原始事件流默认收起：首屏留给可办的具体订单，不铺系统日志。
	lines := make([]string, 0, 24)
	if len(st.events) == 0 {
		lines = append(lines, "实时动态：暂无事件")
	} else {
		lines = append(lines, "实时动态")
	}
	show := st.events
	if len(show) > 12 {
		show = show[:12]
	}
	for _, ev := range show {
		lines = append(lines, "• "+cosOMEventLine(ev))
	}
	if len(st.wfEvents) > 0 {
		lines = append(lines, fmt.Sprintf("流程事件（最近 %d 条）", len(st.wfEvents)))
		for i, ev := range st.wfEvents {
			if i >= 6 {
				break
			}
			lines = append(lines, "• "+cosOMEventLine(ev))
		}
	}
	if len(st.apprEvents) > 0 {
		lines = append(lines, fmt.Sprintf("审批事件（最近 %d 条）", len(st.apprEvents)))
		for i, ev := range st.apprEvents {
			if i >= 4 {
				break
			}
			lines = append(lines, "• "+cosOMEventLine(ev))
		}
	}
	cosOMFold(c, p, "events",
		fmt.Sprintf("系统动态（实时 %d · 流程 %d · 审批 %d）", len(st.events), len(st.wfEvents), len(st.apprEvents)),
		"收起系统动态", strings.Join(lines, "\n"))
}
