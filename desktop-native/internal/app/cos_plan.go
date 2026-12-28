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

func (c *cosClient) platformPlanTasksFor(tenant string) (*cosPlanTasksResp, error) {
	b, err := c.cosTenantGetBytesFor(tenant, "/platform/plan-tasks")
	if err != nil {
		return nil, err
	}
	v, err := cosDecodeSource[cosPlanTasksResp](b)
	if err != nil {
		return nil, err
	}
	return &v, nil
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

func cosPlanStatusLabel(r cosPlanTaskRow) string {
	if s := strings.TrimSpace(r.SurfaceStatusLabel); s != "" {
		return s
	}
	if s := strings.TrimSpace(r.SurfaceStatus); s != "" {
		return s
	}
	return strings.TrimSpace(r.Status)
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
	if st.data != nil && st.err == "" && st.tenant == cur {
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
	st.fetching, st.loading, st.err = true, true, ""
	go func() {
		data, err := cosFetchRetry2(func() (*cosPlanTasksResp, error) { return s.client.platformPlanTasksFor(cur) })
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.fetching, st.loading = false, false })
			return
		}
		a.cosMutateState(s, func() {
			st.fetching, st.loading = false, false
			if err != nil {
				st.tenant, st.err, st.data = cur, err.Error(), nil
				return
			}
			if st.tenant != cur {
				st.filter = ""
			}
			st.tenant, st.data, st.err = cur, data, ""
		})
	}()
}

// ---- 视图 ----

func (a *App) cosplanContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosplanGetState()
	cur, _ := s.client.tenantInfo()
	if !st.fetching && (st.tenant != cur || (st.data == nil && st.err == "")) {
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
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 12).AlignItems(ui.Center).Children(func() {
			head := fmt.Sprintf("排布表 · %d 个任务", d.Counts.Total)
			if day := strings.TrimSpace(d.Day); day != "" {
				head += " · " + day
			}
			if len(d.ByVehicle) > 0 {
				head += fmt.Sprintf(" · %d 台车", len(d.ByVehicle))
			}
			ui.Text(c, head).FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
			if cosRoleCanManageConsole(s) {
				ui.Button(c, "控制台管理").Key(s.key("plan-console")).Shrink(0).
					OnClick(func() { a.OpenCosConsoleWindow() })
			}
		})
		ui.Text(c, "只读：派车/改期/换车/调排布/清重复/发布批次请在旧控制台「无人车管理 · 排布表」办理；本页只展示排布与风险。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 8).Wrap()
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
				shown := 0
				for _, r := range d.Rows {
					if !cosPlanTaskMatchesFilter(r, st.filter) {
						continue
					}
					shown++
					a.cosPlanRowCard(c, p, r)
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
	ui.Column(c.Key("cos-plan-summary")).FillWidth().Padding(10).Margin(0, 0, 8, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "排布风险汇总").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1)
			if strings.TrimSpace(d.Source) != "" {
				ui.Text(c, "数据源 "+strings.TrimSpace(d.Source)).FontSize(textXs).TextColor(p.MutedForeground)
			}
		})
		ui.Text(c, fmt.Sprintf("总任务 %d · 已变更 %d · 冲突 %d · 计费告警 %d · 无坐标 %d · 未匹配实时 %d",
			cnt.Total, cnt.Changed, cnt.Conflict, cnt.BillingWarn, cnt.NoCoords, cnt.UnassignedLive)).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		ui.Text(c, fmt.Sprintf("DP 任务 %d · 调度任务 %d · 导入重复组 %d · 同车重复组 %d · 取消空单 %d",
			cnt.DpAll, cnt.DispatchAll, cnt.ImportDupGroups, cnt.DupMoveGroups, cnt.CancelledEmpty)).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		batch := fmt.Sprintf("最新批次 %d（DP %d 单）", cnt.LatestBatchID, cnt.LatestDpCount)
		if cnt.StaleDpCount > 0 {
			batch += fmt.Sprintf(" · 旧批次 DP %d 单", cnt.StaleDpCount)
		}
		if len(cnt.StaleBatchIDs) > 0 {
			ids := make([]string, 0, len(cnt.StaleBatchIDs))
			for _, id := range cnt.StaleBatchIDs {
				ids = append(ids, fmt.Sprintf("%d", id))
			}
			batch += "（旧批次 ID：" + strings.Join(ids, "、") + "）"
		}
		ui.Text(c, batch).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		if len(cnt.ChangedSrc) > 0 {
			parts := make([]string, 0, len(cnt.ChangedSrc))
			for k, v := range cnt.ChangedSrc {
				parts = append(parts, fmt.Sprintf("%s %d", k, v))
			}
			ui.Text(c, "变更来源："+strings.Join(parts, " · ")).FontSize(textXs).
				TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
	})
}

func (a *App) cosPlanRowCard(c *ui.Context, p *theme.Palette, r cosPlanTaskRow) {
	ui.Column(c.Key("cos-plan-task-"+r.TaskNo)).FillWidth().Padding(8).Margin(0, 0, 5, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, r.TaskNo).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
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
				g2Badge(c, "车辆校验", cvIndAmber(p), ui.Color{}, p.Border)
			}
			if !r.Matched {
				g2Badge(c, "未匹配", p.MutedForeground, ui.Color{}, p.Border)
			}
			if st := cosPlanStatusLabel(r); st != "" {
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
		if r.ChangedSrcLabel != "" {
			ui.Text(c, "变更来源 "+r.ChangedSrcLabel).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		if txt := cosPlanConflictText(r.ConflictWith); txt != "" {
			ui.Text(c, "冲突对象："+txt).FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
		}
	})
}
