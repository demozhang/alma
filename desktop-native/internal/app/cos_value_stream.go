package app

// 价值流看板（P0-2 / V-01 基础版）：总览第三层；与我的工作共用同一 workbench-snapshot
// （同一 snapshot id 与「截至 HH:MM」）。数据源：
//   GET /v1/tenants/{t}/workbench-snapshot?include=value_stream
//     → value_stream{available, snapshot_id, as_of_label, thresholds_status,
//        summary{red,yellow,green,unavailable,open_records},
//        rings[{ring,name,connected,missing,rules,status,cells{...},samples[]}], note}
//
// 11 环 × 6 格：在单数 / 平均停留 / 超时单数 / 达成率 / 等待原因 Top1 / 红黄绿状态。
// 未接入环（F-01/F-02/F-05/F-10/F-11）显灰「未接入（…）」，不展示数字；平均停留/达成率缺源显「—」。
// 只读；下钻样本点击「去订单」跳订单中心（q=external_id）；不写数据。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosValueStreamRule struct {
	Rule     string `json:"rule"`
	Title    string `json:"title"`
	Severity string `json:"severity"`
}

type cosValueStreamSample struct {
	ExternalID        string               `json:"external_id"`
	OrderNo           string               `json:"order_no"`
	Customer          string               `json:"customer"`
	FulfillmentStatus string               `json:"fulfillment_status"`
	BusinessDate      string               `json:"business_date"`
	MaxOverdueDays    int                  `json:"max_overdue_days"`
	Rules             []cosValueStreamRule `json:"rules"`
}

type cosValueStreamCells struct {
	InProgress            *int     `json:"in_progress"`
	AvgStay               *float64 `json:"avg_stay"`
	AvgStayDisplay        string   `json:"avg_stay_display"`
	Overdue               *int     `json:"overdue"`
	CompletionRate        *float64 `json:"completion_rate"`
	CompletionRateDisplay string   `json:"completion_rate_display"`
	TopWaitReason         *string  `json:"top_wait_reason"`
	TopWaitReasonInferred bool     `json:"top_wait_reason_inferred"`
}

type cosValueStreamRing struct {
	Ring      string                 `json:"ring"`
	Name      string                 `json:"name"`
	Connected bool                   `json:"connected"`
	Missing   string                 `json:"missing"`
	Rules     []string               `json:"rules"`
	Status    string                 `json:"status"`
	Cells     cosValueStreamCells    `json:"cells"`
	Samples   []cosValueStreamSample `json:"samples"`
}

type cosValueStreamSummary struct {
	Red         int `json:"red"`
	Yellow      int `json:"yellow"`
	Green       int `json:"green"`
	Unavailable int `json:"unavailable"`
	OpenRecords int `json:"open_records"`
}

type cosValueStream struct {
	Available        bool                  `json:"available"`
	SnapshotID       string                `json:"snapshot_id"`
	AsOfLabel        string                `json:"as_of_label"`
	ThresholdsStatus string                `json:"thresholds_status"`
	Summary          cosValueStreamSummary `json:"summary"`
	Rings            []cosValueStreamRing  `json:"rings"`
	Note             string                `json:"note"`
}

// cosWorkbenchEnsureStream 总览请求带 value_stream 的快照；命中缓存则同 id/同 as_of 复用。
func (a *App) cosWorkbenchEnsureStream(s *cosPanel) {
	st := cosWorkbenchGet()
	st.wantStream = true
	if s == nil || s.client == nil || s.client.hc == nil || st.loading {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	if st.tenant == cur && st.data != nil && st.data.ValueStream != nil {
		return
	}
	if st.tenant == cur && st.err != "" {
		return
	}
	st.tenant, st.data, st.err = "", nil, ""
	a.cosWorkbenchLoad(s)
}

// cosValueStreamBoard 总览顶部 11 环看板（只读；未接入环显灰不造数）。
func (a *App) cosValueStreamBoard(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosWorkbenchGet()
	if st.data == nil {
		return
	}
	vs := st.data.ValueStream
	if vs == nil {
		if st.loading {
			ui.Text(c, "价值流看板加载中…").FontSize(textXs).TextColor(p.MutedForeground).
				Padding(0, 12, 0, 0)
		}
		return
	}
	ui.Column(c).FillWidth().Shrink(0).Padding(8, 12).Margin(0, 8, 0, 0).Radius(radiusSm).
		Border(1, p.Border.Alpha(0.85)).Background(p.Card).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "价值流看板 · 11 环").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			ui.Text(c, "截至 "+orDash(vs.AsOfLabel)+" · 快照 "+orDash(st.data.SnapshotID)).
				FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			ui.Text(c, fmt.Sprintf("红 %d · 黄 %d · 绿 %d · 未接入 %d",
				vs.Summary.Red, vs.Summary.Yellow, vs.Summary.Green, vs.Summary.Unavailable)).
				FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		})
		if !vs.Available {
			ui.Text(c, "当前租户没有盛包 waylink 插件：11 环全部未接入（不造假数）。").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			return
		}
		if vs.ThresholdsStatus != "" {
			ui.Text(c, "阈值/预测窗数字："+vs.ThresholdsStatus+"（按 A 表默认，不另造轴）").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		}
		for i := range vs.Rings {
			r := vs.Rings[i]
			ring := r.Ring
			statusInk := p.MutedForeground
			switch r.Status {
			case "红":
				statusInk = p.Destructive
			case "黄":
				statusInk = cvIndAmber(p)
			case "绿":
				statusInk = cosIndGreen(p)
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
				ui.Text(c, ring+" "+r.Name).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Shrink(0).MaxLines(1)
				ui.Text(c, r.Status).FontSize(textXs).TextColor(statusInk).Shrink(0).MaxLines(1)
				if !r.Connected {
					ui.Text(c, orDash(r.Missing)).FontSize(textXs).TextColor(p.MutedForeground).
						Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
					return
				}
				wait := "—"
				if r.Cells.TopWaitReason != nil && strings.TrimSpace(*r.Cells.TopWaitReason) != "" {
					wait = *r.Cells.TopWaitReason
					if r.Cells.TopWaitReasonInferred {
						wait += "（推断）"
					}
				}
				inProg, overdue := 0, 0
				if r.Cells.InProgress != nil {
					inProg = *r.Cells.InProgress
				}
				if r.Cells.Overdue != nil {
					overdue = *r.Cells.Overdue
				}
				cells := fmt.Sprintf("在单 %d · 超时 %d · 停留 %s · 达成率 %s · 等待 %s",
					inProg, overdue, orDash(r.Cells.AvgStayDisplay), orDash(r.Cells.CompletionRateDisplay), wait)
				ui.Text(c, cells).FontSize(textXs).TextColor(p.MutedForeground).
					Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				if len(r.Samples) > 0 {
					label := fmt.Sprintf("看 %d 单 ▾", len(r.Samples))
					if st.streamOpen[ring] {
						label = "收起 ▴"
					}
					ui.Button(c.Key(s.key("vs-open-"+ring)), label).Shrink(0).OnClick(func() {
						if st.streamOpen[ring] {
							delete(st.streamOpen, ring)
						} else {
							st.streamOpen[ring] = true
						}
					})
				}
			})
			if !r.Connected && r.Missing != "" {
				ui.Text(c, r.Missing).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
			}
			if st.streamOpen[ring] {
				if len(r.Samples) == 0 {
					ui.Text(c, "该环当前无命中订单（或样本为空）。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
				}
				for si := range r.Samples {
					smp := r.Samples[si]
					parts := make([]string, 0, len(smp.Rules))
					for _, rule := range smp.Rules {
						label := rule.Rule
						if rule.Title != "" {
							label += " " + rule.Title
						}
						parts = append(parts, label)
					}
					line := fmt.Sprintf("单 %s（%s）· %s · %s", orDash(smp.OrderNo), orDash(smp.ExternalID),
						orDash(smp.Customer), strings.Join(parts, " / "))
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(2, 0, 0, 0).Children(func() {
						ui.Text(c, line).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
						if strings.TrimSpace(smp.ExternalID) != "" {
							ui.Button(c.Key(s.key("vs-order-"+ring+"-"+itoa(si))), "去订单").Shrink(0).OnClick(func() {
								a.cosOpenOrderByNo(s, smp.ExternalID)
							})
						}
					})
				}
				ui.Text(c, orDash(r.Missing)).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).MaxLines(1).Ellipsis("…")
			}
		}
		if vs.Note != "" {
			ui.Text(c, vs.Note).FontSize(textXs).TextColor(p.MutedForeground).LineHeight(lhXs).Margin(4, 0, 0, 0).Wrap()
		}
	})
}
