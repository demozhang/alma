package app

// 能力版本（Capability）只读/写原生页（2026-12-29 P0-④）：
//   GET  /app-plugins
//   GET  /app-plugins/{id}/capability-versions
//   POST /app-plugins/{id}/capabilities                      {capability_id, version, change_note}
//   POST /app-plugins/{id}/capability-versions/{vid}/acceptance  {base_url}
//   POST /app-plugins/{id}/capability-versions/{vid}/transition {status}
//   POST /app-plugins/{id}/capability-versions/{vid}/rollback
// 写均 owner/ops（require_card_writer）；状态只能逐级 draft→validated→approved→published，
// 非 draft 可 deprecated/quarantined；验收/回滚以服务端闸为准，错误原样展示。

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecCapabilities = "capabilities"

type cosCapabilityVersion struct {
	ID           string `json:"id"`
	PluginID     string `json:"plugin_id"`
	CapabilityID string `json:"capability_id"`
	Version      string `json:"version"`
	Status       string `json:"status"`
	ChangeNote   string `json:"change_note"`
	CreatedBy    string `json:"created_by"`
	CreatedAt    string `json:"created_at"`
}

type cosCapabilityVersionsResp struct {
	PluginID string                 `json:"plugin_id"`
	Count    int                    `json:"count"`
	Versions []cosCapabilityVersion `json:"versions"`
}

type cosCapabilityRegisterResp struct {
	OK     bool   `json:"ok"`
	ID     string `json:"id"`
	Status string `json:"status"`
}

type cosCapabilityAcceptanceView struct {
	ID          string         `json:"id"`
	Status      string         `json:"status"`
	Fingerprint string         `json:"fingerprint"`
	Checks      []any          `json:"checks"`
	Summary     map[string]any `json:"summary"`
	CreatedBy   string         `json:"created_by"`
	CreatedAt   string         `json:"created_at"`
}

type cosCapabilityAcceptanceResp struct {
	OK           bool                         `json:"ok"`
	GateRequired bool                         `json:"gate_required"`
	Acceptance   *cosCapabilityAcceptanceView `json:"acceptance"`
}

type cosCapabilityPluginState struct {
	Versions *cosCapabilityVersionsResp
	Err      string
}

type cosCapabilitiesData struct {
	Plugins []cosDataPlugin
	Per     map[string]*cosCapabilityPluginState
}

func (c *cosClient) cosCapabilitiesFor(tenant string) (*cosCapabilitiesData, error) {
	b, err := c.cosTenantGetBytesFor(tenant, "/app-plugins")
	if err != nil {
		return nil, err
	}
	pr, err := cosDecodeSource[struct {
		Plugins []cosDataPlugin `json:"plugins"`
	}](b)
	if err != nil {
		return nil, err
	}
	out := &cosCapabilitiesData{Plugins: pr.Plugins, Per: map[string]*cosCapabilityPluginState{}}
	for _, pl := range pr.Plugins {
		ps := &cosCapabilityPluginState{}
		path := "/app-plugins/" + pl.ID + "/capability-versions"
		if vb, verr := c.cosTenantGetBytesFor(tenant, path); verr != nil {
			ps.Err = verr.Error()
		} else if v, derr := cosDecodeSource[cosCapabilityVersionsResp](vb); derr != nil {
			ps.Err = derr.Error()
		} else {
			ps.Versions = &v
		}
		out.Per[pl.ID] = ps
	}
	return out, nil
}

func (c *cosClient) cosCapabilityRegisterFor(tenant, pluginID, capabilityID, version, changeNote string) (*cosCapabilityRegisterResp, error) {
	var out cosCapabilityRegisterResp
	err := c.cosPluginPostJSONFor(tenant, "/app-plugins/"+pluginID+"/capabilities", map[string]any{
		"capability_id": strings.TrimSpace(capabilityID),
		"version":       strings.TrimSpace(version),
		"change_note":   strings.TrimSpace(changeNote),
	}, &out, 0)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosCapabilityAcceptanceFor(tenant, pluginID, versionID string) (*cosCapabilityAcceptanceResp, error) {
	var out cosCapabilityAcceptanceResp
	err := c.cosPluginPostJSONFor(tenant, "/app-plugins/"+pluginID+"/capability-versions/"+versionID+"/acceptance", map[string]any{
		"base_url": cosDefaultBaseURL(),
	}, &out, 120*time.Second)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosCapabilityTransitionFor(tenant, pluginID, versionID, status string) error {
	return c.cosPluginPostJSONFor(tenant, "/app-plugins/"+pluginID+"/capability-versions/"+versionID+"/transition", map[string]any{
		"status": strings.TrimSpace(status),
	}, nil, 0)
}

func (c *cosClient) cosCapabilityRollbackFor(tenant, pluginID, versionID string) error {
	return c.cosPluginPostJSONFor(tenant, "/app-plugins/"+pluginID+"/capability-versions/"+versionID+"/rollback", map[string]any{}, nil, 0)
}

// ---- 纯函数（测试靶）----

func cosCapabilityStatusLabel(status string) string {
	return cosHumanCapabilityStatusLabel(status)
}

func cosCapabilityNextStatus(status string) string {
	switch strings.TrimSpace(status) {
	case "draft":
		return "validated"
	case "validated":
		return "approved"
	case "approved":
		return "published"
	default:
		return ""
	}
}

func cosCapabilityAcceptanceSummary(r *cosCapabilityAcceptanceResp) string {
	if r == nil || r.Acceptance == nil {
		return "验收完成（无结果明细）"
	}
	a := r.Acceptance
	out := "验收状态：" + cosCapabilityStatusLabel(a.Status)
	if strings.EqualFold(a.Status, "pass") {
		out = "验收通过"
	} else if strings.EqualFold(a.Status, "fail") {
		out = "验收失败"
	}
	if r.GateRequired {
		out += " · 验收闸开启"
	}
	if ts := strings.TrimSpace(a.CreatedAt); ts != "" {
		out += " · " + cosalertsTime(ts)
	}
	return out
}

// ---- 状态 ----

type coscapabilitiesState struct {
	tenant     string
	fetching   bool
	loading    bool
	err        string
	data       *cosCapabilitiesData
	selected   string
	regCapID   string
	regVersion string
	regNote    string
	busy       string
	confirm    string
	note       map[string]string
	actionErr  map[string]string
	lastAccept map[string]*cosCapabilityAcceptanceResp
}

var coscapabilitiesSt *coscapabilitiesState

func coscapabilitiesGetState() *coscapabilitiesState {
	if coscapabilitiesSt == nil {
		coscapabilitiesSt = &coscapabilitiesState{note: map[string]string{}, actionErr: map[string]string{}, lastAccept: map[string]*cosCapabilityAcceptanceResp{}}
	}
	return coscapabilitiesSt
}

func (a *App) coscapabilitiesEnsure(s *cosPanel) {
	st := coscapabilitiesGetState()
	cur, _ := cosConsoleDrillTenant(s)
	if st.fetching || st.loading {
		return
	}
	if st.data != nil && st.err == "" && st.tenant == cur {
		return
	}
	a.coscapabilitiesFetch(s)
}

func (a *App) coscapabilitiesFetch(s *cosPanel) {
	st := coscapabilitiesGetState()
	if st.fetching {
		return
	}
	cur, _ := cosConsoleDrillTenant(s)
	if strings.TrimSpace(cur) == "" {
		st.err = "未登录或没有可用租户"
		return
	}
	st.fetching, st.loading, st.err = true, true, ""
	go func() {
		data, err := cosFetchRetry2(func() (*cosCapabilitiesData, error) { return s.client.cosCapabilitiesFor(cur) })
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
			changed := st.tenant != cur
			st.tenant, st.data, st.err = cur, data, ""
			if changed {
				st.selected, st.busy, st.confirm, st.regCapID, st.regVersion, st.regNote = "", "", "", "", "", ""
				st.note, st.actionErr, st.lastAccept = map[string]string{}, map[string]string{}, map[string]*cosCapabilityAcceptanceResp{}
			}
			if st.selected == "" || data.Per[st.selected] == nil {
				st.selected = ""
				best := ""
				bestN := 0
				for _, pl := range data.Plugins {
					if st.selected == "" {
						st.selected = pl.ID
					}
					if ps := data.Per[pl.ID]; ps != nil && ps.Versions != nil && ps.Versions.Count > bestN {
						bestN = ps.Versions.Count
						best = pl.ID
					}
				}
				if best != "" {
					st.selected = best
				}
			}
		})
	}()
}

func (a *App) cosCapabilityAction(s *cosPanel, pluginID, action, versionID, value string) {
	st := coscapabilitiesGetState()
	if st.busy != "" {
		return
	}
	cur, _ := cosConsoleDrillTenant(s)
	key := action + ":" + versionID
	if versionID == "" {
		key = action + ":" + pluginID
	}
	if st.note == nil {
		st.note = map[string]string{}
	}
	if st.actionErr == nil {
		st.actionErr = map[string]string{}
	}
	st.busy, st.confirm, st.note[key], st.actionErr[key] = key, "", "", ""
	go func() {
		var err error
		switch action {
		case "register":
			_, err = s.client.cosCapabilityRegisterFor(cur, pluginID, st.regCapID, st.regVersion, st.regNote)
		case "accept":
			var resp *cosCapabilityAcceptanceResp
			resp, err = s.client.cosCapabilityAcceptanceFor(cur, pluginID, versionID)
			if err == nil {
				a.cosMutateState(s, func() {
					st.lastAccept[versionID] = resp
				})
			}
		case "transition":
			err = s.client.cosCapabilityTransitionFor(cur, pluginID, versionID, value)
		case "rollback":
			err = s.client.cosCapabilityRollbackFor(cur, pluginID, versionID)
		}
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = ""
			if st.tenant != cur {
				return
			}
			if err != nil {
				st.actionErr[key] = cosCapabilityRawError(action, err)
				return
			}
			switch action {
			case "register":
				st.regCapID, st.regVersion, st.regNote = "", "", ""
				st.note[key] = "已登记能力版本草稿"
			case "accept":
				st.note[key] = cosCapabilityAcceptanceSummary(st.lastAccept[versionID])
			case "transition":
				st.note[key] = "已推进版本状态 → " + cosCapabilityStatusLabel(value)
			case "rollback":
				st.note[key] = "已回滚：能力快照已恢复到插件当前配置"
			}
		})
		if action != "accept" && err == nil {
			// 版本列表/状态刷新：排队回主线程重拉
			a.update(func() { a.coscapabilitiesFetch(s) })
		}
	}()
}

func cosCapabilityErrorPrefix(action string) string {
	prefix := map[string]string{
		"register": "登记失败：", "accept": "验收失败：", "transition": "推进失败：", "rollback": "回滚失败：",
	}[action]
	if prefix == "" {
		prefix = "操作失败："
	}
	return prefix
}

func cosCapabilityErrorText(action string, err error) string {
	if err == nil {
		return ""
	}
	return cosCapabilityErrorPrefix(action) + cosHumanError(err)
}

// cosCapabilityRawError 保留原始错误供技术详情折叠区展示；cosHTTPError 保留 HTTP 状态
// 标记，展示时经 cosHumanErrorBlock 走状态/中文映射（422 Pydantic 数组错误不再露英文）。
func cosCapabilityRawError(action string, err error) string {
	if err == nil {
		return ""
	}
	var he *cosHTTPError
	if errors.As(err, &he) {
		return cosCapabilityErrorPrefix(action) + fmt.Sprintf("HTTP %d：%s", he.Status, he.Msg)
	}
	return cosCapabilityErrorPrefix(action) + err.Error()
}

// ---- 视图 ----

func (a *App) coscapabilitiesContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := coscapabilitiesGetState()
	cur, _ := cosConsoleDrillTenant(s)
	if cosConsoleDrillNoTenant(s) {
		// 未选目标租户：不发请求、不报错，中性提示 + 顶部选择器。
		if st.tenant != "" || st.err != "" {
			st.tenant, st.err = "", ""
		}
		cosConsoleDrillEmptyView(c, p)
		return
	}
	if !st.fetching && (st.tenant != cur || (st.data == nil && st.err == "")) {
		a.coscapabilitiesFetch(s)
	}
	if st.tenant == cur && st.err != "" {
		ui.Column(c).Children(func() {
			cosErrLine(c, p, st.err)
			ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
				ui.Button(c, "重试").Key(s.key("caps-retry")).Shrink(0).OnClick(func() { a.coscapabilitiesFetch(s) })
			})
		})
		return
	}
	if st.data == nil || st.tenant != cur {
		cosLoadingLine(c, p)
		return
	}
	d := st.data
	canWrite := cosRoleCanManageConsole(s) && !cosConsoleMode(s)
	ui.Column(c.Key("cos-capabilities")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 12).AlignItems(ui.Center).Children(func() {
			head := fmt.Sprintf("能力版本 · 插件 %d 个", len(d.Plugins))
			ui.Text(c, head).FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
			a.cosAdminGuideLinkButton(c, s, p, "caps-guide")
		})
		ui.Text(c, "状态逐级推进：草稿 → 已验证 → 已批准 → 已发布；验收与回滚以服务端校验为准；写操作需所有者或运营，只读成员仅查看。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 6).Wrap()
		// 插件选择 chips
		ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Margin(0, 12, 2, 12).Children(func() {
			for _, pl := range d.Plugins {
				label := pl.Name
				if label == "" {
					label = pl.ID
				}
				if ps := d.Per[pl.ID]; ps != nil && ps.Versions != nil && ps.Versions.Count > 0 {
					label += fmt.Sprintf(" (%d)", ps.Versions.Count)
				}
				active := st.selected == pl.ID
				b := ui.ButtonBase(c.Key(s.key("caps-plugin-"+pl.ID))).Shrink(0).Radius(999).
					Padding(3.25, 9.75).AlignItems(ui.Center).Label(label)
				if active {
					b.Background(p.Primary.Alpha(0.12))
				}
				b.Children(func() {
					ink := p.MutedForeground
					if active {
						ink = p.Primary
					}
					ui.Text(c, label).FontSize(textXs).TextColor(ink).MaxLines(1)
				})
				if b.Clicked() {
					st.selected = pl.ID
				}
			}
		})
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				if len(d.Plugins) == 0 {
					cosEmptyLine(c, p, "当前租户没有应用插件。")
					return
				}
				ps := d.Per[st.selected]
				selLabel := st.selected
				for _, pl := range d.Plugins {
					if pl.ID == st.selected && strings.TrimSpace(pl.Name) != "" {
						selLabel = strings.TrimSpace(pl.Name)
						break
					}
				}
				ui.Text(c, "当前插件："+selLabel).FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 0)
				if ps == nil || ps.Versions == nil {
					errText := "能力版本读取失败"
					if ps != nil && ps.Err != "" {
						errText = "能力版本读取失败：" + ps.Err
					}
					cosErrLine(c, p, errText)
				} else if len(ps.Versions.Versions) == 0 {
					ui.Text(c, "该插件暂无能力版本。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
				}
				if ps != nil && ps.Versions != nil {
					for _, v := range ps.Versions.Versions {
						a.cosCapabilityVersionCard(c, s, p, st.selected, v, canWrite)
					}
				}
				if !canWrite {
					return
				}
				// 登记版本
				ui.Column(c.Key("cos-cap-register")).FillWidth().Padding(9).Margin(8, 0, 0, 0).
					Radius(radiusSm).Border(1, p.Border).Children(func() {
					ui.Text(c, "登记能力版本（从插件当前能力配置生成快照，初始为草稿）").
						FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
						ui.TextInput(c.Key(s.key("cap-reg-id")), &st.regCapID).Grow(1).MinWidth(0).Placeholder("能力标识（须已在插件能力配置中）")
						ui.TextInput(c.Key(s.key("cap-reg-ver")), &st.regVersion).Width(76).Placeholder("版本号")
					})
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
						ui.TextInput(c.Key(s.key("cap-reg-note")), &st.regNote).Grow(1).MinWidth(0).Placeholder("变更说明（≤500，可空）")
						ui.Button(c, "登记版本").Key(s.key("cap-reg-submit")).Shrink(0).OnClick(func() {
							if strings.TrimSpace(st.regCapID) == "" || strings.TrimSpace(st.regVersion) == "" {
								st.actionErr["register:"+st.selected] = "登记失败：能力标识与版本号必填"
								return
							}
							a.cosCapabilityAction(s, st.selected, "register", "", "")
						})
					})
					if e := st.actionErr["register:"+st.selected]; e != "" {
						cosHumanErrorBlock(c, p, "cap-err-register-"+st.selected, e)
					}
					if n := st.note["register:"+st.selected]; n != "" {
						ui.Text(c, n).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(3, 0, 0, 0).Wrap()
					}
				})
			})
		})
	})
}

func (a *App) cosCapabilityVersionCard(c *ui.Context, s *cosPanel, p *theme.Palette, pluginID string, v cosCapabilityVersion, canWrite bool) {
	st := coscapabilitiesGetState()
	label := cosCapabilityStatusLabel(v.Status)
	next := cosCapabilityNextStatus(v.Status)
	ui.Column(c.Key("cos-cap-"+v.ID)).FillWidth().Padding(9).Margin(0, 0, 6, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, strings.TrimSpace(v.CapabilityID)+" @ "+v.Version).FontSize(textXs).FontWeight(600).
				TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			g2Badge(c, label, p.MutedForeground, ui.Color{}, p.Border)
		})
		meta := make([]string, 0, 3)
		if v.ID != "" {
			meta = append(meta, v.ID)
		}
		if ts := strings.TrimSpace(v.CreatedAt); ts != "" {
			meta = append(meta, cosalertsTime(ts))
		}
		if by := strings.TrimSpace(v.CreatedBy); by != "" {
			meta = append(meta, cosHumanActorLabel(by))
		}
		if len(meta) > 0 {
			ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		if note := strings.TrimSpace(v.ChangeNote); note != "" {
			ui.Text(c, "变更："+note).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		cosHumanTechFoldWithLabel(c, p, "cap-raw-"+v.ID, "查看技术详情", cosHumanJSON(v))
		if acc := st.lastAccept[v.ID]; acc != nil {
			ui.Text(c, cosCapabilityAcceptanceSummary(acc)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		keyA := "accept:" + v.ID
		keyT := "transition:" + v.ID
		keyR := "rollback:" + v.ID
		if e := st.actionErr[keyA]; e != "" {
			cosHumanErrorBlock(c, p, "cap-err-acc-"+v.ID, e)
		}
		if e := st.actionErr[keyT]; e != "" {
			cosHumanErrorBlock(c, p, "cap-err-trans-"+v.ID, e)
		}
		if e := st.actionErr[keyR]; e != "" {
			cosHumanErrorBlock(c, p, "cap-err-rb-"+v.ID, e)
		}
		if n := st.note[keyA]; n != "" {
			ui.Text(c, n).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(2, 0, 0, 0).Wrap()
		}
		if !canWrite {
			return
		}
		// 确认态：transition/rollback 都二次确认
		if strings.HasPrefix(st.confirm, keyT+":") {
			target := strings.TrimPrefix(st.confirm, keyT+":")
			ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "确认把 "+v.CapabilityID+"@"+v.Version+" 推进到 "+cosCapabilityStatusLabel(target)+"？"+cosConsoleDrillConfirmTag(s)).FontSize(textXs).
					TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
				ui.Button(c, "取消").Key(s.key("cap-t-cancel-" + v.ID)).Shrink(0).OnClick(func() { st.confirm = "" })
				ui.Button(c, "确认推进").Key(s.key("cap-t-confirm-" + v.ID)).Shrink(0).OnClick(func() {
					a.cosCapabilityAction(s, pluginID, "transition", v.ID, target)
				})
			})
		} else if st.confirm == keyR {
			ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "确认回滚：把 "+v.CapabilityID+"@"+v.Version+" 的能力快照恢复到插件当前配置？"+cosConsoleDrillConfirmTag(s)).FontSize(textXs).
					TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
				ui.Button(c, "取消").Key(s.key("cap-r-cancel-" + v.ID)).Shrink(0).OnClick(func() { st.confirm = "" })
				ui.Button(c, "确认回滚").Key(s.key("cap-r-confirm-" + v.ID)).Shrink(0).OnClick(func() {
					a.cosCapabilityAction(s, pluginID, "rollback", v.ID, "")
				})
			})
		} else {
			ui.Row(c).FillWidth().Margin(5, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
				if st.busy == keyA || st.busy == keyT || st.busy == keyR {
					ui.Text(c, "处理中…").FontSize(textXs).TextColor(p.MutedForeground).Grow(1)
				} else {
					ui.Box(c).Grow(1)
					if v.Status != "draft" {
						ui.Button(c, "验收").Key(s.key("cap-accept-" + v.ID)).Shrink(0).OnClick(func() {
							a.cosCapabilityAction(s, pluginID, "accept", v.ID, "")
						})
					}
					if next != "" {
						ui.Button(c, "推进 → "+cosCapabilityStatusLabel(next)).Key(s.key("cap-next-" + v.ID)).Shrink(0).OnClick(func() {
							st.confirm = keyT + ":" + next
						})
					}
					if v.Status != "draft" && v.Status != "deprecated" && v.Status != "quarantined" {
						ui.PopoverMenuButton(c, "更多", func(m *ui.Menu) {
							it := m.Item("淘汰").Checked(false)
							if it.Chosen() {
								st.confirm = keyT + ":deprecated"
							}
							it2 := m.Item("隔离").Checked(false)
							if it2.Chosen() {
								st.confirm = keyT + ":quarantined"
							}
						})
					}
					if v.Status != "draft" {
						ui.Button(c, "回滚到此版本").Key(s.key("cap-rollback-" + v.ID)).Shrink(0).OnClick(func() {
							st.confirm = keyR
						})
					}
				}
			})
		}
	})
}
