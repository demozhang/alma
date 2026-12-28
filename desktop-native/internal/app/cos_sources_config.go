package app

// 数据源插件基础配置 / 凭据更新（2026-12-29 P0-④ 收尾）：
//   POST /v1/tenants/{t}/app-plugins（PluginIn upsert；owner/ops）
// 现有接口会整体覆盖 config（只保留受保护键），因此这里原样回传 GET 得到的 config；
// 若 config 中发现脱敏占位 "***"（GET 会把凭证语义键掩码），禁止保存并提示需后端部分更新口——
// 绝不把 "***" 写回配置。凭据字段 credential {auth_type, secret} 只在填入新密钥时发送，
// 留空 = 不改已存凭据（secret 只写不读）。

import (
	"encoding/json"
	"fmt"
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

type cosSourcesPluginEdit struct {
	pluginID  string
	form      cosPluginEditState
	confirm   bool
	loading   bool
	err       string
	note      string
	masked    bool
	configRaw json.RawMessage
}

var cosSourcesPluginEditSt *cosSourcesPluginEdit

func cosSourcesPluginEditGet() *cosSourcesPluginEdit {
	if cosSourcesPluginEditSt == nil {
		cosSourcesPluginEditSt = &cosSourcesPluginEdit{}
	}
	return cosSourcesPluginEditSt
}

func (c *cosClient) cosSavePluginFor(tenant string, payload map[string]any) error {
	return c.cosPluginPostJSONFor(tenant, "/app-plugins", payload, nil, 60*time.Second)
}

// cosPluginRawConfigFor 仅在打开编辑表单时按需取该插件 config 原文（不进入数据源列表结构）。
func (c *cosClient) cosPluginRawConfigFor(tenant, pluginID string) (json.RawMessage, error) {
	b, err := c.cosTenantGetBytesFor(tenant, "/app-plugins")
	if err != nil {
		return nil, err
	}
	r, err := cosDecodeSource[struct {
		Plugins []struct {
			ID     string          `json:"id"`
			Config json.RawMessage `json:"config"`
		} `json:"plugins"`
	}](b)
	if err != nil {
		return nil, err
	}
	for _, pl := range r.Plugins {
		if pl.ID == pluginID {
			return pl.Config, nil
		}
	}
	return nil, fmt.Errorf("插件不存在：%s", pluginID)
}

// cosConfigHasMaskedSecret：GET /app-plugins 返回的 config 将凭证语义键值脱敏为 "***"。
// 任一层出现 "***" 都说明回传会破坏原配置，必须停手。
func cosConfigHasMaskedSecret(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return false
	}
	return cosAnyHasMaskedString(v)
}

func cosAnyHasMaskedString(v any) bool {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x) == "***"
	case []any:
		for _, it := range x {
			if cosAnyHasMaskedString(it) {
				return true
			}
		}
	case map[string]any:
		for _, it := range x {
			if cosAnyHasMaskedString(it) {
				return true
			}
		}
	}
	return false
}

func cosPluginEditDecodeConfig(raw json.RawMessage) (map[string]any, error) {
	if len(raw) == 0 {
		return map[string]any{}, nil
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("配置解析失败：%v", err)
	}
	if cfg == nil {
		cfg = map[string]any{}
	}
	return cfg, nil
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
			return f, fmt.Errorf("凭据类型只能是 bearer_token 或 basic")
		}
	}
	return f, nil
}

// cosPluginSavePayload 组装 PluginIn：原样带回 config（绝不改写），仅含非空凭据才发 credential。
func cosPluginSavePayload(pl cosDataPlugin, cfgRaw json.RawMessage, f cosPluginEditState) (map[string]any, error) {
	cfg, err := cosPluginEditDecodeConfig(cfgRaw)
	if err != nil {
		return nil, err
	}
	if pl.PluginType == "" {
		pl.PluginType = "custom"
	}
	if pl.AccessMode == "" {
		pl.AccessMode = "read_only"
	}
	icon := strings.TrimSpace(f.Icon)
	if icon == "" {
		icon = "🧩"
	}
	out := map[string]any{
		"id": pl.ID, "name": strings.TrimSpace(f.Name), "icon": icon,
		"description": strings.TrimSpace(f.Description),
		"data_url":    strings.TrimSpace(f.DataURL), "actions_url": strings.TrimSpace(f.ActionsURL),
		"plugin_type": pl.PluginType, "config": cfg, "access_mode": pl.AccessMode,
	}
	if strings.TrimSpace(f.Secret) != "" {
		auth := strings.TrimSpace(f.AuthType)
		if auth == "" {
			auth = "bearer_token"
		}
		out["credential"] = map[string]any{"auth_type": auth, "secret": strings.TrimSpace(f.Secret)}
	}
	return out, nil
}

func (a *App) cosSourcePluginEditOpen(s *cosPanel, pl cosDataPlugin) {
	st := cossourceGetState()
	if st.busyPlugin != "" {
		return
	}
	e := cosSourcesPluginEditGet()
	e.pluginID = pl.ID
	e.err, e.note, e.confirm, e.masked, e.configRaw = "", "", false, false, nil
	e.form = cosPluginEditState{
		Name: pl.Name, Icon: pl.Icon, Description: pl.Description,
		DataURL: pl.DataURL, ActionsURL: pl.ActionsURL, AuthType: "bearer_token",
	}
	cur, _ := s.client.tenantInfo()
	pid := pl.ID
	e.loading = true
	go func() {
		raw, err := s.client.cosPluginRawConfigFor(cur, pid)
		a.cosMutateState(s, func() {
			if e.pluginID != pid {
				return
			}
			e.loading = false
			if err != nil {
				e.err = "读取插件配置失败（未加载完成不可保存）：" + err.Error()
				e.configRaw = nil
				return
			}
			e.configRaw = raw
			e.masked = cosConfigHasMaskedSecret(raw)
		})
	}()
}

func (a *App) cosSourcePluginEditSave(s *cosPanel, pl cosDataPlugin) {
	st := cossourceGetState()
	e := cosSourcesPluginEditGet()
	if st.busyPlugin != "" || e.pluginID != pl.ID {
		return
	}
	e.err, e.note, e.confirm = "", "", false
	if e.loading || len(e.configRaw) == 0 {
		e.err = "插件配置尚未加载完成，请稍候再保存"
		return
	}
	if cosConfigHasMaskedSecret(e.configRaw) {
		e.masked = true
		e.err = "该插件 config 含已脱敏密钥（***）：现有 POST /app-plugins 会整体覆盖 config，已阻止保存以免破坏原值；需后端提供部分更新口。"
		return
	}
	f, err := cosPluginEditValidate(e.form, pl)
	if err != nil {
		e.err = err.Error()
		return
	}
	payload, err := cosPluginSavePayload(pl, e.configRaw, f)
	if err != nil {
		e.err = err.Error()
		return
	}
	cur, _ := s.client.tenantInfo()
	_, hasCred := payload["credential"]
	pid := pl.ID
	st.busyPlugin = pid
	go func() {
		err := s.client.cosSavePluginFor(cur, payload)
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
			if hasCred {
				st.pluginNote[pid] = "已保存插件基础配置并更新凭据（写审计；密钥只写不读）"
			} else {
				st.pluginNote[pid] = "已保存插件基础配置（写审计；已存凭据不变）"
			}
			e.pluginID, e.form.Secret, e.err, e.masked, e.configRaw = "", "", "", false, nil
			e.note = st.pluginNote[pid]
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
		ui.Text(c, "编辑插件基础配置与凭据（POST /app-plugins；原样保留现有 config，凭据留空不改）").
			FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
		if e.loading {
			ui.Text(c, "正在读取插件配置（原文不展示，仅用于原样回传）…").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		}
		if e.masked {
			ui.Text(c, "注意：该插件 config 含已脱敏密钥（***），现有保存接口会整体覆盖 config；已阻止保存，需后端部分更新口。").
				FontSize(textXs).TextColor(cvIndAmber(p)).Margin(4, 0, 0, 0).Wrap()
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("source-edit-icon-"+pl.ID)), &e.form.Icon).Width(54).Placeholder("图标")
			ui.TextInput(c.Key(s.key("source-edit-name-"+pl.ID)), &e.form.Name).Grow(1).MinWidth(0).Placeholder("名称（必填 ≤60）")
		})
		ui.TextInput(c.Key(s.key("source-edit-desc-"+pl.ID)), &e.form.Description).FillWidth().Margin(4, 0, 0, 0).Placeholder("描述（≤200）")
		ui.TextInput(c.Key(s.key("source-edit-url-"+pl.ID)), &e.form.DataURL).FillWidth().Margin(4, 0, 0, 0).Placeholder("data_url（数据地址，≤500，可空）")
		ui.TextInput(c.Key(s.key("source-edit-actions-"+pl.ID)), &e.form.ActionsURL).FillWidth().Margin(4, 0, 0, 0).Placeholder("actions_url（动作地址，≤500，可空）")
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.PopoverMenuButton(c, map[string]string{"bearer_token": "Bearer Token", "basic": "Basic 用户名:密码"}[e.form.AuthType], func(m *ui.Menu) {
				for _, at := range []string{"bearer_token", "basic"} {
					it := m.Item(map[string]string{"bearer_token": "Bearer Token", "basic": "Basic 用户名:密码"}[at]).Checked(e.form.AuthType == at)
					if it.Chosen() {
						e.form.AuthType = at
					}
				}
			})
			ui.TextInput(c.Key(s.key("source-edit-secret-"+pl.ID)), &e.form.Secret).Grow(1).MinWidth(0).Placeholder("新凭据密钥（留空=不改；只写不读）")
		})
		if e.err != "" {
			ui.Text(c, e.err).FontSize(textXs).TextColor(p.Destructive).Margin(4, 0, 0, 0).Wrap()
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
				ui.Text(c, "确认保存插件 "+pl.ID+"？"+credHint+"；写审计，config 原样保留。").FontSize(textXs).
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
					e.pluginID, e.err, e.note, e.confirm, e.masked, e.loading, e.configRaw = "", "", "", false, false, false, nil
				})
				ui.Button(c, "保存插件配置").Key(s.key("source-edit-save-" + pl.ID)).Shrink(0).OnClick(func() {
					if e.loading || len(e.configRaw) == 0 {
						e.err = "插件配置尚未加载完成，请稍候再保存"
						return
					}
					if cosConfigHasMaskedSecret(e.configRaw) {
						e.masked = true
						e.err = "该插件 config 含已脱敏密钥（***）：已阻止保存；需后端部分更新口。"
						return
					}
					f, err := cosPluginEditValidate(e.form, pl)
					if err != nil {
						e.err = err.Error()
						return
					}
					e.form = f
					e.err, e.confirm = "", true
				})
			})
		}
	})
	if ps != nil && ps.Credential != nil {
		ui.Text(c, cosSourceCredentialText(ps.Credential)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
}
