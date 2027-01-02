package app

// COS 订单中心（2026-12-30 原型 v1「订单 › 订单中心」，创始人确认）：
// 查单、办单主视图——顶部搜索/状态筛选/刷新 + 权限内的真实入口（＋下单、卸货确认）；
// 左侧订单结果（order-progress 服务端分页：单号/客户/商品/状态/业务日/账龄/规则命中）；
// 右侧选中订单详情：
//   - 订单头（单号 + 复制 + 复制摘要 + 状态 / 客户 / 商品/ 同步异常）；
//
// 文字可复制（创始人 2026-12-30 反馈「订单中心文字选不中」）：右侧详情整块套 .Selectable()
// （拖选/双击选词/右键复制，按钮等控件交互不受影响）；左侧列表行整体是可点选单的按钮，
// 按钮内文字引擎不允许拖选（control owns its text），所以每行给「复制」小按钮直接复制单号；
// 任务卡展开区给「复制任务摘要」（单号/规则/问题/当前步骤/下一步/负责人，一行）。
// 复制入口一律跳过空段，绝不复制空内容；内层复制控件先拿点击，不会连带选中/展开所在行。
//   - 关键参数（数量/业务日/金额/父单号/当前节点/路径/账龄/计划发货/仓模式/已拣/已发）；
//   - 「这单的任务」= 该单关联的 workflows 流程实例（真实任务）+ 无流程实例时回落到
//     lifecycle.alerts 的规则命中；展示源单号/对象、问题、参数 chips、当前步骤、下一步、
//     负责人与真实入口（展开看步骤/断点/关闭条件/最近动态 → 去流程看板处理）；
//   - 「生命周期」= lifecycle.nodes 真实节点 + 时间（源端回读为准）；
//   - 默认折叠「过程与规则明细」（原因/完整步骤/规则命中/节点明细/口径与边界）。
//
// 真值（全部复用既有只读接口，不新造后端 API、不编数据）：
//   GET .../alerts/order-progress?limit&offset[&q][&fulfillment_status]（订单列表，见 cos_order_progress.go）
//   GET .../orders/order/{external_id}/lifecycle（单笔生命周期：节点/断点/规则命中/父单号）
//   GET .../objects/order?limit=20&q={id}（对象字段：quantity/planned_qty/picked_qty/shipped_qty/
//        warehouse_mode/customer_name/planned_ship_date/order_no/parent_order_no…）
//   GET .../workflows?limit=50&offset=0&q={单号或父单号}（流程实例；客户端按
//        object_id / order.order_no 精确匹配该单——order-progress.external_id 与 workflows
//        object_id 同源 1:1，2026-12-28 对账回执钉死；绝不按父单号前缀乱挂同父其他行）
//   ⚠️ 订单列表接口（order-progress）没有数量/金额字段；详情从 objects/order.fields 取
//      quantity/amount_cents/receivable_amount_cents/unit_price_cents；字段缺失或当前角色被掩码时
//      如实显示「未提供」，绝不用汇总金额冒充单笔金额。
//
// 权限：只读角色（viewer）不出现任何写按钮：＋下单（cosQuickOrderBtn 自带闸）、卸货确认
// （本页再按 cosCanOperate 把闸）、照这单再下一单（本页按 cosCanOperate 把闸）；「去流程
// 看板处理」只是跳转已有页面（看板自身按权限决定推进/催办按钮）。复制单号不算写动作。
//
// 状态纪律：订单中心状态是包级单例 cosOCSt，不动 cosPanel；换租户清空选中/详情/列表；
// 搜索/分页复用 cosOrderListState（独立一份，与「阶段总览」的旧订单列表互不干扰），
// 防抖/乱序/租户守卫沿用 cosOrderListKick*/Reload/More 既有实现。

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	cosOCTabCenter = "center"
	cosOCTabStage  = "stage"
)

type cosOrderCenterState struct {
	tenant      string
	tab         string // center（默认订单中心）| stage（阶段总览 = 旧订单监控分区）
	list        *cosOrderListState
	listStarted bool

	// 选中订单详情：lifecycle + 对象字段 + 这单的任务，各自加载/错误状态。
	selectedID   string
	selGen       int
	lcLoading    bool
	lcErr        string
	lc           *cosOrderLifecycle
	objLoading   bool
	obj          map[string]any
	tasksLoading bool
	tasksErr     string
	tasks        []cosBoardInstance
	taskOpen     map[string]bool // 展开的任务实例 id
}

var cosOCSt *cosOrderCenterState

func cosOCGetState() *cosOrderCenterState {
	if cosOCSt == nil {
		cosOCSt = &cosOrderCenterState{tab: cosOCTabCenter, taskOpen: map[string]bool{}}
	}
	if cosOCSt.tab == "" {
		cosOCSt.tab = cosOCTabCenter
	}
	if cosOCSt.taskOpen == nil {
		cosOCSt.taskOpen = map[string]bool{}
	}
	if cosOCSt.list == nil {
		cosOCSt.list = &cosOrderListState{limit: 20}
	}
	return cosOCSt
}

// cosOCSyncTenant 换租户：tab 回默认订单中心，清空选中/详情/列表（界面状态不跨租户）。
func cosOCSyncTenant(st *cosOrderCenterState, s *cosPanel) {
	cur := ""
	if s != nil && s.client != nil {
		cur, _ = s.client.tenantInfo()
	}
	if st.tenant == cur {
		return
	}
	st.tenant = cur
	st.tab = cosOCTabCenter
	st.list = &cosOrderListState{limit: 20}
	st.listStarted = false
	st.selectedID = ""
	st.selGen++
	st.lc, st.lcErr, st.lcLoading = nil, "", false
	st.obj, st.objLoading = nil, false
	st.tasks, st.tasksErr, st.tasksLoading = nil, "", false
	st.taskOpen = map[string]bool{}
}

// cosOCSelBg / cosOCMutedBg 颜色走小函数（口径同 cos 设计系统：主色淡底选中、灰底元信息格）。
func cosOCSelBg(p *theme.Palette) ui.Color   { return p.Primary.Alpha(0.10) }
func cosOCMutedBg(p *theme.Palette) ui.Color { return p.Muted.Alpha(0.32) }

// ---- 页面入口：页头 + 订单中心 / 阶段总览 tabs ----

func (a *App) cosOrderCenterPage(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosOCGetState()
	cosOCSyncTenant(st, s)
	// 阶段总览真值（业务日/更新时间 + 阶段 tab 数据）照旧 ensure；它失败不拦订单中心。
	a.cosordersEnsure(s)

	ui.Column(c).FillWidth().Shrink(0).Padding(14, 14, 6, 14).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "订单").FontSize(16).FontWeight(700).TextColor(p.Foreground).Shrink(0).MaxLines(1)
			g2Badge(c, "订单中心", p.MutedForeground, ui.Color{}, p.Border)
		})
		ui.Text(c, "查单、办单主视图：订单信息 + 这单的任务 + 生命周期；原来散在订单监控 / 今日工作里的逐单信息收在这里。").
			FontSize(11.5).LineHeight(1.45).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
	})
	cosIATabBar(c, s, p, "oc", st.tab, []cosIATab{
		{cosOCTabCenter, "订单中心"},
		{cosOCTabStage, "阶段总览"},
	}, func(id string) { st.tab = id })
	if st.tab == cosOCTabStage {
		a.cosordersStageContent(c, s, p)
		return
	}
	a.cosOrderCenterContent(c, s, p)
}

// ---- 订单中心主体 ----

func (a *App) cosOrderCenterContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosOCGetState()
	lst := st.list
	if lst == nil {
		lst = &cosOrderListState{limit: 20}
		st.list = lst
	}
	if !st.listStarted {
		st.listStarted = true
		a.cosOrderListReload(s, lst)
	}
	a.cosOrderCenterActionBar(c, s, p, st, lst)
	// 全新下单弹框 / 卸货确认面板（open 才画，与旧页面同一份状态）。
	a.cosQuickOrderPanel(c, s, p)
	a.cosUnloadPanel(c, s, p)
	a.cosOrderCenterAutoSelect(s, st)
	ui.Row(c).Grow(1).MinHeight(0).MinWidth(0).FillWidth().Padding(0, 12, 12, 12).AlignItems(ui.Start).Gap(10).Children(func() {
		a.cosOrderCenterList(c, s, p, st, lst)
		a.cosOrderCenterDetail(c, s, p, st, lst)
	})
}

// cosOrderCenterActionBar 顶部搜索/状态/清除/刷新 + 权限与可用性内的真实入口 + 一行口径提示。
func (a *App) cosOrderCenterActionBar(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosOrderCenterState, lst *cosOrderListState) {
	ui.Column(c).FillWidth().Shrink(0).Padding(0, 14, 6, 14).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
			// 搜索框：边打边防抖（500ms，cosOrderSearchDebounce），回车/点搜索立即查；走真实 q 参数。
			qPrev, qSeen := cosListTextPrev[&lst.q]
			qIn := ui.TextInput(c.Key(s.key("oc-q")), &lst.q).Grow(1).MinWidth(160).
				Placeholder("搜索源单号 / 内部行号 / 客户 / 商品")
			if qSeen && qPrev != lst.q {
				cosListTextPrev[&lst.q] = lst.q
				a.cosOrderListKickDebounced(s, lst)
			} else if !qSeen {
				cosListTextPrev[&lst.q] = lst.q
			}
			if qIn.Submitted() {
				a.cosOrderListKickNow(s, lst)
			}
			// 状态筛选：真实 fulfillment_status 参数（后端 q 只搜单号/客户/商品，状态走这里）。
			ui.PopoverMenuButton(c, "状态："+cosFSStatusLabel(lst.status), func(m *ui.Menu) {
				for _, o := range cosFSStatusOptions {
					it := m.Item(o[1]).Checked(o[0] == lst.status)
					if it.Chosen() {
						lst.status = o[0]
						a.cosOrderListKickNow(s, lst)
					}
				}
			})
			sb := ui.ButtonBase(c.Key(s.key("oc-search"))).Shrink(0).Label("搜索")
			sb.Children(func() { ui.Text(c, "搜索").FontSize(textXs).TextColor(p.Primary) })
			if sb.Clicked() {
				a.cosOrderListKickNow(s, lst)
			}
			if strings.TrimSpace(lst.q) != "" || strings.TrimSpace(lst.status) != "" {
				cb := ui.ButtonBase(c.Key(s.key("oc-clear"))).Shrink(0).Label("清除")
				cb.Children(func() { ui.Text(c, "清除").FontSize(textXs).TextColor(p.MutedForeground) })
				if cb.Clicked() {
					lst.q, lst.status, lst.dateFrom, lst.dateTo = "", "", "", ""
					cosListSyncPrev(&lst.q)
					a.cosOrderListReload(s, lst)
				}
			}
			rb := ui.ButtonBase(c.Key(s.key("oc-refresh"))).Shrink(0).Label("刷新")
			rb.Children(func() { ui.Text(c, "刷新").FontSize(textXs).TextColor(p.MutedForeground) })
			if rb.Clicked() {
				a.cosOrderCenterRefresh(s, st)
			}
			// ＋下单（cosQuickOrderBtn 自带 cosCanOperate 闸）。
			a.cosQuickOrderBtn(c, s, p)
			// 卸货确认：入口只给有操作权限的角色（viewer 不出现写按钮），可用性由入口自己探。
			if s.client != nil && s.client.cosCanOperate() {
				a.cosUnloadEntryBtn(c, s, p, "unload-entry-orders")
			}
		})
		var hints []string
		if cosordersSt != nil && cosordersSt.board != nil && cosordersSt.board.TenantID == st.tenant {
			bdl := cosordersSt.board
			hints = append(hints, "业务日 "+bdl.BusinessDay+" · 更新于 "+cosalertsTime(bdl.GeneratedAt))
		}
		if h := cosOrderQMultiHint(lst.q); h != "" {
			hints = append(hints, h)
		}
		if cosordersSt != nil && cosordersSt.err != "" && cosordersSt.board == nil {
			hints = append(hints, "阶段总览数据拉取失败："+cosHumanErrorText(cosordersSt.err))
		}
		hints = append(hints, "搜索 q=源单号/内部行号/客户/商品 · 状态用「状态」筛选")
		if len(hints) > 0 {
			ui.Text(c, strings.Join(hints, " · ")).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(4, 0, 0, 0).MaxLines(2).Wrap()
		}
	})
}

func (a *App) cosOrderCenterRefresh(s *cosPanel, st *cosOrderCenterState) {
	if st == nil {
		return
	}
	if st.list != nil {
		a.cosOrderListReload(s, st.list)
	}
	if st.selectedID != "" {
		a.cosOrderCenterSelect(s, st, st.selectedID)
	}
	if cosordersSt != nil {
		cosordersSt.board = nil
		cosordersSt.err = ""
		cosordersSt.errOn = ""
		cosordersSt.loading = false
	}
	a.cosordersEnsure(s)
}

// cosOrderCenterAutoSelect 列表就绪后：选中项还在当前结果里就保留；否则默认选第一条
// （原型：右栏默认展示选中第一单）；结果为空则清空右栏。
func (a *App) cosOrderCenterAutoSelect(s *cosPanel, st *cosOrderCenterState) {
	lst := st.list
	if lst == nil || lst.busy || lst.loading || lst.err != "" {
		return
	}
	if len(lst.rows) == 0 {
		if st.selectedID != "" {
			a.cosOrderCenterClearSelection(st)
		}
		return
	}
	if st.selectedID != "" && cosOCRowByID(lst.rows, st.selectedID) != nil {
		return
	}
	a.cosOrderCenterSelect(s, st, lst.rows[0].ExternalID)
}

func (a *App) cosOrderCenterClearSelection(st *cosOrderCenterState) {
	st.selectedID = ""
	st.selGen++
	st.lc, st.lcErr, st.lcLoading = nil, "", false
	st.obj, st.objLoading = nil, false
	st.tasks, st.tasksErr, st.tasksLoading = nil, "", false
	st.taskOpen = map[string]bool{}
}

// cosOrderCenterSelect 选中订单并加载详情：lifecycle（+对象字段 / 这单的任务并发）。
// 防乱序：selGen + selectedID + 租户三重守卫，旧选择/旧租户的响应不回写。
func (a *App) cosOrderCenterSelect(s *cosPanel, st *cosOrderCenterState, id string) {
	id = strings.TrimSpace(id)
	if id == "" {
		a.cosOrderCenterClearSelection(st)
		return
	}
	st.selGen++
	gen := st.selGen
	st.selectedID = id
	st.lc, st.lcErr, st.lcLoading = nil, "", true
	st.obj, st.objLoading = nil, false
	st.tasks, st.tasksErr, st.tasksLoading = nil, "", true
	st.taskOpen = map[string]bool{}
	client := s.client
	if client == nil {
		st.lcLoading, st.lcErr = false, "COS 客户端未就绪"
		st.tasksLoading = false
		return
	}
	tenant, _ := client.tenantInfo()
	fresh := func() bool {
		if st.selGen != gen || st.selectedID != id {
			return false
		}
		if cur, _ := client.tenantInfo(); cur != tenant {
			return false
		}
		return true
	}
	go func() {
		lc, err := client.orderLifecycleOf(id)
		a.cosMutateState(s, func() {
			if !fresh() {
				return
			}
			st.lcLoading = false
			if err != nil {
				st.lcErr, st.lc = err.Error(), nil
				st.tasksLoading = false
				return
			}
			st.lc, st.lcErr = lc, ""
			st.objLoading = true
		})
		if err != nil {
			return
		}
		parent := ""
		if lc != nil {
			parent = strings.TrimSpace(lc.ParentOrderNo)
		}
		go func() {
			obj, _ := client.cosOrderObjectOf(id)
			a.cosMutateState(s, func() {
				if !fresh() {
					return
				}
				st.objLoading = false
				st.obj = obj
			})
		}()
		go func() {
			tasks, terr := cosOCLoadTasks(client, id, parent)
			a.cosMutateState(s, func() {
				if !fresh() {
					return
				}
				st.tasksLoading = false
				if terr != nil {
					st.tasksErr = terr.Error()
				} else {
					st.tasksErr = ""
				}
				st.tasks = tasks
			})
		}()
	}()
}

// cosOCLoadTasks 查该单关联的流程任务：先按 external_id 搜 workflows，没匹配再按父单号搜；
// 客户端按 object_id / order.order_no 精确匹配（不按父单号前缀乱挂同父其他行）。
func cosOCLoadTasks(client *cosClient, externalID, parentOrderNo string) ([]cosBoardInstance, error) {
	ext := strings.TrimSpace(externalID)
	par := strings.TrimSpace(parentOrderNo)
	seen := map[string]bool{}
	var out []cosBoardInstance
	anyOK := false
	var firstErr error
	query := func(q string) int {
		if q == "" {
			return 0
		}
		resp, err := client.cosBoardPageFiltered(50, 0, "", "", cosBoardQFilters{Q: q})
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			return -1
		}
		anyOK = true
		added := 0
		for i := range resp.Instances {
			in := resp.Instances[i]
			if seen[in.ID] || !cosOCTaskBelongsToOrder(in, ext, par) {
				continue
			}
			seen[in.ID] = true
			out = append(out, in)
			added++
		}
		return added
	}
	n := query(ext)
	if n <= 0 && par != "" && par != ext {
		if n2 := query(par); n2 > 0 {
			n += n2
		}
	}
	if n <= 0 && !anyOK && firstErr != nil {
		return nil, firstErr
	}
	out = cosOCSortTasks(out)
	return out, nil
}

// cosOCTaskBelongsToOrder 任务是否属于该单：workflows.object_id 与 order-progress.external_id
// 同源 1:1（2026-12-28 对账），order.order_no 与主数据单号也可能一致；两者任一精确相等即匹配。
func cosOCTaskBelongsToOrder(in cosBoardInstance, externalID, parentOrderNo string) bool {
	ext, par := strings.TrimSpace(externalID), strings.TrimSpace(parentOrderNo)
	oid := strings.TrimSpace(in.ObjectID)
	ono := ""
	if in.Order != nil {
		ono = strings.TrimSpace(in.Order.OrderNo)
	}
	for _, want := range []string{ext, par} {
		if want == "" {
			continue
		}
		if oid == want || ono == want {
			return true
		}
	}
	return false
}

func cosOCTaskRank(status string) int {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "in_progress":
		return 0
	case "closed":
		return 1
	case "superseded":
		return 2
	}
	return 3
}

// cosOCSortTasks 待处理在前（in_progress → closed → superseded → 其他），同状态保持服务端
// updated_at 倒序；纯函数，测试靶。
func cosOCSortTasks(tasks []cosBoardInstance) []cosBoardInstance {
	out := append([]cosBoardInstance(nil), tasks...)
	sort.SliceStable(out, func(i, j int) bool {
		return cosOCTaskRank(out[i].Status) < cosOCTaskRank(out[j].Status)
	})
	return out
}

// cosOCListCountText 列表条数提示（真实 filtered_total / total；错误/加载不显示旧合计）。
func cosOCListCountText(lst *cosOrderListState) string {
	if lst == nil {
		return ""
	}
	if lst.err != "" && len(lst.rows) == 0 {
		return "订单加载失败"
	}
	if (lst.loading || lst.busy) && len(lst.rows) == 0 {
		return "加载中…"
	}
	q := strings.TrimSpace(lst.q)
	if q != "" || strings.TrimSpace(lst.status) != "" {
		return fmt.Sprintf("找到 %d 个订单（共 %d）", lst.filteredTotal, lst.total)
	}
	return fmt.Sprintf("共 %d 个订单", lst.filteredTotal)
}

func cosOCRowByID(rows []cosOrderRow, id string) *cosOrderRow {
	for i := range rows {
		if rows[i].ExternalID == id {
			return &rows[i]
		}
	}
	return nil
}

// ---- 左侧：订单结果列表 + 分页 ----

func (a *App) cosOrderCenterList(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosOrderCenterState, lst *cosOrderListState) {
	ui.Column(c).Width(380).Shrink(0).MinHeight(0).FillHeight().Radius(radiusMd).
		Border(1, p.Border.Alpha(0.85)).Background(p.Card).Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(10, 12, 4, 12).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, cosOCListCountText(lst)).FontSize(textXs).TextColor(p.MutedForeground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if lst.busy {
				ui.Spinner(c).FontSize(textXs)
			}
		})
		ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(0, 8, 8, 8).Children(func() {
				switch {
				case lst.err != "" && len(lst.rows) == 0:
					cosErrLine(c, p, lst.err)
					a.cosOrderCenterRetryRow(c, s, p, "oc-list-retry", func() { a.cosOrderListReload(s, lst) })
				case (lst.loading || lst.busy) && len(lst.rows) == 0:
					cosLoadingLine(c, p)
				case len(lst.rows) == 0 && !lst.busy:
					ui.Column(c).Padding(10).Children(func() {
						ui.Text(c, "没有找到订单").FontSize(textSm).FontWeight(600).TextColor(p.Foreground)
						ui.Text(c, "换个单号 / 客户 / 商品 / 状态试试").FontSize(textXs).
							TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
					})
				default:
					if lst.err != "" {
						cosErrLine(c, p, lst.err)
						a.cosOrderCenterRetryRow(c, s, p, "oc-list-retry2", func() { a.cosOrderListReload(s, lst) })
					}
					for i := range lst.rows {
						a.cosOrderCenterRow(c, s, p, st, lst.rows[i])
					}
				}
			})
		})
		a.cosOrderCenterPager(c, s, p, st, lst)
	})
}

func (a *App) cosOrderCenterRetryRow(c *ui.Context, s *cosPanel, p *theme.Palette, key string, onRetry func()) {
	ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(6).Padding(2, 10, 6, 10).Children(func() {
		rb := ui.ButtonBase(c.Key(s.key(key))).Shrink(0).Label("重试")
		rb.Children(func() { ui.Text(c, "重试").FontSize(textXs).TextColor(p.Primary) })
		if rb.Clicked() {
			onRetry()
		}
		ui.Text(c, "按当前筛选重新加载").FontSize(textXs).TextColor(p.MutedForeground).
			Grow(1).MinWidth(0).MaxLines(1)
	})
}

// cosOrderCenterRow 左侧一行：单号 + 状态 + 客户 + 首条规则命中 + 商品 + 业务日/账龄/规则数。
func (a *App) cosOrderCenterRow(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosOrderCenterState, o cosOrderRow) {
	selected := st.selectedID == o.ExternalID
	title := strings.TrimSpace(o.OrderNo)
	if title == "" {
		title = orDash(o.ExternalID)
	}
	b := ui.ButtonBase(c.Key(s.key("oc-row-"+o.ExternalID))).FillWidth().Shrink(0).
		Radius(radiusSm).Padding(7, 8).AlignItems(ui.Start).Label(title)
	if selected {
		b.Background(cosOCSelBg(p))
	} else if b.Hovered() {
		b.Background(rowHover(p))
	}
	b.Children(func() {
		ui.Column(c).FillWidth().MinWidth(0).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
					Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				g2Badge(c, cosFSLabel(o.FulfillmentStatus), cosFSInk(p, o.FulfillmentStatus), ui.Color{}, p.Border)
				// 行内复制单号：行整体是可点按钮，按钮内文字不可拖选（引擎语义），
				// 给一个小复制按钮；内层控件先拿点击，不会连带选中该行。
				copyNo := strings.TrimSpace(o.OrderNo)
				if copyNo == "" {
					copyNo = strings.TrimSpace(o.ExternalID)
				}
				if copyNo != "" {
					rcb := ui.ButtonBase(c.Key(s.key("oc-row-copy-" + o.ExternalID))).Shrink(0).Label("复制")
					rcb.Children(func() { ui.Text(c, "复制").FontSize(textXs).TextColor(p.MutedForeground) })
					if rcb.Clicked() {
						c.WriteClipboard(copyNo)
						a.cosMutateState(s, func() { s.note = "已复制单号 " + copyNo })
					}
				}
			})
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(2, 0, 0, 0).Children(func() {
				ui.Text(c, orDash(o.Customer)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).
					Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				if len(o.RuleHits) > 0 {
					h := o.RuleHits[0]
					ink := p.MutedForeground
					switch h.Severity {
					case "error":
						ink = p.Destructive
					case "warn":
						ink = cvIndAmber(p)
					}
					g2Badge(c, h.Rule, ink, ui.Color{}, p.Border)
					if len(o.RuleHits) > 1 {
						ui.Text(c, fmt.Sprintf("+%d", len(o.RuleHits)-1)).FontSize(textXs).
							TextColor(p.MutedForeground).Shrink(0)
					}
				}
			})
			if g := strings.TrimSpace(o.Goods); g != "" {
				ui.Text(c, g).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).
					MaxLines(1).Ellipsis("…")
			}
			meta := "业务日 " + orDash(o.BusinessDate)
			if on := strings.TrimSpace(o.OrderNo); on != "" && on != strings.TrimSpace(o.ExternalID) {
				meta = "行号 " + orDash(o.ExternalID) + " · " + meta
			}
			if o.AgeDays > 0 {
				meta += fmt.Sprintf(" · 账龄 %d 天", o.AgeDays)
			}
			if o.RuleCount > 0 {
				meta += fmt.Sprintf(" · 规则命中 %d", o.RuleCount)
			}
			ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).
				MaxLines(1).Ellipsis("…")
		})
	})
	if b.Clicked() {
		a.cosOrderCenterSelect(s, st, o.ExternalID)
	}
}

// cosOrderCenterPager 分页条：上一页 / 当前区间 / 下一页（服务端 offset 分页）。
func (a *App) cosOrderCenterPager(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosOrderCenterState, lst *cosOrderListState) {
	if len(lst.rows) == 0 && (lst.err != "" || lst.busy || lst.filteredTotal == 0) {
		return
	}
	ui.Row(c).FillWidth().Shrink(0).Padding(6, 10, 8, 10).AlignItems(ui.Center).Gap(6).Children(func() {
		if lst.offset > 0 {
			pb := ui.ButtonBase(c.Key(s.key("oc-prev"))).Shrink(0).Label("上一页")
			pb.Children(func() { ui.Text(c, "上一页").FontSize(textXs).TextColor(p.MutedForeground) })
			if pb.Clicked() && !lst.busy {
				off := lst.offset - lst.limit
				if off < 0 {
					off = 0
				}
				a.cosOrderCenterFetchPage(s, lst, off)
			}
		}
		if len(lst.rows) > 0 {
			end := lst.offset + len(lst.rows)
			total := lst.filteredTotal
			if total < end {
				total = end
			}
			ui.Text(c, fmt.Sprintf("%d–%d / %d", lst.offset+1, end, total)).
				FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
		} else {
			ui.Box(c).Grow(1)
		}
		if len(lst.rows) > 0 && lst.offset+len(lst.rows) < lst.filteredTotal {
			nb := ui.ButtonBase(c.Key(s.key("oc-next"))).Shrink(0).Label("下一页")
			nb.Children(func() { ui.Text(c, "下一页").FontSize(textXs).TextColor(p.Primary) })
			if nb.Clicked() && !lst.busy {
				a.cosOrderListMore(s, lst)
			}
		}
	})
}

// cosOrderCenterFetchPage 翻到指定 offset 的一页（上一页用；下一页复用 cosOrderListMore）。
// 与 Reload/More 同款代次 + 租户守卫：期间新搜索/换租户不让旧响应回写。
func (a *App) cosOrderCenterFetchPage(s *cosPanel, lst *cosOrderListState, offset int) {
	if lst.busy {
		return
	}
	c := s.client
	if c == nil {
		return
	}
	if offset < 0 {
		offset = 0
	}
	lst.busy = true
	seq := lst.reqSeq
	tenant, _ := c.tenantInfo()
	limit := lst.limit
	if limit <= 0 {
		limit = 20
	}
	status, q, df, dt := lst.status, strings.TrimSpace(lst.q), lst.dateFrom, lst.dateTo
	onlyBlocked := lst.onlyBlocked
	custFilter, goodsFilter, ruleFilter := strings.TrimSpace(lst.customer), strings.TrimSpace(lst.goods), strings.TrimSpace(lst.ruleFilter)
	go func() {
		pv, err := c.orderProgressFilteredMore(limit, offset, status, q, df, dt, onlyBlocked,
			custFilter, goodsFilter, ruleFilter)
		a.cosMutateState(s, func() {
			if seq != lst.reqSeq {
				return
			}
			if cur, _ := c.tenantInfo(); cur != tenant {
				return
			}
			lst.busy = false
			if err != nil {
				lst.err = err.Error()
				return
			}
			lst.err = ""
			lst.offset = offset
			lst.rows = pv.Orders
			lst.total, lst.filteredTotal = pv.TotalOrders, pv.FilteredTotal
		})
	}()
}

// ---- 右侧：选中订单详情 ----

func (a *App) cosOrderCenterDetail(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosOrderCenterState, lst *cosOrderListState) {
	ui.Column(c).Grow(1).MinWidth(0).MinHeight(0).FillHeight().Radius(radiusMd).
		Border(1, p.Border.Alpha(0.85)).Background(p.Card).Children(func() {
		if st.selectedID == "" {
			ui.Column(c).Padding(16).Children(func() {
				ui.Text(c, "订单详情").FontSize(textSm).FontWeight(600).TextColor(p.Foreground)
				ui.Text(c, "从左侧选择一笔订单，查看这单的任务与生命周期。").
					FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
			})
			return
		}
		ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
			// 详情整块可选中：拖选跨段落、复制用换行连接（mygo Selectable 容器语义）。
			ui.Column(c).FillWidth().Padding(12).Selectable().Children(func() {
				a.cosOrderCenterDetailBody(c, s, p, st, lst)
			})
		})
	})
}

func cosOCMetaCell(c *ui.Context, p *theme.Palette, label, value string) {
	ui.Column(c).Grow(1).MinWidth(0).Padding(7, 8, 7, 8).Radius(radiusSm).
		Background(cosOCMutedBg(p)).Children(func() {
		ui.Text(c, label).FontSize(10.5).TextColor(p.MutedForeground).MaxLines(1)
		ui.Text(c, orDash(value)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
			Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
	})
}

func cosOCCustomerText(cust string, row *cosOrderRow, lc *cosOrderLifecycle, tasks []cosBoardInstance) string {
	cust = strings.TrimSpace(cust)
	if cust != "" {
		return cust
	}
	r5 := false
	if row != nil {
		for _, h := range row.RuleHits {
			if strings.EqualFold(strings.TrimSpace(h.Rule), "R5") {
				r5 = true
			}
		}
	}
	if lc != nil {
		for _, al := range lc.Alerts {
			if strings.EqualFold(strings.TrimSpace(al.Rule), "R5") {
				r5 = true
			}
		}
	}
	for i := range tasks {
		if isBoardR5(tasks[i]) {
			r5 = true
		}
	}
	if r5 {
		return "（客户名缺失）"
	}
	return "未提供"
}

func cosOCObjStr(obj map[string]any, key string) string {
	if len(obj) == 0 {
		return ""
	}
	return strings.TrimSpace(cosStrField(obj, key))
}

// cosOCObjMoneyText 对象金额字段（分）→ 人读金额；字段不存在/空→未提供；
// 非 owner 可能收到掩码串（***），如实说无权限，不把 *** 当 0 元。
func cosOCObjMoneyText(obj map[string]any, key string) string {
	if len(obj) == 0 {
		return "未提供"
	}
	raw, ok := obj[key]
	if !ok || raw == nil {
		return "未提供"
	}
	if s, ok := raw.(string); ok && strings.Contains(s, "*") {
		return "未显示（无权限）"
	}
	return cosMoneyCentsText(cosDataCents(obj, key))
}

// cosOCSummaryLine 拼「复制摘要」的一行摘要（单号 · 客户 · 商品 · 业务日）：
// 空段与占位值（未提供/客户名缺失）跳过；全空返回 ""，调用方据此不复制。
// 纯函数，测试靶。
func cosOCSummaryLine(nos, cust, goods, bizDate string) string {
	var parts []string
	for _, v := range []string{nos, cust, goods, bizDate} {
		v = strings.TrimSpace(v)
		if v == "" || v == "未提供" || v == "（客户名缺失）" {
			continue
		}
		parts = append(parts, v)
	}
	return strings.Join(parts, " · ")
}

// cosOCTaskSummaryText 拼「复制任务摘要」的一行（订单/行号 · 规则 · 问题 · 状态 ·
// 当前步骤 · 下一步 · 负责人）：空段跳过；全空返回 ""，调用方据此不复制。
// 纯函数，测试靶。
func cosOCTaskSummaryText(in cosBoardInstance) string {
	var parts []string
	add := func(v string) {
		if v = strings.TrimSpace(v); v != "" {
			parts = append(parts, v)
		}
	}
	if in.Order != nil && strings.TrimSpace(in.Order.OrderNo) != "" {
		add("订单 " + strings.TrimSpace(in.Order.OrderNo))
	} else if oid := strings.TrimSpace(in.ObjectID); oid != "" {
		add("行号 " + oid)
	}
	if r := cosOCTaskRule(in); r != "" {
		add("规则 " + r)
	}
	if in.BreakInfo != nil {
		add("问题：" + strings.TrimSpace(cosHumanWorkbenchText(in.BreakInfo.Reason)))
	}
	if strings.TrimSpace(in.Status) != "" || strings.TrimSpace(in.StatusLabel) != "" {
		add("状态 " + cosOCTaskStatusLabel(in))
	}
	if step := strings.TrimSpace(cosHumanWorkbenchText(in.CurrentStepName)); step != "" {
		add("当前步骤：" + step)
	}
	if next := strings.TrimSpace(cosHumanWorkbenchText(cosboardNextStepName(in.Steps, in.CurrentStep))); next != "" {
		add("下一步：" + next)
	} else if cosOCTaskStatusKey(in) == "todo" {
		if lbl := strings.TrimSpace(cosHumanWorkbenchText(in.AdvanceLabel)); lbl != "" {
			add("下一步：在流程看板人工确认「" + lbl + "」")
		}
	}
	if owner := cosOCTaskOwner(in); owner != "" {
		add("负责人：" + owner)
	}
	return strings.Join(parts, " · ")
}

func cosOCQuantity(obj map[string]any, key string) string {
	if len(obj) == 0 {
		return ""
	}
	return strings.TrimSpace(cosQuantityText(obj[key]))
}

func (a *App) cosOrderCenterDetailBody(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosOrderCenterState, lst *cosOrderListState) {
	row := cosOCRowByID(lst.rows, st.selectedID)
	lc := st.lc
	obj := st.obj
	displayNo := st.selectedID
	if row != nil && strings.TrimSpace(row.OrderNo) != "" {
		displayNo = strings.TrimSpace(row.OrderNo)
	} else if lc != nil && strings.TrimSpace(lc.ExternalID) != "" {
		displayNo = strings.TrimSpace(lc.ExternalID)
	}
	cust := ""
	goods := ""
	status := ""
	if row != nil {
		cust, goods, status = row.Customer, row.Goods, row.FulfillmentStatus
	}
	if lc != nil {
		if v := strings.TrimSpace(lc.Customer); v != "" {
			cust = v
		}
		if v := strings.TrimSpace(lc.Goods); v != "" {
			goods = v
		}
		if v := strings.TrimSpace(lc.CurrentStatus); v != "" {
			status = v
		}
	}
	if cust == "" {
		if v := cosOCObjStr(obj, "customer_name"); v != "" {
			cust = v
		}
	}
	if goods == "" {
		if v := cosOCObjStr(obj, "goods_name"); v != "" {
			goods = v
		}
	}
	custText := cosOCCustomerText(cust, row, lc, st.tasks)

	// 源单号（任务里的 order.order_no，真实源单；拿不到则标题用行号，并在下方给父单号）。
	// 订单头：源单号/行号 + 复制 + 状态（+ 同步异常）；下方给行号（若标题是源单号）与父单号。
	sourceNo := ""
	for i := range st.tasks {
		if st.tasks[i].Order != nil {
			if v := strings.TrimSpace(st.tasks[i].Order.OrderNo); v != "" && v != displayNo {
				sourceNo = v
				break
			}
		}
	}
	if sourceNo == "" {
		if v := cosOCObjStr(obj, "order_no"); v != "" && v != displayNo {
			sourceNo = v
		}
	}
	titleNo := displayNo
	if sourceNo != "" {
		titleNo = sourceNo
	}
	rowID := strings.TrimSpace(st.selectedID)
	if rowID == "" {
		rowID = displayNo
	}
	bizDate := ""
	if lc != nil {
		bizDate = strings.TrimSpace(lc.BusinessDate)
	}
	if bizDate == "" && row != nil {
		bizDate = strings.TrimSpace(row.BusinessDate)
	}
	summary := cosOCSummaryLine(titleNo, custText, goods, bizDate)
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, titleNo).FontSize(15).FontWeight(700).TextColor(p.Foreground).
			Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		cb := ui.ButtonBase(c.Key(s.key("oc-copy-" + titleNo))).Shrink(0).Label("复制")
		cb.Children(func() { ui.Text(c, "复制").FontSize(textXs).TextColor(p.Primary) })
		if cb.Clicked() && strings.TrimSpace(titleNo) != "" {
			c.WriteClipboard(titleNo)
			a.cosMutateState(s, func() { s.note = "已复制单号 " + titleNo })
		}
		if summary != "" {
			sumb := ui.ButtonBase(c.Key(s.key("oc-copy-summary"))).Shrink(0).Label("复制摘要")
			sumb.Children(func() { ui.Text(c, "复制摘要").FontSize(textXs).TextColor(p.MutedForeground) })
			if sumb.Clicked() {
				c.WriteClipboard(summary)
				a.cosMutateState(s, func() { s.note = "已复制订单摘要" })
			}
		}
		if status != "" {
			g2Badge(c, cosFSLabel(status), cosFSInk(p, status), ui.Color{}, p.Border)
		}
		if lc != nil && lc.SyncAbnormal {
			g2Badge(c, "同步异常", p.Destructive, ui.Color{}, p.Border)
		}
	})
	showRowID := rowID != "" && rowID != titleNo
	if showRowID || (lc != nil && strings.TrimSpace(lc.ParentOrderNo) != "" &&
		strings.TrimSpace(lc.ParentOrderNo) != rowID && strings.TrimSpace(lc.ParentOrderNo) != titleNo) {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Margin(3, 0, 0, 0).Children(func() {
			if showRowID {
				ui.Text(c, "行号 "+rowID).Selectable().FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			}
			if lc != nil {
				if pn := strings.TrimSpace(lc.ParentOrderNo); pn != "" && pn != displayNo && pn != titleNo {
					ui.Text(c, "父单号 "+pn).Selectable().FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
					pb := ui.ButtonBase(c.Key(s.key("oc-copy-parent-" + pn))).Shrink(0).Label("复制父单号")
					pb.Children(func() { ui.Text(c, "复制父单号").FontSize(textXs).TextColor(p.MutedForeground) })
					if pb.Clicked() {
						c.WriteClipboard(pn)
						a.cosMutateState(s, func() { s.note = "已复制父单号 " + pn })
					}
				}
			}
		})
	}
	ui.Text(c, custText+" · "+orDash(goods)).FontSize(textSm).TextColor(p.MutedForeground).
		Margin(3, 0, 0, 0).Wrap()

	if lc == nil {
		switch {
		case st.lcLoading:
			cosLoadingLine(c, p)
		case st.lcErr != "":
			cosErrLine(c, p, st.lcErr)
			a.cosOrderCenterRetryRow(c, s, p, "oc-detail-retry", func() { a.cosOrderCenterSelect(s, st, st.selectedID) })
		default:
			cosEmptyLine(c, p, "暂无该单的生命周期数据")
		}
		return
	}

	// 关键参数：四格（客户/数量/业务日/金额）+ chips（父单号/当前节点/路径/账龄/对象字段）。
	qty := cosOCQuantity(obj, "quantity")
	if qty == "" {
		if st.objLoading {
			qty = "加载中…"
		} else {
			qty = "未提供"
		}
	}
	amountText := "未提供"
	if st.objLoading {
		amountText = "加载中…"
	} else if obj != nil {
		amountText = cosOCObjMoneyText(obj, "amount_cents")
	}
	ui.Row(c).FillWidth().Gap(8).Margin(8, 0, 0, 0).Children(func() {
		cosOCMetaCell(c, p, "客户", custText)
		cosOCMetaCell(c, p, "数量", qty)
		cosOCMetaCell(c, p, "业务日", bizDate)
		cosOCMetaCell(c, p, "金额", amountText)
	})
	var chips []cosIssueParam
	if ono := cosOCObjStr(obj, "order_no"); ono != "" && ono != displayNo && ono != titleNo {
		chips = append(chips, cosIssueParam{Label: "订单号", Value: ono})
	}
	if v := strings.TrimSpace(lc.CurrentNode); v != "" {
		chips = append(chips, cosIssueParam{Label: "当前节点", Value: v})
	}
	if v := strings.TrimSpace(lc.Path); v != "" {
		chips = append(chips, cosIssueParam{Label: "路径", Value: v})
	}
	if lc.AgeDays > 0 {
		chips = append(chips, cosIssueParam{Label: "账龄", Value: fmt.Sprintf("%d 天", lc.AgeDays), Tone: "warn"})
	}
	if v := cosOCObjStr(obj, "planned_ship_date"); v != "" {
		chips = append(chips, cosIssueParam{Label: "计划发货", Value: v})
	}
	if v := cosOCObjStr(obj, "warehouse_mode"); v != "" {
		chips = append(chips, cosIssueParam{Label: "仓模式", Value: cosHumanOrderMonitorText(v)})
	}
	for _, kv := range [][2]string{{"planned_qty", "计划数量"}, {"picked_qty", "已拣数量"}, {"shipped_qty", "已发数量"}} {
		if v := cosOCQuantity(obj, kv[0]); v != "" {
			chips = append(chips, cosIssueParam{Label: kv[1], Value: v})
		}
	}
	for _, kv := range [][2]string{
		{"receivable_amount_cents", "应收金额"},
		{"unit_price_cents", "单价"},
		{"order_total_amount_cents", "订单合计"},
	} {
		if v := cosOCObjMoneyText(obj, kv[0]); v != "未提供" {
			chips = append(chips, cosIssueParam{Label: kv[1], Value: v})
		}
	}
	for _, kv := range [][2]string{
		{"goods_spec", "商品规格"},
		{"planned_picking_date", "计划拣货"},
		{"order_time", "下单时间"},
		{"receiver_name", "收货人"},
		{"receiver_phone", "电话"},
		{"dropoff_address", "收货地址"},
	} {
		if v := cosOCObjStr(obj, kv[0]); v != "" {
			chips = append(chips, cosIssueParam{Label: kv[1], Value: v})
		}
	}
	cosIssueParamChips(c, p, chips)

	// 这单的任务。
	a.cosOrderCenterTasks(c, s, p, st, lc, row)
	// 生命周期（真实节点 + 时间）+ 默认折叠的过程与规则明细。
	a.cosOrderCenterLifecycle(c, s, p, st, lc)
	// 照这单再下一单（既有真实能力；只给有操作权限的角色，viewer 不出现写按钮）。
	a.cosOrderCenterReorder(c, s, p, st, lc)
}

// ---- 这单的任务 ----

func cosOCTaskRule(in cosBoardInstance) string {
	if r := strings.TrimSpace(in.RuleID); r != "" {
		return r
	}
	if in.BreakInfo != nil {
		return strings.TrimSpace(in.BreakInfo.Rule)
	}
	return ""
}

func cosOCTaskOwner(in cosBoardInstance) string {
	if in.OwnerAccount != nil && strings.TrimSpace(in.OwnerAccount.DisplayName) != "" {
		return strings.TrimSpace(in.OwnerAccount.DisplayName)
	}
	return strings.TrimSpace(cosHumanWorkbenchText(in.Owner))
}

func cosOCTaskStatusKey(in cosBoardInstance) string {
	switch strings.ToLower(strings.TrimSpace(in.Status)) {
	case "in_progress":
		if in.CanAdvance {
			return "todo"
		}
		return "agent"
	case "closed":
		return "closed"
	case "superseded":
		return "superseded"
	}
	return "other"
}

func cosOCTaskStatusLabel(in cosBoardInstance) string {
	switch cosOCTaskStatusKey(in) {
	case "todo":
		return "待你处理"
	case "agent":
		return "跟进中"
	case "closed":
		return "已核对完成"
	case "superseded":
		return "已取代"
	}
	if l := strings.TrimSpace(cosHumanWorkbenchText(in.StatusLabel)); l != "" {
		return l
	}
	return orDash(cosHumanStatus(in.Status))
}

func cosOCTaskStatusInk(p *theme.Palette, in cosBoardInstance) ui.Color {
	switch cosOCTaskStatusKey(in) {
	case "todo":
		return cvIndAmber(p)
	case "agent":
		return p.Primary
	case "closed":
		return cosIndGreen(p)
	}
	return p.MutedForeground
}

func cosOCTaskOrderStatus(in cosBoardInstance) string {
	if in.Order != nil {
		return strings.TrimSpace(in.Order.FulfillmentStatus)
	}
	return ""
}

func (a *App) cosOrderCenterTasks(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosOrderCenterState, lc *cosOrderLifecycle, row *cosOrderRow) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(10, 0, 0, 0).Children(func() {
		ui.Text(c, "这单的任务").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0)
		if st.tasksLoading {
			ui.Text(c, "加载中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		} else if len(st.tasks) > 0 {
			todo := 0
			for i := range st.tasks {
				if cosOCTaskStatusKey(st.tasks[i]) == "todo" {
					todo++
				}
			}
			meta := fmt.Sprintf("%d 个", len(st.tasks))
			if todo > 0 {
				meta += fmt.Sprintf(" · 待处理 %d", todo)
			}
			ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		}
		ui.Box(c).Grow(1)
		ui.Text(c, "点任务看详情 / 处理").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
	})
	switch {
	case st.tasksLoading:
		cosLoadingLine(c, p)
	case st.tasksErr != "":
		cosErrLine(c, p, st.tasksErr)
		a.cosOrderCenterRetryRow(c, s, p, "oc-tasks-retry", func() {
			if st.selectedID != "" {
				a.cosOrderCenterSelect(s, st, st.selectedID)
			}
		})
	case len(st.tasks) > 0:
		for i := range st.tasks {
			a.cosOrderCenterTaskCard(c, s, p, st, st.tasks[i])
		}
	default:
		if lc != nil && len(lc.Alerts) > 0 {
			ui.Text(c, "未取到关联的流程任务（按对象/源单号匹配）；以下为该单的规则命中：").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
			for i := range lc.Alerts {
				a.cosOrderCenterRuleHitCard(c, s, p, lc.Alerts[i])
			}
		} else {
			cosEmptyLine(c, p, "暂无关联的流程任务或规则命中")
		}
	}
}

// cosOrderCenterTaskCard 一条真实流程任务：规则徽标 + 流程名 + 状态 + 对象/源单号 + 问题 +
// 参数 chips + 当前步骤/下一步 + 负责人；点卡（「看任务 ›」）展开步骤/断点/关闭条件/最近动态，
// 展开后有真实入口「去流程看板处理 ›」（带规则 + 单号过滤进已有看板；推进/催办在那边按权限）。
func (a *App) cosOrderCenterTaskCard(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosOrderCenterState, in cosBoardInstance) {
	open := st.taskOpen[in.ID]
	rule := cosOCTaskRule(in)
	name := strings.TrimSpace(cosHumanWorkbenchText(in.WorkflowName))
	if name == "" {
		if rule != "" {
			name = cosHumanFlowLabel(rule)
		} else {
			name = "流程任务"
		}
	}
	subject := strings.TrimSpace(cosBoardSubject(in))
	reason := ""
	if in.BreakInfo != nil {
		reason = strings.TrimSpace(cosPlainText(cosHumanWorkbenchText(in.BreakInfo.Reason)))
	}
	ui.Column(c).FillWidth().Shrink(0).Radius(radiusSm).Border(1, p.Border.Alpha(0.85)).
		Background(p.Card).Margin(0, 0, 6, 0).Children(func() {
		head := ui.ButtonBase(c.Key(s.key("oc-task-"+in.ID))).FillWidth().Shrink(0).
			Padding(7, 8).AlignItems(ui.Start).Label(name)
		if head.Hovered() {
			head.Background(rowHover(p))
		}
		head.Children(func() {
			ui.Column(c).FillWidth().MinWidth(0).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					if rule != "" {
						g2Badge(c, rule, p.Primary, ui.Color{}, p.Border)
					}
					ui.Text(c, name).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).
						Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
					g2Badge(c, cosOCTaskStatusLabel(in), cosOCTaskStatusInk(p, in), ui.Color{}, p.Border)
				})
				objLine := "对象 " + orDash(in.ObjectID)
				if subject != "" {
					objLine = "订单 " + subject
					if strings.TrimSpace(in.ObjectID) != "" && strings.TrimSpace(in.ObjectID) != subject {
						objLine += "（内部行号 " + strings.TrimSpace(in.ObjectID) + "）"
					}
				}
				if in.Order != nil {
					if cst := strings.TrimSpace(in.Order.Customer); cst != "" {
						objLine += " · 客户 " + cst
					}
					if d := strings.TrimSpace(in.Order.BusinessDate); d != "" {
						objLine += " · 业务日 " + d
					}
				}
				ui.Text(c, objLine).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).
					MaxLines(1).Ellipsis("…")
				if problem := cosLifecycleProblemLabel(reason); problem != "" {
					ui.Text(c, "问题："+problem).FontSize(textXs).TextColor(p.Foreground).
						Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
				} else if reason != "" {
					ui.Text(c, "问题："+reason).FontSize(textXs).TextColor(p.Foreground).
						Margin(2, 0, 0, 0).MaxLines(2).Wrap()
				}
				params := cosIssueParamsOf(rule, reason, cosOCTaskOrderStatus(in))
				if in.Order != nil {
					if d := strings.TrimSpace(in.Order.BusinessDate); d != "" {
						params = append(params, cosIssueParam{Label: "业务日", Value: d})
					}
				}
				if age := cosBoardAgeDays(in, time.Now()); age > 0 {
					params = append(params, cosIssueParam{Label: "账龄", Value: fmt.Sprintf("%d 天", age), Tone: "warn"})
				}
				cosIssueParamChips(c, p, params)
				if step := strings.TrimSpace(cosPlainText(cosHumanWorkbenchText(in.CurrentStepName))); step != "" {
					ui.Text(c, "当前步骤："+step).FontSize(textXs).TextColor(p.MutedForeground).
						Margin(3, 0, 0, 0).Wrap()
				}
				next := strings.TrimSpace(cosPlainText(cosHumanWorkbenchText(cosboardNextStepName(in.Steps, in.CurrentStep))))
				switch {
				case next != "":
					ui.Text(c, "下一步："+next).FontSize(textXs).TextColor(p.Foreground).FontWeight(500).
						Margin(2, 0, 0, 0).Wrap()
				case cosOCTaskStatusKey(in) == "todo":
					if lbl := strings.TrimSpace(cosPlainText(cosHumanWorkbenchText(in.AdvanceLabel))); lbl != "" {
						ui.Text(c, "下一步：在流程看板人工确认「"+lbl+"」").FontSize(textXs).
							TextColor(p.Foreground).FontWeight(500).Margin(2, 0, 0, 0).Wrap()
					}
				case cosOCTaskStatusKey(in) == "closed":
					if cr := strings.TrimSpace(cosHumanWorkbenchText(in.CloseReasonLabel)); cr != "" {
						ui.Text(c, "已核对完成："+cosPlainText(cr)).FontSize(textXs).TextColor(p.MutedForeground).
							Margin(2, 0, 0, 0).Wrap()
					}
				}
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
					lbl := "看任务 ›"
					if open {
						lbl = "收起任务 ▴"
					}
					ui.Text(c, lbl).FontSize(textXs).TextColor(p.Primary).Shrink(0)
					ui.Box(c).Grow(1)
					ui.Text(c, "负责人 "+orDash(cosOCTaskOwner(in))).FontSize(textXs).
						TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
				})
			})
		})
		if head.Clicked() {
			if st.taskOpen == nil {
				st.taskOpen = map[string]bool{}
			}
			st.taskOpen[in.ID] = !open
		}
		if open {
			ui.Column(c).FillWidth().Padding(0, 8, 8, 8).Children(func() {
				if reason != "" {
					ui.Text(c, "完整问题："+reason).FontSize(textXs).TextColor(p.MutedForeground).
						Margin(2, 0, 0, 0).Wrap()
				}
				for _, sp := range in.Steps {
					mark := "·"
					if sp.Key == in.CurrentStep {
						mark = "▶"
					}
					line := fmt.Sprintf("%s %s（%s）", mark, cosPlainText(cosHumanWorkbenchText(sp.Name)),
						orDash(cosPlainText(cosHumanWorkbenchText(sp.Owner))))
					if h := strings.TrimSpace(cosPlainText(cosHumanWorkbenchText(sp.Hint))); h != "" {
						line += " — " + h
					}
					ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).
						MaxLines(3).Wrap()
				}
				if in.BreakInfo != nil && reason != "" && strings.TrimSpace(in.BreakInfo.Rule) != "" {
					ui.Text(c, "卡点（"+in.BreakInfo.Rule+"）："+reason).FontSize(textXs).
						TextColor(p.Destructive).Margin(3, 0, 0, 0).MaxLines(4).Wrap()
				}
				if cr := strings.TrimSpace(cosHumanWorkbenchText(in.CloseReasonLabel)); cr != "" {
					ui.Text(c, "结束原因："+cosPlainText(cr)).FontSize(textXs).TextColor(p.MutedForeground).
						Margin(2, 0, 0, 0).Wrap()
				}
				if ag := strings.TrimSpace(cosHumanWorkbenchText(in.AgentStateLabel)); ag != "" {
					ui.Text(c, "当前进度："+cosPlainText(ag)).FontSize(textXs).TextColor(p.MutedForeground).
						Margin(2, 0, 0, 0).Wrap()
				}
				if n := len(in.History); n > 0 {
					from := 0
					if n > 3 {
						from = n - 3
					}
					for _, h := range in.History[from:] {
						ui.Text(c, fmt.Sprintf("%s %s", cosalertsTime(h.At),
							orDash(cosPlainText(cosHumanWorkbenchText(h.Note))))).FontSize(textXs).
							TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(2).Wrap()
					}
				}
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
					gb := ui.ButtonBase(c.Key(s.key("oc-task-go-"+in.ID))).Shrink(0).Radius(999).
						Padding(3.25, 9.75).Label("去流程看板处理 ›")
					gb.Children(func() {
						ui.Text(c, "去流程看板处理 ›").FontSize(textXs).TextColor(p.Primary)
					})
					if gb.Clicked() {
						a.cosOCGoBoard(s, in)
					}
					// 复制任务摘要：任务卡头部是整卡可点按钮（内文字不可拖选），
					// 展开区给一键复制：单号/规则/问题/状态/当前步骤/下一步/负责人一行。
					tcb := ui.ButtonBase(c.Key(s.key("oc-task-copy-" + in.ID))).Shrink(0).Label("复制任务摘要")
					tcb.Children(func() { ui.Text(c, "复制任务摘要").FontSize(textXs).TextColor(p.MutedForeground) })
					if tcb.Clicked() {
						if sum := cosOCTaskSummaryText(in); sum != "" {
							c.WriteClipboard(sum)
							a.cosMutateState(s, func() { s.note = "已复制任务摘要" })
						}
					}
					if cosOCTaskStatusKey(in) == "todo" && s.client != nil && s.client.cosCanOperate() {
						ui.Text(c, "可推进：去流程看板由人点确认").FontSize(textXs).
							TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
					}
				})
			})
		}
	})
}

// cosOrderCenterRuleHitCard 没有流程实例时的真实规则命中卡（lifecycle.alerts）。
func (a *App) cosOrderCenterRuleHitCard(c *ui.Context, s *cosPanel, p *theme.Palette, al cosLifecycleAlert) {
	ui.Column(c).FillWidth().Shrink(0).Padding(7, 8).Radius(radiusSm).
		Border(1, p.Border.Alpha(0.85)).Margin(0, 0, 6, 0).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			if r := strings.TrimSpace(al.Rule); r != "" {
				g2Badge(c, r, p.MutedForeground, ui.Color{}, p.Border)
			}
			if v := strings.TrimSpace(cosHumanOrderMonitorText(al.Verdict)); v != "" {
				g2Badge(c, v, cvIndAmber(p), ui.Color{}, p.Border)
			}
			ui.Box(c).Grow(1)
			if ow := strings.TrimSpace(al.Owner); ow != "" {
				ui.Text(c, "负责人 "+ow).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			}
		})
		if note := strings.TrimSpace(cosHumanOrderMonitorText(al.Note)); note != "" {
			ui.Text(c, note).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
		}
		if r := strings.TrimSpace(al.Rule); r != "" {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				// 无流程实例时没有可推进的看板任务：明确去「任务」页签按规则筛选，而不是落进空白看板。
				gb := ui.ButtonBase(c.Key(s.key("oc-hit-go-" + r))).Shrink(0).Label("查看该规则任务 ›")
				gb.Children(func() { ui.Text(c, "查看该规则任务 ›").FontSize(textXs).TextColor(p.Primary) })
				if gb.Clicked() {
					a.cosboardOpenRule(s, r)
				}
			})
		}
	})
}

// cosOCGoBoard 去流程看板处理：带规则 + 单号（订单检索）过滤进「全部任务 · 流程看板」页签；
// 看板自己按权限决定推进/催办按钮。清掉无关筛选（负责人/我的/日期）避免把目标任务过滤掉。
func (a *App) cosOCGoBoard(s *cosPanel, in cosBoardInstance) {
	a.cosOCGoBoardFiltered(s, cosOCTaskRule(in), strings.TrimSpace(cosBoardSubject(in)))
}

// cosOCGoBoardFiltered 显式落到「流程看板」页签并保留目标单号 + 规则过滤。
// 注意：cosEnterSection(cosSecBoard) 会经 IA 默认回到「任务」页签，所以进入后再切到 board；
// 看板请求使用刚设置的 filters.Search（后端 /workflows q 已支持源单号 order_no）。
func (a *App) cosOCGoBoardFiltered(s *cosPanel, rule, search string) {
	bst := cosboardGetState()
	if bst == nil {
		a.cosEnterSection(s, cosSecBoard)
		return
	}
	bst.rule = strings.TrimSpace(rule)
	bst.filters.Search = strings.TrimSpace(search)
	bst.ownerIn = ""
	bst.mine = false
	bst.filters.DateFrom, bst.filters.DateTo = "", ""
	bst.data = nil
	a.cosEnterSection(s, cosSecBoard)
	cosIAGetState().tasksTab = "board"
}

// ---- 生命周期（真实节点/时间 + 折叠证据） ----

func cosOCNodeInk(p *theme.Palette, state string) ui.Color {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "done", "completed", "ok":
		return cosIndGreen(p)
	case "current":
		return p.Primary
	case "warn", "warning":
		return cvIndAmber(p)
	case "error", "failed":
		return p.Destructive
	}
	return p.MutedForeground.Alpha(0.45)
}

func (a *App) cosOrderCenterLifecycle(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosOrderCenterState, lc *cosOrderLifecycle) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(10, 0, 0, 0).Children(func() {
		ui.Text(c, "生命周期").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0)
		ui.Text(c, "以平台核对结果为准").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
	})
	cur := "当前：" + orDash(cosPlainText(lc.CurrentNode))
	if stt := strings.TrimSpace(lc.CurrentStatus); stt != "" {
		cur += "（" + cosFSLabel(stt) + "）"
	}
	if path := strings.TrimSpace(lc.Path); path != "" {
		cur += " · " + path
	}
	if lc.SyncAbnormal {
		cur += " · 同步异常（平台状态待核对）"
	}
	ui.Text(c, cur).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
	if len(lc.Nodes) == 0 {
		ui.Text(c, "暂时没有进度节点").FontSize(textXs).
			TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
	} else {
		ui.Row(c).FillWidth().Wrap().GapX(8).GapY(8).Margin(6, 0, 0, 0).Children(func() {
			for i := range lc.Nodes {
				n := lc.Nodes[i]
				ink := cosOCNodeInk(p, n.State)
				ui.Column(c).Width(112).Shrink(0).MinWidth(0).Children(func() {
					ui.Box(c).FillWidth().Height(4).Radius(2).Background(ink)
					label := strings.TrimSpace(n.Label)
					if label == "" {
						label = cosOMNodeLabel(n.Node)
					}
					label = cosPlainText(label)
					ui.Text(c, orDash(label)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).
						Margin(3, 0, 0, 0).MaxLines(1).Ellipsis("…")
					detail := ""
					if strings.EqualFold(strings.TrimSpace(n.State), "current") {
						detail = "当前"
					} else {
						detail = cosOMNodeStateLabel(n.State)
					}
					if r := strings.TrimSpace(n.Rule); r != "" {
						if detail != "" {
							detail += " · "
						}
						detail += r
					}
					if detail != "" {
						ui.Text(c, detail).FontSize(10.5).TextColor(ink).Margin(1, 0, 0, 0).
							MaxLines(1).Ellipsis("…")
					}
					if ts := strings.TrimSpace(n.EnteredAt); ts != "" {
						ui.Text(c, cosalertsTime(ts)).FontSize(10.5).TextColor(p.MutedForeground).
							Margin(1, 0, 0, 0).MaxLines(1).Ellipsis("…")
					}
				})
			}
		})
	}
	a.cosOrderCenterEvidenceFold(c, p, lc, st.selectedID)
}

// cosOCEvidenceLines 折叠区内容（纯函数，测试靶）：原因/完整步骤/建议动作/规则命中/节点明细/口径。
func cosOCEvidenceLines(lc *cosOrderLifecycle) []string {
	if lc == nil {
		return nil
	}
	var lines []string
	var reason, next string
	if bp := lc.Breakpoint; bp != nil {
		reason = strings.TrimSpace(bp.Reason)
		next = strings.TrimSpace(bp.NextAction)
		if reason != "" {
			lines = append(lines, "原因："+reason)
		}
		if next != "" {
			lines = append(lines, "完整处理步骤："+next)
		}
	}
	if rec := strings.TrimSpace(lc.RecommendedAction); rec != "" && !cosLifecycleActionRedundant(rec, next) {
		lines = append(lines, "建议动作："+rec)
	}
	if len(lc.Alerts) > 0 {
		lines = append(lines, "规则命中")
		for _, al := range lc.Alerts {
			parts := make([]string, 0, 5)
			if r := strings.TrimSpace(al.Rule); r != "" {
				parts = append(parts, r)
			}
			if v := strings.TrimSpace(cosHumanOrderMonitorText(al.Verdict)); v != "" {
				parts = append(parts, v)
			}
			if n := strings.TrimSpace(cosHumanOrderMonitorText(al.Note)); n != "" {
				parts = append(parts, n)
			}
			if ow := strings.TrimSpace(al.Owner); ow != "" {
				parts = append(parts, "负责人 "+ow)
			}
			if len(parts) > 0 {
				lines = append(lines, "• "+strings.Join(parts, " · "))
			}
		}
	}
	if len(lc.Nodes) > 0 {
		lines = append(lines, "节点明细")
		for _, n := range lc.Nodes {
			mark := "·"
			switch strings.ToLower(strings.TrimSpace(n.State)) {
			case "done", "completed", "ok":
				mark = "✓"
			case "warn", "warning":
				mark = "⚠"
			}
			label := strings.TrimSpace(n.Label)
			if label == "" {
				label = cosOMNodeLabel(n.Node)
			}
			label = cosPlainText(label)
			line := "  " + mark + " " + orDash(label)
			stateLabel := cosOMNodeStateLabel(n.State)
			if strings.EqualFold(strings.TrimSpace(n.State), "current") {
				stateLabel = "当前"
			}
			if stateLabel != "" {
				line += " · " + stateLabel
			}
			if r := strings.TrimSpace(n.Rule); r != "" {
				line += " · 规则 " + r
			}
			if ts := strings.TrimSpace(n.EnteredAt); ts != "" {
				line += " · " + cosalertsTime(ts)
			}
			lines = append(lines, line)
		}
	}
	lines = append(lines, "口径与边界",
		"• 订单进度和关键时间来自平台只读数据，以平台核对结果为准。",
		"• 订单状态是最近一次同步的结果，不是连续流水；平台没有记录真实发货或签收时刻时会如实显示未提供。",
		"• 单笔金额、应收和单价来自订单记录；缺失或当前账号无权查看时显示未提供，不用汇总金额代替。")
	return lines
}

func (a *App) cosOrderCenterEvidenceFold(c *ui.Context, p *theme.Palette, lc *cosOrderLifecycle, id string) {
	lines := cosOCEvidenceLines(lc)
	if len(lines) == 0 {
		return
	}
	label := "查看过程与规则明细"
	var meta []string
	if lc != nil {
		if len(lc.Nodes) > 0 {
			meta = append(meta, fmt.Sprintf("节点 %d 个", len(lc.Nodes)))
		}
		if len(lc.Alerts) > 0 {
			meta = append(meta, fmt.Sprintf("规则命中 %d 条", len(lc.Alerts)))
		}
	}
	if len(meta) > 0 {
		label += "（" + strings.Join(meta, " · ") + "）"
	}
	cosOMFold(c, p, "oc-ev-"+id, label, "收起过程与规则明细", strings.Join(lines, "\n"))
}

// ---- 照这单再下一单（既有真实能力；按权限出现） ----

func (a *App) cosOrderCenterReorder(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosOrderCenterState, lc *cosOrderLifecycle) {
	if lc == nil || len(st.obj) == 0 || s.client == nil || !s.client.cosCanOperate() {
		return
	}
	obj := st.obj
	cust := cosOCObjStr(obj, "customer_name")
	if cust == "" {
		cust = lc.Customer
	}
	goods := cosOCObjStr(obj, "goods_name")
	if goods == "" {
		goods = lc.Goods
	}
	date := cosOCObjStr(obj, "planned_ship_date")
	if date == "" {
		date = cosOCObjStr(obj, "delivery_date")
	}
	sent := cosReorderSentence(cust, goods, cosOCQuantity(obj, "quantity"), date,
		cosOCObjStr(obj, "receiver_name"), cosOCObjStr(obj, "receiver_phone"), cosOCObjStr(obj, "dropoff_address"))
	key := "reorder-oc-" + lc.ExternalID
	if !cosapprUI().expanded[key] {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(8, 0, 0, 0).Children(func() {
			rb := ui.ButtonBase(c.Key(s.key("ord-reorder-oc-" + lc.ExternalID))).Shrink(0).Label("照这单再下一单 ›")
			rb.Children(func() {
				ui.Text(c, "照这单再下一单 ›").FontSize(textXs).TextColor(p.MutedForeground)
			})
			if rb.Clicked() {
				cosapprUI().expanded[key] = true
			}
		})
		return
	}
	ui.Column(c).FillWidth().Margin(8, 0, 0, 0).Children(func() {
		ui.Text(c, "照这单再下一单（发到 #上线·下单）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground)
		ui.Text(c, "发送人=当前登录账号；发送后仍要人在 waylink 录单：").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		ui.Text(c, sent).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ok := ui.PrimaryButton(c, "确认发送").Key(s.key("ord-reorder-ok-oc-" + lc.ExternalID))
			ok.Shrink(0)
			if ok.Clicked() {
				a.cosOrderReorderSend(s, "oc", lc.ExternalID, sent)
			}
			cp := ui.ButtonBase(c.Key(s.key("ord-reorder-copy-oc-" + lc.ExternalID))).Shrink(0).Label("复制")
			cp.Children(func() { ui.Text(c, "复制").FontSize(textXs).TextColor(p.MutedForeground) })
			if cp.Clicked() {
				c.WriteClipboard(sent)
				a.cosMutateState(s, func() { s.note = "已复制下单语句" })
			}
			cc := ui.ButtonBase(c.Key(s.key("ord-reorder-cancel-oc-" + lc.ExternalID))).Shrink(0).Label("取消")
			cc.Children(func() { ui.Text(c, "取消").FontSize(textXs).TextColor(p.MutedForeground) })
			if cc.Clicked() {
				delete(cosapprUI().expanded, key)
			}
		})
	})
}
