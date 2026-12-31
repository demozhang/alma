package app

// 对账（只读原生页，2026-12-29 统一 Web 页面切片 #6，无人车租户专属）。
//
// 数据源（旧控制台「无人车管理 · 对账」同源，只读 GET）：
//   GET /v1/tenants/{t}/reconcile/platform-compare → 平台账 vs 系统账（运费完成账）
//   GET /v1/tenants/{t}/reconcile/ops-compare      → 系统账 vs 运营上传账（逐日）
//
// 红线：只读核对，不改账/不处置/不补录/不导出；写操作/处置/导出回旧控制台。
// 仅无人车租户有平台对账数据源（盛包 403 FEATURE_NOT_AVAILABLE → 导航隐藏）。

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecReconcile = "reconcile"

type cosPlatformCompare struct {
	Day               string   `json:"day"`
	Source            string   `json:"source"`
	PlatformCents     int      `json:"platform_cents"`
	PlatformDone      int      `json:"platform_done"`
	PlatformNoFare    int      `json:"platform_no_fare"`
	SystemCents       int      `json:"system_cents"`
	SystemDone        int      `json:"system_done"`
	DeltaCents        int      `json:"delta_cents"`
	PlatformOnly      []string `json:"platform_only"`
	SystemOnly        []string `json:"system_only"`
	PlatformOnlyCount int      `json:"platform_only_count"`
	SystemOnlyCount   int      `json:"system_only_count"`
	Matched           int      `json:"matched"`
}

type cosPlatformCompareResp struct {
	Compare cosPlatformCompare `json:"compare"`
}

type cosReconSide struct {
	Count       int    `json:"count"`
	AmountCents int    `json:"amount_cents"`
	Label       string `json:"label"`
}

type cosReconDay struct {
	Day          string       `json:"day"`
	System       cosReconSide `json:"system"`
	Ops          cosReconSide `json:"ops"`
	OpsUploaded  bool         `json:"ops_uploaded"`
	DeltaCents   int          `json:"delta_cents"`
	ToleranceOK  bool         `json:"tolerance_ok"`
	OnlyInSystem []string     `json:"only_in_system"`
	OnlyInOps    []string     `json:"only_in_ops"`
}

type cosOpsCompareResp struct {
	GeneratedAt string        `json:"generated_at"`
	Days        []cosReconDay `json:"days"`
	SystemLabel string        `json:"system_label"`
	SystemScope string        `json:"system_scope"`
	DayBasis    string        `json:"day_basis"`
	Note        string        `json:"note"`
}

type cosReconcileData struct {
	Platform *cosPlatformCompareResp
	Ops      *cosOpsCompareResp
}

// ---- 单号只读查询（POST /reconcile/order-query，后端已就绪）----
// 输入任务号/订单号，只读核对承诺台账、当日平台行程与当前对账差异；返回的 actions 只是
// 处理建议，原生页只展示不执行（处置/补录仍走各自带权限与审计的入口）。

type cosReconcileOrderQueryAction struct {
	ID             string `json:"id"`
	Label          string `json:"label"`
	Description    string `json:"description"`
	RequiresReason bool   `json:"requires_reason"`
	Day            string `json:"day"`
	Kind           string `json:"kind"`
	OrderID        string `json:"order_id"`
}

type cosReconcileOrderQueryLedger struct {
	Found          bool    `json:"found"`
	CommitmentID   string  `json:"commitment_id"`
	OrderID        string  `json:"order_id"`
	ExternalTaskNo string  `json:"external_task_no"`
	AmountCents    int     `json:"amount_cents"`
	Status         string  `json:"status"`
	StatusLabel    string  `json:"status_label"`
	Title          string  `json:"title"`
	OriginCode     string  `json:"origin_code"`
	DestCode       string  `json:"dest_code"`
	CreatedBy      string  `json:"created_by"`
	ClosedAt       *string `json:"closed_at"`
}

type cosReconcileOrderQueryPlatform struct {
	Found        bool   `json:"found"`
	TaskNo       string `json:"task_no"`
	Status       string `json:"status"`
	StatusLabel  string `json:"status_label"`
	AmountCents  *int   `json:"amount_cents"`
	Billing      int    `json:"billing"`
	Billable     bool   `json:"billable"`
	BillingLabel string `json:"billing_label"`
	TaskKind     string `json:"task_kind"`
	PlateNo      string `json:"plate_no"`
	Origin       string `json:"origin"`
	Dest         string `json:"dest"`
	CompletedAt  string `json:"completed_at"`
}

type cosReconcileOrderQueryDiff struct {
	Kind        string `json:"kind"`
	OrderID     string `json:"order_id"`
	AmountCents *int   `json:"amount_cents"`
}

type cosReconcileOrderQueryResp struct {
	Q             string                          `json:"q"`
	Day           string                          `json:"day"`
	Found         bool                            `json:"found"`
	Summary       string                          `json:"summary"`
	Attention     bool                            `json:"attention"`
	Operation     string                          `json:"operation"`
	Actions       []cosReconcileOrderQueryAction  `json:"actions"`
	Ledger        *cosReconcileOrderQueryLedger   `json:"ledger"`
	Platform      *cosReconcileOrderQueryPlatform `json:"platform"`
	Diff          *cosReconcileOrderQueryDiff     `json:"diff"`
	PlatformError string                          `json:"platform_error"`
	ReadOnly      bool                            `json:"read_only"`
}

// ---- 拉取 ----

func (c *cosClient) cosReconcileDataFor(tenant string) (*cosReconcileData, error) {
	return c.cosReconcileDataForDay(tenant, "")
}

// cosReconcileDataForDay 平台账 vs 系统账 + 逐日对比（后端真值：两个端点都支持 day 参数，
// 空 = 后端默认今天）。
func (c *cosClient) cosReconcileDataForDay(tenant, day string) (*cosReconcileData, error) {
	dayQ := ""
	if d := strings.TrimSpace(day); d != "" {
		dayQ = "?day=" + urlQueryEscape(d)
	}
	pb, err := c.cosTenantGetBytesFor(tenant, "/reconcile/platform-compare"+dayQ)
	if err != nil {
		return nil, err
	}
	p, err := cosDecodeSource[cosPlatformCompareResp](pb)
	if err != nil {
		return nil, err
	}
	ob, err := c.cosTenantGetBytesFor(tenant, "/reconcile/ops-compare"+dayQ)
	if err != nil {
		return nil, err
	}
	o, err := cosDecodeSource[cosOpsCompareResp](ob)
	if err != nil {
		return nil, err
	}
	return &cosReconcileData{Platform: &p, Ops: &o}, nil
}

func (c *cosClient) cosReconcileAvailableProbe() error {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	_, err := c.cosTenantGetBytesFor(tenant, "/reconcile/platform-compare")
	return err
}

// cosReconcileOrderQueryFor 单号只读查询：POST /v1/tenants/{t}/reconcile/order-query。
// day 为空时由后端取最新对账报告日（否则取今天）；传了业务日就按该日查平台行程。
// 只读，不调用任何处置/补录/写接口。
func (c *cosClient) cosReconcileOrderQueryFor(tenant, q, day string) (*cosReconcileOrderQueryResp, error) {
	tenant = strings.TrimSpace(tenant)
	q = strings.TrimSpace(q)
	if tenant == "" {
		return nil, fmt.Errorf("未登录或没有可用租户")
	}
	if q == "" {
		return nil, fmt.Errorf("请输入任务号/订单号")
	}
	body := map[string]any{"q": q}
	if d := strings.TrimSpace(day); d != "" {
		body["day"] = d
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	var out cosReconcileOrderQueryResp
	if err := c.cosJSONDoFor(tenant, "POST", "/reconcile/order-query", raw, &out, 30*time.Second); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- 纯函数（测试靶）----

// cosMoneyCentsText 分 → 「¥1,234.56」（负数 -¥1,234.56；只用整数运算，不漂移）。
func cosMoneyCentsText(cents int) string {
	neg := cents < 0
	v := cents
	if neg {
		v = -v
	}
	yuan := v / 100
	rem := v % 100
	s := strconv.Itoa(yuan)
	// 千分位
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	out := "¥" + b.String() + "." + fmt.Sprintf("%02d", rem)
	if neg {
		return "-" + out
	}
	return out
}

// cosDeltaMoneyText 差额展示：正数带 +，负数带 -，0 不带符号。
func cosDeltaMoneyText(cents int) string {
	switch {
	case cents > 0:
		return "+" + cosMoneyCentsText(cents)
	case cents < 0:
		return cosMoneyCentsText(cents)
	default:
		return cosMoneyCentsText(0)
	}
}

func cosReconcileDiffLabel(platformOnly, systemOnly int, deltaCents int) (label string, balanced bool) {
	if platformOnly == 0 && systemOnly == 0 && deltaCents == 0 {
		return "平账", true
	}
	return "有差异", false
}

func cosReconDayLabel(d cosReconDay) string {
	if !d.OpsUploaded {
		return "运营未贴表"
	}
	if d.ToleranceOK && d.DeltaCents == 0 {
		return "平账"
	}
	if d.ToleranceOK {
		return "容差内"
	}
	return "有差异"
}

func cosReconIDsPreview(ids []string, max int) string {
	if len(ids) == 0 {
		return ""
	}
	if max <= 0 {
		max = 5
	}
	shown := ids
	more := 0
	if len(shown) > max {
		more = len(shown) - max
		shown = shown[:max]
	}
	out := strings.Join(shown, "、")
	if more > 0 {
		out += fmt.Sprintf(" 等 %d 单", len(ids))
	}
	return out
}

// ---- 状态与拉取 ----

type cosreconcileState struct {
	tenant     string
	fetching   bool
	loading    bool
	err        string
	data       *cosReconcileData
	day        cosListFilterState // 对账业务日（后端 day 真参数）
	fetchedDay string             // 已按此日拉过（""=默认今天）
	fixDay     string
	fixPreview *cosReconcileFixPreview
	fixErr     string
	fixBusy    string
	fixConfirm bool
	fixNote    string
	fixTaskNos string
	fixIdem    string
	fixResult  *cosReconcileFixSubmitResp
	// 单号只读查询（POST /reconcile/order-query）：输入、请求态、结果与所属租户。
	// orderSeq 用于丢弃过期响应（重新查询/清空/切租户/切业务日后旧响应不覆盖新态）。
	orderQ         string
	orderBusy      bool
	orderErr       string
	orderResp      *cosReconcileOrderQueryResp
	orderForTenant string
	orderSeq       int
}

var cosreconcileSt *cosreconcileState

func cosreconcileGetState() *cosreconcileState {
	if cosreconcileSt == nil {
		cosreconcileSt = &cosreconcileState{fixDay: cosOpsToday()}
	}
	return cosreconcileSt
}

func (a *App) cosreconcileEnsure(s *cosPanel) {
	st := cosreconcileGetState()
	cur, _ := cosConsoleDrillTenant(s)
	if st.fetching || st.loading {
		return
	}
	if st.data != nil && st.err == "" && st.tenant == cur && st.fetchedDay == st.day.cosListFilterDay() {
		return
	}
	a.cosreconcileFetch(s)
}

func (a *App) cosreconcileFetch(s *cosPanel) {
	st := cosreconcileGetState()
	if st.fetching {
		return
	}
	cur, _ := cosConsoleDrillTenant(s)
	if strings.TrimSpace(cur) == "" {
		st.err = "未登录或没有可用租户"
		return
	}
	day := st.day.cosListFilterDay()
	st.fetching, st.loading, st.err = true, true, ""
	go func() {
		data, err := cosFetchRetry2(func() (*cosReconcileData, error) { return s.client.cosReconcileDataForDay(cur, day) })
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.fetching, st.loading = false, false })
			return
		}
		a.cosMutateState(s, func() {
			st.fetching, st.loading = false, false
			if err != nil {
				st.tenant, st.err, st.data, st.fetchedDay = cur, cosHumanError(err), nil, ""
				return
			}
			if st.tenant != cur {
				// 换租户清对账旧页态（漏单预览/处置草稿不跨租户残留）。
				st.fixPreview, st.fixResult, st.fixErr, st.fixNote, st.fixTaskNos = nil, nil, "", "", ""
				st.fixConfirm, st.fixBusy = false, ""
				// 单号查询结果同样不跨租户/跨业务日残留；在途旧查询响应按 orderSeq 作废。
				st.orderQ, st.orderBusy, st.orderErr, st.orderResp, st.orderForTenant = "", false, "", nil, ""
				st.orderSeq++
			}
			st.tenant, st.data, st.err, st.fetchedDay = cur, data, "", day
		})
	}()
}

// cosReconcileOrderQuery 执行单号只读查询（按钮/Enter 共用）。
// 只读 POST；不执行返回的 actions；新旧响应按 orderSeq 保护，切租户/清空后旧结果不回填。
func (a *App) cosReconcileOrderQuery(s *cosPanel) {
	st := cosreconcileGetState()
	q := strings.TrimSpace(st.orderQ)
	if q == "" {
		st.orderErr, st.orderResp = "请输入任务号/订单号（如 OP-48645029）", nil
		return
	}
	if s == nil || s.client == nil {
		st.orderErr, st.orderResp = "未登录或没有可用租户", nil
		return
	}
	cur, _ := cosConsoleDrillTenant(s)
	if strings.TrimSpace(cur) == "" {
		st.orderErr, st.orderResp = "未登录或没有可用租户", nil
		return
	}
	if st.orderBusy {
		return
	}
	day := ""
	if st.day.cosListActive() {
		day = st.day.cosListFilterDay()
	}
	st.orderBusy, st.orderErr = true, ""
	st.orderSeq++
	seq := st.orderSeq
	client := s.client
	go func() {
		resp, err := client.cosReconcileOrderQueryFor(cur, q, day)
		a.cosMutateState(s, func() {
			if seq != st.orderSeq {
				return // 已有更新的查询/清空/切租户：旧响应作废
			}
			st.orderBusy = false
			if err != nil {
				st.orderErr, st.orderResp = cosHumanError(err), nil
				return
			}
			st.orderForTenant, st.orderResp, st.orderErr = cur, resp, ""
		})
	}()
}

// ---- 视图 ----

func (a *App) cosreconcileContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosreconcileGetState()
	cur, _ := cosConsoleDrillTenant(s)
	if cosConsoleDrillNoTenant(s) {
		// 未选目标租户：不发请求、不报错，中性提示 + 顶部选择器。
		if st.tenant != "" || st.err != "" {
			st.tenant, st.err = "", ""
		}
		cosConsoleDrillEmptyView(c, p)
		return
	}
	if !st.fetching && (st.tenant != cur || st.fetchedDay != st.day.cosListFilterDay() || (st.data == nil && st.err == "")) {
		a.cosreconcileFetch(s)
	}
	if st.tenant == cur && st.err != "" {
		ui.Column(c).Children(func() {
			cosErrLine(c, p, st.err)
			ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
				ui.Button(c, "重试").Key(s.key("reconcile-retry")).Shrink(0).OnClick(func() { a.cosreconcileFetch(s) })
			})
		})
		return
	}
	if st.data == nil || st.tenant != cur || st.data.Platform == nil || st.data.Ops == nil {
		cosLoadingLine(c, p)
		return
	}
	pc, oc := st.data.Platform.Compare, st.data.Ops
	ui.Column(c.Key("cos-reconcile")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		cosOrcaHeader(c, s, p, "reconcile", "财务对账", fmt.Sprintf("平台账对比系统账 · 运营对账 %d 天", len(oc.Days)), "", nil, nil, "", nil, nil)
		// 业务日筛选（后端 day 真参数；平台账/运营账都按该日口径）
		resetOrderResult := func() {
			st.orderResp, st.orderErr, st.orderBusy = nil, "", false
			st.orderSeq++
		}
		ui.Row(c).FillWidth().Wrap().Gap(4).AlignItems(ui.Center).Padding(0, 12, 4, 4).Children(func() {
			cosDateRangeBar(c, p, s.key("reconcile"), &st.day, cosDayPresets(), resetOrderResult)
			cosClearFiltersLink(c, p, s.key("reconcile-day-clear"), &st.day, resetOrderResult)
		})
		if st.day.cosListActive() {
			cosLocalFilterNote(c, p, "对账日走后端参数（平台账与运营账都按该业务日口径）。")
		}
		ui.Text(c, "原生对账：支持差异处置、漏单补账预览→待审批、追价催办、申诉草案、月结对账单；写操作仅所有者/运营可用并写审计，只读核对不改账。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 8).Wrap()
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				// 零、单号只读查询（任务号/订单号 → 承诺台账 / 当日平台行程 / 当前对账差异）
				a.cosReconcileOrderQueryCard(c, s, p, st, cur)
				// 一、平台账 vs 系统账（运费完成账）
				ui.Text(c, "平台账对比系统账（运费完成账）").FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 0)
				a.cosPlatformCompareCard(c, p, pc)
				// 二、运营对账（逐日）
				ui.Text(c, fmt.Sprintf("运营对账 · 逐日对比（%d 天）", len(oc.Days))).FontSize(textXs).
					TextColor(p.MutedForeground).Margin(10, 0, 4, 0)
				if note := strings.TrimSpace(oc.Note); note != "" {
					ui.Text(c, note).FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 4).Wrap()
				}
				if ts := strings.TrimSpace(oc.GeneratedAt); ts != "" {
					ui.Text(c, "生成于 "+cosalertsTime(ts)+" · 日口径 "+cosHumanTimezoneLabel(oc.DayBasisOrDash())).FontSize(textXs).
						TextColor(p.MutedForeground).Margin(0, 0, 4, 4).Wrap()
				}
				if len(oc.Days) == 0 {
					ui.Text(c, "暂无运营对账日数据。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
				}
				for _, d := range oc.Days {
					a.cosOpsCompareRow(c, p, d)
				}
				// 三、漏单补账预览 → 提交待审批（fix-preview / fix-submit）
				a.cosReconcileFixSection(c, s, p, st)
				// 四、处置 / 追价催办 / 申诉草案 / 月结对账单
				a.cosReconOpsSection(c, s, p)
			})
		})
	})
}

// cosReconcileOrderAmountText 查询结果里的可空金额（分）→ 「¥…」；nil = 后端未提供金额。
func cosReconcileOrderAmountText(cents *int) string {
	if cents == nil {
		return "金额未提供"
	}
	return cosMoneyCentsText(*cents)
}

// cosReconcileDiffKindLabel 对账差异类型英文枚举 → 中文（主文案不露 raw kind）。
func cosReconcileDiffKindLabel(kind string) string {
	switch strings.TrimSpace(kind) {
	case "missing_in_source":
		return "源单缺失"
	case "missing_in_os":
		return "台账缺少这一单（漏单）"
	case "status_mismatch":
		return "状态不一致"
	case "amount_mismatch":
		return "金额不一致"
	case "unknown_source_status":
		return "来源状态未知"
	case "unmanned_source_unavailable":
		return "无人车平台数据不可用"
	case "unmanned_fetch_failed":
		return "无人车平台读取失败"
	case "unmanned_missing_in_os":
		return "无人车平台有单、台账没有（漏单）"
	case "unmanned_fare_stale":
		return "无人车运费过期"
	case "":
		return ""
	}
	return "当前对账差异"
}

// cosReconcileOrderQueryLedgerText 承诺台账结果行文案（nil/未找到返回空）。
func cosReconcileOrderQueryLedgerText(l *cosReconcileOrderQueryLedger) string {
	if l == nil || !l.Found {
		return ""
	}
	parts := []string{"状态 " + orDash(l.StatusLabel), "金额 " + cosMoneyCentsText(l.AmountCents)}
	if v := strings.TrimSpace(l.OrderID); v != "" {
		parts = append(parts, "单号 "+v)
	}
	if v := strings.TrimSpace(l.ExternalTaskNo); v != "" && v != strings.TrimSpace(l.OrderID) {
		parts = append(parts, "外部任务号 "+v)
	}
	if v := strings.TrimSpace(l.Title); v != "" {
		parts = append(parts, "标题 "+v)
	}
	if o, d := strings.TrimSpace(l.OriginCode), strings.TrimSpace(l.DestCode); o != "" || d != "" {
		parts = append(parts, "行程 "+orDash(o)+" → "+orDash(d))
	}
	if v := strings.TrimSpace(l.CreatedBy); v != "" {
		parts = append(parts, "创建人 "+v)
	}
	return strings.Join(parts, " · ")
}

// cosReconcileOrderQueryPlatformText 当日平台行程结果行文案（nil/未找到返回空）。
func cosReconcileOrderQueryPlatformText(pf *cosReconcileOrderQueryPlatform) string {
	if pf == nil || !pf.Found {
		return ""
	}
	amountText := "金额未提供"
	if pf.AmountCents != nil {
		amountText = "金额 " + cosMoneyCentsText(*pf.AmountCents)
	}
	parts := []string{"状态 " + orDash(pf.StatusLabel), amountText}
	if v := strings.TrimSpace(pf.BillingLabel); v != "" {
		parts = append(parts, v)
	}
	if v := strings.TrimSpace(pf.TaskKind); v != "" {
		parts = append(parts, v)
	}
	if v := strings.TrimSpace(pf.PlateNo); v != "" {
		parts = append(parts, "车牌 "+v)
	}
	if o, d := strings.TrimSpace(pf.Origin), strings.TrimSpace(pf.Dest); o != "" || d != "" {
		parts = append(parts, orDash(o)+" → "+orDash(d))
	}
	if v := strings.TrimSpace(pf.CompletedAt); v != "" {
		parts = append(parts, "完成时间 "+cosalertsTime(v))
	}
	return strings.Join(parts, " · ")
}

// cosReconcileOrderQueryDiffText 当前对账差异结果行文案（nil 返回空）。
func cosReconcileOrderQueryDiffText(df *cosReconcileOrderQueryDiff) string {
	if df == nil {
		return ""
	}
	var parts []string
	if v := cosReconcileDiffKindLabel(df.Kind); v != "" {
		parts = append(parts, v)
	}
	if v := strings.TrimSpace(df.OrderID); v != "" {
		parts = append(parts, "单号 "+v)
	}
	if df.AmountCents != nil {
		parts = append(parts, "金额 "+cosMoneyCentsText(*df.AmountCents))
	}
	return strings.Join(parts, " · ")
}

// cosReconcileOrderQueryCard 财务对账单号只读查询卡：输入任务号/订单号 → 查承诺台账/当日平台/当前差异。
// 显式标注只读与范围；后端返回的 actions 只作为建议文字展示，不渲染可执行按钮、不自动执行。
func (a *App) cosReconcileOrderQueryCard(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosreconcileState, cur string) {
	if st == nil {
		return
	}
	ui.Column(c).FillWidth().Margin(0, 0, 0, 10).Padding(10, 12).Radius(radiusMd).
		Border(1, p.Border.Alpha(0.75)).Background(p.Card).Children(func() {
		ui.Text(c, "单号查询（只读）").FontSize(textSm).FontWeight(600).TextColor(p.Foreground)
		ui.Text(c, "输入任务号 / 订单号，只读核对承诺台账、当日平台行程与当前对账差异；不会改账或自动执行处置。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 6, 0).Wrap()
		q := strings.TrimSpace(st.orderQ)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ti := ui.TextInput(c.Key(s.key("reconcile-order-q")), &st.orderQ).Grow(1).MinWidth(0).Height(32).Radius(6).
				Placeholder("任务号 / 订单号，如 OP-48645029")
			ti.OnTextKey(func(k ui.TextKey) bool {
				if k.Mods != 0 || k.Composing() || k.Key != ui.KeyEnter {
					return false
				}
				a.cosReconcileOrderQuery(s)
				return true
			})
			if mgBtn(c.Key(s.key("reconcile-order-go")), p, btnOpt{V: btnPrimary, Sm: true, Label: "查询", Disabled: st.orderBusy}).Clicked() {
				a.cosReconcileOrderQuery(s)
			}
			if q != "" || st.orderResp != nil || st.orderErr != "" {
				if mgBtn(c.Key(s.key("reconcile-order-clear")), p, btnOpt{V: btnGhost, Sm: true, Label: "清空"}).Clicked() {
					st.orderQ, st.orderErr, st.orderResp, st.orderForTenant, st.orderBusy = "", "", nil, "", false
					st.orderSeq++
				}
			}
		})
		if st.orderBusy {
			ui.Text(c, "查询中…").FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0)
		}
		if st.orderErr != "" {
			cosErrLine(c, p, "查询失败："+st.orderErr)
		}
		resp := st.orderResp
		if resp == nil || st.orderForTenant != cur || q == "" {
			return
		}
		if resp.Q != q {
			ui.Text(c, "输入已修改，点击「查询」更新结果。").FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0)
			return
		}
		ui.Column(c).FillWidth().Margin(8, 0, 0, 0).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, fmt.Sprintf("查询「%s」· 业务日 %s", resp.Q, orDash(resp.Day))).FontSize(textXs).
					TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
				switch {
				case resp.Attention:
					g2Badge(c, "需关注", cvIndAmber(p), ui.Color{}, p.Border)
				case resp.Found:
					g2Badge(c, "已找到", cosIndGreen(p), ui.Color{}, p.Border)
				default:
					g2Badge(c, "未找到", p.MutedForeground, ui.Color{}, p.Border)
				}
			})
			if sm := strings.TrimSpace(resp.Summary); sm != "" {
				ui.Text(c, sm).FontSize(textSm).TextColor(p.Foreground).Margin(4, 0, 0, 0).Wrap()
			}
			if line := cosReconcileOrderQueryLedgerText(resp.Ledger); line != "" {
				ui.Text(c, "承诺台账："+line).FontSize(textXs).TextColor(p.Foreground).Margin(4, 0, 0, 0).Wrap()
			}
			if line := cosReconcileOrderQueryPlatformText(resp.Platform); line != "" {
				ui.Text(c, "平台行程："+line).FontSize(textXs).TextColor(p.Foreground).Margin(3, 0, 0, 0).Wrap()
			}
			if line := cosReconcileOrderQueryDiffText(resp.Diff); line != "" {
				ui.Text(c, "当前对账差异："+line).FontSize(textXs).TextColor(p.Foreground).Margin(3, 0, 0, 0).Wrap()
			}
			if len(resp.Actions) > 0 {
				ui.Text(c, "参考处理方式（仅查询，不会自动执行；需处理请到对应差异/处置流程）：").
					FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0).Wrap()
				for _, act := range resp.Actions {
					line := strings.TrimSpace(act.Label)
					if d := strings.TrimSpace(act.Description); d != "" {
						line = strings.TrimSpace(line + "：" + d)
					}
					if line != "" {
						ui.Text(c, "· "+line).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
					}
				}
			}
			ui.Text(c, "范围：单号精确匹配；平台行程按查询业务日（未选业务日时取最新对账报告日，否则今天）；只读查询不改账。").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0).Wrap()
		})
	})
}

// cosReconSourceLabel 对账数据源英文枚举 → 中文。
func cosReconSourceLabel(src string) string {
	s := strings.TrimSpace(src)
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "platform":
		return "平台账"
	case "system":
		return "系统账"
	case "ops", "op":
		return "运营账"
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	if cosHumanHasHan(s) {
		return s
	}
	return "对账数据源"
}

// cosHumanTimezoneLabel 时区标识 → 中文说明（不露英文标识）。
func cosHumanTimezoneLabel(tz string) string {
	s := strings.TrimSpace(tz)
	if s == "" || s == "—" {
		return "—"
	}
	switch strings.ToLower(s) {
	case "asia/shanghai":
		return "北京时间"
	case "utc", "etc/utc":
		return "协调世界时"
	}
	if cosHumanHasHan(s) {
		return s
	}
	return "当地时间"
}

func (o *cosOpsCompareResp) DayBasisOrDash() string {
	if o == nil || strings.TrimSpace(o.DayBasis) == "" {
		return "—"
	}
	return strings.TrimSpace(o.DayBasis)
}

func (a *App) cosPlatformCompareCard(c *ui.Context, p *theme.Palette, pc cosPlatformCompare) {
	label, balanced := cosReconcileDiffLabel(pc.PlatformOnlyCount, pc.SystemOnlyCount, pc.DeltaCents)
	ui.Column(c.Key("cos-reconcile-platform")).FillWidth().Padding(10).Margin(0, 0, 8, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			title := "平台账对比系统账"
			if d := strings.TrimSpace(pc.Day); d != "" {
				title += " · " + d
			}
			ui.Text(c, title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
			if balanced {
				g2Badge(c, label, cosIndGreen(p), ui.Color{}, p.Border)
			} else {
				g2Badge(c, label, cvIndAmber(p), ui.Color{}, p.Border)
			}
		})
		if src := strings.TrimSpace(pc.Source); src != "" {
			ui.Text(c, "数据源："+cosReconSourceLabel(src)).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0)
		}
		ui.Row(c).FillWidth().Margin(5, 0, 0, 0).AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Column(c).Grow(1).Children(func() {
				ui.Text(c, "平台完成").FontSize(textXs).TextColor(p.MutedForeground)
				ui.Text(c, fmt.Sprintf("%d 单 · %s", pc.PlatformDone, cosMoneyCentsText(pc.PlatformCents))).
					FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(2, 0, 0, 0)
			})
			ui.Column(c).Grow(1).Children(func() {
				ui.Text(c, "系统完成").FontSize(textXs).TextColor(p.MutedForeground)
				ui.Text(c, fmt.Sprintf("%d 单 · %s", pc.SystemDone, cosMoneyCentsText(pc.SystemCents))).
					FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(2, 0, 0, 0)
			})
		})
		ui.Text(c, fmt.Sprintf("差额 %s · 匹配 %d 单 · 平台独有 %d 单 · 系统独有 %d 单 · 平台无价 %d 单",
			cosDeltaMoneyText(pc.DeltaCents), pc.Matched, pc.PlatformOnlyCount, pc.SystemOnlyCount, pc.PlatformNoFare)).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(5, 0, 0, 0).Wrap()
		if txt := cosReconIDsPreview(pc.PlatformOnly, 8); txt != "" {
			ui.Text(c, "平台独有单号："+txt).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
		}
		if txt := cosReconIDsPreview(pc.SystemOnly, 8); txt != "" {
			ui.Text(c, "系统独有单号："+txt).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
	})
}

func (a *App) cosOpsCompareRow(c *ui.Context, p *theme.Palette, d cosReconDay) {
	label := cosReconDayLabel(d)
	ink := p.MutedForeground
	switch label {
	case "平账":
		ink = cosIndGreen(p)
	case "容差内":
		ink = p.MutedForeground
	case "有差异":
		ink = cvIndAmber(p)
	}
	ui.Column(c.Key("cos-reconcile-day-"+d.Day)).FillWidth().Padding(9).Margin(0, 0, 6, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, d.Day).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
			if d.OpsUploaded {
				g2Badge(c, "运营已贴表", p.MutedForeground, ui.Color{}, p.Border)
			} else {
				g2Badge(c, "运营未贴表", p.MutedForeground, ui.Color{}, p.Border)
			}
			g2Badge(c, label, ink, ui.Color{}, p.Border)
		})
		ui.Text(c, fmt.Sprintf("系统 %d 单 · %s ｜ 运营 %d 单 · %s ｜ 差额 %s",
			d.System.Count, cosMoneyCentsText(d.System.AmountCents),
			d.Ops.Count, cosMoneyCentsText(d.Ops.AmountCents),
			cosDeltaMoneyText(d.DeltaCents))).FontSize(textXs).TextColor(p.MutedForeground).
			Margin(3, 0, 0, 0).Wrap()
		if !d.OpsUploaded {
			ui.Text(c, "运营 0 条说明还没贴表，属正常空，不按差异处理。").FontSize(textXs).
				TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		if txt := cosReconIDsPreview(d.OnlyInSystem, 6); txt != "" {
			ui.Text(c, fmt.Sprintf("仅系统 %d 单：%s", len(d.OnlyInSystem), txt)).FontSize(textXs).
				TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		if txt := cosReconIDsPreview(d.OnlyInOps, 6); txt != "" {
			ui.Text(c, fmt.Sprintf("仅运营 %d 单：%s", len(d.OnlyInOps), txt)).FontSize(textXs).
				TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
	})
}
