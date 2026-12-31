package app

// 值班 Agent 长摘要通知的结构化排版（2026-12-31 创始人：「好好修改这通知的格式吧」）。
//
// 后端照旧只发一份 text（不改接口/不改历史）：前端把值班摘要拆成
// 标题+日期 / KPI chips / 需要你处理 / 等源端回读 / 只读分拣 / 说明，原始全文收进
// 默认折叠的「查看通知原文」。解析失败或未来格式变化永远回退旧的长文折叠渲染，不丢内容。
// 口径参照 Orca BotItemsList/Row：按状态分区、行内 muted 规则号 + 13px 任务标题 + 12px meta，
// 长串说明不再直接铺在卡片里。

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosAgentDigestChip struct {
	Label string
	Value string
}

type cosAgentDigestItem struct {
	OrderNo, RowID      string
	Task, Current, Next string
	Owner, BusinessDate string
	Hint, Reason        string
	Detail              string // 只读分拣行的其余内容
}

type cosAgentDigestSection struct {
	Title    string
	Items    []cosAgentDigestItem
	Overflow string
}

type cosAgentDigest struct {
	Title, Date                string
	Chips                      []cosAgentDigestChip
	Need, Wait                 []cosAgentDigestItem
	NeedOverflow, WaitOverflow string
	Extras                     []cosAgentDigestSection
	Notes                      []string
}

func (d *cosAgentDigest) HasStructured() bool {
	if d == nil {
		return false
	}
	return len(d.Chips) > 0 || len(d.Need) > 0 || len(d.Wait) > 0 || len(d.Extras) > 0
}

var (
	cosAgentDigestDateRe   = regexp.MustCompile(`\d{4}-\d{2}-\d{2}`)
	cosAgentDigestOrderRe  = regexp.MustCompile(`单号\s+([^（\s]+)(?:（行号\s*([^）]+)）)?`)
	cosAgentDigestTaskRule = regexp.MustCompile(`^(R\d+)\s+(.+)$`)
)

func cosAgentDigestAddChip(dst *[]cosAgentDigestChip, label, value string) {
	label, value = strings.TrimSpace(label), strings.TrimSpace(value)
	if label == "" || value == "" {
		return
	}
	for _, c := range *dst {
		if c.Label == label {
			return
		}
	}
	*dst = append(*dst, cosAgentDigestChip{Label: label, Value: value})
}

// cosAgentDigestNumberAfter 在 s 中找 needle 后的第一段十进制数字（"进行中 5713（…" → "5713"）。
func cosAgentDigestNumberAfter(s, needle string) (string, bool) {
	i := strings.Index(s, needle)
	if i < 0 {
		return "", false
	}
	rest := strings.TrimSpace(s[i+len(needle):])
	j := 0
	for j < len(rest) && rest[j] >= '0' && rest[j] <= '9' {
		j++
	}
	if j == 0 {
		return "", false
	}
	return rest[:j], true
}

// cosAgentDigestCleanTitle 组标题：去掉尾部冒号与括号补充（"最久未签收 Top5（业务日…）：" → "最久未签收 Top5"）。
func cosAgentDigestCleanTitle(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(s, "：")
	s = strings.TrimSuffix(s, ":")
	if i := strings.Index(s, "（"); i > 0 {
		s = strings.TrimSpace(s[:i])
	}
	return s
}

// cosAgentDigestParseTitle 第一行：去掉前导 emoji，按 " · " 拆出标题与日期。
func cosAgentDigestParseTitle(line string) (title, date string) {
	s := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "🤖📌 "))
	parts := strings.Split(s, " · ")
	if len(parts) >= 2 && cosAgentDigestDateRe.MatchString(strings.TrimSpace(parts[len(parts)-1])) {
		return strings.Join(parts[:len(parts)-1], " · "), strings.TrimSpace(parts[len(parts)-1])
	}
	return s, ""
}

// cosAgentDigestSectionStart 识别值班摘要里的分区标题；标题后的括号说明不展示（原文仍可查）。
func cosAgentDigestSectionStart(line string) (kind, title string, ok bool) {
	switch {
	case strings.HasPrefix(line, "需要你处理"):
		return "need", "需要你处理", true
	case strings.HasPrefix(line, "等源端回读"):
		return "wait", "等源端回读", true
	case strings.HasPrefix(line, "最久未签收"):
		return "extra", cosAgentDigestCleanTitle(line), true
	case strings.HasPrefix(strings.TrimLeft(line, "📦 "), "R10 部分发货未发齐"):
		return "extra", cosAgentDigestCleanTitle(strings.TrimLeft(line, "📦 ")), true
	case strings.HasPrefix(strings.TrimLeft(line, "📦 "), "R10 优先核对"):
		return "extra", cosAgentDigestCleanTitle(strings.TrimLeft(line, "📦 ")), true
	}
	return "", "", false
}

// cosAgentDigestParseStats 汇总行 → KPI chips（只认值班摘要的真实字段，不补数）。
func cosAgentDigestParseStats(d *cosAgentDigest, line string) bool {
	switch {
	case strings.HasPrefix(line, "本轮巡检："):
		if v, ok := cosAgentDigestNumberAfter(line, "R4 命中 "); ok {
			cosAgentDigestAddChip(&d.Chips, "R4 命中", v+" 条")
			return true
		}
	case strings.HasPrefix(line, "R4 命中 "):
		if v, ok := cosAgentDigestNumberAfter(line, "R4 命中 "); ok {
			cosAgentDigestAddChip(&d.Chips, "R4 命中", v+" 条")
			return true
		}
	case strings.HasPrefix(line, "当前待办："):
		added := false
		for _, f := range []struct{ needle, label, unit string }{
			{"进行中 ", "进行中", ""},
			{"已关单 ", "已关单", ""},
			{"已替代 ", "已替代", ""},
			{"今日已催办 ", "今日已催办", " 单"},
		} {
			if v, ok := cosAgentDigestNumberAfter(line, f.needle); ok {
				cosAgentDigestAddChip(&d.Chips, f.label, v+f.unit)
				added = true
			}
		}
		return added
	case strings.HasPrefix(line, "流程进度："):
		added := false
		for _, f := range []struct{ needle, label string }{
			{"进行中 ", "进行中"},
			{"待核实物流 ", "待核实物流"},
			{"等待签收 ", "等待签收"},
			{"已关单 ", "已关单"},
			{"已替代 ", "已替代"},
		} {
			if v, ok := cosAgentDigestNumberAfter(line, f.needle); ok {
				cosAgentDigestAddChip(&d.Chips, f.label, v)
				added = true
			}
		}
		return added
	case strings.HasPrefix(line, "R10 命中 "):
		if v, ok := cosAgentDigestNumberAfter(line, "R10 命中 "); ok {
			cosAgentDigestAddChip(&d.Chips, "R10 命中", v+" 条")
			return true
		}
	}
	return false
}

// cosAgentDigestParseItem 解析「• 单号 X（行号 Y）· 任务：… · 当前：… · 下一步：… · 负责人 … · 业务日 …」。
func cosAgentDigestParseItem(line string) cosAgentDigestItem {
	s := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "•"))
	it := cosAgentDigestItem{}
	rawParts := strings.Split(s, "·")
	parts := make([]string, 0, len(rawParts))
	for _, p := range rawParts {
		if v := strings.TrimSpace(p); v != "" {
			parts = append(parts, v)
		}
	}
	if len(parts) == 0 {
		return it
	}
	head := strings.TrimSpace(parts[0])
	if m := cosAgentDigestOrderRe.FindStringSubmatch(head); m != nil {
		it.OrderNo = strings.TrimSpace(m[1])
		it.RowID = strings.TrimSpace(m[2])
	}
	for _, p := range parts[1:] {
		p = strings.TrimSpace(p)
		switch {
		case strings.HasPrefix(p, "任务："):
			it.Task = strings.TrimSpace(strings.TrimPrefix(p, "任务："))
		case strings.HasPrefix(p, "当前："):
			it.Current = strings.TrimSpace(strings.TrimPrefix(p, "当前："))
		case strings.HasPrefix(p, "下一步："):
			next := strings.TrimSpace(strings.TrimPrefix(p, "下一步："))
			if i := strings.LastIndex(next, "（负责人 "); i >= 0 && strings.HasSuffix(next, "）") {
				owner := strings.TrimSpace(strings.TrimSuffix(next[i+len("（负责人 "):], "）"))
				if it.Owner == "" {
					it.Owner = owner
				}
				next = strings.TrimSpace(next[:i])
			}
			it.Next = next
		case strings.HasPrefix(p, "负责人："):
			it.Owner = strings.TrimSpace(strings.TrimPrefix(p, "负责人："))
		case strings.HasPrefix(p, "负责人 "):
			it.Owner = strings.TrimSpace(strings.TrimPrefix(p, "负责人 "))
		case strings.HasPrefix(p, "业务日 "):
			it.BusinessDate = strings.TrimSpace(strings.TrimPrefix(p, "业务日 "))
		}
	}
	return it
}

// cosAgentDigestParseReadOnlyItem 只读分拣行：保留「单号」用于点开订单，其余内容放 Detail。
func cosAgentDigestParseReadOnlyItem(line string) cosAgentDigestItem {
	s := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "•"))
	it := cosAgentDigestItem{}
	if m := cosAgentDigestOrderRe.FindStringSubmatch(s); m != nil {
		it.OrderNo = strings.TrimSpace(m[1])
		it.RowID = strings.TrimSpace(m[2])
		if loc := cosAgentDigestOrderRe.FindStringIndex(s); loc != nil {
			rest := strings.TrimSpace(s[loc[1]:])
			rest = strings.TrimSpace(strings.TrimPrefix(rest, "·"))
			it.Detail = rest
		}
	} else {
		it.Detail = s
	}
	return it
}

// cosAgentDigestTaskParts 任务「R5 缺客户名补录流程」→ 规则号 + 标题（拆不出就保留整句）。
func cosAgentDigestTaskParts(task string) (rule, title string) {
	task = strings.TrimSpace(task)
	if m := cosAgentDigestTaskRule.FindStringSubmatch(task); m != nil && strings.TrimSpace(m[2]) != "" {
		return strings.TrimSpace(m[1]), strings.TrimSpace(m[2])
	}
	return "", task
}

// cosParseAgentDigest 解析值班 Agent 长摘要。任何无法归类的行都保留在 Notes 或原文里；
// 解析不出结构化内容时返回 nil，由调用方回退旧长文渲染。
func cosParseAgentDigest(text string) *cosAgentDigest {
	rawLines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	lines := make([]string, 0, len(rawLines))
	for _, ln := range rawLines {
		if v := strings.TrimSpace(ln); v != "" {
			lines = append(lines, v)
		}
	}
	if len(lines) == 0 {
		return nil
	}
	d := &cosAgentDigest{}
	d.Title, d.Date = cosAgentDigestParseTitle(lines[0])
	mode, extraIdx := "", -1
	needLast, waitLast := -1, -1
	for _, line := range lines[1:] {
		if kind, title, ok := cosAgentDigestSectionStart(line); ok {
			switch kind {
			case "need":
				mode, needLast = "need", -1
			case "wait":
				mode, waitLast = "wait", -1
			case "extra":
				d.Extras = append(d.Extras, cosAgentDigestSection{Title: title})
				extraIdx = len(d.Extras) - 1
				mode = "extra"
			}
			_ = title
			continue
		}
		if strings.HasPrefix(line, "负责人：") {
			continue
		}
		if strings.HasPrefix(line, "本轮巡检：") || strings.HasPrefix(line, "R4 命中 ") ||
			strings.HasPrefix(line, "当前待办：") || strings.HasPrefix(line, "流程进度：") ||
			strings.HasPrefix(line, "R10 命中 ") {
			if cosAgentDigestParseStats(d, line) {
				if strings.HasPrefix(line, "R10 命中 ") {
					d.Notes = append(d.Notes, line)
					mode = ""
				}
				continue
			}
		}
		if strings.HasPrefix(line, "回读核验") || strings.HasPrefix(line, "怎么处理") ||
			strings.HasPrefix(line, "运营核实物流后") || strings.HasPrefix(line, "R4 分拣") ||
			strings.HasPrefix(line, "R10 分拣只读") || strings.HasPrefix(line, "自上次巡检后") {
			d.Notes = append(d.Notes, line)
			mode = ""
			continue
		}
		if strings.HasPrefix(line, "怎么做：") || strings.HasPrefix(line, "原因：") {
			hint := strings.HasPrefix(line, "怎么做：")
			text := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(line, "怎么做："), "原因："))
			switch {
			case mode == "need" && needLast >= 0:
				if hint {
					d.Need[needLast].Hint = text
				} else {
					d.Need[needLast].Reason = text
				}
			case mode == "wait" && waitLast >= 0:
				if hint {
					d.Wait[waitLast].Hint = text
				} else {
					d.Wait[waitLast].Reason = text
				}
			case mode == "extra" && extraIdx >= 0 && len(d.Extras[extraIdx].Items) > 0:
				last := len(d.Extras[extraIdx].Items) - 1
				if hint {
					d.Extras[extraIdx].Items[last].Hint = text
				} else {
					d.Extras[extraIdx].Items[last].Reason = text
				}
			default:
				d.Notes = append(d.Notes, line)
			}
			continue
		}
		if strings.HasPrefix(line, "•") {
			switch mode {
			case "need":
				d.Need = append(d.Need, cosAgentDigestParseItem(line))
				needLast = len(d.Need) - 1
			case "wait":
				d.Wait = append(d.Wait, cosAgentDigestParseItem(line))
				waitLast = len(d.Wait) - 1
			case "extra":
				if extraIdx >= 0 {
					d.Extras[extraIdx].Items = append(d.Extras[extraIdx].Items, cosAgentDigestParseReadOnlyItem(line))
				}
			default:
				if extraIdx < 0 {
					d.Extras = append(d.Extras, cosAgentDigestSection{Title: "明细"})
					extraIdx = len(d.Extras) - 1
					mode = "extra"
				}
				d.Extras[extraIdx].Items = append(d.Extras[extraIdx].Items, cosAgentDigestParseReadOnlyItem(line))
			}
			continue
		}
		if strings.HasPrefix(line, "…其余") || strings.HasPrefix(line, "其余") {
			switch mode {
			case "need":
				d.NeedOverflow = line
			case "wait":
				d.WaitOverflow = line
			case "extra":
				if extraIdx >= 0 {
					d.Extras[extraIdx].Overflow = line
				}
			}
			mode = ""
			continue
		}
		d.Notes = append(d.Notes, line)
		mode = ""
	}
	// 只保留有内容的只读分拣区（如 R10 命中说明行之后可能只建了标题而没有条目）。
	if len(d.Extras) > 0 {
		kept := d.Extras[:0]
		for _, sec := range d.Extras {
			if len(sec.Items) > 0 || sec.Overflow != "" {
				kept = append(kept, sec)
			}
		}
		d.Extras = kept
	}
	if !d.HasStructured() {
		return nil
	}
	return d
}

// ---- 渲染（Orca 式卡片内分区） ----

func cosAgentDigestValidOrder(no string) bool {
	no = strings.TrimSpace(no)
	return no != "" && no != "缺"
}

func (a *App) cosAgentDigestSectionTitle(c *ui.Context, p *theme.Palette, title string, count int, overflow string) {
	head := title
	if count > 0 {
		if overflow != "" {
			head += fmt.Sprintf(" · 列前 %d 条", count)
		} else {
			head += fmt.Sprintf(" · %d 条", count)
		}
	}
	ui.Text(c, head).FontSize(cosTextMeta).FontWeight(600).TextColor(p.MutedForeground.Alpha(0.8)).
		Margin(8, 0, 0, 0)
}

func (a *App) cosAgentDigestToggle(c *ui.Context, s *cosPanel, p *theme.Palette, key, label string, expanded map[string]bool, readID ...string) {
	if mgBtn(c.Key(s.key(key)), p, btnOpt{V: btnGhost, Sm: true, Label: label}).Shrink(0).Clicked() {
		expanded[key] = !expanded[key]
		// 展开更多正文（说明/原文/其余条目）也算真正查看了这条通知：只标这一条已读。
		if expanded[key] && len(readID) > 0 {
			a.cosMentionMarkRead(s, readID[0])
		}
	}
}

// cosAgentDigestItemRow 需要你处理 / 等源端回读的一行：muted 规则号 + 13px 任务标题 +
// 12px meta（单号/当前/下一步/负责人/业务日）；有真实单号时整行可点，跳订单中心按单号定位。
func (a *App) cosAgentDigestItemRow(c *ui.Context, s *cosPanel, p *theme.Palette, keyPrefix string, idx int, it cosAgentDigestItem, wait bool, mentionID ...string) {
	rule, title := cosAgentDigestTaskParts(it.Task)
	if title == "" {
		title = "待处理任务"
	}
	orderOK := cosAgentDigestValidOrder(it.OrderNo)
	draw := func(c *ui.Context) {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			if rule != "" {
				ui.Text(c, rule).FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			}
			ui.Text(c, title).FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if orderOK {
				ui.Text(c, "查订单 ›").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			}
		})
		meta := make([]string, 0, 5)
		if strings.TrimSpace(it.OrderNo) != "" {
			subj := "单号 " + strings.TrimSpace(it.OrderNo)
			if strings.TrimSpace(it.RowID) != "" {
				subj += "（行号 " + strings.TrimSpace(it.RowID) + "）"
			}
			meta = append(meta, subj)
		}
		if strings.TrimSpace(it.Current) != "" {
			meta = append(meta, "当前："+it.Current)
		}
		if strings.TrimSpace(it.Next) != "" {
			meta = append(meta, "下一步："+it.Next)
		}
		if strings.TrimSpace(it.Owner) != "" {
			meta = append(meta, "负责人："+it.Owner)
		}
		if strings.TrimSpace(it.BusinessDate) != "" {
			meta = append(meta, "业务日 "+it.BusinessDate)
		}
		if len(meta) > 0 {
			ui.Text(c, strings.Join(meta, " · ")).FontSize(cosTextMeta).TextColor(p.MutedForeground).
				Margin(2, 0, 0, 0).MaxLines(2).Wrap()
		}
		if strings.TrimSpace(it.Hint) != "" {
			ui.Text(c, "怎么做："+it.Hint).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(1, 0, 0, 0).MaxLines(2).Wrap()
		}
		if strings.TrimSpace(it.Reason) != "" {
			ui.Text(c, "原因："+it.Reason).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(1, 0, 0, 0).MaxLines(2).Wrap()
		}
	}
	if orderOK {
		b := ui.ButtonBase(c.Key(s.key(keyPrefix+"-item-"+itoa(idx)))).FillWidth().Shrink(0).
			Padding(4, 6).Margin(2, 0, 0, 0).Radius(6).AlignItems(ui.Start).
			Label("查订单 " + strings.TrimSpace(it.OrderNo))
		if b.Hovered() {
			b.Background(rowHover(p))
		}
		b.Children(func() {
			ui.Column(c).FillWidth().MinWidth(0).Children(func() { draw(c) })
		})
		if b.Clicked() {
			if len(mentionID) > 0 {
				a.cosMentionMarkRead(s, mentionID[0])
			}
			a.cosOpenOrderByNo(s, it.OrderNo)
		}
		return
	}
	ui.Column(c).FillWidth().Shrink(0).Padding(4, 6).Margin(2, 0, 0, 0).Children(func() { draw(c) })
}

func (a *App) cosAgentDigestReadOnlyRow(c *ui.Context, s *cosPanel, p *theme.Palette, keyPrefix string, idx int, it cosAgentDigestItem, mentionID ...string) {
	orderOK := cosAgentDigestValidOrder(it.OrderNo)
	draw := func(c *ui.Context) {
		meta := make([]string, 0, 3)
		if strings.TrimSpace(it.OrderNo) != "" {
			subj := "单号 " + strings.TrimSpace(it.OrderNo)
			if strings.TrimSpace(it.RowID) != "" {
				subj += "（行号 " + strings.TrimSpace(it.RowID) + "）"
			}
			meta = append(meta, subj)
		}
		if strings.TrimSpace(it.Detail) != "" {
			meta = append(meta, it.Detail)
		}
		if strings.TrimSpace(it.Hint) != "" {
			meta = append(meta, "怎么做："+it.Hint)
		}
		ui.Text(c, strings.Join(meta, " · ")).FontSize(cosTextMeta).TextColor(p.MutedForeground).
			MaxLines(2).Wrap()
	}
	if orderOK {
		b := ui.ButtonBase(c.Key(s.key(keyPrefix+"-ro-"+itoa(idx)))).FillWidth().Shrink(0).
			Padding(3, 6).Margin(1, 0, 0, 0).Radius(6).AlignItems(ui.Start).
			Label("查订单 " + strings.TrimSpace(it.OrderNo))
		if b.Hovered() {
			b.Background(rowHover(p))
		}
		b.Children(func() { draw(c) })
		if b.Clicked() {
			if len(mentionID) > 0 {
				a.cosMentionMarkRead(s, mentionID[0])
			}
			a.cosOpenOrderByNo(s, it.OrderNo)
		}
		return
	}
	ui.Column(c).FillWidth().Shrink(0).Padding(3, 6).Margin(1, 0, 0, 0).Children(func() { draw(c) })
}

// cosAgentDigestMentionBody 结构化通知正文：标题/日期 → KPI chips → 需要你处理 → 等源端回读
// → 只读分拣 → 说明（默认折叠）→ 通知原文（默认折叠）；不替代任何真实通知数据。
func (a *App) cosAgentDigestMentionBody(c *ui.Context, s *cosPanel, p *theme.Palette, it cosMention, d *cosAgentDigest, keyPrefix string) {
	exp := cosapprUI().expanded
	if exp == nil {
		exp = map[string]bool{}
	}
	// 标题行（日期可空）
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
		ui.Text(c, orDash(d.Title)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
			Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		if strings.TrimSpace(d.Date) != "" {
			ui.Text(c, d.Date).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
		}
	})
	// KPI chips（最多 8 个；真实数字，不补 0）
	if len(d.Chips) > 0 {
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
			for i, ch := range d.Chips {
				if i >= 8 {
					break
				}
				ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(3).Padding(2, 7).Radius(999).
					Background(p.Muted.Alpha(0.55)).Children(func() {
					ui.Text(c, ch.Label).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1)
					ui.Text(c, ch.Value).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).MaxLines(1)
				})
			}
		})
	}
	// 需要你处理：默认列前 2 条，其余可按条展开；每行可点开订单。
	if len(d.Need) > 0 || d.NeedOverflow != "" {
		a.cosAgentDigestSectionTitle(c, p, "需要你处理", len(d.Need), d.NeedOverflow)
		limit := 2
		open := exp[keyPrefix+"-need"]
		shown := d.Need
		if !open && len(shown) > limit {
			shown = shown[:limit]
		}
		for i, item := range shown {
			a.cosAgentDigestItemRow(c, s, p, keyPrefix+"-need", i, item, false, it.ID)
		}
		if len(d.Need) > limit {
			lbl := fmt.Sprintf("展开其余 %d 条", len(d.Need)-limit)
			if open {
				lbl = "收起"
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Margin(2, 0, 0, 0).Children(func() {
				a.cosAgentDigestToggle(c, s, p, keyPrefix+"-need", lbl, exp, it.ID)
			})
		}
		if d.NeedOverflow != "" {
			ui.Text(c, d.NeedOverflow).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(2, 0, 0, 0).MaxLines(2).Wrap()
		}
	}
	// 等源端回读：默认列前 1 条，其余可按条展开。
	if len(d.Wait) > 0 || d.WaitOverflow != "" {
		a.cosAgentDigestSectionTitle(c, p, "等源端回读", len(d.Wait), d.WaitOverflow)
		limit := 1
		open := exp[keyPrefix+"-wait"]
		shown := d.Wait
		if !open && len(shown) > limit {
			shown = shown[:limit]
		}
		for i, item := range shown {
			a.cosAgentDigestItemRow(c, s, p, keyPrefix+"-wait", i, item, true, it.ID)
		}
		if len(d.Wait) > limit {
			lbl := fmt.Sprintf("展开其余 %d 条", len(d.Wait)-limit)
			if open {
				lbl = "收起"
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Margin(2, 0, 0, 0).Children(func() {
				a.cosAgentDigestToggle(c, s, p, keyPrefix+"-wait", lbl, exp, it.ID)
			})
		}
		if d.WaitOverflow != "" {
			ui.Text(c, d.WaitOverflow).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(2, 0, 0, 0).MaxLines(2).Wrap()
		}
	}
	// 只读分拣（R4 日报的 Top5 / R10 分拣等）：每节默认前 2 条，可展开。
	for si, sec := range d.Extras {
		key := keyPrefix + "-extra-" + itoa(si)
		a.cosAgentDigestSectionTitle(c, p, orDash(sec.Title), len(sec.Items), sec.Overflow)
		limit := 2
		open := exp[key]
		shown := sec.Items
		if !open && len(shown) > limit {
			shown = shown[:limit]
		}
		for i, item := range shown {
			a.cosAgentDigestReadOnlyRow(c, s, p, key, i, item, it.ID)
		}
		if len(sec.Items) > limit {
			lbl := fmt.Sprintf("展开其余 %d 条", len(sec.Items)-limit)
			if open {
				lbl = "收起"
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Margin(2, 0, 0, 0).Children(func() {
				a.cosAgentDigestToggle(c, s, p, key, lbl, exp, it.ID)
			})
		}
		if sec.Overflow != "" {
			ui.Text(c, sec.Overflow).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(2, 0, 0, 0).MaxLines(2).Wrap()
		}
	}
	// 说明：默认折叠（回读核验/怎么处理/R10分拣只读等），不挤占卡片主信息。
	if len(d.Notes) > 0 {
		nopen := exp[keyPrefix+"-notes"]
		lbl := fmt.Sprintf("查看说明（%d）", len(d.Notes))
		if nopen {
			lbl = "收起说明"
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Margin(4, 0, 0, 0).Children(func() {
			a.cosAgentDigestToggle(c, s, p, keyPrefix+"-notes", lbl, exp, it.ID)
		})
		if nopen {
			for _, note := range d.Notes {
				ui.Text(c, note).FontSize(textXs).TextColor(p.MutedForeground).
					Margin(1, 0, 0, 0).MaxLines(6).Wrap()
			}
		}
	}
	// 通知原文：默认折叠；始终保留完整原文（含未来新增字段），供核对。
	rawOpen := exp[keyPrefix+"-raw"]
	rawLbl := "查看通知原文"
	if rawOpen {
		rawLbl = "收起通知原文"
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Margin(4, 0, 0, 0).Children(func() {
		a.cosAgentDigestToggle(c, s, p, keyPrefix+"-raw", rawLbl, exp, it.ID)
	})
	if rawOpen {
		ui.Text(c, it.Text).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).
			Margin(2, 0, 0, 0).Wrap()
	}
}
