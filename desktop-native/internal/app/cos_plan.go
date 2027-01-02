package app

// 排布表（只读原生页，2026-12-29 统一 Web 页面切片 #7，无人车租户专属）。
//
// 数据源（旧控制台「无人车管理 · 排布表」同源，只读 GET）：
//   GET /v1/tenants/{t}/platform/plan-tasks
//     → {source, day, date, counts:{total,changed,changed_src,conflict,billing_warn,
//        no_coords,import_dup_groups,dup_move_groups,dp_all,dispatch_all,unassigned_live,
//        cancelled_empty,stale_dp_count,latest_batch_id,latest_dp_count,stale_batch_ids},
//        rows:[{task_no,origin,dest,origin_name,dest_name,distance_km,vehicle_code,
//        vehicle_plate,surface_status,surface_status_label,matched,required_cabin_display,
//        planned_depart_at,status,changed,route_changed,rebalanced,moved_by_car,
//        changed_src_label,vehicle_ok,billing_warn,coords_ok,conflict_with,batch_id}],
//        by_vehicle:[{vehicle_code,vehicle_plate,vehicle_status,battery_pct,task_ids}]}
//
// 红线：只读；派车/改期/换车/调排布/清重复/发布批次在旧控制台；本页只读展示排布与风险。

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecPlan = "plan"

type cosPlanCounts struct {
	Total           int            `json:"total"`
	Changed         int            `json:"changed"`
	ChangedSrc      map[string]int `json:"changed_src"`
	Conflict        int            `json:"conflict"`
	BillingWarn     int            `json:"billing_warn"`
	NoCoords        int            `json:"no_coords"`
	ImportDupGroups int            `json:"import_dup_groups"`
	DupMoveGroups   int            `json:"dup_move_groups"`
	DpAll           int            `json:"dp_all"`
	DispatchAll     int            `json:"dispatch_all"`
	UnassignedLive  int            `json:"unassigned_live"`
	CancelledEmpty  int            `json:"cancelled_empty"`
	StaleDpCount    int            `json:"stale_dp_count"`
	LatestBatchID   int            `json:"latest_batch_id"`
	LatestDpCount   int            `json:"latest_dp_count"`
	StaleBatchIDs   []int          `json:"stale_batch_ids"`
}

type cosPlanTaskRow struct {
	TaskID               int     `json:"task_id"`
	TaskNo               string  `json:"task_no"`
	Origin               string  `json:"origin"`
	Dest                 string  `json:"dest"`
	OriginCode           string  `json:"origin_code"`
	DestCode             string  `json:"dest_code"`
	OriginName           string  `json:"origin_name"`
	DestName             string  `json:"dest_name"`
	RouteCode            string  `json:"route_code"`
	DistanceKm           float64 `json:"distance_km"`
	VehicleCode          string  `json:"vehicle_code"`
	VehiclePlate         string  `json:"vehicle_plate"`
	SurfaceStatus        string  `json:"surface_status"`
	SurfaceStatusLabel   string  `json:"surface_status_label"`
	ActualVehicleCode    string  `json:"actual_vehicle_code"`
	ActualVehiclePlate   string  `json:"actual_vehicle_plate"`
	Matched              bool    `json:"matched"`
	RequiredCabin        string  `json:"required_cabin"`
	RequiredCabinDisplay string  `json:"required_cabin_display"`
	PlannedDepartAt      string  `json:"planned_depart_at"`
	DispatchedAt         string  `json:"dispatched_at"`
	ArrivedAt            string  `json:"arrived_at"`
	Status               string  `json:"status"`
	Changed              bool    `json:"changed"`
	RouteChanged         bool    `json:"route_changed"`
	Rebalanced           bool    `json:"rebalanced"`
	MovedByCar           bool    `json:"moved_by_car"`
	ChangedSrcLabel      string  `json:"changed_src_label"`
	VehicleOK            bool    `json:"vehicle_ok"`
	BillingWarn          bool    `json:"billing_warn"`
	CoordsOK             bool    `json:"coords_ok"`
	ConflictWith         any     `json:"conflict_with"`
	DupMoveWith          any     `json:"dup_move_with"`
	BatchID              int     `json:"batch_id"`
}

type cosPlanByVehicle struct {
	VehicleCode   string   `json:"vehicle_code"`
	VehiclePlate  string   `json:"vehicle_plate"`
	VehicleStatus string   `json:"vehicle_status"`
	BatteryPct    *float64 `json:"battery_pct"`
	TaskIDs       []int    `json:"task_ids"`
}

type cosPlanTasksResp struct {
	Source    string             `json:"source"`
	Day       string             `json:"day"`
	Date      string             `json:"date"`
	Counts    cosPlanCounts      `json:"counts"`
	Rows      []cosPlanTaskRow   `json:"rows"`
	ByVehicle []cosPlanByVehicle `json:"by_vehicle"`
}

// ---- 拉取 ----

// platformPlanTasksForDay 拉排布表（day 空 = 后端默认今天）。后端真值：支持 day 参数
// （GET /v1/tenants/{t}/platform/plan-tasks?day=）；其余筛选后端没有参数 → 前端本地过滤。
func (c *cosClient) platformPlanTasksForDay(tenant, day string) (*cosPlanTasksResp, error) {
	path := "/platform/plan-tasks"
	if d := strings.TrimSpace(day); d != "" {
		path += "?day=" + urlQueryEscape(d)
	}
	b, err := c.cosTenantGetBytesFor(tenant, path)
	if err != nil {
		return nil, err
	}
	v, err := cosDecodeSource[cosPlanTasksResp](b)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func (c *cosClient) platformPlanTasksFor(tenant string) (*cosPlanTasksResp, error) {
	return c.platformPlanTasksForDay(tenant, "")
}

func (c *cosClient) platformPlanTasksAvailableProbe() error {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	_, err := c.platformPlanTasksFor(tenant)
	return err
}

// ---- 纯函数（测试靶）----

func cosPlanTaskIsChanged(r cosPlanTaskRow) bool {
	return r.Changed || r.RouteChanged || r.Rebalanced || r.MovedByCar
}

// cosPlanTaskSearchText 该行参与搜索的字段（任务号/车牌/起终点/车型/批次/变更来源/状态）。
func cosPlanTaskSearchText(r cosPlanTaskRow) []string {
	batch := ""
	if r.BatchID > 0 {
		batch = fmt.Sprintf("批次 %d", r.BatchID)
	}
	return []string{
		r.TaskNo, r.VehiclePlate, r.VehicleCode, r.ActualVehiclePlate, r.ActualVehicleCode,
		r.Origin, r.Dest, r.OriginName, r.DestName, r.RouteCode,
		r.RequiredCabin, r.RequiredCabinDisplay,
		batch, r.ChangedSrcLabel, cosPlanStatusLabel(r),
	}
}

// cosPlanTaskMatchesSearch 模糊搜索（仅当前页本地过滤：后端 plan-tasks 只有 day 参数）。
func cosPlanTaskMatchesSearch(r cosPlanTaskRow, q string) bool {
	return cosMatchText(q, cosPlanTaskSearchText(r)...)
}

func cosPlanTaskMatchesFilter(r cosPlanTaskRow, filter string) bool {
	switch strings.TrimSpace(filter) {
	case "":
		return true
	case "changed":
		return cosPlanTaskIsChanged(r)
	case "unmatched":
		return !r.Matched
	case "unassigned":
		return strings.TrimSpace(r.VehicleCode) == "" && strings.TrimSpace(r.VehiclePlate) == ""
	case "conflict":
		return r.ConflictWith != nil
	case "billing_warn":
		return r.BillingWarn
	case "no_coords":
		return !r.CoordsOK
	case "vehicle_warn":
		return !r.VehicleOK
	default:
		return true
	}
}

type cosPlanFilterOption struct {
	Key   string
	Label string
	Count int
}

func cosPlanFilterOptions(rows []cosPlanTaskRow) []cosPlanFilterOption {
	changed, unmatched, unassigned, conflict, billing, noCoords, vehWarn := 0, 0, 0, 0, 0, 0, 0
	for _, r := range rows {
		if cosPlanTaskIsChanged(r) {
			changed++
		}
		if !r.Matched {
			unmatched++
		}
		if strings.TrimSpace(r.VehicleCode) == "" && strings.TrimSpace(r.VehiclePlate) == "" {
			unassigned++
		}
		if r.ConflictWith != nil {
			conflict++
		}
		if r.BillingWarn {
			billing++
		}
		if !r.CoordsOK {
			noCoords++
		}
		if !r.VehicleOK {
			vehWarn++
		}
	}
	return []cosPlanFilterOption{
		{Key: "", Label: "全部", Count: len(rows)},
		{Key: "changed", Label: "有变更", Count: changed},
		{Key: "unmatched", Label: "未匹配", Count: unmatched},
		{Key: "unassigned", Label: "未派车", Count: unassigned},
		{Key: "conflict", Label: "冲突", Count: conflict},
		{Key: "billing_warn", Label: "计费告警", Count: billing},
		{Key: "no_coords", Label: "无坐标", Count: noCoords},
		{Key: "vehicle_warn", Label: "车辆校验", Count: vehWarn},
	}
}

// cosPlanSurfaceStatusLabel 平台排布「五屏牌/态投影」的 surface_status 代码→中文。
// 这是旧汇总投影（会把已卸货/已结算并成已完成、把异常落成待发），只作兼容兜底；
// 有落库 status 时一律用统一 9 态映射，不拿它盖掉落库 9 态。
func cosPlanSurfaceStatusLabel(st string) string {
	switch strings.ToLower(strings.TrimSpace(st)) {
	case "pending":
		return "待发"
	case "recorded_depart":
		return "已记录发车"
	case "enroute":
		return "在途"
	case "awaiting_unload":
		return "待卸"
	case "completed":
		return "已完成"
	case "cancelled", "canceled":
		return "已取消"
	}
	return strings.TrimSpace(st) // 中文标签/未知值原样，不丢信息
}

// cosPlanStatusLabel 排布任务状态中文：优先落库 status（统一 9 态映射，未知原样 raw），
// 其次平台 surface_status_label / surface_status 旧投影字段（修掉旧实现回显英文 raw）。
func cosPlanStatusLabel(r cosPlanTaskRow) string {
	if s := strings.TrimSpace(r.Status); s != "" {
		return cosUVDTaskStatusLabel(s)
	}
	if s := strings.TrimSpace(r.SurfaceStatusLabel); s != "" {
		return s
	}
	if s := strings.TrimSpace(r.SurfaceStatus); s != "" {
		return cosPlanSurfaceStatusLabel(s)
	}
	return ""
}

// cosPlanTaskCopyText 排布任务行复制文案：任务号 + 任务ID + 落库状态(raw) + 平台汇总视图。
func cosPlanTaskCopyText(r cosPlanTaskRow) string {
	parts := make([]string, 0, 4)
	if no := strings.TrimSpace(r.TaskNo); no != "" {
		parts = append(parts, "任务号 "+no)
	}
	if r.TaskID > 0 {
		parts = append(parts, "任务ID "+itoa(r.TaskID))
	}
	parts = append(parts, "源平台落库状态 "+cosUVDTaskStatusLabelWithRaw(r.Status))
	if s := strings.TrimSpace(r.SurfaceStatusLabel); s != "" {
		parts = append(parts, "平台汇总视图 "+s)
	} else if s := strings.TrimSpace(r.SurfaceStatus); s != "" {
		parts = append(parts, "平台汇总视图 "+cosPlanSurfaceStatusLabel(s))
	}
	return strings.Join(parts, " · ")
}

func cosPlanRouteText(r cosPlanTaskRow) string {
	o := strings.TrimSpace(r.OriginName)
	if o == "" {
		o = strings.TrimSpace(r.Origin)
	}
	d := strings.TrimSpace(r.DestName)
	if d == "" {
		d = strings.TrimSpace(r.Dest)
	}
	if o == "" && d == "" {
		return "—"
	}
	return o + " → " + d
}

func cosPlanVehicleText(r cosPlanTaskRow) string {
	if p := strings.TrimSpace(r.VehiclePlate); p != "" {
		return p
	}
	if c := strings.TrimSpace(r.VehicleCode); c != "" {
		return c
	}
	if ap := strings.TrimSpace(r.ActualVehiclePlate); ap != "" {
		return "实际 " + ap
	}
	if ac := strings.TrimSpace(r.ActualVehicleCode); ac != "" {
		return "实际 " + ac
	}
	return "未派车"
}

// cosPlanDepartText 计划发车时间（无时区的平台本地时间，不强行换算）：T → 空格。
func cosPlanDepartText(s string) string {
	t := strings.TrimSpace(s)
	if t == "" {
		return "—"
	}
	t = strings.Replace(t, "T", " ", 1)
	if len(t) >= 16 {
		return t[:16]
	}
	return t
}

func cosPlanConflictText(v any) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case float64:
		if x == float64(int64(x)) {
			return fmt.Sprintf("%d", int64(x))
		}
		return fmt.Sprintf("%v", x)
	case bool:
		if x {
			return "是"
		}
		return ""
	default:
		return fmt.Sprintf("%v", v)
	}
}

// ---- 状态与拉取 ----

type cosplanState struct {
	tenant   string
	fetching bool
	loading  bool
	err      string
	data     *cosPlanTasksResp
	filter   string
	search   string
	day      cosListFilterState // 日期筛选（单日口径：今天/昨天/自定义）
	fetched  string             // 已拉取的 day（""=默认今天）；与 day 变化对照触发重拉
}

var cosplanSt *cosplanState

func cosplanGetState() *cosplanState {
	if cosplanSt == nil {
		cosplanSt = &cosplanState{}
	}
	return cosplanSt
}

func (a *App) cosplanEnsure(s *cosPanel) {
	st := cosplanGetState()
	cur, _ := s.client.tenantInfo()
	if st.fetching || st.loading {
		return
	}
	day := st.day.cosListFilterDay()
	if st.data != nil && st.err == "" && st.tenant == cur && st.fetched == day {
		return
	}
	a.cosplanFetch(s)
}

func (a *App) cosplanFetch(s *cosPanel) {
	st := cosplanGetState()
	if st.fetching {
		return
	}
	cur, _ := s.client.tenantInfo()
	if strings.TrimSpace(cur) == "" {
		st.err = "未登录或没有可用租户"
		return
	}
	day := st.day.cosListFilterDay()
	st.fetching, st.loading, st.err = true, true, ""
	go func() {
		data, err := cosFetchRetry2(func() (*cosPlanTasksResp, error) { return s.client.platformPlanTasksForDay(cur, day) })
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.fetching, st.loading = false, false })
			return
		}
		a.cosMutateState(s, func() {
			st.fetching, st.loading = false, false
			if err != nil {
				st.tenant, st.err, st.data, st.fetched = cur, err.Error(), nil, ""
				return
			}
			if st.tenant != cur {
				st.filter, st.search = "", ""
			}
			st.tenant, st.data, st.err, st.fetched = cur, data, "", day
		})
	}()
}

// ---- 视图 ----

func (a *App) cosplanContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosplanGetState()
	cur, _ := s.client.tenantInfo()
	day := st.day.cosListFilterDay()
	if !st.fetching && (st.tenant != cur || st.fetched != day || (st.data == nil && st.err == "")) {
		a.cosplanFetch(s)
	}
	if st.tenant == cur && st.err != "" {
		ui.Column(c).Children(func() {
			cosErrLine(c, p, st.err)
			ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
				ui.Button(c, "重试").Key(s.key("plan-retry")).Shrink(0).OnClick(func() { a.cosplanFetch(s) })
			})
		})
		return
	}
	if st.data == nil || st.tenant != cur {
		cosLoadingLine(c, p)
		return
	}
	d := st.data
	ui.Column(c.Key("cos-plan")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		head := fmt.Sprintf("%d 个任务", d.Counts.Total)
		if day := strings.TrimSpace(d.Day); day != "" {
			head += " · " + day
		}
		if len(d.ByVehicle) > 0 {
			head += fmt.Sprintf(" · %d 台车", len(d.ByVehicle))
		}
		cosOrcaHeader(c, s, p, "plan", "排布表", head, "", nil, nil, "", nil, nil)
		ui.Text(c, "排布表（平台 plan-tune/tasks 代理）；逐项风险处置在任务卡「处置」内：预览 → 提交待审批 → 另一人批准后服务端校验并回读；整组换车在页底。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 8).Wrap()
		// 上传 Excel 预览入口（owner/ops；viewer 只读提示；只调固定 apply=false 的只读预览）。
		a.cosPlanImportEntry(c, s, p)
		// 筛选条：日期（后端 day 参数）+ 关键词（前端本地过滤）+ 清空
		ui.Row(c).FillWidth().Wrap().Gap(4).AlignItems(ui.Center).Padding(0, 0, 4, 0).Children(func() {
			cosDateRangeBar(c, p, s.key("plan"), &st.day, cosDayPresets(), nil) // day 变化由 cosplanEnsure 对照 fetched 重拉
			cosListSearchInput(c, p, s.key("plan"), "搜索", "任务号 / 车牌 / 起终点 / 车型 / 批次 / 变更来源", &st.search, nil)
			if st.search != "" || st.filter != "" || st.day.cosListActive() {
				cb := ui.ButtonBase(c.Key(s.key("plan-clear"))).Shrink(0).Label("清空筛选")
				cb.Children(func() { ui.Text(c, "清空筛选").FontSize(textXs).TextColor(p.Primary).MaxLines(1) })
				if cb.Clicked() {
					st.search, st.filter = "", ""
					st.day.cosListClear()
					cosListSyncPrev(&st.search)
					cosListSyncPrev(&st.day.DateFrom)
					cosListSyncPrev(&st.day.DateTo)
				}
			}
		})
		if strings.TrimSpace(st.search) != "" {
			cosLocalFilterNote(c, p, "搜索仅当前页本地过滤（后端排布表接口没有关键词参数）")
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				a.cosPlanSummaryCard(c, p, d)
				// 筛选 chips
				chips := ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Margin(4, 0, 6, 0)
				chips.Children(func() {
					for _, opt := range cosPlanFilterOptions(d.Rows) {
						opt := opt
						if opt.Key != "" && opt.Count == 0 && st.filter != opt.Key {
							continue // 0 项的风险筛选不占位置；选中后保留可见
						}
						label := fmt.Sprintf("%s %d", opt.Label, opt.Count)
						b := ui.ButtonBase(c.Key(s.key("plan-filter-"+opt.Key))).Shrink(0).Radius(999).
							Padding(3.25, 9.75).AlignItems(ui.Center).Label(label)
						active := st.filter == opt.Key
						switch {
						case active:
							b.Background(p.Primary.Alpha(0.12))
						case b.Hovered():
							b.Background(p.Muted.Alpha(0.6))
						}
						b.Children(func() {
							ink := p.MutedForeground
							if active {
								ink = p.Primary
							}
							ui.Text(c, label).FontSize(textXs).TextColor(ink).MaxLines(1)
						})
						if b.Clicked() && st.filter != opt.Key {
							st.filter = opt.Key
						}
					}
				})
				// 车辆校验中文说明（筛选激活时展开；校验原因平台未随行返回，只筛+说明不编造）
				if st.filter == "vehicle_warn" {
					ui.Column(c).FillWidth().Padding(8).Margin(0, 0, 6, 0).Radius(radiusSm).
						Border(1, p.Border).Background(p.Card).Children(func() {
						ui.Text(c, "车辆校验是什么").FontSize(textXs).FontWeight(600).TextColor(p.Foreground)
						ui.Text(c, "平台在排布表里给这些任务标了「车辆校验」未通过（如车型/车辆条件不符）。具体校验原因平台当前没有随行返回，这里只能筛出清单；要看原始标记请在排布数据源里对照该任务行。").
							FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
					})
				}
				shown := 0
				for _, r := range d.Rows {
					if !cosPlanTaskMatchesFilter(r, st.filter) || !cosPlanTaskMatchesSearch(r, st.search) {
						continue
					}
					shown++
					a.cosPlanRowCard(c, s, p, r, st)
				}
				if shown == 0 {
					ui.Text(c, "当前筛选没有任务（换个筛选试试）。").FontSize(textBody).
						TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
				}
				a.cosPlanGroupSwapSection(c, s, p)
			})
		})
	})
}

func (a *App) cosPlanSummaryCard(c *ui.Context, p *theme.Palette, d *cosPlanTasksResp) {
	cnt := d.Counts
	ui.Column(c.Key("cos-plan-summary")).FillWidth().Margin(0, 0, 8, 0).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "排布风险汇总").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1)
			if strings.TrimSpace(d.Source) != "" {
				ui.Text(c, "数据源 "+strings.TrimSpace(d.Source)).FontSize(textXs).TextColor(p.MutedForeground)
			}
		})
		// 数字用指标卡，明细用两列表格（UVD-OS-02：长文字行改卡片 + 表格）。
		a.cosMetricStrip(c, p, []cosMetric{
			{Label: "总任务", Value: fmt.Sprintf("%d", cnt.Total)},
			{Label: "已变更", Value: fmt.Sprintf("%d", cnt.Changed)},
			{Label: "冲突", Value: fmt.Sprintf("%d", cnt.Conflict)},
			{Label: "计费告警", Value: fmt.Sprintf("%d", cnt.BillingWarn)},
		})
		unmatchedLive := 0
		for _, r := range d.Rows {
			if !r.Matched {
				unmatchedLive++
			}
		}
		batch := fmt.Sprintf("%d（DP %d 单）", cnt.LatestBatchID, cnt.LatestDpCount)
		if cnt.StaleDpCount > 0 {
			batch += fmt.Sprintf(" · 旧批次 DP %d 单", cnt.StaleDpCount)
		}
		if len(cnt.StaleBatchIDs) > 0 {
			ids := make([]string, 0, len(cnt.StaleBatchIDs))
			for _, id := range cnt.StaleBatchIDs {
				ids = append(ids, fmt.Sprintf("%d", id))
			}
			batch += " · 旧批次 ID：" + strings.Join(ids, "、")
		}
		rows := [][2]string{
			{"无坐标", fmt.Sprintf("%d", cnt.NoCoords)},
			{"未匹配（实时）", fmt.Sprintf("%d", unmatchedLive)},
			{"未派车", fmt.Sprintf("%d", cnt.UnassignedLive)},
			{"DP 任务", fmt.Sprintf("%d", cnt.DpAll)},
			{"调度任务", fmt.Sprintf("%d", cnt.DispatchAll)},
			{"导入重复组", fmt.Sprintf("%d", cnt.ImportDupGroups)},
			{"同车重复组", fmt.Sprintf("%d", cnt.DupMoveGroups)},
			{"取消空单", fmt.Sprintf("%d", cnt.CancelledEmpty)},
			{"最新批次", batch},
		}
		if len(cnt.ChangedSrc) > 0 {
			parts := make([]string, 0, len(cnt.ChangedSrc))
			for k, v := range cnt.ChangedSrc {
				parts = append(parts, fmt.Sprintf("%s %d", k, v))
			}
			rows = append(rows, [2]string{"变更来源", strings.Join(parts, " · ")})
		}
		ui.Column(c).FillWidth().Margin(8, 0, 0, 0).Radius(radiusSm).
			Border(1, p.Border.Alpha(0.8)).Background(p.Card).Children(func() {
			for i, r := range rows {
				r := r
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Padding(5, 10).Children(func() {
					ui.Text(c, r[0]).FontSize(textXs).TextColor(p.MutedForeground).Width(88).Shrink(0)
					ui.Text(c, r[1]).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
				})
				if i < len(rows)-1 {
					ui.Box(c).FillWidth().Height(1).Background(p.Border.Alpha(0.45))
				}
			}
		})
	})
}

func (a *App) cosPlanRowCard(c *ui.Context, s *cosPanel, p *theme.Palette, r cosPlanTaskRow, st *cosplanState) {
	ui.Column(c.Key("cos-plan-task-"+r.TaskNo)).FillWidth().Padding(cosCardPadY()).Margin(0, 0, cosCardGap(), 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, r.TaskNo).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if (ghostIcon{w: 18, radius: radiusMd, icon: 11, fg: p.MutedForeground, hoverBg: p.Muted.Alpha(.5)}).build(c, p, luCopy, "复制任务号/ID/状态").Clicked() {
				c.WriteClipboard(cosPlanTaskCopyText(r))
			}
			if cosPlanTaskIsChanged(r) {
				g2Badge(c, "有变更", p.Primary, ui.Color{}, p.Border)
			}
			if r.ConflictWith != nil {
				g2Badge(c, "冲突", p.Destructive, ui.Color{}, p.Border)
			}
			if r.BillingWarn {
				g2Badge(c, "计费告警", cvIndAmber(p), ui.Color{}, p.Border)
			}
			if !r.CoordsOK {
				g2Badge(c, "无坐标", cvIndAmber(p), ui.Color{}, p.Border)
			}
			if !r.VehicleOK {
				// 「车辆校验」徽标可点击：筛出车辆校验任务（同顶部 chip；中文说明见筛选激活时的说明卡）
				vb := ui.ButtonBase(c.Key(s.key("plan-vehwarn-"+r.TaskNo))).Shrink(0).
					Radius(999).Padding(1, 6).Label("车辆校验")
				if st.filter == "vehicle_warn" {
					vb.Background(p.Primary.Alpha(0.12))
				}
				vb.Children(func() {
					ui.Text(c, "车辆校验").FontSize(textXs).TextColor(cvIndAmber(p)).MaxLines(1)
				})
				if vb.Clicked() && st.filter != "vehicle_warn" {
					st.filter = "vehicle_warn"
				}
			}
			if !r.Matched {
				g2Badge(c, "未匹配", p.MutedForeground, ui.Color{}, p.Border)
			}
			if raw := strings.TrimSpace(r.Status); raw != "" {
				cosUVDTaskStatusBadge(c, p, raw)
			} else if st := cosPlanStatusLabel(r); st != "" {
				g2Badge(c, st, p.MutedForeground, ui.Color{}, p.Border)
			}
		})
		ui.Text(c, cosPlanRouteText(r)).FontSize(textXs).TextColor(p.Foreground).Margin(3, 0, 0, 0).Wrap()
		meta := make([]string, 0, 4)
		meta = append(meta, "车 "+cosPlanVehicleText(r))
		if t := cosPlanDepartText(r.PlannedDepartAt); t != "—" {
			meta = append(meta, "计划 "+t)
		}
		if r.DistanceKm > 0 {
			meta = append(meta, fmt.Sprintf("%.1f km", r.DistanceKm))
		}
		if cabin := strings.TrimSpace(r.RequiredCabinDisplay); cabin != "" {
			meta = append(meta, "车型 "+cabin)
		} else if cabin := strings.TrimSpace(r.RequiredCabin); cabin != "" {
			meta = append(meta, "车型 "+cabin)
		}
		if r.BatchID > 0 {
			meta = append(meta, fmt.Sprintf("批次 %d", r.BatchID))
		}
		ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		chain := cosDepartChainLine(cosDepartClock{
			PlannedAt: r.PlannedDepartAt, DispatchedAt: r.DispatchedAt, ArrivedAt: r.ArrivedAt,
			Status: strings.TrimSpace(r.Status),
		}, time.Now())
		ui.Text(c, chain).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		if s := strings.TrimSpace(r.SurfaceStatusLabel); s != "" && strings.TrimSpace(r.Status) != "" && s != cosUVDTaskStatusLabel(r.Status) {
			ui.Text(c, "平台汇总视图："+s).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		if r.ChangedSrcLabel != "" {
			ui.Text(c, "变更来源 "+r.ChangedSrcLabel).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		if cosPlanRiskHasAny(r) {
			rst := cosPlanRiskGet()
			label := "处置"
			if rst.openTask == r.TaskNo {
				label = "收起处置"
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				if mgBtn(c.Key(s.key("plan-risk-open-"+r.TaskNo)), p, btnOpt{V: btnOutline, Sm: true, Label: label}).Shrink(0).Clicked() {
					if rst.openTask == r.TaskNo {
						rst.openTask, rst.action, rst.preview, rst.previewErr, rst.confirm = "", "", nil, "", false
						rst.submitErr, rst.note, rst.approvalID = "", "", ""
					} else {
						rst.openTask, rst.action, rst.preview, rst.previewErr, rst.confirm = r.TaskNo, "", nil, "", false
						rst.submitErr, rst.note, rst.approvalID = "", "", ""
					}
				}
				ui.Text(c, "预览只读 → 另一人批准 → 服务端校验并回读；未接写口的风险只说明口径").
					FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
			})
			a.cosPlanRiskPanel(c, s, p, r, cosPlanRiskDay(st.data))
		}
		if txt := cosPlanConflictText(r.ConflictWith); txt != "" {
			ui.Text(c, "冲突对象："+txt).FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
		}
	})
}
