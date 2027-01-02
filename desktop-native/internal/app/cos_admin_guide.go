package app

// 系统管理「使用指南」页（平台管理员控制台内，2026-12-31）。
//
// 目的：把「应用上架 / 数据对齐 / 规则对齐」做成能照着做的界面指南，并与真实页面联动
// （每个步骤/章节都有跳到真实页面的按钮，不做假按钮；复制清单有回执）。不是死文档：
// 数据全部结构化为 Go structs（cos_admin_guide_content.go），与 commitment-os 已合 main 的
// 客户 IT 接入指南 / 接入标准 v1（CIT-01..55，PR #171 @ 7324e510）、规范③、规范①对齐，
// 文档更新时改内容数据即可，页面与跳转逻辑不用动。
//
// 权限与边界：
//   - 页面挂在 cosPlatformAdminContent（cosSecPlatformAdmin）内，非平台管理员只看到无权限文案，
//     不渲染任何指南内容/跳转/写入口，也不发请求；
//   - 相关页面（系统管理/应用市场/数据源/映射与权限/能力版本/租户 LLM 网关）的
//     「查看使用指南」入口只在 s.client.platform 才渲染（helper cosAdminGuideLinkButton）；
//   - 平台控制台 drill-in 只读：向导写入口（新建数据源）在控制台模式隐藏并给中文说明，
//     不伪装可写；写操作由目标租户 owner/ops 执行（平台管理员代写权限模型未拍板）；
//   - 指南文本不含任何密钥/token/连接串；凭据只写不读，页面不显示/不打印明文。
//   - 不新增租户分支；按钮走 mgBtn（不新增 ButtonBase allow-list 失败）；
//     可复制文本放在非可点容器的普通 Text（.Selectable()）里，复制按钮走 c.WriteClipboard。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	cosAdminGuideDocPath = "docs/runbooks/客户IT数据与应用接入指南.md"
	cosAdminGuideVersion = "v1 · 2026-12-31（对齐已合 main 的客户 IT 接入指南 / 接入标准 CIT-01..55）"
)

type cosGuideActionKind string

const (
	cosGuideActSection  cosGuideActionKind = "section"
	cosGuideActAdminTab cosGuideActionKind = "admin_tab"
	cosGuideActWizard   cosGuideActionKind = "wizard"
)

// cosGuideAction 指南里的一个跳转动作：复用既有导航函数（cosEnterSection / 平台管理 tab 状态 /
// cosWizardOpen），不新造路由；NeedsTenant 只用于文案提示（控制台 drill 需先在页面顶部选目标租户）。
type cosGuideAction struct {
	Label       string
	Kind        cosGuideActionKind
	Sec         string
	Tab         string
	NeedsTenant bool
}

type cosGuideStep struct {
	No      string
	Title   string
	Body    string
	Where   string // 对应真实页面/按钮（文案）
	Actions []cosGuideAction
}

type cosGuideList struct {
	Title string
	Check bool // true = 勾选清单（□）
	Items []string
}

type cosGuideTable struct {
	Title   string
	Head    []string
	Weights []float32
	Rows    [][]string
}

// cosGuideCopy 可复制文本块：正文放在非可点容器（可拖选）里，旁边一个复制按钮；
// 点击后把 Text 写进剪贴板并显示回执（copyNote）。
type cosGuideCopy struct {
	Key    string
	Title  string
	Button string
	Text   string
}

type cosGuideChapter struct {
	ID      string
	No      string
	Title   string
	Summary string
	Intro   []string
	Actions []cosGuideAction
	Copies  []cosGuideCopy
	Steps   []cosGuideStep
	Lists   []cosGuideList
	Tables  []cosGuideTable
	Gaps    []string // 当前边界/缺口（如实告知，不伪装已可用）
	Notes   []string
}

type cosAdminGuideState struct {
	chapter  string          // 当前章节 ID（每次只显示一章，避免 megapage）
	copyNote string          // 复制成功回执
	expanded map[string]bool // 可复制文本块是否展开全文（默认只预览前几行，避免大段文本顶在页首）
}

var cosAdminGuideSt *cosAdminGuideState

func cosAdminGuideGetState() *cosAdminGuideState {
	if cosAdminGuideSt == nil {
		cosAdminGuideSt = &cosAdminGuideState{chapter: "flow"}
	}
	if strings.TrimSpace(cosAdminGuideSt.chapter) == "" {
		cosAdminGuideSt.chapter = "flow"
	}
	if cosAdminGuideSt.expanded == nil {
		cosAdminGuideSt.expanded = map[string]bool{}
	}
	return cosAdminGuideSt
}

// cosAdminGuideWizardAllowed 新建数据源向导入口权限：owner/ops 且非平台控制台（drill-in 只读）。
func cosAdminGuideWizardAllowed(s *cosPanel) bool {
	return cosRoleCanManageConsole(s) && !cosConsoleMode(s)
}

// cosAdminGuideOpen 从系统管理/应用市场/数据源/映射与权限/能力版本/LLM 网关等页跳到
// 「系统管理 → 使用指南」。仅平台管理员（s.client.platform），非平台直接忽略（不切页、不请求）。
func (a *App) cosAdminGuideOpen(s *cosPanel) {
	if s == nil || s.client == nil || !s.client.platform {
		return
	}
	st := cosPlatformAdminGetState()
	st.tab = "guide"
	st.confirm, st.actErr, st.note = "", "", ""
	a.cosEnterSection(s, cosSecPlatformAdmin)
}

// cosAdminGuideLinkButton 相关页面的「查看使用指南」入口：仅平台管理员渲染（非平台不出现假按钮）。
func (a *App) cosAdminGuideLinkButton(c *ui.Context, s *cosPanel, p *theme.Palette, key string) {
	if s == nil || s.client == nil || !s.client.platform {
		return
	}
	if mgBtn(c.Key(s.key(key)), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "查看使用指南"}).Shrink(0).Clicked() {
		a.cosAdminGuideOpen(s)
	}
}

// cosAdminGuideRunAction 指南跳转：全部走既有导航/选中状态函数（fail-closed：非平台不做 tab 跳转）。
func (a *App) cosAdminGuideRunAction(s *cosPanel, act cosGuideAction) {
	if s == nil || s.client == nil {
		return
	}
	switch act.Kind {
	case cosGuideActAdminTab:
		if !s.client.platform {
			return
		}
		st := cosPlatformAdminGetState()
		st.tab = act.Tab
		st.confirm, st.actErr, st.note = "", "", ""
		a.cosEnterSection(s, cosSecPlatformAdmin)
	case cosGuideActSection:
		if strings.TrimSpace(act.Sec) == "" {
			return
		}
		a.cosEnterSection(s, act.Sec)
	case cosGuideActWizard:
		if !cosAdminGuideWizardAllowed(s) {
			return
		}
		a.cosWizardOpen(s)
		a.cosEnterSection(s, cosSecSources)
	}
}

// ---- 视图 ----

// cosPlatformAdminGuideTab 系统管理 → 使用指南 tab（仅平台管理员可达；由 cosPlatformAdminContent 门控）。
func (a *App) cosPlatformAdminGuideTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosPlatformAdminState) {
	gs := cosAdminGuideGetState()
	chapters := cosAdminGuideChapters()
	cur := chapters[0]
	for _, ch := range chapters {
		if ch.ID == gs.chapter {
			cur = ch
			break
		}
	}
	ui.Text(c, "使用指南 · 应用上架 / 数据对齐 / 规则对齐").
		FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Wrap()
	ui.Text(c, "平台管理员、租户所有者/运营与客户 IT 对照使用。本页只放结构化摘要与可复制清单，不含任何密钥；给 IT 的文档路径见页末折叠。").
		FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 5, 0).Wrap()
	if cosConsoleMode(s) {
		dt := cosConsoleDrillGetState()
		hint := "当前在平台控制台：去租户页（应用市场/数据源/映射与权限/能力版本/LLM 租户页）需先在页面顶部选择目标租户。控制台钻取只读：以目标租户为上下文查看但不改动数据，写入请由该租户所有者或运营操作。"
		if strings.TrimSpace(dt.tenantID) != "" {
			hint = "当前目标租户：" + cosConsoleDrillTenantLabel(dt.tenantID, dt.tenantName) + "。控制台钻取只读：以目标租户为上下文查看但不改动数据，写入请由该租户所有者或运营操作。"
		}
		ui.Text(c, hint).FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 5, 0).Wrap()
	}

	// 章节导航（一次只显示一章；按钮走 mgBtn，不新增自绘按钮 allow-list）。
	ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Margin(4, 0, 6, 0).Children(func() {
		for _, ch := range chapters {
			ch := ch
			v := btnGhost
			if ch.ID == cur.ID {
				v = btnPrimary
			}
			if mgBtn(c.Key(s.key("guide-chapter-"+ch.ID)), p, btnOpt{V: v, Sm: true, Label: ch.No + " " + ch.Title}).Shrink(0).Clicked() {
				if gs.chapter != ch.ID {
					gs.chapter = ch.ID
					gs.copyNote = ""
				}
			}
		}
	})
	if strings.TrimSpace(gs.copyNote) != "" {
		ui.Text(c, gs.copyNote).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(0, 0, 5, 0).Wrap()
	}
	a.cosAdminGuideChapterView(c, s, p, cur)
	cosHumanTechFold(c, p, "guide-docpath", "给 IT 的文档路径（"+cosAdminGuideVersion+"）："+cosAdminGuideDocPath)
}

func (a *App) cosAdminGuideChapterView(c *ui.Context, s *cosPanel, p *theme.Palette, ch cosGuideChapter) {
	ui.Text(c, ch.No+" "+ch.Title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
	if strings.TrimSpace(ch.Summary) != "" {
		ui.Text(c, ch.Summary).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	for _, para := range ch.Intro {
		ui.Text(c, para).FontSize(textXs).TextColor(p.Foreground.Alpha(0.86)).Margin(3, 0, 0, 0).Wrap()
	}
	if len(ch.Actions) > 0 {
		a.cosAdminGuideActionsRow(c, s, p, "guide-act-"+ch.ID, ch.Actions)
	}
	if ch.ID == "align" && !cosAdminGuideWizardAllowed(s) {
		ui.Text(c, "当前视图不显示「打开新建数据源向导」：平台控制台对租户页只读；请用目标租户所有者或运营账号在「设置 → 数据源」点「＋添加数据源」操作，管理员不能代写。").
			FontSize(textXs).TextColor(cvIndAmber(p)).Margin(2, 0, 4, 0).Wrap()
	}
	for _, cp := range ch.Copies {
		cp := cp
		a.cosAdminGuideCopyBlock(c, s, p, cp)
	}
	for _, stp := range ch.Steps {
		stp := stp
		ui.Column(c.Key(s.key("guide-step-"+ch.ID+"-"+strings.TrimSpace(stp.No)))).FillWidth().Padding(9).
			Margin(0, 0, 7, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
			ui.Text(c, stp.No+" · "+stp.Title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Wrap()
			if strings.TrimSpace(stp.Body) != "" {
				ui.Text(c, stp.Body).FontSize(textXs).TextColor(p.Foreground.Alpha(0.86)).Margin(3, 0, 0, 0).Wrap()
			}
			if strings.TrimSpace(stp.Where) != "" {
				ui.Text(c, "对应界面/按钮："+stp.Where).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
			}
			if len(stp.Actions) > 0 {
				a.cosAdminGuideActionsRow(c, s, p, "guide-step-act-"+ch.ID+"-"+strings.TrimSpace(stp.No), stp.Actions)
			}
		})
	}
	for _, l := range ch.Lists {
		l := l
		if strings.TrimSpace(l.Title) != "" {
			ui.Text(c, l.Title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Margin(7, 0, 2, 0).Wrap()
		}
		prefix := "· "
		if l.Check {
			prefix = "□ "
		}
		for _, it := range l.Items {
			ui.Text(c, prefix+it).FontSize(textXs).TextColor(p.Foreground.Alpha(0.86)).Margin(1, 0, 0, 0).Wrap()
		}
	}
	for _, t := range ch.Tables {
		t := t
		a.cosAdminGuideTableView(c, p, t)
	}
	if len(ch.Gaps) > 0 {
		ui.Text(c, "当前边界（如实告知，不要当已可用）").FontSize(textSm).FontWeight(600).
			TextColor(cvIndAmber(p)).Margin(9, 0, 2, 0).Wrap()
		for _, g := range ch.Gaps {
			ui.Text(c, "· "+g).FontSize(textXs).TextColor(p.Foreground.Alpha(0.86)).Margin(1, 0, 0, 0).Wrap()
		}
	}
	if len(ch.Notes) > 0 {
		ui.Text(c, "说明").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Margin(9, 0, 2, 0).Wrap()
		for _, n := range ch.Notes {
			ui.Text(c, "· "+n).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).Wrap()
		}
	}
}

func (a *App) cosAdminGuideActionsRow(c *ui.Context, s *cosPanel, p *theme.Palette, keyPrefix string, acts []cosGuideAction) {
	ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Margin(6, 0, 4, 0).Children(func() {
		for i, act := range acts {
			act := act
			if act.Kind == cosGuideActWizard && !cosAdminGuideWizardAllowed(s) {
				continue // 控制台只读：不做假按钮
			}
			if mgBtn(c.Key(s.key(fmt.Sprintf("%s-%d", keyPrefix, i))), p, btnOpt{V: btnOutlineSm, Sm: true, Label: act.Label}).Shrink(0).Clicked() {
				a.cosAdminGuideRunAction(s, act)
			}
		}
	})
}

// cosAdminGuideCopyBlock 可复制文本块：标题 + 复制按钮（mgBtn） + 非可点可选择正文。
// 正文默认只预览前 8 行（避免大段文本顶在页首），可点「展开全文」查看完整内容；复制按钮始终复制完整文本。
func (a *App) cosAdminGuideCopyBlock(c *ui.Context, s *cosPanel, p *theme.Palette, cp cosGuideCopy) {
	gs := cosAdminGuideGetState()
	lines := strings.Split(cp.Text, "\n")
	expanded := gs.expanded[cp.Key]
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(7, 0, 3, 0).Children(func() {
		ui.Text(c, cp.Title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
		if mgBtn(c.Key(s.key("guide-copy-"+cp.Key)), p, btnOpt{V: btnOutlineSm, Sm: true, Label: cp.Button}).Shrink(0).Clicked() {
			c.WriteClipboard(cp.Text)
			gs.copyNote = "已复制「" + cp.Title + "」（" + itoa(len([]rune(cp.Text))) + " 字），可直接粘贴到对接文档或工单。"
		}
	})
	body := cp.Text
	if len(lines) > 8 && !expanded {
		body = strings.Join(lines[:8], "\n") + fmt.Sprintf("\n……（共 %d 行；点「展开全文」查看完整内容，或直接点「%s」复制完整文本）", len(lines), cp.Button)
	}
	ui.Column(c).FillWidth().Padding(8).Margin(0, 0, 4, 0).Radius(radiusXs).
		Border(1, p.Border.Alpha(0.8)).Background(p.Muted.Alpha(0.25)).Children(func() {
		ui.Text(c, body).FontSize(textXs).TextColor(p.Foreground.Alpha(0.86)).Selectable().Wrap()
	})
	if len(lines) > 8 {
		lbl := "展开全文"
		if expanded {
			lbl = "收起全文"
		}
		if mgBtn(c.Key(s.key("guide-copy-toggle-"+cp.Key)), p, btnOpt{V: btnGhost, Sm: true, Label: lbl}).Shrink(0).Clicked() {
			gs.expanded[cp.Key] = !expanded
		}
	}
}

func (a *App) cosAdminGuideTableView(c *ui.Context, p *theme.Palette, t cosGuideTable) {
	if strings.TrimSpace(t.Title) != "" {
		ui.Text(c, t.Title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Margin(8, 0, 2, 0).Wrap()
	}
	ui.Column(c).FillWidth().Margin(2, 0, 8, 0).Border(1, p.Border).Radius(radiusSm).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Padding(5, 8).Background(p.Muted.Alpha(0.45)).Children(func() {
			for i, h := range t.Head {
				w := float32(1)
				if i < len(t.Weights) {
					w = t.Weights[i]
				}
				ui.Text(c, h).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(w).MinWidth(0).Wrap()
			}
		})
		for ri, row := range t.Rows {
			row := row
			last := ri == len(t.Rows)-1
			bwTop := float32(1)
			bwBottom := float32(0)
			if last {
				bwTop, bwBottom = 0, 0
			}
			ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Padding(5, 8).
				BorderWidth(bwTop, 0, bwBottom, 0).BorderColor(p.Border.Alpha(0.7)).Children(func() {
				for i := range t.Head {
					cell := ""
					if i < len(row) {
						cell = row[i]
					}
					w := float32(1)
					if i < len(t.Weights) {
						w = t.Weights[i]
					}
					ink := p.Foreground.Alpha(0.86)
					if i == 0 {
						ink = p.Foreground
					}
					ui.Text(c, cell).FontSize(textXs).TextColor(ink).Grow(w).MinWidth(0).Wrap()
				}
			})
		}
	})
}
