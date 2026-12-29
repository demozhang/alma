package app

// 全系统列表页统一筛选件（2026-12-29 派单「列表页模糊搜索 + 日期/时间筛选」共用底座）：
//   cosMatchText        模糊搜索纯函数（大小写不敏感、多词 AND、trim）
//   cosDateRangePresets 日期范围预设（今天/昨天/近 7 天/近 30 天/自定义）
//   cosDateRangeResolve 按预设 key 与「今天」算起止（闭区间，纯函数）
//   cosDayPresets/cosDayResolve 单日口径（只有 day 参数的后端用：今天/昨天/自定义）
//   cosListFilterState  各页筛选状态（搜索词 + 日期预设/起止）
//   cosListSearchInput  搜索框（label + placeholder + 值 + onInput 回调）
//   cosDateRangeBar     起止日期输入 + 预设按钮（回调式）
//
// 接线纪律：后端真实存在的 query 参数走请求；不存在的做前端本地过滤并在 UI 标注
// 「仅当前页本地过滤」；未知值中文兜底；技术原文只进默认收起的「技术详情」。
// 日期格式一律「2026-12-29」这种可读样式；主文案不露 YYYY-MM-DD 之类的技术写法。

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ---- 模糊搜索 ----

// cosMatchText 多词 AND 模糊匹配：q 按空白分词，每个词（大小写不敏感）都要命中
// 至少一个 hay（hay 先 trim/小写再子串匹配）；q 空白 = 全命中。纯函数（测试靶）。
func cosMatchText(q string, hay ...string) bool {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(q)))
	if len(fields) == 0 {
		return true
	}
	lows := make([]string, 0, len(hay))
	for _, h := range hay {
		lows = append(lows, strings.ToLower(strings.TrimSpace(h)))
	}
	for _, term := range fields {
		found := false
		for _, h := range lows {
			if strings.Contains(h, term) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// ---- 日期预设（纯函数） ----

const (
	cosDatePresetToday     = "today"
	cosDatePresetYesterday = "yesterday"
	cosDatePresetLast7     = "last7"
	cosDatePresetLast30    = "last30"
	cosDatePresetCustom    = "custom"
)

type cosDatePreset struct {
	Key   string
	Label string
}

// cosDateRangePresets 范围口径预设（date_from/date_to 参数的页面用）。
func cosDateRangePresets() []cosDatePreset {
	return []cosDatePreset{
		{cosDatePresetToday, "今天"},
		{cosDatePresetYesterday, "昨天"},
		{cosDatePresetLast7, "近 7 天"},
		{cosDatePresetLast30, "近 30 天"},
		{cosDatePresetCustom, "自定义"},
	}
}

// cosDayPresets 单日口径预设（只有 day 参数的页面用）。
func cosDayPresets() []cosDatePreset {
	return []cosDatePreset{
		{cosDatePresetToday, "今天"},
		{cosDatePresetYesterday, "昨天"},
		{cosDatePresetCustom, "自定义"},
	}
}

// cosDateRangeResolve 按预设 key 与「今天」（todayISO，2026-12-29 样式）算起止闭区间。
// 今天/昨天：起==止；近 7 天=含今天往回 7 天；近 30 天=含今天往回 30 天。
// 自定义/未知 key 或今天格式不对 → 空起止。纯函数（测试靶）。
func cosDateRangeResolve(key, todayISO string) (string, string) {
	t, err := time.Parse("2006-01-02", strings.TrimSpace(todayISO))
	if err != nil {
		return "", ""
	}
	one := func(days int) string { return t.AddDate(0, 0, days).Format("2006-01-02") }
	switch key {
	case cosDatePresetToday:
		return one(0), one(0)
	case cosDatePresetYesterday:
		return one(-1), one(-1)
	case cosDatePresetLast7:
		return one(-6), one(0)
	case cosDatePresetLast30:
		return one(-29), one(0)
	}
	return "", ""
}

// cosDayResolve 预设对应的单日（只有 day 参数的页面用）；未知 key/今天格式不对 → ""。
func cosDayResolve(key, todayISO string) string {
	from, to := cosDateRangeResolve(key, todayISO)
	if from == "" || to == "" {
		return ""
	}
	return from // 今天/昨天起止相等；范围预设不走这里
}

// cosDateIsValid 严格 2026-12-29 样式才算有效（后端 day/date_from/date_to 都吃这个格式）。
func cosDateIsValid(s string) bool {
	_, err := time.Parse("2006-01-02", strings.TrimSpace(s))
	return err == nil
}

// ---- 筛选状态 ----

// cosListFilterState 页面级筛选状态（各页内嵌或组合使用）。
type cosListFilterState struct {
	Search     string // 关键词（本地过滤或后端 q 参数）
	DatePreset string // 预设 key（""=未选）
	DateFrom   string // 起（""=不限）
	DateTo     string // 止（""=不限）
}

func (st *cosListFilterState) cosListClear() {
	st.Search, st.DatePreset, st.DateFrom, st.DateTo = "", "", "", ""
}

func (st *cosListFilterState) cosListActive() bool {
	return strings.TrimSpace(st.Search) != "" || st.DatePreset != "" ||
		strings.TrimSpace(st.DateFrom) != "" || strings.TrimSpace(st.DateTo) != ""
}

// cosListFilterDay 单日页面取当前生效的日期（预设解析或手输的起日；""=没选）。
func (st *cosListFilterState) cosListFilterDay() string {
	if st.DatePreset != "" && st.DatePreset != cosDatePresetCustom {
		return cosDayResolve(st.DatePreset, cosOpsToday())
	}
	if cosDateIsValid(st.DateFrom) {
		return strings.TrimSpace(st.DateFrom)
	}
	return ""
}

// ---- 文本变化探测（输入框 onInput 回调的底座） ----

var cosListTextPrev = map[*string]string{}

// cosListSyncPrev 外部直接改值（预设点击等）后同步探测基线，避免下一次渲染误报「变化」。
func cosListSyncPrev(v *string) { cosListTextPrev[v] = *v }

// ---- UI 件 ----

// cosPresetChip 预设按钮 chip（圆角小按钮，选中=Primary 浅底）；返回是否被点击。
func cosPresetChip(c *ui.Context, p *theme.Palette, key, label string, active bool) bool {
	b := ui.ButtonBase(c.Key(key)).Shrink(0).Radius(999).Padding(3.25, 9.75).
		AlignItems(ui.Center).Label(label)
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
		ui.Text(c, label).FontSize(textXs).TextColor(ink).MaxLines(1)
	})
	return b.Clicked()
}

// cosListSearchInput 搜索框：可选 label 文本 + 输入框；值变化时调 onInput 一次。
// 值绑定 *value（即时模式，边打边生效）；onInput 里做重载/重算。
func cosListSearchInput(c *ui.Context, p *theme.Palette, keyPrefix, label, placeholder string, value *string, onInput func()) {
	prev, seen := cosListTextPrev[value]
	if label != "" {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, label).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			ui.TextInput(c.Key(keyPrefix+"-search"), value).Grow(1).MinWidth(0).Placeholder(placeholder)
		})
	} else {
		ui.TextInput(c.Key(keyPrefix+"-search"), value).Grow(1).MinWidth(0).Placeholder(placeholder)
	}
	if !seen || prev != *value {
		cosListTextPrev[value] = *value
		if seen && onInput != nil {
			onInput()
		}
	}
}

// cosDateRangeBar 日期筛选条：预设按钮 + 起止日期输入。预设点击或日期输入变化时调 onChange。
// 范围页面传 cosDateRangePresets()；单日页面传 cosDayPresets()（只显示起日输入、预设解析成单日）。
// 输入非法日期：保留原样但 onChange 不触发后端（页面按 cosDateIsValid 把关），并给一行人话提示。
func cosDateRangeBar(c *ui.Context, p *theme.Palette, keyPrefix string, st *cosListFilterState, presets []cosDatePreset, onChange func()) {
	changed := false
	ui.Row(c).FillWidth().Wrap().Gap(4).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "日期").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		for _, pr := range presets {
			if cosPresetChip(c, p, keyPrefix+"-date-"+pr.Key, pr.Label, st.DatePreset == pr.Key) &&
				st.DatePreset != pr.Key {
				st.DatePreset = pr.Key
				if pr.Key != cosDatePresetCustom {
					st.DateFrom, st.DateTo = cosDateRangeResolve(pr.Key, cosOpsToday())
					cosListSyncPrev(&st.DateFrom)
					cosListSyncPrev(&st.DateTo)
				}
				changed = true
			}
		}
		// 起日输入
		fromPrev, fromSeen := cosListTextPrev[&st.DateFrom]
		ui.Box(c).Width(128).Shrink(0).Children(func() {
			ui.TextInput(c.Key(keyPrefix+"-date-from"), &st.DateFrom).Placeholder("起 如 2026-12-29")
		})
		if fromSeen && fromPrev != st.DateFrom {
			cosListTextPrev[&st.DateFrom] = st.DateFrom
			if strings.TrimSpace(st.DateFrom) != "" {
				st.DatePreset = cosDatePresetCustom
			}
			changed = true
		}
		// 止日输入（单日口径不显示）
		if len(presets) > 3 {
			toPrev, toSeen := cosListTextPrev[&st.DateTo]
			ui.Box(c).Width(128).Shrink(0).Children(func() {
				ui.TextInput(c.Key(keyPrefix+"-date-to"), &st.DateTo).Placeholder("止 如 2026-12-29")
			})
			if toSeen && toPrev != st.DateTo {
				cosListTextPrev[&st.DateTo] = st.DateTo
				if strings.TrimSpace(st.DateTo) != "" {
					st.DatePreset = cosDatePresetCustom
				}
				changed = true
			}
		}
	})
	// 非法日期人话提示（不打断输入）
	if from := strings.TrimSpace(st.DateFrom); from != "" && !cosDateIsValid(from) {
		ui.Text(c, "起始日期样式不对，请照 2026-12-29 填写（不改不会生效）").
			FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
	} else if to := strings.TrimSpace(st.DateTo); to != "" && !cosDateIsValid(to) {
		ui.Text(c, "截止日期样式不对，请照 2026-12-29 填写（不改不会生效）").
			FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
	}
	if changed && onChange != nil {
		onChange()
	}
}

// cosClearFiltersLink 「清空筛选」文字按钮（有筛选时显示）；点击清空并回调。
func cosClearFiltersLink(c *ui.Context, p *theme.Palette, key string, st *cosListFilterState, onClear func()) {
	if !st.cosListActive() {
		return
	}
	b := ui.ButtonBase(c.Key(key)).Shrink(0).Label("清空筛选")
	b.Children(func() {
		ui.Text(c, "清空筛选").FontSize(textXs).TextColor(p.Primary).MaxLines(1)
	})
	if b.Clicked() {
		st.cosListClear()
		cosListSyncPrev(&st.Search)
		cosListSyncPrev(&st.DateFrom)
		cosListSyncPrev(&st.DateTo)
		if onClear != nil {
			onClear()
		}
	}
}

// cosLocalFilterNote 「仅当前页本地过滤」标注（后端没有该筛选参数时如实标注，不编）。
func cosLocalFilterNote(c *ui.Context, p *theme.Palette, text string) {
	ui.Text(c, text).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
}
