package app

// 工作台输入辅助（2026-12-31）：
//   - @：插入当前真实待办的引用（不是服务端 mention/通知协议；只是把真实单号/事项带进本轮问题）。
//   - /：前端本地命令目录，把 Orca 式斜杠入口接到既有「常见咨询」真实问法（走真实 /chat/stream）。
// 不新增后端协议、不伪造技能执行/模型切换；没有数据时菜单如实给空态。

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosWBRefOption struct {
	Label string // 菜单显示：事项/单号 + 标题
	Token string // 插入输入框的 @ 引用
}

// cosWBRefOptions 从当前已加载的真实 work-inbox 取可引用事项（待办/等待中），按出现顺序去重，最多 12 条。
func cosWBRefOptions(d *cosWorkInboxResp) []cosWBRefOption {
	if d == nil {
		return nil
	}
	out := make([]cosWBRefOption, 0, 8)
	seen := map[string]bool{}
	for _, it := range d.Items {
		if it.State != "todo" && it.State != "waiting" {
			continue
		}
		ref := strings.TrimSpace(it.OrderNo)
		if ref == "" {
			ref = strings.TrimSpace(it.Subject)
		}
		if ref == "" {
			ref = strings.TrimSpace(it.Title)
		}
		if ref == "" || seen[ref] {
			continue
		}
		seen[ref] = true
		label := ref
		if title := strings.TrimSpace(it.Title); title != "" && title != ref {
			label += " · " + title
		}
		out = append(out, cosWBRefOption{Label: label, Token: "@" + ref})
		if len(out) >= 12 {
			break
		}
	}
	return out
}

// cosWBInsertReference 把 @引用 追加进输入框（已有同一引用不重复加），并请求焦点。
func cosWBInsertReference(wb *cosWBState, token string) {
	if wb == nil {
		return
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return
	}
	cur := strings.TrimSpace(wb.input)
	if cur == "" {
		wb.input = token + " "
	} else if !strings.Contains(cur, token) {
		wb.input = cur + " " + token + " "
	} else {
		wb.input = wb.input + " "
	}
	wb.focusComposer = true
}

// cosWBMentionMenu 引用当前待办菜单；空态如实说明，不填示例数据。
func (a *App) cosWBMentionMenu(s *cosPanel, wb *cosWBState) func(m *ui.Menu) {
	return func(m *ui.Menu) {
		if wb != nil {
			a.cosWBMentionMembersEnsure(s)
		}
		busy := wb != nil && wb.busy
		m.Item("通知 / 指派成员（站内）").Disabled(true)
		switch {
		case wb == nil:
			m.Item("未就绪").Disabled(true)
		case wb.mentionMembersLoading:
			m.Item("成员加载中…").Disabled(true)
		case wb.mentionMembersErr != "" && len(wb.mentionMembers) == 0:
			m.Item("成员目录不可用；仍可手打 @姓名").Disabled(true)
			if m.Item("重试加载成员").Disabled(busy).Chosen() {
				wb.mentionMembersFor = ""
				a.cosWBMentionMembersEnsure(s)
			}
		case len(wb.mentionMembers) == 0:
			m.Item("暂无可通知成员").Disabled(true)
		default:
			for i, mm := range wb.mentionMembers {
				if i >= 12 {
					break
				}
				mm := mm
				label := "通知 " + cosWBMentionToken(mm)
				if r := strings.TrimSpace(mm.RoleLabel); r != "" {
					label += " · " + r
				}
				if m.Item(label).Disabled(busy).Chosen() {
					cosWBInsertMention(wb, mm)
				}
			}
		}
		m.Separator()
		wi := cosWIGet()
		var data *cosWorkInboxResp
		if wi != nil {
			data = wi.data
		}
		opts := cosWBRefOptions(data)
		if len(opts) == 0 {
			m.Item("当前没有可引用的待办事项").Disabled(true)
		}
		if busy {
			m.Item("正在回答，稍后再选").Disabled(true)
			m.Separator()
		}
		if len(opts) > 0 {
			m.Item("引用真实待办").Disabled(true)
		}
		for _, opt := range opts {
			opt := opt
			if m.Item(opt.Label).Disabled(busy).Chosen() {
				cosWBInsertReference(wb, opt.Token)
			}
		}
	}
}

// cosWBSlashCommands 从既有「常见咨询」问法生成 / 命令候选；query 为输入框全文（含开头的 /）。
// 先按 / 后的词做不区分大小写子串过滤；空结果不编命令。保持原问法顺序与占位符提示。
func cosWBSlashCommands(query string) []cosWBConsultQuestion {
	q := strings.TrimSpace(query)
	if !strings.HasPrefix(q, "/") {
		return nil
	}
	needle := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(q, "/")))
	out := make([]cosWBConsultQuestion, 0, 16)
	for _, g := range cosWBConsultGroups() {
		for _, item := range g.Questions {
			if needle == "" || strings.Contains(strings.ToLower(g.Scenario+" "+item.Text), needle) {
				out = append(out, item)
			}
		}
	}
	return out
}

// cosWBSlashMenu 输入框以 / 开头时的本地命令面板：只列真实常见咨询问法；
// 无匹配时提示按普通问题发送；正在回答时不可选。点选后复用 cosWBPickConsult。
func (a *App) cosWBSlashMenu(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState) {
	if wb == nil {
		return
	}
	raw := strings.TrimSpace(wb.input)
	if !strings.HasPrefix(raw, "/") {
		return
	}
	items := cosWBSlashCommands(raw)
	ui.Column(c).FillWidth().Shrink(0).Margin(0, 0, 4, 0).Padding(5, 6).Radius(8).
		Border(1, p.Border).Background(p.Card).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "斜杠命令 · 常见咨询").FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Grow(1)
			ui.Text(c, "选择后走真实问答").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		})
		if len(items) == 0 {
			ui.Text(c, "未识别该命令；可继续输入筛选，或按普通问题发送。").FontSize(textXs).
				TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			return
		}
		shown := 0
		for _, q := range items {
			if shown >= 8 {
				break
			}
			q := q
			shown++
			if mgBtn(c.Key(s.key("wb-slash-"+itoa(shown))), p, btnOpt{
				V: btnGhost, Sm: true, Label: q.MenuLabel(),
			}).Shrink(0).FillWidth().Clicked() && (wb == nil || !wb.busy) {
				wb.input = ""
				a.cosWBPickConsult(s, q)
			}
		}
		if len(items) > shown {
			ui.Text(c, "继续输入可筛选更多（共 "+itoa(len(items))+" 条）").FontSize(textXs).
				TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		}
	})
}
