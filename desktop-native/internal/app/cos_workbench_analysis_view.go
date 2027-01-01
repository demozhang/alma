package app

// 统一工作台 · 分析（metrics 新 View 模板：标题带 + 一句话 + 真实 tabs + 既有指标/账本内容）
//
// 复用 cos_ia_pages.go 的 cosIAAnalysisContent 的全部真实 tab 与内容子组件：
// 运营 KPI / 岗位目标 / 工作账本 / 学习闭环 / 决策账 / 专有智能账。
// tab 状态继续放 cosIAGetState().analysisTab（换租户重置沿用 cosIASyncTenant）；
// 不删功能、不造 KPI：一句话与建议只从当前 tab 已加载的真实 state 里取，取不到就老实给页签名。
// 旧的 cosIAAnalysisContent 保留给无人车等调用；刷新仍走 cosRefreshSectionData 原分支。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

func cosWBAAnalysisTabs() []cosIATab {
	return []cosIATab{
		{"kpi", "运营 KPI"}, {"delay", "延迟归因"}, {"role-goals", "岗位目标"}, {"work-ledger", "工作账本"},
		{"learning", "学习闭环"}, {"decision", "决策账"}, {"proprietary", "专有智能账"},
	}
}

func cosWBATabLabel(id string) string {
	switch id {
	case "delay":
		return "延迟归因"
	case "role-goals":
		return "岗位目标"
	case "work-ledger":
		return "工作账本"
	case "learning":
		return "学习闭环"
	case "decision":
		return "决策账"
	case "proprietary":
		return "专有智能账"
	default:
		return "运营 KPI"
	}
}

// cosWBAMeta 标题带的筛选/截至摘要：当前页签 + 当前 tab 真实业务日（有才写）。
func cosWBAMeta(s *cosPanel, st *cosIAState, cur string) string {
	id := "kpi"
	if st != nil && st.analysisTab != "" {
		id = st.analysisTab
	}
	meta := "当前页签：" + cosWBATabLabel(id)
	switch id {
	case "kpi":
		if k := coskpiGet(); k != nil && k.tenant == cur && k.data != nil &&
			k.dataErr == "" && strings.TrimSpace(k.data.BusinessDay) != "" {
			meta += " · 业务日 " + strings.TrimSpace(k.data.BusinessDay)
		}
	case "delay":
		if ds := cosDelayGet(); ds != nil && ds.tenant == cur && ds.data != nil &&
			ds.err == "" && strings.TrimSpace(ds.data.BusinessDay) != "" {
			meta += " · 业务日 " + strings.TrimSpace(ds.data.BusinessDay)
		}
	case "role-goals":
		if rg := cosRoleGoalsGet(); rg != nil && rg.tenant == cur && rg.data != nil &&
			rg.err == "" && strings.TrimSpace(rg.data.BusinessDay) != "" {
			meta += " · 业务日 " + strings.TrimSpace(rg.data.BusinessDay)
		}
	}
	return meta
}

func cosWBARuleHits(hits []cosKPIRuleHit) (total int, topRule string, topCount int) {
	for _, h := range hits {
		total += h.Count
		if h.Count > topCount {
			topCount = h.Count
			topRule = strings.TrimSpace(h.Rule + " " + h.Title)
		}
	}
	return
}

// cosWBAOneLiner 一句话：当前 tab 有真实数据就给真实摘要，否则只给页签名（不编）。
func cosWBAOneLiner(s *cosPanel, st *cosIAState, cur string) string {
	id := "kpi"
	if st != nil && st.analysisTab != "" {
		id = st.analysisTab
	}
	switch id {
	case "delay":
		ds := cosDelayGet()
		if ds != nil && ds.tenant == cur && ds.err == "" && !ds.loading && ds.data != nil {
			if h := strings.TrimSpace(ds.data.Summary.Headline); h != "" {
				return "延迟归因：" + h
			}
		}
		return "延迟归因"
	case "role-goals":
		rg := cosRoleGoalsGet()
		if rg != nil && rg.tenant == cur && rg.err == "" && !rg.loading && rg.data != nil {
			sm := rg.data.Summary
			return fmt.Sprintf("岗位目标：共 %d 项 · 当日可算 %d 项 · 未接入 %d 项 · 目标待定 %d 项",
				sm.Total, sm.Computed, sm.Unavailable, sm.TargetPending)
		}
		return "岗位目标"
	case "work-ledger":
		wl := cosWLGetState()
		if wl != nil && wl.tenant == cur && wl.err == "" && wl.summary != nil {
			ct := wl.summary.Counts
			return fmt.Sprintf("工作账本：进行中 %d 项 · 逾期 %d 项 · 等待中 %d 项", ct.Active, ct.Overdue, ct.Waiting)
		}
		return "工作账本"
	case "learning":
		ls := coslearningGetState()
		if ls != nil && ls.tenant == cur && ls.err == "" && ls.data != nil {
			ov := ls.data
			if len(ov.Scopes) == 0 {
				return "学习闭环：暂无学习案例"
			}
			return fmt.Sprintf("学习闭环：学习场景 %d 个 · 案例 %d · 更新于 %s",
				len(ov.Scopes), ov.Summary.CasesTotal, cosalertsTime(ov.GeneratedAt))
		}
		return "学习闭环"
	case "decision":
		ls := cosledgerGetState()
		if ls != nil && ls.tenant == cur && ls.err == "" && ls.data != nil {
			d := ls.data
			days := d.DecisionCases.WindowDays
			if days <= 0 {
				days = d.WindowDays
			}
			return fmt.Sprintf("决策账：近 %d 天决策 %d 条", days, d.DecisionCases.Total)
		}
		return "决策账"
	case "proprietary":
		pr := cosProprietaryGetState()
		if pr != nil && pr.tenant == cur && pr.err == "" && pr.decisions != nil {
			return fmt.Sprintf("专有智能账：近 %d 天决策 %d 条", pr.decisions.WindowDays, pr.decisions.Total)
		}
		return "专有智能账"
	default:
		k := coskpiGet()
		if k == nil || k.tenant != cur || k.dataErr != "" || k.data == nil {
			return "运营 KPI"
		}
		d := k.data
		parts := make([]string, 0, 3)
		if stt := strings.TrimSpace(d.Overall.State); stt != "" {
			parts = append(parts, "总体"+coskpiStateLabel(stt))
		}
		if hl := strings.TrimSpace(d.Overall.Headline); hl != "" {
			parts = append(parts, hl)
		}
		parts = append(parts, fmt.Sprintf("可算指标 %d/%d", d.Summary.Measured, d.Summary.MetricTotal))
		if hits, _, _ := cosWBARuleHits(d.RuleHits); hits > 0 {
			parts = append(parts, fmt.Sprintf("规则命中 %d 单", hits))
		}
		return "运营 KPI：" + strings.Join(parts, " · ")
	}
}

// cosWBASuggestions 建议≤3：只从当前 tab 的真实 state 直接得出，没有就不凑。
func cosWBASuggestions(s *cosPanel, st *cosIAState, cur string) []cosWBCSug {
	id := "kpi"
	if st != nil && st.analysisTab != "" {
		id = st.analysisTab
	}
	out := make([]cosWBCSug, 0, 3)
	switch id {
	case "delay":
		ds := cosDelayGet()
		if ds == nil || ds.tenant != cur || ds.err != "" || ds.loading || ds.data == nil {
			return nil
		}
		if mc := ds.data.Summary.MainCause; mc != nil {
			out = append(out, cosWBCSug{Text: fmt.Sprintf("主因：%s %d 单（占延迟订单 %s）", mc.Label, mc.Count, cosDelayPct(mc.Share)), Danger: true})
		}
		if inv := ds.data.Inventory; inv.Total > 0 {
			out = append(out, cosWBCSug{Text: fmt.Sprintf("缺货不可判定：阈值覆盖 %s，不参与归因占比", cosDelayPct(inv.ThresholdCoverage))})
		}
	case "role-goals":
		rg := cosRoleGoalsGet()
		if rg == nil || rg.tenant != cur || rg.err != "" || rg.loading || rg.data == nil {
			return nil
		}
		sm := rg.data.Summary
		if sm.Computed > 0 {
			out = append(out, cosWBCSug{Text: fmt.Sprintf("当日可算 %d 项", sm.Computed)})
		}
		if sm.Unavailable > 0 {
			out = append(out, cosWBCSug{Text: fmt.Sprintf("%d 项目标未接入（缺源数据，不补 0）", sm.Unavailable)})
		}
		if sm.TargetPending > 0 {
			out = append(out, cosWBCSug{Text: fmt.Sprintf("%d 项目标值待定（原表待定）", sm.TargetPending)})
		}
	case "kpi":
		k := coskpiGet()
		if k == nil || k.tenant != cur || k.dataErr != "" || k.data == nil {
			return nil
		}
		d := k.data
		if state := strings.TrimSpace(d.Overall.State); state == "needs_action" || state == "bottleneck" {
			out = append(out, cosWBCSug{Text: "总体状态：" + coskpiStateLabel(state), Danger: state == "bottleneck"})
		}
		if hits, topRule, topCount := cosWBARuleHits(d.RuleHits); hits > 0 && topRule != "" {
			out = append(out, cosWBCSug{Text: fmt.Sprintf("规则命中最多：%s（%d 单）", topRule, topCount), Danger: true})
		}
		if d.Summary.Unavailable > 0 {
			out = append(out, cosWBCSug{Text: fmt.Sprintf("%d 项指标缺数据（不补 0）", d.Summary.Unavailable)})
		}
	}
	if len(out) > 3 {
		out = out[:3]
	}
	return out
}

// cosWorkbenchAnalysisView 分析（Orca RailPage 格式：标题带 + 分段 tabs + 既有真实内容，不做自造横幅/卡片）。
func (a *App) cosWorkbenchAnalysisView(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s == nil || s.client == nil {
		return
	}
	st := cosIAGetState()
	cosIASyncTenant(st, s)
	cur, _ := s.client.tenantInfo()
	tabs := cosWBAAnalysisTabs()
	curTab := st.analysisTab
	if curTab == "" {
		curTab = "kpi"
	}
	ui.Column(c.Key("cos-wb-analysis")).Grow(1).MinHeight(0).FillWidth().Background(p.Background).Children(func() {
		// Orca 式收敛（2027-01-02）：7 个子页签在 720–900 右栏里放不下（会被裁切），
		// 收进带当前值的下拉；页签表与内容子组件不变。
		cosOrcaHeader(c, s, p, "wba", "分析", cosWBAMeta(s, st, cur), "", nil, nil, "", nil, func() {
			cosWBOrcaSelect(c, p, "页签："+cosWBATabLabel(curTab), func(m *ui.Menu) {
				for _, tb := range tabs {
					tb := tb
					if m.Item(tb.label).Radio(curTab == tb.id).Chosen() {
						st.analysisTab = tb.id
					}
				}
			})
			{
				if st.analysisTab == "kpi" {
					if mgBtn(c.Key(s.key("wba-goto-rules")), p, btnOpt{V: btnGhost, Sm: true, Label: "看全部任务 · 按规则"}).Shrink(0).Clicked() {
						a.cosEnterSection(s, cosSecBoard)
						cosIAGetState().tasksTab = "rules" // enter 后再设（enter 会重置 tasksTab）
					}
				}
				if !cosWBEmbeddedModule {
					if mgBtn(c.Key(s.key("wba-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
						a.cosRefreshMain(s)
					}
				}
			}
		})
		ui.Row(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c.Key(s.key("wba-content"))).Grow(1).MinWidth(0).FillHeight().MinHeight(0).Children(func() {
				// 既有真实内容子组件（含各自刷新/权限/只读口径，不改它们）。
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
			})
		})
	})
}
