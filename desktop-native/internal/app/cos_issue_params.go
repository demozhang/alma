package app

// 问题单「关键参数」：把规则样例/生命周期原因里的关键数字抽成小标签，卡片不再用整段
// 解释文字。只做确定性解析（正则/规则条件），解析不到就不显示，不编造。

import (
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosIssueParam struct {
	Label string
	Value string
	Tone  string // "" / "warn" / "danger"
}

var (
	cosReIssuePlanned   = regexp.MustCompile(`计划\s*(\d+)\s*件`)
	cosReIssuePicked    = regexp.MustCompile(`已拣\s*(\d+)\s*件`)
	cosReIssueShipped   = regexp.MustCompile(`已发\s*(\d+)\s*件`)
	cosReIssueShort     = regexp.MustCompile(`尚差\s*(\d+)\s*件`)
	cosReIssueBatches   = regexp.MustCompile(`(\d+)\s*个发货批次`)
	cosReIssueShortPick = regexp.MustCompile(`少拣\s*(\d+)\s*件`)
	cosReIssueShould    = regexp.MustCompile(`应拣\s*(\d+)\s*/\s*实拣\s*(\d+)`)
	cosReIssueManual    = regexp.MustCompile(`待人工处理\s*(\d+)\s*件`)
	cosReIssueExcQty    = regexp.MustCompile(`[：:]\s*(\d+)\s*件`)
	cosReIssueDelivery  = regexp.MustCompile(`送货\s*(\d+)`)
	cosReIssueSysOrder  = regexp.MustCompile(`系统下单\s*(\d+)`)
	cosReIssueDiff      = regexp.MustCompile(`差异\s*([+-]?\d+)`)
	cosReIssueMissing   = regexp.MustCompile(`缺[：:]\s*(.+)$`)
	cosReIssueMissing2  = regexp.MustCompile(`缺\s+([^（(\s]+)`)
	cosReIssueAgeDays   = regexp.MustCompile(`(?:超|超过)\s*(\d+)\s*天`)
)

func cosParamFromRe(re *regexp.Regexp, s string) string {
	m := re.FindStringSubmatch(s)
	if len(m) > 1 {
		return strings.TrimSpace(m[1])
	}
	return ""
}

// cosPrimaryRuleCode 从规则文本取最先出现的完整 R 号（兼容「R10/R11」「R4/备货」）。
func cosPrimaryRuleCode(rule string) string {
	rule = strings.TrimSpace(rule)
	if rule == "" {
		return ""
	}
	if _, ok := cosWorkRuleActionHints[rule]; ok {
		return rule
	}
	bestPos, bestCode := -1, ""
	for code := range cosWorkRuleActionHints {
		i := cosRuleCodeAt(rule, code)
		if i < 0 {
			continue
		}
		if bestPos < 0 || i < bestPos || (i == bestPos && len(code) > len(bestCode)) {
			bestPos, bestCode = i, code
		}
	}
	return bestCode
}

// cosRuleHasFlow R4/R9/R10/R11 默认绑定了流程（r4_sign_chase / r9_picked_diff_chase /
// r10_partial_ship / r11_sign_exception）；只有这些规则给「去流程看板」入口。
func cosRuleHasFlow(rule string) bool {
	switch cosPrimaryRuleCode(rule) {
	case "R4", "R9", "R10", "R11":
		return true
	}
	return false
}

// cosIssueParamsOf 规则样例/断点原因 → 关键参数标签（只解析文本里明确出现的数字与条件）。
// 例：R10「计划 1 件，已拣 1 件，已发 0 件，尚差 1 件」→ 计划/已拣/已发/尚差/批次。
func cosIssueParamsOf(rule, reason, status string) []cosIssueParam {
	code := cosPrimaryRuleCode(rule)
	r := strings.TrimSpace(reason)
	s := strings.TrimSpace(status)
	var out []cosIssueParam
	add := func(label, value, tone string) {
		if v := strings.TrimSpace(value); v != "" {
			out = append(out, cosIssueParam{Label: label, Value: v, Tone: tone})
		}
	}
	switch code {
	case "R10":
		planned := cosParamFromRe(cosReIssuePlanned, r)
		picked := cosParamFromRe(cosReIssuePicked, r)
		shipped := cosParamFromRe(cosReIssueShipped, r)
		short := cosParamFromRe(cosReIssueShort, r)
		if planned != "" {
			add("计划", planned+" 件", "")
		}
		if picked != "" {
			add("已拣", picked+" 件", "")
		}
		if shipped != "" {
			tone := ""
			if shipped == "0" {
				tone = "warn"
			}
			add("已发", shipped+" 件", tone)
		}
		if short != "" {
			tone := "warn"
			if short != "0" {
				tone = "danger"
			}
			add("尚差", short+" 件", tone)
		}
		if batches := cosParamFromRe(cosReIssueBatches, r); batches != "" {
			add("发货批次", batches+" 个", "")
		}
	case "R9":
		if m := cosReIssueShould.FindStringSubmatch(r); len(m) == 3 {
			add("应拣", m[1]+" 件", "")
			tone := ""
			if m[2] == "0" {
				tone = "danger"
			}
			add("实拣", m[2]+" 件", tone)
		}
		if short := cosParamFromRe(cosReIssueShortPick, r); short != "" {
			add("少拣", short+" 件", "danger")
		}
		if manual := cosParamFromRe(cosReIssueManual, r); manual != "" {
			add("待人工", manual+" 件", "warn")
		}
	case "R11":
		if q := cosParamFromRe(cosReIssueExcQty, r); q != "" {
			add("异常件数", q+" 件", "danger")
		}
	case "R15":
		src := r
		if cosReIssueDelivery.FindString(src) == "" {
			src = s
		}
		if v := cosParamFromRe(cosReIssueDelivery, src); v != "" {
			add("送货", v, "")
		}
		if v := cosParamFromRe(cosReIssueSysOrder, src); v != "" {
			add("系统下单", v, "")
		}
		if v := cosParamFromRe(cosReIssueDiff, src); v != "" {
			tone := "danger"
			if strings.TrimSpace(v) == "0" {
				tone = ""
			}
			add("差异", v, tone)
		}
	case "R14":
		field := ""
		if m := cosReIssueMissing.FindStringSubmatch(s); len(m) > 1 {
			field = strings.TrimSpace(m[1])
		}
		if field == "" {
			if m := cosReIssueMissing2.FindStringSubmatch(r); len(m) > 1 {
				field = strings.TrimSpace(m[1])
			}
		}
		if field != "" {
			add("缺失字段", field, "warn")
		}
	case "R2":
		add("应收", "0", "danger")
	case "R7":
		add("超期", "超 15 天", "warn")
	case "R4":
		add("超期", "超 30 天未签收", "warn")
	case "R3":
		add("超期", "超 3 天未拣配", "warn")
	case "R1":
		add("问题", "源端已无/过期", "danger")
	case "R5":
		add("问题", "缺客户名", "warn")
	case "R8":
		add("问题", "父单明细状态不一致", "warn")
	}
	if len(out) == 0 {
		// 未知规则：只提取文本里明确出现的「超 N 天」/「：N 件」/「缺：字段」。
		if age := cosParamFromRe(cosReIssueAgeDays, r); age != "" {
			add("超期", age+" 天", "warn")
		}
		if m := cosReIssueMissing.FindStringSubmatch(s); len(m) > 1 {
			add("缺失字段", strings.TrimSpace(m[1]), "warn")
		}
		if q := cosParamFromRe(cosReIssueExcQty, r); q != "" {
			add("数量", q+" 件", "")
		}
	}
	return out
}

// cosIssueParamChips 关键参数标签行（一行放不下自动换行）。
func cosIssueParamChips(c *ui.Context, p *theme.Palette, params []cosIssueParam) {
	if len(params) == 0 {
		return
	}
	ui.Row(c).FillWidth().Wrap().Gap(4).Margin(2, 0, 0, 0).Children(func() {
		for _, pr := range params {
			ink := p.MutedForeground
			switch pr.Tone {
			case "danger":
				ink = p.Destructive
			case "warn":
				ink = cvIndAmber(p)
			}
			g2Badge(c, strings.TrimSpace(pr.Label+" "+pr.Value), ink, ui.Color{}, p.Border)
		}
	})
}
