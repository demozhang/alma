package app

// 统一工作台右栏功能模块区（Orca 右栏顶部 activity bar 形态；2026-12-30 创始人确认「全移右栏」）。
//
// 口径（创始人截图：主页 + 图标 tab + … 模块列表，点哪个都在右栏里展示）：
//   - 左 rail 已删除（功能模块全部在右栏，设置入口保留顶栏）；看板、订单、客户、库存、分析、资料、全部任务全部在右栏。
//   - 主区只留会话：这些模块对应的 section 仍保留（深链/测试/无人车旧路径不变），但非无人车租户
//     的 cosMainShell 对这些 section 统一渲染统一工作台；模块内容只画在右栏（见 cosWBRightTabsPanel）。
//   - 右栏当前模块由 section 派生（cosWBRightActiveTab）：进入 cosSecOrders 等 section 时右栏显示
//     对应模块，主区仍会话。点了模块 tab = 走 cosEnterSection(该 section)，所以既有加载/刷新/
//     子页/跨模块跳转（如分析→全部任务、看板→样本单、规则摘要→资料·规则口径）都不用重造。
//   - 「待办」是默认 tab；「规则」是既有只读摘要单例 tab（wb.rightTab="rules"，不动主区）。
//   - 模块 tab 至少 720 宽（窗口不够时按窗口上限），可拖到 900；待办/规则仍用原 342/640 约束。
//   - 无人车租户不变：右栏仍只有原「待办」，不套模块 tab/收起。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	cosWBRightTabTodo      = ""
	cosWBRightTabMessages  = "messages"
	cosWBRightTabTasks     = "tasks"
	cosWBRightTabBoard     = "board"
	cosWBRightTabOrders    = "orders"
	cosWBRightTabCustomers = "customers"
	cosWBRightTabInventory = "inventory"
	cosWBRightTabAnalysis  = "analysis"
	cosWBRightTabOps       = "ops"
	cosWBRightTabDocs      = "docs"
	cosWBRightTabRules     = "rules"

	cosWBRightRingLimit  = 6 // 红/黄环最多列 6 条（旧摘要保留）
	cosWBRightOrderLimit = 8 // 订单摘要最多 8 行（旧摘要保留）
	cosWBRightRuleLimit  = 8 // 规则摘要最多 8 条

	cosWBRightModuleMinW = 720 // 模块在右栏里至少这么宽（看板/订单等表列需要；窗口不够时按窗口上限）
	cosWBRightMaxW       = 900 // 模块可拖到 900（待办/规则仍 640 上限）
)

type cosWBRightTabDef struct {
	id, label string
	sec       string // 非空 = 由 section 派生的模块 tab；空 = 待办 / 规则摘要单例
	icon      *ui.SVG
}

// cosWBRightTabDefs 右栏顶部模块（顺序=Orca 参考图：主页/待办在前，图标 tab 跟随，… 里可看全名）。
var cosWBRightTabDefs = []cosWBRightTabDef{
	{cosWBRightTabTodo, "待办", "", cosINavWorkbench},
	{cosWBRightTabMessages, "通知", cosSecMentions, hdsIBell},
	{cosWBRightTabTasks, "全部任务", cosSecBoard, cosINavBoard},
	{cosWBRightTabBoard, "看板", cosSecBrief, cosINavBrief},
	{cosWBRightTabOrders, "订单", cosSecOrders, cosINavOrders},
	{cosWBRightTabCustomers, "客户", cosSecCustomers, cosINavCustomersIcon},
	{cosWBRightTabInventory, "库存", cosSecInventory, cosINavInventoryIcon},
	{cosWBRightTabAnalysis, "分析", cosSecAnalysis, cosIconChartPie},
	{cosWBRightTabOps, "运维", cosSecOpsIntel, luActivity},
	{cosWBRightTabDocs, "资料", cosSecWorkspaceFiles, piFolderOpen},
	{cosWBRightTabRules, "规则", "", artFIScrollText},
}

func cosWBRightTabByID(id string) *cosWBRightTabDef {
	for i := range cosWBRightTabDefs {
		if cosWBRightTabDefs[i].id == id {
			return &cosWBRightTabDefs[i]
		}
	}
	return nil
}

// cosWBRightVisibleTabDefs 当前租户可见的右栏 tab（能力表已加载时按能力裁剪；
// 未加载/失败/旧后端 = 全部保留，保持现网模块不消失）。
func cosWBRightVisibleTabDefs(s *cosPanel) []cosWBRightTabDef {
	out := make([]cosWBRightTabDef, 0, len(cosWBRightTabDefs))
	for _, td := range cosWBRightTabDefs {
		if td.sec != "" && !cosTenantCapSectionAllowed(s, td.sec) {
			continue
		}
		out = append(out, td)
	}
	return out
}

// cosWBRightSectionTab：模块 section → 右栏 tab。空 = 不是右栏模块。
func cosWBRightSectionTab(sec string) string {
	switch sec {
	case cosSecMentions:
		return cosWBRightTabMessages
	case cosSecBoard:
		return cosWBRightTabTasks
	case cosSecBrief:
		return cosWBRightTabBoard
	case cosSecOrders:
		return cosWBRightTabOrders
	case cosSecCustomers:
		return cosWBRightTabCustomers
	case cosSecInventory:
		return cosWBRightTabInventory
	case cosSecAnalysis:
		return cosWBRightTabAnalysis
	case cosSecOpsIntel:
		return cosWBRightTabOps
	case cosSecWorkspaceFiles:
		return cosWBRightTabDocs
	}
	return ""
}

// cosWBRightIsModuleTab：完整模块（非待办、非规则摘要）；宽度/外层 padding 用。
func cosWBRightIsModuleTab(id string) bool {
	if id == cosWBRightTabMessages {
		return false // 通知沿用窄栏（342~640），不当 720 宽表格模块
	}
	def := cosWBRightTabByID(id)
	return def != nil && def.sec != ""
}

// cosWBRightActiveTab 当前右栏 tab：section 映射优先；cosSecInbox 下只有「规则」摘要走 rightTab。
func cosWBRightActiveTab(s *cosPanel, wb *cosWBState) string {
	if s != nil {
		if id := cosWBRightSectionTab(s.section); id != "" {
			return id
		}
	}
	if wb != nil && wb.rightTab == cosWBRightTabRules {
		return cosWBRightTabRules
	}
	return cosWBRightTabTodo
}

// cosWBRightSwitch 右栏 tab 点击：模块走既有 section 入口（加载/刷新/深链语义不变，主区由
// cosMainShell 对模块 section 统一画会话）；待办回工作台并清规则摘要；规则摘要只切右栏。
func (a *App) cosWBRightSwitch(s *cosPanel, wb *cosWBState, id string) {
	if wb != nil {
		wb.rightMenuOpen = false
		wb.rightTab = ""
	}
	switch id {
	case cosWBRightTabRules:
		if wb != nil {
			wb.rightTab = cosWBRightTabRules
		}
		if s != nil && s.section != cosSecInbox {
			a.cosEnterSection(s, cosSecInbox)
		}
	case cosWBRightTabTodo:
		if s != nil && s.section != cosSecInbox {
			a.cosEnterSection(s, cosSecInbox)
		}
	default:
		if def := cosWBRightTabByID(id); def != nil && def.sec != "" {
			if s != nil && s.section != def.sec {
				a.cosEnterSection(s, def.sec)
			}
		}
	}
}

// cosWBRightOnSectionEnter：进入模块 section 时清掉「规则摘要」单例标记，保证 section 优先。
func cosWBRightOnSectionEnter(s *cosPanel, sec string) {
	if s == nil || cosTenantIsUnmanned(s) || cosWBRightSectionTab(sec) == "" {
		return
	}
	if cosWBSt == nil {
		return
	}
	cosWBSt.rightTab = ""
	cosWBSt.rightMenuOpen = false
}

// cosWBRightCollapsed 右栏是否收起（仅非无人车生效；无人车安全退化=永远展开）。
func cosWBRightCollapsed(s *cosPanel, wb *cosWBState) bool {
	if wb == nil || cosTenantIsUnmanned(s) {
		return false
	}
	return wb.rightCollapsed
}

// cosWBRightTabKey 空 id（待办）在组件 key 里用 todo，避免出现 "-" 结尾。
func cosWBRightTabKey(id string) string {
	if id == "" {
		return "todo"
	}
	return id
}

// cosWBRightHeader 右栏头部：无人车保留原「待办」标题；非无人车=Orca 右栏 activity bar
// （当前模块胶囊带名字；其余是图标 tab；… 列出全部功能模块；最右收起图标）。
func (a *App) cosWBRightHeader(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState) {
	if cosTenantIsUnmanned(s) {
		ui.Row(c).FillWidth().Padding(6, 6, 4, 6).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "待办").FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground)
		})
		return
	}
	tab := cosWBRightActiveTab(s, wb)
	tabs := cosWBRightVisibleTabDefs(s)
	width := a.cosWBRightEffectiveWidth(c, s, wb)
	msgUnread := cosMentionsUnread(s)
	// Orca 口径：命中区 32px（原 24）、当前 tab 永远带文字；其它图标按可用宽逐项装填，
	// 放不下的进「…」菜单（不再在 292px 阈值一次性隐藏所有非当前图标）。
	const tabHit float32 = 32
	activeW := float32(33)
	if def := cosWBRightTabByID(tab); def != nil {
		activeW += float32(len([]rune(def.label))) * 12
	}
	if tab == cosWBRightTabMessages && msgUnread > 0 {
		activeW += 18 // 当前 tab 的未读数占位
	}
	// 行 padding 8 + 更多 28 + 收起 28 + 预留间距 10；active 先占，其它按顺序装填。
	avail := width - 8 - 28 - 28 - 10
	visible := map[string]bool{tab: true}
	used := activeW + 2
	for _, td := range tabs {
		if td.id == tab {
			continue
		}
		if used+tabHit+2 <= avail {
			used += tabHit + 2
			visible[td.id] = true
		}
	}
	ui.Row(c).FillWidth().Padding(4, 4, 4, 4).AlignItems(ui.Center).Gap(2).Children(func() {
		for _, td := range tabs {
			td := td
			on := td.id == tab
			if !visible[td.id] {
				continue
			}
			key := s.key("wb-rtab-" + cosWBRightTabKey(td.id))
			tip := td.label
			if td.id == cosWBRightTabMessages && msgUnread > 0 {
				tip = fmt.Sprintf("%s（%d 条未读）", td.label, msgUnread)
			}
			if on {
				b := ui.ButtonBase(c.Key(key)).Shrink(0).Height(28).Radius(7).Padding(0, 7).
					AlignItems(ui.Center).Gap(4).Label(td.label).Tooltip(tip).Background(p.Muted).KeepFocus()
				b.Children(func() {
					if td.icon != nil {
						ui.Icon(c, td.icon).Size(15, 15).TextColor(p.Foreground).Shrink(0)
					}
					ui.Text(c, td.label).FontSize(cosTextMeta).FontWeight(600).TextColor(p.Foreground).MaxLines(1)
					if td.id == cosWBRightTabMessages && msgUnread > 0 {
						ui.Text(c, fmt.Sprintf("%d", msgUnread)).FontSize(textXs).FontWeight(600).
							TextColor(cosWBOrangeInk(p)).Shrink(0)
					}
				})
				if b.Clicked() {
					a.cosWBRightSwitch(s, wb, td.id)
				}
				continue
			}
			b := ui.ButtonBase(c.Key(key)).Shrink(0).Size(32, 32).Radius(7).
				Justify(ui.Center).AlignItems(ui.Center).Label(td.label).Tooltip(tip).KeepFocus()
			if b.Hovered() {
				b.Background(rowHover(p))
			}
			b.Children(func() {
				if td.icon != nil {
					ui.Icon(c, td.icon).Size(15, 15).TextColor(p.MutedForeground)
				}
				if td.id == cosWBRightTabMessages && msgUnread > 0 {
					ui.Box(c).Width(5).Height(5).Radius(3).Background(cosWBOrangeInk(p)).Shrink(0)
				}
			})
			if b.Clicked() {
				a.cosWBRightSwitch(s, wb, td.id)
			}
		}
		ui.Box(c).Grow(1).Basis(0).MinWidth(0)
		// … 功能模块菜单（Orca 参考图的溢出菜单）：列出全部模块（图标+名字），点哪项右栏切哪项。
		open := wb != nil && wb.rightMenuOpen
		more := ui.ButtonBase(c.Key(s.key("wb-rtab-more"))).Shrink(0).Size(28, 28).Radius(7).
			Justify(ui.Center).AlignItems(ui.Center).Label("更多模块").Tooltip("更多模块").KeepFocus()
		if open {
			more.Background(p.Muted)
		} else if more.Hovered() {
			more.Background(rowHover(p))
		}
		more.Children(func() {
			ui.Icon(c, luEllipsis).Size(15, 15).TextColor(p.MutedForeground)
		})
		if more.Clicked() {
			open = !open
			if wb != nil {
				wb.rightMenuOpen = open
			}
		}
		ui.PopoverBase(c, more, &open, func(panel ui.Element) {
			panel.Margin(sgMenuGap, 0, 0, 0)
			mgMaterialPanel(panel.Width(212).Clip(), p, mgMatPopover)
			panel.Children(func() {
				ui.Column(c).Padding(4).Children(func() {
					ui.Text(c, "功能模块").FontSize(cosTextMeta).TextColor(p.MutedForeground).Padding(2, 6, 3, 6)
					for _, td := range tabs {
						td := td
						row := ui.ButtonBase(c.Key(s.key("wb-rtab-menu-"+cosWBRightTabKey(td.id)))).FillWidth().Shrink(0).
							Height(28).Padding(0, 8).Radius(6).AlignItems(ui.Center).Gap(8).Label(td.label).KeepFocus()
						if td.id == tab {
							row.Background(p.Muted)
						} else if row.Hovered() {
							row.Background(rowHover(p))
						}
						row.Children(func() {
							if td.icon != nil {
								ui.Icon(c, td.icon).Size(14, 14).TextColor(p.Foreground).Shrink(0)
							}
							ui.Text(c, td.label).FontSize(cosTextRow).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
							if td.id == cosWBRightTabMessages && msgUnread > 0 {
								ui.Text(c, fmt.Sprintf("%d 条未读", msgUnread)).FontSize(cosTextMeta).
									TextColor(cosWBOrangeInk(p)).Shrink(0)
							} else if td.id == tab {
								ui.Text(c, "当前").FontSize(cosTextMeta).TextColor(p.MutedForeground).Shrink(0)
							}
						})
						if row.Clicked() {
							a.cosWBRightSwitch(s, wb, td.id)
							open = false
							if wb != nil {
								wb.rightMenuOpen = false
							}
						}
					}
				})
			})
		})
		if wb != nil {
			wb.rightMenuOpen = open
		}
		// 收起（参考图最右的侧栏开关图标；中列收起后仍有「展开右栏」文字入口）。
		cl := ui.ButtonBase(c.Key(s.key("wb-rtab-collapse"))).Shrink(0).Size(28, 28).Radius(7).
			Justify(ui.Center).AlignItems(ui.Center).Label("收起右栏").Tooltip("收起右栏").KeepFocus()
		if cl.Hovered() {
			cl.Background(rowHover(p))
		}
		cl.Children(func() {
			ui.Icon(c, luPanelLeftDashed).Size(15, 15).TextColor(p.MutedForeground)
		})
		if cl.Clicked() && wb != nil {
			if a.cosWBRightLayoutNow(c) == cosWBRightLayoutDrawer {
				wb.rightDrawerOpen = false // 抽屉形态：收起 = 关抽屉（不写桌面收起态）
			} else {
				wb.rightCollapsed = true
			}
			wb.rightMenuOpen = false
		}
	})
}

// cosWBRightMaxForWindow 右栏可占的最大宽度：窗口宽 - 非右栏最小保留 320 - 实际左侧占用
// （左最外 rail 已删；侧栏展开时 = sbLaidW+10，收起/窄窗为 0）；窗口很窄时至少给 220；
// 上限 900（模块视图需要宽度）。与 Orca layout/right-sidebar-width.ts 同精神。
func (a *App) cosWBRightMaxForWindow(c *ui.Context) float32 {
	maxW := float32(cosWBRightMaxW)
	if c != nil {
		if winW, _ := c.Size(); winW > 0 {
			m := winW - 320
			if a != nil {
				m -= a.artSidebarOccupied()
			}
			if m < 220 {
				m = 220
			}
			if m < maxW {
				maxW = m
			}
		}
	}
	return maxW
}

// cosWBRightWidth 待办/规则摘要的右栏宽度（原口径：默认 342、min 220、max 640；窗口窄时给中间留 320）。
func (a *App) cosWBRightWidth(c *ui.Context, wb *cosWBState) float32 {
	w := float32(342)
	if wb != nil && wb.rightWidth > 0 {
		w = wb.rightWidth
	}
	if w < 220 {
		w = 220
	}
	maxW := a.cosWBRightMaxForWindow(c)
	if maxW > 640 {
		maxW = 640
	}
	if w > maxW {
		w = maxW
	}
	return w
}

// cosWBRightDrawerW > 0 时（窄屏抽屉渲染中）右栏宽度强制为抽屉宽度，不再按窗口上限算。
var cosWBRightDrawerW float32

// cosWBRightLayoutNow 当前窗口/侧栏占用下盛包右栏的形态（C-01，和无人车共用断点）。
func (a *App) cosWBRightLayoutNow(c *ui.Context) cosWBRightLayoutMode {
	winW := float32(0)
	if c != nil {
		winW, _ = c.Size()
	}
	occ := float32(0)
	if a != nil {
		occ = a.artSidebarOccupied()
	}
	return cosWBRightLayoutFor(winW, occ)
}

// cosWBRightEffectiveWidth 当前实际右栏宽度：模块（看板/订单/客户/库存/分析/资料/全部任务）
// 至少 720、可到 900（窗口不够时按窗口上限）；待办/规则摘要仍按 cosWBRightWidth。
// 窄屏抽屉里由 cosWBRightDrawerW 覆盖为抽屉可用宽。
func (a *App) cosWBRightEffectiveWidth(c *ui.Context, s *cosPanel, wb *cosWBState) float32 {
	if cosWBRightDrawerW > 0 {
		return cosWBRightDrawerW
	}
	tab := cosWBRightActiveTab(s, wb)
	if !cosWBRightIsModuleTab(tab) {
		return a.cosWBRightWidth(c, wb)
	}
	w := float32(342)
	if wb != nil && wb.rightWidth > 0 {
		w = wb.rightWidth
	}
	if w < cosWBRightModuleMinW {
		w = cosWBRightModuleMinW
	}
	maxW := a.cosWBRightMaxForWindow(c)
	if w > maxW {
		w = maxW
	}
	return w
}

// cosWBRightResizeHandle 右栏左缘拖动调宽（同 Orca RightSidebarResizeHandle：Left widens）。
// 模块 tab 进右栏后 min 720 / max 900；待办/规则摘要仍 min 220 / max 640。
// 松开时把宽度写回 settings.ui.cosWorkbenchRightWidth（同原生侧栏 sbSaveWidth 持久化）。
func (a *App) cosWBRightResizeHandle(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState) {
	if wb == nil || cosWBRightDrawerW > 0 {
		return // 抽屉形态不提供左缘拖宽（抽屉宽度随窗口）
	}
	tab := cosWBRightActiveTab(s, wb)
	minW, maxCap := float32(220), float32(640)
	if cosWBRightIsModuleTab(tab) {
		minW, maxCap = cosWBRightModuleMinW, cosWBRightMaxW
	}
	maxW := a.cosWBRightMaxForWindow(c)
	if maxW > maxCap {
		maxW = maxCap
	}
	// 可视 4px、抓取带 10px（向面板内外各延伸 3px）；可聚焦，方向键 16px / Shift 64px / Home-End。
	h := ui.Box(c.Key(s.key("wb-right-resize"))).Absolute().Left(-3).Top(0).Bottom(0).Width(10).
		Cursor(ui.CursorResizeColumn).Focusable().Role(ui.RoleSplitter).Label("调整右栏宽度").
		Value(fmt.Sprintf("%d px", int(a.cosWBRightEffectiveWidth(c, s, wb))))
	if wb.rightResizing || h.Hovered() {
		h.Background(p.Primary.Alpha(0.32))
	}
	if dx, _, ok := h.Dragged(); ok {
		if !wb.rightResizing {
			wb.rightResizing = true
			wb.rightDragFrom = a.cosWBRightEffectiveWidth(c, s, wb)
			wb.rightDragMoved = 0
		}
		wb.rightDragMoved -= dx // 左拖（dx<0）变宽，同 Orca：Left widens。
		w := wb.rightDragFrom + wb.rightDragMoved
		if w < minW {
			w = minW
		}
		if w > maxW {
			w = maxW
		}
		wb.rightWidth = w
	} else if wb.rightResizing {
		wb.rightResizing = false
		if wb.rightWidth != wb.rightDragFrom {
			cosWBSaveRightWidthUI(a, wb)
		}
	}
	if h.Focused() {
		step := float32(0)
		switch {
		case h.Shortcut(ui.Shift, ui.KeyLeft):
			step = 64
		case h.Shortcut(ui.Shift, ui.KeyRight):
			step = -64
		case h.Shortcut(0, ui.KeyLeft):
			step = 16
		case h.Shortcut(0, ui.KeyRight):
			step = -16
		}
		if step != 0 {
			w := a.cosWBRightEffectiveWidth(c, s, wb) + step
			if w < minW {
				w = minW
			}
			if w > maxW {
				w = maxW
			}
			wb.rightWidth = w
			cosWBSaveRightWidthUI(a, wb)
		} else if h.Shortcut(0, ui.KeyHome) {
			wb.rightWidth = minW
			cosWBSaveRightWidthUI(a, wb)
		} else if h.Shortcut(0, ui.KeyEnd) {
			wb.rightWidth = maxW
			cosWBSaveRightWidthUI(a, wb)
		}
	}
	if h.DoubleClicked() {
		if cosWBRightIsModuleTab(tab) {
			wb.rightWidth = cosWBRightModuleMinW
		} else {
			wb.rightWidth = 342
		}
		cosWBSaveRightWidthUI(a, wb)
	}
}

// cosWBSaveRightWidthUI 持久化右栏宽度到 settings.ui（应用级 UI 状态；不随会话/租户丢失）。
func cosWBSaveRightWidthUI(a *App, wb *cosWBState) {
	if a == nil || wb == nil {
		return
	}
	if a.settingsTree == nil && a.launchTree == nil {
		return // 单元测试/未加载设置时不写
	}
	w := wb.rightWidth
	if w < 220 {
		w = 220
	}
	if w > cosWBRightMaxW {
		w = cosWBRightMaxW
	}
	a.sbSaveUI(map[string]any{"cosWorkbenchRightWidth": float64(w)})
}

// cosWBLoadRightWidthFromUI 应用设置加载/广播时恢复右栏宽度（Orca：面板宽度是窗口级持久状态）。
func cosWBLoadRightWidthFromUI(tree map[string]any) {
	u, _ := tree["ui"].(map[string]any)
	if u == nil {
		return
	}
	v, ok := u["cosWorkbenchRightWidth"].(float64)
	if !ok {
		return
	}
	w := float32(v)
	if w < 220 {
		w = 220
	}
	if w > cosWBRightMaxW {
		w = cosWBRightMaxW
	}
	wb := cosWBGet()
	if !wb.rightResizing {
		wb.rightWidth = w
	}
}

// cosWBRightTabsPanel 非待办 tab 的右栏外框（与待办右栏同宽同分隔线）。
// 模块 tab 画原页面（订单/看板/客户/库存/分析/资料/全部任务/规则摘要），主区仍是会话；
// 模块视图自带 52px 标题带，所以模块态去掉外框左右 10px padding，让它的 24px gutter 生效。
func (a *App) cosWBRightTabsPanel(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState, tab string) {
	pad := float32(10)
	if cosWBRightIsModuleTab(tab) {
		pad = 0
	}
	pw := a.cosWBRightEffectiveWidth(c, s, wb)
	defer cosSetHeaderFrameW(pw - 2*pad)()
	ui.Column(c).Width(pw).Shrink(0).FillHeight().Padding(0, pad, 8, pad).
		BorderWidth(0, 0, 0, 1).BorderColor(p.Border.Alpha(0.7)).Children(func() {
		a.cosWBRightHeader(c, s, p, wb)
		ui.Column(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
			cosWBEmbeddedModule = true
			defer func() { cosWBEmbeddedModule = false }()
			switch tab {
			case cosWBRightTabMessages:
				a.cosmentionsContent(c, s, p)
			case cosWBRightTabTasks:
				a.cosIATasksContent(c, s, p)
			case cosWBRightTabBoard:
				a.cosWorkbenchBoardView(c, s, p)
			case cosWBRightTabOrders:
				a.cosWorkbenchOrdersView(c, s, p)
			case cosWBRightTabCustomers:
				a.cosWorkbenchCustomersView(c, s, p)
			case cosWBRightTabInventory:
				a.cosWorkbenchInventoryView(c, s, p)
			case cosWBRightTabAnalysis:
				a.cosWorkbenchAnalysisView(c, s, p)
			case cosWBRightTabOps:
				a.cosOpsIntelContent(c, s, p)
			case cosWBRightTabDocs:
				a.cosWorkbenchDocsView(c, s, p)
			case cosWBRightTabRules:
				a.cosWBRightRulesTab(c, s, p)
			}
		})
		// 最后画：覆盖在右栏左缘之上，保证能抓到拖动（同原生侧栏 sbResizeHandle）。
		a.cosWBRightResizeHandle(c, s, p, wb)
	})
}

// cosWBDrawerOverlay 窄屏右栏抽屉（C-01，与无人车 cosUVDDrawerOverlay 同口径）：
// 覆盖在会话之上，遮罩点击/关闭按钮/Esc 均可关；抽屉内复用同一右栏 header 与模块内容。
func (a *App) cosWBDrawerOverlay(c *ui.Context, s *cosPanel, p *theme.Palette, wi *cosWorkInboxState, wb *cosWBState, d *cosWorkInboxResp) {
	if c == nil || wb == nil {
		return
	}
	tab := cosWBRightActiveTab(s, wb)
	label := "待办"
	if def := cosWBRightTabByID(tab); def != nil {
		label = def.label
	}
	ui.Overlay(c, func() {
		back := ui.ButtonBase(c.Key(s.key("wb-drawer-back"))).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Label("关闭右栏").Background(p.Foreground.Alpha(0.18))
		if back.Clicked() {
			wb.rightDrawerOpen = false
			wb.rightMenuOpen = false
			return
		}
		w := float32(720)
		if winW, _ := c.Size(); winW > 0 {
			if m := winW - 24; m < w {
				w = m
			}
		}
		if w < 280 {
			w = 280
		}
		panel := ui.Column(c.Key(s.key("wb-drawer"))).Absolute().Top(0).Right(0).Bottom(0).Width(w).
			Background(p.Background).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).
			Shadow(-18, 0, 44, 0, ui.RGBA(15, 23, 42, 0.18)).Modal()
		if panel.OverlayShortcut(0, ui.KeyEscape) {
			wb.rightDrawerOpen = false
			wb.rightMenuOpen = false
			return
		}
		panel.Children(func() {
			ui.Row(c).FillWidth().Shrink(0).Padding(8, 12, 2, 12).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "模块 · "+label).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
					Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				if mgBtn(c.Key(s.key("wb-drawer-close")), p, btnOpt{V: btnGhost, Sm: true, Label: "关闭"}).Shrink(0).Clicked() {
					wb.rightDrawerOpen = false
					wb.rightMenuOpen = false
				}
			})
			ui.Column(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
				oldW := cosWBRightDrawerW
				cosWBRightDrawerW = w
				defer func() { cosWBRightDrawerW = oldW }()
				a.cosWorkbenchRight(c, s, p, wi, wb, d)
			})
		})
	})
}

// cosWBRightBoardTab 看板 tab：真实 value stream 摘要（只读）。
func (a *App) cosWBRightBoardTab(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosWorkbenchEnsureStream(s)
	st := cosWorkbenchGet()
	ui.Row(c).FillWidth().Shrink(0).Padding(4, 6, 2, 6).AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, "价值流看板").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
			Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		if mgBtn(c.Key(s.key("wb-rt-board-open")), p, btnOpt{V: btnGhost, Sm: true, Label: "打开看板"}).Shrink(0).Clicked() {
			a.cosEnterSection(s, cosSecBrief)
		}
	})
	var vs *cosValueStream
	if st.data != nil {
		vs = st.data.ValueStream
	}
	if st.err != "" && (st.data == nil || vs == nil) {
		cosErrLine(c, p, "看板读取失败："+st.err)
		return
	}
	if st.loading && vs == nil {
		ui.Text(c, "看板加载中…").FontSize(textXs).TextColor(p.MutedForeground).Padding(4, 6, 4, 6)
		return
	}
	if vs == nil {
		ui.Text(c, "价值流看板暂无数据（快照未返回 value_stream，不补 0）。").
			FontSize(textXs).TextColor(p.MutedForeground).Padding(4, 6, 4, 6).Wrap()
		return
	}
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(0, 6, 8, 6).Children(func() {
			asOf := strings.TrimSpace(vs.AsOfLabel)
			if asOf == "" && st.data != nil {
				asOf = strings.TrimSpace(st.data.AsOfLabel)
			}
			ui.Text(c, "数据截至 "+orDash(asOf)).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			if !vs.Available {
				ui.Text(c, "当前租户没有盛包 waylink 插件：11 环全部未接入（不造假数）。").
					FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
				return
			}
			counts := fmt.Sprintf("红 %d · 黄 %d · 绿 %d · 未接入 %d",
				vs.Summary.Red, vs.Summary.Yellow, vs.Summary.Green, vs.Summary.Unavailable)
			if vs.Summary.SignalOnly > 0 {
				counts += fmt.Sprintf(" · 仅信号 %d", vs.Summary.SignalOnly)
			}
			ui.Text(c, counts).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			ui.Text(c, cosValueStreamHeadline(vs)).FontSize(textSm).FontWeight(600).
				TextColor(p.Foreground).Margin(6, 0, 0, 0).Wrap()
			// 建议条 ≤3：只用后端口径（红/黄环样本、同单最严）；空就不编。
			sugs := cosValueStreamSuggestions(vs)
			ui.Text(c, fmt.Sprintf("建议先看（最多 3 条 · 当前 %d 条）", len(sugs))).
				FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(8, 0, 0, 0)
			if len(sugs) == 0 {
				ui.Text(c, "当前没有红/黄环可给建议（不编）。").FontSize(textXs).
					TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
			} else {
				for i := range sugs {
					g := sugs[i]
					order := strings.TrimSpace(g.OrderNo)
					if order == "" {
						order = strings.TrimSpace(g.ExternalID)
					}
					tone := "黄"
					if cosSevRank(g.Severity) == 0 {
						tone = "红"
					}
					fg, _ := cosOrcaTone(p, tone)
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Margin(4, 0, 0, 0).Children(func() {
						ui.Text(c, orDash(g.Rule)).FontSize(textXs).FontWeight(600).TextColor(fg).Shrink(0)
						ui.Text(c, fmt.Sprintf("%s · %s", orDash(order), orDash(g.Title))).FontSize(textXs).
							TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(2).Wrap()
						if strings.TrimSpace(g.ExternalID) != "" {
							if mgBtn(c.Key(s.key("wb-rt-board-order-"+itoa(i))), p, btnOpt{V: btnGhost, Sm: true, Label: "看单"}).Shrink(0).Clicked() {
								a.cosOpenOrderByNo(s, g.ExternalID)
							}
						}
					})
				}
			}
			// 红/黄环列表：环号+名+状态+样本单号；未接入/绿环不进此列表。
			rings := make([]cosValueStreamRing, 0, len(vs.Rings))
			for _, r := range vs.Rings {
				if r.Connected && (r.Status == "红" || r.Status == "黄") {
					rings = append(rings, r)
				}
			}
			ui.Text(c, fmt.Sprintf("红/黄环（%d）", len(rings))).FontSize(textXs).FontWeight(600).
				TextColor(p.Foreground).Margin(8, 0, 0, 0)
			if len(rings) == 0 {
				ui.Text(c, "当前没有红/黄环（未接入环不参与判断）。").FontSize(textXs).
					TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
				return
			}
			shownRings := rings
			if len(shownRings) > cosWBRightRingLimit {
				shownRings = shownRings[:cosWBRightRingLimit]
			}
			for i := range shownRings {
				r := shownRings[i]
				ui.Column(c).FillWidth().Shrink(0).Margin(3, 0, 0, 0).Padding(4, 6).Radius(6).
					Border(1, p.Border.Alpha(0.85)).Background(p.Card).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Children(func() {
						ui.Text(c, r.Ring+" "+r.Name).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).
							Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
						fg, bg := cosOrcaTone(p, cosValueRingStatusTone(r.Status))
						ui.Text(c, r.Status).FontSize(textXs).FontWeight(600).TextColor(fg).
							Padding(1, 5).Radius(4).Background(bg).Shrink(0)
					})
					sampleLine := "样本单：暂无样本单（不编）"
					if len(r.Samples) > 0 {
						smp := r.Samples[0]
						no := strings.TrimSpace(smp.OrderNo)
						if no == "" {
							no = strings.TrimSpace(smp.ExternalID)
						}
						sampleLine = "样本单：" + orDash(no)
						if cst := strings.TrimSpace(smp.Customer); cst != "" {
							sampleLine += " · " + cst
						}
					}
					ui.Text(c, sampleLine).FontSize(textXs).TextColor(p.MutedForeground).
						Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
				})
			}
			if len(rings) > len(shownRings) {
				ui.Text(c, fmt.Sprintf("另有 %d 个红/黄环未展开，点「打开看板」查看全部。", len(rings)-len(shownRings))).
					FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
			}
		})
	})
}

// cosWBRightOrdersTab 订单 tab：订单中心状态真实摘要（只读），惰性触发既有列表 loader。
func (a *App) cosWBRightOrdersTab(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosOCGetState()
	cosOCSyncTenant(st, s)
	lst := st.list
	if lst == nil {
		lst = &cosOrderListState{limit: 20}
		st.list = lst
	}
	// 进入订单 tab 惰性触发既有 loader：listStarted 由订单中心共用，换租户重置；
	// 渲染每帧再次进来时不再重复请求（沿用 loading/tenant 判重）。
	if !st.listStarted {
		st.listStarted = true
		a.cosOrderListReload(s, lst)
	}
	ui.Row(c).FillWidth().Shrink(0).Padding(4, 6, 2, 6).AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, "订单摘要").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
			Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		if mgBtn(c.Key(s.key("wb-rt-orders-open")), p, btnOpt{V: btnGhost, Sm: true, Label: "打开订单"}).Shrink(0).Clicked() {
			a.cosEnterSection(s, cosSecOrders)
		}
	})
	if lst.err != "" && len(lst.rows) == 0 {
		cosErrLine(c, p, "订单读取失败："+lst.err)
		if mgBtn(c.Key(s.key("wb-rt-orders-retry")), p, btnOpt{V: btnGhost, Sm: true, Label: "重试"}).Shrink(0).Clicked() {
			a.cosOrderListReload(s, lst)
		}
		return
	}
	if (lst.loading || lst.busy) && len(lst.rows) == 0 {
		ui.Text(c, "订单加载中…").FontSize(textXs).TextColor(p.MutedForeground).Padding(4, 6, 4, 6)
		return
	}
	if len(lst.rows) == 0 {
		ui.Text(c, "没有找到订单").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Padding(4, 6, 0, 6)
		ui.Text(c, "当前筛选下无结果；可点「打开订单」调整筛选（不补数）。").
			FontSize(textXs).TextColor(p.MutedForeground).Padding(0, 6, 4, 6).Wrap()
		return
	}
	head := cosOCListCountText(lst)
	if lst.busy {
		head += " · 更新中…"
	}
	ui.Text(c, head).FontSize(textXs).TextColor(p.MutedForeground).Padding(2, 6, 3, 6).Wrap()
	shown := lst.rows
	if len(shown) > cosWBRightOrderLimit {
		shown = shown[:cosWBRightOrderLimit]
	}
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(0, 6, 8, 6).Children(func() {
			for i := range shown {
				o := shown[i]
				title := strings.TrimSpace(o.OrderNo)
				if title == "" {
					title = orDash(o.ExternalID)
				}
				keyID := strings.TrimSpace(o.ExternalID)
				if keyID == "" {
					keyID = itoa(i)
				}
				b := ui.ButtonBase(c.Key(s.key("wb-rt-order-"+keyID))).FillWidth().Shrink(0).
					Radius(7).Padding(5, 6).AlignItems(ui.Start).Label(title)
				if st.selectedID == o.ExternalID && o.ExternalID != "" {
					b.Background(p.SidebarAccent)
				} else if b.Hovered() {
					b.Background(rowHover(p))
				}
				b.Children(func() {
					ui.Column(c).FillWidth().MinWidth(0).Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Children(func() {
							ui.Text(c, title).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).
								Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
							g2Badge(c, cosFSLabel(o.FulfillmentStatus), cosFSInk(p, o.FulfillmentStatus), ui.Color{}, p.Border)
						})
						meta := "客户 " + orDash(o.Customer) + " · 业务日 " + orDash(o.BusinessDate)
						if o.AgeDays > 0 {
							meta += fmt.Sprintf(" · 账龄 %d 天", o.AgeDays)
						}
						if len(o.RuleHits) > 0 {
							meta += " · " + o.RuleHits[0].Rule
							if len(o.RuleHits) > 1 {
								meta += fmt.Sprintf(" +%d", len(o.RuleHits)-1)
							}
						}
						ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).
							Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
					})
				})
				if b.Clicked() {
					if strings.TrimSpace(o.ExternalID) != "" {
						st.tab = cosOCTabCenter
						a.cosOrderCenterSelect(s, st, o.ExternalID)
					}
					a.cosEnterSection(s, cosSecOrders)
				}
			}
			if len(lst.rows) > len(shown) {
				ui.Text(c, fmt.Sprintf("其余 %d 单未显示（最多显示 %d 行），点「打开订单」查看全部。",
					len(lst.rows)-len(shown), cosWBRightOrderLimit)).
					FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
			}
		})
	})
}

// cosWBRightRulesTab 规则 tab：业务规则只读摘要（不渲染启停/修改按钮）。
func (a *App) cosWBRightRulesTab(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosrulesGetState()
	cur, _ := s.client.tenantInfo()
	if !st.fetching && (st.tenant != cur || (st.data == nil && st.err == "")) {
		a.cosrulesFetch(s)
	}
	ui.Row(c).FillWidth().Shrink(0).Padding(4, 6, 2, 6).AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, "业务规则").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
			Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		if mgBtn(c.Key(s.key("wb-rt-rules-open")), p, btnOpt{V: btnGhost, Sm: true, Label: "打开规则"}).Shrink(0).Clicked() {
			// 统一壳内：进「资料 · 规则口径」只读页（右栏模块），不跳回旧业务规则页（旧壳）。
			a.cosEnterSection(s, cosSecWorkspaceFiles)
			// enter 会重置 docsTab=files；资料视图首帧还会 cosIASyncTenant 重置一次——先同步再设目标 tab。
			cosIASyncTenant(cosIAGetState(), s)
			cosIAGetState().docsTab = "rules"
		}
	})
	if st.tenant == cur && st.err != "" {
		if cosHumanTenantUnavailable(st.err) {
			ui.Text(c, cosHumanTenantUnavailableNotice("业务规则")).FontSize(textXs).
				TextColor(p.MutedForeground).Padding(4, 6, 4, 6).Wrap()
			return
		}
		cosErrLine(c, p, st.err)
		if mgBtn(c.Key(s.key("wb-rt-rules-retry")), p, btnOpt{V: btnGhost, Sm: true, Label: "重试"}).Shrink(0).Clicked() {
			a.cosrulesFetch(s)
		}
		return
	}
	if st.data == nil || st.tenant != cur {
		if st.loading || st.fetching {
			ui.Text(c, "规则加载中…").FontSize(textXs).TextColor(p.MutedForeground).Padding(4, 6, 4, 6)
		} else {
			ui.Text(c, "规则暂无数据（不补数）。").FontSize(textXs).TextColor(p.MutedForeground).
				Padding(4, 6, 4, 6).Wrap()
		}
		return
	}
	br := st.data
	meta := fmt.Sprintf("业务规则 %d 条", len(br.Rules))
	if bd := strings.TrimSpace(br.BusinessDay); bd != "" {
		meta += " · 业务日 " + bd
	}
	if v := strings.TrimSpace(br.Version); v != "" {
		meta += " · v" + v
	}
	ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Padding(2, 6, 3, 6).Wrap()
	if len(br.Rules) == 0 {
		ui.Text(c, "当前没有可展示的业务规则（接口未返回规则定义）。").FontSize(textXs).
			TextColor(p.MutedForeground).Padding(4, 6, 4, 6).Wrap()
		return
	}
	shown := br.Rules
	if len(shown) > cosWBRightRuleLimit {
		shown = shown[:cosWBRightRuleLimit]
	}
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(0, 6, 8, 6).Children(func() {
			for i := range shown {
				r := shown[i]
				ui.Column(c).FillWidth().Shrink(0).Padding(5, 6).Radius(7).Margin(0, 0, 4, 0).
					Border(1, p.Border.Alpha(0.85)).Background(p.Card).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Children(func() {
						ui.Text(c, orDash(r.ID)).FontSize(textXs).FontWeight(600).TextColor(cosPrimaryInk(p)).Shrink(0)
						ui.Text(c, orDash(r.Title)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).
							Grow(1).MinWidth(0).MaxLines(2).Wrap()
					})
					parts := make([]string, 0, 2)
					if owner := cosRuleOwnerText(r); owner != "" {
						parts = append(parts, "负责人 "+owner)
					}
					if th := cosRuleThresholdText(r); th != "" {
						parts = append(parts, "阈值 "+th)
					}
					if len(parts) > 0 {
						ui.Text(c, strings.Join(parts, " · ")).FontSize(textXs).
							TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
					}
				})
			}
			if len(br.Rules) > len(shown) {
				ui.Text(c, fmt.Sprintf("其余 %d 条未显示（最多显示 %d 条），点「打开规则」查看全部。",
					len(br.Rules)-len(shown), cosWBRightRuleLimit)).
					FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
			}
		})
	})
}
