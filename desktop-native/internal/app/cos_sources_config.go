package app

// 数据源插件基础配置 / 凭据更新（2026-12-29 P0-④ 收尾，PR #115 后切 PATCH）：
//   PATCH /v1/tenants/{t}/app-plugins/{plugin_id}（owner/ops）
//   只传要改的字段：name/icon/description/data_url/actions_url 任一 + 可选 credential；
//   绝不发送 config/plugin_type/access_mode（后端 extra=forbid 且不碰 config）。
//   因此含脱敏 *** 的插件（如 aichat engine_token）也可安全改基础字段/凭据。
//   返回 {ok,id,action:"updated",changed:[...],credential_updated:bool}；留空凭据=不改。

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosPluginEditState struct {
	Name        string
	Icon        string
	Description string
	DataURL     string
	ActionsURL  string
	AuthType    string
	Secret      string
}

type cosPluginPatchResp struct {
	OK                bool     `json:"ok"`
	ID                string   `json:"id"`
	Action            string   `json:"action"`
	Changed           []string `json:"changed"`
	CredentialUpdated bool     `json:"credential_updated"`
}

type cosSourcesPluginEdit struct {
	pluginID string
	form     cosPluginEditState
	confirm  bool
	err      string
	note     string
}

var cosSourcesPluginEditSt *cosSourcesPluginEdit

func cosSourcesPluginEditGet() *cosSourcesPluginEdit {
	if cosSourcesPluginEditSt == nil {
		cosSourcesPluginEditSt = &cosSourcesPluginEdit{}
	}
	return cosSourcesPluginEditSt
}

func (c *cosClient) cosPatchPluginFor(tenant, pluginID string, payload map[string]any) (*cosPluginPatchResp, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	var out cosPluginPatchResp
	if err := c.cosJSONDoFor(tenant, "PATCH", "/app-plugins/"+url.PathEscape(pluginID), raw, &out, 60*time.Second); err != nil {
		return nil, err
	}
	return &out, nil
}

func cosPluginEditValidate(f cosPluginEditState, pl cosDataPlugin) (cosPluginEditState, error) {
	f.Name = strings.TrimSpace(f.Name)
	f.Icon = strings.TrimSpace(f.Icon)
	f.Description = strings.TrimSpace(f.Description)
	f.DataURL = strings.TrimSpace(f.DataURL)
	f.ActionsURL = strings.TrimSpace(f.ActionsURL)
	f.AuthType = strings.TrimSpace(f.AuthType)
	f.Secret = strings.TrimSpace(f.Secret)
	if f.Name == "" || len([]rune(f.Name)) > 60 {
		return f, fmt.Errorf("插件名称必填且不超过 60 字")
	}
	if len([]rune(f.Icon)) > 8 {
		return f, fmt.Errorf("图标不超过 8 个字符")
	}
	if len([]rune(f.Description)) > 200 {
		return f, fmt.Errorf("描述不超过 200 字")
	}
	if len([]rune(f.DataURL)) > 500 || len([]rune(f.ActionsURL)) > 500 {
		return f, fmt.Errorf("数据/动作地址不超过 500 字")
	}
	if len([]rune(f.Secret)) > 500 {
		return f, fmt.Errorf("凭据密钥不超过 500 字")
	}
	if f.Secret != "" {
		if f.AuthType == "" {
			f.AuthType = "bearer_token"
		}
		if f.AuthType != "bearer_token" && f.AuthType != "basic" {
			return f, fmt.Errorf("凭据类型只能选择令牌认证或用户名密码认证")
		}
	}
	return f, nil
}

// cosPluginPatchPayload 只组装发生变化的字段（PATCH 部分更新）；绝不带 config/plugin_type/access_mode。
func cosPluginPatchPayload(pl cosDataPlugin, f cosPluginEditState) (map[string]any, []string, error) {
	f, err := cosPluginEditValidate(f, pl)
	if err != nil {
		return nil, nil, err
	}
	out := map[string]any{}
	changed := []string{}
	if f.Name != strings.TrimSpace(pl.Name) {
		out["name"] = f.Name
		changed = append(changed, "name")
	}
	icon := f.Icon
	if icon == "" {
		icon = "🧩"
	}
	if icon != strings.TrimSpace(pl.Icon) {
		out["icon"] = icon
		changed = append(changed, "icon")
	}
	if f.Description != strings.TrimSpace(pl.Description) {
		out["description"] = f.Description
		changed = append(changed, "description")
	}
	if f.DataURL != strings.TrimSpace(pl.DataURL) {
		out["data_url"] = f.DataURL
		changed = append(changed, "data_url")
	}
	if f.ActionsURL != strings.TrimSpace(pl.ActionsURL) {
		out["actions_url"] = f.ActionsURL
		changed = append(changed, "actions_url")
	}
	if f.Secret != "" {
		auth := f.AuthType
		if auth == "" {
			auth = "bearer_token"
		}
		out["credential"] = map[string]any{"auth_type": auth, "secret": f.Secret}
		changed = append(changed, "credential")
	}
	if len(out) == 0 {
		return nil, nil, fmt.Errorf("没有修改内容（字段与凭据均未变化）")
	}
	return out, changed, nil
}

func (a *App) cosSourcePluginEditOpen(s *cosPanel, pl cosDataPlugin) {
	st := cossourceGetState()
	if st.busyPlugin != "" {
		return
	}
	e := cosSourcesPluginEditGet()
	e.pluginID = pl.ID
	e.err, e.note, e.confirm = "", "", false
	e.form = cosPluginEditState{
		Name: pl.Name, Icon: pl.Icon, Description: pl.Description,
		DataURL: pl.DataURL, ActionsURL: pl.ActionsURL, AuthType: "bearer_token",
	}
}

func (a *App) cosSourcePluginEditSave(s *cosPanel, pl cosDataPlugin) {
	st := cossourceGetState()
	e := cosSourcesPluginEditGet()
	if st.busyPlugin != "" || e.pluginID != pl.ID {
		return
	}
	e.err, e.note, e.confirm = "", "", false
	f, err := cosPluginEditValidate(e.form, pl)
	if err != nil {
		e.err = err.Error()
		return
	}
	e.form = f
	payload, changed, err := cosPluginPatchPayload(pl, f)
	if err != nil {
		e.err = err.Error()
		return
	}
	cur, _ := cosConsoleDrillTenant(s)
	pid := pl.ID
	st.busyPlugin = pid
	go func() {
		resp, err := s.client.cosPatchPluginFor(cur, pid, payload)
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
				e.err = "保存插件配置失败：" + err.Error()
				return
			}
			if st.pluginNote == nil {
				st.pluginNote = map[string]string{}
			}
			if st.pluginErr == nil {
				st.pluginErr = map[string]string{}
			}
			st.pluginErr[pid] = ""
			fields := changed
			if resp != nil && len(resp.Changed) > 0 {
				fields = resp.Changed
			}
			msg := "已保存插件配置（更新：" + cosHumanChangedFieldsText(fields) + "；写审计）"
			if resp != nil && resp.CredentialUpdated {
				msg += "；凭据已更新（只写不读）"
			}
			st.pluginNote[pid] = msg
			e.pluginID, e.form.Secret, e.err = "", "", ""
			e.note = msg
		})
		a.update(func() { a.cossourcesFetch(s) })
	}()
}

func (a *App) cosSourcePluginEditCard(c *ui.Context, s *cosPanel, p *theme.Palette, pl cosDataPlugin, ps *cosDataPluginState) {
	if !cosRoleCanManageConsole(s) {
		return
	}
	st := cossourceGetState()
	e := cosSourcesPluginEditGet()
	if e.pluginID != pl.ID {
		ui.Row(c).FillWidth().Margin(5, 0, 0, 0).Children(func() {
			ui.Button(c, "编辑插件配置 / 凭据").Key(s.key("source-edit-open-" + pl.ID)).Shrink(0).
				OnClick(func() { a.cosSourcePluginEditOpen(s, pl) })
		})
		return
	}
	ui.Column(c.Key("cos-source-edit-"+pl.ID)).FillWidth().Padding(9).Margin(7, 0, 0, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Text(c, "编辑插件基础配置与凭据（只提交改动内容，不会触碰其他配置）").
			FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
		ui.Text(c, "已脱敏保存的密钥不会受影响；留空密钥表示不修改。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("source-edit-icon-"+pl.ID)), &e.form.Icon).Width(54).Placeholder("图标")
			ui.TextInput(c.Key(s.key("source-edit-name-"+pl.ID)), &e.form.Name).Grow(1).MinWidth(0).Placeholder("名称（必填 ≤60）")
		})
		ui.TextInput(c.Key(s.key("source-edit-desc-"+pl.ID)), &e.form.Description).FillWidth().Margin(4, 0, 0, 0).Placeholder("描述（≤200）")
		ui.TextInput(c.Key(s.key("source-edit-url-"+pl.ID)), &e.form.DataURL).FillWidth().Margin(4, 0, 0, 0).Placeholder("数据地址（≤500 字，可空）")
		ui.TextInput(c.Key(s.key("source-edit-actions-"+pl.ID)), &e.form.ActionsURL).FillWidth().Margin(4, 0, 0, 0).Placeholder("动作地址（≤500 字，可空）")
		authLabel := func(v string) string {
			if v == "basic" {
				return "用户名密码认证"
			}
			return "令牌认证"
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.PopoverMenuButton(c, authLabel(e.form.AuthType), func(m *ui.Menu) {
				for _, at := range []string{"bearer_token", "basic"} {
					it := m.Item(authLabel(at)).Checked(e.form.AuthType == at)
					if it.Chosen() {
						e.form.AuthType = at
					}
				}
			})
			ui.TextInput(c.Key(s.key("source-edit-secret-"+pl.ID)), &e.form.Secret).Grow(1).MinWidth(0).Placeholder("新凭据密钥（留空=不改；只写不读）")
		})
		if e.err != "" {
			cosHumanErrorBlock(c, p, "source-edit-err-"+pl.ID, e.err)
		}
		if e.note != "" && e.err == "" {
			ui.Text(c, e.note).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(4, 0, 0, 0).Wrap()
		}
		if st.busyPlugin == pl.ID {
			ui.Text(c, "保存中…").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
			return
		}
		if e.confirm {
			credHint := "已存凭据不变"
			if strings.TrimSpace(e.form.Secret) != "" {
				credHint = "并覆盖写入新凭据（旧凭据失效）"
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.Text(c, "确认保存插件「"+cosHumanSourcePluginName(pl.ID, pl.Name)+"」？"+credHint+"；仅提交改动内容，其他配置不受影响，并写入审计。"+cosConsoleDrillConfirmTag(s)).FontSize(textXs).
					TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
				ui.Button(c, "取消").Key(s.key("source-edit-cancel-confirm-" + pl.ID)).Shrink(0).OnClick(func() { e.confirm = false })
				ui.Button(c, "确认保存").Key(s.key("source-edit-confirm-" + pl.ID)).Shrink(0).OnClick(func() {
					a.cosSourcePluginEditSave(s, pl)
				})
			})
		} else {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.Box(c).Grow(1)
				ui.Button(c, "关闭").Key(s.key("source-edit-close-" + pl.ID)).Shrink(0).OnClick(func() {
					e.pluginID, e.err, e.note, e.confirm = "", "", "", false
				})
				ui.Button(c, "保存插件配置").Key(s.key("source-edit-save-" + pl.ID)).Shrink(0).OnClick(func() {
					f, err := cosPluginEditValidate(e.form, pl)
					if err != nil {
						e.err = err.Error()
						return
					}
					e.form = f
					if _, _, err := cosPluginPatchPayload(pl, f); err != nil {
						e.err = err.Error()
						return
					}
					e.err, e.confirm = "", true
				})
			})
		}
	})
	if ps != nil && ps.Credential != nil {
		ui.Text(c, cosSourceCredentialText(ps.Credential)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
}
