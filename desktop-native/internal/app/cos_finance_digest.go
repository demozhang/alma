package app

// 财务日报「应收底稿」短卡 + 完整底稿右侧抽屉（2026-12-30，订单任务闭环台原型 v1）。
//
// 后端契约：GET /v1/tenants/{t}/slack/mentions 的每条 item 可带可选顶层字段
// digest（cosFinanceDigest；缺省 = 旧消息，工作台照旧按提及长文折叠渲染）：
//
//	{version, kind, title, business_day, generated_at,
//	 metrics[{label,value,sub}],
//	 sections[{key,title,lines[]}],
//	 actions[{rule,title,owner,count,samples[{external_id,customer,business_date,status}],
//	          next_step,workflow_id,action_key}],
//	 fyi[{rule,title,owner,count,note,workflow_id}]}
//
// 口径（原型/派单）：工作台只放一张紧凑短卡——徽标「需要你处理 N 项」/「仅知会」、
// 最多 6 个 KPI chips、actions（条数+样例+下一步+[看 R2 任务]）、fyi 每条只读一行、
// [查看完整底稿] 打开右侧抽屉（分节折叠，默认展开「一分钟看板」与「R2 提醒」）。
// 红线：只读，不自动改账；[看 R2 任务] 复用 cosAskRuleJump + cosboardOpenRule
// （带规则过滤进现有流程看板，沿用既有角色过滤），不新造写口/入口。
// 数据来源：cosmentionsGetState 当前租户已加载的提及；strip 未加载时复用幂等
// cosmentionsEnsure（不造新请求循环）。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ---- 契约结构（字段可能缺省；nil/空切片安全，全部经 json 解码）----

type cosFinanceDigest struct {
	Version     int                       `json:"version"`
	Kind        string                    `json:"kind"`
	Title       string                    `json:"title"`
	BusinessDay string                    `json:"business_day"`
	GeneratedAt string                    `json:"generated_at"`
	Metrics     []cosFinanceDigestMetric  `json:"metrics"`
	Sections    []cosFinanceDigestSection `json:"sections"`
	Actions     []cosFinanceDigestAction  `json:"actions"`
	FYI         []cosFinanceDigestFYI     `json:"fyi"`
}

type cosFinanceDigestMetric struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Sub   string `json:"sub"`
}

type cosFinanceDigestSection struct {
	Key   string   `json:"key"`
	Title string   `json:"title"`
	Lines []string `json:"lines"`
}

type cosFinanceDigestSample struct {
	ExternalID   string `json:"external_id"`
	Customer     string `json:"customer"`
	BusinessDate string `json:"business_date"`
	Status       string `json:"status"`
}

type cosFinanceDigestAction struct {
	Rule       string                   `json:"rule"`
	Title      string                   `json:"title"`
	Owner      string                   `json:"owner"`
	Count      *int                     `json:"count"` // nil=字段缺省（徽标按 1 项计），0=明确为 0
	Samples    []cosFinanceDigestSample `json:"samples"`
	NextStep   string                   `json:"next_step"`
	WorkflowID string                   `json:"workflow_id"`
	ActionKey  string                   `json:"action_key"`
}

type cosFinanceDigestFYI struct {
	Rule       string `json:"rule"`
	Title      string `json:"title"`
	Owner      string `json:"owner"`
	Count      *int   `json:"count"`
	Note       string `json:"note"`
	WorkflowID string `json:"workflow_id"`
}

// ---- 抽屉 UI 状态（包级单例；不动 cosPanel 结构体）----

type cosFinanceDigestUIState struct {
	openKey     string          // 当前打开抽屉的卡片 key 前缀（""=关闭）
	sectionOpen map[string]bool // 分节展开态（sectionID → 开/合）
}

var cosFinanceDigestUISt *cosFinanceDigestUIState

func cosFinanceDigestUI() *cosFinanceDigestUIState {
	if cosFinanceDigestUISt == nil {
		cosFinanceDigestUISt = &cosFinanceDigestUIState{sectionOpen: map[string]bool{}}
	}
	return cosFinanceDigestUISt
}

// cosFinanceDigestOpen 打开某张卡的完整底稿抽屉（默认展开「一分钟看板」「R2 提醒」）。
func cosFinanceDigestOpen(keyPrefix string, d *cosFinanceDigest) {
	st := cosFinanceDigestUI()
	if st.openKey == keyPrefix && st.sectionOpen != nil {
		return
	}
	st.openKey = keyPrefix
	st.sectionOpen = cosFinanceDigestDefaultSections(d)
}

// cosFinanceDigestClose 关闭抽屉并清空本次分节状态（再次打开回到默认两节）。
func cosFinanceDigestClose() {
	st := cosFinanceDigestUI()
	st.openKey = ""
	st.sectionOpen = map[string]bool{}
}

// cosFinanceDigestToggle 切换某节展开/收起（只对当前打开的抽屉生效）。
func cosFinanceDigestToggle(keyPrefix, secID string) {
	st := cosFinanceDigestUI()
	if st.openKey != keyPrefix {
		return
	}
	if st.sectionOpen == nil {
		st.sectionOpen = map[string]bool{}
	}
	st.sectionOpen[secID] = !st.sectionOpen[secID]
}

// ---- 纯函数（测试靶）----

// cosFinanceDigestActionTotal 徽标计数：actions 的 count 之和；缺 count 的动作按 1 项计
// （全部缺省时即 len(actions)）；明确 count=0 的动作不计。
func cosFinanceDigestActionTotal(d *cosFinanceDigest) int {
	if d == nil {
		return 0
	}
	total := 0
	for _, act := range d.Actions {
		if act.Count == nil {
			total++ // 无 count：该动作本身算 1 项（无 count 用 len actions）
			continue
		}
		if *act.Count > 0 {
			total += *act.Count
		}
	}
	return total
}

// cosFinanceDigestBadgeLabel 短卡徽标文案：有需处理项 →「需要你处理 N 项」，否则「仅知会」。
func cosFinanceDigestBadgeLabel(d *cosFinanceDigest) string {
	if n := cosFinanceDigestActionTotal(d); n > 0 {
		return fmt.Sprintf("需要你处理 %d 项", n)
	}
	return "仅知会"
}

// cosFinanceDigestCountText count 指针 →「N 条」；nil（字段缺省）→ 空串不编数。
func cosFinanceDigestCountText(count *int) string {
	if count == nil {
		return ""
	}
	return fmt.Sprintf("%d 条", *count)
}

// cosFinanceDigestSampleLine 一条样例拼成一行（external_id · 客户 · 业务日 · 状态，空字段跳过）。
func cosFinanceDigestSampleLine(sp cosFinanceDigestSample) string {
	parts := make([]string, 0, 4)
	for _, v := range []string{sp.ExternalID, sp.Customer, sp.BusinessDate, sp.Status} {
		if s := strings.TrimSpace(v); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " · ")
}

// cosFinanceDigestFYILine fyi 只读一行：
// 「知会 · R4 发货后长期未签收 · 9 条 · 运营+司机 —— note」（缺字段自动省略，不编）。
func cosFinanceDigestFYILine(f cosFinanceDigestFYI) string {
	parts := []string{"知会"}
	head := make([]string, 0, 2)
	if r := strings.TrimSpace(f.Rule); r != "" {
		head = append(head, r)
	}
	if t := strings.TrimSpace(f.Title); t != "" {
		head = append(head, t)
	}
	if len(head) > 0 {
		parts = append(parts, strings.Join(head, " "))
	}
	if ct := cosFinanceDigestCountText(f.Count); ct != "" {
		parts = append(parts, ct)
	}
	if o := strings.TrimSpace(f.Owner); o != "" {
		parts = append(parts, o)
	}
	line := strings.Join(parts, " · ")
	if note := strings.TrimSpace(f.Note); note != "" {
		line += " —— " + note
	}
	return line
}

// cosFinanceDigestTitle 短卡标题「财务日报 · 应收底稿 · 2026-12-30」（缺字段自动省略）。
func cosFinanceDigestTitle(d *cosFinanceDigest) string {
	parts := []string{"财务日报"}
	if d == nil {
		return strings.Join(parts, " · ")
	}
	if t := strings.TrimSpace(d.Title); t != "" {
		parts = append(parts, t)
	} else if strings.EqualFold(strings.TrimSpace(d.Kind), "finance_receivable") {
		parts = append(parts, "应收底稿")
	}
	if day := strings.TrimSpace(d.BusinessDay); day != "" {
		parts = append(parts, day)
	}
	return strings.Join(parts, " · ")
}

// cosFinanceDigestDocTitle 抽屉标题里的底稿名（缺 title 时按 kind 回退，不编日期）。
func cosFinanceDigestDocTitle(d *cosFinanceDigest) string {
	if d != nil {
		if t := strings.TrimSpace(d.Title); t != "" {
			return t
		}
		if strings.EqualFold(strings.TrimSpace(d.Kind), "finance_receivable") {
			return "应收底稿"
		}
	}
	return "底稿"
}

// cosFinanceDigestSubline 抽屉副标题（业务日 · 生成时间；缺字段省略）。
func cosFinanceDigestSubline(d *cosFinanceDigest) string {
	if d == nil {
		return ""
	}
	parts := make([]string, 0, 2)
	if day := strings.TrimSpace(d.BusinessDay); day != "" {
		parts = append(parts, day)
	}
	if gen := strings.TrimSpace(d.GeneratedAt); gen != "" {
		parts = append(parts, "生成 "+cosalertsTime(gen))
	}
	return strings.Join(parts, " · ")
}

// cosFinanceDigestSectionID 分节状态键（索引保证 key 重复/缺省也不撞）。
func cosFinanceDigestSectionID(sec cosFinanceDigestSection, i int) string {
	return fmt.Sprintf("%d:%s", i, strings.TrimSpace(sec.Key))
}

// cosFinanceDigestSectionDefaultOpen 默认展开「一分钟看板」（key=kpi）与「R2 提醒」
// （key=r2 / 标题以 R2 开头），其余默认收起。
func cosFinanceDigestSectionDefaultOpen(sec cosFinanceDigestSection) bool {
	key := strings.ToLower(strings.TrimSpace(sec.Key))
	title := strings.ToLower(strings.TrimSpace(sec.Title))
	if strings.HasPrefix(key, "kpi") || title == "一分钟看板" {
		return true
	}
	if strings.HasPrefix(key, "r2") || strings.HasPrefix(title, "r2") {
		return true
	}
	return false
}

// cosFinanceDigestDefaultSections 一份底稿的默认展开态（只记录展开的节）。
func cosFinanceDigestDefaultSections(d *cosFinanceDigest) map[string]bool {
	out := map[string]bool{}
	if d == nil {
		return out
	}
	for i, sec := range d.Sections {
		if cosFinanceDigestSectionDefaultOpen(sec) {
			out[cosFinanceDigestSectionID(sec, i)] = true
		}
	}
	return out
}

// cosFinanceDigestSectionPreview 收起时的摘要＝本节第一条非空行（空节返回空）。
func cosFinanceDigestSectionPreview(sec cosFinanceDigestSection) string {
	for _, line := range sec.Lines {
		if s := strings.TrimSpace(line); s != "" {
			return s
		}
	}
	return ""
}

// cosFinanceDigestActionItemTotal 该动作的样例总数（count 已知时取 count 与样例数较大者）。
func cosFinanceDigestActionItemTotal(act cosFinanceDigestAction) int {
	n := len(act.Samples)
	if act.Count != nil && *act.Count > n {
		n = *act.Count
	}
	return n
}

// cosFinanceDigestJump 规则按钮目标（纯函数，测试靶）：沿用 cosAskRuleJump 的规则→分区
// 映射；命中流程看板时同时返回规则过滤（cosboardOpenRule 的 rule 参数）。
func cosFinanceDigestJump(rule string) (section, ruleFilter string) {
	rule = strings.TrimSpace(rule)
	if rule == "" {
		return "", ""
	}
	sec := cosAskRuleJump(rule)
	if sec == cosSecBoard {
		return sec, rule
	}
	return sec, ""
}

// cosFinanceDigestActionJumpLabel 动作按钮文案：[看 R2 任务]（无规则回退「看任务」）。
func cosFinanceDigestActionJumpLabel(rule string) string {
	rule = strings.TrimSpace(rule)
	if rule == "" {
		return "看任务"
	}
	return "看 " + rule + " 任务"
}

// cosFinanceDigestPick 从提及列表里选一张展示（第一条带 digest 的提及，保持服务端顺序）。
func cosFinanceDigestPick(items []cosMention) (string, *cosFinanceDigest) {
	for i := range items {
		if items[i].Digest != nil {
			return items[i].ID, items[i].Digest
		}
	}
	return "", nil
}

// cosFinanceDigestPanelKey 面板前缀拼 key（s nil 安全；测试可用空前缀面板）。
func cosFinanceDigestPanelKey(s *cosPanel, name string) string {
	if s == nil {
		return name
	}
	return s.key(name)
}

// ---- 交互 ----

// cosFinanceDigestOpenRule [看 R2 任务]：复用既有入口语义——映射到流程看板时调
// cosboardOpenRule（带规则过滤，不绕过角色/租户过滤）；映射到其他分区时走 cosEnterSection。
// 未映射的非空规则仍以流程看板为目标（同样经 cosboardOpenRule 带过滤进入）。
func (a *App) cosFinanceDigestOpenRule(s *cosPanel, rule string) {
	rule = strings.TrimSpace(rule)
	if rule == "" {
		return
	}
	sec, ruleFilter := cosFinanceDigestJump(rule)
	switch {
	case sec == cosSecBoard:
		a.cosboardOpenRule(s, ruleFilter)
	case sec != "":
		a.cosEnterSection(s, sec)
	default:
		a.cosboardOpenRule(s, rule)
	}
}

// cosFinanceDigestStrip 岗位首页顶部入口（供 role-home 调用）：有 digest 提及才画紧凑卡，
// 没有则什么都不画（不占位）。只读当前租户已加载的 cosmentions 状态；尚未加载时复用
// 幂等 cosmentionsEnsure 触发一次现有拉取（拉完重渲染自动出现）。
func (a *App) cosFinanceDigestStrip(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if c == nil || s == nil || s.client == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	st := cosmentionsGetState()
	if st.data == nil || st.tenant != cur {
		a.cosmentionsEnsure(s)
		return
	}
	id, d := cosFinanceDigestPick(st.data.Items)
	if d == nil {
		return
	}
	a.cosFinanceDigestCard(c, s, p, cosFinanceDigestPanelKey(s, "finance-digest-strip-"+id), d)
}

// cosFinanceDigestCard 紧凑「财务日报 · 应收底稿 · 日期」卡（自带卡片外框；工作台列表里
// 复用 cosWbRowBase 外框时改调 cosFinanceDigestCardBody，避免双层边框）。
func (a *App) cosFinanceDigestCard(c *ui.Context, s *cosPanel, p *theme.Palette, keyPrefix string, d *cosFinanceDigest, mention ...*cosMention) {
	if c == nil || d == nil {
		return
	}
	if strings.TrimSpace(keyPrefix) == "" {
		keyPrefix = "finance-digest"
	}
	card := ui.Column(c.Key(keyPrefix)).FillWidth().Shrink(0).Padding(10, 12).Margin(0, 0, 8, 0).
		Radius(radiusMd).Border(1, p.Border.Alpha(0.85)).Background(p.Card)
	card.Children(func() {
		a.cosFinanceDigestCardBody(c, s, p, keyPrefix, d, mention...)
	})
}

// cosFinanceDigestCardBody 短卡内容（标题/徽标、KPI chips、actions、fyi、两个按钮）。
func (a *App) cosFinanceDigestCardBody(c *ui.Context, s *cosPanel, p *theme.Palette, keyPrefix string, d *cosFinanceDigest, mention ...*cosMention) {
	if c == nil || d == nil {
		return
	}
	var mentionIt *cosMention
	if len(mention) > 0 && mention[0] != nil {
		mentionIt = mention[0]
	}
	// 从通知列表来时：查看底稿/跳规则任务/对话都算真正查看了这条通知，先标该条已读再动作。
	markMentionRead := func() {
		if mentionIt != nil {
			a.cosMentionMarkRead(s, mentionIt.ID)
		}
	}
	// 行1：财务对账助手 + 财务日报 · 应收底稿 · 日期 + 徽标 + 只读。
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, "财务对账助手").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
		ui.Text(c, cosFinanceDigestTitle(d)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
			Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		if n := cosFinanceDigestActionTotal(d); n > 0 {
			g2Badge(c, fmt.Sprintf("需要你处理 %d 项", n), cvIndAmber(p), cvIndAmber(p).Alpha(0.10), cvIndAmber(p).Alpha(0.35))
		} else {
			g2Badge(c, "仅知会", p.MutedForeground, ui.Color{}, p.Border)
		}
		g2Badge(c, "只读", p.MutedForeground, ui.Color{}, p.Border)
	})

	// KPI chips：最多 6 个，一行放不下自动换行；无 metrics 不出。
	if len(d.Metrics) > 0 {
		metrics := make([]cosFinanceDigestMetric, 0, 6)
		for _, m := range d.Metrics {
			if strings.TrimSpace(m.Label) == "" && strings.TrimSpace(m.Value) == "" && strings.TrimSpace(m.Sub) == "" {
				continue
			}
			metrics = append(metrics, m)
			if len(metrics) == 6 {
				break
			}
		}
		if len(metrics) > 0 {
			ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Margin(6, 0, 0, 0).Children(func() {
				for _, m := range metrics {
					label, value, sub := strings.TrimSpace(m.Label), strings.TrimSpace(m.Value), strings.TrimSpace(m.Sub)
					ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(3).Padding(2, 7).Radius(999).
						Background(p.Muted.Alpha(0.55)).Children(func() {
						if label != "" {
							ui.Text(c, label).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1)
						}
						if value != "" {
							ui.Text(c, value).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).MaxLines(1)
						}
						if sub != "" {
							ui.Text(c, sub).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1)
						}
					})
				}
			})
		}
	}

	// actions：每条一块（规则号 + 标题 + 条数 + owner；样例最多 3 条 + 等 N 条；下一步；[看 R2 任务]）。
	const maxSamples = 3
	for i, act := range d.Actions {
		i, act := i, act
		ui.Column(c).FillWidth().Margin(6, 0, 0, 0).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Children(func() {
				if rule := strings.TrimSpace(act.Rule); rule != "" {
					g2Badge(c, rule, p.Primary, p.Primary.Alpha(0.08), p.Primary.Alpha(0.30))
				}
				if title := strings.TrimSpace(act.Title); title != "" {
					ui.Text(c, title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
						Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				}
				if ct := cosFinanceDigestCountText(act.Count); ct != "" {
					ui.Text(c, ct).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
				}
				if owner := strings.TrimSpace(act.Owner); owner != "" {
					ui.Text(c, "· "+owner).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
				}
			})
			if len(act.Samples) > 0 {
				shown := act.Samples
				if len(shown) > maxSamples {
					shown = shown[:maxSamples]
				}
				for _, sp := range shown {
					if line := cosFinanceDigestSampleLine(sp); line != "" {
						ui.Text(c, "· "+line).FontSize(textXs).TextColor(p.MutedForeground).
							Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
					}
				}
				if total := cosFinanceDigestActionItemTotal(act); total > len(shown) {
					ui.Text(c, fmt.Sprintf("等 %d 条", total)).FontSize(textXs).TextColor(p.MutedForeground).
						Margin(1, 0, 0, 0).MaxLines(1)
				}
			}
			if next := strings.TrimSpace(act.NextStep); next != "" {
				ui.Text(c, "下一步："+next).FontSize(textXs).TextColor(p.Foreground).
					Margin(3, 0, 0, 0).Wrap()
			}
			ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Children(func() {
				lbl := cosFinanceDigestActionJumpLabel(act.Rule)
				b := mgBtn(c.Key(keyPrefix+"-rule-"+itoa(i)), p, btnOpt{V: btnPrimary, Sm: true, Label: lbl}).Shrink(0)
				if b.Clicked() {
					markMentionRead()
					cosFinanceDigestClose()
					a.cosFinanceDigestOpenRule(s, act.Rule)
				}
			})
		})
	}

	// fyi：每条只读一行（R4/R2 count=0 同等显示，不提供财务按钮）。
	for _, f := range d.FYI {
		ui.Text(c, cosFinanceDigestFYILine(f)).FontSize(textXs).TextColor(p.MutedForeground).
			Margin(5, 0, 0, 0).MaxLines(1).Ellipsis("…")
	}

	// 底部：[查看完整底稿] → 右侧抽屉；从通知列表来时再给「对话」，
	// 与普通通知同一入口（Orca BotItemChatLink 的底部动作位）。
	ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
		b := mgBtn(c.Key(keyPrefix+"-open-report"), p, btnOpt{V: btnOutline, Sm: true, Label: "查看完整底稿"}).Shrink(0)
		if b.Clicked() {
			markMentionRead()
			cosFinanceDigestOpen(keyPrefix, d)
		}
		if mentionIt != nil && cosMentionIsUnread(s, mentionIt.ID) {
			if mgBtn(c.Key(keyPrefix+"-read"), p, btnOpt{V: btnGhost, Sm: true, Label: "标为已读"}).Shrink(0).Clicked() {
				markMentionRead()
			}
		}
		if mentionIt != nil {
			it := *mentionIt
			cb := mgBtn(c.Key(keyPrefix+"-chat"), p,
				btnOpt{V: btnGhost, Sm: true, Icon: luMessageSquare, Label: "对话"}).Shrink(0)
			if cb.Tooltip("带着这条日报去和当前岗位 Agent 对话").Clicked() {
				markMentionRead()
				cosFinanceDigestClose()
				a.cosWBNotifyOpenChat(s, it)
			}
		}
	})
	// 通知投递账 P0：财务日报通知也带投递记录折叠（有 notification_id 才显示）。
	if mentionIt != nil && strings.TrimSpace(mentionIt.NotificationID) != "" {
		a.cosMentionDeliveriesBlock(c, s, p, "finance-deliv-"+mentionIt.ID, mentionIt.NotificationID)
	}

	if cosFinanceDigestUI().openKey == keyPrefix {
		a.cosFinanceDigestDrawer(c, s, p, keyPrefix, d)
	}
}

// cosFinanceDigestDrawer 完整底稿右侧抽屉（ui.Overlay）：头（标题/只读/关闭）+ 可滚分节
// （默认只展开「一分钟看板」「R2 提醒」，点击节头折叠/展开）；背景或 Esc 也关闭。
func (a *App) cosFinanceDigestDrawer(c *ui.Context, s *cosPanel, p *theme.Palette, keyPrefix string, d *cosFinanceDigest) {
	if c == nil || d == nil || cosFinanceDigestUI().openKey != keyPrefix {
		return
	}
	st := cosFinanceDigestUI()
	ui.Overlay(c, func() {
		back := ui.ButtonBase(c.Key(keyPrefix + "-back")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Label("Close").Background(p.Foreground.Alpha(0.18))
		if back.Clicked() {
			cosFinanceDigestClose()
			return
		}
		panel := ui.Column(c.Key(keyPrefix+"-drawer")).Absolute().Top(0).Right(0).Bottom(0).Width(486).
			Background(p.Background).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).
			Shadow(-18, 0, 44, 0, ui.RGBA(15, 23, 42, 0.18)).Modal()
		if panel.OverlayShortcut(0, ui.KeyEscape) {
			cosFinanceDigestClose()
			return
		}
		panel.Children(func() {
			ui.Row(c).FillWidth().Shrink(0).Padding(12, 14, 8, 14).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "财务对账助手 · "+cosFinanceDigestDocTitle(d)).FontSize(textSm).FontWeight(600).
					TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				g2Badge(c, "只读", p.MutedForeground, ui.Color{}, p.Border)
				cb := mgBtn(c.Key(keyPrefix+"-close"), p, btnOpt{V: btnGhost, Sm: true, Label: "关闭"}).Shrink(0)
				if cb.Clicked() {
					cosFinanceDigestClose()
				}
			})
			if sub := cosFinanceDigestSubline(d); sub != "" {
				ui.Text(c, sub).FontSize(textXs).TextColor(p.MutedForeground).
					Padding(0, 14, 8, 14).MaxLines(1).Ellipsis("…")
			}
			ui.Box(c).FillWidth().Height(1).Shrink(0).Background(p.Border)
			ui.Scroll(c).Grow(1).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Padding(12, 14, 20, 14).Children(func() {
					// 首屏提示：需要处理项（取第一条 action 作主提醒；无 action 不画）。
					if len(d.Actions) > 0 {
						first := d.Actions[0]
						ui.Column(c).FillWidth().Padding(8, 10).Margin(0, 0, 10, 0).Radius(radiusSm).
							Border(1, p.Border).Background(p.Muted.Alpha(0.35)).Children(func() {
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
								lead := "需要你处理"
								if n := cosFinanceDigestActionTotal(d); n > 0 {
									lead = fmt.Sprintf("需要你处理 %d 项", n)
								} else {
									lead = "仅知会"
								}
								if r, t := strings.TrimSpace(first.Rule), strings.TrimSpace(first.Title); r != "" || t != "" {
									lead += " · " + strings.TrimSpace(r+" "+t)
								}
								if ct := cosFinanceDigestCountText(first.Count); ct != "" {
									lead += " · " + ct
								}
								ui.Text(c, lead).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).
									Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
								lbl := cosFinanceDigestActionJumpLabel(first.Rule) + " →"
								jb := mgBtn(c.Key(keyPrefix+"-drawer-rule"), p, btnOpt{V: btnPrimary, Sm: true, Label: lbl}).Shrink(0)
								if jb.Clicked() {
									cosFinanceDigestClose()
									a.cosFinanceDigestOpenRule(s, first.Rule)
								}
							})
							if next := strings.TrimSpace(first.NextStep); next != "" {
								ui.Text(c, next).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
							}
						})
					}

					// 分节（默认展开 kpi / R2；节头显示行数，收起时显示首行摘要）。
					if len(d.Sections) == 0 {
						ui.Text(c, "底稿暂未分节").FontSize(textXs).TextColor(p.MutedForeground)
					}
					for i, sec := range d.Sections {
						i, sec := i, sec
						secID := cosFinanceDigestSectionID(sec, i)
						open := st.sectionOpen[secID]
						title := strings.TrimSpace(sec.Title)
						if title == "" {
							title = "分节 " + itoa(i+1)
						}
						hb := ui.ButtonBase(c.Key(keyPrefix+"-sec-"+secID)).FillWidth().Shrink(0).
							Radius(radiusSm).Padding(7, 8).AlignItems(ui.Center)
						if hb.Hovered() {
							hb.Background(p.Muted)
						}
						hb.Children(func() {
							ui.Column(c).FillWidth().Children(func() {
								ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
									ui.Text(c, title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
										Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
									ui.Text(c, fmt.Sprintf("%d 行", len(sec.Lines))).FontSize(textXs).
										TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
									arrow := "▸"
									if open {
										arrow = "▾"
									}
									ui.Text(c, arrow).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
								})
								if !open {
									if preview := cosFinanceDigestSectionPreview(sec); preview != "" {
										ui.Text(c, preview).FontSize(textXs).TextColor(p.MutedForeground).
											Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
									}
								}
							})
						})
						if hb.Clicked() {
							cosFinanceDigestToggle(keyPrefix, secID)
						}
						if open {
							ui.Column(c).FillWidth().Padding(0, 8, 6, 8).Children(func() {
								if len(sec.Lines) == 0 {
									ui.Text(c, "（本节暂无内容）").FontSize(textXs).TextColor(p.MutedForeground)
									return
								}
								for _, line := range sec.Lines {
									line = strings.TrimSpace(line)
									if line == "" {
										continue
									}
									ui.Text(c, line).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).
										Margin(2, 0, 0, 0).Wrap()
								}
							})
						}
						ui.Box(c).FillWidth().Height(1).Shrink(0).Background(p.Border.Alpha(0.6)).Margin(2, 0, 2, 0)
					}

					// 只读知会行 + 口径说明（不提供写按钮）。
					for _, f := range d.FYI {
						ui.Text(c, cosFinanceDigestFYILine(f)).FontSize(textXs).TextColor(p.MutedForeground).
							Margin(4, 0, 0, 0).MaxLines(1).Ellipsis("…")
					}
					ui.Text(c, "只读底稿 · 补应收 / 改账需走审批，不自动改账").FontSize(textXs).
						TextColor(p.MutedForeground).Margin(10, 0, 0, 0).Wrap()
				})
			})
		})
	})
}
