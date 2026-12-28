package app

// 计费（只读原生页，2026-12-29 统一 Web 页面切片 #8，无人车租户专属）。
//
// 数据源（旧控制台「无人车管理 · 计费管理」同源，只读 GET）：
//   GET /v1/tenants/{t}/reconcile/fare-accountability   → 无价/缺价责任分组（车企/运营/商务）
//   GET /v1/tenants/{t}/reconcile/billing-rules/sources → 计费规则只读源（EDIP + prod 旧平台）
//
// 红线：只读；不编辑计费规则（含 EDIP 规则）/不改客户价/不发起索赔；写操作回旧控制台。
// 仅无人车租户显示（随对账数据源可用性裁剪）。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecBilling = "billing"

type cosFareRule struct {
	PendingDays int    `json:"pending_days"`
	StaleDays   int    `json:"stale_days"`
	PerKmCents  int    `json:"per_km_cents"`
	Note        string `json:"note"`
}

type cosFareAging struct {
	Pending int `json:"pending"`
	Recent  int `json:"recent"`
	Stale   int `json:"stale"`
	Unknown int `json:"unknown"`
}

type cosFareSample struct {
	TaskNo       string   `json:"task_no"`
	TaskDate     string   `json:"task_date"`
	Status       string   `json:"status"`
	PlateNo      string   `json:"plate_no"`
	DestSiteName string   `json:"dest_site_name"`
	Km           *float64 `json:"km"`
}

type cosFareGroup struct {
	Duty           string          `json:"duty"`
	OwnerSide      string          `json:"owner_side"`
	Action         string          `json:"action"`
	Basis          string          `json:"basis"`
	Count          int             `json:"count"`
	Km             float64         `json:"km"`
	Aging          cosFareAging    `json:"aging"`
	EstimatedCents *int            `json:"estimated_cents"`
	Samples        []cosFareSample `json:"samples"`
}

type cosFareAccountabilityResp struct {
	AsOf           string         `json:"as_of"`
	Rule           cosFareRule    `json:"rule"`
	NoFareTotal    int            `json:"no_fare_total"`
	KmTotal        float64        `json:"km_total"`
	EstimatedCents *int           `json:"estimated_cents"`
	Groups         []cosFareGroup `json:"groups"`
}

type cosBillingRuleError struct {
	Source string `json:"source"`
	Error  string `json:"error"`
}

type cosBillingSource struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Label string `json:"label"`
	Count int    `json:"count"`
	Error string `json:"error"`
}

type cosBillingSourcesResp struct {
	ReadOnly    bool                  `json:"read_only"`
	GeneratedAt string                `json:"generated_at"`
	Sources     []cosBillingSource    `json:"sources"`
	Errors      []cosBillingRuleError `json:"errors"`
	Total       int                   `json:"total"`
}

type cosBillingData struct {
	Fare    *cosFareAccountabilityResp
	Sources *cosBillingSourcesResp
}

// ---- 拉取 ----

func (c *cosClient) cosBillingDataFor(tenant string) (*cosBillingData, error) {
	fb, err := c.cosTenantGetBytesFor(tenant, "/reconcile/fare-accountability")
	if err != nil {
		return nil, err
	}
	fare, err := cosDecodeSource[cosFareAccountabilityResp](fb)
	if err != nil {
		return nil, err
	}
	sb, err := c.cosTenantGetBytesFor(tenant, "/reconcile/billing-rules/sources")
	if err != nil {
		return nil, err
	}
	src, err := cosDecodeSource[cosBillingSourcesResp](sb)
	if err != nil {
		return nil, err
	}
	return &cosBillingData{Fare: &fare, Sources: &src}, nil
}

// ---- 纯函数（测试靶）----

func cosFareDutyLabel(duty string) string {
	switch strings.TrimSpace(duty) {
	case "carrier_unmetered":
		return "车企未计费（无价、有里程、有时长）"
	case "incomplete_trace":
		return "数据不全（无价、有里程、无时长）"
	case "no_distance":
		return "无里程（无价、里程≤0）"
	case "carrier_zero":
		return "车企显式 0 元"
	default:
		return strings.TrimSpace(duty)
	}
}

func cosFareOwnerLabel(owner string) string {
	switch strings.TrimSpace(owner) {
	case "carrier":
		return "车企"
	case "ops":
		return "运营"
	case "business":
		return "商务"
	default:
		return strings.TrimSpace(owner)
	}
}

func cosFareKmText(km float64) string {
	return fmt.Sprintf("%.1f km", km)
}

func cosFareEstimateText(cents *int) string {
	if cents == nil {
		return "—"
	}
	return cosMoneyCentsText(*cents)
}

func cosFareAgingText(a cosFareAging) string {
	return fmt.Sprintf("待处理 %d · 近期 %d · 超期 %d · 未知 %d", a.Pending, a.Recent, a.Stale, a.Unknown)
}

func cosFareSampleLine(sp cosFareSample) string {
	parts := make([]string, 0, 5)
	if s := strings.TrimSpace(sp.TaskNo); s != "" {
		parts = append(parts, s)
	}
	if s := strings.TrimSpace(sp.TaskDate); s != "" {
		parts = append(parts, s)
	}
	if s := strings.TrimSpace(sp.PlateNo); s != "" {
		parts = append(parts, s)
	}
	if s := strings.TrimSpace(sp.DestSiteName); s != "" {
		parts = append(parts, "→ "+s)
	}
	if sp.Km != nil {
		parts = append(parts, fmt.Sprintf("%.1f km", *sp.Km))
	}
	return strings.Join(parts, " · ")
}

func cosBillingSourceSummary(s cosBillingSource) string {
	label := strings.TrimSpace(s.Label)
	if label == "" {
		label = strings.TrimSpace(s.ID)
	}
	if label == "" {
		label = "未命名来源"
	}
	if e := strings.TrimSpace(s.Error); e != "" {
		return fmt.Sprintf("%s · 读取失败：%s", label, e)
	}
	return fmt.Sprintf("%s · %d 条", label, s.Count)
}

// ---- 状态与拉取 ----

type cosbillingState struct {
	tenant   string
	fetching bool
	loading  bool
	err      string
	data     *cosBillingData
}

var cosbillingSt *cosbillingState

func cosbillingGetState() *cosbillingState {
	if cosbillingSt == nil {
		cosbillingSt = &cosbillingState{}
	}
	return cosbillingSt
}

func (a *App) cosbillingEnsure(s *cosPanel) {
	st := cosbillingGetState()
	cur, _ := s.client.tenantInfo()
	if st.fetching || st.loading {
		return
	}
	if st.data != nil && st.err == "" && st.tenant == cur {
		return
	}
	a.cosbillingFetch(s)
}

func (a *App) cosbillingFetch(s *cosPanel) {
	st := cosbillingGetState()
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
		data, err := cosFetchRetry2(func() (*cosBillingData, error) { return s.client.cosBillingDataFor(cur) })
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.fetching, st.loading = false, false })
			return
		}
		a.cosMutateState(s, func() {
			st.fetching, st.loading = false, false
			if err != nil {
				st.tenant, st.err, st.data = cur, err.Error(), nil
				return
			}
			st.tenant, st.data, st.err = cur, data, ""
		})
	}()
}

// ---- 视图 ----

func (a *App) cosbillingContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosbillingGetState()
	cur, _ := s.client.tenantInfo()
	if !st.fetching && (st.tenant != cur || (st.data == nil && st.err == "")) {
		a.cosbillingFetch(s)
	}
	if st.tenant == cur && st.err != "" {
		ui.Column(c).Children(func() {
			cosErrLine(c, p, st.err)
			ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
				ui.Button(c, "重试").Key(s.key("billing-retry")).Shrink(0).OnClick(func() { a.cosbillingFetch(s) })
			})
		})
		return
	}
	if st.data == nil || st.tenant != cur || st.data.Fare == nil || st.data.Sources == nil {
		cosLoadingLine(c, p)
		return
	}
	fare, bs := st.data.Fare, st.data.Sources
	ui.Column(c.Key("cos-billing")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 12).AlignItems(ui.Center).Children(func() {
			head := fmt.Sprintf("计费 · 无价责任 %d 组", len(fare.Groups))
			if bs.Total > 0 {
				head += fmt.Sprintf(" · 规则源 %d 条", bs.Total)
			}
			ui.Text(c, head).FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
			if cosRoleCanManageConsole(s) {
				ui.Button(c, "控制台管理").Key(s.key("billing-console")).Shrink(0).
					OnClick(func() { a.OpenCosConsoleWindow() })
			}
		})
		ui.Text(c, "只读：编辑计费规则（含 EDIP 定价）/客户计费/发起索赔请到旧控制台「计费管理」办理；本页只展示无价责任与规则源。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 8).Wrap()
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				// 一、无价/缺价责任汇总
				ui.Text(c, "无价/缺价责任（fare 为空或 0）").FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 0)
				ui.Column(c.Key("cos-billing-fare-summary")).FillWidth().Padding(10).Margin(0, 0, 8, 0).
					Radius(radiusSm).Border(1, p.Border).Children(func() {
					ui.Text(c, fmt.Sprintf("截至 %s · 无价趟次 %d · 里程 %s · 估算金额 %s",
						orDash(strings.TrimSpace(fare.AsOf)), fare.NoFareTotal, cosFareKmText(fare.KmTotal), cosFareEstimateText(fare.EstimatedCents))).
						FontSize(textXs).TextColor(p.Foreground).FontWeight(600).Wrap()
					rule := fmt.Sprintf("口径：待处理 %d 天 · 超期 %d 天 · 参考单价 %d 分/km",
						fare.Rule.PendingDays, fare.Rule.StaleDays, fare.Rule.PerKmCents)
					ui.Text(c, rule).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
					if note := strings.TrimSpace(fare.Rule.Note); note != "" {
						ui.Text(c, note).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
					}
				})
				if len(fare.Groups) == 0 {
					ui.Text(c, "当前没有无价/缺价分组。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
				}
				for _, g := range fare.Groups {
					a.cosBillingFareGroup(c, p, g)
				}
				// 二、计费规则只读源
				ui.Text(c, "计费规则只读源（EDIP 定价规则 + prod 旧平台）").FontSize(textXs).TextColor(p.MutedForeground).Margin(10, 0, 4, 0)
				ui.Column(c.Key("cos-billing-sources")).FillWidth().Padding(10).Margin(0, 0, 8, 0).
					Radius(radiusSm).Border(1, p.Border).Children(func() {
					head := fmt.Sprintf("规则源 %d 个 · 共 %d 条", len(bs.Sources), bs.Total)
					if ts := strings.TrimSpace(bs.GeneratedAt); ts != "" {
						head += " · 生成于 " + cosalertsTime(ts)
					}
					ui.Text(c, head).FontSize(textXs).TextColor(p.Foreground).FontWeight(600).Wrap()
					if len(bs.Sources) == 0 && len(bs.Errors) == 0 {
						ui.Text(c, "暂无可读计费规则源。").FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
					}
					for _, src := range bs.Sources {
						ui.Text(c, "· "+cosBillingSourceSummary(src)).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
					}
					if len(bs.Errors) > 0 {
						ui.Text(c, "读取失败/未配置的来源（如实展示，不编数据）：").FontSize(textXs).TextColor(cvIndAmber(p)).Margin(5, 0, 0, 0)
						for _, e := range bs.Errors {
							srcName := strings.TrimSpace(e.Source)
							if srcName == "" {
								srcName = "未知来源"
							}
							ui.Text(c, fmt.Sprintf("· %s：%s", srcName, strings.TrimSpace(e.Error))).FontSize(textXs).
								TextColor(cvIndAmber(p)).Margin(2, 0, 0, 0).Wrap()
						}
					}
					ui.Text(c, "规则明细/编辑在旧控制台「计费管理」；本页不展示/修改规则原文。").
						FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
				})
			})
		})
	})
}

func (a *App) cosBillingFareGroup(c *ui.Context, p *theme.Palette, g cosFareGroup) {
	ui.Column(c.Key("cos-billing-fare-"+g.Duty)).FillWidth().Padding(9).Margin(0, 0, 6, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, cosFareDutyLabel(g.Duty)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if owner := cosFareOwnerLabel(g.OwnerSide); owner != "" {
				g2Badge(c, "责任 "+owner, p.MutedForeground, ui.Color{}, p.Border)
			}
			if g.OwnerSide == "carrier" || g.OwnerSide == "ops" || g.OwnerSide == "business" {
				// 责任已标；不重复
			}
		})
		ui.Text(c, fmt.Sprintf("%d 趟 · %s · 估算 %s", g.Count, cosFareKmText(g.Km), cosFareEstimateText(g.EstimatedCents))).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
		ui.Text(c, "账龄："+cosFareAgingText(g.Aging)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		if basis := strings.TrimSpace(g.Basis); basis != "" {
			ui.Text(c, "依据："+basis).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		if action := strings.TrimSpace(g.Action); action != "" {
			ui.Text(c, "处理建议："+action).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		for i, sp := range g.Samples {
			if i >= 3 {
				break
			}
			if line := cosFareSampleLine(sp); line != "" {
				ui.Text(c, "· "+line).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
		}
	})
}
