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
	"sort"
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
	// Samples 任务样例行（控制台「待办任务」同源，2026-12-28 创始人「映射过来
	// 就行」；服务端 limit 只裁 samples，实测每任务回 8 条，视图只展前 4）。
	Samples []cosOrdersTaskSample `json:"samples"`
}

// cosOrdersTaskSample 任务样例行（order-lifecycle tasks[].samples，2026-12-28 curl 实测）。
type cosOrdersTaskSample struct {
	OrderNo      string   `json:"order_no"`
	Customer     string   `json:"customer"`
	Goods        string   `json:"goods"`
	Status       string   `json:"status"`
	StatusLabel  string   `json:"status_label"`
	StageLabel   string   `json:"stage_label"`
	BusinessDate string   `json:"business_date"`
	AgeDays      int      `json:"age_days"`
	PlannedDate  string   `json:"planned_date"`
	DueState     string   `json:"due_state"`
	OverdueDays  *int     `json:"overdue_days"`
	RuleIDs      []string `json:"rule_ids"`
}

// cosOrdersTaskDueText 样例行到期文案（照控制台 slack.html due 分支：
// overdue→超期 N 天 / today→今日到期 / open_workflow→流程办理中 / 其余→计划日
// 或业务日；超期天数缺失如实「超期」不编数）。纯函数，测试靶。
func cosOrdersTaskDueText(s cosOrdersTaskSample) string {
	switch s.DueState {
	case "overdue":
		if s.OverdueDays != nil {
			return fmt.Sprintf("超期 %d 天", *s.OverdueDays)
		}
		return "超期"
	case "today":
		return "今日到期"
	case "open_workflow":
		return "流程办理中"
	default:
		if strings.TrimSpace(s.PlannedDate) != "" {
			return "计划 " + s.PlannedDate
		}
		return "业务日 " + orDash(s.BusinessDate)
	}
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
	return c.orderLifecycleDay("")
}

// orderLifecycleDay 同上，可指定业务日（后端真值：order-lifecycle?day= 参数存在，
// 校验 YYYY-MM-DD 样式；空 = 后端默认今天）。
func (c *cosClient) orderLifecycleDay(day string) (*cosOrdersBoard, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	path := "/v1/tenants/" + tenant + "/app-plugins/shengbao-waylink/order-lifecycle"
	if d := strings.TrimSpace(day); d != "" {
		path += "?day=" + urlQueryEscape(d)
	}
	resp, err := c.do("GET", path, nil)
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

// cosordersContent 订单分区入口（2026-12-30 原型 v1「订单中心」）：
// 主视图 = 新订单中心（左搜索/订单结果，右订单头 + 这单的任务 + 生命周期）；
// 旧页面（阶段分布 + 今日任务 + 订单列表）原样保留在页内「阶段总览」tab，旧能力不丢。
func (a *App) cosordersContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosOrderCenterPage(c, s, p)
}

// cosordersStageContent 旧订单监控分区（现「阶段总览」tab）：
// 错误空态 / 加载 / hero 两行 + 存量分布 + 任务四卡 + 时长 + caveats + 旧订单列表。
// 不动内部行为/写入口，只把入口函数改名，防止旧能力被新订单中心替换掉。
func (a *App) cosordersStageContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosordersSt
	if st == nil {
		cosordersSt = &cosordersState{}
		st = cosordersSt
	}
	a.cosordersEnsure(s)
	if st.err != "" && st.board == nil {
		ui.Column(c).Children(func() { cosErrLine(c, p, st.err) })
		return
	}
	if st.board == nil {
		cosLoadingLine(c, p)
		return
	}
	bd := st.board
	ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 2, 12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "订单到哪一步了：阶段分布 + 今日任务（备货/发货/验收/关单）").
			FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
	})
	ui.Row(c).FillWidth().Shrink(0).Padding(12, 0, 0, 12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "业务日 "+bd.BusinessDay+" · 更新于 "+cosalertsTime(bd.GeneratedAt)).
			FontSize(11).TextColor(p.MutedForeground).Grow(1).MaxLines(1)
		// 全新下单入口（创始人 2026-12-28「弹出下单框，确认直接下单，不要再去 web 端」）。
		a.cosQuickOrderBtn(c, s, p)
		// 卸货确认（照片→审批）入口：订单分区头部小按钮（创始人「这个最好能操作」）。
		// 只读角色不出现写入口（与订单中心同口径）。
		if s.client == nil || s.client.cosCanOperate() {
			a.cosUnloadEntryBtn(c, s, p, "unload-entry-orders")
		}
	})
	// 全新下单弹框面板（open 才画）——确认后直接发 #上线·下单。
	a.cosQuickOrderPanel(c, s, p)
	// 卸货确认面板（与工作台同一块，open 才画）。
	a.cosUnloadPanel(c, s, p)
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
			// 存量阶段分布（运营 IA：横向色条一眼看结构 + 下方紧凑图例）
			a.cosOrdersCard(c, p, func() {
				ui.Text(c, fmt.Sprintf("存量 %d 单 · 阶段分布", bd.Stock.Total)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground)
				// 横向分色条：段宽 ∝ 计数（total=0 不画不强求）。
				if bd.Stock.Total > 0 && len(bd.Stock.Stages) > 0 {
					bar := ui.Row(c).FillWidth().Height(8).Radius(4).Clip().Margin(6, 0, 0, 0)
					bar.Children(func() {
						tints := []ui.Color{p.Destructive, cvIndAmber(p), p.Primary, cosIndGreen(p), p.MutedForeground}
						for i, sg := range bd.Stock.Stages {
							if sg.Count <= 0 {
								continue
							}
							w := float32(sg.Count) * 100 / float32(bd.Stock.Total)
							ui.Box(c).WidthPercent(w).Height(8).Background(tints[i%len(tints)].Alpha(0.75))
						}
					})
				}
				// 图例：色点+label+计数（紧凑一行一项，自动换行）。
				legend := ui.Row(c).FillWidth().Wrap().GapX(10).GapY(2).Margin(4, 0, 0, 0)
				legend.Children(func() {
					tints := []ui.Color{p.Destructive, cvIndAmber(p), p.Primary, cosIndGreen(p), p.MutedForeground}
					for i, sg := range bd.Stock.Stages {
						ui.Row(c).AlignItems(ui.Center).Gap(3).Children(func() {
							ui.Box(c).Width(6).Height(6).Radius(3).Background(tints[i%len(tints)].Alpha(0.75))
							ui.Text(c, fmt.Sprintf("%s %d", sg.Label, sg.Count)).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1)
						})
					}
				})
				ac := bd.Stock.Acceptance
				ui.Text(c, fmt.Sprintf("验收面：已发货待验收 %d · 部分验收 %d · 已验收 %d（带回单 %d / 无回单 %d）",
					ac.ShippedWaiting, ac.PartialSigned, ac.Signed, ac.SignedWithReceipt, ac.SignedWithoutRcpt)).
					FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0).Wrap()
			})
			// 今天要完成 / 跟进的任务（2026-12-28 创始人「无人车和盛包这些功能
			// 映射过来就行」：控制台「待办任务」页 tasks[] 逐任务一张卡——任务名
			// +计数+今日到期/超期/未排期/规则 chip + 动作提示 + 前 4 条样例订单
			// （点单号→下方订单列表按单号搜；只读，不新造写口）。
			if len(bd.Tasks) > 0 {
				for _, t := range bd.Tasks {
					t := t
					a.cosOrdersCard(c, p, func() {
						a.cosOrdersTaskBlock(c, s, p, t)
					})
				}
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
			// 数据边界 caveats（运营 IA：默认折叠「数据边界说明（N 条）▸」，点开看原文）
			if len(bd.Caveats) > 0 {
				a.cosOrdersCard(c, p, func() {
					key := "orders-caveats"
					full := cosapprUI().expanded[key]
					label := fmt.Sprintf("数据边界说明（%d 条）▸", len(bd.Caveats))
					if full {
						label = fmt.Sprintf("数据边界说明（%d 条）▾", len(bd.Caveats))
					}
					tb := ui.ButtonBase(c.Key(s.key(key))).Shrink(0).Label(label)
					tb.Children(func() {
						ui.Text(c, label).FontSize(textXs).TextColor(p.MutedForeground)
					})
					if tb.Clicked() {
						ast := cosapprUI()
						if ast.expanded[key] {
							delete(ast.expanded, key)
						} else {
							ast.expanded[key] = true
						}
					}
					if full {
						for i, cv := range bd.Caveats {
							ui.Text(c, fmt.Sprintf("%d. %s", i+1, cv)).
								FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
						}
					}
				})
			}
			// 「订单」列表区（2026-12-28 派单 B）：order-progress 分页 20/页 + 状态筛选 +
			// 搜索 + 点行看单笔生命周期（只读；现有卡片全保留）。
			a.cosOrdersCard(c, p, func() {
				ui.Text(c, "订单").FontSize(cosTitle).FontWeight(600).TextColor(p.Foreground)
				a.cosOrdersTabView(c, s, p)
			})
			ui.Text(c, fmt.Sprintf("流程实例 %d 条开放 · 人工待办 %d · 数据更新于 %s",
				bd.Workflow.TotalOpen, bd.Workflow.ManualPending, cosalertsTime(bd.GeneratedAt))).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 8)
		})
	})
	a.cosOrdersDueDetailOverlay(c, s, p)
}

func (a *App) cosOrdersCard(c *ui.Context, p *theme.Palette, children func()) ui.Element {
	card := cvCard(c, p)
	card.Margin(0, 0, 8, 0)
	card.Children(children)
	return card
}

// cosOrdersTaskBlock 一张任务卡（照控制台「待办任务」块 1:1 映射）：
// 标题行（任务名+计数+今日到期/超期/未排期 chip+规则 chip）→ 动作提示 →
// 样例订单行（前 4 条；点单号把下方订单列表设为该单号搜索）。
func (a *App) cosOrdersTaskBlock(c *ui.Context, s *cosPanel, p *theme.Palette, t cosOrdersTask) {
	ei := func(txt string, ink ui.Color) {
		g2Badge(c, txt, ink, ui.Color{}, p.Border)
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
		ui.Text(c, t.Label).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).MaxLines(1)
		ui.Text(c, fmt.Sprintf("%d 单", t.Count)).FontSize(textSm).FontWeight(600).TextColor(p.Primary).MaxLines(1)
		if t.DueToday > 0 {
			ei(fmt.Sprintf("今日到期 %d", t.DueToday), cvIndAmber(p))
		}
		if t.Overdue > 0 {
			ei(fmt.Sprintf("已超期 %d", t.Overdue), p.Destructive)
		}
		if t.Unscheduled > 0 {
			ei(fmt.Sprintf("未排期 %d", t.Unscheduled), p.MutedForeground)
		}
		// 规则 chip：key 排序（map 顺序不稳，展示要稳）。
		if len(t.RuleCounts) > 0 {
			ks := make([]string, 0, len(t.RuleCounts))
			for k := range t.RuleCounts {
				ks = append(ks, k)
			}
			sort.Strings(ks)
			for _, k := range ks {
				ei(fmt.Sprintf("%s %d", k, t.RuleCounts[k]), p.MutedForeground)
			}
		}
	})
	if strings.TrimSpace(t.ActionHint) != "" {
		ui.Text(c, t.ActionHint).FontSize(textXs).TextColor(p.MutedForeground).
			Margin(3, 0, 0, 0).MaxLines(2).Wrap()
	}
	samples := t.Samples
	if len(samples) > 4 {
		samples = samples[:4]
	}
	if len(samples) == 0 {
		ui.Text(c, "当前没有这类任务。").FontSize(textXs).TextColor(p.MutedForeground).
			Margin(3, 0, 0, 0).MaxLines(1)
		return
	}
	for i := range samples {
		x := samples[i]
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
			ob := ui.ButtonBase(c.Key(s.key("task-" + t.Key + "-" + x.OrderNo))).Shrink(0).
				Label(x.OrderNo)
			ob.Children(func() {
				ui.Text(c, orDash(x.OrderNo)).FontSize(textXs).TextColor(p.Primary).MaxLines(1)
			})
			if ob.Clicked() {
				// 点单号→下方「订单」列表按单号搜（同一分区内，不新造页面）。
				lst := cosOrdersListState()
				lst.q, lst.status, lst.rule = x.OrderNo, "", ""
				cosListSyncPrev(&lst.q) // 外部直改同步探测基线，避免 q 防抖误报变化再拉一次
				a.cosOrderListReload(s, lst)
			}
			who := orDash(x.Customer)
			if strings.TrimSpace(x.Goods) != "" {
				who += " · " + x.Goods
			}
			ui.Text(c, who).FontSize(textXs).TextColor(p.MutedForeground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if lb := strings.TrimSpace(x.StatusLabel); lb != "" {
				ei(lb, p.MutedForeground)
			}
			due := cosOrdersTaskDueText(x)
			if cosOrdersTaskOverdueClickable(x) {
				db := ui.ButtonBase(c.Key(s.key("task-due-" + t.Key + "-" + x.OrderNo))).Shrink(0).
					Label(due + " ›")
				db.Children(func() {
					ui.Text(c, due).FontSize(textXs).TextColor(p.Destructive).MaxLines(1)
					ui.Text(c, " ›").FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1)
				})
				if db.Clicked() {
					a.cosOrdersDueDetailOpen(s, x)
				}
			} else {
				ui.Text(c, due).FontSize(textXs).
					TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			}
		})
	}
}

// ---- 客户端「全新下单」弹框（创始人 2026-12-28）----
//
// 「在客户端弹出下单框，确认直接下单，不要再去 web 端」。
// 填 客户/商品/数量/交货日期/收货人/电话/地址 → 拼成与 Web「生成下单语句」同格式的句子
// （cosReorderSentence）→ 人点「确认发送」→ POST /slack/channels/fulfillment/messages
// （与 Web「盛包下单→发送」同接口，身份=当前登录租户账号）→「已发到 #上线·下单」。
// 备注：发出=频道下单草稿；把单真正录进 waylink 仍要人做（平台无建单接口）。

type cosQuickOrderState struct {
	open   bool
	fields [7]string // customer/goods/qty/date/recv/phone/addr
	err    string
	busy   bool
	pickC  *cosQuickPickState // 客户候选（cos_quick_pick.go）
	pickP  *cosQuickPickState // 商品候选
}

var cosQuickOrderSt *cosQuickOrderState

func cosQuickOrder() *cosQuickOrderState {
	if cosQuickOrderSt == nil {
		cosQuickOrderSt = &cosQuickOrderState{}
		cosQuickOrderSt.fields[2] = "1"
		cosQuickOrderSt.pickC = &cosQuickPickState{}
		cosQuickOrderSt.pickP = &cosQuickPickState{}
	}
	return cosQuickOrderSt
}

func (a *App) cosQuickOrderBtn(c *ui.Context, s *cosPanel, p *theme.Palette) {
	// 只读角色（viewer/guest/sales）不显示下单入口，避免出现可点但必然 403 的写按钮。
	if s == nil || s.client == nil || !s.client.cosCanOperate() {
		return
	}
	q := cosQuickOrder()
	lbl := "＋ 下单"
	if q.open {
		lbl = "收起下单"
	}
	b := ui.ButtonBase(c.Key(s.key("qo-toggle"))).Shrink(0).Label(lbl)
	b.Children(func() { ui.Text(c, lbl).FontSize(textXs).TextColor(p.Primary) })
	if b.Clicked() {
		q.open = !q.open
		q.err = ""
	}
}

func (a *App) cosQuickOrderPanel(c *ui.Context, s *cosPanel, p *theme.Palette) {
	q := cosQuickOrder()
	if !q.open {
		return
	}
	labels := [7]string{"客户", "商品", "数量", "交货日期", "收货人", "电话", "地址"}
	phs := [7]string{"客户名（如：武圣羊汤）", "商品名（如：【武圣羊汤】专属链接【WL】餐具包…）", "1", "YYYY-MM-DD（可空）", "收货人（门店）", "收货电话", "收货地址"}
	ui.Column(c).FillWidth().Shrink(0).Padding(12, 12, 8, 12).Margin(0, 0, 8, 8).
		Radius(radiusSm).Border(1, p.Border).Background(p.Muted.Alpha(0.25)).Children(func() {
		ui.Text(c, "下单（发到 #上线·下单；发送后仍要人在 waylink 录单）").
			FontSize(textSm).FontWeight(600).TextColor(p.Foreground)
		grid := ui.Column(c).FillWidth().Margin(4, 0, 0, 0)
		grid.Children(func() {
			for i := 0; i < 7; i++ {
				i := i
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(2, 0, 0, 0).Children(func() {
					ui.Text(c, labels[i]).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(56)
					switch i {
					case 0: // 客户：模糊查询下拉（点候选另补空的收货人/电话/地址）
						a.cosQuickPickField(c, s, p, i, phs[i], q.pickC)
					case 1: // 商品：模糊查询下拉
						a.cosQuickPickField(c, s, p, i, phs[i], q.pickP)
					default:
						ui.TextInput(c.Key(s.key("qo-f"+itoa(i))), &q.fields[i]).Grow(1).MinWidth(0).Placeholder(phs[i])
					}
				})
			}
		})
		sent := cosReorderSentence(q.fields[0], q.fields[1], q.fields[2], q.fields[3], q.fields[4], q.fields[5], q.fields[6])
		ui.Text(c, "将发送："+sent).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).MaxLines(2).Wrap()
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			if q.busy {
				ui.Text(c, "发送中…").FontSize(textXs).TextColor(p.MutedForeground)
			} else {
				gb := ui.PrimaryButton(c, "确认发送").Key(s.key("qo-send"))
				gb.Shrink(0)
				if gb.Clicked() {
					a.cosQuickOrderSend(s, sent)
				}
			}
			cb := ui.ButtonBase(c.Key(s.key("qo-cancel"))).Shrink(0).Label("取消")
			cb.Children(func() { ui.Text(c, "取消").FontSize(textXs).TextColor(p.MutedForeground) })
			if cb.Clicked() {
				q.open = false
				q.err = ""
				q.pickC.cosQuickPickReset()
				q.pickP.cosQuickPickReset()
			}
		})
		if q.err != "" {
			ui.Text(c, q.err).FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
		}
	})
}

// cosQuickOrderSend 确认发送（人点）：拼句 → POST /slack/channels/fulfillment/messages。
func (a *App) cosQuickOrderSend(s *cosPanel, sent string) {
	q := cosQuickOrder()
	if q.busy || strings.TrimSpace(q.fields[0]) == "" || strings.TrimSpace(q.fields[1]) == "" {
		q.err = "客户和商品必填"
		return
	}
	q.busy, q.err = true, ""
	client := s.client
	go func() {
		err := client.cosBoardPostMessage("fulfillment", sent)
		a.cosMutateState(s, func() {
			q.busy = false
			if err != nil {
				q.err = err.Error()
				return
			}
			q.open = false
			for i := 0; i < 7; i++ {
				q.fields[i] = ""
			}
			q.fields[2] = "1"
			q.pickC.cosQuickPickReset()
			q.pickP.cosQuickPickReset()
			s.note = "已发到 #上线·下单（下单语句）——下一步：人去 waylink 录单"
		})
	}()
}
