package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// 发车时间链（UVD-OS-01）：计划发车 → 实际发车 → 预计到达（ETA），并标偏差。
// 源端真实字段（platform_live / platform_tasks）：planned_depart_at、dispatched_at、
// enroute_at、arrived_at、unloaded_at、completed_at、cancelled_at；**没有 eta 字段**。
// 缺的字段如实写「源端未提供」，不补假时间。

// cosDepartClock 一组源端时间（原始字符串，不预先加工）。
type cosDepartClock struct {
	PlannedAt    string
	DispatchedAt string
	EnrouteAt    string
	ArrivedAt    string
	UnloadedAt   string
	CompletedAt  string
	Status       string
}

// cosDepartZone 平台无时区时间按北京时间解释（与后端 _parse_bj_dt 同口径）。
func cosDepartZone() *time.Location {
	return time.FixedZone("CST", 8*3600)
}

// cosDepartParseTime 解析平台时间：带时区走 RFC3339，无时区按北京时间。
func cosDepartParseTime(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02T15:04", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(layout, s, cosDepartZone()); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// cosDepartDeviationText 发车偏差：有实际发车算早/晚/准点；没实际发车算待发车/已过计划。
// tone: none（缺计划或解析失败）/ ok / late / early / pending。
func cosDepartDeviationText(planned, dispatched string, now time.Time) (text, tone string) {
	p, ok := cosDepartParseTime(planned)
	if !ok {
		return "", "none"
	}
	if strings.TrimSpace(dispatched) != "" {
		d, ok := cosDepartParseTime(dispatched)
		if !ok {
			return "", "none"
		}
		mins := int(d.Sub(p) / time.Minute)
		if mins == 0 {
			return "准点发车", "ok"
		}
		if mins > 0 {
			return "晚发 " + cosDepartMinutesText(mins), "late"
		}
		return "早发 " + cosDepartMinutesText(-mins), "early"
	}
	n := now.In(cosDepartZone())
	if !n.After(p) {
		return "待发车", "pending"
	}
	mins := int(n.Sub(p) / time.Minute)
	if mins <= 0 {
		return "待发车", "pending"
	}
	return "已过计划发车 " + cosDepartMinutesText(mins), "late"
}

// cosDepartMinutesText 偏差时长：≥120 分钟按「N 小时 M 分钟」说，避免出现 1500 分钟这种难读数。
func cosDepartMinutesText(mins int) string {
	if mins < 120 {
		return fmt.Sprintf("%d 分钟", mins)
	}
	h, m := mins/60, mins%60
	if m == 0 {
		return fmt.Sprintf("%d 小时", h)
	}
	return fmt.Sprintf("%d 小时 %d 分钟", h, m)
}

// cosDepartActualText 实际发车显示：有 dispatcha_at 给时间+偏差；待发车给待发车/已超计划；
// 已发车但源端缺 dispatched_at 如实写「源端未提供」。
func cosDepartActualText(planned, dispatched, status string, now time.Time) string {
	if d := strings.TrimSpace(dispatched); d != "" {
		txt := cosOpsAlertTime(d)
		if dev, _ := cosDepartDeviationText(planned, d, now); dev != "" {
			txt += "（" + dev + "）"
		}
		return txt
	}
	if strings.TrimSpace(planned) == "" {
		return "源端未提供"
	}
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "", "planned", "pending":
		if dev, _ := cosDepartDeviationText(planned, "", now); dev != "" {
			return dev
		}
		return "源端未提供"
	default:
		return "源端未提供"
	}
}

// cosDepartETAText 预计到达（ETA）：源端没有 ETA 字段，只有到站实际时间 arrived_at。
func cosDepartETAText(arrived string) string {
	if a := strings.TrimSpace(arrived); a != "" {
		return "已到站 " + cosOpsAlertTime(a)
	}
	return "源端未提供"
}

// cosDepartChainLine 任务行/卡片/列表共用一行：实际发车（含偏差）· 预计到达/到站。
func cosDepartChainLine(clk cosDepartClock, now time.Time) string {
	parts := []string{"实际发车 " + cosDepartActualText(clk.PlannedAt, clk.DispatchedAt, clk.Status, now)}
	if a := strings.TrimSpace(clk.ArrivedAt); a != "" {
		parts = append(parts, "到站 "+cosOpsAlertTime(a))
	} else {
		parts = append(parts, "预计到达 "+cosDepartETAText(clk.ArrivedAt))
	}
	return strings.Join(parts, " · ")
}

// cosDepartDetailLine 详情页完整时间链：计划发车 → 实际发车（偏差） → 预计到达/到站。
func cosDepartDetailLine(clk cosDepartClock, now time.Time) string {
	planned := "源端未提供"
	if strings.TrimSpace(clk.PlannedAt) != "" {
		planned = cosOpsAlertTime(clk.PlannedAt)
	}
	actual := cosDepartActualText(clk.PlannedAt, clk.DispatchedAt, clk.Status, now)
	etaLabel, eta := "预计到达", "源端未提供"
	if a := strings.TrimSpace(clk.ArrivedAt); a != "" {
		etaLabel, eta = "到站", cosOpsAlertTime(a)
	}
	return "计划发车 " + planned + " → 实际发车 " + actual + " → " + etaLabel + " " + eta
}

// cosDepartETAGapNote 详情页「平台未提供字段」旁白：ETA 缺口如实说明，不编造。
func cosDepartETAGapNote(clk cosDepartClock) string {
	if strings.TrimSpace(clk.ArrivedAt) != "" {
		return ""
	}
	return "预计到达（ETA）：源端未提供（平台任务行无 ETA 字段，只有到站实际时间 arrived_at）"
}

// cosDepartStep 时序图示的一步：标签 + 源端时间（空=未到/源端未提供，只画空心点不编时间）。
type cosDepartStep struct {
	Label string
	At    string
}

// cosDepartSteps 一趟任务的五步时序：计划发车 → 实际发车 → 到站 → 卸货 → 完成。
func cosDepartSteps(clk cosDepartClock) []cosDepartStep {
	return []cosDepartStep{
		{"计划发车", clk.PlannedAt},
		{"实际发车", clk.DispatchedAt},
		{"到站", clk.ArrivedAt},
		{"卸货", clk.UnloadedAt},
		{"完成", clk.CompletedAt},
	}
}

// cosUVDDepartSteps 详情页时序图示（UVD-OS-02 图示替代长文字）：五步节点横排，
// 已有时间的实心绿点 + 时间；第一个缺时间的当前节点琥珀色空心点「待完成」；其余灰空心点「—」。
func cosUVDDepartSteps(c *ui.Context, p *theme.Palette, clk cosDepartClock) {
	steps := cosDepartSteps(clk)
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(2, 0, 0, 0).Children(func() {
		firstPending := true
		for i, st := range steps {
			st := st
			if i > 0 {
				ui.Text(c, "→").FontSize(textXs).TextColor(p.MutedForeground.Alpha(0.7)).Shrink(0)
			}
			done := strings.TrimSpace(st.At) != ""
			ink, atTxt := p.MutedForeground, "—"
			dotBg := p.MutedForeground.Alpha(0.35)
			switch {
			case done:
				dotBg = cosIndGreen(p)
				ink = p.Foreground
				atTxt = cosOpsAlertTime(st.At)
			case firstPending:
				dotBg = cvIndAmber(p)
				atTxt = "待完成"
			}
			if !done {
				firstPending = false
			}
			ui.Column(c).Shrink(0).Gap(1).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
					ui.Box(c).Width(8).Height(8).Radius(4).Shrink(0).Background(dotBg)
					ui.Text(c, st.Label).FontSize(textXs).FontWeight(600).TextColor(ink).Shrink(0)
				})
				ui.Text(c, atTxt).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			})
		}
	})
}
