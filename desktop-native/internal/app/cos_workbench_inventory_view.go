package app

// 统一工作台 · 库存（table 模板，2026-12-30）：
// 标题带（库存 / 库存余额·库存流水·负库存核账 / 数据截至 / 真实筛选摘要）
// → 一句话摘要（来自真实 summary，缺汇总如实写，不补 0）
// → 建议 ≤3（只从真实负库存/阈值触发/分类计数得出，可点击切真实筛选定位）
// → 工具栏（真实 risk / movement_type / 核账分类 chips + 核账真实搜索）
// → 高密度表（只显示接口已有列）+ 右侧当前对象详情（流水/来源/核账证据）。
//
// 复用 cos_inventory.go 既有 state / loader / 筛选 / 详情口径，不新增写口、不补 0；
// 渲染只用本帧快照（data/rows/recData/recRows），因为 chip 点击会在构建中途清空
// st.data/st.rows（旧库存页崩溃修复同款防护，别引回 WASM 空指针）。
// 无人车租户仍走旧 cosInventoryContent（cos_sections.go 分支）。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosWBISelState struct {
	tenant string
	view   string
	id     string
}

var cosWBISel cosWBISelState

// ---- 暖白视觉 token（对齐 2026-12-30 原型；深色沿用主题 token）----

func cosWBIBg(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.Background
	}
	return ui.Hex("#f3f2ee")
}

func cosWBICard(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.Card
	}
	return ui.Hex("#ffffff")
}

func cosWBILine(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.Border
	}
	return ui.Hex("#e7e5df")
}

func cosWBILineSoft(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.Border
	}
	return ui.Hex("#efeee9")
}

func cosWBIInk(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.Foreground
	}
	return ui.Hex("#1c1c1a")
}

func cosWBIMuted(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.MutedForeground
	}
	return ui.Hex("#74746e")
}

func cosWBIFaint(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.MutedForeground
	}
	return ui.Hex("#a6a69f")
}

func cosWBIRowSel(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.Primary.Alpha(0.18)
	}
	return ui.Hex("#fff7ed")
}

func cosWBIRowHover(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.Muted.Alpha(0.5)
	}
	return ui.Hex("#faf9f6")
}

func cosWBIPaneBg(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.Card
	}
	return ui.Hex("#fbfbf9")
}

func cosWBIEvidenceBg(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.Muted.Alpha(0.35)
	}
	return ui.Hex("#f7f6f2")
}

func cosWBITone(tone string) (fg, bg ui.Color) {
	switch tone {
	case "red":
		return ui.Hex("#b42318"), ui.Hex("#fde8e6")
	case "amber":
		return ui.Hex("#9a6700"), ui.Hex("#fff4d6")
	case "green":
		return ui.Hex("#1c7c4a"), ui.Hex("#e7f6ed")
	case "blue":
		return ui.Hex("#355ba5"), ui.Hex("#eef3ff")
	default:
		return ui.Hex("#74746e"), ui.Hex("#f2f1ed")
	}
}

func cosWBIPill(c *ui.Context, p *theme.Palette, text, tone string) ui.Element {
	fg, bg := cosOrcaTone(p, tone)
	return ui.Text(c, text).FontSize(10.5).FontWeight(600).TextColor(fg).Padding(1, 5).Radius(4).
		Background(bg).Shrink(0).MaxLines(1)
}

// ---- 真实数据摘要（纯函数，测试靶）----

func cosWBIAsOf(view string, data *cosInvResp, rec *cosInvRecResp) string {
	if view == "reconcile" && rec != nil {
		if v := strings.TrimSpace(rec.Summary.SnapshotMax); v != "" {
			return v
		}
		if v := strings.TrimSpace(rec.GeneratedAt); v != "" {
			return cosalertsTime(v)
		}
	}
	if data != nil {
		if v := strings.TrimSpace(data.Summary.Balance.SnapshotMax); v != "" {
			return v
		}
		if v := strings.TrimSpace(data.GeneratedAt); v != "" {
			return cosalertsTime(v)
		}
	}
	return ""
}

func cosWBIRiskLabel(risk string) string {
	switch risk {
	case "negative":
		return "负库存"
	case "threshold_breach":
		return "阈值触发"
	case "low":
		return "低库存（非负）"
	case "zero":
		return "零库存"
	case "no_threshold":
		return "有货未设阈值"
	case "normal":
		return "正常"
	}
	return "全部"
}

func cosWBIMovementLabel(mtype string) string {
	switch mtype {
	case "INBOUND":
		return "入库"
	case "OUTBOUND":
		return "其他出库"
	case "PICKING_OUT":
		return "拣货出库"
	case "ADJUSTMENT":
		return "库存调整"
	}
	return "全部"
}

func cosWBIFilterSummary(view, risk, mtype, recCategory, recQ string, rec *cosInvRecResp) string {
	switch view {
	case "balance":
		return "筛选：" + cosWBIRiskLabel(risk)
	case "movement":
		return "筛选：" + cosWBIMovementLabel(mtype)
	case "reconcile":
		label := "全部"
		if strings.TrimSpace(recCategory) != "" {
			label = recCategory
			if rec != nil {
				cats := rec.Summary.Categories
				if len(cats) == 0 {
					cats = rec.Categories
				}
				for _, cat := range cats {
					if cat.Code == recCategory {
						label = cat.Label
						break
					}
				}
			}
		}
		if q := strings.TrimSpace(recQ); q != "" {
			return "筛选：" + label + " · 搜索 " + q
		}
		return "筛选：" + label
	}
	return "筛选：全部"
}

func cosWBIBalanceSummaryPresent(bal cosInvBalanceSummary) bool {
	if bal.Total > 0 || bal.SkuCount > 0 || bal.SpecCount > 0 || bal.WarehouseCount > 0 ||
		bal.UnitCount > 0 || bal.ThresholdSet > 0 || bal.ThresholdBreach > 0 ||
		bal.LowNonnegative > 0 || bal.Negative > 0 || bal.ZeroQuantityRows > 0 ||
		bal.PositiveRows > 0 || len(bal.RiskCounts) > 0 || strings.TrimSpace(bal.SnapshotMax) != "" {
		return true
	}
	return false
}

func cosWBIRecSummaryPresent(rec cosInvRecResp) bool {
	sum := rec.Summary
	if sum.Negative > 0 || sum.ThresholdNegative > 0 || len(sum.Categories) > 0 ||
		len(sum.CategoryCounts) > 0 || len(sum.NegativeQtyByUnit) > 0 ||
		strings.TrimSpace(sum.SnapshotMax) != "" || sum.Movements.Total > 0 ||
		len(rec.Categories) > 0 || len(rec.Rows) > 0 || strings.TrimSpace(rec.GeneratedAt) != "" {
		return true
	}
	return false
}

// cosWBIHeadline 一句话摘要：只用真实 summary；缺汇总/无数据如实说「暂无」，不补 0。
func cosWBIHeadline(view string, data *cosInvResp, rec *cosInvRecResp, loading bool, errText string) string {
	targetNil := data == nil
	if view == "reconcile" {
		targetNil = rec == nil
	}
	if errText != "" && targetNil {
		return "库存读取失败，暂无摘要。"
	}
	if targetNil {
		if loading {
			return "库存加载中…"
		}
		return "暂无库存数据。"
	}
	switch view {
	case "balance":
		bal := data.Summary.Balance
		if !cosWBIBalanceSummaryPresent(bal) {
			return "暂无库存余额汇总。"
		}
		return fmt.Sprintf("库存余额 %d 行：负库存 %d 行、阈值触发 %d 行（非负低库存 %d）；%d 个 SKU · %d 仓 · %d 单位。",
			bal.Total, bal.Negative, bal.ThresholdBreach, bal.LowNonnegative,
			bal.SkuCount, bal.WarehouseCount, bal.UnitCount)
	case "movement":
		if data.Summary.Movement == nil {
			return "暂无流水汇总。"
		}
		mv := *data.Summary.Movement
		return fmt.Sprintf("库存流水 %d 条（%s ~ %s）：入库 %d · 其他出库 %d · 拣货出库 %d · 库存调整 %d；缺来源单号 %d 条。",
			mv.Total, orDash(mv.DateMin), orDash(mv.DateMax),
			cosInvTypeCount(mv.ByType, "INBOUND"), cosInvTypeCount(mv.ByType, "OUTBOUND"),
			cosInvTypeCount(mv.ByType, "PICKING_OUT"), cosInvTypeCount(mv.ByType, "ADJUSTMENT"),
			mv.MissingSourceNo)
	case "reconcile":
		if !cosWBIRecSummaryPresent(*rec) {
			return "暂无负库存核账汇总。"
		}
		sum := rec.Summary
		cats := sum.Categories
		if len(cats) == 0 {
			cats = rec.Categories
		}
		head := fmt.Sprintf("负库存 %d 行（阈值负库存 %d 行）", sum.Negative, sum.ThresholdNegative)
		var parts []string
		for _, cat := range cats {
			if cat.Count > 0 {
				parts = append(parts, fmt.Sprintf("%s %d", cat.Label, cat.Count))
			}
		}
		if len(parts) > 0 {
			head += "：" + strings.Join(parts, " · ")
		}
		return head + "。"
	}
	return "暂无库存摘要。"
}

type cosWBISug struct {
	text   string
	label  string
	onPick func()
}

func (a *App) cosWBISuggestions(s *cosPanel, view string, data *cosInvResp, rec *cosInvRecResp) []cosWBISug {
	out := make([]cosWBISug, 0, 3)
	switch view {
	case "balance":
		if data == nil {
			return out
		}
		bal := data.Summary.Balance
		if bal.Negative > 0 {
			out = append(out, cosWBISug{
				text:  fmt.Sprintf("负库存 %d 行，先核账（不自动补货）", bal.Negative),
				label: "看负库存",
				onPick: func() {
					cosWBISel.id = ""
					a.cosInventorySetRisk(s, "negative")
				},
			})
		}
		if bal.ThresholdBreach > 0 {
			out = append(out, cosWBISug{
				text: fmt.Sprintf("阈值触发 %d 行（非负低库存 %d + 负库存中已设阈值 %d）",
					bal.ThresholdBreach, bal.LowNonnegative, bal.ThresholdBreach-bal.LowNonnegative),
				label: "看阈值触发",
				onPick: func() {
					cosWBISel.id = ""
					a.cosInventorySetRisk(s, "threshold_breach")
				},
			})
		}
		if bal.LowNonnegative > 0 {
			out = append(out, cosWBISug{
				text:  fmt.Sprintf("非负低库存 %d 行", bal.LowNonnegative),
				label: "看低库存",
				onPick: func() {
					cosWBISel.id = ""
					a.cosInventorySetRisk(s, "low")
				},
			})
		}
	case "reconcile":
		if rec == nil {
			return out
		}
		cats := rec.Summary.Categories
		if len(cats) == 0 {
			cats = rec.Categories
		}
		for _, cat := range cats {
			if cat.Count <= 0 || len(out) >= 3 {
				continue
			}
			cat := cat
			out = append(out, cosWBISug{
				text:  cat.Label + " " + itoa(cat.Count) + " 行 · " + cosInvRecCategoryHint(cat.Code),
				label: "看 " + cat.Label,
				onPick: func() {
					cosWBISel.id = ""
					a.cosInventorySetRecCategory(s, cat.Code)
				},
			})
		}
	}
	return out
}

func cosWBISuggestionEmptyText(view string, data *cosInvResp, rec *cosInvRecResp, loading bool, errText string) string {
	targetNil := data == nil
	if view == "reconcile" {
		targetNil = rec == nil
	}
	if errText != "" && targetNil {
		return "数据读取失败，暂无建议（不编）。"
	}
	if targetNil {
		if loading {
			return "加载中，暂无建议。"
		}
		return "暂无建议。"
	}
	switch view {
	case "balance":
		return "当前没有负库存或阈值触发可给建议（不编）。"
	case "reconcile":
		return "当前没有负库存分类可给建议（不编）。"
	}
	return "当前视图没有可直接定位的异常筛选（不编）。"
}

// cosWBIChip 真实筛选 chip（新按钮统一走 mgBtn）。
func cosWBIChip(c *ui.Context, s *cosPanel, p *theme.Palette, key, label string, active bool, onPick func()) {
	v := btnOutlineSm
	if active {
		v = btnPrimary
	}
	if mgBtn(c.Key(s.key("wbi-"+key)), p, btnOpt{V: v, Sm: true, Label: label}).Shrink(0).Clicked() {
		onPick()
	}
}

// ---- 视图（Orca 统一格式：标题带 + 工具栏 + 通栏列表；点行进入详情页） ----

func cosWBIDetailBody(c *ui.Context, p *theme.Palette, s *cosPanel, a *App, view string, data *cosInvResp,
	recData *cosInvRecResp, rows []cosInvRow, recRows []cosInvRecRow, selectedID string) {
	switch view {
	case "balance":
		r := cosWBIByID(rows, selectedID)
		if r == nil {
			ui.Text(c, "所选行不在当前筛选结果中（可能已被筛选或分页移出）。").FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			return
		}
		a.cosWBIBalanceDetail(c, p, *r, data)
	case "movement":
		r := cosWBIByID(rows, selectedID)
		if r == nil {
			ui.Text(c, "所选行不在当前筛选结果中（可能已被筛选或分页移出）。").FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			return
		}
		a.cosWBIMovementDetail(c, p, *r)
	case "reconcile":
		r := cosWBIRecByID(recRows, selectedID)
		if r == nil {
			ui.Text(c, "所选行不在当前筛选结果中（可能已被筛选或分页移出）。").FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			return
		}
		a.cosWBIRecDetail(c, p, *r, recData)
	default:
		ui.Text(c, "暂无可用详情。").FontSize(textXs).TextColor(p.MutedForeground)
	}
}

func cosWBIDetailTitle(view string, data *cosInvResp, recData *cosInvRecResp, rows []cosInvRow, recRows []cosInvRecRow, id string) string {
	switch view {
	case "balance", "movement":
		if r := cosWBIByID(rows, id); r != nil {
			if v := strings.TrimSpace(cosStrField(r.Fields, "goods_name")); v != "" {
				return v
			}
			if v := strings.TrimSpace(cosStrField(r.Fields, "sku_code")); v != "" {
				return v
			}
		}
	case "reconcile":
		if r := cosWBIRecByID(recRows, id); r != nil {
			if v := strings.TrimSpace(r.GoodsName); v != "" {
				return v
			}
		}
	}
	return "库存详情"
}

func (a *App) cosWorkbenchInventoryView(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s == nil || s.client == nil {
		return
	}
	a.cosInventoryEnsure(s)
	st := cosInventoryGet()
	view := st.view
	risk := st.risk
	mtype := st.mtype
	recCategory := st.recCategory
	recQ := st.recQ
	qInput := st.qInput
	reason := st.reason
	warehouse := st.warehouse
	data := st.data
	rows := append([]cosInvRow(nil), st.rows...)
	recData := st.recData
	recRows := append([]cosInvRecRow(nil), st.recRows...)
	loading := st.loading
	moreLoading := st.moreLoading
	errText := st.err
	moreErr := st.moreErr
	cur, _ := s.client.tenantInfo()
	if cosWBISel.tenant != cur || cosWBISel.view != view {
		cosWBISel.tenant, cosWBISel.view, cosWBISel.id = cur, view, ""
	}
	tabs := []cosIATab{{"balance", "库存余额"}, {"movement", "库存流水"}, {"reconcile", "负库存核账"}}
	selID := cosWBISel.id

	// 详情页（同页切换，标题带出现返回；不再列表+右栏并排）。
	if selID != "" {
		title := cosWBIDetailTitle(view, data, recData, rows, recRows, selID)
		curTab := map[string]string{"balance": "库存余额", "movement": "库存流水", "reconcile": "负库存核账"}[view]
		ui.Column(c.Key("cos-wbi")).Grow(1).MinHeight(0).FillWidth().Background(p.Background).Children(func() {
			cosOrcaHeader(c, s, p, "wbi", title, curTab, "← 库存", func() {
				cosWBISel.id = ""
			}, nil, "", nil, func() {
				if !cosWBEmbeddedModule {
					if mgBtn(c.Key(s.key("wbi-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
						a.cosInventoryRefresh(s)
					}
				}
			})
			ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Padding(12, 24, 24, 24).Selectable().Children(func() {
					cosWBIDetailBody(c, p, s, a, view, data, recData, rows, recRows, selID)
				})
			})
		})
		return
	}

	ui.Column(c.Key("cos-wbi")).Grow(1).MinHeight(0).FillWidth().Background(p.Background).Children(func() {
		cosOrcaHeader(c, s, p, "wbi", "库存", "数据截至 "+orDash(cosWBIAsOf(view, data, recData)), "", nil, tabs, view, func(id string) {
			if view != id {
				cosWBISel.id = ""
				a.cosInventorySetView(s, id)
			}
		}, func() {
			if !cosWBEmbeddedModule {
				if mgBtn(c.Key(s.key("wbi-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
					a.cosInventoryRefresh(s)
				}
			}
		})
		// 工具栏（2027-01-02 Orca 化）：风险/类型/分类选项收进带当前值的下拉（7 个 tab 在
		// 720–900 右栏会被搜索框挤出可视区）；仓库/原因/日期收进「筛选」按钮，默认不铺
		// 多行 chip。选项、计数、真实请求参数一个不少。
		cosOrcaToolbar(c, p, func() {
			switch view {
			case "balance":
				bal := cosInvBalanceSummary{}
				has := false
				if data != nil {
					bal = data.Summary.Balance
					has = cosWBIBalanceSummaryPresent(bal)
				}
				chips := []struct {
					code, label string
					count       int
				}{
					{"", "全部", bal.Total},
					{"negative", "负库存", bal.Negative},
					{"threshold_breach", "阈值触发", bal.ThresholdBreach},
					{"low", "低库存（非负）", bal.LowNonnegative},
					{"zero", "零库存", bal.RiskCounts["zero"]},
					{"no_threshold", "有货未设阈值", bal.RiskCounts["no_threshold"]},
					{"normal", "正常", bal.RiskCounts["normal"]},
				}
				labels := make([]string, len(chips))
				cur := chips[0].label
				for i, ch := range chips {
					label := ch.label
					if ch.code == "zero" || ch.code == "no_threshold" || ch.code == "normal" {
						if v, ok := bal.RiskCounts[ch.code]; ok && has {
							label += " " + itoa(v)
						}
					} else if has {
						label += " " + itoa(ch.count)
					}
					labels[i] = label
					if risk == ch.code {
						cur = label
					}
				}
				cosWBOrcaSelect(c, p, "风险："+cur, func(m *ui.Menu) {
					for i, ch := range chips {
						ch, label := ch, labels[i]
						if m.Item(label).Radio(risk == ch.code).Chosen() {
							if risk != ch.code {
								cosWBISel.id = ""
								a.cosInventorySetRisk(s, ch.code)
							}
						}
					}
				})
			case "movement":
				var mv *cosInvMovementSummary
				if data != nil {
					mv = data.Summary.Movement
				}
				chips := []struct{ code, label string }{
					{"", "全部"}, {"INBOUND", "入库"}, {"OUTBOUND", "其他出库"}, {"PICKING_OUT", "拣货出库"}, {"ADJUSTMENT", "库存调整"},
				}
				labels := make([]string, len(chips))
				cur := chips[0].label
				for i, ch := range chips {
					label := ch.label
					if mv != nil {
						cnt := mv.Total
						if ch.code != "" {
							cnt = cosInvTypeCount(mv.ByType, ch.code)
						}
						label += " " + itoa(cnt)
					}
					labels[i] = label
					if mtype == ch.code {
						cur = label
					}
				}
				cosWBOrcaSelect(c, p, "类型："+cur, func(m *ui.Menu) {
					for i, ch := range chips {
						ch, label := ch, labels[i]
						if m.Item(label).Radio(mtype == ch.code).Chosen() {
							if mtype != ch.code {
								cosWBISel.id = ""
								a.cosInventorySetType(s, ch.code)
							}
						}
					}
				})
			case "reconcile":
				sum := cosInvRecSummary{}
				cats := []cosInvRecCategory{}
				has := false
				if recData != nil {
					sum = recData.Summary
					cats = sum.Categories
					if len(cats) == 0 {
						cats = recData.Categories
					}
					has = cosWBIRecSummaryPresent(*recData)
				}
				allLabel := "全部"
				if has {
					allLabel += " " + itoa(sum.Negative)
				}
				cur := allLabel
				if recCategory != "" {
					for _, cat := range cats {
						if cat.Code == recCategory {
							cur = cat.Label + " " + itoa(cat.Count)
							break
						}
					}
				}
				cosWBOrcaSelect(c, p, "分类："+cur, func(m *ui.Menu) {
					if m.Item(allLabel).Radio(recCategory == "").Chosen() {
						if recCategory != "" {
							cosWBISel.id = ""
							a.cosInventorySetRecCategory(s, "")
						}
					}
					for _, cat := range cats {
						cat := cat
						label := cat.Label + " " + itoa(cat.Count)
						if m.Item(label).Radio(recCategory == cat.Code).Chosen() {
							if recCategory != cat.Code {
								cosWBISel.id = ""
								a.cosInventorySetRecCategory(s, cat.Code)
							}
						}
					}
				})
			}
		}, func() {
			if view != "reconcile" {
				in := ui.TextInput(c.Key(s.key("wbi-q")), &st.qInput).Width(200).Height(28).Radius(6).
					Border(1, p.Input).Background(p.Background).Padding(0, 8).
					Placeholder("搜商品 / SKU / 单号 / 原因 / 仓库")
				in.OnTextKey(func(k ui.TextKey) bool {
					if k.Composing() {
						return false
					}
					if kbSFormat(k.Mods, k.Key) != "Enter" {
						return false
					}
					if text := strings.TrimSpace(k.Text()); text != "" {
						st.qInput = text
					}
					a.cosInventoryApplyFilters(s)
					return true
				})
				if in.Submitted() {
					a.cosInventoryApplyFilters(s)
				}
				if mgBtn(c.Key(s.key("wbi-q-search")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "搜索"}).Shrink(0).Clicked() {
					a.cosInventoryApplyFilters(s)
				}
				fltLabel := "筛选"
				if n := cosWBIFiltersActive(st, view); n > 0 {
					fltLabel = fmt.Sprintf("筛选 · %d", n)
				}
				if mgBtn(c.Key(s.key("wbi-filters")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: fltLabel}).Shrink(0).Clicked() {
					cosWBOrcaSt.invFiltersOpen = !cosWBOrcaSt.invFiltersOpen
				}
				if strings.TrimSpace(qInput) != "" {
					if mgBtn(c.Key(s.key("wbi-q-clear")), p, btnOpt{V: btnGhost, Sm: true, Label: "清除搜索"}).Shrink(0).Clicked() {
						st.qInput = ""
						a.cosInventoryApplyFilters(s)
					}
				}
				return
			}
			in := ui.TextInput(c.Key(s.key("wbi-rec-q")), &st.recQInput).Width(200).Height(28).Radius(6).
				Border(1, p.Input).Background(p.Background).Padding(0, 8).
				Placeholder("搜商品 / SKU / 余额 ID")
			in.OnTextKey(func(k ui.TextKey) bool {
				if k.Composing() {
					return false
				}
				if kbSFormat(k.Mods, k.Key) != "Enter" {
					return false
				}
				if text := strings.TrimSpace(k.Text()); text != "" {
					st.recQInput = text
				}
				cosWBISel.id = ""
				a.cosInventorySetRecSearch(s)
				return true
			})
			if mgBtn(c.Key(s.key("wbi-rec-search")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "搜索"}).Shrink(0).Clicked() {
				cosWBISel.id = ""
				a.cosInventorySetRecSearch(s)
			}
			if strings.TrimSpace(st.recQ) != "" {
				if mgBtn(c.Key(s.key("wbi-rec-clear")), p, btnOpt{V: btnGhost, Sm: true, Label: "清除"}).Shrink(0).Clicked() {
					cosWBISel.id = ""
					st.recQInput = ""
					a.cosInventorySetRecSearch(s)
				}
			}
		})
		if (view == "balance" || view == "movement") && cosWBOrcaSt.invFiltersOpen {
			// 第二行（默认收起，点工具栏「筛选」展开）：真实仓库/原因/日期筛选
			// （后端 /inventory 已支持；余额无 reason/日期）。
			ui.Row(c).FillWidth().Shrink(0).Padding(4, 24, 4, 24).AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
				var whs []string
				if data != nil {
					if view == "balance" {
						whs = data.Summary.Balance.Warehouses
					} else if data.Summary.Movement != nil {
						whs = data.Summary.Movement.Warehouses
					}
				}
				if len(whs) > 0 {
					ui.Text(c, "仓库").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
					cosOrcaChip(c, s, p, "wbi-wh-all", "全部", warehouse == "", func() {
						st.warehouse = ""
						a.cosInventoryApplyFilters(s)
					})
					for i, wh := range whs {
						wh := wh
						cosOrcaChip(c, s, p, "wbi-wh-"+itoa(i), wh, warehouse == wh, func() {
							st.warehouse = wh
							a.cosInventoryApplyFilters(s)
						})
					}
				}
				if view == "movement" && data != nil && data.Summary.Movement != nil {
					ui.Text(c, "原因").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
					cosOrcaChip(c, s, p, "wbi-reason-all", "全部", reason == "", func() {
						st.reason = ""
						a.cosInventoryApplyFilters(s)
					})
					shown := 0
					for i, rs := range data.Summary.Movement.ByReason {
						if shown >= 8 {
							break
						}
						rs := rs
						shown++
						code := strings.TrimSpace(rs.Code)
						label := strings.TrimSpace(rs.Label)
						if label == "" {
							label = orDash(code)
						}
						label += " " + itoa(rs.Count)
						cosOrcaChip(c, s, p, "wbi-reason-"+itoa(i), label, reason == code, func() {
							st.reason = code
							a.cosInventoryApplyFilters(s)
						})
					}
					dfPrev, dfSeen := cosListTextPrev[&st.dateFrom]
					ui.Box(c).Width(108).Shrink(0).Children(func() {
						ui.TextInput(c.Key(s.key("wbi-df")), &st.dateFrom).Height(28).Radius(6).
							Border(1, p.Input).Background(p.Background).Padding(0, 8).Placeholder("日期起").
							Label("日期起")
					})
					if dfSeen && dfPrev != st.dateFrom {
						cosListTextPrev[&st.dateFrom] = st.dateFrom
						if cosInventoryDatesOK(st) {
							a.cosInventoryApplyFilters(s)
						}
					} else if !dfSeen {
						cosListTextPrev[&st.dateFrom] = st.dateFrom
					}
					dtPrev, dtSeen := cosListTextPrev[&st.dateTo]
					ui.Box(c).Width(108).Shrink(0).Children(func() {
						ui.TextInput(c.Key(s.key("wbi-dt")), &st.dateTo).Height(28).Radius(6).
							Border(1, p.Input).Background(p.Background).Padding(0, 8).Placeholder("日期止").
							Label("日期止")
					})
					if dtSeen && dtPrev != st.dateTo {
						cosListTextPrev[&st.dateTo] = st.dateTo
						if cosInventoryDatesOK(st) {
							a.cosInventoryApplyFilters(s)
						}
					} else if !dtSeen {
						cosListTextPrev[&st.dateTo] = st.dateTo
					}
					if !cosInventoryDatesOK(st) {
						ui.Text(c, "日期格式 YYYY-MM-DD").FontSize(textXs).TextColor(p.Destructive).Shrink(0)
					}
				}
			})
		}
		if view == "reconcile" {
			a.cosInventoryAgentStrip(c, s, p)
		}
		cosOrcaNotice(c, p, cosWBILoadedText(view, data, recData, len(rows), len(recRows), recQ))
		a.cosWBITablePane(c, s, p, view, data, recData, rows, recRows, loading, errText, moreLoading, moreErr, recQ)
	})
}

// cosWBIFiltersActive 库存次要筛选生效了几项（显示在「筛选 · N」上）。
func cosWBIFiltersActive(st *cosInventoryState, view string) int {
	if st == nil {
		return 0
	}
	n := 0
	if strings.TrimSpace(st.warehouse) != "" {
		n++
	}
	if view == "movement" {
		if strings.TrimSpace(st.reason) != "" {
			n++
		}
		if strings.TrimSpace(st.dateFrom) != "" {
			n++
		}
		if strings.TrimSpace(st.dateTo) != "" {
			n++
		}
	}
	return n
}

func cosWBIToneColor(p *theme.Palette, tone string) ui.Color {
	fg, _ := cosOrcaTone(p, tone)
	return fg
}

func cosWBILoadedText(view string, data *cosInvResp, recData *cosInvRecResp, nRows, nRec int, recQ string) string {
	if view == "reconcile" {
		if recData == nil {
			return "暂无负库存核账数据"
		}
		text := fmt.Sprintf("已加载 %d / 共 %d 条（快照 %s）", nRec, recData.Total,
			orDash(recData.Summary.SnapshotMax))
		if q := strings.TrimSpace(recQ); q != "" {
			text += " · 搜索：" + q
		}
		return text
	}
	if data == nil {
		return "暂无库存数据"
	}
	return fmt.Sprintf("已加载 %d / 共 %d 条（快照 %s）", nRows, data.Total,
		orDash(data.Summary.Balance.SnapshotMax))
}

// cosWBINumPresent 字段存在才返回数值（缺字段/空串不当 0）。
func cosWBINumPresent(f map[string]any, k string) (float64, bool) {
	if f == nil {
		return 0, false
	}
	v, ok := f[k]
	if !ok || v == nil {
		return 0, false
	}
	if str, ok := v.(string); ok && strings.TrimSpace(str) == "" {
		return 0, false
	}
	return cosDataNum(f, k), true
}

func cosWBIDetailKV(c *ui.Context, p *theme.Palette, label, value string) {
	ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Padding(2, 0, 2, 0).Children(func() {
		ui.Text(c, label).Width(70).FontSize(textXs).TextColor(cosWBIFaint(p)).Shrink(0).MaxLines(1)
		ui.Text(c, orDash(value)).FontSize(textXs).TextColor(cosWBIInk(p)).Grow(1).MinWidth(0).Wrap()
	})
}

// cosWBITablePane 左侧高密度表（只渲染接口真实字段，缺字段显示「—」，不补 0）。
func (a *App) cosWBITablePane(c *ui.Context, s *cosPanel, p *theme.Palette, view string,
	data *cosInvResp, recData *cosInvRecResp, rows []cosInvRow, recRows []cosInvRecRow,
	loading bool, errText string, moreLoading bool, moreErr string, recQ string) {
	ui.Column(c).Grow(1).MinWidth(0).MinHeight(0).FillHeight().Children(func() {
		targetNil := data == nil
		if view == "reconcile" {
			targetNil = recData == nil
		}
		if targetNil {
			switch {
			case errText != "":
				ui.Column(c).Padding(12).Children(func() {
					cosErrLine(c, p, errText)
					if mgBtn(c.Key(s.key("wbi-retry")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "重试"}).
						Shrink(0).AlignSelf(ui.Start).Clicked() {
						a.cosInventoryRefresh(s)
					}
				})
			case loading:
				cosLoadingLine(c, p)
			default:
				cosEmptyLine(c, p, "暂无库存数据。")
			}
			return
		}
		// 刷新失败但还保留上次数据：顶部如实提示，不清屏（错误由顶栏刷新触发）。
		if errText != "" {
			ui.Column(c).FillWidth().Shrink(0).Padding(2, 12).Children(func() {
				cosErrLine(c, p, "刷新失败，仍显示上次数据："+errText)
			})
		}
		ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				switch view {
				case "balance":
					if len(rows) == 0 {
						cosEmptyLine(c, p, "当前筛选下没有数据")
					} else {
						ui.Row(c).FillWidth().Shrink(0).Padding(0, 24).Height(cosTableHeadH()).AlignItems(ui.Center).Gap(6).
							BorderWidth(0, 0, 1, 0).BorderColor(cosWBILineSoft(p)).Children(func() {
							ui.Text(c, "商品 / SKU").Grow(1).MinWidth(120).FontSize(cosTextMeta).FontWeight(600).
								TextColor(cosWBIFaint(p)).MaxLines(1)
							ui.Text(c, "仓库 · 仓位").Width(126).FontSize(cosTextMeta).FontWeight(600).
								TextColor(cosWBIFaint(p)).MaxLines(1)
							ui.Text(c, "现存量").Width(86).FontSize(cosTextMeta).FontWeight(600).
								TextColor(cosWBIFaint(p)).MaxLines(1)
							ui.Text(c, "预警阈值").Width(78).FontSize(cosTextMeta).FontWeight(600).
								TextColor(cosWBIFaint(p)).MaxLines(1)
							ui.Text(c, "水位").Width(96).FontSize(cosTextMeta).FontWeight(600).
								TextColor(cosWBIFaint(p)).MaxLines(1)
							ui.Text(c, "更新时间").Width(132).FontSize(cosTextMeta).FontWeight(600).
								TextColor(cosWBIFaint(p)).MaxLines(1)
						})
						for i := range rows {
							a.cosWBIBalanceRow(c, s, p, rows[i])
						}
					}
				case "movement":
					if len(rows) == 0 {
						cosEmptyLine(c, p, "当前筛选下没有数据")
					} else {
						ui.Row(c).FillWidth().Shrink(0).Padding(0, 24).Height(cosTableHeadH()).AlignItems(ui.Center).Gap(6).
							BorderWidth(0, 0, 1, 0).BorderColor(cosWBILineSoft(p)).Children(func() {
							ui.Text(c, "时间").Width(126).FontSize(cosTextMeta).FontWeight(600).
								TextColor(cosWBIFaint(p)).MaxLines(1)
							ui.Text(c, "类型").Width(74).FontSize(cosTextMeta).FontWeight(600).
								TextColor(cosWBIFaint(p)).MaxLines(1)
							ui.Text(c, "商品 / SKU").Grow(1).MinWidth(120).FontSize(cosTextMeta).FontWeight(600).
								TextColor(cosWBIFaint(p)).MaxLines(1)
							ui.Text(c, "数量变动").Width(88).FontSize(cosTextMeta).FontWeight(600).
								TextColor(cosWBIFaint(p)).MaxLines(1)
							ui.Text(c, "变动前 → 后").Width(108).FontSize(cosTextMeta).FontWeight(600).
								TextColor(cosWBIFaint(p)).MaxLines(1)
							ui.Text(c, "来源单号").Width(120).FontSize(cosTextMeta).FontWeight(600).
								TextColor(cosWBIFaint(p)).MaxLines(1)
							ui.Text(c, "操作人 / 仓").Width(120).FontSize(cosTextMeta).FontWeight(600).
								TextColor(cosWBIFaint(p)).MaxLines(1)
						})
						for i := range rows {
							a.cosWBIMovementRow(c, s, p, rows[i])
						}
					}
				case "reconcile":
					if len(recRows) == 0 {
						cosEmptyLine(c, p, "当前筛选下没有负库存")
					} else {
						ui.Row(c).FillWidth().Shrink(0).Padding(0, 24).Height(cosTableHeadH()).AlignItems(ui.Center).Gap(6).
							BorderWidth(0, 0, 1, 0).BorderColor(cosWBILineSoft(p)).Children(func() {
							ui.Text(c, "商品 / SKU").Grow(1).MinWidth(120).FontSize(cosTextMeta).FontWeight(600).
								TextColor(cosWBIFaint(p)).MaxLines(1)
							ui.Text(c, "分类").Width(124).FontSize(cosTextMeta).FontWeight(600).
								TextColor(cosWBIFaint(p)).MaxLines(1)
							ui.Text(c, "数量").Width(84).FontSize(cosTextMeta).FontWeight(600).
								TextColor(cosWBIFaint(p)).MaxLines(1)
							ui.Text(c, "预警阈值").Width(76).FontSize(cosTextMeta).FontWeight(600).
								TextColor(cosWBIFaint(p)).MaxLines(1)
							ui.Text(c, "仓库 · 仓位").Width(112).FontSize(cosTextMeta).FontWeight(600).
								TextColor(cosWBIFaint(p)).MaxLines(1)
							ui.Text(c, "更新时间").Width(128).FontSize(cosTextMeta).FontWeight(600).
								TextColor(cosWBIFaint(p)).MaxLines(1)
						})
						for i := range recRows {
							a.cosWBIRecRow(c, s, p, recRows[i])
						}
					}
				}
				if moreErr != "" {
					cosErrLine(c, p, moreErr)
				}
				loaded, total := len(rows), 0
				if view == "reconcile" {
					loaded = len(recRows)
					if recData != nil {
						total = recData.Total
					}
				} else if data != nil {
					total = data.Total
				}
				if total > loaded {
					if moreLoading {
						ui.Text(c, "加载中…").FontSize(textXs).TextColor(cosWBIMuted(p)).Margin(2, 10, 4, 10)
					} else if mgBtn(c.Key(s.key("wbi-more")), p,
						btnOpt{V: btnOutlineSm, Sm: true, Label: fmt.Sprintf("加载更多（%d / %d）", loaded, total)}).
						Shrink(0).AlignSelf(ui.Start).Clicked() {
						if view == "reconcile" {
							a.cosInventoryLoadReconcile(s, false)
						} else {
							a.cosInventoryLoad(s, false)
						}
					}
				}
				var caveats []string
				if view == "reconcile" && recData != nil {
					caveats = recData.Caveats
				} else if data != nil {
					caveats = data.Caveats
				}
				if len(caveats) > 0 {
					ui.Column(c).FillWidth().Padding(6, 10, 8, 10).Gap(2).Children(func() {
						for i, cv := range caveats {
							if i >= 3 && view != "reconcile" {
								break
							}
							ui.Text(c, "· "+cv).FontSize(textXs).TextColor(cosWBIFaint(p)).MaxLines(2).Wrap()
						}
					})
				}
			})
		})
	})
}

func (a *App) cosWBIBalanceRow(c *ui.Context, s *cosPanel, p *theme.Palette, r cosInvRow) {
	f := r.Fields
	goods := strings.TrimSpace(cosStrField(f, "goods_name"))
	sku := strings.TrimSpace(cosStrField(f, "sku_code"))
	gsku := goods
	if sku != "" {
		if gsku != "" {
			gsku += " · "
		}
		gsku += sku
	}
	if gsku == "" {
		gsku = "—"
	}
	label := goods
	if label == "" {
		label = sku
	}
	if label == "" {
		label = orDash(r.ExternalID)
	}
	b := ui.ButtonBase(c.Key(s.key("wbi-b-"+r.ExternalID))).FillWidth().Shrink(0).
		MinHeight(cosTableRowH()).Padding(cosTablePadY(), 24).AlignItems(ui.Center).Label(label).BorderWidth(0, 0, 1, 0).
		BorderColor(p.Border.Alpha(0.4))
	if cosWBISel.id == r.ExternalID {
		b.Background(cosWBIRowSel(p))
	} else if b.Hovered() {
		b.Background(cosWBIRowHover(p))
	}
	b.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, gsku).Grow(1).MinWidth(120).FontSize(cosTextTable).FontWeight(600).
				TextColor(cosWBIInk(p)).MaxLines(1).Ellipsis("…")
			wh := strings.TrimSpace(cosStrField(f, "warehouse_name"))
			loc := strings.TrimSpace(cosStrField(f, "location_name"))
			whText := wh
			if loc != "" {
				if whText != "" {
					whText += " · "
				}
				whText += loc
			}
			ui.Text(c, orDash(whText)).Width(126).FontSize(cosTextTable).TextColor(cosWBIMuted(p)).
				MaxLines(1).Ellipsis("…")
			qty, hasQty := cosWBINumPresent(f, "quantity")
			unit := strings.TrimSpace(cosStrField(f, "inventory_unit"))
			qtyText := "—"
			qtyTone := "ink"
			if hasQty {
				qtyText = cosDataQty(qty)
				if unit != "" {
					qtyText += " " + unit
				}
				if qty < 0 {
					qtyTone = "red"
				}
			}
			if qtyTone == "red" {
				ui.Text(c, qtyText).Width(86).FontSize(cosTextTable).FontWeight(600).
					TextColor(cosWBIToneColor(p, "red")).MaxLines(1).Ellipsis("…")
			} else {
				ui.Text(c, qtyText).Width(86).FontSize(cosTextTable).FontWeight(600).
					TextColor(cosWBIInk(p)).MaxLines(1).Ellipsis("…")
			}
			th, hasTh := cosWBINumPresent(f, "warning_threshold")
			thText := "—"
			if hasTh {
				if th > 0 {
					thText = cosDataQty(th)
				} else {
					thText = "未设阈值"
				}
			}
			ui.Text(c, thText).Width(78).FontSize(cosTextTable).TextColor(cosWBIMuted(p)).
				MaxLines(1).Ellipsis("…")
			ui.Column(c).Width(96).AlignItems(ui.Start).Children(func() {
				state := cosInvBalanceStateLabel(r)
				tone := ""
				switch strings.TrimSpace(r.State) {
				case "negative":
					tone = "red"
				case "low":
					tone = "amber"
				case "normal":
					tone = "green"
				}
				cosWBIPill(c, p, state, tone)
			})
			ui.Text(c, orDash(cosStrField(f, "update_time"))).Width(132).FontSize(cosTextTable).
				TextColor(cosWBIMuted(p)).MaxLines(1).Ellipsis("…")
		})
	})
	if b.Clicked() {
		cosWBISel.id = r.ExternalID
	}
}

func (a *App) cosWBIMovementRow(c *ui.Context, s *cosPanel, p *theme.Palette, r cosInvRow) {
	f := r.Fields
	goods := strings.TrimSpace(cosStrField(f, "goods_name"))
	sku := strings.TrimSpace(cosStrField(f, "sku_code"))
	gsku := goods
	if sku != "" {
		if gsku != "" {
			gsku += " · "
		}
		gsku += sku
	}
	if gsku == "" {
		gsku = orDash(cosStrField(f, "spec_summary"))
	}
	label := goods
	if label == "" {
		label = orDash(r.ExternalID)
	}
	b := ui.ButtonBase(c.Key(s.key("wbi-m-"+r.ExternalID))).FillWidth().Shrink(0).
		MinHeight(cosTableRowH()).Padding(cosTablePadY(), 24).AlignItems(ui.Center).Label(label).BorderWidth(0, 0, 1, 0).
		BorderColor(p.Border.Alpha(0.4))
	if cosWBISel.id == r.ExternalID {
		b.Background(cosWBIRowSel(p))
	} else if b.Hovered() {
		b.Background(cosWBIRowHover(p))
	}
	b.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, orDash(cosStrField(f, "create_time"))).Width(126).FontSize(cosTextTable).
				TextColor(cosWBIMuted(p)).MaxLines(1).Ellipsis("…")
			ui.Text(c, cosInvMovementTypeLabel(r)).Width(74).FontSize(cosTextTable).FontWeight(600).
				TextColor(cosWBIInk(p)).MaxLines(1).Ellipsis("…")
			ui.Text(c, gsku).Grow(1).MinWidth(120).FontSize(cosTextTable).FontWeight(600).
				TextColor(cosWBIInk(p)).MaxLines(1).Ellipsis("…")
			chg, hasChg := cosWBINumPresent(f, "quantity_change")
			unit := strings.TrimSpace(cosStrField(f, "inventory_unit"))
			chgText := "—"
			chgInk := cosWBIInk(p)
			if hasChg {
				chgText = cosDataQty(chg)
				if chg > 0 {
					chgText = "+" + chgText
				}
				if unit != "" {
					chgText += " " + unit
				}
				if chg < 0 {
					chgInk = cosWBIToneColor(p, "red")
				}
			}
			ui.Text(c, chgText).Width(88).FontSize(cosTextTable).FontWeight(600).TextColor(chgInk).
				MaxLines(1).Ellipsis("…")
			before, hasBefore := cosWBINumPresent(f, "quantity_before")
			after, hasAfter := cosWBINumPresent(f, "quantity_after")
			stockText := "—"
			if hasBefore || hasAfter {
				bs, as := "—", "—"
				if hasBefore {
					bs = cosDataQty(before)
				}
				if hasAfter {
					as = cosDataQty(after)
				}
				stockText = bs + " → " + as
				if unit != "" {
					stockText += " " + unit
				}
			}
			ui.Text(c, stockText).Width(108).FontSize(cosTextTable).TextColor(cosWBIMuted(p)).
				MaxLines(1).Ellipsis("…")
			src := strings.TrimSpace(cosStrField(f, "source_no"))
			srcText := "来源单号 " + src
			srcInk := cosWBIMuted(p)
			if src == "" {
				srcText = "缺来源单号"
				srcInk = cosWBIToneColor(p, "red")
			}
			ui.Text(c, srcText).Width(120).FontSize(cosTextTable).TextColor(srcInk).
				MaxLines(1).Ellipsis("…")
			who := ""
			for _, v := range []string{cosStrField(f, "operator_name"), cosStrField(f, "warehouse_name")} {
				if v = strings.TrimSpace(v); v != "" {
					if who != "" {
						who += " · "
					}
					who += v
				}
			}
			ui.Text(c, orDash(who)).Width(120).FontSize(cosTextTable).TextColor(cosWBIMuted(p)).
				MaxLines(1).Ellipsis("…")
		})
	})
	if b.Clicked() {
		cosWBISel.id = r.ExternalID
	}
}

func cosWBIRecBalanceKey(r cosInvRecRow) string {
	if v := strings.TrimSpace(r.BalanceID); v != "" {
		return v
	}
	return strings.TrimSpace(r.ExternalID)
}

func (a *App) cosWBIRecRow(c *ui.Context, s *cosPanel, p *theme.Palette, r cosInvRecRow) {
	key := cosWBIRecBalanceKey(r)
	label := strings.TrimSpace(r.GoodsName)
	if label == "" {
		label = orDash(key)
	}
	b := ui.ButtonBase(c.Key(s.key("wbi-rec-"+orDash(key)))).FillWidth().Shrink(0).
		MinHeight(cosTableRowH()).Padding(cosTablePadY(), 24).AlignItems(ui.Center).Label(label).BorderWidth(0, 0, 1, 0).
		BorderColor(p.Border.Alpha(0.4))
	if cosWBISel.id == key {
		b.Background(cosWBIRowSel(p))
	} else if b.Hovered() {
		b.Background(cosWBIRowHover(p))
	}
	unit := strings.TrimSpace(r.InventoryUnit)
	b.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			gsku := orDash(r.GoodsName)
			if sku := strings.TrimSpace(r.SkuCode); sku != "" {
				gsku += " · " + sku
			}
			ui.Text(c, gsku).Grow(1).MinWidth(120).FontSize(cosTextTable).FontWeight(600).
				TextColor(cosWBIInk(p)).MaxLines(1).Ellipsis("…")
			ui.Column(c).Width(124).AlignItems(ui.Start).Children(func() {
				cosWBIPill(c, p, orDash(r.CategoryLabel), "amber")
			})
			qtyText := cosDataQty(r.Quantity)
			if unit != "" {
				qtyText += " " + unit
			}
			ui.Text(c, qtyText).Width(84).FontSize(cosTextTable).FontWeight(600).
				TextColor(cosWBIToneColor(p, "red")).MaxLines(1).Ellipsis("…")
			thText := "未设阈值"
			if r.WarningThreshold > 0 {
				thText = cosDataQty(r.WarningThreshold)
			}
			ui.Text(c, thText).Width(76).FontSize(cosTextTable).TextColor(cosWBIMuted(p)).
				MaxLines(1).Ellipsis("…")
			wh := orDash(r.WarehouseName)
			if loc := strings.TrimSpace(r.LocationName); loc != "" {
				wh += " · " + loc
			}
			ui.Text(c, wh).Width(112).FontSize(cosTextTable).TextColor(cosWBIMuted(p)).
				MaxLines(1).Ellipsis("…")
			ui.Text(c, orDash(r.UpdateTime)).Width(128).FontSize(cosTextTable).TextColor(cosWBIMuted(p)).
				MaxLines(1).Ellipsis("…")
		})
	})
	if b.Clicked() {
		cosWBISel.id = key
	}
}

// ---- 右侧当前对象详情（宽 320）----

func cosWBIByID(rows []cosInvRow, id string) *cosInvRow {
	for i := range rows {
		if rows[i].ExternalID == id {
			return &rows[i]
		}
	}
	return nil
}

func cosWBIRecByID(rows []cosInvRecRow, id string) *cosInvRecRow {
	for i := range rows {
		if cosWBIRecBalanceKey(rows[i]) == id {
			return &rows[i]
		}
	}
	return nil
}

func (a *App) cosWBIDetailPane(c *ui.Context, s *cosPanel, p *theme.Palette, view string,
	data *cosInvResp, recData *cosInvRecResp, rows []cosInvRow, recRows []cosInvRecRow, selectedID string) {
	ui.Column(c).Width(320).Shrink(0).MinHeight(0).FillHeight().
		BorderWidth(0, 0, 0, 1).BorderColor(cosWBILine(p)).Background(cosWBIPaneBg(p)).Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(8, 10, 4, 10).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "库存详情").FontSize(textXs).FontWeight(600).TextColor(cosWBIMuted(p)).Shrink(0)
			ui.Box(c).Grow(1)
			tag := "未选"
			if selectedID != "" {
				tag = "已选"
			}
			ui.Text(c, tag).FontSize(textXs).TextColor(cosWBIFaint(p)).Shrink(0)
		})
		ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(8, 10, 10, 10).Selectable().Children(func() {
				if selectedID == "" {
					ui.Text(c, "从左侧选择一行，查看该对象详情、证据与来源。").FontSize(textXs).
						TextColor(cosWBIMuted(p)).Wrap()
					return
				}
				switch view {
				case "balance":
					r := cosWBIByID(rows, selectedID)
					if r == nil {
						ui.Text(c, "所选行不在当前筛选结果中（可能已被筛选或分页移出）。").
							FontSize(textXs).TextColor(cosWBIMuted(p)).Wrap()
						return
					}
					a.cosWBIBalanceDetail(c, p, *r, data)
				case "movement":
					r := cosWBIByID(rows, selectedID)
					if r == nil {
						ui.Text(c, "所选行不在当前筛选结果中（可能已被筛选或分页移出）。").
							FontSize(textXs).TextColor(cosWBIMuted(p)).Wrap()
						return
					}
					a.cosWBIMovementDetail(c, p, *r)
				case "reconcile":
					r := cosWBIRecByID(recRows, selectedID)
					if r == nil {
						ui.Text(c, "所选行不在当前筛选结果中（可能已被筛选或分页移出）。").
							FontSize(textXs).TextColor(cosWBIMuted(p)).Wrap()
						return
					}
					a.cosWBIRecDetail(c, p, *r, recData)
				default:
					ui.Text(c, "暂无可用详情。").FontSize(textXs).TextColor(cosWBIMuted(p))
				}
			})
		})
	})
}

func (a *App) cosWBIBalanceDetail(c *ui.Context, p *theme.Palette, r cosInvRow, data *cosInvResp) {
	f := r.Fields
	goods := strings.TrimSpace(cosStrField(f, "goods_name"))
	if goods == "" {
		goods = "—"
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, goods).FontSize(textSm).FontWeight(700).TextColor(cosWBIInk(p)).
			Grow(1).MinWidth(0).Wrap()
		tone := ""
		switch strings.TrimSpace(r.State) {
		case "negative":
			tone = "red"
		case "low":
			tone = "amber"
		case "normal":
			tone = "green"
		}
		cosWBIPill(c, p, cosInvBalanceStateLabel(r), tone)
	})
	spec := strings.TrimSpace(cosStrField(f, "spec_summary"))
	sku := strings.TrimSpace(cosStrField(f, "sku_code"))
	meta := ""
	if spec != "" {
		meta = spec
	}
	if sku != "" {
		if meta != "" {
			meta += " · "
		}
		meta += "SKU " + sku
	}
	ui.Text(c, orDash(meta)).FontSize(textXs).TextColor(cosWBIMuted(p)).Margin(2, 0, 0, 0).Wrap()
	ui.Text(c, "余额 #"+orDash(r.ExternalID)).FontSize(textXs).TextColor(cosWBIFaint(p)).Margin(2, 0, 0, 0)
	ui.Column(c).FillWidth().Margin(6, 0, 0, 0).Children(func() {
		unit := strings.TrimSpace(cosStrField(f, "inventory_unit"))
		qtyText := "—"
		if qty, ok := cosWBINumPresent(f, "quantity"); ok {
			qtyText = cosDataQty(qty)
			if unit != "" {
				qtyText += " " + unit
			}
		}
		cosWBIDetailKV(c, p, "现存量", qtyText)
		thText := "—"
		if th, ok := cosWBINumPresent(f, "warning_threshold"); ok {
			if th > 0 {
				thText = cosDataQty(th)
			} else {
				thText = "未设阈值"
			}
		}
		cosWBIDetailKV(c, p, "预警阈值", thText)
		wh := orDash(cosStrField(f, "warehouse_name"))
		if loc := strings.TrimSpace(cosStrField(f, "location_name")); loc != "" {
			wh += " · " + loc
		}
		cosWBIDetailKV(c, p, "仓库/仓位", wh)
		cosWBIDetailKV(c, p, "更新时间", cosStrField(f, "update_time"))
		cosWBIDetailKV(c, p, "水位状态", cosInvBalanceStateLabel(r))
	})
	ui.Column(c).FillWidth().Margin(6, 0, 0, 0).Padding(6, 8).Radius(6).
		Background(cosWBIEvidenceBg(p)).Gap(2).Children(func() {
		ui.Text(c, "来源与口径").FontSize(textXs).FontWeight(600).TextColor(cosWBIMuted(p))
		ui.Text(c, "来源：盛包 waylink 库存余额").FontSize(textXs).TextColor(cosWBIMuted(p)).Wrap()
		if data != nil {
			if v := strings.TrimSpace(data.Summary.Balance.SnapshotMax); v != "" {
				ui.Text(c, "快照 "+v).FontSize(textXs).TextColor(cosWBIMuted(p)).Wrap()
			}
		}
		ui.Text(c, "已预占 / 可用 / 在途：当前接口未提供（不补 0）。").FontSize(textXs).
			TextColor(cosWBIFaint(p)).Wrap()
	})
}

func (a *App) cosWBIMovementDetail(c *ui.Context, p *theme.Palette, r cosInvRow) {
	f := r.Fields
	unit := strings.TrimSpace(cosStrField(f, "inventory_unit"))
	chg, hasChg := cosWBINumPresent(f, "quantity_change")
	chgText := "—"
	if hasChg {
		chgText = cosDataQty(chg)
		if chg > 0 {
			chgText = "+" + chgText
		}
		if unit != "" {
			chgText += " " + unit
		}
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, cosInvMovementTypeLabel(r)+" "+chgText).FontSize(textSm).FontWeight(700).
			TextColor(cosWBIInk(p)).Grow(1).MinWidth(0).Wrap()
	})
	goods := strings.TrimSpace(cosStrField(f, "goods_name"))
	if goods == "" {
		goods = "—"
	}
	ui.Text(c, goods).FontSize(textSm).FontWeight(600).TextColor(cosWBIInk(p)).Margin(3, 0, 0, 0).Wrap()
	spec := strings.TrimSpace(cosStrField(f, "spec_summary"))
	sku := strings.TrimSpace(cosStrField(f, "sku_code"))
	meta := ""
	if spec != "" {
		meta = spec
	}
	if sku != "" {
		if meta != "" {
			meta += " · "
		}
		meta += "SKU " + sku
	}
	ui.Text(c, orDash(meta)).FontSize(textXs).TextColor(cosWBIMuted(p)).Margin(2, 0, 0, 0).Wrap()
	ui.Text(c, "流水 #"+orDash(r.ExternalID)).FontSize(textXs).TextColor(cosWBIFaint(p)).Margin(2, 0, 0, 0)
	ui.Column(c).FillWidth().Margin(6, 0, 0, 0).Children(func() {
		cosWBIDetailKV(c, p, "时间", cosStrField(f, "create_time"))
		before, hasBefore := cosWBINumPresent(f, "quantity_before")
		after, hasAfter := cosWBINumPresent(f, "quantity_after")
		bText, aText := "—", "—"
		if hasBefore {
			bText = cosDataQty(before) + " " + unit
		}
		if hasAfter {
			aText = cosDataQty(after) + " " + unit
		}
		cosWBIDetailKV(c, p, "变动前", bText)
		cosWBIDetailKV(c, p, "变动后", aText)
		cosWBIDetailKV(c, p, "类型", cosInvMovementTypeLabel(r))
		reason := strings.TrimSpace(r.ReasonLabel)
		if reason == "" {
			reason = strings.TrimSpace(cosStrField(f, "reason"))
		}
		cosWBIDetailKV(c, p, "原因", reason)
		cosWBIDetailKV(c, p, "操作人", cosStrField(f, "operator_name"))
		cosWBIDetailKV(c, p, "仓库", cosStrField(f, "warehouse_name"))
		cosWBIDetailKV(c, p, "备注", cosStrField(f, "remark"))
	})
	src := strings.TrimSpace(cosStrField(f, "source_no"))
	ui.Column(c).FillWidth().Margin(6, 0, 0, 0).Padding(6, 8).Radius(6).
		Background(cosWBIEvidenceBg(p)).Gap(2).Children(func() {
		ui.Text(c, "来源").FontSize(textXs).FontWeight(600).TextColor(cosWBIMuted(p))
		if src == "" {
			ui.Text(c, "缺来源单号（不能自动追溯上游单据；备注仅供参考）").
				FontSize(textXs).TextColor(cosWBIToneColor(p, "red")).Wrap()
		} else {
			ui.Text(c, "来源单号 "+src).FontSize(textXs).TextColor(cosWBIInk(p)).Wrap()
		}
	})
}

func (a *App) cosWBIRecDetail(c *ui.Context, p *theme.Palette, r cosInvRecRow, rec *cosInvRecResp) {
	goods := strings.TrimSpace(r.GoodsName)
	if goods == "" {
		goods = "—"
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, goods).FontSize(textSm).FontWeight(700).TextColor(cosWBIInk(p)).
			Grow(1).MinWidth(0).Wrap()
		cosWBIPill(c, p, orDash(r.CategoryLabel), "amber")
	})
	meta := orDash(r.SpecSummary)
	if sku := strings.TrimSpace(r.SkuCode); sku != "" {
		meta += " · SKU " + sku
	}
	ui.Text(c, meta).FontSize(textXs).TextColor(cosWBIMuted(p)).Margin(2, 0, 0, 0).Wrap()
	ui.Text(c, "余额 #"+orDash(r.BalanceID)+" · 行 #"+orDash(r.ExternalID)).FontSize(textXs).
		TextColor(cosWBIFaint(p)).Margin(2, 0, 0, 0).Wrap()
	unit := strings.TrimSpace(r.InventoryUnit)
	ui.Column(c).FillWidth().Margin(6, 0, 0, 0).Children(func() {
		qtyText := cosDataQty(r.Quantity)
		if unit != "" {
			qtyText += " " + unit
		}
		cosWBIDetailKV(c, p, "数量", qtyText)
		thText := "未设阈值"
		if r.WarningThreshold > 0 {
			thText = cosDataQty(r.WarningThreshold)
		}
		cosWBIDetailKV(c, p, "预警阈值", thText)
		wh := orDash(r.WarehouseName)
		if loc := strings.TrimSpace(r.LocationName); loc != "" {
			wh += " · " + loc
		}
		cosWBIDetailKV(c, p, "仓库/仓位", wh)
		cosWBIDetailKV(c, p, "更新时间", r.UpdateTime)
	})
	if recMsg := strings.TrimSpace(r.Recommendation); recMsg != "" {
		ui.Column(c).FillWidth().Margin(6, 0, 0, 0).Children(func() {
			ui.Text(c, "核账建议").FontSize(textXs).FontWeight(600).TextColor(cosWBIMuted(p))
			ui.Text(c, recMsg).FontSize(textXs).TextColor(cosWBIInk(p)).Margin(2, 0, 0, 0).Wrap()
		})
	}
	ui.Text(c, cosInvRecCountsText(r)).FontSize(textXs).TextColor(cosWBIMuted(p)).
		Margin(6, 0, 0, 0).Wrap()
	if r.MissingSourceCount > 0 {
		ui.Text(c, fmt.Sprintf("其中缺来源单号 %d 笔（入库/其他出库无法追上游单据）", r.MissingSourceCount)).
			FontSize(textXs).TextColor(cosWBIToneColor(p, "red")).Margin(2, 0, 0, 0).Wrap()
	}
	ui.Column(c).FillWidth().Margin(6, 0, 0, 0).Padding(6, 8).Radius(6).
		Background(cosWBIEvidenceBg(p)).Gap(2).Children(func() {
		ui.Text(c, "流水证据（A 库存流水）").FontSize(textXs).FontWeight(600).TextColor(cosWBIMuted(p))
		if r.FirstMovement == nil && r.LastMovement == nil {
			ui.Text(c, "无库存流水记录：没有可核对的入库/出库证据，需仓管核查是否漏同步或补录。").
				FontSize(textXs).TextColor(cosWBIToneColor(p, "red")).Wrap()
			return
		}
		if cosInvRecSameMovement(r.FirstMovement, r.LastMovement) {
			ui.Text(c, "唯一流水："+cosInvRecEvidenceText(unit, r.FirstMovement)).
				FontSize(textXs).TextColor(cosWBIMuted(p)).Wrap()
			return
		}
		if r.FirstMovement != nil {
			ui.Text(c, "首条流水："+cosInvRecEvidenceText(unit, r.FirstMovement)).
				FontSize(textXs).TextColor(cosWBIMuted(p)).Wrap()
		}
		if r.LastMovement != nil {
			ui.Text(c, "最后流水："+cosInvRecEvidenceText(unit, r.LastMovement)).
				FontSize(textXs).TextColor(cosWBIMuted(p)).Wrap()
		}
	})
	ui.Column(c).FillWidth().Margin(6, 0, 0, 0).Padding(6, 8).Radius(6).
		Background(cosWBIEvidenceBg(p)).Gap(2).Children(func() {
		ui.Text(c, "来源与同步水位").FontSize(textXs).FontWeight(600).TextColor(cosWBIMuted(p))
		ui.Text(c, "来源：A 库存流水核账（只读，不补期初/入库）").FontSize(textXs).
			TextColor(cosWBIMuted(p)).Wrap()
		if rec != nil {
			if v := strings.TrimSpace(rec.LedgerScope); v != "" {
				ui.Text(c, "账本范围："+v).FontSize(textXs).TextColor(cosWBIMuted(p)).Wrap()
			}
			if v := strings.TrimSpace(rec.Summary.SnapshotMax); v != "" {
				ui.Text(c, "快照 "+v).FontSize(textXs).TextColor(cosWBIMuted(p)).Wrap()
			}
		}
	})
}
