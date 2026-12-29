package app

// 订单监控「现在最该关注」的数据整理：把已按角色过滤的报警规则样例
// 落到具体订单/对账行/客户，不再只给结论文字。纯函数，测试靶。
//
// 单号口径（2026-12-30 实测）：生命周期接口 /orders/order/{id}/lifecycle 认
// sample.external_id（如 2497 / 1752 / 10817），不认 sample.order_no
// （源单号如 2197173121366179-03，直接请求会 404 OBJECT_NOT_FOUND）。
// 因此弹详情用 external_id；order_no 只作为「这是不是订单样例」的判据之一。

import (
	"sort"
	"strings"
)

type cosOMFocusSample struct {
	ExternalID   string
	OrderNo      string
	ObjectType   string
	Customer     string
	Goods        string
	Status       string
	Reason       string
	BusinessDate string
}

type cosOMFocusRule struct {
	Rule     string
	Severity string
	Title    string
	Summary  string // 规则摘要（通常含「怎么处理」：需谁核对/催办/回读）
	Count    int
	Owner    string
	Samples  []cosOMFocusSample
}

// cosOMFocusSeverityRank 严重度排序：错误 → 警告 → 提示。
func cosOMFocusSeverityRank(sev string) int {
	switch strings.ToLower(strings.TrimSpace(sev)) {
	case "error", "critical", "high":
		return 0
	case "warn", "warning", "medium":
		return 1
	default:
		return 2
	}
}

// cosOMFocusSeverityLabel 报警严重度中文徽标（与「报警与通知」页同一口径）。
func cosOMFocusSeverityLabel(sev string) string {
	switch strings.ToLower(strings.TrimSpace(sev)) {
	case "error", "critical", "high":
		return "错误"
	case "warn", "warning", "medium":
		return "警告"
	default:
		return "提示"
	}
}

// cosOMFocusRules 从报警规则里挑出带样例的规则：按严重度、命中量排序，每规则最多
// maxSamples 个样例，最多展示 maxRules 条规则。没有样例的规则不硬造单号，只计入
// hiddenRules/hiddenHits，由卡片给出「另有 N 条规则」并引导去报警页。
func cosOMFocusRules(alerts []cosAlertRule, maxRules, maxSamples int) (shown []cosOMFocusRule, hiddenRules, hiddenHits int) {
	if maxRules <= 0 {
		maxRules = 1
	}
	if maxSamples <= 0 {
		maxSamples = 1
	}
	totalRules, totalHits := 0, 0
	cands := make([]cosOMFocusRule, 0, len(alerts))
	for _, al := range alerts {
		if al.Count <= 0 {
			continue
		}
		totalRules++
		totalHits += al.Count
		seen := map[string]bool{}
		samples := make([]cosOMFocusSample, 0, maxSamples)
		for _, sp := range al.Samples {
			sm := cosOMFocusSample{
				ExternalID:   strings.TrimSpace(sp.ExternalID),
				OrderNo:      strings.TrimSpace(sp.OrderNo),
				ObjectType:   strings.TrimSpace(sp.ObjectType),
				Customer:     strings.TrimSpace(sp.Customer),
				Goods:        strings.TrimSpace(sp.Goods),
				Status:       strings.TrimSpace(sp.Status),
				Reason:       strings.TrimSpace(sp.Reason),
				BusinessDate: strings.TrimSpace(sp.BusinessDay),
			}
			if sm.ExternalID == "" && sm.OrderNo == "" {
				continue
			}
			key := sm.ExternalID
			if key == "" {
				key = sm.OrderNo
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			samples = append(samples, sm)
			if len(samples) >= maxSamples {
				break
			}
		}
		if len(samples) == 0 {
			continue
		}
		cands = append(cands, cosOMFocusRule{
			Rule:     strings.TrimSpace(al.Rule),
			Severity: strings.TrimSpace(al.Severity),
			Title:    strings.TrimSpace(al.Title),
			Summary:  strings.TrimSpace(al.Summary),
			Count:    al.Count,
			Owner:    strings.TrimSpace(al.Owner),
			Samples:  samples,
		})
	}
	sort.SliceStable(cands, func(i, j int) bool {
		ri, rj := cosOMFocusSeverityRank(cands[i].Severity), cosOMFocusSeverityRank(cands[j].Severity)
		if ri != rj {
			return ri < rj
		}
		if cands[i].Count != cands[j].Count {
			return cands[i].Count > cands[j].Count
		}
		return cands[i].Rule < cands[j].Rule
	})
	if len(cands) > maxRules {
		shown = cands[:maxRules]
	} else {
		shown = cands
	}
	if totalRules > len(shown) {
		hiddenRules = totalRules - len(shown)
	}
	for _, r := range shown {
		totalHits -= r.Count
	}
	if totalHits > 0 {
		hiddenHits = totalHits
	}
	return shown, hiddenRules, hiddenHits
}

// IsOrder 这条样例是不是订单（只有订单才能打开生命周期详情）。
// 对账行 / 客户档案等非订单对象如实标注，不做订单跳转。
func (s cosOMFocusSample) IsOrder() bool {
	switch strings.ToLower(strings.TrimSpace(s.ObjectType)) {
	case "", "order", "order_item":
		return true
	}
	return false
}

// Clickable 能否打开这单的只读生命周期：必须是订单、有 external_id、且带源单号
// （没有 source 单号的样例可靠性不足，不硬跳）。
func (s cosOMFocusSample) Clickable() bool {
	return s.IsOrder() && strings.TrimSpace(s.ExternalID) != "" && strings.TrimSpace(s.OrderNo) != ""
}

func (s cosOMFocusSample) DisplayID() string {
	if id := strings.TrimSpace(s.ExternalID); id != "" {
		return id
	}
	return strings.TrimSpace(s.OrderNo)
}

func (s cosOMFocusSample) ObjectLabel() string {
	switch strings.ToLower(strings.TrimSpace(s.ObjectType)) {
	case "", "order", "order_item":
		return "订单"
	case "reconcile_line":
		return "对账行"
	case "customer":
		return "客户"
	case "receipt":
		return "回单"
	}
	return "对象"
}

// StatusLabel 订单履约状态的中文名（非订单不显示状态徽标，避免把对账差异塞进徽标）。
func (s cosOMFocusSample) StatusLabel() string {
	if !s.IsOrder() {
		return ""
	}
	return cosFSLabel(strings.ToUpper(strings.TrimSpace(s.Status)))
}

// cosOMFocusSampleDetail 订单样例的补充说明：只取规则原因（状态已由徽标展示）；
// 非订单对象取原因/状态。中文转换与页面其余部分同一口径。
func cosOMFocusSampleDetail(s cosOMFocusSample) string {
	reason := strings.TrimSpace(cosHumanOrderMonitorText(s.Reason))
	status := strings.TrimSpace(cosHumanOrderMonitorText(s.Status))
	if s.IsOrder() {
		return reason
	}
	if reason != "" {
		return reason
	}
	return status
}
