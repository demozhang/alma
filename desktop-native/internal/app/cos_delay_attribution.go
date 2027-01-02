package app

// 分析 · 延迟归因与异常传导（2027-01-01）。
//
// 参考创始人发的两张「供应链运营分析」图（延迟订单五类归因 / 异常传导链），
// 做进承诺 OS「分析」页：只用系统真实数据（盛包 WayLink 订单、报警规则、计划日、
// 订单每日快照、库存快照、批次拣货/回单耗时、流程在办），缺数据就标「不可判定」，
// 不编造占比、延误小时或因果关系。
//
// 数据源（只读 GET）：
//   GET /v1/tenants/{t}/app-plugins/shengbao-waylink/delay-attribution?limit=12
//     → shengbao.delay-attribution.v1（口径/定义/caveats 由后端与页面同源返回）
// 非盛包租户 404 → 如实空态；错误显示真实错误并可重试。
// 本文件只读，无写接口；不发消息、不改规则/流程/订单。

import (
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ---- 接口响应结构（只取页面需要字段；null 用指针保留「不可判定/缺失」语义） ----

type cosDelayMainCause struct {
	Key   string   `json:"key"`
	Label string   `json:"label"`
	Count int      `json:"count"`
	Share *float64 `json:"share"`
}

type cosDelayCause struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Stage    string   `json:"stage"`
	Count    *int     `json:"count"`
	Share    *float64 `json:"share"`
	Evidence string   `json:"evidence"`
	Action   string   `json:"action"`
	Owner    string   `json:"owner"`
	Status   string   `json:"status"`
}

type cosDelayScenario struct {
	Key           string   `json:"key"`
	Scene         string   `json:"scene"`
	PrimaryReason string   `json:"primary_reason"`
	StageLabel    string   `json:"stage_label"`
	Count         int      `json:"count"`
	Share         *float64 `json:"share"`
	Owner         string   `json:"owner"`
	Evidence      string   `json:"evidence"`
	PrimaryCause  string   `json:"primary_cause"`
	EvidenceRule  string   `json:"evidence_rule"`
}

type cosDelayNode struct {
	Key            string         `json:"key"`
	Label          string         `json:"label"`
	Open           int            `json:"open"`
	DelayedInStage int            `json:"delayed_in_stage"`
	RuleHits       map[string]int `json:"rule_hits"`
}

type cosDelayDuration struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	AvgHours    *float64 `json:"avg_hours"`
	MedianHours *float64 `json:"median_hours"`
	Sample      int      `json:"sample"`
}

type cosDelayPropagation struct {
	Nodes               []cosDelayNode     `json:"nodes"`
	Durations           []cosDelayDuration `json:"durations"`
	DurationWindowDays  int                `json:"duration_window_days"`
	DurationWindowStart string             `json:"duration_window_start"`
	Note                string             `json:"note"`
}

type cosDelayMatrixRow struct {
	Rule        string         `json:"rule"`
	Title       string         `json:"title"`
	Severity    string         `json:"severity"`
	Owner       string         `json:"owner"`
	Count       int            `json:"count"`
	GlobalCount int            `json:"global_count"`
	Cells       map[string]int `json:"cells"`
	Level       string         `json:"level"`
	Scope       string         `json:"scope"`
}

type cosDelayOtherRule struct {
	Rule            string `json:"rule"`
	Title           string `json:"title"`
	Module          string `json:"module"`
	HitCount        int    `json:"hit_count"`
	Severity        string `json:"severity"`
	Owner           string `json:"owner"`
	Summary         string `json:"summary"`
	DataQualityOnly bool   `json:"data_quality_only"`
}

type cosDelayImpactMatrix struct {
	Columns       []string            `json:"columns"`
	Rows          []cosDelayMatrixRow `json:"rows"`
	OtherRules    []cosDelayOtherRule `json:"other_rules"`
	IntensityRule string              `json:"intensity_rule"`
	Note          string              `json:"note"`
}

type cosDelayInventory struct {
	Total             int      `json:"total"`
	Negative          int      `json:"negative"`
	NegativeRate      *float64 `json:"negative_rate"`
	ThresholdSet      int      `json:"threshold_set"`
	ThresholdCoverage *float64 `json:"threshold_coverage"`
	ThresholdBreach   int      `json:"threshold_breach"`
	ZeroQuantity      int      `json:"zero_quantity"`
	LowNonnegative    int      `json:"low_nonnegative"`
	Linkable          bool     `json:"linkable"`
	StockoutRate      *float64 `json:"stockout_rate"`
	Verdict           string   `json:"verdict"`
	Evidence          []string `json:"evidence"`
}

type cosDelayChangeItem struct {
	ExternalID string   `json:"external_id"`
	OrderNo    string   `json:"order_no"`
	Customer   string   `json:"customer"`
	Changes    []string `json:"changes"`
	ChangeType string   `json:"change_type"`
}

type cosDelayChanges struct {
	DayFrom        string               `json:"day_from"`
	DayTo          string               `json:"day_to"`
	AvailableDays  []string             `json:"available_days"`
	Baseline       bool                 `json:"baseline"`
	Summary        map[string]int       `json:"summary"`
	TotalChanged   int                  `json:"total_changed"`
	DelayedChanged int                  `json:"delayed_changed"`
	DelayedItems   []cosDelayChangeItem `json:"delayed_items"`
	JoinedComplete bool                 `json:"joined_complete"`
}

type cosDelayWorkflowRule struct {
	Rule          string `json:"rule"`
	Title         string `json:"title"`
	StageLabel    string `json:"stage_label"`
	OpenInstances int    `json:"open_instances"`
	ManualPending int    `json:"manual_pending"`
}

type cosDelayWorkflow struct {
	TotalOpen     int                    `json:"total_open"`
	ManualPending int                    `json:"manual_pending"`
	ByRule        []cosDelayWorkflowRule `json:"by_rule"`
	Note          string                 `json:"note"`
}

type cosDelayRuleHit struct {
	Rule          string `json:"rule"`
	Title         string `json:"title"`
	Severity      string `json:"severity"`
	ThresholdDays *int   `json:"threshold_days"`
	OverdueDays   *int   `json:"overdue_days"`
}

type cosDelaySnapshotChange struct {
	Changes    []string `json:"changes"`
	ChangeType string   `json:"change_type"`
	DayFrom    string   `json:"day_from"`
	DayTo      string   `json:"day_to"`
}

type cosDelayOrder struct {
	ExternalID         string                  `json:"external_id"`
	OrderNo            string                  `json:"order_no"`
	Customer           string                  `json:"customer"`
	Goods              string                  `json:"goods"`
	FulfillmentStatus  string                  `json:"fulfillment_status"`
	Stage              string                  `json:"stage"`
	StageLabel         string                  `json:"stage_label"`
	WarehouseMode      string                  `json:"warehouse_mode"`
	WarehouseModeLabel string                  `json:"warehouse_mode_label"`
	BusinessDate       string                  `json:"business_date"`
	AgeDays            *int                    `json:"age_days"`
	PlannedPickingDate string                  `json:"planned_picking_date"`
	PlannedShipDate    string                  `json:"planned_ship_date"`
	OverdueDays        int                     `json:"overdue_days"`
	OverdueBasis       string                  `json:"overdue_basis"`
	PrimaryCause       string                  `json:"primary_cause"`
	PrimaryCauseLabel  string                  `json:"primary_cause_label"`
	RuleHits           []cosDelayRuleHit       `json:"rule_hits"`
	OtherRules         []string                `json:"other_rules"`
	SnapshotChange     *cosDelaySnapshotChange `json:"snapshot_change"`
	Evidence           []string                `json:"evidence"`
	Owner              string                  `json:"owner"`
}

type cosDelayAttribution struct {
	SchemaVersion string   `json:"schema_version"`
	GeneratedAt   string   `json:"generated_at"`
	BusinessDay   string   `json:"business_day"`
	TenantID      string   `json:"tenant_id"`
	PluginID      string   `json:"plugin_id"`
	Definitions   []string `json:"definitions"`
	Summary       struct {
		ActiveOrders       int                `json:"active_orders"`
		SignedOrders       int                `json:"signed_orders"`
		SignedRate         *float64           `json:"signed_rate"`
		OpenOrders         int                `json:"open_orders"`
		DelayedOrders      int                `json:"delayed_orders"`
		DelayedRatio       *float64           `json:"delayed_ratio"`
		MainCause          *cosDelayMainCause `json:"main_cause"`
		MultiRuleOrders    int                `json:"multi_rule_orders"`
		UnclassifiedOrders int                `json:"unclassified_orders"`
		OpenRuleCounts     map[string]int     `json:"open_rule_counts"`
		R10NotOverdue      int                `json:"r10_not_overdue"`
		R9NotOverdue       int                `json:"r9_not_overdue"`
		R11Open            int                `json:"r11_open"`
		Headline           string             `json:"headline"`
		KeyFindings        []string           `json:"key_findings"`
	} `json:"summary"`
	Causes       []cosDelayCause      `json:"causes"`
	Scenarios    []cosDelayScenario   `json:"scenarios"`
	Propagation  cosDelayPropagation  `json:"propagation"`
	ImpactMatrix cosDelayImpactMatrix `json:"impact_matrix"`
	Inventory    cosDelayInventory    `json:"inventory"`
	Changes      cosDelayChanges      `json:"changes"`
	Workflow     cosDelayWorkflow     `json:"workflow"`
	Orders       []cosDelayOrder      `json:"orders"`
	OrdersTotal  int                  `json:"orders_total"`
	OrdersLimit  int                  `json:"orders_limit"`
	Caveats      []string             `json:"caveats"`
}

// delayAttribution 拉延迟归因（只读；盛包插件专属；其他租户 404 如实提示）。
func (c *cosClient) delayAttribution() (*cosDelayAttribution, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	resp, err := c.do("GET", "/v1/tenants/"+tenant+"/app-plugins/shengbao-waylink/delay-attribution?limit=12", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		if resp.StatusCode == 404 {
			return nil, cosErrf(404, "这个页面暂时没有可用的订单数据。延迟归因目前只支持盛包（WayLink）的订单；如果已经开通，可能是服务还没恢复，可以稍后点「重试」。")
		}
		if resp.StatusCode == 403 {
			return nil, cosErrf(403, "当前账号暂时看不到延迟归因。这部分数据仅对所有者开放，可以请所有者查看或调整权限。")
		}
		return nil, cosErrf(resp.StatusCode, "延迟归因暂时没加载出来，请稍后点「重试」；如果一直这样，请把这个问题告诉管理员。")
	}
	var out cosDelayAttribution
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- 本区状态（包级单例，不进 cosPanel，避免共享文件冲突） ----

type cosDelayAttributionState struct {
	tenant  string
	data    *cosDelayAttribution
	err     string
	loading bool
}

var cosDelaySt *cosDelayAttributionState

func cosDelayGet() *cosDelayAttributionState {
	if cosDelaySt == nil {
		cosDelaySt = &cosDelayAttributionState{}
	}
	return cosDelaySt
}

func (a *App) cosDelayAttributionEnsure(s *cosPanel) {
	st := cosDelayGet()
	if s == nil || s.client == nil {
		return
	}
	tenant, _ := s.client.tenantInfo()
	if st.tenant != tenant {
		st.data, st.err, st.loading = nil, "", false
		st.tenant = tenant
	}
	if st.data == nil && st.err == "" && !st.loading {
		a.cosDelayAttributionLoad(s)
	}
}

func (a *App) cosDelayAttributionLoad(s *cosPanel) {
	if s == nil || s.client == nil {
		return
	}
	st := cosDelayGet()
	if st.loading {
		return
	}
	// 先在渲染线程立起 loading，避免同一帧二次渲染在 cosMutateState 回调前重复发请求。
	st.loading, st.err = true, ""
	a.cosMutateState(s, func() { st.loading = true; st.err = "" })
	go func() {
		d, err := cosFetchRetry2(func() (*cosDelayAttribution, error) { return s.client.delayAttribution() })
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.loading = false })
			return
		}
		a.cosMutateState(s, func() {
			st.loading = false
			if err != nil {
				st.data, st.err = nil, err.Error()
			} else {
				st.data, st.err = d, ""
			}
		})
	}()
}

func (a *App) cosDelayAttributionRefresh(s *cosPanel) {
	st := cosDelayGet()
	if st.loading {
		return
	}
	st.data, st.err = nil, ""
	a.cosDelayAttributionLoad(s)
}

// ---- 展示 helper（纯函数，测试靶） ----

func cosDelayPct(v *float64) string {
	if v == nil {
		return "—"
	}
	return fmt.Sprintf("%.1f%%", *v)
}

func cosDelayIntText(v *int) string {
	if v == nil {
		return "—"
	}
	return fmt.Sprintf("%d 单", *v)
}

func cosDelayHours(v *float64) string {
	if v == nil {
		return "—"
	}
	return fmt.Sprintf("%.1f 小时", *v)
}

func cosDelayOr(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

func cosDelayRuleSummary(hits map[string]int) string {
	if len(hits) == 0 {
		return ""
	}
	order := []string{"R3", "R7", "R10", "R4", "R11", "R9"}
	seen := map[string]bool{}
	parts := make([]string, 0, len(hits))
	for _, r := range order {
		if n := hits[r]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s×%d", r, n))
			seen[r] = true
		}
	}
	extra := make([]string, 0)
	for r, n := range hits {
		if n > 0 && !seen[r] {
			extra = append(extra, r)
		}
	}
	sort.Strings(extra)
	for _, r := range extra {
		parts = append(parts, fmt.Sprintf("%s×%d", r, hits[r]))
	}
	return strings.Join(parts, " · ")
}

// cosDelayLevelInk 影响矩阵强度语义色：高→红、中→琥珀、低→绿、空→灰。
func cosDelayLevelInk(p *theme.Palette, level string) ui.Color {
	switch strings.TrimSpace(level) {
	case "高":
		return cvIndRed(p)
	case "中":
		return cvIndAmber(p)
	case "低":
		return cosIndGreen(p)
	default:
		return p.MutedForeground
	}
}

// ---- 视图 ----

func (a *App) cosDelayAttributionContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosDelayAttributionEnsure(s)
	st := cosDelayGet()
	if st.loading && st.data == nil && st.err == "" {
		cosLoadingLine(c, p)
		return
	}
	if st.err != "" && st.data == nil {
		ui.Column(c).FillWidth().Padding(14).Gap(8).Children(func() {
			cosErrLine(c, p, st.err)
			if mgBtn(c.Key(s.key("delay-retry")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "重试"}).Shrink(0).Clicked() {
				a.cosDelayAttributionRefresh(s)
			}
		})
		return
	}
	if st.data == nil {
		cosLoadingLine(c, p)
		return
	}
	d := st.data
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(4, 14, 18, 14).Gap(10).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "延迟归因与异常传导").FontSize(textSm).FontWeight(700).TextColor(p.Foreground).Shrink(0)
				g2Badge(c, "只读", p.MutedForeground, p.Muted.Alpha(0.5), p.Border)
				meta := "业务日 " + cosDelayOr(d.BusinessDay, "—")
				if strings.TrimSpace(d.GeneratedAt) != "" {
					meta += " · 数据更新 " + cosalertsTime(d.GeneratedAt)
				}
				ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				if mgBtn(c.Key(s.key("delay-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
					a.cosDelayAttributionRefresh(s)
				}
			})
			a.cosDelayConclusionSection(c, p, d)
			a.cosDelayCauseSection(c, p, d)
			a.cosDelayScenarioSection(c, p, d)
			a.cosDelayPropagationSection(c, p, d)
			a.cosDelayMatrixSection(c, p, d)
			a.cosDelayInventorySection(c, p, d)
			a.cosDelayChangesWorkflowSection(c, p, d)
			a.cosDelayOrdersSection(c, p, d)
			a.cosDelayDefinitionSection(c, p, d)
		})
	})
}

func cosDelayBullet(c *ui.Context, p *theme.Palette, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(5).Margin(2, 0, 0, 0).Children(func() {
		ui.Text(c, "•").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		ui.Text(c, text).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
	})
}

func (a *App) cosDelayConclusionSection(c *ui.Context, p *theme.Palette, d *cosDelayAttribution) {
	cosSectionCard(c, p, "结论：延迟不是结果，先找到真正卡点", nil, func() {
		ui.Text(c, d.Summary.Headline).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Wrap()
		for _, f := range d.Summary.KeyFindings {
			cosDelayBullet(c, p, f)
		}
		metrics := []cosMetric{
			{Label: "未闭环订单", Value: fmt.Sprintf("%d 单", d.Summary.OpenOrders),
				Delta: fmt.Sprintf("在用 %d 单 · 已签收 %d 单（%s）", d.Summary.ActiveOrders, d.Summary.SignedOrders, cosDelayPct(d.Summary.SignedRate))},
			{Label: "延迟订单", Value: fmt.Sprintf("%d 单", d.Summary.DelayedOrders),
				Delta: fmt.Sprintf("占未闭环 %s", cosDelayPct(d.Summary.DelayedRatio))},
			{Label: "多因叠加", Value: fmt.Sprintf("%d 单", d.Summary.MultiRuleOrders),
				Delta: "命中 ≥2 条延迟相关规则"},
			{Label: "缺货归因", Value: "不可判定", Delta: "阈值覆盖不足 + 无订单↔库存勾稽"},
		}
		if mc := d.Summary.MainCause; mc != nil {
			metrics = append(metrics, cosMetric{Label: "主因", Value: mc.Label,
				Delta: fmt.Sprintf("%d 单 · 占延迟订单 %s", mc.Count, cosDelayPct(mc.Share))})
		}
		a.cosMetricStrip(c, p, metrics)
		ui.Row(c).FillWidth().Wrap().Gap(8).Margin(2, 0, 0, 0).Children(func() {
			ui.Text(c, fmt.Sprintf("可测量卡点占比合计 = 延迟订单 %d 单；缺货/库存不足不计入占比。", d.Summary.DelayedOrders)).
				FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		})
	})
}

func (a *App) cosDelayCauseSection(c *ui.Context, p *theme.Palette, d *cosDelayAttribution) {
	cosSectionCard(c, p, "延迟原因分布（按卡点环节 / 规则）", nil, func() {
		ui.Text(c, "首要原因 = 单张订单的卡点环节（R7 工厂直配 → 备货未完成 → 已备货待发运 → 运输/签收超期 → 待核实）；主因 = 单量最多的类别；占比 = 该类单量 / 延迟订单总数。").
			FontSize(textXs).TextColor(p.MutedForeground).Wrap().Margin(0, 0, 4, 0)
		for _, cs := range d.Causes {
			cs := cs
			unavailable := cs.Status == "unavailable"
			ink := p.Foreground
			if unavailable {
				ink = p.MutedForeground
			}
			ui.Column(c).FillWidth().Margin(4, 0, 0, 0).Padding(8, 9).Radius(8).
				Border(1, p.Border.Alpha(0.7)).Background(p.Background).Gap(3).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
					ui.Text(c, cs.Label).FontSize(textSm).FontWeight(600).TextColor(ink).Shrink(0)
					if d.Summary.MainCause != nil && d.Summary.MainCause.Key == cs.Key {
						g2Badge(c, "主因", p.Primary, p.Primary.Alpha(0.1), p.Primary.Alpha(0.35))
					}
					if unavailable {
						g2Badge(c, "不可判定", p.MutedForeground, p.Muted.Alpha(0.5), p.Border)
					} else {
						ui.Text(c, cosDelayIntText(cs.Count)).FontSize(textSm).FontWeight(600).TextColor(ink).Shrink(0)
						ui.Text(c, "占延迟订单 "+cosDelayPct(cs.Share)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
					}
				})
				if !unavailable && cs.Share != nil {
					ratio := float32(*cs.Share)
					if ratio > 100 {
						ratio = 100
					}
					cosProgressBar(c, p, ratio, p.Primary)
				}
				ui.Text(c, "证据："+cs.Evidence).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
				if strings.TrimSpace(cs.Action) != "" {
					ui.Text(c, "建议："+cs.Action).FontSize(textXs).TextColor(p.Foreground).Wrap()
				}
				meta := "影响环节：" + cosDelayOr(cs.Stage, "—")
				if strings.TrimSpace(cs.Owner) != "" {
					meta += " · 建议责任：" + cs.Owner
				}
				ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			})
		}
	})
}

func (a *App) cosDelayScenarioSection(c *ui.Context, p *theme.Palette, d *cosDelayAttribution) {
	cosSectionCard(c, p, "典型场景拆解（场景 · 主要原因 · 影响环节 · 影响范围）", nil, func() {
		if len(d.Scenarios) == 0 {
			ui.Text(c, "当前没有可拆解的延迟场景。").FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			return
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Padding(5, 6).Background(p.Muted.Alpha(0.4)).Radius(6).Children(func() {
			ui.Text(c, "场景").FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Grow(1.4).MinWidth(0)
			ui.Text(c, "主要原因（证据）").FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Grow(2.2).MinWidth(0)
			ui.Text(c, "影响环节").FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Grow(0.8).MinWidth(0)
			ui.Text(c, "单量").FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Grow(0.5).MinWidth(0)
			ui.Text(c, "占比").FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Grow(0.5).MinWidth(0)
		})
		for i, sc := range d.Scenarios {
			if i > 0 {
				ui.Box(c).FillWidth().Height(1).Shrink(0).Background(p.Border.Alpha(0.6))
			}
			ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Padding(5, 6).Children(func() {
				ui.Text(c, sc.Scene).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1.4).MinWidth(0).Wrap()
				ui.Text(c, sc.PrimaryReason).FontSize(textXs).TextColor(p.Foreground).Grow(2.2).MinWidth(0).Wrap()
				ui.Text(c, cosDelayOr(sc.StageLabel, "—")).FontSize(textXs).TextColor(p.MutedForeground).Grow(0.8).MinWidth(0).Wrap()
				ui.Text(c, fmt.Sprintf("%d 单", sc.Count)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(0.5).MinWidth(0)
				ui.Text(c, cosDelayPct(sc.Share)).FontSize(textXs).TextColor(p.MutedForeground).Grow(0.5).MinWidth(0)
			})
		}
		ui.Text(c, "占比 = 场景单量 / 延迟订单总数；证据单号与逐单明细见下方「可复核证据订单」。").
			FontSize(textXs).TextColor(p.MutedForeground).Wrap().Margin(4, 0, 0, 0)
	})
}

func (a *App) cosDelayPropagationSection(c *ui.Context, p *theme.Palette, d *cosDelayAttribution) {
	cosSectionCard(c, p, "异常传导链（真实环节分布）", nil, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
			for i, n := range d.Propagation.Nodes {
				n := n
				if i > 0 {
					ui.Text(c, "→").FontSize(textSm).TextColor(p.MutedForeground).Shrink(0)
				}
				ui.Column(c).MinWidth(118).Grow(1).Padding(7, 9).Radius(8).
					Border(1, p.Border.Alpha(0.7)).Background(p.Background).Gap(2).Children(func() {
					ui.Text(c, n.Label).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
					if n.Key == "delay" {
						ui.Text(c, fmt.Sprintf("%d 单", n.DelayedInStage)).FontSize(textSm).FontWeight(700).TextColor(cvIndAmber(p)).Shrink(0)
						ui.Text(c, fmt.Sprintf("占未闭环 %s", cosDelayPct(d.Summary.DelayedRatio))).FontSize(textXs).TextColor(p.MutedForeground)
					} else {
						ui.Text(c, fmt.Sprintf("未闭环 %d 单", n.Open)).FontSize(textSm).FontWeight(700).TextColor(p.Foreground).Shrink(0)
						ui.Text(c, fmt.Sprintf("其中延迟 %d 单", n.DelayedInStage)).FontSize(textXs).TextColor(p.MutedForeground)
					}
					if hits := cosDelayRuleSummary(n.RuleHits); hits != "" {
						ui.Text(c, "卡点："+hits).FontSize(textXs).TextColor(cvIndAmber(p)).Wrap()
					}
				})
			}
		})
		ui.Text(c, d.Propagation.Note).FontSize(textXs).TextColor(p.MutedForeground).Wrap().Margin(5, 0, 0, 0)
		if len(d.Propagation.Durations) > 0 {
			title := "实测环节耗时（近 7 天完成样本）"
			if d.Propagation.DurationWindowDays > 0 {
				title = fmt.Sprintf("实测环节耗时（近 %d 天完成样本，窗口起 %s；不是延误时长）", d.Propagation.DurationWindowDays, cosDelayOr(d.Propagation.DurationWindowStart, "—"))
			}
			ui.Text(c, title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Margin(7, 0, 2, 0)
			for _, du := range d.Propagation.Durations {
				line := fmt.Sprintf("%s：平均 %s · 中位 %s · 样本 %d 条", du.Label, cosDelayHours(du.AvgHours), cosDelayHours(du.MedianHours), du.Sample)
				if du.Sample == 0 {
					line = du.Label + "：样本不足（—），不计算"
				}
				cosDelayBullet(c, p, line)
			}
		}
	})
}

func (a *App) cosDelayMatrixSection(c *ui.Context, p *theme.Palette, d *cosDelayAttribution) {
	cosSectionCard(c, p, "异常影响矩阵：异常类型 × 影响环节（真实命中单量）", nil, func() {
		m := d.ImpactMatrix
		if len(m.Rows) > 0 && len(m.Columns) > 0 {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Padding(4, 5).Background(p.Muted.Alpha(0.4)).Radius(6).Children(func() {
				ui.Text(c, "异常类型").FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Grow(2.4).MinWidth(0)
				for _, col := range m.Columns {
					ui.Text(c, col).FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Grow(0.8).MinWidth(0).MaxLines(1)
				}
				ui.Text(c, "强度").FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Grow(0.5).MinWidth(0).MaxLines(1)
			})
			for i, row := range m.Rows {
				row := row
				if i > 0 {
					ui.Box(c).FillWidth().Height(1).Shrink(0).Background(p.Border.Alpha(0.55))
				}
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Padding(5, 5).Children(func() {
					ui.Column(c).Grow(2.4).MinWidth(0).Children(func() {
						ui.Text(c, row.Rule+" "+row.Title).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
						ui.Text(c, "责任："+cosDelayOr(row.Owner, "—")).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
						if row.GlobalCount > row.Count {
							ui.Text(c, fmt.Sprintf("全量 active 另有 %d 单（含终态，未计入未闭环）", row.GlobalCount-row.Count)).
								FontSize(textXs).TextColor(p.MutedForeground).Wrap()
						}
					})
					for _, col := range m.Columns {
						n := row.Cells[col]
						ink := cosDelayLevelInk(p, row.Level)
						if n <= 0 || row.Level == "" {
							ink = p.MutedForeground
						}
						ui.Column(c).Grow(0.8).MinWidth(0).Children(func() {
							if n <= 0 {
								ui.Text(c, "—").FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1)
							} else {
								txt := fmt.Sprintf("%d", n)
								ui.Text(c, txt).FontSize(textXs).FontWeight(600).TextColor(ink).MaxLines(1)
								ui.Column(c).FillWidth().Height(3).Radius(2).Background(ink.Alpha(0.25)).Margin(1, 0, 0, 0)
							}
						})
					}
					ui.Column(c).Grow(0.5).MinWidth(0).Children(func() {
						if row.Level == "" {
							ui.Text(c, "—").FontSize(textXs).TextColor(p.MutedForeground)
						} else {
							g2Badge(c, row.Level, inkForMatrixLevel(p, row.Level), inkForMatrixLevel(p, row.Level).Alpha(0.08), inkForMatrixLevel(p, row.Level).Alpha(0.35))
						}
					})
				})
			}
			ui.Text(c, m.IntensityRule).FontSize(textXs).TextColor(p.MutedForeground).Wrap().Margin(4, 0, 0, 0)
			ui.Text(c, m.Note).FontSize(textXs).TextColor(p.MutedForeground).Wrap().Margin(2, 0, 0, 0)
		}
		if len(m.OtherRules) > 0 {
			ui.Text(c, "其他异常（不直接构成延迟，单列不混入占比）").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Margin(7, 0, 2, 0)
			for _, r := range m.OtherRules {
				line := fmt.Sprintf("%s %s：%d 单", r.Rule, r.Title, r.HitCount)
				if strings.TrimSpace(r.Owner) != "" {
					line += " · " + r.Owner
				}
				if r.DataQualityOnly {
					line += " · 数据质量"
				}
				cosDelayBullet(c, p, line)
			}
		}
		if d.Summary.R10NotOverdue > 0 || d.Summary.R9NotOverdue > 0 || d.Summary.R11Open > 0 {
			ui.Text(c, fmt.Sprintf("未超计划日但命中履约异常（不计入延迟占比）：R10 部分发货未发齐 %d 单、R9 已拣货待发/少拣差异 %d 单；R11 签收/验收异常 %d 单（属异常，不限于是时间延迟）。",
				d.Summary.R10NotOverdue, d.Summary.R9NotOverdue, d.Summary.R11Open)).
				FontSize(textXs).TextColor(p.MutedForeground).Wrap().Margin(4, 0, 0, 0)
		}
	})
}

func inkForMatrixLevel(p *theme.Palette, level string) ui.Color {
	return cosDelayLevelInk(p, level)
}

func (a *App) cosDelayInventorySection(c *ui.Context, p *theme.Palette, d *cosDelayAttribution) {
	inv := d.Inventory
	title := "缺货 / 库存不足：不可判定（不参与归因占比）"
	cosSectionCard(c, p, title, nil, func() {
		if strings.TrimSpace(inv.Verdict) != "" {
			ui.Text(c, inv.Verdict).FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Wrap()
		}
		for _, e := range inv.Evidence {
			cosDelayBullet(c, p, e)
		}
		a.cosMetricStrip(c, p, []cosMetric{
			{Label: "库存余额行", Value: fmt.Sprintf("%d 行", inv.Total), Delta: fmt.Sprintf("负库存 %d 行（%s）", inv.Negative, cosDelayPct(inv.NegativeRate))},
			{Label: "阈值覆盖", Value: cosDelayPct(inv.ThresholdCoverage), Delta: fmt.Sprintf("已设阈值 %d 行", inv.ThresholdSet)},
			{Label: "达/低于阈值", Value: fmt.Sprintf("%d 行", inv.ThresholdBreach), Delta: "只是核对线索，不等于缺货结论"},
			{Label: "零库存行", Value: fmt.Sprintf("%d 行", inv.ZeroQuantity), Delta: "零库存≠缺货"},
		})
		ui.Text(c, "结论：缺货率不可算，缺货/库存不足不进入延迟归因占比；负库存/阈值命中只作核对线索。").
			FontSize(textXs).TextColor(p.MutedForeground).Wrap().Margin(3, 0, 0, 0)
	})
}

func (a *App) cosDelayChangesWorkflowSection(c *ui.Context, p *theme.Palette, d *cosDelayAttribution) {
	cosSectionCard(c, p, "叠加证据：订单变更与流程卡点（只陈述观测，不证明因果）", nil, func() {
		ch := d.Changes
		if ch.Baseline {
			days := strings.Join(ch.AvailableDays, "、")
			if days == "" {
				days = "无"
			}
			ui.Text(c, "订单快照暂无可比基线（可用快照日："+days+"）；不展示变化结论，也不编造变化。").
				FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		} else {
			sm := ch.Summary
			line := fmt.Sprintf("最近一对快照 %s→%s：共 %d 单变化（状态 %d · 新增 %d · 数量 %d · 金额 %d · 字段 %d · 消失 %d）；其中 %d 单属于本页延迟订单。",
				cosDelayOr(ch.DayFrom, "—"), cosDelayOr(ch.DayTo, "—"), ch.TotalChanged,
				sm["status"], sm["new"], sm["qty"], sm["money"], sm["field"], sm["removed"], ch.DelayedChanged)
			ui.Text(c, line).FontSize(textXs).TextColor(p.Foreground).Wrap()
			if len(ch.DelayedItems) > 0 {
				for _, it := range ch.DelayedItems {
					cosDelayBullet(c, p, fmt.Sprintf("%s · 变化：%s", cosDelayOr(it.OrderNo, it.ExternalID), strings.Join(it.Changes, "/")))
				}
			}
			if !ch.JoinedComplete {
				ui.Text(c, "最近一对快照变化订单超过单次读取上限，叠加统计可能不完整。").FontSize(textXs).TextColor(cvIndAmber(p)).Wrap()
			}
			ui.Text(c, "只作叠加证据：快照是每日观测，没有变更原因字段，不能证明这些变化导致了延迟。").
				FontSize(textXs).TextColor(p.MutedForeground).Wrap().Margin(2, 0, 0, 0)
		}
		wf := d.Workflow
		line := fmt.Sprintf("流程在办 %d 条，其中人工待处理 %d 条（同一订单可能对应多条流程实例）。", wf.TotalOpen, wf.ManualPending)
		if wf.TotalOpen > 0 {
			line += " 这是办理状态，不等于延迟原因。"
		}
		ui.Text(c, line).FontSize(textXs).TextColor(p.Foreground).Wrap().Margin(5, 0, 0, 0)
		if len(wf.ByRule) > 0 {
			parts := make([]string, 0, 8)
			for _, r := range wf.ByRule {
				if r.OpenInstances > 0 {
					parts = append(parts, fmt.Sprintf("%s %s 在办 %d（人工待处理 %d）", r.Rule, r.Title, r.OpenInstances, r.ManualPending))
				}
			}
			if len(parts) > 0 {
				ui.Text(c, "流程在办按规则："+strings.Join(parts, "；")).FontSize(textXs).TextColor(p.MutedForeground).Wrap().Margin(2, 0, 0, 0)
			}
		}
	})
}

func (a *App) cosDelayOrdersSection(c *ui.Context, p *theme.Palette, d *cosDelayAttribution) {
	title := fmt.Sprintf("可复核证据订单（%d / %d，按超期天数排序）", len(d.Orders), d.OrdersTotal)
	cosSectionCard(c, p, title, nil, func() {
		if len(d.Orders) == 0 {
			ui.Text(c, "当前没有可列出的延迟订单。").FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			return
		}
		for i, o := range d.Orders {
			o := o
			if i > 0 {
				ui.Box(c).FillWidth().Height(1).Shrink(0).Background(p.Border.Alpha(0.55)).Margin(0, 4, 4, 4)
			}
			ui.Column(c).FillWidth().Padding(7, 8).Radius(8).Border(1, p.Border.Alpha(0.7)).
				Background(p.Background).Gap(3).Margin(0, 0, 4, 0).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
					ui.Text(c, cosDelayOr(o.OrderNo, o.ExternalID)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0)
					if strings.TrimSpace(o.Customer) != "" {
						ui.Text(c, "客户："+o.Customer).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
					}
					g2Badge(c, "首要原因："+cosDelayOr(o.PrimaryCauseLabel, "待核实"), cvIndAmber(p), cvIndAmber(p).Alpha(0.08), cvIndAmber(p).Alpha(0.35))
					if o.OverdueDays > 0 {
						g2Badge(c, fmt.Sprintf("超期 %d 天", o.OverdueDays), p.Destructive, p.Destructive.Alpha(0.08), p.Destructive.Alpha(0.35))
					}
				})
				age := "—"
				if o.AgeDays != nil {
					age = fmt.Sprintf("%d 天", *o.AgeDays)
				}
				meta := fmt.Sprintf("阶段：%s · 仓模式：%s · 业务日：%s（已 %s） · 计划拣货：%s · 计划发货：%s",
					cosDelayOr(o.StageLabel, "—"), cosDelayOr(o.WarehouseModeLabel, "—"), cosDelayOr(o.BusinessDate, "—"), age,
					cosDelayOr(o.PlannedPickingDate, "未设"), cosDelayOr(o.PlannedShipDate, "未设"))
				ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
				if strings.TrimSpace(o.Goods) != "" {
					ui.Text(c, "商品："+o.Goods).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
				}
				for _, e := range o.Evidence {
					cosDelayBullet(c, p, e)
				}
				if strings.TrimSpace(o.Owner) != "" {
					ui.Text(c, "建议责任："+o.Owner).FontSize(textXs).TextColor(p.MutedForeground).Wrap().Margin(2, 0, 0, 0)
				}
			})
		}
		if d.OrdersTotal > len(d.Orders) {
			ui.Text(c, fmt.Sprintf("仅列前 %d 条，共 %d 条延迟订单；接口 limit 上限 50 条。", len(d.Orders), d.OrdersTotal)).
				FontSize(textXs).TextColor(p.MutedForeground).Wrap().Margin(2, 0, 0, 0)
		}
	})
}

func (a *App) cosDelayDefinitionSection(c *ui.Context, p *theme.Palette, d *cosDelayAttribution) {
	cosSectionCard(c, p, "口径与数据边界", nil, func() {
		if len(d.Definitions) > 0 {
			ui.Text(c, "口径定义").FontSize(textXs).FontWeight(600).TextColor(p.Foreground)
			for _, x := range d.Definitions {
				cosDelayBullet(c, p, x)
			}
		}
		if len(d.Caveats) > 0 {
			ui.Text(c, "数据边界").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(5, 0, 0, 0)
			for _, x := range d.Caveats {
				cosDelayBullet(c, p, x)
			}
		}
	})
}
