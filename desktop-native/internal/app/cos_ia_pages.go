package app

// COS 订单任务闭环台原型 v1 的导航与页面归位（2026-12-30 创始人 12-30 确认）。
//
// 原型目标导航（盛包等非无人车租户）：
//   工作 → 我的工作 / 全部任务 / 订单 / 总览
//   分析 → 分析
//   资料 → 资料与规则 / 通知归档（+ AI 助手，保留可达）
//   右上角设置不变；今日工作/异常/跟单/订单监控/流程看板/运营 KPI/工作账本/学习闭环/
//   决策账/专有智能账/工作区文件 这些分散入口不再单列，功能归位到下面这些 wrapper 页的
//   tabs（复用现有 *Content 函数，不改它们的内容/写口）：
//     - 全部任务（section=cosSecBoard）→ tabs 任务(任务中心 cosTasksCenterContent) /
//       流程看板(旧看板 cosboardContent) / 按规则(异常) / 跟单
//     - 总览（section=cosSecBrief）→ tabs 经营总览(今日运营) / 订单监控 / 今日工作（暂留）
//     - 分析（section=cosSecAnalysis，新增）→ tabs 运营 KPI / 工作账本 / 学习闭环 / 决策账 / 专有智能账
//     - 资料与规则（section=cosSecWorkspaceFiles）→ tabs 工作区文件 / 规则口径（只读）
//     - 通知归档（section=cosSecMentions）→ 现有提及页（本轮只改标题/nav 标签，不改内部渲染）
//
// 红线/取舍：
//   - section 字符串与深链兼容：cosSecBoard 仍是任务看板（cosboardOpenRule 仍可用）、
//     cosSecBrief 仍是今日运营内容、cosSecMentions 仍是提及页；cosEnterSection 不拦隐藏分区，
//     旧分区路由（异常/订单监控/今日工作/跟单/KPI/账本…）仍可直达，只是不在主/⌘K 导航。
//   - 无人车租户（cosTenantIsUnmanned）导航与页面保持原样（二期再改）：cosNavList 先走旧全量，
//     cosMainShell 对 board/brief/mentions/workspace-files 仍直调旧内容函数。
//   - 岗位可见性仍走 ProfileAllows/ProfileHides（cos_profile.go）；本文件的 tabs 不新增写操作，
//     工作区文件/规则页的写口由原内容函数自己的角色门禁决定。
//   - 规则口径只读：复用既有 /alerts?object_type=order 的业务规则数据 + cosRuleDetailRows /
//     cosWorkRuleHint 现有文案，不显示启停/阈值/负责人等管理写表单（那些留在设置/业务规则页）。

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosSecAnalysis 新 IA 的「分析」单入口（内部 tabs 复用既有分析分区内容）。
const cosSecAnalysis = "analysis"

// 新导航静态分组标题（原型左栏：工作 / 分析 / 资料）。
const (
	cosIANavGroupWork     = "工作"
	cosIANavGroupAnalysis = "分析"
	cosIANavGroupDocs     = "资料"
)

// cosIAState 归位页的界面状态（标签页选中态等，自管、不塞 cosPanel）。
// 只在渲染线程读写；换租户时重置 tab，不串租户的界面状态。
type cosIAState struct {
	tenant      string
	tasksTab    string // tasks | rules | follow
	overviewTab string // brief | monitor | today
	analysisTab string // kpi | role-goals | work-ledger | learning | decision | proprietary
	docsTab     string // files | rules
	rulesOpen   map[string]bool
}

var cosIASt *cosIAState

func cosIAGetState() *cosIAState {
	if cosIASt == nil {
		cosIASt = &cosIAState{
			tasksTab:    "tasks",
			overviewTab: "brief",
			analysisTab: "kpi",
			docsTab:     "files",
			rulesOpen:   map[string]bool{},
		}
	}
	if cosIASt.rulesOpen == nil {
		cosIASt.rulesOpen = map[string]bool{}
	}
	if cosIASt.tasksTab == "" {
		cosIASt.tasksTab = "tasks"
	}
	if cosIASt.overviewTab == "" {
		cosIASt.overviewTab = "brief"
	}
	if cosIASt.analysisTab == "" {
		cosIASt.analysisTab = "kpi"
	}
	if cosIASt.docsTab == "" {
		cosIASt.docsTab = "files"
	}
	return cosIASt
}

// cosIASyncTenant 换租户时把归位页 tab 重置为默认（界面状态不跨租户）。
func cosIASyncTenant(st *cosIAState, s *cosPanel) {
	cur := ""
	if s != nil && s.client != nil {
		cur, _ = s.client.tenantInfo()
	}
	if st.tenant == cur {
		return
	}
	st.tenant = cur
	st.tasksTab, st.overviewTab, st.analysisTab, st.docsTab = "tasks", "brief", "kpi", "files"
	st.rulesOpen = map[string]bool{}
}

// cosIAOnSectionEnter 从导航/深链进入归位页分区时回到该页默认 tab
// （深链 cosEnterSection(cosSecBoard) 仍进任务看板；cosboardOpenRule 仍跳看板带 rule 过滤）。
func cosIAOnSectionEnter(sec string) {
	st := cosIAGetState()
	switch sec {
	case cosSecBoard:
		st.tasksTab = "tasks"
		// 深链 cosboardOpenRule / 财务日报「看 R2 任务」仍设 cosboardSt.rule；任务中心
		// 是默认页签，进入分区时把规则过滤带过去（旧看板页签仍保留同一规则过滤）。
		cosTasksAdoptBoardRule()
		// 重新进入「全部任务」时收起各页签可能残留的详情态，保证深链/入口每次都先到列表。
		cosIATasksClearDetails()
	case cosSecBrief:
		st.overviewTab = "brief"
	case cosSecAnalysis:
		st.analysisTab = "kpi"
	case cosSecWorkspaceFiles:
		st.docsTab = "files"
	}
}

// cosIATasksClearDetails 收起「全部任务」各页签的详情态。
// 各页签在 init 时把「当前详情态/返回」注册进 cosIATasksDetailProviders；
// 重新进入分区时逐个询问，仍在详情的就调用其 back（与点「← 全部任务」等价）。
func cosIATasksClearDetails() {
	for _, fn := range cosIATasksDetailProviders {
		if d, ok := fn(); ok && d.back != nil {
			d.back()
		}
	}
}

// cosIANavGroupFor 新导航项 → 分组标题（工作 / 分析 / 资料）。未知/平台管理返回空（无分组头）。
func cosIANavGroupFor(sec string) string {
	switch sec {
	case cosSecWorkbench, cosSecInbox, cosSecBoard, cosSecOrders, cosSecCustomers, cosSecInventory, cosSecBrief:
		return cosIANavGroupWork
	case cosSecAnalysis:
		return cosIANavGroupAnalysis
	case cosSecWorkspaceFiles, cosSecMentions, cosSecAI:
		return cosIANavGroupDocs
	}
	return ""
}

// cosIANavList 新 IA 侧栏导航（非无人车租户）。
//   - 非 owner/platform：按 ProfileNav（岗位表，Top 是新结构 8 项；More 保留兼容但当前为空）；
//   - owner/platform：不裁剪，按同一新结构给全量（+ 平台管理员的「系统管理」入口）；
//   - 无人车租户不走这里（cosNavList 先返回旧全量导航）。
func cosIANavList(s *cosPanel) []cosNavEntry {
	p := cosRoleProfileOf(s)
	var entries []cosNavEntry
	if top := ProfileNav(p); top != nil {
		for _, e := range top {
			entries = append(entries, cosNavEntry{
				sec: e.Sec, label: e.Label, badge: cosNavItemBadge(s, e.Sec), group: cosIANavGroupFor(e.Sec),
			})
		}
		for _, e := range ProfileMore(p) {
			entries = append(entries, cosNavEntry{
				sec: e.Sec, label: e.Label, badge: cosNavItemBadge(s, e.Sec), group: cosIANavGroupFor(e.Sec),
			})
		}
	} else {
		// owner / platform：全量新结构（不按岗位裁剪）。
		for _, e := range cosRoleNavEntries() {
			entries = append(entries, cosNavEntry{
				sec: e.Sec, label: e.Label, badge: cosNavItemBadge(s, e.Sec), group: cosIANavGroupFor(e.Sec),
			})
		}
		if s != nil && s.client != nil && s.client.platform {
			entries = append(entries, cosNavEntry{sec: cosSecPlatformAdmin, label: "系统管理"})
		}
	}
	return entries
}

// cosIANavGroupLabel 新导航的静态分组标题（原型：小号灰色，不折叠）。
// 说明：旧导航的「运营与分析/车辆运营」折叠组仍留给无人车租户；新结构按原型只做分组标题。
func (a *App) cosIANavGroupLabel(c *ui.Context, p *theme.Palette, group string) {
	ui.Text(c, group).FontSize(10.5).LineHeight(1.4).FontWeight(500).
		TextColor(p.MutedForeground.Alpha(0.9)).Padding(9, 12, 3, 12).Shrink(0).MaxLines(1)
}

// cosIANavRows 新 IA 侧栏行：按分组渲染（组内全部不可用时组标题也不渲染）。
func (a *App) cosIANavRows(c *ui.Context, s *cosPanel, p *theme.Palette) {
	curT, _ := s.client.tenantInfo()
	entries := cosIANavList(s)
	for i := 0; i < len(entries); {
		group := entries[i].group
		j := i
		for j < len(entries) && entries[j].group == group {
			j++
		}
		visible := false
		for k := i; k < j; k++ {
			if !cosNavEntryHiddenFor(s, curT, entries[k].sec) {
				visible = true
				break
			}
		}
		if visible && group != "" {
			a.cosIANavGroupLabel(c, p, group)
		}
		for k := i; k < j; k++ {
			e := entries[k]
			if cosNavEntryHiddenFor(s, curT, e.sec) {
				continue
			}
			a.cosNavRow(c, s, p, e.sec, e.label, e.badge)
		}
		i = j
	}
}

// cosNavWorkbenchLabel 工作台分区显示名：新 IA「我的工作」；无人车保持旧「工作台」。
func cosNavWorkbenchLabel(s *cosPanel) string {
	if cosTenantIsUnmanned(s) {
		return "工作台"
	}
	return "我的工作"
}

// ---- 归位页公共样式（原型：页标题 16px 粗体 + 副标题一句 + 胶囊 tabs）----

type cosIATab struct {
	id    string
	label string
}

// cosIAPageHead 归位页头（标题 16px 粗体 / 副标题 11.5px 灰色一句）。
func cosIAPageHead(c *ui.Context, p *theme.Palette, title, sub string) {
	ui.Column(c).FillWidth().Shrink(0).Padding(14, 14, 8, 14).Children(func() {
		ui.Text(c, title).FontSize(16).FontWeight(700).TextColor(p.Foreground).MaxLines(1)
		if strings.TrimSpace(sub) != "" {
			ui.Text(c, sub).FontSize(11.5).LineHeight(1.45).TextColor(p.MutedForeground).
				Margin(3, 0, 0, 0).Wrap()
		}
	})
}

// cosIATabBar 胶囊标签页（沿用仓库现有 tab 样式：选中主色淡底 + 主色字）。
func cosIATabBar(c *ui.Context, s *cosPanel, p *theme.Palette, key, active string, tabs []cosIATab, onPick func(string)) {
	ui.Row(c).FillWidth().Shrink(0).Padding(0, 14, 8, 14).AlignItems(ui.Center).Wrap().Gap(4).Children(func() {
		for _, tb := range tabs {
			tb := tb
			on := active == tb.id
			b := ui.ButtonBase(c.Key(s.key(key+"-tab-"+tb.id))).Shrink(0).Radius(999).
				Padding(3.25, 9.75).AlignItems(ui.Center).Label(tb.label)
			if on {
				b.Background(p.Primary.Alpha(0.12))
			}
			b.Children(func() {
				ink := p.MutedForeground
				if on {
					ink = p.Primary
				}
				w := ui.Text(c, tb.label).FontSize(textSm).TextColor(ink).MaxLines(1)
				if on {
					w.FontWeight(600)
				}
			})
			if b.Clicked() && !on {
				onPick(tb.id)
			}
		}
	})
}

// ---- 全部任务（原 流程看板 / 异常 / 跟单）----

// cosIATasksContent 全部任务页：任务(任务中心) / 流程看板(旧看板) / 按规则(异常页) / 跟单(暂留)。
// 取舍：原型二轮才把跟单并入「只看我关注的」；本轮先保留跟单 tab，避免功能丢失；
// 旧流程看板/异常页/跟单原样复用（含各自刷新/权限/写口），仅在页头挂统一标题与 tabs；
// 任务中心见 cos_tasks_center.go（同一 /workflows 数据 + 既有推进/催办写口）。
//
// 「全部任务」里的每个页签都可以有自己的详情页：列表态由本函数画「全部任务 + 分段 tabs」；
// 详情态由页签注册的 provider 提供标题/meta/返回，本函数改画同一条 52px 标题带
// （← 全部任务 + 标题 + meta），不再出现双标题带，也不再同时显示列表与详情。
type cosIATaskDetail struct {
	title string
	meta  string
	back  func()
}

// cosIATasksDetailProviders 页签详情态注册表：各页签在自己的文件 init 时注册。
// 返回 ok=false 表示当前处于列表态（继续画「全部任务」标题带）。
var cosIATasksDetailProviders = map[string]func() (cosIATaskDetail, bool){}

func (a *App) cosIATasksContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosIAGetState()
	cosIASyncTenant(st, s)
	canOperate := s != nil && s.client != nil && s.client.cosCanOperate()
	if st.tasksTab == "follow" && !canOperate {
		st.tasksTab = "tasks"
	}
	detail, inDetail := cosIATaskDetail{}, false
	if fn := cosIATasksDetailProviders[st.tasksTab]; fn != nil {
		if d, ok := fn(); ok {
			detail, inDetail = d, true
		}
	}
	// Orca RailPage 对齐：标题带 + 分段 tabs + 内容；旧「全部任务」大标题/说明不再渲染。
	ui.Column(c).FillWidth().Grow(1).MinHeight(0).Background(p.Background).Children(func() {
		if inDetail {
			title := strings.TrimSpace(detail.title)
			if title == "" {
				title = "详情"
			}
			cosOrcaHeader(c, s, p, "iat-"+st.tasksTab, title, detail.meta, "← 全部任务", detail.back, nil, "", nil, nil)
		} else {
			cosOrcaHeader(c, s, p, "iat", "全部任务", "", "", nil, cosIATaskTabs(canOperate), st.tasksTab,
				func(id string) {
					switch id {
					case "tasks":
						cosTasksAdoptBoardRule()
					case "board":
						cosTasksPushRuleToBoard()
					}
					st.tasksTab = id
				}, nil)
		}
		ui.Row(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).FillHeight().MinHeight(0).Children(func() {
				switch st.tasksTab {
				case "board":
					a.cosboardContent(c, s, p)
				case "rules":
					a.cosalertsContent(c, s, p)
				case "agent":
					a.cosAgentImproveContent(c, s, p)
				case "follow":
					a.cosFollowContent(c, s, p)
				default:
					a.cosTasksCenterContent(c, s, p)
				}
			})
		})
	})
}

// cosIATaskTabs 全部任务的页签：任务(任务中心新建) + 流程看板(旧看板保留) + 按规则；
// 跟单页当前仍带写入口（新建/编辑/保存），只对有操作权限的角色出现；只读角色不展示不可用的写页签。
func cosIATaskTabs(canOperate bool) []cosIATab {
	tabs := []cosIATab{{"tasks", "任务"}, {"board", "流程看板"}, {"rules", "按规则"}, {"agent", "Agent 改进"}}
	if canOperate {
		tabs = append(tabs, cosIATab{"follow", "跟单"})
	}
	return tabs
}

// ---- 总览（原 今日运营 / 订单监控 / 今日工作）----

// cosIAOverviewContent 总览页：经营总览(今日运营) / 订单监控 / 今日工作(暂留) tabs。
// 取舍：订单监控指标与关注任务先整体归到总览 tab（原型要求拆分到总览/全部任务，二轮再细拆）；
// 今日工作先作为暂留 tab，原型要求的「逐单变化→订单、7 日计划→总览、建议→任务」二轮归位。
func (a *App) cosIAOverviewContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosIAGetState()
	cosIASyncTenant(st, s)
	cosIAPageHead(c, p, "总览",
		"今日运营只做经营判断：看指标、趋势与提示；具体处理去「我的工作」/「全部任务」。")
	cosIATabBar(c, s, p, "ia-overview", st.overviewTab, []cosIATab{
		{"brief", "经营总览"}, {"monitor", "订单监控"}, {"today", "今日工作"},
	}, func(id string) { st.overviewTab = id })
	switch st.overviewTab {
	case "monitor":
		a.cosOrderMonitorContent(c, s, p)
	case "today":
		a.cosMyWorkContent(c, s, p)
	default:
		a.cosBriefContent(c, s, p)
	}
}

// ---- 分析（运营 KPI / 工作账本 / 学习闭环 / 决策账 / 专有智能账）----

// cosIAAnalysisContent 分析页：单入口 + 5 个 tabs 复用既有分析内容。
// 规则命中排行下钻：现有 KPI 排行没有逐规则「看任务」按钮（不编数据），页内给一个
// 明确的「看全部任务 · 按规则」入口（真实筛选视图），处理仍在具体任务上。
func (a *App) cosIAAnalysisContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosIAGetState()
	cosIASyncTenant(st, s)
	cosIAPageHead(c, p, "分析",
		"运营 KPI、延迟归因、岗位目标、工作账本、学习闭环、决策账、专有智能账统一归入分析；KPI 页可跳「全部任务 · 按规则」查看。")
	cosIATabBar(c, s, p, "ia-analysis", st.analysisTab, []cosIATab{
		{"kpi", "运营 KPI"}, {"delay", "延迟归因"}, {"role-goals", "岗位目标"}, {"work-ledger", "工作账本"},
		{"learning", "学习闭环"}, {"decision", "决策账"}, {"proprietary", "专有智能账"},
	}, func(id string) { st.analysisTab = id })
	if st.analysisTab == "kpi" {
		ui.Row(c).FillWidth().Shrink(0).Padding(0, 14, 6, 14).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "规则命中排行下钻：去「全部任务 · 按规则」看具体订单任务").
				FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			b := ui.ButtonBase(c.Key(s.key("ia-analysis-goto-rules"))).Shrink(0).Label("看全部任务 · 按规则")
			b.Children(func() {
				ui.Text(c, "看全部任务 · 按规则").FontSize(textXs).TextColor(p.Primary).MaxLines(1)
			})
			if b.Clicked() {
				a.cosEnterSection(s, cosSecBoard)
				st.tasksTab = "rules"
			}
		})
	}
	switch st.analysisTab {
	case "delay":
		a.cosDelayAttributionContent(c, s, p)
	case "role-goals":
		a.cosRoleGoalsContent(c, s, p)
	case "work-ledger":
		a.cosWLContent(c, s, p)
	case "learning":
		a.coslearningContent(c, s, p)
	case "decision":
		a.cosledgerContent(c, s, p)
	case "proprietary":
		a.cosProprietaryContent(c, s, p)
	default:
		a.coskpiContent(c, s, p)
	}
}

// ---- 资料与规则（原 工作区文件 + 规则口径只读）----

// cosIADocsContent 资料与规则页：工作区文件 tab（复用原内容）+ 规则口径只读 tab。
// 规则口径只展示业务规则数据里的真实字段（状态条件/动作/负责人/阈值/依据…）和既有
// 「怎么处理」helper，不渲染启停/阈值/负责人等管理写表单（配置留给右上角设置/业务规则页）。
func (a *App) cosIADocsContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosIAGetState()
	cosIASyncTenant(st, s)
	cosIAPageHead(c, p, "资料与规则",
		"规则口径与资料供查阅、供 Agent 手册引用；规则启停与配置在右上角「设置」（管理员）。")
	cosIATabBar(c, s, p, "ia-docs", st.docsTab, []cosIATab{
		{"files", "工作区文件"}, {"rules", "规则口径"},
	}, func(id string) { st.docsTab = id })
	if st.docsTab == "rules" {
		a.cosIARulesReadOnly(c, s, p)
		return
	}
	a.cosWorkspaceFilesContent(c, s, p)
}

// cosIARulesReadOnly 规则口径只读列表：复用 cosrulesState 的真实业务规则数据
// （与业务规则页同一 GET /alerts?object_type=order 数据源），只读折叠卡。
func (a *App) cosIARulesReadOnly(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosrulesGetState()
	cur, _ := s.client.tenantInfo()
	if !st.fetching && !st.loading && (st.tenant != cur || (st.data == nil && st.err == "")) {
		a.cosrulesFetch(s)
	}
	ia := cosIAGetState()
	if st.tenant == cur && st.err != "" {
		ui.Column(c).Children(func() { cosErrLine(c, p, st.err) })
		return
	}
	if st.data == nil || st.tenant != cur {
		cosLoadingLine(c, p)
		return
	}
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).Padding(12).Children(func() {
			ui.Text(c, "规则口径（只读；启停 / 阈值 / 负责人等配置在右上角「设置」或「业务规则」页走审批）").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 8, 0).MaxLines(2).Wrap()
			if len(st.data.Rules) == 0 {
				cosEmptyLine(c, p, "当前没有可展示的规则口径")
				return
			}
			for _, r := range st.data.Rules {
				a.cosIARuleCard(c, s, p, ia, r)
			}
			if len(st.data.Rules) > 0 {
				cosHumanTechFoldWithLabel(c, p, "ia-rules-raw", "查看技术详情", cosHumanJSON(st.data))
			}
		})
	})
}

// cosIARuleCard 一条规则口径折叠卡（只读）：折叠时只给 R号+标题+负责人+一句怎么处理；
// 展开后展示 cosRuleDetailRows 的真实字段（空字段不编不补）。没有任何管理写按钮。
func (a *App) cosIARuleCard(c *ui.Context, s *cosPanel, p *theme.Palette, ia *cosIAState, r cosBusinessRule) {
	id := strings.TrimSpace(r.ID)
	title := strings.TrimSpace(r.Title)
	open := ia.rulesOpen[id]
	arrow := "▸"
	if open {
		arrow = "▾"
	}
	card := ui.Column(c.Key("ia-rule-"+id)).FillWidth().Padding(10).Margin(0, 0, 8, 0).
		Radius(radiusSm).Border(1, p.Border)
	card.Children(func() {
		head := ui.ButtonBase(c.Key(s.key("ia-rule-head-" + id))).FillWidth().Shrink(0).
			Padding(0).AlignItems(ui.Center).Label(id + " " + title)
		head.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				if id != "" {
					ui.Text(c, id).FontSize(textXs).FontWeight(600).TextColor(p.Primary).Shrink(0).MaxLines(1)
				}
				ui.Text(c, title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
					Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				ui.Text(c, arrow).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			})
		})
		if head.Clicked() {
			ia.rulesOpen[id] = !open
			open = !open
		}
		// 负责人（真实字段；空不编）。
		meta := make([]string, 0, 2)
		if owner := cosRuleOwnerText(r); owner != "" {
			meta = append(meta, "负责人 "+owner)
		}
		if th := cosRuleThresholdText(r); th != "" {
			meta = append(meta, th)
		}
		if len(meta) > 0 {
			ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(4, 0, 0, 0).Wrap()
		}
		if hint := cosWorkRuleHint(id); hint != "" {
			ui.Text(c, "怎么处理："+hint).FontSize(textXs).TextColor(p.Foreground).
				Margin(3, 0, 0, 0).Wrap()
		}
		if open {
			for _, kv := range cosRuleDetailRows(r) {
				ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(8).Margin(4, 0, 0, 0).Children(func() {
					ui.Text(c, kv.Label).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(64)
					ui.Text(c, cosHumanRuleText(kv.Value)).FontSize(textXs).TextColor(p.Foreground).
						Grow(1).MinWidth(0).Wrap()
				})
			}
		}
	})
}

// ---- 通知归档（复用提及页）----

// cosIAArchiveContent 通知归档页：只在提及页上方加原型口径的标题行，
// 本轮不改造提及页内部渲染（财务日报卡/折叠组件由另一路改动负责）。
func (a *App) cosIAArchiveContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	cosIAPageHead(c, p, "通知归档",
		"Agent 的原始巡检报告与日报只在这里归档、折叠；待办与动作只由订单任务承载。")
	a.cosmentionsContent(c, s, p)
}
