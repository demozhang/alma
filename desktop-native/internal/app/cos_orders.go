package app

// COS 主栏功能区 P2 · 订单监控分区（2026-12-27，设计：commitment-os
// docs/plans/2026-12-27-COS-Alma-功能区与整体UI设计.md §4 功能分区表）。
//
// 盛包订单全链路只读看板：今日新单/今日已完成 hero + 存量阶段分布 +
// 今日任务四卡（备货/发货/验收/关单，含到期/超期/未排期）+ 备货/验收时长
// + 数据边界 caveats。只读聚合，不新造写操作、不新造后端 API。
//
// 真值（2026-12-27 实测钉死，全文见 worktree 根 PROBE-orders.md）：
//   GET /v1/tenants/{t}/app-plugins/shengbao-waylink/order-lifecycle
//     → {schema_version:"shengbao.order-lifecycle.v1", generated_at, business_day,
//        tenant_id, plugin_id,
//        today:{order_count,previous_day_count,amount_total_cents(分),amount_covered,stages[{key,label,count}]},
//        today_done:{picked_orders,receipts_uploaded,receipts_review_pending,receipts_writeback_done,workflows_closed},
//        stock:{total,stages[],acceptance{...}},
//        tasks[4]:{key,label,action_hint,count,overdue,due_today,unscheduled,rule_counts{},samples[]},
//        durations:{pick/*:avg|median_hours 可为 null（缺数据不是 0）, receipt/...},
//        workflow_map[R1..R8], workflow:{total_open,manual_pending}, caveats[6]}
//   盛包专属：别的租户 404 PLUGIN_NOT_FOUND → 如实空态（照 P1 brief 的写法）。
//   day/limit 为可选 query（limit 只裁 tasks[].samples）。
//
// 状态纪律（简报硬规矩）：本分区状态是本文件包级单例 cosordersSt，
// 不动 cosPanel 结构体；换/退租户后靠 board.TenantID 与当前租户比对判脏。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ---- 数据模型 ----

type cosOrdersStage struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

type cosOrdersTask struct {
	Key         string         `json:"key"`
	Label       string         `json:"label"`
	ActionHint  string         `json:"action_hint"`
	Count       int            `json:"count"`
	Overdue     int            `json:"overdue"`
	DueToday    int            `json:"due_today"`
	Unscheduled int            `json:"unscheduled"`
	RuleCounts  map[string]int `json:"rule_counts"`
}

type cosOrdersStat struct {
	Sample  int      `json:"sample"`
	AvgHrs  *float64 `json:"avg_hours"`
	MedianH *float64 `json:"median_hours"`
}

type cosOrdersBoard struct {
	SchemaVersion string `json:"schema_version"`
	GeneratedAt   string `json:"generated_at"`
	BusinessDay   string `json:"business_day"`
	TenantID      string `json:"tenant_id"`
	Today         struct {
		BusinessDay      string           `json:"business_day"`
		OrderCount       int              `json:"order_count"`
		PreviousDay      string           `json:"previous_day"`
		PreviousDayCount int              `json:"previous_day_count"`
		AmountTotalCents int64            `json:"amount_total_cents"`
		AmountCovered    int              `json:"amount_covered"`
		Stages           []cosOrdersStage `json:"stages"`
	} `json:"today"`
	TodayDone struct {
		PickedOrders          int `json:"picked_orders"`
		ReceiptsUploaded      int `json:"receipts_uploaded"`
		ReceiptsReviewPending int `json:"receipts_review_pending"`
		ReceiptsWritebackDone int `json:"receipts_writeback_done"`
		WorkflowsClosed       int `json:"workflows_closed"`
	} `json:"today_done"`
	Stock struct {
		Total      int              `json:"total"`
		Stages     []cosOrdersStage `json:"stages"`
		Acceptance struct {
			ShippedWaiting    int `json:"shipped_waiting"`
			PartialSigned     int `json:"partial_signed"`
			Signed            int `json:"signed"`
			SignedWithReceipt int `json:"signed_with_receipt"`
			SignedWithoutRcpt int `json:"signed_without_receipt"`
			ReceiptsTotal     int `json:"receipts_total"`
		} `json:"acceptance"`
	} `json:"stock"`
	Tasks     []cosOrdersTask `json:"tasks"`
	Durations struct {
		WindowDays int `json:"window_days"`
		Pick       struct {
			OrderToStart    cosOrdersStat `json:"order_to_start"`
			StartToComplete cosOrdersStat `json:"start_to_complete"`
			OrderToComplete cosOrdersStat `json:"order_to_complete"`
		} `json:"pick"`
		Receipt struct {
			OrderToReceipt cosOrdersStat `json:"order_to_receipt"`
		} `json:"receipt"`
	} `json:"durations"`
	Workflow struct {
		TotalOpen     int `json:"total_open"`
		ManualPending int `json:"manual_pending"`
	} `json:"workflow"`
	Caveats []string `json:"caveats"`
}

// ---- 客户端只读方法（同类型方法分散在多个文件，Go 允许）----

// orderLifecycle 拉盛包订单全链路看板；别的租户 404，调用方如实空态。
func (c *cosClient) orderLifecycle() (*cosOrdersBoard, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	resp, err := c.do("GET", "/v1/tenants/"+tenant+"/app-plugins/shengbao-waylink/order-lifecycle", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		if resp.StatusCode == 404 {
			return nil, cosErrf(404, "当前租户没有该数据源（盛包插件专属）")
		}
		return nil, cosErrf(resp.StatusCode, "订单监控拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosOrdersBoard
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- 分区状态（包级单例；不动 cosPanel）----

const cosSecOrders = "orders"

type cosordersState struct {
	board   *cosOrdersBoard
	err     string
	errOn   string // 出错时所在租户：同租户不自动重试（避免每帧重拉），换租户重判
	loading bool
}

var cosordersSt *cosordersState

// cosordersEnsure 进入/刷新订单监控分区：还没拉过、或换过租户（board/err
// 所属租户对不上当前）就拉一次；加载中不打重，同租户出错不自动重试。
// 视图每帧调它也无妨——数据在手或加载中都立即返回。
func (a *App) cosordersEnsure(s *cosPanel) {
	if cosordersSt == nil {
		cosordersSt = &cosordersState{}
	}
	st := cosordersSt
	cur, _ := s.client.tenantInfo()
	if st.loading || cur == "" {
		return
	}
	if st.board != nil && st.board.TenantID == cur {
		return // 当前租户的数据已在手
	}
	if st.err != "" && st.errOn == cur {
		return // 同租户已报过错（如 404 无数据源），等换租户或手动刷新
	}
	st.loading, st.err = true, ""
	go func() {
		bd, err := cosFetchRetry2(func() (*cosOrdersBoard, error) { return s.client.orderLifecycle() })
		if err != nil && a.cosAuthGone(s, err) {
			return // 阶段三：401 自愈回登录页
		}
		a.cosMutateState(s, func() {
			st.loading = false
			if err != nil {
				st.board, st.err, st.errOn = nil, err.Error(), cur
				return
			}
			st.board, st.err, st.errOn = bd, "", ""
		})
	}()
}

// ---- 视图 ----

// cosordersContent 订单监控分区：错误空态 / 加载 / hero 两行 + 存量分布 + 任务四卡 + 时长 + caveats。
func (a *App) cosordersContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosordersSt
	if st == nil {
		cosordersSt = &cosordersState{}
		st = cosordersSt
	}
	a.cosordersEnsure(s)
	if st.err != "" && st.board == nil {
		ui.Column(c).Children(func() {
			cosErrLine(c, p, st.err)
			ui.Text(c, "换到盛包租户可看订单监控").FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 12, 0, 12)
			ui.Row(c).FillWidth().Padding(0, 12, 12, 12).Children(func() { a.cosSwitchToShengbaoBtn(c, s, p) })
		})
		return
	}
	if st.board == nil {
		cosLoadingLine(c, p)
		return
	}
	bd := st.board
	ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 0, 12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "业务日 "+bd.BusinessDay+" · 更新于 "+cosalertsTime(bd.GeneratedAt)).
			FontSize(11).TextColor(p.MutedForeground).Grow(1).MaxLines(1)
		// 「问 Agent」头部按钮已删（单 X）：入口唯一=底部常驻对话框；hero 卡有「问助手」。
	})
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).Padding(12).Children(func() {
			// hero 行 1：今日新单 + 金额（主卡补「问助手」，预填该卡关键数字，创始人单 X）
			a.cosOrdersCard(c, p, func() {
				ro := bd.Today
				ui.Text(c, fmt.Sprintf("今日新单 %d（%s：%d）· 金额 ¥%.2f（%d 单有金额）",
					ro.OrderCount, ro.PreviousDay, ro.PreviousDayCount,
					float64(ro.AmountTotalCents)/100, ro.AmountCovered)).
					FontSize(textBody).TextColor(p.Foreground)
				ui.Row(c).FillWidth().Margin(6, 0, 0, 0).Justify(ui.End).Children(func() {
					a.cosAskCardBtn(c, s, s.key("orders-ask-hero"), cosSecOrders, a.cosAskPromptOrders(s))
				})
			})
			// hero 行 2：今日已完成
			a.cosOrdersCard(c, p, func() {
				td := bd.TodayDone
				ui.Text(c, fmt.Sprintf("今日已完成：拣货 %d · 回单上传 %d（待审 %d，已回写 %d）· 流程关单 %d",
					td.PickedOrders, td.ReceiptsUploaded, td.ReceiptsReviewPending,
					td.ReceiptsWritebackDone, td.WorkflowsClosed)).
					FontSize(textSm).TextColor(p.Foreground)
			})
			// 存量阶段分布
			a.cosOrdersCard(c, p, func() {
				ui.Text(c, fmt.Sprintf("存量 %d 单 · 阶段分布", bd.Stock.Total)).FontSize(textSm).TextColor(p.Foreground)
				for _, sg := range bd.Stock.Stages {
					ui.Text(c, fmt.Sprintf("%s %d", sg.Label, sg.Count)).
						FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
				}
				ac := bd.Stock.Acceptance
				ui.Text(c, fmt.Sprintf("验收面：已发货待验收 %d · 部分验收 %d · 已验收 %d（带回单 %d / 无回单 %d）",
					ac.ShippedWaiting, ac.PartialSigned, ac.Signed, ac.SignedWithReceipt, ac.SignedWithoutRcpt)).
					FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0).Wrap()
			})
			// 今日任务四卡（备货/发货/验收/关单）
			for _, t := range bd.Tasks {
				a.cosOrdersCard(c, p, func() {
					ui.Row(c).FillWidth().Children(func() {
						ui.Text(c, "今日任务 · "+t.Label).FontSize(textSm).TextColor(p.Foreground).Grow(1).MinWidth(0)
						ui.Text(c, fmt.Sprintf("%d 单", t.Count)).FontSize(textSm).TextColor(p.Foreground).Shrink(0)
					})
					// 每张卡固定显示超期/今日到期（0 也如实写出）；未排期有才加。
					// 超期>0 红色（错误语义，单 Y 状态色统一）；其余灰。
					parts := []string{
						fmt.Sprintf("超期 %d", t.Overdue),
						fmt.Sprintf("今日到期 %d", t.DueToday),
					}
					if t.Unscheduled > 0 {
						parts = append(parts, fmt.Sprintf("未排期 %d", t.Unscheduled))
					}
					lineCol := p.MutedForeground
					if t.Overdue > 0 {
						lineCol = p.Destructive
					}
					ui.Text(c, strings.Join(parts, " · ")).FontSize(textXs).TextColor(lineCol).Margin(4, 0, 0, 0)
					if len(t.RuleCounts) > 0 {
						rs := make([]string, 0, len(t.RuleCounts))
						for r, n := range t.RuleCounts {
							rs = append(rs, fmt.Sprintf("%s %d", r, n))
						}
						ui.Text(c, "规则命中："+strings.Join(rs, " · ")).
							FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
					}
					if strings.TrimSpace(t.ActionHint) != "" {
						ui.Text(c, t.ActionHint).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).MaxLines(2).Wrap()
					}
				})
			}
			// 备货/验收时长（null=缺数据，不是 0；缺了如实说）
			a.cosOrdersCard(c, p, func() {
				ui.Text(c, fmt.Sprintf("时长（近 %d 天）", bd.Durations.WindowDays)).FontSize(textSm).TextColor(p.Foreground)
				pick := bd.Durations.Pick.OrderToComplete
				if pick.Sample > 0 && pick.AvgHrs != nil && pick.MedianH != nil {
					ui.Text(c, fmt.Sprintf("备货：下单→拣完 均 %.1f h / 中位 %.1f h（%d 单）", *pick.AvgHrs, *pick.MedianH, pick.Sample)).
						FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
				} else {
					ui.Text(c, "备货：近 "+fmt.Sprint(bd.Durations.WindowDays)+" 天无完成样本").
						FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
				}
				rc := bd.Durations.Receipt.OrderToReceipt
				if rc.Sample > 0 && rc.AvgHrs != nil && rc.MedianH != nil {
					ui.Text(c, fmt.Sprintf("验收：下单→上传回单 均 %.1f h / 中位 %.1f h（%d 单）", *rc.AvgHrs, *rc.MedianH, rc.Sample)).
						FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
				} else {
					ui.Text(c, "验收：近 "+fmt.Sprint(bd.Durations.WindowDays)+" 天无回单样本").
						FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
				}
			})
			// 数据边界 caveats（条数提示 + 原文小字）
			if len(bd.Caveats) > 0 {
				a.cosOrdersCard(c, p, func() {
					ui.Text(c, fmt.Sprintf("数据边界说明 %d 条", len(bd.Caveats))).FontSize(textSm).TextColor(p.Foreground)
					for i, cv := range bd.Caveats {
						ui.Text(c, fmt.Sprintf("%d. %s", i+1, cv)).
							FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
					}
				})
			}
			ui.Text(c, fmt.Sprintf("流程实例 %d 条开放 · 人工待办 %d · 数据更新于 %s",
				bd.Workflow.TotalOpen, bd.Workflow.ManualPending, cosalertsTime(bd.GeneratedAt))).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 8)
		})
	})
}

func (a *App) cosOrdersCard(c *ui.Context, p *theme.Palette, children func()) ui.Element {
	card := cvCard(c, p)
	card.Margin(0, 0, 8, 0)
	card.Children(children)
	return card
}
