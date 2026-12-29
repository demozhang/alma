package app

// 工作台同类聚合（2026-12-28 派单：创始人截图「要办 50 件」被 37 条同题卡埋了——
// 无人车台账：learning 桶 37 条「孤儿行程规则 · 某起 → 某终 · 建议不收费|建议收费 ·
// 孤儿行程归类」priority 4 全挤在队列里，真正要拍板的 12 张审批被淹没）。
//
// 分组键（纯函数，测试钉死）：
//   · 「孤儿行程规则 · X → Y · 建议不收费 · 孤儿行程归类」→ 键 = learning|孤儿行程规则|建议不收费
//     （标题前缀 + 建议类型归两簇：建议收费 / 建议不收费）；
//   · 其它 bucket：bucket|标题前缀（先按「 · 」切；没有「 · 」按「：」/: 切；都没有用整条标题）。
// 排序（值班拍板）：审批 → L2 → 三桶 → 学习/低优（孤儿行程规则属学习类=最低）；组内按
// age_minutes 降序（等最久的在最前）。聚合不得丢数：组内计数=逐条之和。

import (
	"sort"
	"strings"
)

// cosWbTitlePrefix 标题前缀：第一个「 · 」段；没有则看「：」/「:」；都没有就原样。
func cosWbTitlePrefix(title string) string {
	t := strings.TrimSpace(title)
	if i := strings.Index(t, " · "); i > 0 {
		t = t[:i]
	}
	if i := strings.IndexAny(t, "：:"); i > 0 {
		t = t[:i]
	}
	return strings.TrimSpace(t)
}

// cosWbGroupKey 归一化分组键 + 显示名（纯函数）。
func cosWbGroupKey(it cosInboxItem) (key, label string) {
	title := cosHumanWorkbenchText(it.Title)
	prefix := cosWbTitlePrefix(title)
	if prefix == "" {
		prefix = cosTodoBucketLabel(it.Bucket)
	}
	// 「孤儿行程规则」按建议类型归两簇（建议收费 / 建议不收费）。
	if strings.HasPrefix(prefix, "孤儿行程规则") {
		cluster := ""
		for _, seg := range strings.Split(title, " · ") {
			seg = strings.TrimSpace(seg)
			if strings.HasPrefix(seg, "建议") {
				cluster = seg
				break
			}
		}
		label = prefix
		if cluster != "" {
			label += " · " + cluster
		}
		return it.Bucket + "|" + prefix + "|" + cluster, label
	}
	return it.Bucket + "|" + prefix, prefix
}

// cosWbGroup 一组同题卡（items 组内按等待时间降序）。
type cosWbGroup struct {
	key   string
	label string
	items []cosInboxItem
}

// cosWbGroupItems 把同一 tier 的 items 按分组键聚组；组按首次出现顺序，组内按
// AgeMinutes 降序。长度 1 的组=单条（渲染方按单条卡画）。纯函数，测试靶。
func cosWbGroupItems(items []cosInboxItem) []cosWbGroup {
	idx := map[string]int{}
	var out []cosWbGroup
	for _, it := range items {
		k, lbl := cosWbGroupKey(it)
		if i, ok := idx[k]; ok {
			out[i].items = append(out[i].items, it)
			continue
		}
		idx[k] = len(out)
		out = append(out, cosWbGroup{key: k, label: lbl, items: []cosInboxItem{it}})
	}
	for i := range out {
		sort.SliceStable(out[i].items, func(a, b int) bool {
			return out[i].items[a].AgeMinutes > out[i].items[b].AgeMinutes
		})
	}
	return out
}

// cosWbTiers 把收件箱条目分三档：L2 待办 / 三桶通知 / 学习（低优，排最后）。
// 与旧渲染的归属一致，只把 learning 桶从 L2 里拆出来排最后。
func cosWbTiers(items []cosInboxItem) (l2, notify, low []cosInboxItem) {
	for _, it := range items {
		if _, ok := cosTodoNotifyBuckets[it.Bucket]; ok {
			notify = append(notify, it)
			continue
		}
		if it.Bucket == "stuck" || it.Priority >= 3 {
			if it.Bucket == "learning" {
				low = append(low, it)
			} else {
				l2 = append(l2, it)
			}
		}
	}
	return
}
