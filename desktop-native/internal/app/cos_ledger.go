package app

// COS 主栏功能区 P3 · 决策账分区（2026-12-27，方案真源：
// Pi scratch 01a2b3d0-9c53…/P3-architect-plan.md 方案 B；字段实测钉死，全文见
// worktree 根 PROBE-ledger.md）。
//
// 视图：六类资产 KPI 行 → 决策闭环卡（total·回读率·反馈率·闭合率 + 回写 coverage）
// → 六要素覆盖行（present/total，<50% 红边）→ cases 列表（displayed 截断、
// missing[] 原样）→ gaps 一行一条。
//
// 真值（2026-12-27 实测，别猜）：
//
//	GET /v1/tenants/{t}/proprietary-intelligence/overview?days=30&limit=20
//	  days 默认 30（1-365）、limit 默认 20（1-100，只裁 cases[]）
//	  → 8 键：schema_version(="proprietary-intelligence.v2"), tenant_id, generated_at,
//	    window_days, definition(静态战略文本，**不渲染**), inventory[], decision_cases{}, gaps[]
//	  inventory **六类**（v2 新增 business，不是五类）：
//	    {key,label,moat,rank,summary,examples,assets:[{key,label,count,source,windowed}]}
//	    windowed=true 的计数受 days 窗口限制；count=0 ≠ 缺字段，如实显示 0。
//	  decision_cases：{window_days,total,by_source{},by_action[],excluded{},
//	    element_coverage{六项},closure{},outcome_writeback{},displayed,cases[],coverage_note}
//	    closure{with_outcome,with_feedback,with_both,outcome_rate,feedback_rate,closed_rate}
//	    element_coverage 每项{label,present,total,rate}；
//	    outcome_writeback{decisions_with_any,with_cost_cents,with_duration_seconds,
//	      with_quality,coverage{any,cost,duration,quality},note}
//	    cases[]:{case_id,decision_id,source,title,action,agent_id,decided_by,at,
//	      outcome_status,elements{六项:{present,evidence}},missing[],completeness,
//	      outcome_data{cost_cents:null,…,has_any,missing[],note,derived{}},links{}}
//	  gaps[]：字符串数组（盛包实测 6 条）。
//
// **rate 全是可空的小数**（不是百分数、也不是 0）：total=0 时 outcome_rate/
// feedback_rate/closed_rate、element_coverage[].rate、coverage.* 全回 null
// （演示租户实测）；有值时是 0-1 小数（实测 0.1538 = 15.4%）。
// 客户端一律 *float64 + 展示时 ×100，null 显示「无数据」，**不编 0%**。
//
// 平台级端点（不是 app-plugins）：非盛包租户实测 200 + 全零（inventory 六类都在、
// decision_cases.total=0、cases[]=[]），**不是** 404 PLUGIN_NOT_FOUND
// → 空态口径 = 「本租户还没有决策数据」，没有「换租户」引导分支。
//
// outcome_data 的 cost_cents/duration_seconds/quality 为 null ＝ 未回写，不编造
// （服务端 note 明示）；分母仅计有效决策（不含 pending/expired）。
//
// 状态纪律（照 P2 cosalerts）：本分区状态是本文件包级单例 cosledgerSt，
// 不动 cosPanel 结构体；换租户靠单例记的 tenant 与当前租户比对判脏。

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecLedger = "ledger"

// 空态文案与默认窗口（与后端默认一致：days=30、limit=20）。
const (
	cosLedgerEmptyText = "本租户还没有决策数据 ✓（近窗口内没有可审计的有效决策：已决定审批与非例行派车运行均为 0）"
	cosLedgerDays      = 30
	cosLedgerLimit     = 20
	// cosLedgerLowRate 是六要素覆盖的「偏低」线（方案 B：<50% 标红边）。
	cosLedgerLowRate = 0.5
)

// cosLedgerElements 是六要素的固定展示顺序（响应是 map，key 顺序不稳）。
var cosLedgerElements = []string{"context", "rationale", "process", "outcome", "feedback", "alternatives"}

// ---- 数据模型（只声明视图用到的字段；definition 是静态战略长文本，按方案不渲染）----

type cosLedgerAsset struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Count    int    `json:"count"`
	Source   string `json:"source"`
	Windowed bool   `json:"windowed"`
}

type cosLedgerInventoryRow struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Moat    string `json:"moat"`
	Rank    int    `json:"rank"`
	Summary string `json:"summary"`
	// Examples 真值是单个字符串（"客户 / 订单 / …"，2026-12-27 盛包真机
	// 实测；夹具里曾按数组写导致整页解析炸）。UI 不渲染它，用 RawMessage
	// 容忍字符串/数组两种形状。
	Examples json.RawMessage  `json:"examples"`
	Assets   []cosLedgerAsset `json:"assets"`
}

// cosLedgerElement 是六要素之一（或聚合覆盖率里的一项）；Rate 为 null = 没分母。
type cosLedgerElement struct {
	Label   string   `json:"label"`
	Present int      `json:"present"`
	Total   int      `json:"total"`
	Rate    *float64 `json:"rate"`
}

type cosLedgerActionRow struct {
	Action        string   `json:"action"`
	Total         int      `json:"total"`
	WithOutcome   int      `json:"with_outcome"`
	WithFeedback  int      `json:"with_feedback"`
	WithBoth      int      `json:"with_both"`
	WithWriteback int      `json:"with_writeback"`
	OutcomeRate   *float64 `json:"outcome_rate"`
	FeedbackRate  *float64 `json:"feedback_rate"`
	ClosedRate    *float64 `json:"closed_rate"`
}

type cosLedgerClosure struct {
	WithOutcome  int      `json:"with_outcome"`
	WithFeedback int      `json:"with_feedback"`
	WithBoth     int      `json:"with_both"`
	OutcomeRate  *float64 `json:"outcome_rate"`
	FeedbackRate *float64 `json:"feedback_rate"`
	ClosedRate   *float64 `json:"closed_rate"`
}

type cosLedgerCoverage struct {
	Any      *float64 `json:"any"`
	Cost     *float64 `json:"cost"`
	Duration *float64 `json:"duration"`
	Quality  *float64 `json:"quality"`
}

type cosLedgerWriteback struct {
	DecisionsWithAny int               `json:"decisions_with_any"`
	WithCostCents    int               `json:"with_cost_cents"`
	WithDurationSecs int               `json:"with_duration_seconds"`
	WithQuality      int               `json:"with_quality"`
	Coverage         cosLedgerCoverage `json:"coverage"`
	Note             string            `json:"note"`
}

// cosLedgerEvidence 是一条决策某个要素的留痕证据（elements 的值）。
type cosLedgerEvidence struct {
	Present  bool   `json:"present"`
	Evidence string `json:"evidence"`
}

// cosLedgerOutcomeData 是结果回写（cost/duration/quality 为 null = 未回写，不编造）。
type cosLedgerOutcomeData struct {
	CostCents    *int64 `json:"cost_cents"`
	DurationSecs *int64 `json:"duration_seconds"`
	// Quality 真值是对象 {passed, detail}（2026-12-27 无人车真机实测炸过 string）；
	// 夹具里是 null。UI 不直接渲染它，RawMessage 容忍任意形状，不炸解析。
	Quality        json.RawMessage `json:"quality"`
	Note           string          `json:"note"`
	HasAny         bool            `json:"has_any"`
	Missing        []string        `json:"missing"`
	WritebackCount int             `json:"writeback_count"`
}

type cosLedgerCase struct {
	CaseID       string                       `json:"case_id"`
	DecisionID   string                       `json:"decision_id"`
	Source       string                       `json:"source"`
	Title        string                       `json:"title"`
	Action       string                       `json:"action"`
	AgentID      string                       `json:"agent_id"`
	DecidedBy    string                       `json:"decided_by"`
	At           string                       `json:"at"`
	OutcomeStat  string                       `json:"outcome_status"`
	Elements     map[string]cosLedgerEvidence `json:"elements"`
	Missing      []string                     `json:"missing"`
	Completeness float64                      `json:"completeness"`
	OutcomeData  cosLedgerOutcomeData         `json:"outcome_data"`
}

type cosLedgerDecisionCases struct {
	WindowDays int                  `json:"window_days"`
	Total      int                  `json:"total"`
	BySource   map[string]int       `json:"by_source"`
	ByAction   []cosLedgerActionRow `json:"by_action"`
	Excluded   struct {
		AutoDispatchRoutineRuns int `json:"auto_dispatch_routine_runs"`
		ExpiredApprovals        int `json:"expired_approvals"`
	} `json:"excluded"`
	ElementCoverage  map[string]cosLedgerElement `json:"element_coverage"`
	Closure          cosLedgerClosure            `json:"closure"`
	OutcomeWriteback cosLedgerWriteback          `json:"outcome_writeback"`
	Displayed        int                         `json:"displayed"`
	Cases            []cosLedgerCase             `json:"cases"`
	CoverageNote     string                      `json:"coverage_note"`
}

type cosPropIntelOverview struct {
	SchemaVersion string                  `json:"schema_version"`
	TenantID      string                  `json:"tenant_id"`
	GeneratedAt   string                  `json:"generated_at"`
	WindowDays    int                     `json:"window_days"`
	Inventory     []cosLedgerInventoryRow `json:"inventory"`
	DecisionCases cosLedgerDecisionCases  `json:"decision_cases"`
	Gaps          []string                `json:"gaps"`
}

// ---- 客户端只读方法（挂 *cosClient，同 P1/P2 模式）----

// cosPropIntelError 把 4xx/5xx 的响应体（可能是 RFC7807 的 code/detail，也可能
// 只是一段文本）拼进 error：如实带 HTTP 码，body 只截一段，不编原因。
func cosPropIntelError(action string, status int, body []byte) error {
	var e struct {
		Code   string `json:"code"`
		Detail string `json:"detail"`
	}
	_ = json.Unmarshal(body, &e)
	what := strings.TrimSpace(e.Detail)
	if what == "" {
		what = strings.TrimSpace(string(body))
	}
	if len([]rune(what)) > 200 { // 按 rune 截，别把中文截成乱码
		what = string([]rune(what)[:200]) + "…"
	}
	if what == "" {
		return cosErrf(status, "%s失败（HTTP %d）", action, status)
	}
	if e.Code != "" {
		return cosErrf(status, "%s失败（HTTP %d %s）：%s", action, status, e.Code, what)
	}
	return cosErrf(status, "%s失败（HTTP %d）：%s", action, status, what)
}

// cosPropIntelOverview 拉专有智能账总览（days 1-365、limit 1-100，越界按后端默认夹回）。
func (c *cosClient) cosPropIntelOverview(days, limit int) (*cosPropIntelOverview, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	if days < 1 || days > 365 {
		days = cosLedgerDays
	}
	if limit < 1 || limit > 100 {
		limit = cosLedgerLimit
	}
	path := fmt.Sprintf("/v1/tenants/%s/proprietary-intelligence/overview?days=%d&limit=%d", tenant, days, limit)
	resp, err := c.do("GET", path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode >= 400 {
		return nil, cosPropIntelError("决策账拉取", resp.StatusCode, b)
	}
	var out cosPropIntelOverview
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- 纯函数（视图口径 + 测试钉死）----

// cosledgerPct 把可空比率格式化：null（没分母）不编 0%，有值是 0-1 小数 → 百分数。
func cosledgerPct(v *float64) string {
	if v == nil {
		return "无数据"
	}
	return fmt.Sprintf("%.1f%%", *v*100)
}

// cosledgerAssetTotal 是一类资产的非零计数汇总（全零行返回 0，灰显不隐藏）。
func cosledgerAssetTotal(row cosLedgerInventoryRow) int {
	n := 0
	for _, a := range row.Assets {
		n += a.Count
	}
	return n
}

// cosledgerInventoryLine 是一行资产：非零资产在前、零资产如实列出（count=0 不隐藏）。
func cosledgerInventoryLine(row cosLedgerInventoryRow) string {
	var live, zero []string
	for _, a := range row.Assets {
		lbl := strings.TrimSpace(a.Label)
		if lbl == "" {
			lbl = cosHumanKeyLabelOrTerm(a.Key)
		}
		if lbl == "" {
			lbl = "其他资产"
		}
		if a.Count > 0 {
			live = append(live, fmt.Sprintf("%s %d", lbl, a.Count))
		} else {
			zero = append(zero, lbl+" 0")
		}
	}
	line := strings.Join(live, " · ")
	if len(zero) > 0 {
		if line != "" {
			line += " · "
		}
		line += strings.Join(zero, " · ")
	}
	if line == "" {
		line = "无资产项"
	}
	return line
}

// cosledgerClosureLine 是决策闭环卡主行：分母 = 有效决策 total。
func cosledgerClosureLine(dc cosLedgerDecisionCases) string {
	return fmt.Sprintf("有效决策 %d 条 · 回读 %s · 反馈 %s · 三者闭合 %s（回读 %d / 反馈 %d / 闭合 %d）",
		dc.Total, cosledgerPct(dc.Closure.OutcomeRate), cosledgerPct(dc.Closure.FeedbackRate),
		cosledgerPct(dc.Closure.ClosedRate),
		dc.Closure.WithOutcome, dc.Closure.WithFeedback, dc.Closure.WithBoth)
}

// cosledgerWritebackLine 是结果回写行：一条都没回写就说「未接入，null 不编造」。
func cosledgerWritebackLine(wb cosLedgerWriteback, total int) string {
	if wb.DecisionsWithAny == 0 {
		return fmt.Sprintf("结果回写 0/%d（未接入，未回写项留空不编造：成本 0 · 完成时长 0 · 质量 0）", total)
	}
	return fmt.Sprintf("结果回写 %d/%d（成本 %d · 完成时长 %d · 质量 %d）",
		wb.DecisionsWithAny, total, wb.WithCostCents, wb.WithDurationSecs, wb.WithQuality)
}

// cosledgerElementLine 是一个要素的覆盖行；low 表示 <50%（视图标红边）。
func cosledgerElementLine(el cosLedgerElement, low bool) (string, bool) {
	rate := cosledgerPct(el.Rate)
	if el.Total == 0 || el.Rate == nil {
		rate = "无分母"
	}
	l := fmt.Sprintf("%s：%d/%d %s", el.Label, el.Present, el.Total, rate)
	isLow := el.Rate != nil && *el.Rate < cosLedgerLowRate
	return l, isLow || low
}

// cosledgerCaseLine 是一条决策案例的中文摘要行：动作中文名 + 状态 + 留痕完整度 + 缺项。
func cosledgerCaseLine(cs cosLedgerCase) string {
	miss := "留痕齐全"
	if len(cs.Missing) > 0 {
		if m := cosHumanLedgerMissingText(cs.Missing); m != "" {
			miss = "缺 " + m
		}
	}
	return fmt.Sprintf("%s · %s · %s · %s",
		cosHumanDecisionActionLabel(cs.Action), cosledgerOutcomeLabel(cs.OutcomeStat),
		cosHumanLedgerCompletenessText(cs.Completeness), miss)
}

// cosledgerOutcomeLabel 结果状态中文（approved→已通过），空了不编。
func cosledgerOutcomeLabel(s string) string {
	return cosHumanDecisionStatusLabel(s)
}

// cosledgerCaseTitle 案例标题中文化并去掉与左侧动作列重复的前缀。
func cosledgerCaseTitle(cs cosLedgerCase) string {
	actionZh := cosHumanDecisionActionLabel(cs.Action)
	t := strings.TrimSpace(cosHumanDecisionText(cs.Title))
	t = strings.TrimPrefix(t, actionZh+" · ")
	t = strings.TrimPrefix(t, actionZh+" ")
	t = strings.TrimSpace(t)
	if t == actionZh {
		t = ""
	}
	if t == "" {
		return actionZh
	}
	return t
}

// cosledgerCompletenessBadge 留痕完整度短标签（中文）。
func cosledgerCompletenessBadge(pct float64) string {
	p := int(pct*100 + 0.5)
	switch {
	case p <= 0:
		return "未见留痕"
	case p < 50:
		return "留痕较少"
	case p < 95:
		return "部分留痕"
	}
	return "留痕齐全"
}

// cosLedgerActionRowsDedup 合并后端重复动作行（同动作累加条数，比率按合计数重算）。
func cosLedgerActionRowsDedup(rows []cosLedgerActionRow) []cosLedgerActionRow {
	out := make([]cosLedgerActionRow, 0, len(rows))
	idx := map[string]int{}
	for _, r := range rows {
		key := strings.TrimSpace(r.Action)
		if i, ok := idx[key]; ok {
			d := &out[i]
			d.Total += r.Total
			d.WithOutcome += r.WithOutcome
			d.WithFeedback += r.WithFeedback
			d.WithBoth += r.WithBoth
			d.WithWriteback += r.WithWriteback
			d.OutcomeRate = cosLedgerRatioPtr(d.WithOutcome, d.Total)
			d.FeedbackRate = cosLedgerRatioPtr(d.WithFeedback, d.Total)
			d.ClosedRate = cosLedgerRatioPtr(d.WithBoth, d.Total)
			continue
		}
		idx[key] = len(out)
		out = append(out, r)
	}
	return out
}

func cosLedgerRatioPtr(n, total int) *float64 {
	if total <= 0 {
		return nil
	}
	v := float64(n) / float64(total)
	return &v
}

// ---- 分区状态（包级单例；不动 cosPanel）----

type cosledgerState struct {
	tenant       string // 数据属于哪个租户（换租户/退出后据此重拉）
	loading      bool
	fetching     bool // 渲染线程同步置位，防重复起 goroutine
	err          string
	data         *cosPropIntelOverview
	filterSource string // 中文筛选：来源（空=全部）
	filterAction string // 中文筛选：动作（空=全部）
}

var cosledgerSt *cosledgerState

func cosledgerGetState() *cosledgerState {
	if cosledgerSt == nil {
		cosledgerSt = &cosledgerState{}
	}
	return cosledgerSt
}

// cosledgerEnsure 进入分区/发现租户变了就拉一次（幂等）。
func (a *App) cosledgerEnsure(s *cosPanel) {
	st := cosledgerGetState()
	if st.fetching || st.loading {
		return
	}
	cur, _ := s.client.tenantInfo()
	if st.data != nil && st.err == "" && st.tenant == cur {
		return
	}
	a.cosledgerFetch(s)
}

// cosledgerFetch 拉总览写进单例（分区内「刷新」与换租户重拉共用）。
func (a *App) cosledgerFetch(s *cosPanel) {
	st := cosledgerGetState()
	if st.fetching {
		return
	}
	cur, _ := s.client.tenantInfo()
	// fetching 在渲染线程同步置位（content 渲染中调用本函数），清除走 cosMutateState。
	st.fetching, st.loading, st.err = true, true, ""
	go func() {
		ov, err := cosFetchRetry2(func() (*cosPropIntelOverview, error) {
			return s.client.cosPropIntelOverview(cosLedgerDays, cosLedgerLimit)
		})
		if err != nil && a.cosAuthGone(s, err) {
			return // 阶段三：401 自愈回登录页
		}
		a.cosMutateState(s, func() {
			changedTenant := st.tenant != cur
			st.fetching, st.loading, st.tenant = false, false, cur
			if changedTenant {
				st.filterSource, st.filterAction = "", ""
			}
			if err != nil {
				st.err, st.data = err.Error(), nil
				return
			}
			st.data, st.err = ov, ""
		})
	}()
}

// ---- 视图 ----

// cosledgerContent 决策账分区：错误+重试 / 加载 / 空态 / 六类资产 + 闭环 + 六要素 + cases + gaps。
func (a *App) cosledgerContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosledgerGetState()
	cur, _ := s.client.tenantInfo()
	// 换租户/退出后不拿旧租户的账当新的看：租户不一致就重拉。
	if !st.fetching && !st.loading && (st.tenant != cur || (st.data == nil && st.err == "")) {
		a.cosledgerFetch(s)
	}
	if st.err != "" {
		ui.Column(c).Children(func() {
			cosErrLine(c, p, st.err)
			ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
				ui.Button(c, "重试").Key(s.key("ledger-retry")).Shrink(0).OnClick(func() { a.cosledgerFetch(s) })
			})
		})
		return
	}
	ov := st.data
	if ov == nil {
		cosLoadingLine(c, p)
		return
	}
	dc := ov.DecisionCases
	ui.Column(c.Key("cos-ledger")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 2, 12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "决策留痕与闭环（周/月复盘用；每天要办的去工作台）").
				FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
		})
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 0, 4, 12).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, fmt.Sprintf("近 %d 天有效决策 %d 条 · 生成于 %s", ov.WindowDays, dc.Total, cosalertsTime(ov.GeneratedAt))).
				FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
			a.cosLedgerFilterRow(c, p, dc, st)
		})
		// 平台级端点：非盛包租户也是 200 全零 → 空态如实说没数据（没有换租户引导分支）。
		if dc.Total == 0 {
			ui.Column(c).Grow(1).FillWidth().Children(func() {
				cosEmptyLine(c, p, cosLedgerEmptyText)
				if len(ov.Gaps) > 0 {
					a.cosLedgerCard(c, p, func() {
						ui.Text(c, fmt.Sprintf("缺口提示 %d 条", len(ov.Gaps))).FontSize(cosTitle).FontWeight(600).TextColor(p.Foreground)
						for i, g := range ov.Gaps {
							ui.Text(c, fmt.Sprintf("%d. %s", i+1, cosHumanLedgerNoteText(g))).
								FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
						}
					})
				}
				cosHumanTechFoldWithLabel(c, p, "ledger-raw-empty", "查看技术详情", cosHumanJSON(ov))
			})
			return
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).Padding(12).Children(func() {
				// 1. 专有资产盘点（单 Y 反文字墙）：一卡 6 行 → 6 张小卡网格（中文类名+
				// 大数字+护城河色阶点），点子卡展开细项（细项用资产 label 不用 raw key）。
				a.cosLedgerCard(c, p, func() {
					ui.Text(c, "专有资产盘点").FontSize(cosTitle).FontWeight(600).TextColor(p.Foreground)
					grid := ui.Row(c).FillWidth().Wrap().Gap(8).Margin(10, 0, 0, 0)
					grid.Children(func() {
						for _, row := range ov.Inventory {
							a.cosLedgerAssetMini(c, s, p, row)
						}
					})
				})
				// 2. 决策闭环卡（单 Y 反文字墙）：百分比文字行 → 横向漏斗进度条
				// （有效决策→回读→反馈→闭合，断点一眼见）；action 分组小行条。
				a.cosLedgerCard(c, p, func() {
					ui.Text(c, "决策闭环").FontSize(cosTitle).FontWeight(600).TextColor(p.Foreground)
					stages := []struct {
						name string
						n    int
						rate *float64
					}{
						{"有效决策", dc.Total, nil},
						{"回读", dc.Closure.WithOutcome, dc.Closure.OutcomeRate},
						{"反馈", dc.Closure.WithFeedback, dc.Closure.FeedbackRate},
						{"三者闭合", dc.Closure.WithBoth, dc.Closure.ClosedRate},
					}
					for _, stg := range stages {
						// 一行式漏斗（运营 IA 压紧）：名 | 细条 | 条数 | 百分比（数字右对齐）。
						ratio := float32(0)
						if stg.rate != nil {
							ratio = float32(*stg.rate * 100)
						}
						ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
							ui.Text(c, stg.name).FontSize(textXs).TextColor(p.Foreground).Shrink(0).Width(52)
							ui.Box(c).Grow(1).MinWidth(0).Height(4).Radius(2).Background(p.Muted).Children(func() {
								if ratio > 0 {
									ui.Box(c).WidthPercent(ratio).Height(4).Radius(2).Background(p.Primary)
								}
							})
							ui.Text(c, fmt.Sprintf("%d 条", stg.n)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(48).TextAlign(ui.End).MaxLines(1)
							ui.Text(c, cosledgerPct(stg.rate)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(52).TextAlign(ui.End).MaxLines(1)
						})
					}
					// 按动作分组（分母只计有效决策）：中文动作名+条（闭合率）+百分比小行条。
					for _, r := range cosLedgerActionRowsDedup(dc.ByAction) {
						if st.filterAction != "" && strings.TrimSpace(r.Action) != st.filterAction {
							continue
						}
						ratio := float32(0)
						if r.ClosedRate != nil {
							ratio = float32(*r.ClosedRate * 100)
						}
						ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
							ui.Text(c, cosHumanDecisionActionLabel(r.Action)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(130).MaxLines(1).Ellipsis("…")
							ui.Box(c).Grow(1).MinWidth(0).Height(4).Radius(2).Background(p.Muted).Children(func() {
								if ratio > 0 {
									ui.Box(c).WidthPercent(ratio).Height(4).Radius(2).Background(cvIndAmber(p))
								}
							})
							ui.Text(c, fmt.Sprintf("%d", r.Total)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(40).TextAlign(ui.End).MaxLines(1)
							ui.Text(c, cosledgerPct(r.ClosedRate)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(52).TextAlign(ui.End).MaxLines(1)
						})
					}
					if ex := dc.Excluded; ex.AutoDispatchRoutineRuns > 0 || ex.ExpiredApprovals > 0 {
						ui.Text(c, fmt.Sprintf("已排除：例行派车空跑 %d 条 · 已排除的过期审批数 %d 条",
							ex.AutoDispatchRoutineRuns, ex.ExpiredApprovals)).
							FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0)
					}
					// 回写行：一条没接就说未接入
					ui.Text(c, cosledgerWritebackLine(dc.OutcomeWriteback, dc.Total)).
						FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0).Wrap()
					if note := cosHumanLedgerNoteText(dc.OutcomeWriteback.Note); note != "" {
						ui.Text(c, note).
							FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).MaxLines(4).Wrap()
					}
					// 主卡补「问助手」（预填该卡关键数字，创始人单 X）。
					ui.Row(c).FillWidth().Margin(6, 0, 0, 0).Justify(ui.End).Children(func() {
					})
				})
				// 3. 六要素覆盖（单 Y 反文字墙）：细进度条行（名+x/总数+百分比，
				// <50% 才红），去掉满屏红框；无分母不编 0%。
				a.cosLedgerCard(c, p, func() {
					ui.Text(c, "决策六要素留痕").FontSize(cosTitle).FontWeight(600).TextColor(p.Foreground)
					for _, k := range cosLedgerElements {
						el, ok := dc.ElementCoverage[k]
						if !ok {
							continue // 后端没给这项就不编
						}
						if strings.TrimSpace(el.Label) == "" || !cosHumanHasHan(el.Label) {
							el.Label = cosHumanLedgerMissingLabel(k)
						}
						a.cosLedgerElementRow(c, p, el)
					}
				})
				// 4. cases 列表（单 Y 反文字墙）：表格化（时间/动作/标题/完整度），点行展开。
				a.cosLedgerCard(c, p, func() {
					shown := a.cosLedgerFilteredCases(dc.Cases, st)
					if st.filterSource != "" || st.filterAction != "" {
						ui.Text(c, fmt.Sprintf("决策案例 %d/%d 条（筛选后 %d 条）", dc.Displayed, dc.Total, len(shown))).
							FontSize(cosTitle).FontWeight(600).TextColor(p.Foreground)
					} else {
						ui.Text(c, fmt.Sprintf("决策案例 %d/%d 条", dc.Displayed, dc.Total)).FontSize(cosTitle).FontWeight(600).TextColor(p.Foreground)
					}
					for i := range shown {
						a.cosLedgerCaseRow(c, s, p, &shown[i])
					}
					if note := cosHumanLedgerNoteText(dc.CoverageNote); note != "" {
						ui.Text(c, note).
							FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0).MaxLines(5).Wrap()
					}
				})
				// 5. gaps 一行一条（口径中文化，原文进底部技术详情）
				if len(ov.Gaps) > 0 {
					a.cosLedgerCard(c, p, func() {
						ui.Text(c, fmt.Sprintf("数据缺口 %d 条", len(ov.Gaps))).FontSize(cosTitle).FontWeight(600).TextColor(p.Foreground)
						for i, g := range ov.Gaps {
							ui.Text(c, fmt.Sprintf("%d. %s", i+1, cosHumanLedgerNoteText(g))).
								FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
						}
					})
				}
				// 6. 口径与说明 + 原始字段/整包 JSON（默认收起）
				a.cosLedgerCard(c, p, func() {
					ui.Text(c, "口径与说明").FontSize(cosTitle).FontWeight(600).TextColor(p.Foreground)
					if note := cosHumanLedgerNoteText(dc.CoverageNote); note != "" {
						ui.Text(c, "说明："+note).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
					}
					ui.Text(c, fmt.Sprintf("已排除的过期审批数 %d 条 · 已排除的例行派车空跑 %d 条",
						dc.Excluded.ExpiredApprovals, dc.Excluded.AutoDispatchRoutineRuns)).
						FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
					cosHumanTechFoldWithLabel(c, p, "ledger-raw", "查看技术详情", cosHumanJSON(ov))
				})
			})
		})
	})
}

// cosLedgerAssetMini 资产小卡（反文字墙）：中文类名+护城河色阶点+大数字，
// 点「细项」展开（细项用资产 label 不用 raw key；全零项如实列出不隐藏）。
func (a *App) cosLedgerAssetMini(c *ui.Context, s *cosPanel, p *theme.Palette, row cosLedgerInventoryRow) {
	total := cosledgerAssetTotal(row)
	key := "ledger-inv-" + row.Key
	open := cosapprUI().expanded[key]
	cell := ui.Column(c).MinWidth(170).Grow(1).Padding(8).Radius(radiusMd).Border(1, p.Border)
	cell.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
			ui.Box(c).Width(8).Height(8).Radius(4).Background(cosMoatColor(p, row.Moat))
			ui.Text(c, row.Label).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
		})
		ui.Text(c, fmt.Sprintf("%d", total)).FontSize(20).FontWeight(600).TextColor(p.Foreground).Margin(2, 0, 0, 0)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, "护城河 "+row.Moat).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
			ui.Button(c.Key(s.key(key)), map[bool]string{true: "收起", false: "细项"}[open]).Shrink(0).
				OnClick(func() {
					st := cosapprUI()
					if st.expanded[key] {
						delete(st.expanded, key)
					} else {
						st.expanded[key] = true
					}
				})
		})
		if open {
			for _, as := range row.Assets {
				ui.Text(c, fmt.Sprintf("%s %d", as.Label, as.Count)).FontSize(textXs).LineHeight(lhXs).
					TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(2).Wrap()
			}
			if strings.TrimSpace(row.Summary) != "" {
				ui.Text(c, row.Summary).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).
					Margin(2, 0, 0, 0).MaxLines(3).Wrap()
			}
		}
	})
}

// cosLedgerCaseRow 案例表格化一行：时间 · 中文动作 · 标题 · 完整度；点行展开缺项与原始 JSON。
func (a *App) cosLedgerCaseRow(c *ui.Context, s *cosPanel, p *theme.Palette, cs *cosLedgerCase) {
	key := "ledger-case-" + cs.CaseID
	open := cosapprUI().expanded[key]
	chipCol := cosIndGreen(p)
	if cs.Completeness < 0.8 {
		chipCol = cvIndAmber(p)
	}
	b := ui.ButtonBase(c.Key(s.key(key))).FillWidth().Shrink(0).Radius(radiusMd).
		Padding(6).AlignItems(ui.Start).Margin(4, 0, 0, 0)
	if open {
		b.Background(p.Muted.Alpha(0.5))
	} else if b.Hovered() {
		b.Background(p.Muted.Alpha(0.3)) // 悬停态（基准 §3）
	}
	b.Children(func() {
		// P0-3 紧凑表格行：时间 | 动作中文名 | 标题(Grow) | 留痕完整度 chip（右对齐列）。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, cosalertsTime(cs.At)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(80).MaxLines(1)
			ui.Text(c, cosHumanDecisionActionLabel(cs.Action)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(110).MaxLines(1).Ellipsis("…")
			ui.Text(c, cosledgerCaseTitle(*cs)).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			ui.Text(c, fmt.Sprintf("完整度 %.0f%%", cs.Completeness*100)).FontSize(textXs).TextColor(chipCol).
				Shrink(0).Width(84).TextAlign(ui.End).MaxLines(1)
			g2Badge(c, cosledgerCompletenessBadge(cs.Completeness), chipCol, ui.Color{}, p.Border)
		})
		if open {
			ui.Text(c, cosHumanLedgerCompletenessText(cs.Completeness)).FontSize(textXs).LineHeight(lhXs).
				TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			miss := "留痕齐全"
			if len(cs.Missing) > 0 {
				if m := cosHumanLedgerMissingText(cs.Missing); m != "" {
					miss = "缺 " + m
				}
			}
			ui.Text(c, miss).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).
				Margin(2, 0, 0, 0).Wrap()
			op := cosHumanOperatorLabel(cs.DecidedBy)
			line := "结果状态：" + cosledgerOutcomeLabel(cs.OutcomeStat)
			if op != "" {
				line += " · 操作人：" + op
			}
			ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
			if cs.OutcomeData.HasAny {
				parts := []string{}
				if cs.OutcomeData.CostCents != nil {
					parts = append(parts, "成本："+cosMoneyCentsText(int(*cs.OutcomeData.CostCents)))
				}
				if cs.OutcomeData.DurationSecs != nil {
					parts = append(parts, fmt.Sprintf("完成时长：%d 秒", *cs.OutcomeData.DurationSecs))
				}
				if qraw := strings.TrimSpace(string(cs.OutcomeData.Quality)); qraw != "" && qraw != "null" {
					if q, ok := cosHumanJSONSummary(qraw); ok && q != "" && q != "暂无" {
						parts = append(parts, "质量："+q)
					}
				}
				if len(parts) > 0 {
					ui.Text(c, "结果回写："+strings.Join(parts, " · ")).FontSize(textXs).
						TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				}
			}
			cosHumanTechFoldWithLabel(c, p, "ledger-case-raw-"+cs.CaseID, "查看技术详情", cosHumanJSON(cs))
		}
	})
	if b.Clicked() {
		st := cosapprUI()
		if st.expanded[key] {
			delete(st.expanded, key)
		} else {
			st.expanded[key] = true
		}
	}
}

// cosLedgerFilterRow 中文筛选（来源/动作，只筛当前已拉到的案例列表与动作分组）。
func (a *App) cosLedgerFilterRow(c *ui.Context, p *theme.Palette, dc cosLedgerDecisionCases, st *cosledgerState) {
	if len(dc.Cases) == 0 && len(dc.ByAction) == 0 {
		return
	}
	srcLabel := "来源：全部"
	if st.filterSource != "" {
		srcLabel = "来源：" + cosPropSourceLabel(st.filterSource)
	}
	ui.PopoverMenuButton(c, srcLabel, func(m *ui.Menu) {
		for _, sv := range []string{"", "approval", "auto_dispatch"} {
			label := "来源：全部"
			if sv != "" {
				label = "来源：" + cosPropSourceLabel(sv)
			}
			if m.Item(label).Checked(st.filterSource == sv).Chosen() {
				st.filterSource = sv
			}
		}
	})
	actionLabel := "动作：全部"
	seen := map[string]bool{}
	opts := []string{""}
	for _, r := range cosLedgerActionRowsDedup(dc.ByAction) {
		key := strings.TrimSpace(r.Action)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		opts = append(opts, key)
	}
	if st.filterAction != "" {
		actionLabel = "动作：" + cosHumanDecisionActionLabel(st.filterAction)
	}
	ui.PopoverMenuButton(c, actionLabel, func(m *ui.Menu) {
		for _, av := range opts {
			label := "动作：全部"
			if av != "" {
				label = "动作：" + cosHumanDecisionActionLabel(av)
			}
			if m.Item(label).Checked(st.filterAction == av).Chosen() {
				st.filterAction = av
			}
		}
	})
}

// cosLedgerFilteredCases 按中文筛选条件过滤案例（来源/动作）。
func (a *App) cosLedgerFilteredCases(cases []cosLedgerCase, st *cosledgerState) []cosLedgerCase {
	out := make([]cosLedgerCase, 0, len(cases))
	for _, cs := range cases {
		if st.filterSource != "" && !strings.EqualFold(strings.TrimSpace(cs.Source), st.filterSource) {
			continue
		}
		if st.filterAction != "" && strings.TrimSpace(cs.Action) != st.filterAction {
			continue
		}
		out = append(out, cs)
	}
	return out
}

// cosLedgerElementRow 一个要素一行（运营 IA 压紧）：名 | 细条 | x/13 | 百分比，
// 一行放下；<50% 才红（基准词汇表）；无分母不画条不编 0%。
func (a *App) cosLedgerElementRow(c *ui.Context, p *theme.Palette, el cosLedgerElement) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		ui.Text(c, el.Label).FontSize(textXs).TextColor(p.Foreground).Shrink(0).Width(110).MaxLines(1).Ellipsis("…")
		ui.Box(c).Grow(1).MinWidth(0).Height(4).Radius(2).Background(p.Muted).Children(func() {
			if el.Rate != nil {
				fill := cosIndGreen(p)
				if *el.Rate < cosLedgerLowRate {
					fill = p.Destructive // <50% 才红
				}
				r := float32(*el.Rate * 100)
				if r > 100 {
					r = 100
				}
				if r > 0 {
					ui.Box(c).WidthPercent(r).Height(4).Radius(2).Background(fill)
				}
			}
		})
		ui.Text(c, fmt.Sprintf("%d/%d", el.Present, el.Total)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(52).TextAlign(ui.End).MaxLines(1)
		ui.Text(c, cosledgerPct(el.Rate)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(52).TextAlign(ui.End).MaxLines(1)
	})
}

func (a *App) cosLedgerCard(c *ui.Context, p *theme.Palette, children func()) ui.Element {
	if cosWBEmbeddedModule {
		card := ui.Column(c).FillWidth().Padding(4, 0, 7, 0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.45))
		card.Margin(0, 0, 8, 0)
		card.Children(children)
		return card
	}
	card := cvCard(c, p)
	card.Margin(0, 0, 8, 0)
	card.Children(children)
	return card
}
