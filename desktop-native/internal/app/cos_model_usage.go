package app

// 模型用量（GET /model/usage?days=7）中文展示。
//
// 后端新口径（2026-12-31 起）：
//   days[] 每项：day/calls/prompt/completion/total/estimated_calls/
//     unknown_estimated_calls/latency_calls/latency_ms_sum/latency_ms_avg/by[]
//   by[] 每项：purpose/model/calls/prompt/completion/total/estimated_calls/
//     latency_calls/latency_ms_sum/latency_ms_avg
//   estimated：true=上游未给用量按字符估算，false=上游真实用量，
//     NULL=历史/未知（旧行全部计入 unknown_estimated_calls）。
//   latency_ms_avg 无有效调用（0 次）时为 null，显示「—」。
//
// 旧版后端没有 estimated/unknown/latency 字段或 by[] 缺 token 字段时，缺失项
// 一律显示「—」，不补 0、不算假平均；连 days 数组都没有的更早响应退回旧的
// 通用中文摘要（cosMapLines），保证既有页面测试与旧服务兼容。

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

type cosUsageInt struct {
	n  int64
	ok bool
}

type cosUsageAvg struct {
	ms float64
	ok bool
}

type cosUsageByRow struct {
	purpose, model                   string
	calls, prompt, completion, total cosUsageInt
	estimated                        cosUsageInt
	latencyCalls, latencySum         cosUsageInt
	latencyAvg                       cosUsageAvg
	sources                          int
	onlyAvg                          cosUsageAvg
}

type cosUsageDayRow struct {
	day                              string
	calls, prompt, completion, total cosUsageInt
	estimated, unknown               cosUsageInt
	latencyCalls, latencySum         cosUsageInt
	latencyAvg                       cosUsageAvg
	by                               []cosUsageByRow
}

type cosUsageRouteRow struct {
	purpose, model string
	maxOutput      cosUsageInt
}

type cosUsageView struct {
	hasDays           bool
	days              []cosUsageDayRow
	usedToday, budget cosUsageInt
	today             string
	routing           []cosUsageRouteRow
}

func cosUsageIntOf(v any) cosUsageInt {
	if v == nil {
		return cosUsageInt{}
	}
	f, ok := cosHumanFloat(v)
	if !ok {
		return cosUsageInt{}
	}
	return cosUsageInt{n: int64(f), ok: true}
}

func cosUsageAvgOf(v any) cosUsageAvg {
	if v == nil {
		return cosUsageAvg{}
	}
	f, ok := cosHumanFloat(v)
	if !ok {
		return cosUsageAvg{}
	}
	return cosUsageAvg{ms: f, ok: true}
}

func cosUsageIntAdd(dst *cosUsageInt, src cosUsageInt) {
	if !src.ok {
		return
	}
	dst.n += src.n
	dst.ok = true
}

// cosUsageAvgFrom 由调用次数与总耗时算平均（毫秒）；没有有效调用时不给值。
// 只有上游直接给了均值、又缺次数/总耗时时才兜底用上游均值。
func cosUsageAvgFrom(calls, sum cosUsageInt, fallback cosUsageAvg) cosUsageAvg {
	if calls.ok {
		if calls.n <= 0 {
			return cosUsageAvg{}
		}
		if sum.ok {
			return cosUsageAvg{ms: float64(sum.n) / float64(calls.n), ok: true}
		}
	}
	return fallback
}

func cosUsageByRowOf(raw map[string]any) cosUsageByRow {
	calls := cosUsageIntOf(raw["calls"])
	latencyCalls := cosUsageIntOf(raw["latency_calls"])
	latencySum := cosUsageIntOf(raw["latency_ms_sum"])
	rawAvg := cosUsageAvgOf(raw["latency_ms_avg"])
	return cosUsageByRow{
		purpose:      cosSysStr(raw, "purpose"),
		model:        cosSysStr(raw, "model"),
		calls:        calls,
		prompt:       cosUsageIntOf(raw["prompt"]),
		completion:   cosUsageIntOf(raw["completion"]),
		total:        cosUsageIntOf(raw["total"]),
		estimated:    cosUsageIntOf(raw["estimated_calls"]),
		latencyCalls: latencyCalls,
		latencySum:   latencySum,
		latencyAvg:   cosUsageAvgFrom(latencyCalls, latencySum, rawAvg),
		sources:      1,
		onlyAvg:      rawAvg,
	}
}

func (dst *cosUsageByRow) merge(src cosUsageByRow) {
	if dst.sources == 0 {
		dst.purpose, dst.model = src.purpose, src.model
	}
	cosUsageIntAdd(&dst.calls, src.calls)
	cosUsageIntAdd(&dst.prompt, src.prompt)
	cosUsageIntAdd(&dst.completion, src.completion)
	cosUsageIntAdd(&dst.total, src.total)
	cosUsageIntAdd(&dst.estimated, src.estimated)
	cosUsageIntAdd(&dst.latencyCalls, src.latencyCalls)
	cosUsageIntAdd(&dst.latencySum, src.latencySum)
	dst.sources += src.sources
	if dst.sources == 1 {
		dst.onlyAvg = src.onlyAvg
	} else {
		// 多天合并后不能拿某一天的均值当整体均值，必须由总耗时/有效调用数算。
		dst.onlyAvg = cosUsageAvg{}
	}
}

func (dst *cosUsageByRow) finalize() {
	dst.latencyAvg = cosUsageAvgFrom(dst.latencyCalls, dst.latencySum, dst.onlyAvg)
}

func cosUsageDayRowOf(raw map[string]any) cosUsageDayRow {
	latencyCalls := cosUsageIntOf(raw["latency_calls"])
	latencySum := cosUsageIntOf(raw["latency_ms_sum"])
	rawAvg := cosUsageAvgOf(raw["latency_ms_avg"])
	d := cosUsageDayRow{
		day:          cosSysStr(raw, "day"),
		calls:        cosUsageIntOf(raw["calls"]),
		prompt:       cosUsageIntOf(raw["prompt"]),
		completion:   cosUsageIntOf(raw["completion"]),
		total:        cosUsageIntOf(raw["total"]),
		estimated:    cosUsageIntOf(raw["estimated_calls"]),
		unknown:      cosUsageIntOf(raw["unknown_estimated_calls"]),
		latencyCalls: latencyCalls,
		latencySum:   latencySum,
		latencyAvg:   cosUsageAvgFrom(latencyCalls, latencySum, rawAvg),
	}
	for _, it := range anySlice(raw["by"]) {
		if m, ok := it.(map[string]any); ok {
			d.by = append(d.by, cosUsageByRowOf(m))
		}
	}
	return d
}

func cosModelUsagePurposeRank(p string) int {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "chat", "dialog":
		return 0
	case "chat_deep":
		return 1
	case "general":
		return 2
	case "agent":
		return 3
	}
	return 4
}

func cosModelUsagePurposeLabel(p string) string {
	s := strings.TrimSpace(p)
	switch strings.ToLower(s) {
	case "chat", "dialog":
		return "对话"
	case "chat_deep":
		return "深度分析"
	case "general":
		return "通用"
	case "agent":
		return "智能体"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if lbl := cosHumanKeyLabel(s); lbl != "" {
		return lbl
	}
	return "其他用途"
}

func cosModelUsageModelLabel(m string) string {
	s := strings.TrimSpace(m)
	if s == "" {
		return "未标注模型"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if pretty := cosAskPrettyModelID(s); pretty != "" {
		return pretty
	}
	return "未标注模型"
}

func cosUsageRoutesOf(m map[string]any) []cosUsageRouteRow {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		ri, rj := cosModelUsagePurposeRank(keys[i]), cosModelUsagePurposeRank(keys[j])
		if ri != rj {
			return ri < rj
		}
		return keys[i] < keys[j]
	})
	out := make([]cosUsageRouteRow, 0, len(keys))
	for _, k := range keys {
		child := cosOpsMapOf(m[k])
		if child == nil {
			continue
		}
		out = append(out, cosUsageRouteRow{
			purpose:   cosModelUsagePurposeLabel(k),
			model:     cosModelUsageModelLabel(cosSysStr(child, "model")),
			maxOutput: cosUsageIntOf(child["max_output_tokens"]),
		})
	}
	return out
}

func cosUsageViewOf(usage map[string]any) (cosUsageView, bool) {
	var v cosUsageView
	if usage == nil {
		return v, false
	}
	if arr, ok := usage["days"].([]any); ok {
		v.hasDays = true
		for _, it := range arr {
			if m, ok := it.(map[string]any); ok {
				v.days = append(v.days, cosUsageDayRowOf(m))
			}
		}
	}
	v.usedToday = cosUsageIntOf(usage["used_today"])
	v.budget = cosUsageIntOf(usage["daily_token_budget"])
	if s, ok := usage["today"].(string); ok {
		v.today = strings.TrimSpace(s)
	}
	if rm, ok := usage["routing"].(map[string]any); ok {
		v.routing = cosUsageRoutesOf(rm)
	}
	structured := v.hasDays || v.usedToday.ok || v.budget.ok || v.today != "" || len(v.routing) > 0
	return v, structured
}

func cosUsageCountText(v cosUsageInt, unit string) string {
	if !v.ok {
		return "—"
	}
	return strconv.FormatInt(v.n, 10) + " " + unit
}

func cosUsageAvgText(v cosUsageAvg) string {
	if !v.ok {
		return "—"
	}
	return strconv.FormatFloat(v.ms, 'f', 1, 64) + " 毫秒"
}

func cosUsageTokenText(prompt, completion, total cosUsageInt) string {
	return fmt.Sprintf("输入 %s / 输出 %s / 合计 %s",
		cosUsageCountText(prompt, "Token"),
		cosUsageCountText(completion, "Token"),
		cosUsageCountText(total, "Token"))
}

func cosUsageTodayBudgetLine(v cosUsageView) string {
	used := "今日已用 —"
	if v.today != "" {
		used = fmt.Sprintf("今日（%s）已用 —", v.today)
	}
	if v.usedToday.ok {
		used = fmt.Sprintf("今日已用 %d Token", v.usedToday.n)
		if v.today != "" {
			used = fmt.Sprintf("今日（%s）已用 %d Token", v.today, v.usedToday.n)
		}
	}
	budget := "日预算 —"
	if v.budget.ok {
		if v.budget.n <= 0 {
			budget = "日预算 不限"
		} else {
			budget = fmt.Sprintf("日预算 %d Token", v.budget.n)
		}
	}
	return used + " · " + budget
}

func cosUsageRoutingLines(routes []cosUsageRouteRow) []string {
	if len(routes) == 0 {
		return nil
	}
	out := []string{"当前路由："}
	for _, r := range routes {
		line := fmt.Sprintf("· %s → %s", r.purpose, r.model)
		if r.maxOutput.ok {
			line += fmt.Sprintf("（最大输出 %d Token）", r.maxOutput.n)
		}
		out = append(out, line)
	}
	return out
}

func cosUsageDayLine(d cosUsageDayRow) string {
	day := strings.TrimSpace(d.day)
	if day == "" {
		day = "日期未提供"
	}
	parts := []string{"调用 " + cosUsageCountText(d.calls, "次")}
	if d.estimated.ok {
		parts = append(parts, "估算 "+cosUsageCountText(d.estimated, "次"))
	}
	if d.unknown.ok {
		parts = append(parts, "未知 "+cosUsageCountText(d.unknown, "次"))
	}
	if d.prompt.ok || d.completion.ok || d.total.ok {
		parts = append(parts, cosUsageTokenText(d.prompt, d.completion, d.total))
	}
	if d.latencyCalls.ok || d.latencyAvg.ok {
		parts = append(parts, "延迟调用 "+cosUsageCountText(d.latencyCalls, "次")+" · 平均延迟 "+cosUsageAvgText(d.latencyAvg))
	}
	return "· " + day + "：" + strings.Join(parts, " · ")
}

func cosUsageByLine(r cosUsageByRow) string {
	parts := make([]string, 0, 4)
	if r.calls.ok {
		parts = append(parts, "调用 "+cosUsageCountText(r.calls, "次"))
	}
	if r.estimated.ok {
		parts = append(parts, "估算 "+cosUsageCountText(r.estimated, "次"))
	}
	if r.prompt.ok || r.completion.ok || r.total.ok {
		parts = append(parts, cosUsageTokenText(r.prompt, r.completion, r.total))
	}
	if r.latencyCalls.ok || r.latencyAvg.ok {
		parts = append(parts, "延迟调用 "+cosUsageCountText(r.latencyCalls, "次")+" · 平均延迟 "+cosUsageAvgText(r.latencyAvg))
	}
	if len(parts) == 0 {
		parts = append(parts, "暂无明细")
	}
	return fmt.Sprintf("· %s · %s：%s", cosModelUsagePurposeLabel(r.purpose), cosModelUsageModelLabel(r.model), strings.Join(parts, " · "))
}

func (v cosUsageView) lines(max int) []string {
	if len(v.days) == 0 {
		out := []string{"近 7 天暂无模型调用记录。"}
		out = append(out, cosUsageTodayBudgetLine(v))
		out = append(out, cosUsageRoutingLines(v.routing)...)
		return out
	}
	days := append([]cosUsageDayRow(nil), v.days...)
	sort.SliceStable(days, func(i, j int) bool { return days[i].day < days[j].day })

	var agg cosUsageDayRow
	for _, d := range days {
		cosUsageIntAdd(&agg.calls, d.calls)
		cosUsageIntAdd(&agg.prompt, d.prompt)
		cosUsageIntAdd(&agg.completion, d.completion)
		cosUsageIntAdd(&agg.total, d.total)
		cosUsageIntAdd(&agg.estimated, d.estimated)
		cosUsageIntAdd(&agg.unknown, d.unknown)
		cosUsageIntAdd(&agg.latencyCalls, d.latencyCalls)
		cosUsageIntAdd(&agg.latencySum, d.latencySum)
	}
	fallbackAvg := cosUsageAvg{}
	if len(days) == 1 {
		fallbackAvg = days[0].latencyAvg
	}
	agg.latencyAvg = cosUsageAvgFrom(agg.latencyCalls, agg.latencySum, fallbackAvg)

	byMap := map[string]*cosUsageByRow{}
	order := make([]string, 0)
	for _, d := range days {
		for _, b := range d.by {
			key := b.purpose + "\x00" + b.model
			cur := byMap[key]
			if cur == nil {
				cur = &cosUsageByRow{}
				byMap[key] = cur
				order = append(order, key)
			}
			cur.merge(b)
		}
	}
	byRows := make([]cosUsageByRow, 0, len(order))
	for _, key := range order {
		r := byMap[key]
		r.finalize()
		byRows = append(byRows, *r)
	}
	sort.SliceStable(byRows, func(i, j int) bool {
		a, b := byRows[i], byRows[j]
		if a.total.ok && b.total.ok && a.total.n != b.total.n {
			return a.total.n > b.total.n
		}
		if a.calls.ok && b.calls.ok && a.calls.n != b.calls.n {
			return a.calls.n > b.calls.n
		}
		la, lb := cosModelUsagePurposeLabel(a.purpose), cosModelUsagePurposeLabel(b.purpose)
		if la != lb {
			return la < lb
		}
		ma, mb := cosModelUsageModelLabel(a.model), cosModelUsageModelLabel(b.model)
		if ma != mb {
			return ma < mb
		}
		if a.purpose != b.purpose {
			return a.purpose < b.purpose
		}
		return a.model < b.model
	})

	out := make([]string, 0, 24)
	out = append(out, fmt.Sprintf("共调用 %s · %s",
		cosUsageCountText(agg.calls, "次"), cosUsageTokenText(agg.prompt, agg.completion, agg.total)))
	out = append(out, fmt.Sprintf("估算调用 %s · 未知（历史）调用 %s",
		cosUsageCountText(agg.estimated, "次"), cosUsageCountText(agg.unknown, "次")))
	out = append(out, fmt.Sprintf("延迟调用 %s · 平均延迟 %s",
		cosUsageCountText(agg.latencyCalls, "次"), cosUsageAvgText(agg.latencyAvg)))
	out = append(out, "口径：估算=上游未给用量、按字符估算；未知=历史行（未记录是否估算）。")
	if !agg.estimated.ok || !agg.unknown.ok || !agg.latencyCalls.ok || !agg.latencySum.ok {
		out = append(out, "当前服务未提供估算或延迟统计，缺失项以「—」表示。")
	}
	out = append(out, cosUsageTodayBudgetLine(v))
	out = append(out, cosUsageRoutingLines(v.routing)...)
	out = append(out, "按天：")
	for _, d := range days {
		out = append(out, cosUsageDayLine(d))
	}
	if len(byRows) > 0 {
		out = append(out, "按用途 × 模型：")
		shown := byRows
		if max > 0 && len(shown) > max {
			shown = shown[:max]
		}
		for _, r := range shown {
			out = append(out, cosUsageByLine(r))
		}
		if len(byRows) > len(shown) {
			out = append(out, fmt.Sprintf("其余 %d 项见下方技术详情。", len(byRows)-len(shown)))
		}
	}
	return out
}

// cosModelUsageLines 模型用量响应 → 可直接渲染的中文行。
// 新版结构化响应按面板口径汇总；更早的旧响应（没有 days 数组等）退回通用中文摘要。
// max 限制按用途×模型明细最多展示几条（<=0 不限），避免撑爆右栏/页面。
func cosModelUsageLines(usage map[string]any, max int) []string {
	v, structured := cosUsageViewOf(usage)
	if !structured {
		legacy := cosMapLines(usage, max)
		out := make([]string, 0, len(legacy))
		for _, line := range legacy {
			out = append(out, "· "+line)
		}
		return out
	}
	return v.lines(max)
}
