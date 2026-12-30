package app

// 统一工作台 · 资料（docs 新 View 模板：标题带 + 一句话 + 工作区文件/规则口径 tabs + 右侧元信息）
//
// 复用 cos_ia_pages.go 的 cosIADocsContent 两 tab 与既有真实内容：
//   - 工作区文件：cosWorkspaceFilesContent（含其新建/查看全文等既有写口与 owner/ops 门禁）
//   - 规则口径：cosIARulesReadOnly / cosIARuleCard（只读，复用 cosrulesSt 真实规则数据）
// 本文件只做模板/右侧元信息，不新增写动作、不改旧内容函数（无人车/其它调用者仍用旧页）。
// 工作区文件与规则口径当前都没有真实搜索字段可过滤，故工具栏只放真实 tabs，不做假搜索框。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

func cosWBDTabLabel(id string) string {
	if id == "rules" {
		return "规则口径"
	}
	return "工作区文件"
}

func cosWBDTitleMeta(s *cosPanel, st *cosIAState, cur string) string {
	id := "files"
	if st != nil && st.docsTab != "" {
		id = st.docsTab
	}
	meta := "当前页签：" + cosWBDTabLabel(id)
	if id == "rules" {
		if rs := cosrulesGetState(); rs != nil && rs.tenant == cur && rs.err == "" && rs.data != nil {
			meta += fmt.Sprintf(" · 共 %d 条规则", len(rs.data.Rules))
		}
		return meta
	}
	if fs := cosWorkspaceFilesGetState(); fs != nil && fs.tenant == cur && fs.err == "" && fs.docs != nil {
		meta += fmt.Sprintf(" · 文件/画布 %d 个", len(fs.docs))
	}
	return meta
}

// cosWBDOneLiner 一句话：只从当前 tab 已加载的真实 state 取，取不到就只写页签名。
func cosWBDOneLiner(s *cosPanel, st *cosIAState, cur string) string {
	id := "files"
	if st != nil && st.docsTab != "" {
		id = st.docsTab
	}
	if id == "rules" {
		rs := cosrulesGetState()
		if rs == nil || rs.tenant != cur {
			return "规则口径（只读）"
		}
		if rs.err != "" {
			return "规则口径读取失败，见下方错误。"
		}
		if rs.data == nil {
			return "规则口径（只读）"
		}
		if len(rs.data.Rules) == 0 {
			return "当前没有可展示的规则口径。"
		}
		return fmt.Sprintf("共 %d 条规则口径（只读）。", len(rs.data.Rules))
	}
	fs := cosWorkspaceFilesGetState()
	if fs == nil || fs.tenant != cur {
		return "工作区文件"
	}
	if fs.err != "" {
		return "工作区文件读取失败，见下方错误。"
	}
	if fs.docs == nil {
		return "工作区文件加载中…"
	}
	if len(fs.docs) == 0 {
		return "工作区还没有文件/画布。"
	}
	return fmt.Sprintf("工作区共 %d 个文件/画布（服务端持久化）。", len(fs.docs))
}

// cosWBDSuggestions 建议≤3：仅从规则口径真实字段里能直接看出的缺项给出；文件页没有就不凑。
func cosWBDSuggestions(s *cosPanel, st *cosIAState, cur string) []cosWBCSug {
	if st == nil || st.docsTab != "rules" {
		return nil
	}
	rs := cosrulesGetState()
	if rs == nil || rs.tenant != cur || rs.err != "" || rs.data == nil {
		return nil
	}
	var out []cosWBCSug
	noOwner, pending := 0, 0
	for _, r := range rs.data.Rules {
		if cosRuleOwnerText(r) == "" {
			noOwner++
		}
		if strings.EqualFold(strings.TrimSpace(r.ThresholdState), "proposed") {
			pending++
		}
	}
	if noOwner > 0 {
		out = append(out, cosWBCSug{Text: fmt.Sprintf("%d 条规则未指定负责人（源数据未填）", noOwner)})
	}
	if pending > 0 {
		out = append(out, cosWBCSug{Text: fmt.Sprintf("%d 条规则阈值待确认（源数据 proposed）", pending)})
	}
	if len(out) > 3 {
		out = out[:3]
	}
	return out
}

// cosWorkbenchDocsView 资料新模板（docs）。
func (a *App) cosWorkbenchDocsView(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s == nil || s.client == nil {
		return
	}
	st := cosIAGetState()
	cosIASyncTenant(st, s)
	cur, _ := s.client.tenantInfo()
	ui.Column(c.Key("cos-wb-docs")).Grow(1).MinHeight(0).FillWidth().
		Background(cosWBCWarmBG(p)).Children(func() {
		cosWBCHeadBand(c, p, "资料", cosWBDTitleMeta(s, st, cur), cosWBDOneLiner(s, st, cur),
			cosWBDSuggestions(s, st, cur))
		// 真实两 tab（工作区文件 / 规则口径），状态沿用 cosIAGetState().docsTab。
		cosIATabBar(c, s, p, "wbd", st.docsTab, []cosIATab{
			{"files", "工作区文件"}, {"rules", "规则口径"},
		}, func(id string) { st.docsTab = id })
		ui.Row(c).Grow(1).MinHeight(0).FillWidth().Padding(0, 14, 10, 14).Gap(10).Children(func() {
			// 主区：直接复用既有真实内容（含其按钮/写口/只读/错误与加载态）。
			ui.Column(c.Key(s.key("wbd-main-pane"))).Grow(1).MinWidth(0).FillHeight().MinHeight(0).
				Background(p.Card).Border(1, cosWBCWarmLine(p)).Radius(8).Clip().Children(func() {
				if st.docsTab == "rules" {
					a.cosIARulesReadOnly(c, s, p)
					return
				}
				a.cosWorkspaceFilesContent(c, s, p)
			})
			// 右侧元信息：只展示真实字段（选中文件的元信息 / 展开规则的字段），不编版本/负责人。
			a.cosWBDContextPane(c, s, p, st, cur)
		})
	})
}

func (a *App) cosWBDContextPane(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosIAState, cur string) {
	ui.Column(c.Key(s.key("wbd-context-pane"))).Width(264).Shrink(0).FillHeight().MinHeight(0).
		Background(cosWBCWarmPanel(p)).Border(1, cosWBCWarmLine(p)).Radius(8).Clip().Children(func() {
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(10, 12, 10, 12).Gap(3).Children(func() {
				if st.docsTab == "rules" {
					a.cosWBDRulesMeta(c, p, st, cur)
					return
				}
				a.cosWBDDocMeta(c, p, cur)
			})
		})
	})
}

func cosWBDMetaLine(c *ui.Context, p *theme.Palette, label, val string) {
	ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Margin(2, 0, 0, 0).Children(func() {
		ui.Text(c, label).FontSize(textXs).TextColor(cosWBCWarmFaint(p)).Shrink(0).Width(64)
		ui.Text(c, orDash(val)).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
	})
}

// cosWBDDocMeta 工作区文件右侧元信息：选中文件显示其真实元数据；未选中只给真实概览。
func (a *App) cosWBDDocMeta(c *ui.Context, p *theme.Palette, cur string) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
		ui.Text(c, "文件元信息").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1)
		ui.Text(c, "来源").FontSize(10.5).TextColor(cosWBCWarmFaint(p))
	})
	fs := cosWorkspaceFilesGetState()
	if fs == nil || fs.tenant != cur {
		ui.Text(c, "加载中…").FontSize(textXs).TextColor(cosWBCWarmMuted(p)).Margin(4, 0, 0, 0)
		return
	}
	if fs.err != "" {
		ui.Text(c, "文件读取失败，见左侧错误。").FontSize(textXs).TextColor(cosWBCWarmMuted(p)).
			Margin(4, 0, 0, 0).Wrap()
		return
	}
	if fs.docs == nil {
		ui.Text(c, "加载中…").FontSize(textXs).TextColor(cosWBCWarmMuted(p)).Margin(4, 0, 0, 0)
		return
	}
	if fs.selected != "" {
		for i := range fs.docs {
			d := fs.docs[i]
			if d.ID != fs.selected {
				continue
			}
			ui.Text(c, d.name()).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Margin(4, 0, 0, 0).MaxLines(2).Wrap()
			cosWBDMetaLine(c, p, "类型", cosWorkspaceDocLabel(d))
			cosWBDMetaLine(c, p, "存储 ID", d.ID)
			cosWBDMetaLine(c, p, "TaskType", d.TaskType)
			cosWBDMetaLine(c, p, "状态", d.Status)
			created := ""
			if strings.TrimSpace(d.CreatedAt) != "" {
				created = cosalertsTime(d.CreatedAt)
			}
			cosWBDMetaLine(c, p, "创建时间", created)
			cosWBDMetaLine(c, p, "内容字数", fmt.Sprintf("%d 字", len([]rune(d.content()))))
			cosWBDMetaLine(c, p, "来源", "AgentTask 服务端存储")
			ui.Text(c, "文件/画布以 AgentTask（slack.file / slack.canvas）服务端持久化，工作区成员可见。").
				FontSize(textXs).TextColor(cosWBCWarmMuted(p)).Margin(5, 0, 0, 0).Wrap()
			return
		}
	}
	files, canvases := 0, 0
	for _, d := range fs.docs {
		if d.kind() == "canvas" {
			canvases++
		} else {
			files++
		}
	}
	ui.Text(c, fmt.Sprintf("%d 个（文件 %d · 画布 %d）", len(fs.docs), files, canvases)).
		FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Margin(4, 0, 0, 0).Wrap()
	ui.Text(c, "点左侧文件卡「查看全文」后，这里显示该文件元信息。").
		FontSize(textXs).TextColor(cosWBCWarmMuted(p)).Margin(3, 0, 0, 0).Wrap()
	ui.Text(c, "写操作 owner/ops，viewer 只读。").
		FontSize(textXs).TextColor(cosWBCWarmMuted(p)).Margin(3, 0, 0, 0).Wrap()
}

// cosWBDRulesMeta 规则口径右侧元信息：规则版本/业务日 + 当前展开规则的真实字段。
func (a *App) cosWBDRulesMeta(c *ui.Context, p *theme.Palette, st *cosIAState, cur string) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
		ui.Text(c, "规则元信息").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1)
		ui.Text(c, "只读").FontSize(10.5).TextColor(cosWBCWarmFaint(p))
	})
	rs := cosrulesGetState()
	if rs == nil || rs.tenant != cur {
		ui.Text(c, "加载中…").FontSize(textXs).TextColor(cosWBCWarmMuted(p)).Margin(4, 0, 0, 0)
		return
	}
	if rs.err != "" {
		ui.Text(c, "规则读取失败，见左侧错误。").FontSize(textXs).TextColor(cosWBCWarmMuted(p)).
			Margin(4, 0, 0, 0).Wrap()
		return
	}
	if rs.data == nil {
		ui.Text(c, "加载中…").FontSize(textXs).TextColor(cosWBCWarmMuted(p)).Margin(4, 0, 0, 0)
		return
	}
	ui.Text(c, fmt.Sprintf("规则口径 · 共 %d 条", len(rs.data.Rules))).
		FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Margin(4, 0, 0, 0)
	cosWBDMetaLine(c, p, "规则版本", rs.data.Version)
	cosWBDMetaLine(c, p, "业务日", rs.data.BusinessDay)
	var openRule *cosBusinessRule
	for i := range rs.data.Rules {
		id := strings.TrimSpace(rs.data.Rules[i].ID)
		if st != nil && st.rulesOpen[id] {
			openRule = &rs.data.Rules[i]
			break
		}
	}
	ui.Box(c).FillWidth().Height(1).Shrink(0).Background(cosWBCWarmLine2(p)).Margin(6, 0, 4, 0)
	if openRule == nil {
		ui.Text(c, "点开左侧规则卡，这里显示负责人 / 阈值 / 规则版本等真实字段。").
			FontSize(textXs).TextColor(cosWBCWarmMuted(p)).Wrap()
	} else {
		ui.Text(c, strings.TrimSpace(openRule.ID+" "+openRule.Title)).
			FontSize(textSm).FontWeight(600).TextColor(p.Foreground).MaxLines(2).Wrap()
		for _, kv := range cosRuleDetailRows(*openRule) {
			cosWBDMetaLine(c, p, kv.Label, cosHumanRuleText(kv.Value))
		}
	}
	ui.Box(c).FillWidth().Height(1).Shrink(0).Background(cosWBCWarmLine2(p)).Margin(6, 0, 4, 0)
	ui.Text(c, "只读；改规则走右上角「设置」或「业务规则」页审批。").
		FontSize(textXs).TextColor(cosWBCWarmMuted(p)).Wrap()
}
