package app

// COS 工作台（运营视角 IA 重组，2026-12-28；按大厂取经 P0-1 + AI 分诊条 ② 改造）：
// 审批+待办+提及我三源合并一张流，默认分区。依据：commitment-os
// docs/plans/2026-12-27-运营视角COS客户端设计.md + 2026-12-27-大厂客户端设计参考。
//
// 队列行紧凑（Zendesk/Intercom/Front 收件箱式）：
//   单行 = [来源徽标] 标题 …… SLA 计时；hover 才出动作行（Linear 式）；
//   顶部筛选 chips = ② AI 分诊条：「全部 / 超时 / 可直接批 / 需核对 / 要你判断 / 未诊断」。
// 紧急度排序（设计文档 §2 钉死）：审批 > L2 待办 > 三桶（待回复/接力/复核）> 提及。
// 动作全部复用既有写口（cosDecide / cosInboxActionButtons→cosInboxDoAction）+
// AI 诊断（cos_diag.go：cosDiagLine/cosDiagBtn，采纳两步确认写动作永远人点）。

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecWorkbench = "workbench"

// cosWbApprovalVisible 工作台「要你办」只收当前账号真能批的审批：
// viewer / 平台管理员（不在租户分工表）/ 非分工岗位的其他人待批不进工作台
// （仍可在「审批」分区全量查看，那里标「不在你的审批分工 · 仅查看」）。
// 设置还没拉到（cfg nil）时 cosCanDecideApproval 放行，交后端判定。
func cosWbApprovalVisible(s *cosPanel, ap *cosApproval, now time.Time) bool {
	if s == nil || ap == nil {
		return false
	}
	if cosApprExpired(*ap, now) {
		return false
	}
	if s.client == nil {
		return true
	}
	return s.client.cosCanDecideApproval(*ap)
}

// cosWbCounts 分诊条计数（② AI 分诊条）：全部/超时/可直接批/需核对/要你判断/未诊断。
func cosWbCounts(s *cosPanel, mentions int, now time.Time) map[string]int {
	d := cosDiagGet()
	visible := make([]*cosApproval, 0, len(s.approvals))
	for i := range s.approvals {
		if cosWbApprovalVisible(s, &s.approvals[i], now) {
			visible = append(visible, &s.approvals[i])
		}
	}
	out := map[string]int{"": len(visible) + len(s.inboxItems()) + mentions}
	for _, ap := range visible {
		if cosApprOverdue(*ap, now) {
			out["overdue"]++
		}
		if b := cosDiagBucket(d.status["ap-"+ap.ID], d.verdict["ap-"+ap.ID]); b != "" {
			out[b]++
		} else {
			out["none"]++
		}
	}
	for _, it := range s.inboxItems() {
		if it.AgeMinutes >= 24*60 {
			out["overdue"]++
		}
		if b := cosDiagBucket(d.status["todo-"+it.RefID], d.verdict["todo-"+it.RefID]); b != "" {
			out[b]++
		} else {
			out["none"]++
		}
	}
	return out
}

// cosWbVisibleApprovalCount 工作台队列里当前账号可批的待批数（不含过期）。
func cosWbVisibleApprovalCount(s *cosPanel, now time.Time) int {
	n := 0
	for i := range s.approvals {
		if cosWbApprovalVisible(s, &s.approvals[i], now) {
			n++
		}
	}
	return n
}

// cosWbHiddenApprovalCount 没进工作台队列的待批（未过期但不在当前账号分工里）。
func cosWbHiddenApprovalCount(s *cosPanel, now time.Time) int {
	n := 0
	for i := range s.approvals {
		ap := &s.approvals[i]
		if cosApprExpired(*ap, now) || cosWbApprovalVisible(s, ap, now) {
			continue
		}
		n++
	}
	return n
}

// inboxItems s.inbox 的条目（nil 安全）。
func (s *cosPanel) inboxItems() []cosInboxItem {
	if s.inbox == nil {
		return nil
	}
	return s.inbox.Items
}

// cosApprOverdue 审批超时（>24h 未处理）或已过期；时间解析不了不判超时（不编）。
func cosApprOverdue(ap cosApproval, now time.Time) bool {
	if cosApprExpired(ap, now) {
		return true
	}
	if t, err := time.Parse(time.RFC3339, strings.TrimSpace(ap.RequestedAt)); err == nil {
		return now.Sub(t) >= 24*time.Hour
	}
	return false
}

// cosApprAgeMinutes 审批已经等了多少分钟（解析不了 → 0，不编）。
func cosApprAgeMinutes(ap cosApproval, now time.Time) int {
	if t, err := time.Parse(time.RFC3339, strings.TrimSpace(ap.RequestedAt)); err == nil {
		if m := int(now.Sub(t).Minutes()); m > 0 {
			return m
		}
	}
	return 0
}

// cosWbMatch 当前筛选 chip 是否放行这张卡（按诊断结论桶 / 超时）。
// 纯函数，测试靶。
func cosWbMatch(filter, diagKey string, overdue bool) bool {
	if filter == "" {
		return true
	}
	if filter == "overdue" {
		return overdue
	}
	d := cosDiagGet()
	b := cosDiagBucket(d.status[diagKey], d.verdict[diagKey])
	if filter == "none" {
		return b == ""
	}
	return b == filter
}

// cosWbChips 筛选 chips（AI 分诊条）：全部 | 超时 | 可直接批 | 需核对 | 要你判断 | 未诊断。
func (a *App) cosWbChips(c *ui.Context, s *cosPanel, p *theme.Palette, counts map[string]int) {
	st := cosapprUI()
	chips := []struct {
		key, label string
	}{
		{"", fmt.Sprintf("全部 %d", counts[""])},
		{"overdue", fmt.Sprintf("超时 %d", counts["overdue"])},
		{"auto", fmt.Sprintf("可直接批 %d", counts["auto"])},
		{"check", fmt.Sprintf("需核对 %d", counts["check"])},
		{"judge", fmt.Sprintf("要你判断 %d", counts["judge"])},
		{"none", fmt.Sprintf("未诊断 %d", counts["none"])},
	}
	row := ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Padding(8, 12, 4, 12)
	row.Children(func() {
		for _, ch := range chips {
			ch := ch
			b := ui.ButtonBase(c.Key("wb-chip-"+ch.key)).Shrink(0).Radius(999).
				Padding(3.25, 9.75).AlignItems(ui.Center).Label(ch.label)
			active := st.wbFilter == ch.key
			switch {
			case active:
				b.Background(p.Primary.Alpha(0.12))
			case b.Hovered():
				b.Background(p.Muted.Alpha(0.6))
			}
			b.Children(func() {
				ink := p.MutedForeground
				if active {
					ink = p.Primary
				}
				ui.Text(c, ch.label).FontSize(textXs).TextColor(ink).MaxLines(1)
			})
			if b.Clicked() && st.wbFilter != ch.key {
				st.wbFilter = ch.key
			}
		}
	})
}

// cosWorkbenchContent 工作台：筛选 chips + 三源合一流（紧凑队列行）。
func (a *App) cosWorkbenchContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	mt, _ := s.client.tenantInfo()
	mst := cosmentionsGetState()
	var mentions []cosMention
	if mst.data != nil && mst.tenant == mt {
		mentions = mst.data.Items
	}
	now := time.Now()
	counts := cosWbCounts(s, len(mentions), now)
	focusRefs := cosWbFocusRefs(s, mentions)

	// 同类聚合预计算（学创始人截图：要办 50 件被 37 条同题卡埋了）：分档 + 组数 + 折叠条数。
	tierL2, tierNotify, tierLow := cosWbTiers(s.inboxItems())
	groupsOf := func(items []cosInboxItem) []cosWbGroup { return cosWbGroupItems(items) }
	nFolded, nGroups := 0, 0
	for _, gs := range [][]cosWbGroup{groupsOf(tierL2), groupsOf(tierNotify), groupsOf(tierLow)} {
		for _, g := range gs {
			if len(g.items) >= 2 {
				nFolded += len(g.items)
				nGroups++
			}
		}
	}
	direct := counts[""] - nFolded
	if direct < 0 {
		direct = counts[""]
	}

	// 头部一句人话（有要办给计数+折叠数，没有给引导；不露快捷键等操作细节）。
	head := "这里办找你做的事：审批、待办和 @ 你的消息"
	if counts[""] > 0 {
		switch {
		case nGroups > 0 && direct == 0:
			head = fmt.Sprintf("当前没有直接要你办的事 · 另有 %d 条低优/同题已折叠为 %d 组 —— 点组展开查看", nFolded, nGroups)
		case nGroups > 0:
			head = fmt.Sprintf("要你办 %d 件 · 另有 %d 条已折叠为 %d 组 —— AI 分诊后按结论筛", direct, nFolded, nGroups)
		default:
			head = fmt.Sprintf("要你办 %d 件 —— AI 分诊后按结论筛：可直接批的采纳，其余你来拍板", direct)
		}
	}
	// 工作台键盘（大厂取经 P2·Linear）：J/K 上下条、Enter 进详情、Esc 收起。
	// 只在文本框没焦点时生效（底部对话框/筛选框里打字不抢）。
	if !cosapprUI().wbFocus && counts[""] > 0 && !c.TextFocused() {
		refs := cosWbFocusRefs(s, mentions)
		sel := cosapprUI().wbSel
		idx := -1
		for i, r := range refs {
			if r == sel {
				idx = i
				break
			}
		}
		if c.Shortcut(0, ui.KeyJ) {
			if idx < 0 {
				idx = 0
			} else if idx+1 < len(refs) {
				idx++
			}
			cosapprUI().wbSel = refs[idx]
		}
		if c.Shortcut(0, ui.KeyK) {
			if idx <= 0 {
				idx = 0
			} else {
				idx--
			}
			cosapprUI().wbSel = refs[idx]
		}
		if c.Shortcut(0, ui.KeyEnter) && sel != "" {
			switch {
			case strings.HasPrefix(sel, "ap-"):
				cosapprUI().selected = strings.TrimPrefix(sel, "ap-")
				a.cosEnterSection(s, cosSecApprovals)
			case strings.HasPrefix(sel, "todo-"):
				a.cosEnterSection(s, cosSecTodo)
			case strings.HasPrefix(sel, "mention-"):
				a.cosEnterSection(s, cosSecMentions)
			}
		}
		if c.Shortcut(0, ui.KeyEscape) {
			if cosAskGet().open {
				a.cosAskClose() // 先收对话抽屉
			} else if sel != "" {
				cosapprUI().wbSel = "" // 再清选中
			}
		}
	}
	if strings.TrimSpace(s.err) != "" && counts[""] > 0 {
		// 审批动作失败/平台管理员只读：常驻错误行（中文主文案 + 原始错误默认收起折叠）。
		ui.Column(c).FillWidth().Shrink(0).Padding(8, 12, 0, 12).Children(func() {
			cosHumanErrorBlock(c, p, "wb-err", "审批："+s.err)
		})
	}
	ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 0, 12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, head).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
		if len(focusRefs) > 0 && !cosapprUI().wbFocus {
			// 逐条处理（取经 P1·Superhuman）：一屏一条大卡+大按钮，处理完自动下一张。
			// 只收可办项（审批/待办/通知/提及）；学习低优不参与（不把「要你办 0 件」的人拖进 50 张学习卡）。
			fb := ui.ButtonBase(c.Key("wb-focus-start")).Shrink(0).Radius(999).
				Padding(3.25, 9.75).AlignItems(ui.Center).Label("逐条处理")
			fb.Children(func() { ui.Text(c, "逐条处理").FontSize(textXs).TextColor(p.MutedForeground) })
			if fb.Clicked() {
				st := cosapprUI()
				st.wbFocus, st.wbFocusKey = true, ""
			}
		}
		// 业务规则只读入口（2026-12-29）：工作台头部直达规则清单/详情；写操作仍在旧控制台。
		if curT, _ := s.client.tenantInfo(); !cosAvailHiddenFor(curT, cosSecRules) {
			rb := ui.ButtonBase(c.Key("wb-rules-entry")).Shrink(0).Radius(999).Padding(3.25, 9.75).
				AlignItems(ui.Center).Label("业务规则")
			rb.Children(func() { ui.Text(c, "业务规则").FontSize(textXs).TextColor(p.MutedForeground) })
			if rb.Clicked() {
				a.cosEnterRules(s, "")
			}
		}
		// 卸货确认（照片→审批）入口：工作台头部小按钮（创始人「这个最好能操作，要不来回跳转」）。
		a.cosUnloadEntryBtn(c, s, p, "unload-entry-wb")
		// 「深挖今天」降级为头部次级小按钮（2026-12-29 创始人多轮截图：入口不进主流程，
		// 与逐条处理/业务规则同级小钮；进行中/结论行仍由 cosDigestCard 原位显示）。
		a.cosDigestEntryBtn(c, s, p)
		// 被裁掉盛包专属分区（今日运营/订单/KPI/报警）的租户：工作台头一行提示 + inline
		// 小钮「换到盛包」（cosSwitchToShengbaoBtn 全客户端仅此一处保留）。
		// 例外：旧空演示租户「无人车运营」没有平台数据 —— 指向真实「无人车运营台账」，
		// 别把无人车用户往盛包引（2026-12-28 创始人截图「无人车数据出不来」）。
		if curT, curName := s.client.tenantInfo(); cosAvailHasShengbaoHidden(curT) {
			if cosIsEmptyUnmannedDemo(curT, curName) {
				ui.Text(c, "当前租户是旧演示租户（无平台数据）；无人车数据在「无人车运营台账」").
					FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 0, 4)
				a.cosSwitchToUnmannedLedgerBtn(c, s, p)
			} else {
				ui.Text(c, "盛包专属数据已隐藏").FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 0, 4)
				a.cosSwitchToShengbaoBtn(c, s, p)
			}
		}
	})

	// 分工提示：其他人的待批不进工作台队列（避免把别人该批的算成「要你办」）。
	if hiddenAppr := cosWbHiddenApprovalCount(s, now); hiddenAppr > 0 {
		ui.Row(c).FillWidth().Shrink(0).Padding(2, 12, 0, 12).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, fmt.Sprintf("另 %d 张待批不在你的审批分工里（按分工由其他账号处理）", hiddenAppr)).
				FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			b := ui.ButtonBase(c.Key(s.key("wb-hidden-appr"))).Shrink(0).Label("去审批分区看")
			b.Children(func() { ui.Text(c, "去审批分区看").FontSize(textXs).TextColor(p.Primary) })
			if b.Clicked() {
				a.cosEnterSection(s, cosSecApprovals)
			}
		})
	}

	// 卸货确认面板（两段：照片发起 + 客户群最近来料）——open 才画。
	a.cosUnloadPanel(c, s, p)
	// ③「深挖今天」协作房间（Alma Agent 融合）：入口已降级为头部次级小钮，这里只画
	// 进行中/今日结论/错误行。
	a.cosDigestCard(c, s, p)

	if counts[""] == 0 {
		if s.err != "" || s.inboxErr != "" {
			if s.err != "" {
				cosErrLine(c, p, "审批："+s.err)
			}
			if s.inboxErr != "" {
				cosErrLine(c, p, "待办："+s.inboxErr)
			}
			return
		}
		empty := "都办完了 ✓ —— 新审批、待办和 @ 你的消息会出现在这里；底部对话框随时问助手"
		if hidden := cosWbHiddenApprovalCount(s, now); hidden > 0 {
			empty = fmt.Sprintf("当前没有分给你的审批 ✓ —— 另有 %d 张待批由其他分工账号处理（可到「审批」分区查看）；新待办和 @ 你的消息会出现在这里", hidden)
		}
		ui.Column(c).Padding(12).Children(func() {
			cosEmptyLine(c, p, empty)
			a.cosWbAlertsSection(c, s, p)
		})
		return
	}

	if cosapprUI().wbFocus {
		a.cosWbFocusView(c, s, p, now)
		return
	}

	a.cosWbChips(c, s, p, counts)
	// ③ 一键批准：诊断=可直接批 且 建议方向=批准类 的审批（人点 + 确认）。
	a.cosWbBulkApproveBar(c, s, p)

	st := cosapprUI()
	shown := 0
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).Padding(8, 12, 12, 12).Children(func() {
			// 1) 审批（最急）
			for i := range s.approvals {
				ap := &s.approvals[i]
				if !cosWbApprovalVisible(s, ap, now) {
					continue
				}
				if !cosWbMatch(st.wbFilter, "ap-"+ap.ID, cosApprOverdue(*ap, now)) {
					continue
				}
				shown++
				a.cosWbApprovalRow(c, s, p, ap, now)
			}
			// 分档渲染（同类聚合）：审批 → L2 → 三桶 → 提及 → 学习/低优（最低）。
			// 同档内同题（cosWbGroupKey）≥2 条 → 一行组卡（默认折叠，点展开逐条原样卡）。
			renderTier := func(items []cosInboxItem, badge string, col ui.Color) {
				filtered := make([]cosInboxItem, 0, len(items))
				for _, it := range items {
					if cosWbMatch(st.wbFilter, "todo-"+it.RefID, it.AgeMinutes >= 24*60) {
						filtered = append(filtered, it)
					}
				}
				for _, g := range cosWbGroupItems(filtered) {
					shown++
					a.cosWbGroupCard(c, s, p, g, badge, col)
				}
			}
			// 2) L2 待办，3) 三桶
			renderTier(tierL2, "待办", cvIndAmber(p))
			renderTier(tierNotify, "通知", cvIndAmber(p))
			// 4) 提及我（不参与分诊桶——无诊断）
			if st.wbFilter == "" || st.wbFilter == "overdue" {
				for _, m := range mentions {
					if st.wbFilter == "overdue" {
						if t, err := time.Parse(time.RFC3339, strings.TrimSpace(m.CreatedAt)); err != nil || time.Since(t) < 24*time.Hour {
							continue
						}
					}
					shown++
					a.cosWbMentionRow(c, s, p, m)
				}
			}
			// 5) 学习/低优（孤儿行程规则属学习类=最低，同类聚合）
			renderTier(tierLow, "学习", p.MutedForeground)
			if shown == 0 {
				cosEmptyLine(c, p, "这档筛选下没有卡 —— 点「全部」看所有要办")
			}
			// 异常摘要（只读指引）：放底部，不计入要你办/chips（只盛包有数据源）。
			a.cosWbAlertsSection(c, s, p)
		})
	})
}

// cosWbRowBase 队列行外壳（紧凑 padding 8）。
func cosWbRowBase(c *ui.Context, key string, p *theme.Palette) ui.Element {
	return ui.Column(c.Key(key)).FillWidth().Padding(10, 12).Margin(0, 0, 6, 0).
		Radius(radiusMd).Border(1, p.Border.Alpha(0.85)).Background(p.Card)
}

// cosWbApprovalRow 审批队列行：单行=[审批] 标题 + 风险徽标 + 计时；hover 出动作；
// 已诊断 → 诊断行常显。
func (a *App) cosWbApprovalRow(c *ui.Context, s *cosPanel, p *theme.Palette, ap *cosApproval, now time.Time) {
	if cosIsPurgeApproval(*ap) {
		a.cosMembersEnsure(s)
	}
	expired := cosApprExpired(*ap, now)
	age := cosApprAgeMinutes(*ap, now)
	row := cosWbRowBase(c, "wb-ap-"+ap.ID, p)
	if cosapprUI().wbSel == "ap-"+ap.ID {
		row.Background(p.Primary.Alpha(0.08)) // J/K 选中高亮
	}
	row.Children(func() {
		rawTitle := firstLine(ap.describe())
		title := cosHumanWorkbenchText(rawTitle)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
			g2Badge(c, "审批", cvIndAmber(p), ui.Color{}, p.Border)
			if title == "" {
				title = "待批审批" // 不拿 raw action 顶（基准）
			}
			ui.Text(c, title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if r := ap.risk(); r != "" {
				g2Badge(c, riskLabel(r), cosRiskColor(p, r), ui.Color{}, p.Border)
			}
			if expired {
				g2Badge(c, "已过期", p.MutedForeground, ui.Color{}, p.Border)
			} else if age > 0 {
				ui.Text(c, cosAgeLabel(age)+"前").FontSize(textXs).
					TextColor(cosSLAInk(p, age)).Shrink(0).MaxLines(1)
			}
		})
		// 小字行：车牌 · action（紧凑）
		// 内容摘要（创始人「没内容」：对账补漏卡只有标题没内容）：facts 一行
		// （换车=车牌；对账补漏=条数/金额/业务日/首条候选；其它=summary 字符串值）；
		// 没有 facts 至少给 action。
		if facts := cosApprovalFacts(*ap); facts != "" {
			if cosApprPlateLine(*ap) != "" {
				facts += " · " + cosApprovalActionText(*ap)
			}
			ui.Text(c, facts).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
		} else if act := cosApprovalActionText(*ap); act != "" {
			ui.Text(c, act).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
		}
		if rawReason := strings.TrimSpace(ap.describe()); rawReason != "" && cosHumanWorkbenchText(rawReason) != rawReason {
			cosHumanTechFoldWithLabel(c, p, "wb-ap-raw-"+ap.ID, "查看技术详情", rawReason)
		}
		// hover 才出动作（Linear）：批准 / 驳回（两步确认+可填理由）/ 诊断 / 详情。
		if true { // 2026-12-27 创始人「这些功能在哪儿」：动作行常显（不再 hover 才出），hover 只做高亮
			// 动作行统一 Row Gap(6) 排（创始人 2026-12-28「驳回被诊断/详情压住」：
			// Button/PrimaryButton/ButtonBase 混排时各自 Margin 不一致、cosDiagBtn 无
			// Margin 直接贴上前一颗 → 视觉重叠；统一由 Gap 提供间距，钮不带 Margin）。
			ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
				if s.client != nil && !s.client.cosCanDecide() {
					ui.Text(c, "只读账号 · 仅查看").FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
				} else if s.client != nil && !s.client.cosCanDecideApproval(*ap) {
					ui.Text(c, "不在你的审批分工 · 仅查看").FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
				} else if expired {
					ui.Text(c, "已过期只读").FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
				} else {
					rejectKey := "wb-reject-" + ap.ID
					if cosapprUI().expanded[rejectKey] {
						ui.TextInput(c.Key(s.key("wb-ap-reason-"+ap.ID)), cosApprReason(s, *ap)).
							Grow(1).MinWidth(0).Placeholder("驳回理由（可留空）")
						ui.PrimaryButton(c, "确认驳回").Key(s.key("wb-ap-rgo-" + ap.ID)).Shrink(0).
							OnClick(func() {
								delete(cosapprUI().expanded, rejectKey)
								a.cosDecide(s, ap.ID, false)
							})
						cancel := ui.ButtonBase(c.Key(s.key("wb-ap-rcancel-"+ap.ID))).Shrink(0).Padding(0, 6)
						cancel.Children(func() { ui.Text(c, "取消").FontSize(textXs).TextColor(p.MutedForeground) })
						if cancel.Clicked() {
							delete(cosapprUI().expanded, rejectKey)
						}
					} else {
						ui.PrimaryButton(c, "批准").Key(s.key("wb-ap-ok-" + ap.ID)).Shrink(0).
							OnClick(func() { a.cosDecide(s, ap.ID, true) })
						ui.Button(c.Key(s.key(rejectKey)), "驳回").Shrink(0).
							OnClick(func() { cosapprUI().expanded[rejectKey] = true })
					}
				}
				a.cosDiagBtn(c, s, p, cosSecWorkbench, "ap-"+ap.ID, cosDiagPromptApproval(*ap))
				detail := ui.ButtonBase(c.Key(s.key("wb-ap-detail-"+ap.ID))).Shrink(0).Padding(0, 6)
				detail.Children(func() { ui.Text(c, "详情").FontSize(textXs).TextColor(p.MutedForeground) })
				if detail.Clicked() {
					cosapprUI().selected = ap.ID
					a.cosEnterSection(s, cosSecApprovals)
				}
				a.cosApprMoreMenu(c, s, p, *ap, cosSecWorkbench) // 低频操作收「…」
			})
		}
		// 诊断行（有状态常显）。
		diagKey := "ap-" + ap.ID
		prompt := cosDiagPromptApproval(*ap)
		var dAccept func()
		dLabel := ""
		if lbl, ok := cosApprDiagAccept(s, *ap, cosDiagGet().verdict[diagKey]); ok {
			dLabel = lbl
			if lbl == "驳回" {
				dAccept = func() { a.cosDecide(s, ap.ID, false) }
			} else {
				dAccept = func() { a.cosDecide(s, ap.ID, true) }
			}
		}
		a.cosDiagLine(c, s, p, cosSecWorkbench, diagKey, prompt, dLabel, dAccept)
	})
}

// cosWbTodoRow 待办/通知队列行：卡片化（2026-12-29 创始人截图）——标题可折两行、
// 摘要单列可折两行、分桶标签单列一行；动作行常显 + 诊断；已诊断 → 诊断行常显。
func (a *App) cosWbTodoRow(c *ui.Context, s *cosPanel, p *theme.Palette, it cosInboxItem, badge string, badgeCol ui.Color) {
	row := cosWbRowBase(c, "wb-todo-"+it.RefID, p)
	if cosapprUI().wbSel == "todo-"+it.RefID {
		row.Background(p.Primary.Alpha(0.08))
	}
	row.Children(func() {
		rawTitle := strings.TrimSpace(it.Title)
		title := cosHumanWorkbenchText(rawTitle)
		if title == "" {
			title = "待办事项"
		}
		rawSum := strings.TrimSpace(it.Summary)
		sum := cosHumanWorkbenchText(rawSum)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
			g2Badge(c, badge, badgeCol, ui.Color{}, p.Border)
			ui.Text(c, title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(2).Wrap()
			ui.Text(c, cosAgeLabel(it.AgeMinutes)+"前").FontSize(textXs).
				TextColor(cosSLAInk(p, it.AgeMinutes)).Shrink(0).MaxLines(1)
		})
		// 分桶标签单列一行（与徽标不同才画，不重复）；摘要单列可折两行（卡片化：
		// 不再把桶名+摘要挤在一行）。
		if bkt := cosTodoBucketLabel(it.Bucket); bkt != "" && bkt != badge {
			ui.Text(c, bkt).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1)
		}
		if sum != "" {
			ui.Text(c, sum).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(2, 0, 0, 0).MaxLines(2).Wrap()
		}
		if title != rawTitle || sum != rawSum {
			raw := rawTitle
			if rawSum != "" {
				raw += "\n" + rawSum
			}
			cosHumanTechFoldWithLabel(c, p, "wb-todo-raw-"+it.RefID, "查看技术详情", raw)
		}
		if true { // 动作行常显（同上）；统一 Gap(6) 排（同审批行动作行）
			ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
				a.cosInboxActionButtons(c, s, p, it)
				a.cosDiagBtn(c, s, p, cosSecWorkbench, "todo-"+it.RefID, cosDiagPromptTodo(it))
			})
		}
		// 主动巡检（bucket=proactive）：看详情 ▾ → 就地展开计数/草稿列表/告警明细。
		if it.Bucket == "proactive" {
			a.cosProactiveSection(c, s, p, it)
		}
		diagKey := "todo-" + it.RefID
		prompt := cosDiagPromptTodo(it)
		var accept func()
		acceptLabel := ""
		if act, ok := cosTodoDiagAccept(it, cosDiagGet().verdict[diagKey]); ok {
			act := act
			accept = func() { a.cosInboxDoAction(s, act) }
			acceptLabel = act.Label
		}
		a.cosDiagLine(c, s, p, cosSecWorkbench, diagKey, prompt, acceptLabel, accept)
	})
}

// cosWbMentionRow 提及队列行：单行=[提及] 发送人 @频道 + 计时；hover 出展开/控制台。
func (a *App) cosWbMentionRow(c *ui.Context, s *cosPanel, p *theme.Palette, m cosMention) {
	// 带 digest 的提及（财务日报）：工作台只画紧凑短卡，完整底稿进右侧抽屉；
	// 外层队列行 + J/K 选中高亮（mention-<id>）保持原样。
	if m.Digest != nil {
		a.cosWbMentionDigestRow(c, s, p, m)
		return
	}
	key := "wb-mention-" + m.ID
	row := cosWbRowBase(c, key, p)
	if cosapprUI().wbSel == "mention-"+m.ID {
		row.Background(p.Primary.Alpha(0.08))
	}
	row.Children(func() {
		age := 0
		if t, err := time.Parse(time.RFC3339, strings.TrimSpace(m.CreatedAt)); err == nil {
			if mins := int(time.Since(t).Minutes()); mins > 0 {
				age = mins
			}
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
			g2Badge(c, "提及", p.MutedForeground, ui.Color{}, p.Border)
			ui.Text(c, orDash(m.Sender)+" 在 "+orDash(m.Channel)+" @了你").FontSize(textSm).FontWeight(600).
				TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if age > 0 {
				ui.Text(c, cosAgeLabel(age)+"前").FontSize(textXs).TextColor(cosSLAInk(p, age)).Shrink(0).MaxLines(1)
			}
		})
		txt := m.Text
		if len([]rune(txt)) > 120 {
			txt = cosDiagClip(txt, 120)
		}
		ui.Text(c, txt).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).
			Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
		if true { // 动作行常显（同上）；Gap(6) 排
			ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
				openKey := "wb-mention-open-" + m.ID
				lbl := "展开全文"
				if cosapprUI().expanded[openKey] {
					lbl = "收起"
				}
				tb := ui.ButtonBase(c.Key(s.key(openKey))).Shrink(0).Label(lbl)
				tb.Children(func() { ui.Text(c, lbl).FontSize(textXs).TextColor(p.MutedForeground) })
				if tb.Clicked() {
					ast := cosapprUI()
					if ast.expanded[openKey] {
						delete(ast.expanded, openKey)
					} else {
						ast.expanded[openKey] = true
					}
				}
			})
		}
		if cosapprUI().expanded["wb-mention-open-"+m.ID] {
			ui.Text(c, m.Text).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).
				Margin(2, 0, 0, 0).Wrap()
		}
	})
}

// cosWbMentionDigestRow 财务日报提示提及的队列行：外框/选中沿用 cosWbRowBase，
// 内容只画紧凑短卡（不铺整篇报告）；无 digest 的旧提及仍走 cosWbMentionRow 原文折叠。
func (a *App) cosWbMentionDigestRow(c *ui.Context, s *cosPanel, p *theme.Palette, m cosMention) {
	key := "wb-mention-" + m.ID
	row := cosWbRowBase(c, key, p)
	if cosapprUI().wbSel == "mention-"+m.ID {
		row.Background(p.Primary.Alpha(0.08))
	}
	row.Children(func() {
		a.cosFinanceDigestCardBody(c, s, p, cosFinanceDigestPanelKey(s, "finance-digest-wb-"+m.ID), m.Digest)
	})
}

// cosWbConfirming 该卡片是否处于确认/展开态（hover 动作行需保持可见）。
func cosWbConfirming(prefix string) bool {
	for k := range cosapprUI().expanded {
		if strings.HasPrefix(k, prefix) {
			return true
		}
	}
	return false
}

// firstLine 取一句话（多行摘要只上第一行）。
func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\n"); i >= 0 {
		return s[:i]
	}
	return s
}

// ---- 工作台「逐条处理」模式（取经 P1·Superhuman）----
// 一屏一条大卡+大按钮；处理完（动作后该卡从数据消失）自动下一张；也可点「下一张」跳。

// cosWbFocusRefs 逐条处理的顺序（与队列同：审批 > L2 > 三桶 > 提及）。
func cosWbFocusRefs(s *cosPanel, mentions []cosMention) []string {
	var refs []string
	for i := range s.approvals {
		refs = append(refs, "ap-"+s.approvals[i].ID)
	}
	for _, it := range s.inboxItems() {
		if it.Bucket == "learning" || cosTodoNotifyBuckets[it.Bucket] != "" {
			continue
		}
		if it.Bucket == "stuck" || it.Priority >= 3 {
			refs = append(refs, "todo-"+it.RefID)
		}
	}
	for _, it := range s.inboxItems() {
		if it.Bucket == "learning" {
			continue // 学习/低优不参与逐条处理（去学习中心/诊断）
		}
		if _, ok := cosTodoNotifyBuckets[it.Bucket]; ok {
			refs = append(refs, "todo-"+it.RefID)
		}
	}
	for _, m := range mentions {
		refs = append(refs, "mention-"+m.ID)
	}
	return refs
}

// cosWbFocusView 逐条处理视图：一屏一条（大卡）。
func (a *App) cosWbFocusView(c *ui.Context, s *cosPanel, p *theme.Palette, now time.Time) {
	mt, _ := s.client.tenantInfo()
	mst := cosmentionsGetState()
	var mentions []cosMention
	if mst.data != nil && mst.tenant == mt {
		mentions = mst.data.Items
	}
	refs := cosWbFocusRefs(s, mentions)
	st := cosapprUI()
	if len(refs) == 0 {
		st.wbFocus = false
		return
	}
	idx := 0
	for i, r := range refs {
		if r == st.wbFocusKey {
			idx = i
			break
		}
	}
	cur := refs[idx]
	st.wbFocusKey = cur

	ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, fmt.Sprintf("逐条处理 · 第 %d / %d 张", idx+1, len(refs))).
			FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
		next := ui.ButtonBase(c.Key("wb-focus-next")).Shrink(0).Margin(0, 6, 0, 0).Label("下一张")
		next.Children(func() { ui.Text(c, "下一张").FontSize(textXs).TextColor(p.MutedForeground) })
		if next.Clicked() {
			st.wbFocusKey = refs[(idx+1)%len(refs)]
		}
		exit := ui.ButtonBase(c.Key("wb-focus-exit")).Shrink(0).Margin(6, 0, 0, 0).Label("退出")
		exit.Children(func() { ui.Text(c, "退出").FontSize(textXs).TextColor(p.MutedForeground) })
		if exit.Clicked() {
			st.wbFocus = false
		}
	})

	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).Padding(16, 28, 16, 28).Children(func() {
			switch {
			case strings.HasPrefix(cur, "ap-"):
				id := strings.TrimPrefix(cur, "ap-")
				for i := range s.approvals {
					if s.approvals[i].ID == id {
						a.cosWbFocusApproval(c, s, p, &s.approvals[i], now)
						return
					}
				}
			case strings.HasPrefix(cur, "todo-"):
				ref := strings.TrimPrefix(cur, "todo-")
				for _, it := range s.inboxItems() {
					if it.RefID == ref {
						a.cosWbFocusTodo(c, s, p, it)
						return
					}
				}
			case strings.HasPrefix(cur, "mention-"):
				id := strings.TrimPrefix(cur, "mention-")
				for _, m := range mentions {
					if m.ID == id {
						a.cosWbFocusMention(c, s, p, m)
						return
					}
				}
			}
			cosEmptyLine(c, p, "这张已不在了 —— 点「下一张」继续")
		})
	})
}

// cosWbFocusApproval 逐条处理的审批大卡：大标题 + 摘要 + 大按钮 + 诊断。
func (a *App) cosWbFocusApproval(c *ui.Context, s *cosPanel, p *theme.Palette, ap *cosApproval, now time.Time) {
	if cosIsPurgeApproval(*ap) {
		a.cosMembersEnsure(s)
	}
	expired := cosApprExpired(*ap, now)
	ui.Column(c).FillWidth().Padding(16).Radius(radiusMd).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			g2Badge(c, "审批", cvIndAmber(p), ui.Color{}, p.Border)
			if r := ap.risk(); r != "" {
				g2Badge(c, "风险 "+riskLabel(r), cosRiskColor(p, r), ui.Color{}, p.Border)
			}
			if expired {
				g2Badge(c, "已过期", p.MutedForeground, ui.Color{}, p.Border)
			}
		})
		rawDesc := strings.TrimSpace(ap.describe())
		title := cosHumanWorkbenchText(firstLine(rawDesc))
		if title == "" {
			title = "待批审批"
		}
		ui.Text(c, title).FontSize(cosTitle).FontWeight(600).TextColor(p.Foreground).Margin(6, 0, 0, 0).Wrap()
		if d := cosHumanWorkbenchText(rawDesc); d != "" && d != title {
			ui.Text(c, d).FontSize(textSm).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		}
		if rawDesc != "" && cosHumanWorkbenchText(rawDesc) != rawDesc {
			cosHumanTechFoldWithLabel(c, p, "wb-fc-ap-raw-"+ap.ID, "查看技术详情", rawDesc)
		}
		why := cosApprovalActionText(*ap)
		if f := cosApprovalFacts(*ap); f != "" {
			why = f + " · " + why
		}
		if cents := ap.amountCents(); cents > 0 {
			why += fmt.Sprintf(" · 金额 ¥%.2f", float64(cents)/100)
		}
		if ts := strings.TrimSpace(ap.ExpiresAt); ts != "" {
			why += " · 过期 " + cosApprTime(ts)
		}
		ui.Text(c, why).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		ui.Row(c).FillWidth().Margin(10, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			if s.client != nil && !s.client.cosCanDecide() {
				ui.Text(c, "只读账号 · 仅查看").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			} else if s.client != nil && !s.client.cosCanDecideApproval(*ap) {
				ui.Text(c, "不在你的审批分工 · 仅查看").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			} else if !expired {
				ui.PrimaryButton(c, "批准").Key(s.key("wb-fc-ap-ok-" + ap.ID)).Shrink(0).
					OnClick(func() { a.cosDecide(s, ap.ID, true) })
				ui.Button(c.Key(s.key("wb-fc-ap-no-"+ap.ID)), "驳回").Shrink(0).
					OnClick(func() { a.cosDecide(s, ap.ID, false) })
			}
			a.cosDiagBtn(c, s, p, cosSecWorkbench, "ap-"+ap.ID, cosDiagPromptApproval(*ap))
		})
		diagKey := "ap-" + ap.ID
		prompt := cosDiagPromptApproval(*ap)
		var dAccept func()
		dLabel := ""
		if lbl, ok := cosApprDiagAccept(s, *ap, cosDiagGet().verdict[diagKey]); ok {
			dLabel = lbl
			if lbl == "驳回" {
				dAccept = func() { a.cosDecide(s, ap.ID, false) }
			} else {
				dAccept = func() { a.cosDecide(s, ap.ID, true) }
			}
		}
		a.cosDiagLine(c, s, p, cosSecWorkbench, diagKey, prompt, dLabel, dAccept)
		if cosIsPurgeApproval(*ap) {
			ui.Column(c).FillWidth().Margin(8, 0, 0, 0).Padding(8).Radius(radiusMd).
				Background(p.Muted.Alpha(0.35)).Children(func() {
				a.cosApprPurgeDetail(c, s, p, *ap)
			})
		}
	})
}

// cosWbFocusTodo 逐条处理的待办/通知大卡：大标题 + 摘要 + 动作大按钮 + 诊断。
func (a *App) cosWbFocusTodo(c *ui.Context, s *cosPanel, p *theme.Palette, it cosInboxItem) {
	ui.Column(c).FillWidth().Padding(16).Radius(radiusMd).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			if it.Bucket == "stuck" || it.Priority >= 3 {
				g2Badge(c, "L2 处置", cvIndAmber(p), ui.Color{}, p.Border)
			}
			if notify := cosTodoNotifyBuckets[it.Bucket]; notify != "" {
				g2Badge(c, notify, cvIndAmber(p), ui.Color{}, p.Border)
			}
			ui.Text(c, cosTodoBucketLabel(it.Bucket)+" · "+cosAgeLabel(it.AgeMinutes)+"前").
				FontSize(textXs).TextColor(cosSLAInk(p, it.AgeMinutes)).Grow(1).MinWidth(0).MaxLines(1)
		})
		rawTitle := strings.TrimSpace(it.Title)
		rawSum := strings.TrimSpace(it.Summary)
		ui.Text(c, cosHumanWorkbenchText(rawTitle)).FontSize(cosTitle).FontWeight(600).TextColor(p.Foreground).Margin(6, 0, 0, 0).Wrap()
		if d := cosHumanWorkbenchText(rawSum); d != "" {
			ui.Text(c, d).FontSize(textSm).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		}
		if cosHumanWorkbenchText(rawTitle) != rawTitle || cosHumanWorkbenchText(rawSum) != rawSum {
			raw := rawTitle
			if rawSum != "" {
				raw += "\n" + rawSum
			}
			cosHumanTechFoldWithLabel(c, p, "wb-fc-todo-raw-"+it.RefID, "查看技术详情", raw)
		}
		ui.Row(c).FillWidth().Margin(10, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			a.cosInboxActionButtons(c, s, p, it)
			a.cosDiagBtn(c, s, p, cosSecWorkbench, "todo-"+it.RefID, cosDiagPromptTodo(it))
		})
		diagKey := "todo-" + it.RefID
		prompt := cosDiagPromptTodo(it)
		var accept func()
		acceptLabel := ""
		if act, ok := cosTodoDiagAccept(it, cosDiagGet().verdict[diagKey]); ok {
			act := act
			accept = func() { a.cosInboxDoAction(s, act) }
			acceptLabel = act.Label
		}
		a.cosDiagLine(c, s, p, cosSecWorkbench, diagKey, prompt, acceptLabel, accept)
	})
}

// cosWbFocusMention 逐条处理的提及大卡：全文 + 原生查看。
func (a *App) cosWbFocusMention(c *ui.Context, s *cosPanel, p *theme.Palette, m cosMention) {
	if m.Digest != nil {
		ui.Column(c).FillWidth().Padding(16).Radius(radiusMd).Border(1, p.Border).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				g2Badge(c, "提及", p.MutedForeground, ui.Color{}, p.Border)
				ui.Text(c, orDash(m.Sender)+" 在 "+orDash(m.Channel)+" @了你").FontSize(textSm).FontWeight(600).
					TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
				ui.Text(c, cosalertsTime(m.CreatedAt)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			})
			a.cosFinanceDigestCardBody(c, s, p, cosFinanceDigestPanelKey(s, "finance-digest-focus-"+m.ID), m.Digest)
		})
		return
	}
	ui.Column(c).FillWidth().Padding(16).Radius(radiusMd).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			g2Badge(c, "提及", p.MutedForeground, ui.Color{}, p.Border)
			ui.Text(c, orDash(m.Sender)+" 在 "+orDash(m.Channel)+" @了你").FontSize(textSm).FontWeight(600).
				TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
			ui.Text(c, cosalertsTime(m.CreatedAt)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
		})
		ui.Text(c, m.Text).FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground).Margin(6, 0, 0, 0).Wrap()
	})
}

// cosWbGroupCard 同类聚合组卡：≥2 条同题 → 一行「<组名> ×N」+ 最久等待计时 + 展开 ▾；
// 展开后逐条原样卡（cosWbTodoRow：保留诊断钮 + 服务端 actions）。单条 → 直接原样行。
func (a *App) cosWbGroupCard(c *ui.Context, s *cosPanel, p *theme.Palette, g cosWbGroup, badge string, col ui.Color) {
	if len(g.items) == 1 {
		a.cosWbTodoRow(c, s, p, g.items[0], badge, col)
		return
	}
	key := "wb-grp-" + g.key
	open := cosapprUI().expanded[key]
	row := cosWbRowBase(c, "wbgrp-"+g.key, p)
	row.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
			g2Badge(c, badge, col, ui.Color{}, p.Border)
			ui.Text(c, fmt.Sprintf("%s ×%d", g.label, len(g.items))).FontSize(textSm).FontWeight(600).
				TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			oldest := g.items[0].AgeMinutes // 组内按 age 降序，第一条最久
			ui.Text(c, cosAgeLabel(oldest)+"前").FontSize(textXs).TextColor(cosSLAInk(p, oldest)).Shrink(0).MaxLines(1)
			lbl := "展开 ▾"
			if open {
				lbl = "收起 ▴"
			}
			tb := ui.ButtonBase(c.Key(s.key(key))).Shrink(0).Label(lbl)
			tb.Children(func() { ui.Text(c, lbl).FontSize(textXs).TextColor(p.MutedForeground) })
			if tb.Clicked() {
				ast := cosapprUI()
				if ast.expanded[key] {
					delete(ast.expanded, key)
				} else {
					ast.expanded[key] = true
				}
			}
		})
		if !open {
			// 折叠态一行摘要（最久一条的摘要首句，帮判断要不要展开）。
			if sum := strings.TrimSpace(g.items[0].Summary); sum != "" {
				ui.Text(c, firstLine(cosHumanWorkbenchText(sum))).FontSize(textXs).TextColor(p.MutedForeground).
					Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
			}
		}
	})
	if open {
		for _, it := range g.items {
			a.cosWbTodoRow(c, s, p, it, badge, col)
		}
	}
}

// ---- ③ 工作台「可直接批 N 张 → 一键批准」（创始人 2026-12-28 一键操作 ③）----
//
// 只挑「诊断=可直接批（cosWbMatch auto）」且 verdict 是批准方向（含 批准/通过/同意/验收，
// 不含 驳回）的审批；人点 → 确认 → 逐张 client.decide(id, true, "一键批准（诊断=可直接批）")
// → 汇总 toast + 重拉。owner 才显示（ops/viewer 无审批权限）。

var (
	cosWbBulkConfirm   bool
	cosWbBulkApproving bool
)

// cosWbVerdictApprove 诊断 verdict 是否「批准方向」（不含 驳回）。纯函数，测试靶。
func cosWbVerdictApprove(v string) bool {
	if strings.Contains(v, "驳回") {
		return false
	}
	for _, w := range []string{"批准", "通过", "同意", "验收"} {
		if strings.Contains(v, w) {
			return true
		}
	}
	return false
}

// cosWbAutoApproveList 工作台里可一键批准的审批（诊断=可直接批 且 批准方向）。
func cosWbAutoApproveList(s *cosPanel) []cosApproval {
	d := cosDiagGet()
	var out []cosApproval
	for _, ap := range s.approvals {
		key := "ap-" + ap.ID
		if !cosWbMatch("auto", key, false) {
			continue
		}
		if !cosWbVerdictApprove(d.verdict[key]) {
			continue
		}
		out = append(out, ap)
	}
	return out
}

func (a *App) cosWbBulkApproveBar(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s.client == nil || !s.client.cosCanApprove() {
		return
	}
	list := cosWbAutoApproveList(s)
	if len(list) == 0 {
		return
	}
	if cosWbBulkApproving {
		ui.Text(c, "一键批准中…").FontSize(textXs).TextColor(p.MutedForeground).
			Padding(0, 12, 4, 12).MaxLines(1)
		return
	}
	if !cosWbBulkConfirm {
		ui.Row(c).FillWidth().Shrink(0).Padding(0, 12, 4, 12).AlignItems(ui.Center).Children(func() {
			lbl := "一键批准「可直接批」" + itoa(len(list)) + " 张"
			b := ui.ButtonBase(c.Key(s.key("wb-bulk-approve"))).Shrink(0).Label(lbl)
			b.Children(func() { ui.Text(c, lbl).FontSize(textXs).TextColor(p.Primary) })
			if b.Clicked() {
				cosWbBulkConfirm = true
			}
		})
		return
	}
	ui.Row(c).FillWidth().Shrink(0).Padding(0, 12, 4, 12).AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, "确认批准 "+itoa(len(list))+" 张？（诊断=可直接批且建议批准；理由「一键批准（诊断=可直接批）」）").
			FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(2).Wrap()
		okb := ui.PrimaryButton(c, "确认批准").Key(s.key("wb-bulk-approve-ok"))
		okb.Shrink(0)
		if okb.Clicked() {
			a.cosWbBulkApprove(s, list)
		}
		cb := ui.ButtonBase(c.Key(s.key("wb-bulk-approve-cancel"))).Shrink(0).Label("取消")
		cb.Children(func() { ui.Text(c, "取消").FontSize(textXs).TextColor(p.MutedForeground) })
		if cb.Clicked() {
			cosWbBulkConfirm = false
		}
	})
}

// cosWbBulkApprove 逐张批准（顺序；失败逐条报数；完成后重拉）。
func (a *App) cosWbBulkApprove(s *cosPanel, list []cosApproval) {
	if cosWbBulkApproving {
		return
	}
	cosWbBulkApproving, cosWbBulkConfirm = true, false
	client := s.client
	todo := append([]cosApproval(nil), list...)
	go func() {
		okN, failN := 0, 0
		firstErr := ""
		for _, ap := range todo {
			err := client.decide(ap.ID, true, "一键批准（诊断=可直接批）")
			if err != nil {
				failN++
				if firstErr == "" {
					firstErr = ap.ID + "：" + cosHumanErrorText(err.Error())
				}
				continue
			}
			okN++
		}
		a.cosMutateState(s, func() {
			cosWbBulkApproving = false
			if failN > 0 {
				s.note = "一键批准：成功 " + itoa(okN) + " / 失败 " + itoa(failN) + "（" + firstErr + "）"
			} else {
				s.note = "一键批准完成：" + itoa(okN) + " 张"
			}
			a.cosRefreshMain(s)
		})
	}()
}
