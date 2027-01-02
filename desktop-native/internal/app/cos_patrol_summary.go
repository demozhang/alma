package app

// 巡检页 AI 摘要结构化呈现（巡检去文字墙）：
// 模型规划器返回的是 Markdown 报告（章节标题 + **标签**：说明 + 编号条目 + 依据/影响），
// 直接整段 Markdown 渲染会变成一屏文字墙。这里先把正文解析成「章节 / 事实 / 条目 / 表格」
// 四种块，再按卡片、胶囊、键值行画；解析不出的普通短句仍原样显示，不丢信息。

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosPatrolSummaryBlock struct {
	Kind   string // section | kv | items | table | text
	Label  string
	Text   string
	Items  []cosPatrolSummaryItem
	Header []string
	Rows   [][]string
}

type cosPatrolSummaryItem struct {
	Index int
	Title string
	Parts []cosPatrolSummaryPart
}

type cosPatrolSummaryPart struct {
	Label string
	Text  string
}

var (
	cosPatrolMDHeadingRe  = regexp.MustCompile(`^#{1,6}\s*(.+?)\s*#*$`)
	cosPatrolMDHRRe       = regexp.MustCompile(`^(?:-{3,}|\*{3,}|_{3,})\s*$`)
	cosPatrolMDBoldKVRe   = regexp.MustCompile(`^\*\*(.+?)\*\*\s*[：:]\s*(.+)$`)
	cosPatrolMDBoldOnlyRe = regexp.MustCompile(`^\*\*(.+?)\*\*\s*[：:]?\s*$`)
	cosPatrolMDNumRe      = regexp.MustCompile(`^(\d+)[.、．)]\s+(.*)$`)
	cosPatrolMDBulletRe   = regexp.MustCompile(`^[-*•]\s+(.*)$`)
	cosPatrolMDItemTitle  = regexp.MustCompile(`^\*\*(.+?)\*\*\s*[：:]?\s*(.*)$`)
	cosPatrolMDNumTitle   = regexp.MustCompile(`^(\d+)[.、．)]\s*(.+)$`)
	cosPatrolMDPartRe     = regexp.MustCompile(`^([\p{Han}A-Za-z]{2,6})\s*[：:]\s*(.+)$`)
	cosPatrolMDTableSepRe = regexp.MustCompile(`^:?-{2,}:?$`)
	cosPatrolMDLinkRe     = regexp.MustCompile(`\[([^\]]+)\]\(([^)]+)\)`)
)

// cosPatrolSummaryParse 把模型返回的 Markdown 报告解析成结构化块。
// 支持：## 章节、**标签**：说明（事实卡）、编号/圆点条目（标题 + 依据/影响子行）、
// Markdown 表格、普通段落。无法识别为结构时降级为 text 块（原文不改义）。
func cosPatrolSummaryParse(md string) []cosPatrolSummaryBlock {
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	out := make([]cosPatrolSummaryBlock, 0, 8)
	var items *cosPatrolSummaryBlock
	itemIdx := -1
	var itemLines []string
	var para []string

	flushPara := func() {
		if len(para) == 0 {
			return
		}
		joined := cosPatrolCleanInline(strings.Join(para, " "))
		para = para[:0]
		if joined != "" {
			out = append(out, cosPatrolSummaryBlock{Kind: "text", Text: joined})
		}
	}
	flushItem := func() {
		if items != nil && itemIdx >= 0 && itemIdx < len(items.Items) {
			items.Items[itemIdx].Parts = append(items.Items[itemIdx].Parts, cosPatrolItemParts(itemLines)...)
		}
		itemLines = itemLines[:0]
		itemIdx = -1
	}
	flushItems := func() {
		flushItem()
		if items != nil {
			if len(items.Items) > 0 {
				out = append(out, *items)
			}
			items = nil
		}
	}
	startItem := func(idx int, title, body string) {
		flushPara()
		if items == nil {
			items = &cosPatrolSummaryBlock{Kind: "items"}
		}
		flushItem()
		items.Items = append(items.Items, cosPatrolSummaryItem{Index: idx, Title: title})
		itemIdx = len(items.Items) - 1
		if s := strings.TrimSpace(body); s != "" {
			itemLines = append(itemLines, s)
		}
	}

	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			flushItem()
			flushPara()
			continue
		}
		if cosPatrolMDHRRe.MatchString(line) {
			flushItem()
			flushPara()
			continue
		}
		if strings.HasPrefix(line, "|") {
			flushItems()
			flushPara()
			var rows [][]string
			for ; i < len(lines); i++ {
				rowLine := strings.TrimSpace(lines[i])
				if !strings.HasPrefix(rowLine, "|") {
					i--
					break
				}
				cells := cosPatrolMDTableRow(rowLine)
				if len(cells) == 0 {
					continue
				}
				sep := true
				for _, cell := range cells {
					if !cosPatrolMDTableSepRe.MatchString(cell) {
						sep = false
						break
					}
				}
				if sep {
					continue
				}
				rows = append(rows, cells)
			}
			if len(rows) > 0 {
				out = append(out, cosPatrolSummaryBlock{Kind: "table", Header: rows[0], Rows: rows[1:]})
			}
			continue
		}
		if strings.HasPrefix(line, "#") {
			if m := cosPatrolMDHeadingRe.FindStringSubmatch(line); m != nil {
				flushItems()
				flushPara()
				if label := cosPatrolCleanInline(m[1]); label != "" {
					out = append(out, cosPatrolSummaryBlock{Kind: "section", Label: label})
				}
				continue
			}
		}
		if m := cosPatrolMDBoldKVRe.FindStringSubmatch(line); m != nil {
			flushItems()
			flushPara()
			out = append(out, cosPatrolSummaryBlock{
				Kind: "kv", Label: cosPatrolCleanInline(m[1]), Text: cosPatrolCleanInline(m[2]),
			})
			continue
		}
		if m := cosPatrolMDBoldOnlyRe.FindStringSubmatch(line); m != nil {
			inner := strings.TrimRight(strings.TrimSpace(m[1]), "：:")
			// 加粗的编号标题（**1. 先核对运力数据…**）→ 新条目；其余纯加粗行当章节标题。
			if nm := cosPatrolMDNumTitle.FindStringSubmatch(inner); nm != nil {
				idx, _ := strconv.Atoi(nm[1])
				startItem(idx, cosPatrolCleanInline(nm[2]), "")
				continue
			}
			flushItems()
			flushPara()
			if inner != "" {
				out = append(out, cosPatrolSummaryBlock{Kind: "section", Label: cosPatrolCleanInline(inner)})
			}
			continue
		}
		if m := cosPatrolMDNumRe.FindStringSubmatch(line); m != nil {
			idx, _ := strconv.Atoi(m[1])
			title, body := cosPatrolSplitItemContent(m[2])
			startItem(idx, title, body)
			continue
		}
		if m := cosPatrolMDBulletRe.FindStringSubmatch(line); m != nil {
			idx := 1
			if items != nil {
				idx = len(items.Items) + 1
			}
			title, body := cosPatrolSplitItemContent(m[1])
			startItem(idx, title, body)
			continue
		}
		if items != nil && itemIdx >= 0 {
			itemLines = append(itemLines, line)
			continue
		}
		para = append(para, line)
	}
	flushItems()
	flushPara()
	return out
}

// cosPatrolCleanInline 去掉行内 Markdown 标记（**粗体**、反引号、[文字](链接)），
// 展示层只留人话文字；模型返回的标记符号不应原样出现在主视图。
func cosPatrolCleanInline(s string) string {
	s = strings.TrimSpace(s)
	s = cosPatrolMDLinkRe.ReplaceAllString(s, "$1")
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "__", "")
	s = strings.ReplaceAll(s, "`", "")
	return strings.TrimSpace(s)
}

func cosPatrolMDTableRow(line string) []string {
	s := strings.TrimSpace(line)
	s = strings.TrimPrefix(s, "|")
	s = strings.TrimSuffix(s, "|")
	if strings.TrimSpace(s) == "" {
		return nil
	}
	raw := strings.Split(s, "|")
	out := make([]string, 0, len(raw))
	for _, r := range raw {
		out = append(out, cosPatrolCleanInline(r))
	}
	return out
}

// cosPatrolSplitItemContent 拆条目「**短标题**：正文」/「短标题：正文」；
// 标题过长或带句读时整段当正文，不硬拆。
func cosPatrolSplitItemContent(content string) (title, body string) {
	content = strings.TrimSpace(content)
	if m := cosPatrolMDItemTitle.FindStringSubmatch(content); m != nil {
		return cosPatrolCleanInline(m[1]), cosPatrolCleanInline(m[2])
	}
	if i := strings.IndexAny(content, "：:"); i > 0 {
		head := strings.TrimSpace(content[:i])
		rest := content[i:]
		_, size := utf8.DecodeRuneInString(rest)
		if len([]rune(head)) <= 24 && !strings.ContainsAny(head, "。；;，,、") {
			return cosPatrolCleanInline(head), cosPatrolCleanInline(rest[size:])
		}
	}
	return "", cosPatrolCleanInline(content)
}

// cosPatrolItemParts 把条目正文行拆成「标签：正文」子行（依据/影响等），
// 连续无标签行合并成一段。
func cosPatrolItemParts(lines []string) []cosPatrolSummaryPart {
	parts := make([]cosPatrolSummaryPart, 0, len(lines))
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if m := cosPatrolMDPartRe.FindStringSubmatch(line); m != nil {
			parts = append(parts, cosPatrolSummaryPart{Label: m[1], Text: cosPatrolCleanInline(m[2])})
			continue
		}
		txt := cosPatrolCleanInline(line)
		if n := len(parts); n > 0 && parts[n-1].Label == "" {
			if parts[n-1].Text != "" && txt != "" {
				parts[n-1].Text += " " + txt
			} else {
				parts[n-1].Text += txt
			}
			continue
		}
		parts = append(parts, cosPatrolSummaryPart{Text: txt})
	}
	return parts
}

var cosPatrolFactTokenRe = regexp.MustCompile(`^([^\d，。；、：:,]{1,14}?)\s*(\d+(?:\.\d+)?\s*(?:单|件|台|元|条|张|辆|笔|人|%|个|趟|次|分钟|小时|秒|天)?)$`)

// cosPatrolFactChips 把「全天 275 单，其中待发车 146 单、在途 2 单…」这类事实句拆成
// 指标胶囊；只要有一段不是「标签 + 数字」就返回 nil（整句按原文显示，不丢信息）。
func cosPatrolFactChips(text string) []string {
	s := strings.TrimSpace(text)
	if s == "" {
		return nil
	}
	fields := strings.FieldsFunc(s, func(r rune) bool {
		switch r {
		case '，', '、', '；', ';', ',', '。', '（', '）', '(', ')', '：':
			return true
		}
		return false
	})
	chips := make([]string, 0, len(fields))
	for _, f := range fields {
		f = strings.TrimSpace(f)
		for _, prefix := range []string{"其中", "另外", "且"} {
			f = strings.TrimPrefix(f, prefix)
		}
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if !cosPatrolFactTokenRe.MatchString(f) {
			return nil
		}
		chips = append(chips, f)
	}
	if len(chips) < 2 {
		return nil
	}
	return chips
}

// cosPatrolSummaryView 逐块渲染 AI 摘要正文：章节条 / 事实卡（可芯片化）/ 条目卡 / 表格 / 段落。
func cosPatrolSummaryView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosPatrolState, planID string, blocks []cosPatrolSummaryBlock) {
	for _, b := range blocks {
		switch b.Kind {
		case "section":
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(10, 0, 2, 0).Children(func() {
				ui.Box(c).Width(3).Height(12).Radius(1.5).Background(p.MutedForeground.Alpha(0.45)).Shrink(0)
				ui.Text(c, b.Label).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
			})
		case "kv":
			cosPatrolSummaryFactView(c, s, p, st, planID, b.Label, b.Text)
		case "items":
			for _, it := range b.Items {
				cosPatrolSummaryItemView(c, s, p, st, planID, it)
			}
		case "table":
			cosPatrolSummaryTableView(c, p, b.Header, b.Rows)
		default:
			if strings.TrimSpace(b.Text) != "" {
				ui.Text(c, b.Text).FontSize(textSm).TextColor(p.Foreground).Margin(5, 0, 0, 0).Wrap()
			}
		}
	}
}

func cosPatrolSummaryFactView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosPatrolState, planID, label, text string) {
	key := planID + "|kv|" + label
	open := st != nil && st.planOpen != nil && st.planOpen[key]
	chips := cosPatrolFactChips(text)
	long := len(chips) == 0 && len([]rune(text)) > 56
	ui.Column(c).FillWidth().Padding(7, 8).Radius(radiusXs).Background(p.Muted.Alpha(0.28)).Margin(4, 0, 0, 0).Children(func() {
		ui.Text(c, label).FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Wrap()
		if len(chips) > 0 {
			ui.Row(c).FillWidth().Wrap().Gap(4).Margin(3, 0, 0, 0).Children(func() {
				for _, chip := range chips {
					cosOrcaPill(c, p, chip, "default")
				}
			})
			return
		}
		if long && !open {
			ui.Text(c, text).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).MaxLines(3).Ellipsis("…").Wrap()
		} else {
			ui.Text(c, text).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
		}
		if long {
			btn := "展开"
			if open {
				btn = "收起"
			}
			if mgBtn(c.Key(s.key("patrol-sum-"+key)), p, btnOpt{V: btnGhost, Sm: true, Label: btn}).Shrink(0).AlignSelf(ui.Start).Margin(2, 0, 0, 0).Clicked() {
				if st.planOpen == nil {
					st.planOpen = map[string]bool{}
				}
				if open {
					delete(st.planOpen, key)
				} else {
					st.planOpen[key] = true
				}
			}
		}
	})
}

func cosPatrolSummaryItemView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosPatrolState, planID string, it cosPatrolSummaryItem) {
	key := fmt.Sprintf("%s|item|%d", planID, it.Index)
	open := st != nil && st.planOpen != nil && st.planOpen[key]
	total := 0
	for _, part := range it.Parts {
		total += len([]rune(part.Text))
	}
	long := total > 48
	ui.Column(c).FillWidth().Padding(8, 9).Radius(radiusSm).Border(1, p.Border.Alpha(0.75)).Background(p.Card).Margin(4, 0, 0, 0).Children(func() {
		if strings.TrimSpace(it.Title) != "" || it.Index > 0 {
			ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Children(func() {
				if it.Index > 0 {
					ui.Text(c, strconv.Itoa(it.Index)).FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).
						Padding(1, 5).Radius(4).Background(p.Muted.Alpha(0.6)).Shrink(0)
				}
				if t := strings.TrimSpace(it.Title); t != "" {
					ui.Text(c, t).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
				}
			})
		}
		for _, part := range it.Parts {
			part := part
			if part.Label != "" {
				ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Margin(4, 0, 0, 0).Children(func() {
					ui.Text(c, part.Label).FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).
						Padding(1, 5).Radius(4).Background(p.Muted.Alpha(0.55)).Shrink(0)
					if long && !open {
						ui.Text(c, part.Text).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(2).Ellipsis("…").Wrap()
					} else {
						ui.Text(c, part.Text).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
					}
				})
				continue
			}
			if long && !open {
				ui.Text(c, part.Text).FontSize(textXs).TextColor(p.Foreground).Margin(4, 0, 0, 0).MaxLines(2).Ellipsis("…").Wrap()
			} else {
				ui.Text(c, part.Text).FontSize(textXs).TextColor(p.Foreground).Margin(4, 0, 0, 0).Wrap()
			}
		}
		if long {
			btn := "展开"
			if open {
				btn = "收起"
			}
			if mgBtn(c.Key(s.key("patrol-sum-"+key)), p, btnOpt{V: btnGhost, Sm: true, Label: btn}).Shrink(0).AlignSelf(ui.Start).Margin(2, 0, 0, 0).Clicked() {
				if st.planOpen == nil {
					st.planOpen = map[string]bool{}
				}
				if open {
					delete(st.planOpen, key)
				} else {
					st.planOpen[key] = true
				}
			}
		}
	})
}

func cosPatrolSummaryTableView(c *ui.Context, p *theme.Palette, header []string, rows [][]string) {
	ui.Column(c).FillWidth().Margin(4, 0, 0, 0).Radius(radiusXs).Border(1, p.Border.Alpha(0.75)).Background(p.Card).Children(func() {
		if len(header) > 0 {
			ui.Row(c).FillWidth().Padding(5, 7).Gap(8).Background(p.Muted.Alpha(0.35)).Children(func() {
				for _, h := range header {
					ui.Text(c, h).FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
				}
			})
		}
		for _, row := range rows {
			row := row
			ui.Row(c).FillWidth().AlignItems(ui.Start).Padding(5, 7).Gap(8).
				BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.45)).Children(func() {
				for _, cell := range row {
					ui.Text(c, cell).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
				}
			})
		}
	})
}

// cosPatrolMetaItem 巡检卡头部的键值格（时间/业务日/耗时/触发）。
type cosPatrolMetaItem struct {
	Label string
	Value string
}

// cosPatrolMetaGrid 键值格条：长串 meta 改成可扫读的小格，窄栏自动换行。
func cosPatrolMetaGrid(c *ui.Context, p *theme.Palette, items []cosPatrolMetaItem) {
	if len(items) == 0 {
		return
	}
	ui.Row(c).FillWidth().Wrap().Gap(6).Margin(6, 0, 0, 0).Children(func() {
		for _, it := range items {
			it := it
			ui.Column(c).Padding(4, 7).Radius(radiusXs).Background(p.Muted.Alpha(0.3)).Gap(1).Shrink(0).Children(func() {
				ui.Text(c, it.Label).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				ui.Text(c, it.Value).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			})
		}
	})
}
