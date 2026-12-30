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
	Signal    *cosValueStreamSignal  `json:"signal,omitempty"`
	SLA       *cosValueStreamSLA     `json:"sla,omitempty"`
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
	Red              int `json:"red"`
	Yellow           int `json:"yellow"`
	Green            int `json:"green"`
	Unavailable      int `json:"unavailable"`
	SignalOnly       int `json:"signal_only"`
	OpenRecords      int `json:"open_records"`
	OpenUniqueOrders int `json:"open_unique_orders"`
}

// cosValueStreamSLA 环级 SLA（D-11 定稿；数字由后端配置下发，前端只展示不写死）。
type cosValueStreamSLA struct {
	Label string `json:"label"`
	Value int    `json:"value"`
	Unit  string `json:"unit"`
}

// cosValueStreamSignal 非订单类信号（R3：F-11 复盘/学习 = learning-loop overview 学习案例数）。
type cosValueStreamSignal struct {
	Label   string `json:"label"`
	Value   *int   `json:"value"`
	Unit    string `json:"unit"`
	Source  string `json:"source"`
	Display string `json:"display"`
}

// cosValueStreamSuggestion 建议条（V-04 基础版）：同单取最严、最多 3 条；动作来自规则口径，不编。
type cosValueStreamSuggestion struct {
	Ring       string
	ExternalID string
	OrderNo    string
	Customer   string
	Rule       string
	Title      string
	Action     string
	Severity   string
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

// cosValueStreamIssues 某一环的完整问题单列表（P0-2 下钻；只读）。
type cosValueStreamIssues struct {
	Ring      string                 `json:"ring"`
	Name      string                 `json:"name"`
	Connected bool                   `json:"connected"`
	Status    string                 `json:"status"`
	Missing   string                 `json:"missing"`
	Total     int                    `json:"total"`
	Limit     int                    `json:"limit"`
	Offset    int                    `json:"offset"`
	Items     []cosValueStreamSample `json:"items"`
	Note      string                 `json:"note"`
	AsOfLabel string                 `json:"as_of_label"`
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

func cosSevRank(sev string) int {
	switch sev {
	case "error":
		return 0
	case "warn":
		return 1
	case "info":
		return 2
	default:
		return 3
	}
}

// cosValueStreamTopSample 最急单（R-18：超时严重度 + 停留时长排序；P0 用红→黄环序 + 环内已排序样本首条）。
func cosValueStreamTopSample(vs *cosValueStream) *cosValueStreamSample {
	if vs == nil {
		return nil
	}
	rank := map[string]int{"红": 0, "黄": 1, "绿": 2}
	bestRank := 9
	var best *cosValueStreamSample
	for i := range vs.Rings {
		r := &vs.Rings[i]
		if !r.Connected || len(r.Samples) == 0 {
			continue
		}
		rk, ok := rank[r.Status]
		if !ok || rk >= bestRank {
			continue
		}
		bestRank = rk
		smp := r.Samples[0]
		best = &smp
	}
	return best
}

// cosValueStreamHeadline 总览第一层「一句话」（V-06 基础版，变量全部取自同快照看板）。
func cosValueStreamHeadline(vs *cosValueStream) string {
	if vs == nil {
		return ""
	}
	open := vs.Summary.OpenUniqueOrders
	if open == 0 {
		return "今日规则命中在单 0 单：当前没有命中已接入规则的订单（未接入环不参与判断，未命中不等于正常）。"
	}
	redNames := make([]string, 0, 2)
	for _, r := range vs.Rings {
		if r.Status == "红" {
			redNames = append(redNames, r.Ring+" "+r.Name)
		}
	}
	redPart := fmt.Sprintf("红瓶颈 %d 项", vs.Summary.Red)
	if len(redNames) > 0 {
		redPart += "（" + strings.Join(redNames, "、") + "）"
	}
	msg := fmt.Sprintf("今日在单 %d 单，%s", open, redPart)
	if best := cosValueStreamTopSample(vs); best != nil {
		problem := best.Rules[0].Title
		if problem == "" {
			problem = best.Rules[0].Rule
		}
		order := best.OrderNo
		if strings.TrimSpace(order) == "" {
			order = best.ExternalID
		}
		msg += fmt.Sprintf("，最急 %s（%s）", orDash(order), problem)
		if act := cosWorkRuleHint(best.Rules[0].Rule); act != "" {
			msg += "，建议" + act
		}
	}
	return msg + "。"
}

// cosValueStreamSuggestions 总览第二层「建议条 ≤3」：只取红/黄环样本；同单去重取最严（环序红→黄 + 样本内取最严规则）。
func cosValueStreamSuggestions(vs *cosValueStream) []cosValueStreamSuggestion {
	if vs == nil {
		return nil
	}
	rank := map[string]int{"红": 0, "黄": 1, "绿": 2}
	rings := make([]*cosValueStreamRing, 0, len(vs.Rings))
	for i := range vs.Rings {
		if vs.Rings[i].Connected && (vs.Rings[i].Status == "红" || vs.Rings[i].Status == "黄") {
			rings = append(rings, &vs.Rings[i])
		}
	}
	// 稳定排序：红在前、黄在后。
	for i := 1; i < len(rings); i++ {
		for j := i; j > 0 && rank[rings[j].Status] < rank[rings[j-1].Status]; j-- {
			rings[j], rings[j-1] = rings[j-1], rings[j]
		}
	}
	seen := map[string]bool{}
	out := make([]cosValueStreamSuggestion, 0, 3)
	for _, r := range rings {
		for _, smp := range r.Samples {
			key := strings.TrimSpace(smp.ExternalID)
			if key == "" {
				key = strings.TrimSpace(smp.OrderNo)
			}
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			rule, title, sev := "", "", ""
			for _, rr := range smp.Rules {
				if rule == "" || cosSevRank(rr.Severity) < cosSevRank(sev) {
					rule, title, sev = rr.Rule, rr.Title, rr.Severity
				}
			}
			if rule == "" {
				continue
			}
			out = append(out, cosValueStreamSuggestion{
				Ring: r.Ring, ExternalID: smp.ExternalID, OrderNo: smp.OrderNo, Customer: smp.Customer,
				Rule: rule, Title: title, Action: cosWorkRuleHint(rule), Severity: sev,
			})
			if len(out) >= 3 {
				return out
			}
		}
	}
	return out
}

// cosDelegationForOrder 找同单的未闭委托（用于建议条上的「催办」一键；没有就不放按钮）。
func cosDelegationForOrder(st *cosWorkbenchState, externalID string) *cosDelegation {
	if st == nil || st.data == nil || strings.TrimSpace(externalID) == "" {
		return nil
	}
	for i := range st.data.Delegations {
		dg := &st.data.Delegations[i]
		if strings.TrimSpace(dg.ObjectID) != externalID {
			continue
		}
		if dg.Status == "closed" || dg.Status == "escalated" {
			continue
		}
		maxN := dg.MaxNudge
		if maxN <= 0 {
			maxN = 3
		}
		if dg.NudgeCount >= maxN {
			continue
		}
		return dg
	}
	return nil
}

// cosValueStreamTop 总览前两层：一句话（V-06）→ 建议条 ≤3（V-04 基础版；看单 + 有委托时催办）。
func (a *App) cosValueStreamTop(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosWorkbenchGet()
	if st.data == nil || st.data.ValueStream == nil || !st.data.ValueStream.Available {
		return
	}
	vs := st.data.ValueStream
	ui.Column(c).FillWidth().Shrink(0).Padding(2, 12, 0, 12).Children(func() {
		ui.Text(c, cosValueStreamHeadline(vs)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Wrap()
		// Lead 15:25 确认：样本缺停留时长时按 红→黄 + 样本序；必须标口径，不冒充停留时长/ML。
		ui.Text(c, "排序口径（P0）：严重度（红→黄）+ 样本序；非 ML、非停留时长（停留时长缺源，D-11 待拍）。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		sugs := cosValueStreamSuggestions(vs)
		if len(sugs) == 0 {
			ui.Text(c, "建议条：当前没有红/黄环可给建议（不编）。").FontSize(textXs).
				TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
			return
		}
		ui.Text(c, "建议条（≤3，同单取最严；动作来自规则口径）").FontSize(textXs).
			TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
		for i := range sugs {
			g := sugs[i]
			order := g.OrderNo
			if strings.TrimSpace(order) == "" {
				order = g.ExternalID
			}
			line := fmt.Sprintf("%s（%s）%s，建议%s；否则按 SLA 升级（T+2h 岗位经理 / T+24h owner）。",
				orDash(order), orDash(g.Customer), orDash(g.Title), orDash(g.Action))
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(2, 0, 0, 0).Children(func() {
				ui.Text(c, line).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(2).Wrap()
				if strings.TrimSpace(g.ExternalID) != "" {
					ui.Button(c.Key(s.key("vs-sug-order-"+itoa(i))), "看单").Shrink(0).OnClick(func() {
						a.cosOpenOrderByNo(s, g.ExternalID)
					})
				}
				if dg := cosDelegationForOrder(st, g.ExternalID); dg != nil && s != nil && s.client != nil && s.client.cosCanOperate() {
					dgID := dg.ID
					ui.Button(c.Key(s.key("vs-sug-nudge-"+itoa(i))), "催办").Shrink(0).OnClick(func() {
						a.cosDelegationNudgeNow(s, dgID)
					})
				}
			})
		}
	})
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
			head := fmt.Sprintf("红 %d · 黄 %d · 绿 %d · 未接入 %d",
				vs.Summary.Red, vs.Summary.Yellow, vs.Summary.Green, vs.Summary.Unavailable)
			if vs.Summary.SignalOnly > 0 {
				head += fmt.Sprintf(" · 仅信号 %d", vs.Summary.SignalOnly)
			}
			ui.Text(c, head).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		})
		if !vs.Available {
			ui.Text(c, "当前租户没有盛包 waylink 插件：11 环全部未接入（不造假数）。").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			return
		}
		if vs.ThresholdsStatus != "" {
			ui.Text(c, "阈值/SLA："+vs.ThresholdsStatus+"（D-11 数字在配置；缺源时间戳的规则不套阈值，不另造轴）").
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
				if r.Signal != nil {
					sig := r.Signal
					val := "—"
					if strings.TrimSpace(sig.Display) != "" {
						val = sig.Display
					} else if sig.Value != nil {
						val = fmt.Sprintf("%d", *sig.Value)
					}
					line := fmt.Sprintf("%s %s %s（%s）· 停留 — · 达成率 — · 等待 —（需新增）",
						orDash(sig.Label), val, orDash(sig.Unit), orDash(sig.Source))
					if r.SLA != nil && strings.TrimSpace(r.SLA.Label) != "" {
						line += " · SLA " + r.SLA.Label
					}
					ui.Text(c, line).
						FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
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
				if r.SLA != nil && strings.TrimSpace(r.SLA.Label) != "" {
					cells += " · SLA " + r.SLA.Label
				}
				ui.Text(c, cells).FontSize(textXs).TextColor(p.MutedForeground).
					Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				fullCount := len(r.Samples)
				if r.Cells.InProgress != nil {
					fullCount = *r.Cells.InProgress
				}
				if fullCount > 0 {
					label := fmt.Sprintf("看 %d 单 ▾", fullCount)
					if st.streamOpen[ring] {
						label = "收起 ▴"
					}
					ui.Button(c.Key(s.key("vs-open-"+ring)), label).Shrink(0).OnClick(func() {
						a.cosValueStreamToggleRing(s, ring)
					})
				}
			})
			if (!r.Connected || r.Signal != nil) && r.Missing != "" {
				ui.Text(c, r.Missing).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
			}
			if st.streamOpen[ring] {
				// P0-2 第三增量：环下钻 → 完整问题单列表（订单×命中规则）；加载中/失败用快照样本兜底。
				if is := st.issues[ring]; is != nil {
					a.cosValueStreamIssueList(c, s, p, ring, is)
				} else if st.issuesLoading[ring] {
					ui.Text(c, "该环完整问题单加载中…").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
					a.cosValueStreamSampleList(c, s, p, ring, r.Samples)
				} else if msg := st.issuesErr[ring]; msg != "" {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(2, 0, 0, 0).Children(func() {
						ui.Text(c, "完整问题单拉取失败："+msg).FontSize(textXs).TextColor(p.MutedForeground).
							Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
						ui.Button(c.Key(s.key("vs-issues-retry-"+ring)), "重试").Shrink(0).OnClick(func() {
							a.cosValueStreamLoadIssues(s, ring)
						})
					})
					a.cosValueStreamSampleList(c, s, p, ring, r.Samples)
				} else {
					a.cosValueStreamSampleList(c, s, p, ring, r.Samples)
				}
				ui.Text(c, orDash(r.Missing)).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).MaxLines(1).Ellipsis("…")
			}
		}
		if vs.Note != "" {
			ui.Text(c, vs.Note).FontSize(textXs).TextColor(p.MutedForeground).LineHeight(lhXs).Margin(4, 0, 0, 0).Wrap()
		}
	})
}

// cosValueStreamRingIssues 拉某一环的完整问题单列表（GET /value-stream/{ring}/issues；只读）。
func (c *cosClient) cosValueStreamRingIssues(ring string, limit, offset int) (*cosValueStreamIssues, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	path := fmt.Sprintf("/v1/tenants/%s/value-stream/%s/issues?limit=%d&offset=%d", tenant, ring, limit, offset)
	resp, err := c.do("GET", path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		if resp.StatusCode == 404 {
			return nil, cosErrf(404, "没有该环的问题单列表（环号不识别）")
		}
		return nil, cosErrf(resp.StatusCode, "问题单列表拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosValueStreamIssues
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// cosValueStreamToggleRing 点「看 N 单」：展开则拉该环完整问题单（一次 50 单，可继续翻）。
func (a *App) cosValueStreamToggleRing(s *cosPanel, ring string) {
	st := cosWorkbenchGet()
	if st.streamOpen[ring] {
		delete(st.streamOpen, ring)
		return
	}
	st.streamOpen[ring] = true
	if st.issues[ring] == nil && !st.issuesLoading[ring] && st.issuesErr[ring] == "" {
		a.cosValueStreamLoadIssues(s, ring)
	}
}

// cosValueStreamLoadIssues 拉该环下一批问题单（offset=已加载数；首页 offset=0）。
func (a *App) cosValueStreamLoadIssues(s *cosPanel, ring string) {
	if s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	st := cosWorkbenchGet()
	if st.issuesLoading[ring] {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	offset := 0
	if prev := st.issues[ring]; prev != nil {
		offset = len(prev.Items)
	}
	client := s.client
	st.issuesLoading[ring] = true
	st.issuesErr[ring] = ""
	go func() {
		res, err := client.cosValueStreamRingIssues(ring, 50, offset)
		a.cosMutateState(s, func() {
			delete(st.issuesLoading, ring)
			if cur2, _ := client.tenantInfo(); cur2 != cur {
				return
			}
			if err != nil {
				st.issuesErr[ring] = err.Error()
				return
			}
			st.issuesErr[ring] = ""
			if prev := st.issues[ring]; prev != nil && offset > 0 {
				prev.Items = append(prev.Items, res.Items...)
				prev.Total, prev.Limit, prev.Offset = res.Total, res.Limit, res.Offset
			} else {
				st.issues[ring] = res
			}
		})
	}()
}

func cosValueStreamRuleParts(rules []cosValueStreamRule) string {
	parts := make([]string, 0, len(rules))
	for _, rule := range rules {
		label := rule.Rule
		if rule.Title != "" {
			label += " " + rule.Title
		}
		parts = append(parts, label)
	}
	return strings.Join(parts, " / ")
}

// cosValueStreamSampleList 快照里的前 5 条样本（完整列表加载中/失败时兜底）。
func (a *App) cosValueStreamSampleList(c *ui.Context, s *cosPanel, p *theme.Palette, ring string, samples []cosValueStreamSample) {
	if len(samples) == 0 {
		ui.Text(c, "该环当前无命中订单（快照样本为空）。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		return
	}
	for si := range samples {
		smp := samples[si]
		line := fmt.Sprintf("单 %s（%s）· %s · %s", orDash(smp.OrderNo), orDash(smp.ExternalID),
			orDash(smp.Customer), cosValueStreamRuleParts(smp.Rules))
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(2, 0, 0, 0).Children(func() {
			ui.Text(c, line).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if strings.TrimSpace(smp.ExternalID) != "" {
				ui.Button(c.Key(s.key("vs-order-"+ring+"-"+itoa(si))), "去订单").Shrink(0).OnClick(func() {
					a.cosOpenOrderByNo(s, smp.ExternalID)
				})
			}
		})
	}
}

// cosValueStreamIssueList 某一环的完整问题单列表（订单×问题，含命中规则/客户；可继续翻页）。
func (a *App) cosValueStreamIssueList(c *ui.Context, s *cosPanel, p *theme.Palette, ring string, is *cosValueStreamIssues) {
	ui.Text(c, fmt.Sprintf("该环完整问题单：共 %d 单（排序：严重度→超期天数→命中数→单号）· 已显示 %d 单",
		is.Total, len(is.Items))).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(4, 0, 0, 0)
	if len(is.Items) == 0 {
		ui.Text(c, "该环当前无命中订单。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		return
	}
	for ii := range is.Items {
		item := is.Items[ii]
		line := fmt.Sprintf("单 %s（%s）· %s · %s", orDash(item.OrderNo), orDash(item.ExternalID),
			orDash(item.Customer), cosValueStreamRuleParts(item.Rules))
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(2, 0, 0, 0).Children(func() {
			ui.Text(c, line).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if strings.TrimSpace(item.ExternalID) != "" {
				ui.Button(c.Key(s.key("vs-issue-order-"+ring+"-"+itoa(ii))), "去订单").Shrink(0).OnClick(func() {
					a.cosOpenOrderByNo(s, item.ExternalID)
				})
			}
		})
	}
	remaining := is.Total - len(is.Items)
	if remaining > 0 {
		step := remaining
		if step > 50 {
			step = 50
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.Text(c, fmt.Sprintf("其余 %d 单未显示（每次最多拉 50 单）。", remaining)).FontSize(textXs).
				TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			label := fmt.Sprintf("再看 %d 单 ▾", step)
			if st := cosWorkbenchGet(); st.issuesLoading[ring] {
				label = "加载中…"
			}
			ui.Button(c.Key(s.key("vs-issues-more-"+ring)), label).Shrink(0).OnClick(func() {
				a.cosValueStreamLoadIssues(s, ring)
			})
		})
	}
}
