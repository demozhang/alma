package app

// COS 主栏功能区 P2 切片：运营 KPI（2026-12-27）。
// 设计：commitment-os docs/plans/2026-12-27-COS-Alma-功能区与整体UI设计.md §4。
//
// 数据源（真值见 worktree 根 PROBE-kpi.md，2026-12-27 实测钉死，别猜）：
//   GET /v1/tenants/{t}/app-plugins/shengbao-waylink/operations-kpi?days=30
//     → {generated_at, business_day, overall{state,headline}, summary{metric_total,measured,proxy,unavailable},
//        dimensions:[{id,name,metrics:[{key,label,value|null,display,unit,status(measured|proxy|unavailable),
//                  direction,target|null,target_status,caveat}]}],
//        rule_hits:[{rule,title,count,severity,owner,summary}], insights[], sync{data_fresh,last_sync_at}}
//   GET .../operations-kpi/history?granularity=daily|weekly&limit=12
//     → {snapshot_count, has_baseline, snapshots:[{period_key,state,headline}], latest, previous,
//        changes:[{label,current_display,previous_display,delta,improved}], alerts[], note}
//   只有一期时 has_baseline=false、previous=null、changes=[]——如实写「至少两期才连线」，不画趋势。
//   value=null ⇔ status=unavailable ⇔ display="—"：缺源数据，标「缺」，绝不补 0。
//   target=null 就没有建议目标，如实空着；target 全是首版建议值（target_status=suggested），不当考核线。
//   非盛包租户两个端点都 404（PLUGIN_NOT_FOUND）：空态提示换租户，不编数。
//
// 红线：只读聚合（snapshot POST 是写操作，本区不调）；状态用本文件包级单例，
// 不改 cosPanel 结构体；共享文件只动 cos_sections.go 的导航行 / 内容 switch / cosEnterSection case。

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ---- 客户端只读方法（挂在 *cosClient 上） ----

type cosKPIMetric struct {
	Key          string   `json:"key"`
	Label        string   `json:"label"`
	Value        *float64 `json:"value"` // null=缺源数据，不当 0
	Display      string   `json:"display"`
	Unit         string   `json:"unit"`
	Status       string   `json:"status"` // measured | proxy | unavailable
	Direction    string   `json:"direction"`
	Target       string   `json:"target"` // null=没建议目标
	TargetStatus string   `json:"target_status"`
	Caveat       string   `json:"caveat"`
}

type cosKPIDimension struct {
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	Metrics []cosKPIMetric `json:"metrics"`
}

type cosKPIRuleHit struct {
	Rule     string `json:"rule"`
	Title    string `json:"title"`
	Count    int    `json:"count"`
	Severity string `json:"severity"`
	Owner    string `json:"owner"`
	Summary  string `json:"summary"`
}

type cosKPI struct {
	GeneratedAt string `json:"generated_at"`
	BusinessDay string `json:"business_day"`
	Overall     struct {
		State    string `json:"state"`
		Headline string `json:"headline"`
	} `json:"overall"`
	Summary struct {
		MetricTotal  int    `json:"metric_total"`
		Measured     int    `json:"measured"`
		Proxy        int    `json:"proxy"`
		Unavailable  int    `json:"unavailable"`
		TargetsState string `json:"targets_status"`
	} `json:"summary"`
	Dimensions []cosKPIDimension `json:"dimensions"`
	RuleHits   []cosKPIRuleHit   `json:"rule_hits"`
	Sync       struct {
		DataFresh bool   `json:"data_fresh"`
		LastSync  string `json:"last_sync_at"`
	} `json:"sync"`
}

type cosKPIChange struct {
	Label           string   `json:"label"`
	Unit            string   `json:"unit"`
	Current         *float64 `json:"current"`
	Previous        *float64 `json:"previous"`
	Delta           *float64 `json:"delta"`
	CurrentDisplay  string   `json:"current_display"`
	PreviousDisplay string   `json:"previous_display"`
	Improved        *bool    `json:"improved"`
}

type cosKPIMetricSnap struct {
	Value *float64 `json:"value"`
}

type cosKPISnapshot struct {
	PeriodKey string                      `json:"period_key"`
	State     string                      `json:"state"`
	Headline  string                      `json:"headline"`
	Metrics   map[string]cosKPIMetricSnap `json:"metrics"` // 实测每期快照带 37 个指标 {value, display, …}
}

type cosKPIHistory struct {
	Granularity   string           `json:"granularity"`
	SnapshotCount int              `json:"snapshot_count"`
	HasBaseline   bool             `json:"has_baseline"`
	Snapshots     []cosKPISnapshot `json:"snapshots"`
	Changes       []cosKPIChange   `json:"changes"`
	Note          string           `json:"note"`
}

// kpi 拉当前值（盛包插件专属；别的租户 404，调用方如实空态）。
func (c *cosClient) kpi() (*cosKPI, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	resp, err := c.do("GET", "/v1/tenants/"+tenant+"/app-plugins/shengbao-waylink/operations-kpi?days=30", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		if resp.StatusCode == 404 {
			return nil, cosErrf(404, "当前租户没有运营 KPI 数据源（盛包插件专属）")
		}
		return nil, cosErrf(resp.StatusCode, "运营 KPI 拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosKPI
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// kpiHistory 拉 KPI 快照历史。granularity 只认 daily/weekly。
func (c *cosClient) kpiHistory(granularity string) (*cosKPIHistory, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	if granularity != "weekly" {
		granularity = "daily"
	}
	resp, err := c.do("GET", "/v1/tenants/"+tenant+"/app-plugins/shengbao-waylink/operations-kpi/history?granularity="+granularity+"&limit=12", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		if resp.StatusCode == 404 {
			return nil, cosErrf(404, "当前租户没有运营 KPI 数据源（盛包插件专属）")
		}
		return nil, cosErrf(resp.StatusCode, "KPI 历史拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosKPIHistory
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

type cosKpiSnapshotResp struct {
	OK          bool             `json:"ok"`
	Captured    []map[string]any `json:"captured"`
	Skipped     []map[string]any `json:"skipped"`
	BusinessDay string           `json:"business_day"`
}

// kpiSnapshot 立即记录本次日/周 KPI 观察快照（owner/ops；后端 require_card_writer 兜底）。
func (c *cosClient) kpiSnapshot() (*cosKpiSnapshotResp, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	var out cosKpiSnapshotResp
	if err := c.cosPluginPostJSONFor(tenant, "/app-plugins/shengbao-waylink/operations-kpi/snapshot?days=30&force=true", map[string]any{}, &out, 60*time.Second); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- 本区状态（包级单例；不进 cosPanel，避免共享文件冲突） ----

const (
	cosSecKPI        = "kpi"
	coskpiGranDaily  = "daily"
	coskpiGranWeekly = "weekly"
)

type coskpiState struct {
	tenant      string // 拉数据时用的租户；换账号/租户后不一致就作废重拉
	data        *cosKPI
	dataErr     string
	loading     bool
	gran        string // daily | weekly
	hist        *cosKPIHistory
	histErr     string
	histLoad    bool
	snapBusy    bool
	snapConfirm bool
	snapNote    string
	snapErr     string
}

var coskpiSt *coskpiState

// coskpiGet 懒建单例（只在主线程路径调用：视图与 cosEnterSection）。
func coskpiGet() *coskpiState {
	if coskpiSt == nil {
		coskpiSt = &coskpiState{gran: coskpiGranDaily}
	}
	return coskpiSt
}

// coskpiEnsure 进入本区/内容首帧时：租户变了就作废重拉，否则有数就复用。
// stale 判定放这里而不是改 cosClearSections，共享文件保持最小。
func (a *App) coskpiEnsure(s *cosPanel) {
	st := coskpiGet()
	tenant, _ := s.client.tenantInfo()
	if st.tenant != tenant {
		st.data, st.dataErr, st.hist, st.histErr = nil, "", nil, ""
		st.tenant = tenant
	}
	if st.data == nil && st.dataErr == "" && !st.loading {
		a.coskpiLoad(s, st.gran)
	}
}

// coskpiLoad 拉当前值 + 历史（历史失败不挡当前值展示）。
func (a *App) coskpiLoad(s *cosPanel, gran string) {
	st := coskpiGet()
	a.cosMutateState(s, func() { st.loading, st.histLoad = true, true })
	go func() {
		// 阶段三：网络错/5xx 退避重试 2 次；401 自愈回登录页。
		k, err1 := cosFetchRetry2(func() (*cosKPI, error) { return s.client.kpi() })
		if err1 != nil && a.cosAuthGone(s, err1) {
			return
		}
		h, err2 := cosFetchRetry2(func() (*cosKPIHistory, error) { return s.client.kpiHistory(gran) })
		a.cosMutateState(s, func() {
			st.loading, st.histLoad = false, false
			if err1 != nil {
				st.data, st.dataErr = nil, err1.Error()
			} else {
				st.data, st.dataErr = k, ""
			}
			if err2 != nil {
				st.hist, st.histErr = nil, err2.Error()
			} else {
				st.hist, st.histErr = h, ""
			}
		})
	}()
}

// coskpiSnapshot 记录本次 KPI 快照（写操作；owner/ops）。成功后重新拉当前值+历史。
func (a *App) coskpiSnapshot(s *cosPanel) {
	st := coskpiGet()
	if st.snapBusy {
		return
	}
	st.snapBusy, st.snapConfirm, st.snapErr, st.snapNote = true, false, "", ""
	go func() {
		resp, err := s.client.kpiSnapshot()
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.snapBusy = false })
			return
		}
		a.cosMutateState(s, func() {
			st.snapBusy = false
			if err != nil {
				st.snapErr = "记录 KPI 快照失败：" + err.Error()
				return
			}
			if resp != nil {
				st.snapNote = fmt.Sprintf("已记录 KPI 快照（业务日 %s）：记录 %d 项 · 跳过 %d 项", resp.BusinessDay, len(resp.Captured), len(resp.Skipped))
			} else {
				st.snapNote = "已记录 KPI 快照"
			}
		})
		a.coskpiLoad(s, st.gran)
	}()
}

// coskpiSwitchGran 日/周切换：粒度变了且没有该粒度数据就重拉历史。
func (a *App) coskpiSwitchGran(s *cosPanel, gran string) {
	st := coskpiGet()
	if gran != coskpiGranDaily && gran != coskpiGranWeekly {
		return
	}
	if st.gran == gran && (st.hist != nil || st.histErr != "") {
		return
	}
	st.gran = gran
	a.cosMutateState(s, func() { st.histLoad = true })
	go func() {
		h, err := s.client.kpiHistory(gran)
		a.cosMutateState(s, func() {
			st.histLoad = false
			if err != nil {
				st.hist, st.histErr = nil, err.Error()
			} else {
				st.hist, st.histErr = h, ""
			}
		})
	}()
}

// ---- 视图 ----

// coskpiContent 运营 KPI 分区：结论 + 维度指标 + 规则命中排行 + 趋势。
func (a *App) coskpiContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.coskpiEnsure(s)
	st := coskpiGet()
	if st.loading && st.data == nil {
		cosLoadingLine(c, p)
		return
	}
	if st.dataErr != "" {
		// 数据源不可用已被导航裁剪拦截（cos_avail.go）；可用租户的真实错误如实显示。
		ui.Column(c).Children(func() { cosErrLine(c, p, st.dataErr) })
		return
	}
	if st.data == nil {
		cosLoadingLine(c, p)
		return
	}
	k := st.data
	// 分区头人话一句（运营 IA）。
	ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 0, 12).AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, "运营 KPI 总览：总体状态、指标口径数与规则命中（周/月复盘看）").
			FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
		if cosRoleCanManageConsole(s) {
			if st.snapBusy {
				ui.Text(c, "记录中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			} else if st.snapConfirm {
				ui.Text(c, "确认记录本次 KPI 快照？写审计，不改业务数据。").FontSize(textXs).TextColor(cvIndAmber(p)).Shrink(0)
				ui.Button(c, "取消").Key(s.key("kpi-snap-cancel")).Shrink(0).OnClick(func() { st.snapConfirm = false })
				ui.Button(c, "确认记录").Key(s.key("kpi-snap-ok")).Shrink(0).OnClick(func() { a.coskpiSnapshot(s) })
			} else {
				ui.Button(c, "记录 KPI 快照").Key(s.key("kpi-snap")).Shrink(0).OnClick(func() { st.snapConfirm = true; st.snapErr, st.snapNote = "", "" })
			}
		}
	})
	if st.snapErr != "" {
		ui.Text(c, st.snapErr).FontSize(textXs).TextColor(p.Destructive).Margin(0, 12, 0, 0).Wrap()
	}
	if st.snapNote != "" && st.snapErr == "" {
		ui.Text(c, st.snapNote).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(0, 12, 0, 0).Wrap()
	}
	// 顶部指标带（单 Y，Quorum 移植）：总体 / 可算指标 / 规则命中。趋势不画（无逐期序列在手，不编）。
	{
		hitsTotal, topRule, topCount := 0, "", 0
		for _, h := range k.RuleHits {
			hitsTotal += h.Count
			if h.Count > topCount {
				topCount, topRule = h.Count, h.Rule+" "+h.Title
			}
		}
		delta := ""
		if topRule != "" {
			delta = "最多：" + topRule
		}
		a.cosMetricStrip(c, p, []cosMetric{
			{Label: "总体", Value: coskpiStateLabel(k.Overall.State), Delta: k.Overall.Headline},
			{Label: "可算指标", Value: fmt.Sprintf("%d/%d", k.Summary.Measured, k.Summary.MetricTotal),
				Delta: fmt.Sprintf("代理 %d · 缺 %d", k.Summary.Proxy, k.Summary.Unavailable)},
			{Label: "规则命中", Value: fmt.Sprintf("%d 单", hitsTotal), Delta: delta},
		})
	}
	// 「问 Agent」头部行已删（单 X）：入口唯一=底部常驻对话框；hero 卡有「问助手」。
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).Padding(12).Children(func() {
			// 去重复摘要（2026-12-29 截图）：指标带已给 总体/可算指标/规则命中 + 副注，
			// 不再重复一张 hero 卡；只补一句目标口径说明（不能删的话术）。
			ui.Text(c, "目标均为建议值，非考核线；缺 = 数据源未就绪，不补 0。").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 4, 0, 0).MaxLines(1)
			// 维度指标（迷你趋势数据源：daily 快照 ≥2 期才给；1 期/周 → 无）
			kpiTrends := cosKPITrends(st.hist)
			for _, dim := range k.Dimensions {
				a.coskpiDimCard(c, dim, p, kpiTrends)
			}
			// 规则命中排行（按命中数降序）
			a.coskpiRuleCard(c, k.RuleHits, p)
			// 趋势（日/周）
			a.coskpiTrendCard(c, s, st, p)
			// 数据新鲜度
			// 数据新鲜度（时间本地化：此前 generated_at 原样上屏 UTC 串，整治片数据账修）
			ui.Text(c, fmt.Sprintf("业务日 %s · 数据更新于 %s · 新鲜度 %s",
				k.BusinessDay, cosalertsTime(k.GeneratedAt), freshLabel(k.Sync.DataFresh))).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 8)
		})
	})
}

func coskpiStateLabel(state string) string {
	switch state {
	case "ok", "healthy", "good":
		return "正常"
	case "needs_action":
		return "需改善"
	case "bottleneck":
		return "卡点"
	default:
		return state
	}
}

// coskpiDimCard 一个维度的指标列表：标签 + 当前值（缺的标「缺」不补 0）+ 建议目标。
// ---- KPI 图表化纯函数（2026-12-28 派单①）----

// cosKPIParseTarget 解析 target 串：「≥80%」「≤20%」「0 单」「0 项」「0%」→ 数字 + 方向；
// 「新鲜」这类非数字目标 → ok=false（不画条，如实不编）。
func cosKPIParseTarget(target string) (num float64, symDir string, ok bool) {
	t := strings.TrimSpace(target)
	if t == "" {
		return 0, "", false
	}
	for _, p := range []struct{ s, d string }{{"≥", "higher"}, {">=", "higher"}, {"≤", "lower"}, {"<=", "lower"}, {">", "higher"}, {"<", "lower"}} {
		if strings.HasPrefix(t, p.s) {
			symDir = p.d
			t = strings.TrimSpace(strings.TrimPrefix(t, p.s))
			break
		}
	}
	// 取开头数字（可带小数）
	i := 0
	for i < len(t) && (t[i] >= '0' && t[i] <= '9' || t[i] == '.') {
		i++
	}
	if i == 0 {
		return 0, "", false
	}
	v, err := strconv.ParseFloat(t[:i], 64)
	if err != nil {
		return 0, "", false
	}
	return v, symDir, true
}

// cosKPIAttain 指标目标达成：value vs target（方向取 metric.direction，缺省用目标符号）。
// 返回 ratio(0..100)/met/ok。规则：达标=100%；未达=接近度（higher: v/t；lower: t/v，
// t=0 → 0，v=0 → 100）；无 target / 目标不可解析 / 值为 null → ok=false（不画条不编）。
func cosKPIAttain(value *float64, direction, target string) (ratio float32, met bool, ok bool) {
	if value == nil {
		return 0, false, false
	}
	tv, symDir, pok := cosKPIParseTarget(target)
	if !pok {
		return 0, false, false
	}
	dir := direction
	if dir != "higher" && dir != "lower" {
		dir = symDir
	}
	v := *value
	switch dir {
	case "higher":
		met = v >= tv
		if met {
			return 100, true, true
		}
		if tv > 0 {
			ratio = float32(v / tv * 100)
		}
	case "lower":
		met = v <= tv
		if met {
			return 100, true, true
		}
		if tv > 0 && v > 0 {
			ratio = float32(tv / v * 100)
		}
	default:
		// 无方向（direction=none 且目标无 ≥/≤ 符号）：只按「达到目标数」判 met（如 0 单）。
		met = v == tv
		if met {
			return 100, true, true
		}
		return 0, false, true
	}
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 100 {
		ratio = 100
	}
	return ratio, false, true
}

// cosKPIDimConclusion 维度卡结论：「履约结果 · 1/6 达标」（只算有目标且可算的指标；
// 0 个可算 → 空串，调用方只显维度名，不编）。纯函数，测试靶。
func cosKPIDimConclusion(dim cosKPIDimension) string {
	met, total := 0, 0
	for _, m := range dim.Metrics {
		_, okM, ok := cosKPIAttain(m.Value, m.Direction, m.Target)
		if !ok {
			continue
		}
		total++
		if okM {
			met++
		}
	}
	if total == 0 {
		return ""
	}
	return fmt.Sprintf("%s · %d/%d 达标", dim.Name, met, total)
}

// cosKPITrends 从 daily 快照序列抽各指标迷你趋势（≥2 个有效值才给；1 期/非 daily/
// 周不给，不编）。快照按 period_key 升序。纯函数，测试靶。
func cosKPITrends(h *cosKPIHistory) map[string][]float64 {
	if h == nil || h.Granularity != coskpiGranDaily || len(h.Snapshots) < 2 {
		return nil
	}
	snaps := append([]cosKPISnapshot(nil), h.Snapshots...)
	sort.SliceStable(snaps, func(i, j int) bool { return snaps[i].PeriodKey < snaps[j].PeriodKey })
	out := map[string][]float64{}
	for k := range snaps[0].Metrics {
		var vals []float64
		for _, sn := range snaps {
			if m, ok := sn.Metrics[k]; ok && m.Value != nil {
				vals = append(vals, *m.Value)
			}
		}
		if len(vals) >= 2 {
			out[k] = vals
		}
	}
	return out
}

// cosKpiSpark 迷你趋势条（与指标带同款：3px 宽小柱，按最大值归一，高 12）；
// 内联在网格单元值行里，自带上下留白交给所在 Row 对齐。
func cosKpiSpark(c *ui.Context, p *theme.Palette, vals []float64) {
	if len(vals) < 2 {
		return
	}
	maxv := 0.0
	for _, v := range vals {
		if v > maxv {
			maxv = v
		}
	}
	if maxv <= 0 {
		return
	}
	row := ui.Row(c).Shrink(0).Height(12).AlignItems(ui.End).Gap(1)
	row.Children(func() {
		for _, v := range vals {
			h := float32(v / maxv * 12)
			if h < 1 {
				h = 1
			}
			ui.Box(c).Width(3).Height(h).Radius(1).Background(p.MutedForeground.Alpha(0.45))
		}
	})
}

func (a *App) coskpiDimCard(c *ui.Context, dim cosKPIDimension, p *theme.Palette, trends map[string][]float64) {
	// 维度卡顶部一句结论（如「履约结果 · 1/6 达标」；无目标指标则只显维度名）。
	hdr := dim.Name
	if cc := cosKPIDimConclusion(dim); cc != "" {
		hdr = cc
	}
	cosSectionCard(c, p, hdr, nil, func() {
		// 两列网格（2026-12-29 截图）：指标两两一行，奇数张补占位保对齐。
		for i := 0; i < len(dim.Metrics); i += 2 {
			ui.Row(c).FillWidth().Gap(8).Children(func() {
				a.coskpiMetricCell(c, dim.Metrics[i], p, trends[dim.Metrics[i].Key])
				if i+1 < len(dim.Metrics) {
					a.coskpiMetricCell(c, dim.Metrics[i+1], p, trends[dim.Metrics[i+1].Key])
				} else {
					ui.Box(c).Grow(1).Basis(0).MinWidth(0) // 奇数张补占位
				}
			})
		}
	})
}

// coskpiMetricCell 两列网格里的一个指标单元：标签 / 值+达标徽标 / 目标达成条 / 目标注。
// 值：unavailable 标「缺」；proxy 加「代理」标；徽标只三态：达标/未达标/无目标（缺）。
func (a *App) coskpiMetricCell(c *ui.Context, m cosKPIMetric, p *theme.Palette, trend []float64) {
	fg := p.MutedForeground
	val := m.Display
	pill := "无目标"
	if m.Status == "unavailable" {
		val, pill = "缺", "缺"
	} else if m.Status == "proxy" {
		val = m.Display + "（代理）"
	}
	ratio, met, ok := cosKPIAttain(m.Value, m.Direction, m.Target)
	if m.Status != "unavailable" && ok {
		if met {
			pill = "达标"
		} else {
			pill = "未达标"
		}
	}
	cell := ui.Column(c).Grow(1).Basis(0).MinWidth(0).Padding(8, 10).Radius(radiusSm).
		Border(1, p.Border.Alpha(0.6))
	if cosWBEmbeddedModule {
		cell.Radius(0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.35)).Padding(5, 6, 7, 2)
	}
	cell.Children(func() {
		ui.Text(c, m.Label).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
		ui.Row(c).FillWidth().Margin(3, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, val).FontSize(textSm).FontWeight(600).TextColor(fg).Shrink(0).MaxLines(1)
			cosKpiSpark(c, p, trend)
			cosStatusPill(c, p, pill)
		})
		// 目标达成条（值 vs 目标）：达标绿 / 未达琥珀；无目标/缺/不可解析 → 不画条（徽标已表态）。
		if m.Status != "unavailable" && ok {
			ink := cvIndAmber(p)
			if met {
				ink = cosIndGreen(p)
			}
			ui.Column(c).FillWidth().Margin(4, 0, 0, 0).Children(func() {
				cosProgressBar(c, p, ratio, ink)
			})
		}
		if m.Target != "" {
			ui.Text(c, "目标 "+m.Target).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(3, 0, 0, 0).MaxLines(1).Ellipsis("…")
		} else {
			// 无目标：不画条，如实标「无目标」不编目标。
			ui.Text(c, "无目标").FontSize(textXs).TextColor(p.MutedForeground.Alpha(0.8)).
				Margin(3, 0, 0, 0).MaxLines(1)
		}
	})
}

// coskpiRuleCard 规则命中排行：文本条形（数量正比），mygo 没有图表库。
func (a *App) coskpiRuleCard(c *ui.Context, hits []cosKPIRuleHit, p *theme.Palette) {
	if len(hits) == 0 {
		return
	}
	sorted := make([]cosKPIRuleHit, len(hits))
	copy(sorted, hits)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Count > sorted[j].Count })
	max := 1
	for _, h := range sorted {
		if h.Count > max {
			max = h.Count
		}
	}
	a.cosBriefCard(c, p, func() {
		ui.Text(c, "规则命中排行").FontSize(textSm).TextColor(p.Foreground)
		for _, h := range sorted {
			sev := h.Severity
			switch sev {
			case "error":
				sev = "错误"
			case "warn":
				sev = "警告"
			case "info":
				sev = "提示"
			}
			ui.Row(c).FillWidth().Margin(5, 0, 0, 0).Children(func() {
				ui.Text(c, fmt.Sprintf("%s %s", h.Rule, h.Title)).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
				ui.Text(c, fmt.Sprintf("%s 单 · %d", sev, h.Count)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			})
			// 原生进度条：轨道（淡灰全宽）+ 按严重度语义色的填充条，圆角。
			// 创始人 2026-12-27：「又丑又怪」——旧版实心黑主色条无轨道，重做。
			pct := float32(4)
			if max > 0 {
				pct = float32(h.Count) * 100 / float32(max)
				if pct < 4 {
					pct = 4
				}
			}
			barInk := p.MutedForeground
			switch h.Severity {
			case "error":
				barInk = p.Destructive
			case "warn", "warning":
				barInk = cvIndAmber(p)
			}
			ui.Column(c).FillWidth().Margin(3, 0, 0, 0).Children(func() {
				cosProgressBar(c, p, pct, barInk)
			})
			if h.Owner != "" {
				ui.Text(c, "责任："+h.Owner).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1)
			}
		}
	})
}

// coskpiTrendCard 日/周趋势：至少两期才列变化，单期如实写「至少两期才连线」。
func (a *App) coskpiTrendCard(c *ui.Context, s *cosPanel, st *coskpiState, p *theme.Palette) {
	if st.histErr != "" {
		a.cosBriefCard(c, p, func() {
			ui.Text(c, "趋势").FontSize(textSm).TextColor(p.Foreground)
			ui.Text(c, st.histErr).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
		})
		return
	}
	if st.histLoad && st.hist == nil {
		return
	}
	if st.hist == nil {
		return
	}
	h := st.hist
	granLabel := "日"
	if h.Granularity == coskpiGranWeekly {
		granLabel = "周"
	}
	a.cosBriefCard(c, p, func() {
		// 粒度切换 + 期数
		ui.Row(c).FillWidth().Children(func() {
			ui.Text(c, granLabel+"趋势（"+itoa(h.SnapshotCount)+" 期）").FontSize(textSm).TextColor(p.Foreground).Grow(1)
			a.coskpiGranBtn(c, s, st, coskpiGranDaily, "日", p)
			a.coskpiGranBtn(c, s, st, coskpiGranWeekly, "周", p)
		})
		// 每期一行：period_key + state
		for _, sn := range h.Snapshots {
			ui.Text(c, fmt.Sprintf("%s · %s", sn.PeriodKey, coskpiStateLabel(sn.State))).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).MaxLines(1)
		}
		if !h.HasBaseline || len(h.Changes) == 0 {
			ui.Text(c, "至少两期才连线：当前不足两期快照，不给趋势。").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0).Wrap()
			return
		}
		// 两期变化（运营 IA：默认前 5 条有变化的 delta≠0；展开看全部）
		var chg []cosKPIChange
		for _, ch := range h.Changes {
			if ch.Delta != nil && *ch.Delta != 0 {
				chg = append(chg, ch)
			}
		}
		ui.Text(c, "较上期变化：").FontSize(textXs).TextColor(p.Foreground).Margin(6, 0, 0, 0)
		key := "kpi-changes-full"
		show := chg
		if !cosapprUI().expanded[key] && len(show) > 5 {
			show = show[:5]
		}
		if len(chg) > 5 {
			defer func() {
				label := fmt.Sprintf("展开全部 %d 条 ▸", len(chg))
				if cosapprUI().expanded[key] {
					label = "收起 ▾"
				}
				tb := ui.ButtonBase(c.Key("kpi-changes-toggle")).Shrink(0).Margin(2, 0, 0, 0)
				tb.Children(func() { ui.Text(c, label).FontSize(textXs).TextColor(p.MutedForeground) })
				if tb.Clicked() {
					ast := cosapprUI()
					if ast.expanded[key] {
						delete(ast.expanded, key)
					} else {
						ast.expanded[key] = true
					}
				}
			}()
		}
		n := 0
		for _, ch := range show {
			n++
			arrow := "→"
			if *ch.Delta > 0 {
				arrow = "↑"
			} else {
				arrow = "↓"
			}
			improved := ""
			if ch.Improved != nil {
				if *ch.Improved {
					improved = "（改善）"
				} else {
					improved = "（变差）"
				}
			}
			ui.Text(c, fmt.Sprintf("%s：%s %s %s%s",
				ch.Label, ch.PreviousDisplay, arrow, ch.CurrentDisplay, improved)).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).MaxLines(1)
		}
		if n == 0 {
			ui.Text(c, "两期之间没有指标变化。").FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0)
		}
	})
}

// coskpiGranBtn 日/周粒度切换按钮。有状态控件的 Key 必须构造前经 Context.Key 设。
func (a *App) coskpiGranBtn(c *ui.Context, s *cosPanel, st *coskpiState, gran, label string, p *theme.Palette) {
	active := st.gran == gran
	b := ui.ButtonBase(c.Key("coskpi-gran-"+gran)).Shrink(0).Height(22).Radius(5).Padding(0, 8).
		AlignItems(ui.Center).Label(label).Margin(4, 0, 0, 0)
	if active {
		b.Background(rowHover(p))
	} else if b.Hovered() {
		b.Background(rowHover(p))
	}
	b.Children(func() {
		fg := p.MutedForeground
		if active {
			fg = p.Foreground
		}
		ui.Text(c, label).FontSize(textXs).TextColor(fg).MaxLines(1)
	})
	if b.Clicked() && !active {
		a.coskpiSwitchGran(s, gran)
	}
}
