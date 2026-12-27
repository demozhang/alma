package app

// COS「问 Agent」入口（2026-12-27 阶段二第 9 项）：分区内容区头部一个按钮，
// 点击开 Alma 原生新对话，输入框预填「租户 + 分区 + 屏上数据摘要」2-4 行事实，
// 不自动发送——用户确认/修改后自己发（保守第一版）。
//
// 最短路径（摸真值摸出来的，2026-12-27 读码钉死）：
//   - 新对话 = navigate("")（home 即新对话，composer key 为 ""）；
//   - 预填 = a.draft[""]（composer.go n1NewChatDraftLoad 首建时读它），
//     与 chatview_banners.go  recipes 预填同一口子，不新造机制；
//   - home 已有用户自己的草稿时不覆盖（用户的话优先），只开页。
//
// 红线：摘要只拼已加载到内存的数据（各分区包级单例 / cosPanel），不新发网络
// 请求；不动 Alma 原有结构；不自动发送、不新造写操作。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
)

// cosAskAgentBtn 是分区头部的「问 Agent」按钮。Key 构造前用 Context.Key 设
// （mygo 纪律：有状态控件构造后 .Key() 会 panic）。
func (a *App) cosAskAgentBtn(c *ui.Context, key, prompt string) ui.Element {
	return ui.Button(c.Key(key), "问 Agent").OnClick(func() {
		a.cosAskAgentOpen(prompt)
	})
}

// cosAskAgentOpen 开 Alma 新对话并预填 prompt（不自动发送）。
func (a *App) cosAskAgentOpen(prompt string) {
	if a.draft[""] == "" {
		a.draft[""] = prompt
	}
	a.navigate("")
}

// cosAskTenant 取当前租户名（没名字退回租户 id，再没有如实说未知——不编）。
func cosAskTenant(s *cosPanel) string {
	id, name := s.client.tenantInfo()
	if name != "" {
		return name
	}
	if id != "" {
		return id
	}
	return "未知租户"
}

// cosAskJoin 拼行（去掉尾部空行）。
func cosAskJoin(lines ...string) string {
	return strings.Join(lines, "\n")
}

// ---- 各分区摘要（只拼内存数据；每个最多列 3 条明细，多了说剩余条数）----

// cosAskPromptApprovals 审批：待批数 + 前 3 张的 action/金额。
func (a *App) cosAskPromptApprovals(s *cosPanel) string {
	lines := []string{
		"【承诺 OS · 审批】租户：" + cosAskTenant(s),
		fmt.Sprintf("待批 %d 张：", len(s.approvals)),
	}
	for i, ap := range s.approvals {
		if i == 3 {
			lines = append(lines, fmt.Sprintf("……另有 %d 张", len(s.approvals)-3))
			break
		}
		if cents := ap.amountCents(); cents > 0 {
			lines = append(lines, fmt.Sprintf("- %s ¥%.2f", ap.Action, float64(cents)/100))
		} else {
			lines = append(lines, "- "+ap.Action)
		}
	}
	lines = append(lines, "这些待批审批我该怎么处理？请逐张给建议，批准/驳回我会在客户端亲手操作。")
	return cosAskJoin(lines...)
}

// cosAskPromptTodo 待办：总数/L2 数 + 前 3 条标题。
func (a *App) cosAskPromptTodo(s *cosPanel) string {
	in := s.inbox
	lines := []string{
		"【承诺 OS · 待办】租户：" + cosAskTenant(s),
		fmt.Sprintf("待办 %d 条（L2 处置 %d）：", in.Total, in.Levels["L2"]),
	}
	for i, it := range in.Items {
		if i == 3 {
			lines = append(lines, fmt.Sprintf("……另有 %d 条", len(in.Items)-3))
			break
		}
		tag := "L1"
		if it.Bucket == "stuck" || it.Priority >= 3 {
			tag = "L2"
		}
		lines = append(lines, "- ["+tag+"] "+it.Title)
	}
	lines = append(lines, "请帮我排处理顺序并给处置建议。")
	return cosAskJoin(lines...)
}

// cosAskPromptBrief 今日运营：总体结论 + 今日新单/存量/流程各一行。
func (a *App) cosAskPromptBrief(s *cosPanel) string {
	bf := s.brief
	return cosAskJoin(
		"【承诺 OS · 今日运营】租户："+cosAskTenant(s),
		"总体："+bf.Overall.VerdictLabel+" — "+bf.Overall.Headline,
		fmt.Sprintf("今日新单 %d（昨日 %d）· 金额 ¥%.2f · 存量 %d 单 · 流程人工待办 %d 条",
			bf.TodayOrders.Count, bf.TodayOrders.PreviousDayCount, bf.TodayOrders.AmountTotal,
			bf.Execution.ActiveOrders, bf.Workflow.ManualPending),
		"请基于以上给出今日运营建议。",
	)
}

// cosAskPromptKPI 运营 KPI：总体 + 指标口径计数 + 命中最多的规则。
func (a *App) cosAskPromptKPI(s *cosPanel) string {
	st := coskpiGet()
	k := st.data
	lines := []string{
		"【承诺 OS · 运营 KPI】租户：" + cosAskTenant(s),
		"总体：" + coskpiStateLabel(k.Overall.State) + " — " + k.Overall.Headline,
		fmt.Sprintf("指标 %d 项：可算 %d · 代理 %d · 缺 %d",
			k.Summary.MetricTotal, k.Summary.Measured, k.Summary.Proxy, k.Summary.Unavailable),
	}
	top, n := "", 0
	for _, h := range k.RuleHits {
		if h.Count > n {
			top, n = h.Rule+" "+h.Title, h.Count
		}
	}
	if top != "" {
		lines = append(lines, fmt.Sprintf("规则命中最多：%s（%d 单）", top, n))
	}
	lines = append(lines, "请针对以上 KPI 给出改善建议。")
	return cosAskJoin(lines...)
}

// cosAskPromptOrders 订单监控：业务日 + 今日新单/金额 + 存量。
func (a *App) cosAskPromptOrders(s *cosPanel) string {
	bd := cosordersSt.board
	return cosAskJoin(
		"【承诺 OS · 订单监控】租户："+cosAskTenant(s),
		fmt.Sprintf("业务日 %s：今日新单 %d · 金额 ¥%.2f（%d 单有金额）",
			bd.BusinessDay, bd.Today.OrderCount,
			float64(bd.Today.AmountTotalCents)/100, bd.Today.AmountCovered),
		fmt.Sprintf("存量 %d 单", bd.Stock.Total),
		"请就以上订单数据给出跟进建议。",
	)
}

// cosAskPromptAlerts 报警：类数/通知数/失败巡检数 + 命中最多的规则。
func (a *App) cosAskPromptAlerts(s *cosPanel) string {
	al, wf := cosalertsSt.data.Alerts, cosalertsSt.data.Wf
	failed := 0
	for _, n := range wf.Notifications {
		if n.Status != "ok" {
			failed++
		}
	}
	lines := []string{
		"【承诺 OS · 报警】租户：" + cosAskTenant(s),
		fmt.Sprintf("当前报警 %d 类 · 通知 %d 条 · 失败巡检 %d 条", len(al.Alerts), len(wf.Notifications), failed),
	}
	if rules := cosalertsSortRules(al.Alerts); len(rules) > 0 {
		lines = append(lines, fmt.Sprintf("命中最多的规则：%s（%d 条）", rules[0].Rule, rules[0].Count))
	}
	lines = append(lines, "请帮我判断哪些报警需要立即处置。")
	return cosAskJoin(lines...)
}

// cosAskPromptLearning 学习闭环：场景/案例数 + 一致率主行（无能力时如实说尚无）。
func (a *App) cosAskPromptLearning(s *cosPanel) string {
	ov := coslearningGetState().data
	return cosAskJoin(
		"【承诺 OS · 学习闭环】租户："+cosAskTenant(s),
		fmt.Sprintf("学习场景 %d 个 · 案例 %d 条", len(ov.Scopes), ov.Summary.CasesTotal),
		cosLearningAgreementHead(ov),
		"请基于学习闭环数据给出改进建议。",
	)
}

// cosAskPromptLedger 决策账：窗口/有效决策数/缺口数。
func (a *App) cosAskPromptLedger(s *cosPanel) string {
	ov := cosledgerGetState().data
	return cosAskJoin(
		"【承诺 OS · 决策账】租户："+cosAskTenant(s),
		fmt.Sprintf("近 %d 天有效决策 %d 条 · 数据缺口 %d 条", ov.WindowDays, ov.DecisionCases.Total, len(ov.Gaps)),
		"请基于决策账数据给出改进建议。",
	)
}
