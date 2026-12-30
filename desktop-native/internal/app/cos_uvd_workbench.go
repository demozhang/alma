package app

// 无人车统一工作台（2026-12-30 / 创始人「无人车 COS 改成盛包同款 Orca 统一工作台模板」）。
//
// 盛包（非无人车）已经升级到 Orca 统一工作台壳：左 sidebar + 中间会话 + 右 activity bar 模块面板。
// 无人车租户此前仍走旧 cosLegacyNavList 全量导航与旧独立页面外观（cosBriefContent 等）。
// 本文件把无人车也套进同一套统一工作台壳，但填无人车真实内容、不套盛包业务：
//   - 主区（中间）= 无人车真实「今日运营」（cosUnmannedBriefContent：报警横幅 / 今日任务 / 车辆 /
//     值班解释 / 进行中与待发任务 / 排车·派车·换车·装卸确认，全部既有真实动作与权限闸不变）；
//   - 右栏 = 无人车真实功能模块（报警/待卸、通知、财务对账、车辆、排布、计费、线路车效、工作账本、
//     工作区文件），点哪个右栏展示哪个模块的真实内容，主区保持今日运营；深链/侧栏切换同样可达；
//   - 左 sidebar = 无人车真实功能列（cos_workbench_tenant_align.go 的 cosUVDWorkbenchSidebarNav）。
//
// 不新增写口、不造假入口、不渲染盛包岗位 Agent/流程看板/订单中心/客户/库存/分析；
// 右栏模块内容复用既有 cosSecOpsAlerts/cosSecNotify/cosSecReconcile/cosSecVehicles/cosSecPlan/
// cosSecBilling/cosSecVehicleOps/cosSecWorkLedger/cosSecWorkspaceFiles 页面实现（只读/权限闸不变）。

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	cosUVDRightDefaultW = 480 // 无人车右栏默认宽（模块内容以卡片/列表为主，不需要盛包表格的 720）
	cosUVDRightMinW     = 360
	cosUVDRightMaxW     = 720
)

// cosUVDRightTabDef 无人车右栏功能模块（顺序=界面顺序）。sec 即模块对应的分区，
// 渲染时复用该分区既有页面实现；不含盛包专属（订单中心/客户/库存/分析/流程看板/规则）。
type cosUVDRightTabDef struct {
	sec   string
	label string
}

var cosUVDRightTabDefs = []cosUVDRightTabDef{
	{cosSecOpsAlerts, "报警"},
	{cosSecNotify, "通知"},
	{cosSecReconcile, "财务对账"},
	{cosSecVehicles, "车辆"},
	{cosSecPlan, "排布"},
	{cosSecBilling, "计费"},
	{cosSecVehicleOps, "线路车效"},
	{cosSecWorkLedger, "工作账本"},
	{cosSecWorkspaceFiles, "工作区文件"},
}

func cosUVDRightTabBySec(sec string) *cosUVDRightTabDef {
	for i := range cosUVDRightTabDefs {
		if cosUVDRightTabDefs[i].sec == sec {
			return &cosUVDRightTabDefs[i]
		}
	}
	return nil
}

// cosUVDRightActiveTab 右栏当前模块：由 section 派生；工作台/今日运营（主区内容）默认「报警/待卸」。
func cosUVDRightActiveTab(s *cosPanel) string {
	if s == nil {
		return cosSecOpsAlerts
	}
	if cosUVDRightTabBySec(s.section) != nil {
		return s.section
	}
	return cosSecOpsAlerts
}

// cosUVDRightState 无人车右栏 UI 态（收起/宽度/菜单/拖拽）。与盛包 cosWBState 分离，避免串状态。
type cosUVDRightState struct {
	collapsed bool
	width     float32
	menuOpen  bool
	resizing  bool
	dragFrom  float32
	dragMoved float32
}

var cosUVDRightSt *cosUVDRightState

func cosUVDRightGet() *cosUVDRightState {
	if cosUVDRightSt == nil {
		cosUVDRightSt = &cosUVDRightState{width: cosUVDRightDefaultW}
	}
	if cosUVDRightSt.width < cosUVDRightMinW {
		cosUVDRightSt.width = cosUVDRightDefaultW
	}
	return cosUVDRightSt
}

// cosUVDWorkbenchContent 无人车统一工作台壳（三栏：左 sidebar 由 sidebar.go 画，这里画 主区+右栏）。
func (a *App) cosUVDWorkbenchContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s == nil || s.client == nil {
		return
	}
	if !cosTenantIsUnmanned(s) {
		cosEmptyLine(c, p, "当前租户不是无人车租户。")
		return
	}
	rs := cosUVDRightGet()
	ui.Row(c).Grow(1).FillWidth().MinHeight(0).Children(func() {
		// 主区：无人车真实今日运营 + 底部统一 COS 助手输入区（对齐盛包 composer；点发送才发，不自动发）。
		ui.Column(c).Grow(1).MinWidth(0).MinHeight(0).FillHeight().Children(func() {
			if rs.collapsed {
				ui.Row(c).FillWidth().Shrink(0).Padding(4, 8, 8, 0).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Grow(1)
					if mgBtn(c.Key(s.key("uvd-right-expand")), p, btnOpt{V: btnGhost, Sm: true, Label: "展开右栏"}).Shrink(0).Clicked() {
						rs.collapsed = false
					}
				})
			}
			a.cosUnmannedBriefContent(c, s, p)
			if cosAskGet().open {
				a.cosAskDrawerView(c, s, p)
			} else {
				a.cosUVDComposer(c, s, p)
			}
		})
		// 右栏：activity bar + 模块内容。
		if !rs.collapsed {
			a.cosUVDRightPanel(c, s, p, rs)
		}
	})
}

// cosUVDComposer 无人车工作台底部统一 COS 助手输入区（对齐盛包 composer：rounded-xl 卡片 + 多行
// 输入 + 模型标签 + 圆形发送）。只在你点发送/回车后发送（不自动发）；走既有 COS 助手数据线程
// （cosAskBarSend → cosAskOpenData → /chat），发送后抽屉展开显示回复；不恢复旧「问 COS 助手」单行底栏。
func (a *App) cosUVDComposer(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosAskGet()
	submitKey := "Enter"
	if sk, _ := a.settingAt("keybindings.sendMessage").(string); sk != "" {
		submitKey = sk
	}
	ui.Column(c).FillWidth().Shrink(0).Padding(8, 16, 16, 16).Children(func() {
		ui.Column(c).FillWidth().MaxWidth(736).AlignSelf(ui.Center).Children(func() {
			ui.Column(c).FillWidth().Padding(6).Radius(12).
				Border(1, p.Border).Background(p.ComposerBg).Children(func() {
				ta := ui.TextAreaBase(c.Key(s.key("uvd-ask-in")), &st.input)
				ta.FillWidth().MinWidth(0).Lines(1, 8).MinHeight(48).Padding(4, 6, 2, 6).
					FontSize(14).LineHeight(1.5).TextColor(p.Foreground).
					Background(ui.Transparent).BorderWidth(0).
					Placeholder("问 COS 助手…（查无人车台账，只读）").
					OnTextKey(func(k ui.TextKey) bool {
						if k.Composing() {
							return false
						}
						if kbSFormat(k.Mods, k.Key) == submitKey {
							if st.busy {
								return true // 查询中：不重复发送，也不插入换行
							}
							if strings.TrimSpace(k.Text()) != "" {
								a.cosAskBarSend(s, k.Text())
								k.SetText("")
								st.input = ""
							}
							return true
						}
						return false
					})
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Margin(2, 0, 0, 0).Children(func() {
					ui.Box(c).Grow(1)
					ui.Text(c, "COS 助手").FontSize(textXs).TextColor(p.MutedForeground).
						Shrink(0).MaxWidth(240).MaxLines(1).Ellipsis("…")
					sendDisabled := st.busy || strings.TrimSpace(st.input) == ""
					sb := ui.ButtonBase(c.Key(s.key("uvd-ask-send"))).Size(32, 32).Radius(16).
						Justify(ui.Center).AlignItems(ui.Center).Label("发送").Tooltip("发送").Disabled(sendDisabled)
					sb.M3DisabledUndimmed()
					bg, fg := p.Primary, p.PrimaryForeground
					switch {
					case st.busy:
						bg, fg = p.Muted, p.MutedForeground
					case sendDisabled:
						bg, fg = p.Muted, p.MutedForeground.Alpha(0.6)
					case sb.Hovered():
						bg = p.Primary.Alpha(0.9)
					}
					sb.Background(bg).Children(func() {
						if st.busy {
							mcIconSwap(c, "uvd-ask-busy", luLoaderCircle, 15, fg, 0, 0, 900*time.Millisecond)
						} else {
							ui.Icon(c, cosICArrowUp).Size(16, 16).TextColor(fg)
						}
					})
					if sb.Clicked() && !sendDisabled {
						a.cosAskBarSend(s, st.input)
						st.input = ""
					}
				})
			})
		})
	})
}

// cosUVDRightPanel 无人车右栏：顶部 activity bar（当前模块胶囊 + 图标 tab + … 菜单 + 收起），
// 下面渲染当前模块的真实内容（复用既有页面实现），左缘拖动调宽。
func (a *App) cosUVDRightPanel(c *ui.Context, s *cosPanel, p *theme.Palette, rs *cosUVDRightState) {
	tab := cosUVDRightActiveTab(s)
	ui.Column(c).Width(a.cosUVDRightEffectiveWidth(c, rs)).Shrink(0).FillHeight().Padding(0, 10, 8, 10).
		BorderWidth(0, 0, 0, 1).BorderColor(p.Border.Alpha(0.7)).Children(func() {
		a.cosUVDRightHeader(c, s, p, rs, tab)
		ui.Column(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
			a.cosUVDRightModuleContent(c, s, p, tab)
		})
		a.cosUVDRightResizeHandle(c, s, p, rs)
	})
}

// cosUVDRightVisibleDefs 右栏可见模块（对当前租户不可用的不渲染，与侧栏 cosNavEntryHidden 同口径）。
func cosUVDRightVisibleDefs(s *cosPanel) []cosUVDRightTabDef {
	curT := ""
	if s != nil && s.client != nil {
		curT, _ = s.client.tenantInfo()
	}
	out := make([]cosUVDRightTabDef, 0, len(cosUVDRightTabDefs))
	for _, td := range cosUVDRightTabDefs {
		if cosNavEntryHidden(curT, td.sec) {
			continue
		}
		out = append(out, td)
	}
	return out
}

// cosUVDRightHeader 无人车右栏 activity bar（对齐盛包 cosWBRightHeader：当前模块胶囊带名字，
// 其余图标 tab 按可用宽装填，放不下进「…」菜单；最右收起）。
func (a *App) cosUVDRightHeader(c *ui.Context, s *cosPanel, p *theme.Palette, rs *cosUVDRightState, tab string) {
	tabs := cosUVDRightVisibleDefs(s)
	if len(tabs) == 0 {
		return
	}
	if cosUVDRightTabBySec(tab) == nil {
		tab = tabs[0].sec
	}
	width := a.cosUVDRightEffectiveWidth(c, rs)
	const tabHit = 32
	activeW := float32(33)
	if def := cosUVDRightTabBySec(tab); def != nil {
		activeW += float32(len([]rune(def.label))) * 12
	}
	avail := width - 8 - 28 - 28 - 10
	visible := map[string]bool{tab: true}
	used := activeW + 2
	for _, td := range tabs {
		if td.sec == tab {
			continue
		}
		if used+tabHit+2 <= avail {
			used += tabHit + 2
			visible[td.sec] = true
		}
	}
	ui.Row(c).FillWidth().Padding(4, 4, 4, 4).AlignItems(ui.Center).Gap(2).Children(func() {
		for _, td := range tabs {
			td := td
			on := td.sec == tab
			if !visible[td.sec] {
				continue
			}
			key := s.key("uvd-rtab-" + td.sec)
			if on {
				b := ui.ButtonBase(c.Key(key)).Shrink(0).Height(28).Radius(7).Padding(0, 7).
					AlignItems(ui.Center).Gap(4).Label(td.label).Tooltip(td.label).Background(p.Muted).KeepFocus()
				b.Children(func() {
					ui.Icon(c, cosSectionIcon(td.sec)).Size(15, 15).TextColor(p.Foreground).Shrink(0)
					ui.Text(c, td.label).FontSize(cosTextMeta).FontWeight(600).TextColor(p.Foreground).MaxLines(1)
				})
				if b.Clicked() {
					a.cosUVDEnterModule(s, td.sec)
				}
				continue
			}
			b := ui.ButtonBase(c.Key(key)).Shrink(0).Size(32, 32).Radius(7).
				Justify(ui.Center).AlignItems(ui.Center).Label(td.label).Tooltip(td.label).KeepFocus()
			if b.Hovered() {
				b.Background(rowHover(p))
			}
			b.Children(func() {
				ui.Icon(c, cosSectionIcon(td.sec)).Size(15, 15).TextColor(p.MutedForeground)
			})
			if b.Clicked() {
				a.cosUVDEnterModule(s, td.sec)
			}
		}
		ui.Box(c).Grow(1).Basis(0).MinWidth(0)
		// … 功能模块菜单：列出全部模块（图标+名字），点哪项右栏切哪项。
		open := rs.menuOpen
		more := ui.ButtonBase(c.Key(s.key("uvd-rtab-more"))).Shrink(0).Size(28, 28).Radius(7).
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
			rs.menuOpen = !rs.menuOpen
			open = rs.menuOpen
		}
		ui.PopoverBase(c, more, &open, func(panel ui.Element) {
			panel.Margin(sgMenuGap, 0, 0, 0)
			popShadow(panel.Width(212).Radius(radiusMd).Clip().Background(p.Popover).Border(1, p.Border), p)
			panel.Children(func() {
				ui.Column(c).Padding(4).Children(func() {
					ui.Text(c, "功能模块").FontSize(cosTextMeta).TextColor(p.MutedForeground).Padding(2, 6, 3, 6)
					for _, td := range tabs {
						td := td
						row := ui.ButtonBase(c.Key(s.key("uvd-rtab-menu-"+td.sec))).FillWidth().Shrink(0).
							Height(28).Padding(0, 8).Radius(6).AlignItems(ui.Center).Gap(8).Label(td.label).KeepFocus()
						if td.sec == tab {
							row.Background(p.Muted)
						} else if row.Hovered() {
							row.Background(rowHover(p))
						}
						row.Children(func() {
							ui.Icon(c, cosSectionIcon(td.sec)).Size(14, 14).TextColor(p.Foreground).Shrink(0)
							ui.Text(c, td.label).FontSize(cosTextRow).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
							if td.sec == tab {
								ui.Text(c, "当前").FontSize(cosTextMeta).TextColor(p.MutedForeground).Shrink(0)
							}
						})
						if row.Clicked() {
							a.cosUVDEnterModule(s, td.sec)
							open = false
							rs.menuOpen = false
						}
					}
				})
			})
		})
		rs.menuOpen = open
		// 收起右栏（主区收起后仍有「展开右栏」入口）。
		cl := ui.ButtonBase(c.Key(s.key("uvd-rtab-collapse"))).Shrink(0).Size(28, 28).Radius(7).
			Justify(ui.Center).AlignItems(ui.Center).Label("收起右栏").Tooltip("收起右栏").KeepFocus()
		if cl.Hovered() {
			cl.Background(rowHover(p))
		}
		cl.Children(func() {
			ui.Icon(c, luPanelLeftDashed).Size(15, 15).TextColor(p.MutedForeground)
		})
		if cl.Clicked() {
			rs.collapsed = true
			rs.menuOpen = false
		}
	})
}

// cosUVDEnterModule 右栏/侧栏点击模块：清菜单态并进入该分区（主区仍今日运营，右栏切到该模块）。
func (a *App) cosUVDEnterModule(s *cosPanel, sec string) {
	rs := cosUVDRightGet()
	rs.menuOpen = false
	if s != nil && s.section != sec {
		a.cosEnterSection(s, sec)
	}
}

// cosUVDRightModuleContent 右栏当前模块的真实内容（复用既有页面实现；只读/权限闸不变）。
// 置 cosWBEmbeddedModule 让模块内的 cosOrcaHeader 用 44px 嵌入态（不重复标题，顶部 activity bar
// 胶囊已显示模块名；与盛包 cosWBRightTabsPanel 同口径）。
func (a *App) cosUVDRightModuleContent(c *ui.Context, s *cosPanel, p *theme.Palette, sec string) {
	cosWBEmbeddedModule = true
	defer func() { cosWBEmbeddedModule = false }()
	switch sec {
	case cosSecOpsAlerts:
		a.cosOpsAlertsContent(c, s, p)
	case cosSecNotify:
		a.cosNotifyContent(c, s, p)
	case cosSecReconcile:
		a.cosreconcileContent(c, s, p)
	case cosSecVehicles:
		a.cosvehiclesContent(c, s, p)
	case cosSecPlan:
		a.cosplanContent(c, s, p)
	case cosSecBilling:
		a.cosbillingContent(c, s, p)
	case cosSecVehicleOps:
		a.cosVehicleOpsContent(c, s, p)
	case cosSecWorkLedger:
		a.cosWLContent(c, s, p)
	case cosSecWorkspaceFiles:
		a.cosWorkspaceFilesContent(c, s, p)
	default:
		cosEmptyLine(c, p, "该模块当前不可用。")
	}
}

// cosUVDRightEffectiveWidth 无人车右栏实际宽度（默认 480，范围 360..720，窗口窄时按窗口上限）。
func (a *App) cosUVDRightEffectiveWidth(c *ui.Context, rs *cosUVDRightState) float32 {
	w := float32(cosUVDRightDefaultW)
	if rs != nil && rs.width > 0 {
		w = rs.width
	}
	if w < cosUVDRightMinW {
		w = cosUVDRightMinW
	}
	maxW := float32(cosUVDRightMaxW)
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
	if w > maxW {
		w = maxW
	}
	return w
}

// cosUVDRightResizeHandle 无人车右栏左缘拖动调宽（同盛包 cosWBRightResizeHandle 语义）。
func (a *App) cosUVDRightResizeHandle(c *ui.Context, s *cosPanel, p *theme.Palette, rs *cosUVDRightState) {
	if rs == nil {
		return
	}
	minW := float32(cosUVDRightMinW)
	maxW := a.cosUVDRightEffectiveWidth(c, rs)
	h := ui.Box(c.Key(s.key("uvd-right-resize"))).Absolute().Left(-3).Top(0).Bottom(0).Width(10).
		Cursor(ui.CursorResizeColumn).Focusable().Role(ui.RoleSplitter).Label("调整右栏宽度").
		Value(fmt.Sprintf("%d px", int(a.cosUVDRightEffectiveWidth(c, rs))))
	if rs.resizing || h.Hovered() {
		h.Background(p.Primary.Alpha(0.32))
	}
	if dx, _, ok := h.Dragged(); ok {
		if !rs.resizing {
			rs.resizing = true
			rs.dragFrom = a.cosUVDRightEffectiveWidth(c, rs)
			rs.dragMoved = 0
		}
		rs.dragMoved -= dx
		w := rs.dragFrom + rs.dragMoved
		if w < minW {
			w = minW
		}
		if w > maxW {
			w = maxW
		}
		rs.width = w
	} else if rs.resizing {
		rs.resizing = false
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
			w := a.cosUVDRightEffectiveWidth(c, rs) + step
			if w < minW {
				w = minW
			}
			if w > maxW {
				w = maxW
			}
			rs.width = w
		} else if h.Shortcut(0, ui.KeyHome) {
			rs.width = minW
		} else if h.Shortcut(0, ui.KeyEnd) {
			rs.width = maxW
		}
	}
	if h.DoubleClicked() {
		rs.width = cosUVDRightDefaultW
	}
}
