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
	"fmt"
	"strconv"
	"strings"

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
			}
			st.tenant, st.data, st.err, st.fetchedDay = cur, data, "", day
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
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 12).AlignItems(ui.Center).Children(func() {
			head := fmt.Sprintf("对账 · 平台账对比系统账 · 运营对账 %d 天", len(oc.Days))
			ui.Text(c, head).FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
		})
		// 业务日筛选（后端 day 真参数；平台账/运营账都按该日口径）
		ui.Row(c).FillWidth().Wrap().Gap(4).AlignItems(ui.Center).Padding(0, 12, 4, 4).Children(func() {
			cosDateRangeBar(c, p, s.key("reconcile"), &st.day, cosDayPresets(), nil)
			cosClearFiltersLink(c, p, s.key("reconcile-day-clear"), &st.day, nil)
		})
		if st.day.cosListActive() {
			cosLocalFilterNote(c, p, "对账日走后端参数（平台账与运营账都按该业务日口径）。")
		}
		ui.Text(c, "原生对账：支持差异处置、漏单补账预览→待审批、追价催办、申诉草案、月结对账单；写操作仅所有者/运营可用并写审计，只读核对不改账。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 8).Wrap()
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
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
