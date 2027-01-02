package app

// 无人车统一工作台（2026-12-31 / 创始人「UI 对齐盛包最新版本」：对话/Agent 会话为主场）。
//
// 盛包统一工作台（cosUnifiedWorkbenchContent + cosWorkbenchThread）主区已是 AI 会话主场：
// 左 sidebar + 中间「岗位 Agent 会话」（标题带/值班摘要/消息流/底部统一 composer）+ 右 activity bar。
// 无人车租户不再用旧「今日运营大页 + 底部旧单行 COS 助手」：主区同样走 AI 会话（无人车运营 Agent），
// 直接复用 cosWorkbenchThread 全链路（真流式/停止/重试/choices/深度/usage/模型选择器/图片/引用/slash/
// 会话查找/本地持久化），只把身份/摘要换成无人车真实数据，不另起一套 UVD 样式：
//   - 主区（中间）= 无人车运营 Agent 会话（cosUVDChatWorkbench → cosWorkbenchThread，identity=无人车运营）；
//   - 右栏 = 无人车真实功能模块（报警/待卸、通知、财务对账、车辆、排布、计费、线路车效、工作账本、
//     工作区文件；今日运营·任务与车辆也在右栏/侧栏真实入口）；
//   - 左 sidebar = 无人车真实功能列（cos_workbench_tenant_align.go 的 cosUVDWorkbenchSidebarNav）。
//
// 不新增写口、不造假入口、不渲染盛包岗位 Agent/流程看板/订单中心/客户/库存/分析/自动调度；
// 写动作沿用 owner/ops/viewer/控制台只读 + 确认 + 审计；语音 TinyASR 保留、回填不自动发送。

import (
	"fmt"
	"strings"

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
	{cosSecBrief, "今日运营"},
	{cosSecPatrol, "巡检"},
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

// cosUVDRightActiveTab 右栏当前模块：由 section 派生；工作台/会话（主区内容）默认「今日运营」。
func cosUVDRightActiveTab(s *cosPanel) string {
	if s == nil {
		return cosSecBrief
	}
	if cosUVDRightTabBySec(s.section) != nil {
		return s.section
	}
	return cosSecBrief
}

// cosUVDRightState 无人车右栏 UI 态（收起/宽度/菜单/拖拽）。与盛包 cosWBState 分离，避免串状态。
type cosUVDRightState struct {
	collapsed  bool
	width      float32
	menuOpen   bool
	resizing   bool
	dragFrom   float32
	dragMoved  float32
	drawer     bool   // 当前窗口宽下右栏是否为抽屉形态（仅本帧由布局计算得出）
	drawerOpen bool   // 窄屏抽屉是否打开
	lastSec    string // 上一帧分区：侧栏点模块时窄屏自动打开抽屉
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

// cosUVDWorkbenchContent 无人车统一工作台：主区=无人车运营 Agent 会话，右栏=无人车真实模块。
// 直接委托 cosUnifiedWorkbenchContent（其内部按无人车租户分流到 cosUVDChatWorkbench），
// 与盛包共用同一套 cosWorkbenchThread 会话壳，不另起 UVD 样式。
func (a *App) cosUVDWorkbenchContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosUnifiedWorkbenchContent(c, s, p)
}

// cosUVDChatWorkbench 无人车主区 AI 会话 + 右栏真实模块（cosUnifiedWorkbenchContent 的无人车分支）。
// 不拉盛包 work-inbox（nil wi/d），身份=无人车运营；成员目录按真实数据检验（404 菜单如实提示）。
func (a *App) cosUVDChatWorkbench(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s == nil || s.client == nil {
		return
	}
	if !cosTenantIsUnmanned(s) {
		cosEmptyLine(c, p, "当前租户不是无人车租户。")
		return
	}
	a.cosWBSyncTenant(s)
	a.cosUnmannedEnsure(s)
	// 成员目录（@通知/指派）：按真实数据检验；未部署/无成员目录时菜单里如实提示，不假成员。
	a.cosWBMentionMembersEnsure(s)
	wb := cosWBGet()
	// 响应式（UP0-11）：宽屏右栏固定并排；中/窄屏（390/768 等）右栏改抽屉，
	// 主区会话占满窗口，标题带「模块」按钮打开/收起，不再把聊天列挤没。
	winW := float32(0)
	if c != nil {
		winW, _ = c.Size()
	}
	sidebarOcc := float32(0)
	if a != nil {
		sidebarOcc = a.artSidebarOccupied()
	}
	rs := cosUVDRightGet()
	rs.drawer = cosUVDLayoutFor(winW, sidebarOcc) == cosUVDLayoutDrawer
	if rs.drawer {
		// 窄屏从侧栏点进具体模块（如巡检/报警）时自动打开抽屉；主会话区（工作台）不自动弹。
		if s.section != rs.lastSec && s.section != "" && s.section != cosSecWorkbench && cosUVDRightTabBySec(s.section) != nil {
			rs.drawerOpen = true
		}
		rs.lastSec = s.section
	}
	ui.Row(c).Grow(1).FillWidth().MinHeight(0).Children(func() {
		// 主区：无人车运营 Agent 会话（复用盛包 cosWorkbenchThread 全链路）。
		a.cosWorkbenchThread(c, s, p, nil, wb, nil)
		// 右栏：无人车真实功能模块（仅宽屏并排；抽屉在 Row 之后以 Overlay 画）。
		if !rs.drawer && !rs.collapsed {
			a.cosUVDRightPanel(c, s, p, rs)
		}
	})
	if rs.drawer && rs.drawerOpen {
		a.cosUVDDrawerOverlay(c, s, p, rs)
	}
	a.cosTaskFormOverlay(c, s, p) // 任务生成单浮层（open 才画；与抽屉叠放时在最上层；Esc/关闭保留结果）
}

// cosUVDThreadSubtitle 无人车工作台标题带副文案：按盛包模板显示当前真实计数（不显示盛包 0/0）。
// 数据尚未加载时不编数字，返回空串由调用方自然省略。
func cosUVDThreadSubtitle() string {
	st := cosUnmannedGet()
	if st == nil || st.tasks == nil {
		if st != nil && st.loading {
			return "今日运营读取中…"
		}
		return ""
	}
	t := st.tasks
	counts, _ := cosUVDTaskDisplayCounts(t)
	parts := []string{
		fmt.Sprintf("任务 %d", t.Total),
		fmt.Sprintf("在途 %d", cosUVDTaskStatusCount(counts, "enroute")),
		fmt.Sprintf("待发车 %d", cosUVDTaskStatusCount(counts, "planned")),
	}
	if v := st.veh; v != nil {
		parts = append(parts, fmt.Sprintf("车辆 %d", v.Total))
		if v.LowBattery > 0 {
			parts = append(parts, fmt.Sprintf("低电 %d", v.LowBattery))
		}
	}
	return strings.Join(parts, " · ")
}

// cosUVDAlertsSummary 把右栏今日运营的真实报警计数写成一句「先关注什么」的提醒。
// 数量为 0 的项不写，不造假；措辞用运营听得懂的话，不出现内部字段或实现术语。
func cosUVDAlertsSummary(d *cosOpsAlerts) string {
	if d == nil {
		return ""
	}
	low := d.Counts.LowBattery
	if low == 0 {
		low = len(d.LowBattery)
	}
	exec := d.Counts.LowBatteryExecuting
	if exec == 0 {
		for _, x := range d.LowBattery {
			if x.Executing {
				exec++
			}
		}
	}
	delay := d.Counts.TaskDelay
	if delay == 0 {
		delay = len(d.TaskDelay)
	}
	parts := make([]string, 0, 3)
	if low > 0 {
		part := fmt.Sprintf("%d 台车电量偏低", low)
		if exec > 0 {
			part += fmt.Sprintf("（其中 %d 台正在执行任务）", exec)
		}
		parts = append(parts, part)
	} else if exec > 0 {
		parts = append(parts, fmt.Sprintf("%d 台正在执行任务的车电量偏低", exec))
	}
	if delay > 0 {
		parts = append(parts, fmt.Sprintf("%d 单已过计划发车时间还没走", delay))
	}
	if unloadN := cosOpsUnloadCount(d); unloadN > 0 {
		parts = append(parts, fmt.Sprintf("%d 单已到站但还没确认卸货", unloadN))
	}
	if len(parts) == 0 {
		return "现在没有需要马上处理的报警；详细情况可在右栏「今日运营」查看。"
	}
	return "先关注：" + strings.Join(parts, "；") + "。处理入口在右栏「今日运营」。"
}

// cosUVDSourceLabel 把数据来源的内部标识翻成用户能懂的名称；未知来源不把英文枚举直接露出来。
func cosUVDSourceLabel(src string) string {
	s := strings.ToLower(strings.TrimSpace(src))
	switch {
	case s == "" || strings.Contains(s, "platform"):
		return "车辆平台"
	case strings.Contains(s, "excel"):
		return "导入的表格"
	case strings.Contains(s, "cache") || strings.Contains(s, "snapshot"):
		return "最近一次记录"
	default:
		return "系统记录"
	}
}

// cosUVDTodayFocus 用真实数据回答「今天先做什么」：有紧急项先说最急的，没有异常就如实说。
// 只给方向和下一步，不杜撰数量、不替人做写入决定。
func cosUVDTodayFocus(t *cosPlatformTasks, v *cosVehicleSummary, d *cosOpsAlerts) string {
	if d != nil {
		execN, idleN, delayN, unloadN, _ := cosOpsAlertCategoryCounts(d)
		lowN := cosOpsLowBatteryTotal(d)
		switch {
		case execN > 0:
			return fmt.Sprintf("先处理在线低电车辆：%d 台车正在执行任务，电量已偏低，建议尽快安排换车或充电。", execN)
		case cosOpsUnloadAnyError(d):
			return "先确认到站卸货：有车辆等待确认已经超时，核对车牌后再确认是否已卸完。"
		case unloadN > 0:
			return fmt.Sprintf("先确认到站卸货：有 %d 单已到站或已完成，但还没确认卸货，核对车牌后再确认。", unloadN)
		case delayN > 0:
			return fmt.Sprintf("先看任务延误：有 %d 单已过计划发车时间还没走，先核实原因再安排。", delayN)
		case lowN > 0:
			return fmt.Sprintf("今天暂时没有紧急异常；有 %d 台车电量偏低，可安排充电或换车。", lowN)
		case idleN > 0:
			return "今天暂时没有紧急异常；有在线车辆电量偏低但当前没有任务，可提前安排充电。"
		case t != nil:
			return "今天暂时没有需要马上处理的报警，可以看看下面的任务，或在右侧处理日常事项。"
		default:
			return ""
		}
	}
	if t == nil {
		return ""
	}
	counts, _ := cosUVDTaskDisplayCounts(t)
	if arrived := cosUVDTaskStatusCount(counts, "arrived"); arrived > 0 {
		return fmt.Sprintf("有 %d 单已到站但还没确认卸货，核对车牌后再确认。", arrived)
	}
	if enroute := cosUVDTaskStatusCount(counts, "enroute"); enroute > 0 {
		return fmt.Sprintf("今天有 %d 单正在路上，可以问我查看明细。", enroute)
	}
	if abnormal := cosUVDTaskStatusCount(counts, "abnormal"); abnormal > 0 {
		return fmt.Sprintf("有 %d 单任务出现异常，建议先核实原因。", abnormal)
	}
	return "今天暂时没有需要马上处理的异常。"
}

// cosUVDWorkbenchSummary 无人车会话顶部值班摘要：只报真实今日运营计数（任务/车辆/低电），
// 缺数据如实「—/就绪中」，不编、不显示盛包 work-inbox 的 0/0。
func (a *App) cosUVDWorkbenchSummary(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState) {
	st := cosUnmannedGet()
	// 提前拉取报警，摘要与右栏共用同一真实数据源；没有数据时由右栏显示加载态，不编数字。
	a.cosOpsAlertsEnsure(s, false)
	ui.Column(c).FillWidth().Margin(2, 0, 16, 0).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(0, 0, 3, 0).Children(func() {
			ui.Column(c).Width(26).Height(26).Radius(8).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).
				Background(p.Muted.Alpha(0.65)).Children(func() {
				ui.Icon(c, cosWBRoleIcon(cosUVDChatRoleKey)).Size(14, 14).TextColor(p.Foreground.Alpha(0.75))
			})
			ui.Text(c, cosUVDChatRoleKey+"助手").FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground)
			ui.Text(c, "今天先做什么").FontSize(cosTextMeta).TextColor(p.MutedForeground)
		})
		switch {
		case st == nil || (st.loading && st.tasks == nil):
			ui.Text(c, "正在了解今天的情况…").FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground).Wrap()
		case st.err != "":
			ui.Text(c, cosUnmannedErrSummary(st.err)).FontSize(textSm).LineHeight(lhSm).TextColor(p.Destructive).Wrap()
		case st.tasks == nil:
			ui.Text(c, "今天的情况还没有准备好，稍等一下再刷新。").FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground).Wrap()
		default:
			t := st.tasks
			counts, usedEff := cosUVDTaskDisplayCounts(t)
			alertsNow := cosOpsAlertsSnapshotFor(s)
			if focus := cosUVDTodayFocus(t, st.veh, alertsNow); focus != "" {
				ui.Text(c, focus).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Wrap()
			}
			body := fmt.Sprintf("今日任务 %d 件：平台标记已完成 %d · 已取消 %d · 在途 %d · 待发车 %d",
				t.Total, cosUVDTaskStatusCount(counts, "completed"), cosUVDTaskStatusCount(counts, "cancelled"),
				cosUVDTaskStatusCount(counts, "enroute"), cosUVDTaskStatusCount(counts, "planned"))
			if n := cosUVDTaskStatusCount(counts, "arrived"); n > 0 {
				body += fmt.Sprintf(" · 已到站 %d", n)
			}
			if n := cosUVDTaskStatusCount(counts, "abnormal"); n > 0 {
				body += fmt.Sprintf(" · 异常 %d", n)
			}
			if usedEff {
				body += "（按最新状态统计）"
			}
			if v := st.veh; v != nil {
				body += fmt.Sprintf("。车辆 %d 台：在线 %d · 充电 %d · 离线 %d",
					v.Total, v.Counts["online"], v.Counts["charging"], v.Counts["offline"])
				if v.LowBattery > 0 {
					body += fmt.Sprintf("，低电 %d 台", v.LowBattery)
				}
			}
			ui.Text(c, body).FontSize(textXs).LineHeight(lhSm).TextColor(p.MutedForeground).
				Margin(4, 0, 0, 0).Wrap()
			if alertsNow != nil {
				if line := cosUVDAlertsSummary(alertsNow); line != "" {
					ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).
						Margin(4, 0, 0, 6).Wrap()
				}
			}
		}
		if st != nil && st.tasks != nil {
			ui.Row(c).Gap(5).Margin(2, 0, 0, 0).Children(func() {
				ui.Text(c, "截至 "+orDash(st.tasks.Day)+" · 来自"+cosUVDSourceLabel(st.tasks.Source)).FontSize(textXs).
					TextColor(p.MutedForeground).Padding(2, 6).Radius(5).Background(p.Muted.Alpha(0.35))
			})
		}
	})
}

// cosUVDStarterCard 无人车工作台的开场建议卡：三张可直接点选的问题卡，点一下按原问法发送。
// 与追问卡保持一致：只发用户看得到的那句自然语言，不暴露命令或参数。
func (a *App) cosUVDStarterCard(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosWBStarterCard(c, s, p, []cosWBStarterPrompt{
		{Q: "今天有哪些车还在路上？", Hint: "看还在跑的单和车牌"},
		{Q: "哪些车电量低，需要先处理？", Hint: "先看正在执行任务且电量偏低的车"},
		{Q: "还有几单到了没确认卸货？", Hint: "看已到站、待核对卸货的清单"},
	})
}

// cosUVDRightPanel 无人车右栏：顶部 activity bar（当前模块胶囊 + 图标 tab + … 菜单 + 收起），
// 下面渲染当前模块的真实内容（复用既有页面实现），左缘拖动调宽。
func (a *App) cosUVDRightPanel(c *ui.Context, s *cosPanel, p *theme.Palette, rs *cosUVDRightState) {
	tab := cosUVDRightActiveTab(s)
	pw := a.cosUVDRightEffectiveWidth(c, rs)
	defer cosSetHeaderFrameW(pw - 20)()
	ui.Column(c).Width(pw).Shrink(0).FillHeight().Padding(0, 10, 8, 10).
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
		if cosNavEntryHiddenFor(s, curT, td.sec) {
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
			mgMaterialPanel(panel.Width(212).Clip(), p, mgMatPopover)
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
			if rs.drawer {
				rs.drawerOpen = false
			} else {
				rs.collapsed = true
			}
			rs.menuOpen = false
		}
	})
}

// cosUVDDrawerOverlay 窄屏右栏抽屉（UP0-11）：覆盖在会话之上，遮罩点击/关闭按钮/Esc 均可关；
// 抽屉内复用同一右栏 header（activity bar/模块菜单）与模块内容，不另起一套页面。
func (a *App) cosUVDDrawerOverlay(c *ui.Context, s *cosPanel, p *theme.Palette, rs *cosUVDRightState) {
	if c == nil || s == nil || rs == nil {
		return
	}
	tab := cosUVDRightActiveTab(s)
	label := "模块"
	if def := cosUVDRightTabBySec(tab); def != nil {
		label = def.label
	}
	ui.Overlay(c, func() {
		back := ui.ButtonBase(c.Key(s.key("uvd-drawer-back"))).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Label("关闭右栏").Background(p.Foreground.Alpha(0.18))
		if back.Clicked() {
			rs.drawerOpen = false
			rs.menuOpen = false
			return
		}
		w := float32(cosUVDRightMaxW)
		if winW, _ := c.Size(); winW > 0 {
			if m := winW - 24; m < w {
				w = m
			}
		}
		if w < 280 {
			w = 280
		}
		panel := ui.Column(c.Key(s.key("uvd-drawer"))).Absolute().Top(0).Right(0).Bottom(0).Width(w).
			Background(p.Background).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).
			Shadow(-18, 0, 44, 0, ui.RGBA(15, 23, 42, 0.18)).Modal()
		if panel.OverlayShortcut(0, ui.KeyEscape) {
			rs.drawerOpen = false
			rs.menuOpen = false
			return
		}
		defer cosSetHeaderFrameW(w - 20)()
		panel.Children(func() {
			ui.Row(c).FillWidth().Shrink(0).Padding(8, 12, 2, 12).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "模块 · "+label).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
					Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				if mgBtn(c.Key(s.key("uvd-drawer-close")), p, btnOpt{V: btnGhost, Sm: true, Label: "关闭"}).Shrink(0).Clicked() {
					rs.drawerOpen = false
					rs.menuOpen = false
				}
			})
			ui.Column(c).Grow(1).MinHeight(0).FillWidth().Padding(0, 10, 8, 10).Children(func() {
				a.cosUVDRightHeader(c, s, p, rs, tab)
				ui.Column(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
					a.cosUVDRightModuleContent(c, s, p, tab)
				})
			})
		})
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
	case cosSecBrief:
		a.cosUnmannedBriefContent(c, s, p)
	case cosSecPatrol:
		a.cosPatrolContent(c, s, p)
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

// cosUVDRightMaxForWindow 无人车右栏在当前窗口下允许的最大宽度：窗口宽 - 给左侧会话保留 320 -
// 实际左侧占用；窗口很窄时至少 220；上限 720。
func (a *App) cosUVDRightMaxForWindow(c *ui.Context) float32 {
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
	return maxW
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
	maxW := a.cosUVDRightMaxForWindow(c)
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
	maxW := a.cosUVDRightMaxForWindow(c)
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
