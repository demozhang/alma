package app

// 车辆管理（只读原生页，2026-12-29 统一 Web 页面切片 #5，无人车租户专属）。
//
// 数据源（只读 GET，旧控制台「无人车管理 · 车辆管理」同源）：
//   GET /v1/tenants/{t}/platform/vehicles        → 平台实时车辆（状态/电量/定位/维修/车型/城市…）
//   GET /v1/tenants/{t}/platform/vehicle-summary → 汇总（总数/状态计数/维修数/低电数）
//
// 红线：只读；不派车/不改期/不退役/不改绑定；写操作回旧控制台。仅无人车租户有该数据源
// （盛包 403 FEATURE_NOT_AVAILABLE，导航按可用性裁剪，同 cos_avail.go）。

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecVehicles = "vehicles"

type cosVehicleDerivedStatus struct {
	Code       string `json:"code"`
	Label      string `json:"label"`
	Confidence string `json:"confidence"`
}

type cosVehicle struct {
	ID                any                      `json:"id"`
	Code              string                   `json:"code"`
	PlateNo           string                   `json:"plate_no"`
	ActivatedAt       string                   `json:"activated_at"`
	V3DispatchEnabled bool                     `json:"v3_dispatch_enabled"`
	Status            string                   `json:"status"`
	DisplayStatus     string                   `json:"display_status"`
	DerivedStatus     *cosVehicleDerivedStatus `json:"derived_status"`
	LocationText      string                   `json:"location_text"`
	Lat               *float64                 `json:"lat"`
	Lng               *float64                 `json:"lng"`
	GpsUpdatedAgeMin  *float64                 `json:"gps_updated_age_min"`
	BatteryPercent    *float64                 `json:"battery_percent"`
	Model             string                   `json:"model"`
	ModelName         string                   `json:"model_name"`
	Vin               string                   `json:"vin"`
	UvModelCode       string                   `json:"uv_model_code"`
	InMaintenance     bool                     `json:"in_maintenance"`
	UpdatedAt         string                   `json:"updated_at"`
	City              string                   `json:"city"`
	AssignCity        string                   `json:"assign_city"`
	UsageType         string                   `json:"usage_type"`
	IsArchived        bool                     `json:"is_archived"`
	IsActivated       bool                     `json:"is_activated"`
	IsPilot           bool                     `json:"is_pilot"`
	PilotNote         string                   `json:"pilot_note"`
}

type cosVehiclesListResp struct {
	ReadOnly      bool           `json:"read_only"`
	Source        string         `json:"source"`
	Total         int            `json:"total"`
	Counts        map[string]int `json:"counts"`
	DisplayCounts map[string]int `json:"display_counts"`
	Items         []cosVehicle   `json:"items"`
}

type cosVehicleSummaryResp struct {
	ReadOnly    bool           `json:"read_only"`
	Source      string         `json:"source"`
	Total       int            `json:"total"`
	Counts      map[string]int `json:"counts"`
	Maintenance int            `json:"maintenance"`
	LowBattery  int            `json:"low_battery"`
}

type cosVehiclesData struct {
	List    *cosVehiclesListResp
	Summary *cosVehicleSummaryResp
}

// ---- 拉取 ----

func (c *cosClient) platformVehicleSummaryFor(tenant string) (*cosVehicleSummaryResp, error) {
	b, err := c.cosTenantGetBytesFor(tenant, "/platform/vehicle-summary")
	if err != nil {
		return nil, err
	}
	v, err := cosDecodeSource[cosVehicleSummaryResp](b)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func (c *cosClient) platformVehiclesFor(tenant string) (*cosVehiclesData, error) {
	lb, err := c.cosTenantGetBytesFor(tenant, "/platform/vehicles")
	if err != nil {
		return nil, err
	}
	list, err := cosDecodeSource[cosVehiclesListResp](lb)
	if err != nil {
		return nil, err
	}
	sb, err := c.cosTenantGetBytesFor(tenant, "/platform/vehicle-summary")
	if err != nil {
		return nil, err
	}
	sum, err := cosDecodeSource[cosVehicleSummaryResp](sb)
	if err != nil {
		return nil, err
	}
	return &cosVehiclesData{List: &list, Summary: &sum}, nil
}

// platformVehiclesAvailableProbe 给 cosAvailEnsure 的可用性探针（只读 summary；不看 items）。
func (c *cosClient) platformVehiclesAvailableProbe() error {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	_, err := c.platformVehicleSummaryFor(tenant)
	return err
}

// ---- 纯函数（测试靶）----

func cosVehiclePlatformStatusText(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "online":
		return "在线"
	case "charging":
		return "充电"
	case "offline":
		return "离线"
	default:
		return strings.TrimSpace(status)
	}
}

func cosVehicleDisplayLabel(v cosVehicle) string {
	if s := strings.TrimSpace(v.DisplayStatus); s != "" {
		return s
	}
	if v.DerivedStatus != nil {
		for _, s := range []string{v.DerivedStatus.Label, v.DerivedStatus.Code} {
			if t := strings.TrimSpace(s); t != "" {
				return t
			}
		}
	}
	return cosVehiclePlatformStatusText(v.Status)
}

func cosVehicleBatteryText(p *float64) string {
	if p == nil {
		return "电量 —"
	}
	if math.IsNaN(*p) || math.IsInf(*p, 0) {
		return "电量 —"
	}
	if math.Abs(*p-math.Round(*p)) < 0.05 {
		return fmt.Sprintf("电量 %.0f%%", *p)
	}
	return fmt.Sprintf("电量 %.1f%%", *p)
}

// cosVehicleBatteryLow 低电判定与后端 platform/ops-alerts 阈值一致（<15%）。
func cosVehicleBatteryLow(p *float64) bool {
	return p != nil && !math.IsNaN(*p) && *p < 15
}

func cosVehicleGpsAgeText(p *float64) string {
	if p == nil || math.IsNaN(*p) || math.IsInf(*p, 0) || *p < 0 {
		return "GPS 时间未知"
	}
	m := *p
	switch {
	case m < 60:
		return fmt.Sprintf("GPS %.0f 分钟前", m)
	case m < 24*60:
		return fmt.Sprintf("GPS %.1f 小时前", m/60)
	default:
		return fmt.Sprintf("GPS %.1f 天前", m/(24*60))
	}
}

// cosVehicleDisplayOrder 展示状态筛选顺序：常见四类在前，其余按字母排序（不丢未知状态）。
func cosVehicleDisplayOrder(counts map[string]int) []string {
	pref := []string{"正常", "在途", "离线", "维修中"}
	seen := map[string]bool{}
	out := make([]string, 0, len(counts))
	for _, k := range pref {
		if _, ok := counts[k]; ok {
			out = append(out, k)
			seen[k] = true
		}
	}
	rest := make([]string, 0, len(counts))
	for k := range counts {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	return append(out, rest...)
}

// cosVehicleMatchesSearch 车辆关键词本地过滤：车牌/编号/车架号/车型/位置/状态。
// 后端平台车辆接口没有 q 参数 → 仅当前页本地过滤（UI 如实标注）。纯函数，测试靶。
func cosVehicleMatchesSearch(v cosVehicle, q string) bool {
	hay := []string{
		v.PlateNo, v.Code, v.Vin, v.Model, v.ModelName, v.UvModelCode, v.City, v.AssignCity, v.LocationText,
		v.UsageType, cosVehicleDisplayLabel(v), cosVehiclePlatformStatusText(v.Status),
	}
	return cosMatchText(q, hay...)
}

func cosVehiclesFiltered(items []cosVehicle, filter string) []cosVehicle {
	f := strings.TrimSpace(filter)
	if f == "" {
		return items
	}
	out := make([]cosVehicle, 0, len(items))
	for _, v := range items {
		if strings.TrimSpace(v.DisplayStatus) == f || strings.TrimSpace(cosVehicleDisplayLabel(v)) == f {
			out = append(out, v)
		}
	}
	return out
}

func cosVehicleTitle(v cosVehicle) string {
	for _, s := range []string{v.PlateNo, v.Code, v.Vin} {
		if t := strings.TrimSpace(s); t != "" {
			return t
		}
	}
	return "未知车辆"
}

// ---- 状态与拉取 ----

type cosvehiclesState struct {
	tenant   string
	fetching bool
	loading  bool
	err      string
	data     *cosVehiclesData
	filter   string
	search   string // 关键词（后端平台车辆接口没有参数 → 仅当前页本地过滤）
}

var cosvehiclesSt *cosvehiclesState

func cosvehiclesGetState() *cosvehiclesState {
	if cosvehiclesSt == nil {
		cosvehiclesSt = &cosvehiclesState{}
	}
	return cosvehiclesSt
}

func (a *App) cosvehiclesEnsure(s *cosPanel) {
	st := cosvehiclesGetState()
	cur, _ := s.client.tenantInfo()
	if st.fetching || st.loading {
		return
	}
	if st.data != nil && st.err == "" && st.tenant == cur {
		return
	}
	a.cosvehiclesFetch(s)
}

func (a *App) cosvehiclesFetch(s *cosPanel) {
	st := cosvehiclesGetState()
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
		data, err := cosFetchRetry2(func() (*cosVehiclesData, error) { return s.client.platformVehiclesFor(cur) })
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
				st.filter = "" // 换租户不带旧筛选
			}
			st.tenant, st.data, st.err = cur, data, ""
		})
	}()
}

// ---- 视图 ----

func (a *App) cosvehiclesContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosvehiclesGetState()
	cur, _ := s.client.tenantInfo()
	if !st.fetching && (st.tenant != cur || (st.data == nil && st.err == "")) {
		a.cosvehiclesFetch(s)
	}
	if st.tenant == cur && st.err != "" {
		ui.Column(c).Children(func() {
			cosErrLine(c, p, st.err)
			ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
				ui.Button(c, "重试").Key(s.key("vehicles-retry")).Shrink(0).OnClick(func() { a.cosvehiclesFetch(s) })
			})
		})
		return
	}
	if st.data == nil || st.tenant != cur || st.data.List == nil || st.data.Summary == nil {
		cosLoadingLine(c, p)
		return
	}
	list, sum := st.data.List, st.data.Summary
	ui.Column(c.Key("cos-vehicles")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 12).AlignItems(ui.Center).Children(func() {
			head := fmt.Sprintf("车辆管理 · %d 台", list.Total)
			if src := strings.TrimSpace(list.Source); src != "" {
				head += " · " + src
			}
			ui.Text(c, head).FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
		})
		ui.Text(c, "原生车辆写操作：改车牌/用途/激活/自动调度/V3 直发/归档/绑定客户（owner/ops 在车辆卡「写操作」内办理，服务端现签令牌并写审计）；派车/改期/换车见排布页，计费见计费页。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 8).Wrap()
		// 汇总一行。
		summary := fmt.Sprintf("平台状态：在线 %d · 充电 %d · 离线 %d · 维修中 %d · 低电量 %d",
			sum.Counts["online"], sum.Counts["charging"], sum.Counts["offline"], sum.Maintenance, sum.LowBattery)
		ui.Text(c, summary).FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 6).Wrap()
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				// 按显示状态筛选（正常/在途/离线/维修中 + 未知状态）。
				chips := ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Margin(2, 0, 6, 0)
				chips.Children(func() {
					opts := []string{""}
					opts = append(opts, cosVehicleDisplayOrder(list.DisplayCounts)...)
					for _, o := range opts {
						o := o
						label := fmt.Sprintf("全部 %d", list.Total)
						if o != "" {
							label = fmt.Sprintf("%s %d", o, list.DisplayCounts[o])
						}
						b := ui.ButtonBase(c.Key(s.key("vehicles-filter-"+o))).Shrink(0).Radius(999).
							Padding(3.25, 9.75).AlignItems(ui.Center).Label(label)
						active := st.filter == o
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
						if b.Clicked() && st.filter != o {
							st.filter = o
						}
					}
				})
				// 搜索（后端平台车辆接口没有参数 → 仅当前页本地过滤）
				ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Margin(2, 0, 6, 0).Children(func() {
					cosListSearchInput(c, p, s.key("vehicles"), "搜索", "搜车牌 / 编号 / 车架号 / 车型 / 位置", &st.search, nil)
					if st.search != "" {
						cb := ui.ButtonBase(c.Key(s.key("vehicles-search-clear"))).Shrink(0).Label("清空搜索")
						cb.Children(func() { ui.Text(c, "清空搜索").FontSize(textXs).TextColor(p.Primary).MaxLines(1) })
						if cb.Clicked() {
							st.search = ""
							cosListSyncPrev(&st.search)
						}
					}
				})
				if strings.TrimSpace(st.search) != "" {
					cosLocalFilterNote(c, p, "后端车辆接口没有关键词参数——仅当前页本地过滤。")
				}
				filtered := cosVehiclesFiltered(list.Items, st.filter)
				if q := strings.TrimSpace(st.search); q != "" {
					kept := filtered[:0]
					for _, v := range filtered {
						if cosVehicleMatchesSearch(v, q) {
							kept = append(kept, v)
						}
					}
					filtered = kept
				}
				if len(filtered) == 0 {
					ui.Text(c, "当前筛选没有车辆（换个筛选试试）。").FontSize(textBody).
						TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
					return
				}
				for _, v := range filtered {
					a.cosVehicleCard(c, s, p, v)
				}
			})
		})
	})
}

func cosVehicleDisplayInk(p *theme.Palette, label string) ui.Color {
	switch strings.TrimSpace(label) {
	case "正常":
		return cosIndGreen(p)
	case "在途":
		return p.Primary
	case "维修中":
		return p.Destructive
	case "离线":
		return cvIndAmber(p)
	default:
		return p.MutedForeground
	}
}

func (a *App) cosVehicleCard(c *ui.Context, s *cosPanel, p *theme.Palette, v cosVehicle) {
	display := cosVehicleDisplayLabel(v)
	ui.Column(c.Key("cos-vehicle-"+cosVehicleTitle(v))).FillWidth().Padding(9).Margin(0, 0, 6, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, cosVehicleTitle(v)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if v.IsPilot {
				g2Badge(c, "试点", p.MutedForeground, ui.Color{}, p.Border)
			}
			if v.IsArchived {
				g2Badge(c, "已归档", p.MutedForeground, ui.Color{}, p.Border)
			}
			if cosVehicleBatteryLow(v.BatteryPercent) {
				g2Badge(c, "低电", p.Destructive, ui.Color{}, p.Border)
			}
			if v.InMaintenance {
				g2Badge(c, "维修中", p.Destructive, ui.Color{}, p.Border)
			}
			g2Badge(c, display, cosVehicleDisplayInk(p, display), ui.Color{}, p.Border)
		})
		// 型号 / 平台状态 / 城市 / 用途。
		meta := make([]string, 0, 4)
		if code := strings.TrimSpace(v.Code); code != "" {
			meta = append(meta, code)
		}
		if m := strings.TrimSpace(v.ModelName); m != "" {
			meta = append(meta, m)
		} else if m := strings.TrimSpace(v.Model); m != "" {
			meta = append(meta, "车型 "+m)
		}
		if st := cosVehiclePlatformStatusText(v.Status); st != "" {
			meta = append(meta, "平台 "+st)
		}
		if city := strings.TrimSpace(v.AssignCity); city != "" {
			meta = append(meta, "城市 "+city)
		} else if city := strings.TrimSpace(v.City); city != "" {
			meta = append(meta, "城市 "+city)
		}
		if u := strings.TrimSpace(v.UsageType); u != "" {
			meta = append(meta, "用途 "+u)
		}
		if len(meta) > 0 {
			ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
		}
		// 电量 + GPS 年龄 + 定位。
		battInk := p.MutedForeground
		if cosVehicleBatteryLow(v.BatteryPercent) {
			battInk = p.Destructive
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
			ui.Text(c, cosVehicleBatteryText(v.BatteryPercent)).FontSize(textXs).TextColor(battInk).Shrink(0)
			ui.Text(c, cosVehicleGpsAgeText(v.GpsUpdatedAgeMin)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			if v.DerivedStatus != nil && strings.TrimSpace(v.DerivedStatus.Label) != "" && strings.TrimSpace(v.DerivedStatus.Label) != display {
				ui.Text(c, "推导："+strings.TrimSpace(v.DerivedStatus.Label)).FontSize(textXs).
					TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			}
		})
		if loc := strings.TrimSpace(v.LocationText); loc != "" {
			ui.Text(c, "定位："+loc).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		if ts := strings.TrimSpace(v.UpdatedAt); ts != "" {
			ui.Text(c, "更新 "+cosalertsTime(ts)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		}
		a.cosVehicleWriteCard(c, s, p, v)
	})
}
