package app

// Work Ledger 灰度模式（2026-12-29 P0-④）：
//   GET /v1/tenants/{t}/app-plugins/{plugin_id}/work-ledger-mode（只读）
//   PUT 同路径（owner-only）body {mode:"off"|"shadow"|"enforce", reason:"≤200"}
// 原生页只给 owner 改；写后立即生效并写审计。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosWorkLedgerModeResp struct {
	OK         bool   `json:"ok"`
	Mode       string `json:"mode"`
	ConfigMode string `json:"config_mode"`
	EnvMode    string `json:"env_mode"`
	Reason     string `json:"reason"`
	UpdatedBy  string `json:"updated_by"`
	UpdatedAt  string `json:"updated_at"`
}

func cosWorkLedgerModeLabel(mode string) string {
	switch strings.TrimSpace(mode) {
	case "off":
		return "off（关闭）"
	case "shadow":
		return "shadow（影子运行，不阻断）"
	case "enforce":
		return "enforce（强制）"
	default:
		return strings.TrimSpace(mode)
	}
}

func cosWorkLedgerModeValidate(mode, reason string) (string, string, error) {
	m := strings.TrimSpace(mode)
	if m != "off" && m != "shadow" && m != "enforce" {
		return "", "", fmt.Errorf("模式只能是 off / shadow / enforce")
	}
	r := strings.TrimSpace(reason)
	if len([]rune(r)) > 200 {
		return "", "", fmt.Errorf("切换原因不能超过 200 字")
	}
	return m, r, nil
}

func (a *App) cosSourceWorkLedgerSet(s *cosPanel, pluginID string) {
	st := cossourceGetState()
	if st.busyPlugin != "" {
		return
	}
	mode := st.wlMode[pluginID]
	reason := ""
	if pr := st.wlReason[pluginID]; pr != nil {
		reason = *pr
	}
	m, r, err := cosWorkLedgerModeValidate(mode, reason)
	if err != nil {
		if st.wlErr == nil {
			st.wlErr = map[string]string{}
		}
		st.wlErr[pluginID] = err.Error()
		return
	}
	cur, _ := s.client.tenantInfo()
	st.busyPlugin, st.confirmMode[pluginID] = pluginID, false
	if st.wlErr == nil {
		st.wlErr = map[string]string{}
	}
	if st.wlNote == nil {
		st.wlNote = map[string]string{}
	}
	st.wlErr[pluginID], st.wlNote[pluginID] = "", ""
	go func() {
		resp, err := s.client.cosSetPluginWorkLedgerModeFor(cur, pluginID, m, r)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busyPlugin = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busyPlugin = ""
			if st.tenant != cur {
				return
			}
			if err != nil {
				st.wlErr[pluginID] = "切换 Work Ledger 模式失败：" + err.Error()
				return
			}
			if st.data != nil && st.data.Per[pluginID] != nil && resp != nil {
				v := *resp
				st.data.Per[pluginID].WorkLedger = &v
			}
			st.wlMode[pluginID] = m
			if pr := st.wlReason[pluginID]; pr != nil {
				*pr = ""
			}
			st.wlNote[pluginID] = "已切换 Work Ledger 模式为 " + cosWorkLedgerModeLabel(m) + "（写审计）"
		})
	}()
}

func (a *App) cosSourceWorkLedgerCard(c *ui.Context, s *cosPanel, p *theme.Palette, pl cosDataPlugin, ps *cosDataPluginState) {
	st := cossourceGetState()
	if st.wlErr == nil {
		st.wlErr = map[string]string{}
	}
	if st.wlNote == nil {
		st.wlNote = map[string]string{}
	}
	if st.wlMode == nil {
		st.wlMode = map[string]string{}
	}
	if st.wlReason == nil {
		st.wlReason = map[string]*string{}
	}
	if st.wlReason[pl.ID] == nil {
		v := ""
		st.wlReason[pl.ID] = &v
	}
	if st.confirmMode == nil {
		st.confirmMode = map[string]bool{}
	}
	if ps == nil {
		return
	}
	if ps.WorkLedger == nil && ps.WorkLedgerErr != "" {
		ui.Text(c, "Work Ledger 模式读取失败："+ps.WorkLedgerErr).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
		return
	}
	if ps.WorkLedger == nil {
		return
	}
	wl := ps.WorkLedger
	if _, ok := st.wlMode[pl.ID]; !ok {
		st.wlMode[pl.ID] = wl.Mode
	}
	ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
		label := "Work Ledger：" + cosWorkLedgerModeLabel(wl.Mode)
		if wl.ConfigMode != "" || wl.EnvMode != "" {
			extra := make([]string, 0, 2)
			if wl.ConfigMode != "" {
				extra = append(extra, "配置 "+wl.ConfigMode)
			}
			if wl.EnvMode != "" && wl.EnvMode != "off" {
				extra = append(extra, "环境变量 "+wl.EnvMode)
			}
			if len(extra) > 0 {
				label += "（" + strings.Join(extra, " · ") + "）"
			}
		}
		ui.Text(c, label).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
		if !cosIsOwner(s) {
			ui.Text(c, "owner-only 可切换").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		}
	})
	meta := make([]string, 0, 2)
	if strings.TrimSpace(wl.Reason) != "" {
		meta = append(meta, "原因："+strings.TrimSpace(wl.Reason))
	}
	if strings.TrimSpace(wl.UpdatedAt) != "" {
		ts := "更新 " + cosalertsTime(wl.UpdatedAt)
		if strings.TrimSpace(wl.UpdatedBy) != "" {
			ts += " · " + strings.TrimSpace(wl.UpdatedBy)
		}
		meta = append(meta, ts)
	}
	if len(meta) > 0 {
		ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	if !cosIsOwner(s) {
		return
	}
	ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
		if st.busyPlugin == pl.ID {
			ui.Text(c, "切换中…").FontSize(textXs).TextColor(p.MutedForeground).Grow(1)
		} else if st.confirmMode[pl.ID] {
			ui.Text(c, "确认切换 Work Ledger 模式为 "+cosWorkLedgerModeLabel(st.wlMode[pl.ID])+"？立即生效并写审计。").FontSize(textXs).
				TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
			ui.Button(c, "取消").Key(s.key("wl-mode-cancel-" + pl.ID)).Shrink(0).OnClick(func() {
				st.confirmMode[pl.ID] = false
			})
			ui.Button(c, "确认切换").Key(s.key("wl-mode-confirm-" + pl.ID)).Shrink(0).OnClick(func() {
				a.cosSourceWorkLedgerSet(s, pl.ID)
			})
		} else {
			ui.Text(c, "模式").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			ui.PopoverMenuButton(c, cosWorkLedgerModeLabel(st.wlMode[pl.ID]), func(m *ui.Menu) {
				for _, mode := range []string{"off", "shadow", "enforce"} {
					it := m.Item(cosWorkLedgerModeLabel(mode)).Checked(st.wlMode[pl.ID] == mode)
					if it.Chosen() {
						st.wlMode[pl.ID] = mode
						st.confirmMode[pl.ID] = false
						st.wlErr[pl.ID], st.wlNote[pl.ID] = "", ""
					}
				}
			})
			ui.TextInput(c.Key(s.key("wl-mode-reason-"+pl.ID)), st.wlReason[pl.ID]).Grow(1).MinWidth(0).Placeholder("切换原因（写审计，≤200，可空）")
			ui.Button(c, "切换模式").Key(s.key("wl-mode-set-" + pl.ID)).Shrink(0).OnClick(func() {
				if _, _, err := cosWorkLedgerModeValidate(st.wlMode[pl.ID], *st.wlReason[pl.ID]); err != nil {
					st.wlErr[pl.ID], st.wlNote[pl.ID] = err.Error(), ""
					return
				}
				st.confirmMode[pl.ID] = true
			})
		}
	})
	if e := st.wlErr[pl.ID]; e != "" {
		ui.Text(c, e).FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
	}
	if n := st.wlNote[pl.ID]; n != "" {
		ui.Text(c, n).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(2, 0, 0, 0).Wrap()
	}
}
