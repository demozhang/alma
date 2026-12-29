package app

// 线路车效原生页（2026-12-29 P1，批5 只读代理；无人车租户专属）：
//   GET /v1/tenants/{t}/platform/vehicle-ops-report?days=30
//   → {read_only, source, days, date_from, date_to, routes:[{route_from/from_code/..., ...}], ...}
// 平台 admin/ops 令牌由服务端现签，浏览器不持凭据；只读，无写操作。
// 盛包租户探针 403/404 → 导航隐藏（cos_avail.go）。

import (
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecVehicleOps = "vehicle-ops"

type cosVehicleOpsReport struct {
	ReadOnly bool             `json:"read_only"`
	Source   string           `json:"source"`
	Days     int              `json:"days"`
	DateFrom string           `json:"date_from"`
	DateTo   string           `json:"date_to"`
	Routes   []map[string]any `json:"routes"`
	Note     string           `json:"note"`
}

func (c *cosClient) cosVehicleOpsReportFor(tenant string, days int) (*cosVehicleOpsReport, error) {
	if days <= 0 {
		days = 30
	}
	b, err := c.cosTenantGetBytesFor(tenant, fmt.Sprintf("/platform/vehicle-ops-report?days=%d", days))
	if err != nil {
		return nil, err
	}
	r, err := cosDecodeSource[cosVehicleOpsReport](b)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (c *cosClient) cosVehicleOpsAvailableProbe() error {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	_, err := c.cosVehicleOpsReportFor(tenant, 30)
	return err
}

func cosVehicleOpsRouteTitle(rt map[string]any) string {
	pick := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := rt[k]; ok && v != nil {
				s := strings.TrimSpace(fmt.Sprint(v))
				if s != "" && s != "<nil>" {
					return s
				}
			}
		}
		return ""
	}
	from := pick("route_from", "from_code", "from", "origin", "origin_site_name", "origin")
	to := pick("route_to", "to_code", "to", "dest", "dest_site_name", "destination")
	if from == "" && to == "" {
		if s := pick("route_name", "od", "name"); s != "" {
			return s
		}
		return "未命名线路"
	}
	return from + "→" + to
}

var cosVehicleOpsSkipKeys = map[string]bool{
	"route_from": true, "route_to": true, "from_code": true, "to_code": true,
	"from": true, "to": true, "origin": true, "destination": true,
	"origin_site_name": true, "dest_site_name": true, "route_name": true,
}

func cosVehicleOpsScalar(v any) (string, bool) {
	switch x := v.(type) {
	case nil:
		return "", false
	case string:
		s := strings.TrimSpace(x)
		return s, s != ""
	case float64:
		if x == float64(int64(x)) {
			return fmt.Sprintf("%.0f", x), true
		}
		return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", x), "0"), "."), true
	case bool:
		if x {
			return "true", true
		}
		return "false", true
	default:
		s := strings.TrimSpace(fmt.Sprint(v))
		if s == "" || strings.HasPrefix(s, "map[") || strings.HasPrefix(s, "[") {
			return "", false
		}
		return s, true
	}
}

// cosVehicleOpsRouteMetrics 按稳定顺序输出线路对象里的标量字段（排除起终点键），
// 用于列表摘要与详情；最多 max 条（0=全部）。
func cosVehicleOpsRouteMetrics(rt map[string]any, max int) []string {
	keys := make([]string, 0, len(rt))
	for k := range rt {
		if cosVehicleOpsSkipKeys[k] || strings.HasPrefix(k, "route_") {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		s, ok := cosVehicleOpsScalar(rt[k])
		if !ok {
			continue
		}
		if len([]rune(s)) > 80 {
			s = string([]rune(s)[:80]) + "…"
		}
		out = append(out, k+"="+s)
	}
	if max > 0 && len(out) > max {
		out = out[:max]
	}
	return out
}

type cosVehicleOpsState struct {
	tenant   string
	fetching bool
	loading  bool
	err      string
	days     int
	data     *cosVehicleOpsReport
	q        string
	selected string
}

var cosVehicleOpsSt *cosVehicleOpsState

func cosVehicleOpsGetState() *cosVehicleOpsState {
	if cosVehicleOpsSt == nil {
		cosVehicleOpsSt = &cosVehicleOpsState{days: 30}
	}
	return cosVehicleOpsSt
}

func (a *App) cosVehicleOpsEnsure(s *cosPanel) {
	st := cosVehicleOpsGetState()
	cur, _ := s.client.tenantInfo()
	if st.fetching || st.loading {
		return
	}
	if st.data != nil && st.tenant == cur && st.err == "" {
		return
	}
	a.cosVehicleOpsFetch(s)
}

func (a *App) cosVehicleOpsFetch(s *cosPanel) {
	st := cosVehicleOpsGetState()
	if st.fetching {
		return
	}
	cur, _ := s.client.tenantInfo()
	if strings.TrimSpace(cur) == "" {
		st.err = "未登录或没有可用租户"
		return
	}
	st.fetching, st.loading, st.err = true, true, ""
	days := st.days
	go func() {
		data, err := cosFetchRetry2(func() (*cosVehicleOpsReport, error) { return s.client.cosVehicleOpsReportFor(cur, days) })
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
				st.selected, st.q, st.days = "", "", 30
			}
			st.tenant, st.data, st.err = cur, data, ""
		})
	}()
}

func (a *App) cosVehicleOpsSetDays(s *cosPanel, days int) {
	st := cosVehicleOpsGetState()
	if st.fetching || days == st.days {
		return
	}
	st.days = days
	st.selected = ""
	a.cosVehicleOpsFetch(s)
}

func (a *App) cosVehicleOpsContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosVehicleOpsGetState()
	cur, _ := s.client.tenantInfo()
	if !st.fetching && (st.tenant != cur || (st.data == nil && st.err == "")) {
		a.cosVehicleOpsFetch(s)
	}
	if st.tenant == cur && st.err != "" {
		ui.Column(c).Children(func() {
			cosErrLine(c, p, st.err)
			ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
				ui.Button(c, "重试").Key(s.key("vops-retry")).Shrink(0).OnClick(func() { a.cosVehicleOpsFetch(s) })
			})
		})
		return
	}
	if st.data == nil || st.tenant != cur {
		cosLoadingLine(c, p)
		return
	}
	d := st.data
	routes := d.Routes
	filtered := make([]map[string]any, 0, len(routes))
	q := strings.ToLower(strings.TrimSpace(st.q))
	for _, rt := range routes {
		if q != "" {
			blob := strings.ToLower(cosVehicleOpsRouteTitle(rt) + " " + strings.Join(cosVehicleOpsRouteMetrics(rt, 0), " "))
			if !strings.Contains(blob, q) {
				continue
			}
		}
		filtered = append(filtered, rt)
	}
	ui.Column(c.Key("cos-vehicle-ops")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 6).AlignItems(ui.Center).Gap(6).Children(func() {
			head := fmt.Sprintf("线路车效 · %d 条线路", len(routes))
			if d.DateFrom != "" || d.DateTo != "" {
				head += " · " + d.DateFrom + " ~ " + d.DateTo
			}
			ui.Text(c, head).FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
			ui.Button(c, "刷新").Key(s.key("vops-refresh")).Shrink(0).OnClick(func() { a.cosVehicleOpsFetch(s) })
			ui.PopoverMenuButton(c, fmt.Sprintf("近 %d 天", st.days), func(m *ui.Menu) {
				for _, dd := range []int{7, 30, 60, 90} {
					it := m.Item(fmt.Sprintf("近 %d 天", dd)).Checked(st.days == dd)
					if it.Chosen() {
						a.cosVehicleOpsSetDays(s, dd)
					}
				}
			})
		})
		ui.Text(c, "只读：平台 /api/admin/vehicle-ops-report 透传（服务端现签令牌，浏览器不持凭据）；不改车辆/任务/计费。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 12, 4, 6).Wrap()
		if d.Note != "" {
			ui.Text(c, d.Note).FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 12, 4, 4).Wrap()
		}
		ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(6).Margin(0, 12, 2, 6).Children(func() {
			ui.TextInput(c.Key(s.key("vops-q")), &st.q).Grow(1).MinWidth(0).Placeholder("筛选线路（起终点/指标关键词）")
			ui.Text(c, fmt.Sprintf("显示 %d / %d 条", len(filtered), len(routes))).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		})
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				if len(filtered) == 0 {
					cosEmptyLine(c, p, "没有匹配的线路车效数据。")
					return
				}
				for i, rt := range filtered {
					title := cosVehicleOpsRouteTitle(rt)
					key := fmt.Sprintf("vops-%d", i)
					metrics := cosVehicleOpsRouteMetrics(rt, 6)
					if st.selected == key {
						all := cosVehicleOpsRouteMetrics(rt, 0)
						ui.Column(c.Key(key)).FillWidth().Padding(9).Margin(0, 0, 6, 0).Radius(radiusSm).Border(1, p.Primary.Alpha(0.5)).Children(func() {
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
								ui.Text(c, title).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
								ui.Button(c, "收起").Key(s.key(key + "-close")).Shrink(0).OnClick(func() { st.selected = "" })
							})
							if len(all) == 0 {
								ui.Text(c, "（无更多指标）").FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0)
							}
							for _, line := range all {
								ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
							}
						})
					} else {
						ui.Column(c.Key(key)).FillWidth().Padding(9).Margin(0, 0, 6, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
								ui.Text(c, title).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
								ui.Button(c, "展开").Key(s.key(key + "-open")).Shrink(0).OnClick(func() { st.selected = key })
							})
							if len(metrics) > 0 {
								ui.Text(c, strings.Join(metrics, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
							}
						})
					}
				}
			})
		})
	})
}
