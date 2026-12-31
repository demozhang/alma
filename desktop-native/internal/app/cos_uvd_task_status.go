package app

import (
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// 无人车源平台任务状态展示合同（UP0-02，单源映射）。
//
// 真值（原无人车调度平台，见 commitment-os docs/ontology-fde/2026-12-31-无人车调度域/）：
//   tasks.status 落库 9 态：planned / dispatched / enroute / arrived / unloaded /
//   completed / settled / cancelled / abnormal（旧拼写 canceled 作为别名收口）。
//   effective_status 是平台按 matched mission 派生的读侧字段，可能把落库态投影成
//   另一态（如 raw=arrived 但 effective=completed/enroute）；展示以有效态为主，
//   与落库态不同时保留落库态小字（raw 不丢）。
//
// 红线（V1.0 §5.1/§6 + UP0-02）：
//   1. 这里只管「源平台业务状态」；COS 派工状态、审批/动作状态、履约状态是另外
//      三套词汇，文案必须带对象（如“源平台任务状态”“审批状态”“卸货确认（COS 动作）”），
//      不得拿「已完成」冒充已卸货 / 派工成功 / 履约完成。
//   2. 未知状态原样回退 raw_status（可复制），空值显示「—」，不编造中文、不丢信息。
//   3. 单状态映射与 CSV 多状态串分开：本文件的 cosUVDTaskStatusLabel 只吃单状态，
//      CSV 串原样返回；多状态用 cosUVDTaskStatusCSVLabel。盛包履约状态的
//      cosFSLabel（单状态）/cosFSStatusLabel（CSV 选项）是另一套，不得混用。
//   4. 状态不只靠颜色：映射同时给出中文标签、语义组、图标字形、语义色与可访问文本。

const (
	cosUVDStatusGroupPending   = "pending"
	cosUVDStatusGroupTransit   = "transit"
	cosUVDStatusGroupArrived   = "arrived"
	cosUVDStatusGroupUnloaded  = "unloaded"
	cosUVDStatusGroupCompleted = "completed"
	cosUVDStatusGroupSettled   = "settled"
	cosUVDStatusGroupCancelled = "cancelled"
	cosUVDStatusGroupAbnormal  = "abnormal"
	cosUVDStatusGroupUnknown   = "unknown"

	cosUVDStatusTonePrimary     = "primary"
	cosUVDStatusToneAmber       = "amber"
	cosUVDStatusToneGreen       = "green"
	cosUVDStatusToneMuted       = "muted"
	cosUVDStatusToneDestructive = "destructive"

	// cosUVDTaskStatusScope 状态归属前缀：所有可访问文本/口径说明都明确是源平台状态。
	cosUVDTaskStatusScope = "源平台任务状态"
	// cosUVDTaskStatusLegend 今日运营任务区的口径说明（不按客户分支；盛包页面不渲染）。
	cosUVDTaskStatusLegend = "状态口径：源平台任务状态（9 态，优先显示有效状态）；「已完成」≠「已卸货」；与 COS 派工/审批/履约状态分开。"
)

// cosUVDTaskStatusMeta 单个源平台任务状态的完整展示定义。
type cosUVDTaskStatusMeta struct {
	Key         string // 规范 key（canceled 归一到 cancelled）
	Label       string // 中文标签（未知态=原样 raw）
	Group       string // 语义组 key
	GroupLabel  string // 语义组中文（便于搜索/说明）
	Icon        string // 图标字形（文本可见，状态不只靠颜色）
	Tone        string // 语义色 token，经 cosUVDTaskStatusInk 映射到主题色
	A11y        string // 可访问文本（含“源平台任务状态”与 raw，未知态含 raw）
	Terminal    bool   // 源平台终态（completed/settled/cancelled）
	DefaultList bool   // 是否进入今日运营默认「进行中与待发」列表
	Rank        int    // 排序优先级（小在前；同排按计划发车时间）
	Raw         string // 调用方传入的原始值（trim 后；空=空状态）
}

// cosUVDTaskStatusDefs 9 态有序真值表（展示顺序 = 语义分组说明顺序，排序看 Rank）。
var cosUVDTaskStatusDefs = []cosUVDTaskStatusMeta{
	{Key: "planned", Label: "待发车", Group: cosUVDStatusGroupPending, GroupLabel: "待发",
		Icon: "○", Tone: cosUVDStatusToneAmber,
		A11y: "源平台任务状态：待发车（planned）", Terminal: false, DefaultList: true, Rank: 4},
	{Key: "dispatched", Label: "已发车", Group: cosUVDStatusGroupTransit, GroupLabel: "已发车",
		Icon: "→", Tone: cosUVDStatusTonePrimary,
		A11y: "源平台任务状态：已发车（dispatched）", Terminal: false, DefaultList: true, Rank: 3},
	{Key: "enroute", Label: "在途", Group: cosUVDStatusGroupTransit, GroupLabel: "在途",
		Icon: "▶", Tone: cosUVDStatusTonePrimary,
		A11y: "源平台任务状态：在途（enroute）", Terminal: false, DefaultList: true, Rank: 0},
	{Key: "arrived", Label: "已到站", Group: cosUVDStatusGroupArrived, GroupLabel: "到站待卸",
		Icon: "◆", Tone: cosUVDStatusToneAmber,
		A11y: "源平台任务状态：已到站（arrived，等卸货确认）", Terminal: false, DefaultList: true, Rank: 1},
	{Key: "unloaded", Label: "已卸货", Group: cosUVDStatusGroupUnloaded, GroupLabel: "已卸货待收口",
		Icon: "↓", Tone: cosUVDStatusTonePrimary,
		A11y: "源平台任务状态：已卸货（unloaded）", Terminal: false, DefaultList: true, Rank: 5},
	{Key: "completed", Label: "已完成", Group: cosUVDStatusGroupCompleted, GroupLabel: "已完成",
		Icon: "✓", Tone: cosUVDStatusToneGreen,
		A11y: "源平台任务状态：已完成（completed，不代表已卸货）", Terminal: true, DefaultList: false, Rank: 6},
	{Key: "settled", Label: "已结算", Group: cosUVDStatusGroupSettled, GroupLabel: "已结算",
		Icon: "¥", Tone: cosUVDStatusToneGreen,
		A11y: "源平台任务状态：已结算（settled）", Terminal: true, DefaultList: false, Rank: 7},
	{Key: "cancelled", Label: "已取消", Group: cosUVDStatusGroupCancelled, GroupLabel: "已取消",
		Icon: "✕", Tone: cosUVDStatusToneMuted,
		A11y: "源平台任务状态：已取消（cancelled）", Terminal: true, DefaultList: false, Rank: 8},
	{Key: "abnormal", Label: "异常", Group: cosUVDStatusGroupAbnormal, GroupLabel: "异常",
		Icon: "⚠", Tone: cosUVDStatusToneDestructive,
		A11y: "源平台任务状态：异常（abnormal）", Terminal: false, DefaultList: true, Rank: 2},
}

// cosUVDTaskStatusLookup 按规范 key 查表；第二个返回值表示是否命中 9 态。
func cosUVDTaskStatusLookup(key string) (cosUVDTaskStatusMeta, bool) {
	for _, m := range cosUVDTaskStatusDefs {
		if m.Key == key {
			return m, true
		}
	}
	return cosUVDTaskStatusMeta{}, false
}

// cosUVDTaskStatusMetaOf 任意字符串 → 状态元数据。
// 大小写/首尾空白归一后查表；canceled 是 cancelled 的别名；未知态原样回退 raw（不丢信息），
// 空值显示「—」。
func cosUVDTaskStatusMetaOf(st string) cosUVDTaskStatusMeta {
	raw := strings.TrimSpace(st)
	if raw == "" {
		return cosUVDTaskStatusMeta{
			Key: "", Label: "—", Group: cosUVDStatusGroupUnknown, GroupLabel: "未知状态",
			Icon: "·", Tone: cosUVDStatusToneMuted,
			A11y: "源平台任务状态：空（无 raw_status）", Terminal: false, DefaultList: true, Rank: 10,
			Raw: "",
		}
	}
	key := strings.ToLower(raw)
	if key == "canceled" {
		key = "cancelled"
	}
	if m, ok := cosUVDTaskStatusLookup(key); ok {
		m.Raw = raw
		return m
	}
	return cosUVDTaskStatusMeta{
		Key: "", Label: raw, Group: cosUVDStatusGroupUnknown, GroupLabel: "未知状态",
		Icon: "?", Tone: cosUVDStatusToneMuted,
		A11y: "源平台任务状态：未知（raw：" + raw + "）", Terminal: false, DefaultList: true, Rank: 9,
		Raw: raw,
	}
}

// cosUVDTaskStatusLabel 单状态中文标签；未知原样 raw；空值「—」。
// 注意：只吃单状态——传入 "planned,enroute" 这类 CSV 串会按未知原样返回，
// 多状态请用 cosUVDTaskStatusCSVLabel（与盛包 cosFSLabel/cosFSStatusLabel 分开）。
func cosUVDTaskStatusLabel(st string) string {
	return cosUVDTaskStatusMetaOf(st).Label
}

// cosUVDTaskStatusLabelWithRaw 诊断用：中文标签 +（raw）；未知态只显示 raw 本身；空值「—」。
func cosUVDTaskStatusLabelWithRaw(st string) string {
	m := cosUVDTaskStatusMetaOf(st)
	if m.Raw == "" {
		return m.Label
	}
	if m.Key == "" { // 未知态：raw 已是标签，不重复
		return m.Label
	}
	return m.Label + "（" + m.Raw + "）"
}

// cosUVDTaskStatusCSVLabel CSV 多状态串 → 逐项单状态映射后去重，用「、」连接。
// 兼容英文逗号/中文逗号；未知 token 原样保留；不认识和盛包履约的状态也不报错。
func cosUVDTaskStatusCSVLabel(csv string) string {
	if strings.TrimSpace(csv) == "" {
		return "—"
	}
	parts := strings.FieldsFunc(csv, func(r rune) bool { return r == ',' || r == '，' })
	out := make([]string, 0, len(parts))
	seen := map[string]bool{}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		label := cosUVDTaskStatusLabel(p)
		if label == "" || seen[label] {
			continue
		}
		seen[label] = true
		out = append(out, label)
	}
	if len(out) == 0 {
		return "—"
	}
	return strings.Join(out, "、")
}

func cosUVDTaskStatusGroup(st string) string {
	return cosUVDTaskStatusMetaOf(st).Group
}

func cosUVDTaskStatusGroupLabel(st string) string {
	return cosUVDTaskStatusMetaOf(st).GroupLabel
}

func cosUVDTaskStatusIcon(st string) string {
	return cosUVDTaskStatusMetaOf(st).Icon
}

func cosUVDTaskStatusTone(st string) string {
	return cosUVDTaskStatusMetaOf(st).Tone
}

func cosUVDTaskStatusA11y(st string) string {
	return cosUVDTaskStatusMetaOf(st).A11y
}

func cosUVDTaskStatusIsTerminal(st string) bool {
	return cosUVDTaskStatusMetaOf(st).Terminal
}

// cosUVDTaskStatusInDefaultList 是否进入「进行中与待发」默认列表：
// 非终态（待发车/已发车/在途/已到站/已卸货/异常）+ 未知态（不藏信息）。
func cosUVDTaskStatusInDefaultList(st string) bool {
	return cosUVDTaskStatusMetaOf(st).DefaultList
}

func cosUVDTaskStatusRank(st string) int {
	return cosUVDTaskStatusMetaOf(st).Rank
}

// cosUVDTaskStatusInk 状态语义色（沿用主题调色板；不只靠颜色，配图标与文字）。
func cosUVDTaskStatusInk(p *theme.Palette, st string) ui.Color {
	switch cosUVDTaskStatusMetaOf(st).Tone {
	case cosUVDStatusToneGreen:
		return cosIndGreen(p)
	case cosUVDStatusToneAmber:
		return cvIndAmber(p)
	case cosUVDStatusToneMuted:
		return p.MutedForeground
	case cosUVDStatusToneDestructive:
		return p.Destructive
	default:
		return p.Primary
	}
}

// cosUVDTaskStatusBadgeText 徽标文案：图标 + 中文标签（未知态图标 ? + raw）。
func cosUVDTaskStatusBadgeText(st string) string {
	m := cosUVDTaskStatusMetaOf(st)
	return m.Icon + " " + m.Label
}

// cosUVDTaskStatusBadge 渲染统一状态徽标：图标 + 中文标签 + 语义色 + 可访问文本/Tooltip。
// 可访问文本写明“源平台任务状态”并带 raw（未知态原样 raw），避免颜色单独承载语义。
func cosUVDTaskStatusBadge(c *ui.Context, p *theme.Palette, st string) {
	m := cosUVDTaskStatusMetaOf(st)
	g2Badge(c, m.Icon+" "+m.Label, cosUVDTaskStatusInk(p, st), ui.Color{}, p.Border).
		Label(m.A11y).Tooltip(m.A11y)
}

// cosUVDTaskUnloadBadge 待卸队列徽标（与「源平台任务状态」区分：这是待卸动作语境）：
// arrived→到站待卸；completed→缺卸货确认（绝不写已卸货）；其余用统一状态标签；
// 未知原样 raw；空值「—」。
func cosUVDTaskUnloadBadge(st string) string {
	m := cosUVDTaskStatusMetaOf(st)
	switch m.Key {
	case "arrived":
		return "到站待卸"
	case "completed":
		return "缺卸货确认"
	}
	return m.Label
}

// cosUVDTaskEffectiveStatus 有效状态优先：effective_status 非空取其，否则取落库 status。
func cosUVDTaskEffectiveStatus(t cosPlatformTask) string {
	if s := strings.TrimSpace(t.EffectiveStatus); s != "" {
		return s
	}
	return strings.TrimSpace(t.Status)
}

// cosUVDTaskStatusDiagLine 落库态诊断：有效态与落库态不同时返回“落库状态：…”，
// 由任务行以非可点小字展示（主文案只出中文；raw 状态放 Tooltip 与复制文案里，
// 未知态则原样 raw 可见）；一致时返回空串。有效态缺失时以落库态为准，不算差异。
func cosUVDTaskStatusDiagLine(t cosPlatformTask) string {
	eff := strings.TrimSpace(t.EffectiveStatus)
	raw := strings.TrimSpace(t.Status)
	if eff == "" || raw == "" {
		return ""
	}
	me, mr := cosUVDTaskStatusMetaOf(eff), cosUVDTaskStatusMetaOf(raw)
	if me.Key != "" && me.Key == mr.Key {
		// 同一规范状态（含 canceled↔cancelled 别名）不算差异。
		return ""
	}
	if me.Key == "" && mr.Key == "" && strings.EqualFold(eff, raw) {
		return ""
	}
	return "落库状态：" + cosUVDTaskStatusLabel(raw)
}

// cosUVDTaskCopyText 任务行/明细复制文案：任务号 + 任务ID + 落库状态(raw) + 有效状态(raw)。
// 未知状态原样保留 raw；ID 不丢，满足「raw_status/ID 可复制」。
func cosUVDTaskCopyText(t cosPlatformTask) string {
	parts := make([]string, 0, 4)
	if no := strings.TrimSpace(t.TaskNo); no != "" {
		parts = append(parts, "任务号 "+no)
	}
	if t.TaskID > 0 {
		parts = append(parts, "任务ID "+itoa(t.TaskID))
	}
	parts = append(parts, "源平台落库状态 "+cosUVDTaskStatusLabelWithRaw(t.Status))
	if eff := strings.TrimSpace(t.EffectiveStatus); eff != "" {
		parts = append(parts, "有效状态 "+cosUVDTaskStatusLabelWithRaw(eff))
	}
	return strings.Join(parts, " · ")
}

// cosUVDTaskDisplayCounts 取展示用计数：优先 effective_counts（有效状态分布），
// 旧后端缺该字段时退回 counts（落库状态）。返回副本，绝不改调用方 map。
func cosUVDTaskDisplayCounts(t *cosPlatformTasks) (map[string]int, bool) {
	if t == nil {
		return map[string]int{}, false
	}
	src := t.Counts
	usedEffective := false
	if len(t.EffectiveCounts) > 0 {
		src = t.EffectiveCounts
		usedEffective = true
	}
	out := make(map[string]int, len(src))
	for k, n := range src {
		key := strings.ToLower(strings.TrimSpace(k))
		if key == "canceled" {
			key = "cancelled"
		}
		out[key] += n
	}
	return out, usedEffective
}

// cosUVDTaskStatusCount 某状态在计数表中的数量（canceled 已并入 cancelled）。
func cosUVDTaskStatusCount(counts map[string]int, st string) int {
	key := strings.ToLower(strings.TrimSpace(st))
	if key == "canceled" {
		key = "cancelled"
	}
	if key == "" {
		return 0
	}
	return counts[key]
}

// cosUVDTaskActiveCount 「进行中与待发」计数 = 非终态 + 未知态（与默认列表同口径）。
// 未知 key（含 "?" 或旧值）计入未知，不让它们从总数里消失。
func cosUVDTaskActiveCount(counts map[string]int) int {
	total := 0
	for k, n := range counts {
		if cosUVDTaskStatusInDefaultList(k) {
			total += n
		}
	}
	return total
}

// cosUVDTaskUnknownCount 不在 9 态（含 canceled 别名）里的计数合计。
func cosUVDTaskUnknownCount(counts map[string]int) int {
	total := 0
	for k, n := range counts {
		if cosUVDTaskStatusMetaOf(k).Key == "" {
			total += n
		}
	}
	return total
}

// cosUVDCountsDiffer 两份计数表是否有差异（空值按 0 比较）。
func cosUVDCountsDiffer(raw, eff map[string]int) bool {
	keys := map[string]bool{}
	for k := range raw {
		keys[strings.ToLower(strings.TrimSpace(k))] = true
	}
	for k := range eff {
		keys[strings.ToLower(strings.TrimSpace(k))] = true
	}
	for k := range keys {
		if cosUVDTaskStatusCount(raw, k) != cosUVDTaskStatusCount(eff, k) {
			return true
		}
	}
	return false
}

// cosUVDTaskCountsBasis 计数口径说明（可解释）：
// 有 effective_counts → 按有效状态统计；与落库 counts 有差异时列出「中文状态 落库→有效」。
// 旧后端无 effective_counts → 如实说明按落库状态统计。
func cosUVDTaskCountsBasis(t *cosPlatformTasks) string {
	if t == nil {
		return ""
	}
	if len(t.EffectiveCounts) == 0 {
		return "计数口径：按源平台落库状态（旧接口无有效状态计数）"
	}
	if !cosUVDCountsDiffer(t.Counts, t.EffectiveCounts) {
		return "计数口径：按有效状态（平台派生）"
	}
	keys := map[string]bool{}
	for k := range t.Counts {
		keys[strings.ToLower(strings.TrimSpace(k))] = true
	}
	for k := range t.EffectiveCounts {
		keys[strings.ToLower(strings.TrimSpace(k))] = true
	}
	list := make([]string, 0, len(keys))
	for k := range keys {
		rawN := cosUVDTaskStatusCount(t.Counts, k)
		effN := cosUVDTaskStatusCount(t.EffectiveCounts, k)
		if rawN == effN {
			continue
		}
		label := k
		if m := cosUVDTaskStatusMetaOf(k); m.Key != "" {
			label = m.Label
		} else if k == "" || k == "?" {
			label = "未知状态"
		}
		list = append(list, fmt.Sprintf("%s %d→%d", label, rawN, effN))
	}
	sort.SliceStable(list, func(i, j int) bool {
		// 按映射 Rank 排（用 "→" 前的标签反查不稳定，这里直接按字符串保稳定即可）
		return list[i] < list[j]
	})
	return "计数口径：按有效状态（平台派生）；与落库计数差异：" + strings.Join(list, "、")
}
