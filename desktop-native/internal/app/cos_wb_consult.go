package app

// 工作台对话框「常见咨询」命令（2026-12-31 创始人：「对话框中增加 Excel 表格里面的常见咨询问题的命令」）。
//
// 数据来自 commitment-os/docs/客户档案/盛包/20261224-运营梳理1.0.xlsx 的「客户咨询场景」表：
// 场景名与「客户典型问法」逐字取用（4 类场景 × 4 条问法），不编造问题、不改写成别的业务口径。
// 交互：对话框底栏「常见咨询」→ 选场景 → 选问法；普通问法直接发送；含占位符 XX 的问法先填入
// 输入框并聚焦，等运营把 XX 改成真实产品名后再发送，避免把占位符当业务输入发出去。

import "github.com/egoist/mygo/ui"

type cosWBConsultQuestion struct {
	Text       string
	NeedsInput bool // 问法里有 XX 这类占位符：先填入输入框修改，不直接发送
}

type cosWBConsultGroup struct {
	Scenario  string
	Questions []cosWBConsultQuestion
}

// cosWBConsultGroups 运营梳理 Excel「客户咨询场景」表的场景 + 客户典型问法。
func cosWBConsultGroups() []cosWBConsultGroup {
	return []cosWBConsultGroup{
		{
			Scenario: "货在哪 / 到货时间",
			Questions: []cosWBConsultQuestion{
				{Text: "我的货到哪了？"},
				{Text: "这单什么时候能到？"},
				{Text: "昨天下的单发出了吗？"},
				{Text: "说好今天到的怎么还没来？"},
			},
		},
		{
			Scenario: "开票",
			Questions: []cosWBConsultQuestion{
				{Text: "我要开票"},
				{Text: "这个月发票什么时候能开？"},
				{Text: "上个月的发票还没收到"},
				{Text: "发票抬头/税号写错了，要重开"},
			},
		},
		{
			Scenario: "找产品 / 规格是否可做",
			Questions: []cosWBConsultQuestion{
				{Text: "你们有没有 XX？", NeedsInput: true},
				{Text: "这个尺寸/克重/材质能做吗？"},
				{Text: "上次买的那个还有吗？"},
				{Text: "能不能按我们的版面定制？"},
			},
		},
		{
			Scenario: "账单有疑问 / 要凭证",
			Questions: []cosWBConsultQuestion{
				{Text: "这笔费用怎么算的？"},
				{Text: "这个数量不对，我要看签收单"},
				{Text: "上个月退的货扣了没有？"},
				{Text: "账单跟我们对不上"},
			},
		},
	}
}

// MenuLabel 菜单项文案：需要先改占位符的问法在尾部给出提示，点击不会直接发送。
func (q cosWBConsultQuestion) MenuLabel() string {
	if q.NeedsInput {
		return q.Text + "（先填入再改）"
	}
	return q.Text
}

// cosWBConsultMenu 「常见咨询」下拉菜单：4 个场景各带一组问法（子菜单）。
// 正在回答时禁用所有问法，避免重复发送；菜单本身仍打开可查看。
func (a *App) cosWBConsultMenu(s *cosPanel, wb *cosWBState) func(m *ui.Menu) {
	return func(m *ui.Menu) {
		busy := wb != nil && wb.busy
		if busy {
			m.Item("正在回答，稍后再选").Disabled(true)
			m.Separator()
		}
		for gi, g := range cosWBConsultGroups() {
			if gi > 0 {
				m.Separator()
			}
			g := g
			m.Submenu(g.Scenario, func(m *ui.Menu) {
				for _, q := range g.Questions {
					q := q
					if m.Item(q.MenuLabel()).Disabled(busy).Chosen() {
						a.cosWBPickConsult(s, q)
					}
				}
			})
		}
	}
}

// cosWBPickConsult 选中一条常见咨询：含占位符的先填入并聚焦输入框；其余直接走既有发送链路。
func (a *App) cosWBPickConsult(s *cosPanel, q cosWBConsultQuestion) {
	wb := cosWBGet()
	if wb == nil || wb.busy {
		return
	}
	if q.NeedsInput {
		wb.input = q.Text
		wb.focusComposer = true
		return
	}
	a.cosWBSend(s, q.Text)
}
