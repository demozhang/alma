package app

// 车辆管理写操作（2026-12-29 P2，批4 平台写代理；无人车租户专属）：
//   PUT  /platform/vehicles/{vehicle_id}/plate        {plate_no}
//   PUT  /platform/vehicles/{vehicle_id}/usage        {usage_type: normal|backup}
//   PUT  /platform/vehicles/{vehicle_id}/activation   {activated_at: RFC3339|null}
//   POST /platform/vehicles/{vehicle_code}/v3-dispatch {enabled}
//   POST /platform/vehicles/{vehicle_id}/archive|unarchive（无 body）
//   GET  /platform/customers（绑定客户下拉）
//   POST /platform/vehicle-customer-bindings {vehicle_id, customer_id, priority, enabled}
// 全部 require_card_writer（owner/ops）；服务端现签平台令牌并写审计；每次操作二次确认。

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosPlatformCustomer struct {
	ID           any    `json:"id"`
	Name         string `json:"name"`
	CustomerName string `json:"customer_name"`
	Code         string `json:"code"`
	CustomerCode string `json:"customer_code"`
}

func (c cosPlatformCustomer) idText() string { return cosVehicleIDText(c.ID) }
func (c cosPlatformCustomer) label() string {
	for _, s := range []string{c.Name, c.CustomerName, c.Code, c.CustomerCode} {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return c.idText()
}

type cosVehicleWriteState struct {
	open         string // vehicle code
	plate        string
	usage        string
	bindCustomer string
	bindPriority string
	bindEnabled  bool
	busy         string
	confirm      string
	note         string
	err          string
	customers    []cosPlatformCustomer
	custErr      string
	custLoading  bool
	custLoaded   bool
	auto         map[string]bool
	autoLoaded   bool
	autoLoading  bool
	autoErr      string
}

var cosVehicleWriteSt *cosVehicleWriteState

func cosVehicleWriteGetState() *cosVehicleWriteState {
	if cosVehicleWriteSt == nil {
		cosVehicleWriteSt = &cosVehicleWriteState{bindPriority: "50", bindEnabled: true, auto: map[string]bool{}}
	}
	if cosVehicleWriteSt.auto == nil {
		cosVehicleWriteSt.auto = map[string]bool{}
	}
	return cosVehicleWriteSt
}

func cosVehicleIDText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case json.Number:
		return x.String()
	default:
		s := strings.TrimSpace(fmt.Sprint(x))
		if s == "<nil>" {
			return ""
		}
		return s
	}
}

func (c *cosClient) cosVehicleAutoDispatchFor(tenant string) (map[string]bool, error) {
	b, err := c.cosTenantGetBytesFor(tenant, "/platform/auto-dispatch")
	if err != nil {
		return nil, err
	}
	r, err := cosDecodeSource[struct {
		Vehicles []struct {
			Code    string `json:"code"`
			Enabled bool   `json:"auto_dispatch_enabled"`
		} `json:"vehicles"`
	}](b)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, v := range r.Vehicles {
		if strings.TrimSpace(v.Code) != "" {
			out[strings.TrimSpace(v.Code)] = v.Enabled
		}
	}
	return out, nil
}

func (c *cosClient) cosVehicleCustomersFor(tenant string) ([]cosPlatformCustomer, error) {
	b, err := c.cosTenantGetBytesFor(tenant, "/platform/customers")
	if err != nil {
		return nil, err
	}
	r, err := cosDecodeSource[struct {
		Items []cosPlatformCustomer `json:"items"`
		Count int                   `json:"count"`
	}](b)
	if err != nil {
		return nil, err
	}
	return r.Items, nil
}

func (c *cosClient) cosVehicleWriteCallFor(tenant, method, path string, body map[string]any) error {
	var raw []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		raw = b
	}
	return c.cosJSONDoFor(tenant, method, path, raw, nil, 60*time.Second)
}

func (a *App) cosVehicleAutoDispatchLoad(s *cosPanel) {
	st := cosVehicleWriteGetState()
	if st.autoLoaded || st.autoLoading {
		return
	}
	cur, _ := s.client.tenantInfo()
	st.autoLoading, st.autoErr = true, ""
	go func() {
		m, err := s.client.cosVehicleAutoDispatchFor(cur)
		a.cosMutateState(s, func() {
			st.autoLoading = false
			if err != nil {
				st.autoErr = err.Error()
				return
			}
			st.auto, st.autoLoaded, st.autoErr = m, true, ""
		})
	}()
}

func (a *App) cosVehicleWriteCustomers(s *cosPanel) {
	st := cosVehicleWriteGetState()
	if st.custLoaded || st.custLoading {
		return
	}
	cur, _ := s.client.tenantInfo()
	st.custLoading, st.custErr = true, ""
	go func() {
		list, err := s.client.cosVehicleCustomersFor(cur)
		a.cosMutateState(s, func() {
			st.custLoading = false
			if err != nil {
				st.custErr = err.Error()
				return
			}
			st.customers, st.custLoaded, st.custErr = list, true, ""
		})
	}()
}

func (a *App) cosVehicleWriteOpen(s *cosPanel, v cosVehicle) {
	st := cosVehicleWriteGetState()
	if st.busy != "" {
		return
	}
	if st.open == v.Code {
		st.open = ""
		return
	}
	st.open = v.Code
	st.plate = v.PlateNo
	st.usage = v.UsageType
	if st.usage != "normal" && st.usage != "backup" {
		st.usage = "normal"
	}
	st.bindCustomer, st.bindPriority, st.bindEnabled = "", "50", true
	st.confirm, st.note, st.err = "", "", ""
	a.cosVehicleWriteCustomers(s)
	a.cosVehicleAutoDispatchLoad(s)
}

func (a *App) cosVehicleWriteRun(s *cosPanel, v cosVehicle, action string) {
	st := cosVehicleWriteGetState()
	if st.busy != "" {
		return
	}
	cur, _ := s.client.tenantInfo()
	id := cosVehicleIDText(v.ID)
	code := strings.TrimSpace(v.Code)
	method, path, body := "", "", map[string]any(nil)
	label := ""
	switch action {
	case "plate":
		pn := strings.TrimSpace(st.plate)
		if pn == "" {
			st.err, st.note = "改车牌失败：plate_no 必填", ""
			return
		}
		if len([]rune(pn)) > 40 {
			st.err, st.note = "改车牌失败：车牌不超过 40 字", ""
			return
		}
		if id == "" {
			st.err, st.note = "改车牌失败：缺少平台车辆 id", ""
			return
		}
		method, path, body, label = "PUT", "/platform/vehicles/"+url.PathEscape(id)+"/plate", map[string]any{"plate_no": pn}, "改车牌"
	case "usage":
		u := strings.TrimSpace(st.usage)
		if u != "normal" && u != "backup" {
			st.err, st.note = "改用途失败：usage_type 只能是 normal/backup", ""
			return
		}
		if id == "" {
			st.err, st.note = "改用途失败：缺少平台车辆 id", ""
			return
		}
		method, path, body, label = "PUT", "/platform/vehicles/"+url.PathEscape(id)+"/usage", map[string]any{"usage_type": u}, "改用途"
	case "activation":
		if id == "" {
			st.err, st.note = "激活切换失败：缺少平台车辆 id", ""
			return
		}
		var act any
		if v.IsActivated {
			act = nil
			label = "取消激活"
		} else {
			act = time.Now().UTC().Format(time.RFC3339)
			label = "激活车辆"
		}
		method, path, body = "PUT", "/platform/vehicles/"+url.PathEscape(id)+"/activation", map[string]any{"activated_at": act}
	case "v3":
		if code == "" {
			st.err, st.note = "V3 直发切换失败：缺少 vehicle_code", ""
			return
		}
		enabled := !v.V3DispatchEnabled
		if enabled {
			label = "开启 V3 直发"
		} else {
			label = "关闭 V3 直发"
		}
		method, path, body = "POST", "/platform/vehicles/"+url.PathEscape(code)+"/v3-dispatch", map[string]any{"enabled": enabled}
	case "archive":
		if id == "" {
			st.err, st.note = "归档失败：缺少平台车辆 id", ""
			return
		}
		if v.IsArchived {
			method, path, label = "POST", "/platform/vehicles/"+url.PathEscape(id)+"/unarchive", "取消归档"
		} else {
			method, path, label = "POST", "/platform/vehicles/"+url.PathEscape(id)+"/archive", "归档车辆"
		}
	case "auto":
		if code == "" {
			st.err, st.note = "自动调度切换失败：缺少 vehicle_code", ""
			return
		}
		if !st.autoLoaded {
			st.err, st.note = "自动调度状态尚未加载完成，请稍候再试", ""
			return
		}
		curEnabled, known := st.auto[code]
		nextEnabled := true
		if known {
			nextEnabled = !curEnabled
		}
		if nextEnabled {
			label = "开启自动调度"
		} else {
			label = "关闭自动调度"
		}
		method, path, body = "POST", "/platform/auto-dispatch/set", map[string]any{"codes": []string{code}, "enabled": nextEnabled}
	case "bind":
		cid := strings.TrimSpace(st.bindCustomer)
		if cid == "" {
			st.err, st.note = "绑定失败：请选择客户", ""
			return
		}
		if id == "" {
			st.err, st.note = "绑定失败：缺少平台车辆 id", ""
			return
		}
		prio, perr := strconv.Atoi(strings.TrimSpace(st.bindPriority))
		if perr != nil {
			st.err, st.note = "绑定失败：priority 需为整数", ""
			return
		}
		method, path, body, label = "POST", "/platform/vehicle-customer-bindings", map[string]any{
			"vehicle_id": id, "customer_id": cid, "priority": prio, "enabled": st.bindEnabled,
		}, "绑定客户"
	default:
		return
	}
	st.busy, st.confirm, st.err, st.note = action, "", "", ""
	go func() {
		err := s.client.cosVehicleWriteCallFor(cur, method, path, body)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = ""
			if err != nil {
				st.err = label + "失败：" + err.Error()
				return
			}
			st.note = "已执行：" + label + "（服务端写审计）"
			st.open = ""
		})
		a.update(func() { a.cosvehiclesFetch(s) })
	}()
}

func (a *App) cosVehicleWriteCard(c *ui.Context, s *cosPanel, p *theme.Palette, v cosVehicle) {
	if !cosRoleCanManageConsole(s) {
		return
	}
	st := cosVehicleWriteGetState()
	if st.open != v.Code {
		ui.Row(c).FillWidth().Margin(5, 0, 0, 0).Children(func() {
			ui.Box(c).Grow(1)
			if st.busy == "" {
				ui.Button(c, "写操作").Key(s.key("veh-write-open-" + v.Code)).Shrink(0).OnClick(func() { a.cosVehicleWriteOpen(s, v) })
			} else {
				ui.Text(c, "处理中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			}
		})
		return
	}
	ui.Column(c.Key("cos-veh-write-"+v.Code)).FillWidth().Padding(8).Margin(5, 0, 0, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, "车辆写操作（服务端现签令牌 + 写审计；每次二次确认）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).Wrap()
			ui.Button(c, "收起").Key(s.key("veh-write-close-" + v.Code)).Shrink(0).OnClick(func() { st.open, st.confirm, st.err, st.note = "", "", "", "" })
		})
		if st.err != "" {
			ui.Text(c, st.err).FontSize(textXs).TextColor(p.Destructive).Margin(3, 0, 0, 0).Wrap()
		}
		if st.note != "" && st.err == "" {
			ui.Text(c, st.note).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(3, 0, 0, 0).Wrap()
		}
		// 改车牌
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("veh-w-plate-"+v.Code)), &st.plate).Grow(1).MinWidth(0).Placeholder("plate_no（改车牌）")
			a.cosVehConfirmBtn(c, s, p, st, v, "plate", "改车牌", "plate")
		})
		// 用途
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.PopoverMenuButton(c, map[string]string{"normal": "正常在租（normal）", "backup": "备用（backup）"}[st.usage], func(m *ui.Menu) {
				for _, u := range []string{"normal", "backup"} {
					label := map[string]string{"normal": "正常在租（normal）", "backup": "备用（backup）"}[u]
					if m.Item(label).Checked(st.usage == u).Chosen() {
						st.usage = u
						st.confirm = ""
					}
				}
			})
			a.cosVehConfirmBtn(c, s, p, st, v, "usage", "改用途", "set-usage")
		})
		// 激活 / V3 / 归档
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			actTxt := "激活车辆"
			if v.IsActivated {
				actTxt = "取消激活"
			}
			a.cosVehConfirmBtn(c, s, p, st, v, "activation", actTxt, "toggle-activation")
			v3Txt := "开启 V3 直发"
			if v.V3DispatchEnabled {
				v3Txt = "关闭 V3 直发"
			}
			a.cosVehConfirmBtn(c, s, p, st, v, "v3", v3Txt, "toggle-v3")
			archTxt := "归档车辆"
			if v.IsArchived {
				archTxt = "取消归档"
			}
			a.cosVehConfirmBtn(c, s, p, st, v, "archive", archTxt, "toggle-archive")
		})
		// 自动调度开关
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			autoTxt := "开启自动调度"
			if st.autoLoaded {
				if en, known := st.auto[v.Code]; known && en {
					autoTxt = "关闭自动调度"
				}
			}
			statusTxt := "自动调度：未知（可开启）"
			if st.autoLoading {
				statusTxt = "自动调度：读取中…"
			} else if st.autoLoaded {
				if en, known := st.auto[v.Code]; known {
					statusTxt = fmt.Sprintf("自动调度：%v", en)
				} else {
					statusTxt = "自动调度：未登记（可开启）"
				}
			}
			ui.Text(c, statusTxt).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			a.cosVehConfirmBtn(c, s, p, st, v, "auto", autoTxt, "toggle-auto")
		})
		// 绑定客户
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
			curLabel := "选择客户"
			for _, cu := range st.customers {
				if cu.idText() == st.bindCustomer {
					curLabel = cu.label() + "（" + cu.idText() + "）"
					break
				}
			}
			ui.PopoverMenuButton(c, curLabel, func(m *ui.Menu) {
				if len(st.customers) == 0 {
					m.Item("（客户未加载）").Checked(false)
					return
				}
				for _, cu := range st.customers {
					it := m.Item(cu.label() + " · id=" + cu.idText()).Checked(st.bindCustomer == cu.idText())
					if it.Chosen() {
						st.bindCustomer = cu.idText()
						st.confirm = ""
					}
				}
			})
			ui.TextInput(c.Key(s.key("veh-w-prio-"+v.Code)), &st.bindPriority).Width(74).Placeholder("priority")
			ui.PopoverMenuButton(c, func() string {
				if st.bindEnabled {
					return "启用绑定"
				}
				return "停用绑定"
			}(), func(m *ui.Menu) {
				if m.Item("启用绑定").Checked(st.bindEnabled).Chosen() {
					st.bindEnabled = true
					st.confirm = ""
				}
				if m.Item("停用绑定").Checked(!st.bindEnabled).Chosen() {
					st.bindEnabled = false
					st.confirm = ""
				}
			})
			a.cosVehConfirmBtn(c, s, p, st, v, "bind", "绑定客户", "bind-customer")
		})
		if st.custLoading {
			ui.Text(c, "客户列表加载中…").FontSize(textXs).TextColor(p.MutedForeground)
		}
		if st.custErr != "" {
			ui.Text(c, "客户列表读取失败（仍可手动填? 请重试）："+st.custErr).FontSize(textXs).TextColor(p.Destructive).Wrap()
		}
		if st.autoErr != "" {
			ui.Text(c, "自动调度状态读取失败："+st.autoErr).FontSize(textXs).TextColor(p.Destructive).Wrap()
		}
	})
}

func (a *App) cosVehConfirmBtn(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosVehicleWriteState, v cosVehicle, action, label, key string) {
	if st.busy == action {
		ui.Text(c, "处理中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		return
	}
	if st.confirm == action {
		ui.Text(c, "确认"+label+"？").FontSize(textXs).TextColor(cvIndAmber(p)).Shrink(0)
		ui.Button(c, "取消").Key(s.key("veh-w-cancel-" + key + "-" + v.Code)).Shrink(0).OnClick(func() { st.confirm = "" })
		ui.Button(c, "确认").Key(s.key("veh-w-ok-" + key + "-" + v.Code)).Shrink(0).OnClick(func() { a.cosVehicleWriteRun(s, v, action) })
		return
	}
	ui.Button(c, label).Key(s.key("veh-w-run-" + key + "-" + v.Code)).Shrink(0).OnClick(func() {
		st.confirm, st.err, st.note = action, "", ""
	})
}
