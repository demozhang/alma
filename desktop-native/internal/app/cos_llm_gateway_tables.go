package app

// LLM 网关用量/账本与平台列表共用表格：平台与租户接口字段只差成本/缓存列，
// 先映射到统一视图再渲染，避免两套卡片文字墙与口径漂移。

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosLlmUsageByView struct {
	Model               string
	Provider            string
	Status              string
	Calls               int
	InputTokens         int
	OutputTokens        int
	CacheReadTokens     int
	CacheWriteTokens    int
	HasCache            bool
	ProviderCostCents   int
	PlatformChargeCents int
	HasProviderCost     bool
}

type cosLlmLedgerView struct {
	Key                 string
	Alias               string
	Model               string
	Provider            string
	Status              string
	InputTokens         int
	OutputTokens        int
	CacheReadTokens     int
	CacheWriteTokens    int
	HasCache            bool
	ProviderCostCents   int
	PlatformChargeCents int
	HasProviderCost     bool
	PriceVersion        string
	BillingEnabled      bool
	LatencyMs           int
	TTFTMs              int
	TraceID             string
	CreatedAt           string
}

func cosPlatformLlmUsageViews(rows []cosPlatformLlmCostBy) []cosLlmUsageByView {
	out := make([]cosLlmUsageByView, 0, len(rows))
	for _, r := range rows {
		out = append(out, cosLlmUsageByView{
			Model: r.Model, Provider: r.Provider, Status: r.Status,
			Calls: r.Calls, InputTokens: r.InputTokens, OutputTokens: r.OutputTokens,
			CacheReadTokens: r.CacheReadTokens, CacheWriteTokens: r.CacheWriteTokens, HasCache: true,
			ProviderCostCents: r.ProviderCostCents, PlatformChargeCents: r.PlatformChargeCents,
			HasProviderCost: true,
		})
	}
	return out
}

func cosTenantLlmUsageViews(rows []cosLlmUsageBy) []cosLlmUsageByView {
	out := make([]cosLlmUsageByView, 0, len(rows))
	for _, r := range rows {
		out = append(out, cosLlmUsageByView{
			Model: r.Model, Provider: r.Provider, Status: r.Status,
			Calls: r.Calls, InputTokens: r.InputTokens, OutputTokens: r.OutputTokens,
			PlatformChargeCents: r.PlatformChargeCents,
		})
	}
	return out
}

func cosPlatformLlmLedgerViews(rows []cosPlatformLlmCostLedgerRow) []cosLlmLedgerView {
	out := make([]cosLlmLedgerView, 0, len(rows))
	for i, r := range rows {
		key := strings.TrimSpace(r.AttemptID)
		if key == "" {
			key = "row-" + strconv.Itoa(i)
		}
		out = append(out, cosLlmLedgerView{
			Key: key, Alias: r.Alias, Model: r.Model, Provider: r.Provider, Status: r.Status,
			InputTokens: r.InputTokens, OutputTokens: r.OutputTokens,
			CacheReadTokens: r.CacheReadTokens, CacheWriteTokens: r.CacheWriteTokens, HasCache: true,
			ProviderCostCents: r.ProviderCostCents, PlatformChargeCents: r.PlatformChargeCents,
			HasProviderCost: true, PriceVersion: r.PriceVersion, BillingEnabled: r.BillingEnabled,
			LatencyMs: r.LatencyMs, TTFTMs: r.TTFTMs, TraceID: r.TraceID, CreatedAt: r.CreatedAt,
		})
	}
	return out
}

func cosTenantLlmLedgerViews(rows []cosLlmLedgerRow) []cosLlmLedgerView {
	out := make([]cosLlmLedgerView, 0, len(rows))
	for i, r := range rows {
		key := strings.TrimSpace(r.AttemptID)
		if key == "" {
			key = "row-" + strconv.Itoa(i)
		}
		out = append(out, cosLlmLedgerView{
			Key: key, Alias: r.Alias, Model: r.Model, Provider: r.Provider, Status: r.Status,
			InputTokens: r.InputTokens, OutputTokens: r.OutputTokens,
			PlatformChargeCents: r.PlatformChargeCents, BillingEnabled: r.BillingEnabled,
			LatencyMs: r.LatencyMs, CreatedAt: r.CreatedAt,
		})
	}
	return out
}

func cosLlmStatusTone(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "confirmed":
		return "green"
	case "estimated", "pending_reconciliation", "ledger_adjustment":
		return "amber"
	default:
		return "default"
	}
}

// cosLlmTableShell 平台 LLM 页统一表格卡：标题行 + 列头/数据行（调用方画）。
func cosLlmTableShell(c *ui.Context, s *cosPanel, p *theme.Palette, key, title, meta string, children func()) {
	ui.Column(c.Key(s.key(key))).FillWidth().Margin(6, 0, 8, 0).Radius(radiusMd).
		Border(1, p.Border.Alpha(0.85)).Background(p.Card).Children(func() {
		ui.Row(c).FillWidth().Padding(8, 12).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1)
			if meta != "" {
				ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			}
		})
		children()
	})
}

func cosLlmTableRow(c *ui.Context, p *theme.Palette, last bool, children func()) {
	row := ui.Row(c).FillWidth().Padding(8, 12).AlignItems(ui.Center).Gap(6)
	if !last {
		row = row.BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.35))
	}
	row.Children(children)
}

func cosLlmSubText(c *ui.Context, p *theme.Palette, text string) ui.Element {
	return ui.Text(c, text).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
}

func cosLlmModelCell(c *ui.Context, p *theme.Palette, model, sub string) {
	ui.Column(c).Grow(1).MinWidth(0).Children(func() {
		ui.Text(c, cosLlmEmptyOrDash(model)).FontSize(textSm).FontWeight(600).
			TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
		if strings.TrimSpace(sub) != "" {
			cosLlmSubText(c, p, sub)
		}
	})
}

func cosLlmStatusCell(c *ui.Context, p *theme.Palette, width float32, status string) {
	ui.Row(c).Shrink(0).Width(width).AlignItems(ui.Center).Children(func() {
		cosOrcaPill(c, p, cosLlmLedgerStatusLabel(status), cosLlmStatusTone(status))
	})
}

func cosLlmUsageByTable(c *ui.Context, p *theme.Palette, rows []cosLlmUsageByView, platform bool) {
	cosUsageTableHead(c, p, func() {
		cosUsageTableH(c, p, "模型").Grow(1).MinWidth(0)
		cosUsageTableH(c, p, "供应商").Shrink(0).Width(72)
		cosUsageTableH(c, p, "状态").Shrink(0).Width(60)
		cosUsageTableH(c, p, "调用").Shrink(0).Width(54).TextAlign(ui.End)
		cosUsageTableH(c, p, "Token 用量").Grow(1).MinWidth(0)
		if platform {
			cosUsageTableH(c, p, "供应商成本").Shrink(0).Width(92).TextAlign(ui.End)
			cosUsageTableH(c, p, "平台收费").Shrink(0).Width(82).TextAlign(ui.End)
		} else {
			cosUsageTableH(c, p, "平台费").Shrink(0).Width(82).TextAlign(ui.End)
		}
	})
	for i, r := range rows {
		r := r
		cosLlmTableRow(c, p, i == len(rows)-1, func() {
			ui.Text(c, cosLlmEmptyOrDash(r.Model)).FontSize(textSm).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			ui.Text(c, cosLlmEmptyOrDash(r.Provider)).FontSize(textXs).TextColor(p.MutedForeground).
				Shrink(0).Width(72).MaxLines(1).Ellipsis("…")
			cosLlmStatusCell(c, p, 60, r.Status)
			ui.Text(c, cosLlmGatewayCountText(r.Calls)).FontSize(textSm).TextColor(p.Foreground).
				Shrink(0).Width(54).TextAlign(ui.End).MaxLines(1)
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, fmt.Sprintf("输入 %s · 输出 %s",
					cosLlmGatewayCountText(r.InputTokens), cosLlmGatewayCountText(r.OutputTokens))).
					FontSize(textSm).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
				if r.HasCache {
					ui.Text(c, fmt.Sprintf("缓存读 %s · 缓存写 %s",
						cosLlmGatewayCountText(r.CacheReadTokens), cosLlmGatewayCountText(r.CacheWriteTokens))).
						FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
				}
			})
			if platform {
				ui.Text(c, cosMoneyCentsText(r.ProviderCostCents)).FontSize(textSm).TextColor(p.Foreground).
					Shrink(0).Width(92).TextAlign(ui.End).MaxLines(1)
				ui.Text(c, cosMoneyCentsText(r.PlatformChargeCents)).FontSize(textSm).TextColor(p.Foreground).
					Shrink(0).Width(82).TextAlign(ui.End).MaxLines(1)
			} else {
				ui.Text(c, cosMoneyCentsText(r.PlatformChargeCents)).FontSize(textSm).TextColor(p.Foreground).
					Shrink(0).Width(82).TextAlign(ui.End).MaxLines(1)
			}
		})
	}
}

func cosLlmLedgerTable(c *ui.Context, p *theme.Palette, rows []cosLlmLedgerView, platform bool) {
	cosUsageTableHead(c, p, func() {
		cosUsageTableH(c, p, "模型").Grow(1).MinWidth(0)
		cosUsageTableH(c, p, "状态").Shrink(0).Width(60)
		cosUsageTableH(c, p, "Token 用量").Grow(1).MinWidth(0)
		if platform {
			cosUsageTableH(c, p, "成本").Shrink(0).Width(140)
			cosUsageTableH(c, p, "计费与追踪").Grow(1).MinWidth(0)
		} else {
			cosUsageTableH(c, p, "平台费").Shrink(0).Width(84).TextAlign(ui.End)
		}
		cosUsageTableH(c, p, "时间").Shrink(0).Width(96).TextAlign(ui.End)
	})
	for i, r := range rows {
		r := r
		cosLlmTableRow(c, p, i == len(rows)-1, func() {
			subParts := make([]string, 0, 2)
			if strings.TrimSpace(r.Alias) != "" {
				subParts = append(subParts, "别名 "+r.Alias)
			}
			if platform && strings.TrimSpace(r.PriceVersion) != "" {
				subParts = append(subParts, "价格版本 "+r.PriceVersion)
			}
			cosLlmModelCell(c, p, r.Model, strings.Join(subParts, " · "))
			cosLlmStatusCell(c, p, 60, r.Status)
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, fmt.Sprintf("输入 %s · 输出 %s",
					cosLlmGatewayCountText(r.InputTokens), cosLlmGatewayCountText(r.OutputTokens))).
					FontSize(textSm).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
				if platform && r.HasCache {
					ui.Text(c, fmt.Sprintf("缓存读 %s · 缓存写 %s",
						cosLlmGatewayCountText(r.CacheReadTokens), cosLlmGatewayCountText(r.CacheWriteTokens))).
						FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
				}
			})
			if platform {
				ui.Column(c).Shrink(0).Width(140).Children(func() {
					ui.Text(c, "供应商成本 "+cosMoneyCentsText(r.ProviderCostCents)).FontSize(textXs).
						TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
					ui.Text(c, "平台收费 "+cosMoneyCentsText(r.PlatformChargeCents)).FontSize(textXs).
						TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
				})
				ui.Column(c).Grow(1).MinWidth(0).Children(func() {
					billing := "计费 仅记账"
					if r.BillingEnabled {
						billing = "计费 开启"
					}
					if r.LatencyMs > 0 {
						billing += " · 耗时 " + strconv.Itoa(r.LatencyMs) + "ms"
					}
					if r.TTFTMs > 0 {
						billing += " · 首字 " + strconv.Itoa(r.TTFTMs) + "ms"
					}
					ui.Text(c, billing).FontSize(textXs).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
					if strings.TrimSpace(r.TraceID) != "" {
						ui.Text(c, "追踪号 "+r.TraceID).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
					}
				})
			} else {
				ui.Text(c, cosMoneyCentsText(r.PlatformChargeCents)).FontSize(textSm).TextColor(p.Foreground).
					Shrink(0).Width(84).TextAlign(ui.End).MaxLines(1)
			}
			when := "—"
			if strings.TrimSpace(r.CreatedAt) != "" {
				when = cosalertsTime(r.CreatedAt)
			}
			ui.Text(c, when).FontSize(textXs).TextColor(p.MutedForeground).
				Shrink(0).Width(96).TextAlign(ui.End).MaxLines(1).Ellipsis("…")
		})
	}
}
