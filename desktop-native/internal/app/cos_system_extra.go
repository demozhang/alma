package app

// 系统扩展原生页（P3，批9 其余核心）：每日应收定时 / AI 模型 / 数据驻留 / SCIM 令牌。
//   GET/PUT /scheduled-tasks/daily-receivable-digest
//   GET     /ai/models
//   GET/PATCH /data-residency
//   GET/POST /scim/tokens；DELETE /scim/tokens/{token_id}
// 写操作 owner/ops，二次确认 + 写审计；只读列表 viewer 可见。

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecSysExtra = "system-extra"

type cosSysExtraState struct {
	tenant string
	tab    string
	// digest
	dgLoaded  bool
	dgLoading bool
	dgErr     string
	dgEnabled bool
	dgTime    string
	dgView    map[string]any
	dgBusy    bool
	dgConfirm bool
	dgNote    string
	// models
	mdLoaded  bool
	mdLoading bool
	mdErr     string
	models    []struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Provider  string `json:"provider"`
		MaxTokens int    `json:"max_tokens"`
	}
	// residency
	rsLoaded         bool
	rsLoading        bool
	rsErr            string
	rsPolicy         map[string]any
	rsRegions        any
	rsCaps           any
	rsRegion, rsDecl string
	rsBusy           bool
	rsConfirm        bool
	rsNote           string
	// scim
	scLoaded   bool
	scLoading  bool
	scErr      string
	scTokens   []map[string]any
	scName     string
	scBusy     string
	scConfirm  string
	scNote     string
	scNewToken string
}

var cosSysExtraSt *cosSysExtraState

func cosSysExtraGetState() *cosSysExtraState {
	if cosSysExtraSt == nil {
		cosSysExtraSt = &cosSysExtraState{tab: "digest", dgTime: "09:00", dgEnabled: true}
	}
	return cosSysExtraSt
}

func cosSysProviderLabel(v string) string {
	s := strings.TrimSpace(v)
	switch strings.ToLower(s) {
	case "openai":
		return "OpenAI"
	case "anthropic":
		return "Anthropic"
	case "google":
		return "Google"
	case "deepseek":
		return "DeepSeek"
	case "aliyun":
		return "阿里云"
	case "qwen":
		return "通义千问"
	case "ollama", "local":
		return "本地模型"
	case "moonshot":
		return "月之暗面"
	case "zhipu":
		return "智谱"
	}
	if s == "" {
		return "未标注"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "其他提供方"
}

func cosSysRegionLabel(v string) string {
	s := strings.TrimSpace(v)
	if s == "" {
		return "—"
	}
	switch strings.ToLower(s) {
	case "cn-north", "cn-north-1", "cn-north-2":
		return "华北节点"
	case "cn-east", "cn-east-1", "cn-east-2":
		return "华东节点"
	case "cn-south", "cn-south-1":
		return "华南节点"
	case "global":
		return "全球节点"
	case "local":
		return "本地"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if cosHumanIDLike(s) && !strings.ContainsAny(s, "abcdefghijklmnopqrstuvwxyz") {
		return s
	}
	return "其他区域"
}

func cosSysRegionsText(v any) string {
	switch x := v.(type) {
	case []any:
		parts := make([]string, 0, len(x))
		for _, it := range x {
			parts = append(parts, cosSysRegionLabel(fmt.Sprint(it)))
		}
		if len(parts) == 0 {
			return "—"
		}
		return strings.Join(parts, "、")
	case []string:
		parts := make([]string, 0, len(x))
		for _, it := range x {
			parts = append(parts, cosSysRegionLabel(it))
		}
		if len(parts) == 0 {
			return "—"
		}
		return strings.Join(parts, "、")
	}
	if cosHumanBlank(v) {
		return "—"
	}
	if m, ok := v.(map[string]any); ok {
		if s := cosHumanMapText(m); s != "" && s != "暂无" {
			return s
		}
		return "—"
	}
	if s := cosHumanDataText(v); s != "" && s != "暂无" {
		return s
	}
	return "—"
}

func cosSysCapsText(v any) string {
	if cosHumanBlank(v) {
		return "—"
	}
	if m, ok := v.(map[string]any); ok {
		if s := cosHumanMapText(m); s != "" && s != "暂无" {
			return s
		}
		return "—"
	}
	if s := cosHumanDataText(v); s != "" && s != "暂无" {
		return s
	}
	return "—"
}

func cosSysJobStatusLabel(v string) string {
	s := strings.TrimSpace(v)
	if s == "" {
		return "—"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "其他状态"
}

func (a *App) cosSysExtraLoadTab(s *cosPanel, tab string) {
	st := cosSysExtraGetState()
	cur, _ := s.client.tenantInfo()
	switch tab {
	case "digest":
		if st.dgLoaded || st.dgLoading {
			return
		}
		st.dgLoading = true
		go func() {
			var out map[string]any
			err := s.client.cosSysGetJSON(cur, "/scheduled-tasks/daily-receivable-digest", &out)
			a.cosMutateState(s, func() {
				st.dgLoading = false
				st.dgLoaded = true
				if err != nil {
					st.dgErr = err.Error()
					return
				}
				st.dgErr, st.dgView = "", out
				if v, ok := out["enabled"].(bool); ok {
					st.dgEnabled = v
				}
				if tm := cosSysStr(out, "time"); tm != "" {
					st.dgTime = tm
				}
			})
		}()
	case "models":
		if st.mdLoaded || st.mdLoading {
			return
		}
		st.mdLoading = true
		go func() {
			var out struct {
				Models []struct {
					ID        string `json:"id"`
					Name      string `json:"name"`
					Provider  string `json:"provider"`
					MaxTokens int    `json:"max_tokens"`
				} `json:"models"`
				Count int `json:"count"`
			}
			err := s.client.cosSysGetJSON(cur, "/ai/models", &out)
			a.cosMutateState(s, func() {
				st.mdLoading = false
				st.mdLoaded = true
				if err != nil {
					st.mdErr = err.Error()
					return
				}
				st.mdErr, st.models = "", out.Models
			})
		}()
	case "residency":
		if st.rsLoaded || st.rsLoading {
			return
		}
		st.rsLoading = true
		go func() {
			var out struct {
				Policy       map[string]any `json:"policy"`
				Regions      any            `json:"regions"`
				Capabilities any            `json:"capabilities"`
			}
			err := s.client.cosSysGetJSON(cur, "/data-residency", &out)
			a.cosMutateState(s, func() {
				st.rsLoading = false
				st.rsLoaded = true
				if err != nil {
					st.rsErr = err.Error()
					return
				}
				st.rsErr, st.rsPolicy, st.rsRegions, st.rsCaps = "", out.Policy, out.Regions, out.Capabilities
				if st.rsRegion == "" {
					st.rsRegion = cosSysStr(out.Policy, "region")
				}
				if st.rsDecl == "" {
					st.rsDecl = cosSysStr(out.Policy, "storage_declaration")
				}
			})
		}()
	case "scim":
		if st.scLoaded || st.scLoading {
			return
		}
		st.scLoading = true
		go func() {
			var out struct {
				Items []map[string]any `json:"items"`
			}
			err := s.client.cosSysGetJSON(cur, "/scim/tokens", &out)
			a.cosMutateState(s, func() {
				st.scLoading = false
				st.scLoaded = true
				if err != nil {
					st.scErr = err.Error()
					return
				}
				st.scErr, st.scTokens = "", out.Items
			})
		}()
	}
}

func (a *App) cosSysDigestSave(s *cosPanel) {
	st := cosSysExtraGetState()
	if st.dgBusy {
		return
	}
	tm := strings.TrimSpace(st.dgTime)
	if len(tm) != 5 || tm[2] != ':' {
		st.dgErr, st.dgNote = "保存失败：时间格式需为 HH:MM", ""
		return
	}
	var hh, mm int
	if _, err := fmt.Sscanf(tm, "%d:%d", &hh, &mm); err != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		st.dgErr, st.dgNote = "保存失败：请输入有效的 HH:MM 时间", ""
		return
	}
	cur, _ := s.client.tenantInfo()
	st.dgBusy, st.dgConfirm, st.dgErr, st.dgNote = true, false, "", ""
	go func() {
		err := s.client.cosSysSend(cur, "PUT", "/scheduled-tasks/daily-receivable-digest", map[string]any{"enabled": st.dgEnabled, "time": tm})
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.dgBusy = false })
			return
		}
		a.cosMutateState(s, func() {
			st.dgBusy = false
			if err != nil {
				st.dgErr = "保存每日应收定时失败：" + err.Error()
				return
			}
			st.dgNote = "每日应收底稿定时已保存（写审计）"
		})
		a.update(func() { st.dgLoaded = false; a.cosSysExtraLoadTab(s, "digest") })
	}()
}

func (a *App) cosSysResidencySave(s *cosPanel) {
	st := cosSysExtraGetState()
	if st.rsBusy {
		return
	}
	if len([]rune(strings.TrimSpace(st.rsRegion))) > 40 {
		st.rsErr, st.rsNote = "保存失败：区域标识不超过 40 字", ""
		return
	}
	if len([]rune(strings.TrimSpace(st.rsDecl))) > 300 {
		st.rsErr, st.rsNote = "保存失败：存储声明不超过 300 字", ""
		return
	}
	cur, _ := s.client.tenantInfo()
	st.rsBusy, st.rsConfirm, st.rsErr, st.rsNote = true, false, "", ""
	go func() {
		err := s.client.cosSysSend(cur, "PATCH", "/data-residency", map[string]any{
			"region": strings.TrimSpace(st.rsRegion), "storage_declaration": strings.TrimSpace(st.rsDecl),
		})
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.rsBusy = false })
			return
		}
		a.cosMutateState(s, func() {
			st.rsBusy = false
			if err != nil {
				st.rsErr = "保存数据驻留失败：" + err.Error()
				return
			}
			st.rsNote = "数据驻留声明已保存（写审计）"
		})
		a.update(func() { st.rsLoaded = false; a.cosSysExtraLoadTab(s, "residency") })
	}()
}

func (a *App) cosSysScimCreate(s *cosPanel) {
	st := cosSysExtraGetState()
	if st.scBusy != "" {
		return
	}
	name := strings.TrimSpace(st.scName)
	if name == "" || len([]rune(name)) > 80 {
		st.scErr, st.scNote = "创建失败：令牌名称必填，且不超过 80 字", ""
		return
	}
	cur, _ := s.client.tenantInfo()
	st.scBusy, st.scConfirm, st.scErr, st.scNote, st.scNewToken = "create", "", "", "", ""
	go func() {
		var out map[string]any
		err := s.client.cosPluginPostJSONFor(cur, "/scim/tokens", map[string]any{"name": name}, &out, 30*time.Second)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.scBusy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.scBusy = ""
			if err != nil {
				st.scErr = "创建 SCIM 令牌失败：" + err.Error()
				return
			}
			st.scNewToken = cosSysStr(out, "token")
			st.scNote = "已创建 SCIM 令牌（仅本次展示明文，请立即保存）"
			st.scName = ""
		})
		a.update(func() { st.scLoaded = false; a.cosSysExtraLoadTab(s, "scim") })
	}()
}

func (a *App) cosSysScimDelete(s *cosPanel, id string) {
	st := cosSysExtraGetState()
	if st.scBusy != "" {
		return
	}
	cur, _ := s.client.tenantInfo()
	st.scBusy, st.scConfirm, st.scErr, st.scNote = "del:"+id, "", "", ""
	go func() {
		err := s.client.cosSysSend(cur, "DELETE", "/scim/tokens/"+id, nil)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.scBusy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.scBusy = ""
			if err != nil {
				st.scErr = "撤销 SCIM 令牌失败：" + err.Error()
				return
			}
			st.scNote = "已撤销 SCIM 令牌 " + id
		})
		a.update(func() { st.scLoaded = false; a.cosSysExtraLoadTab(s, "scim") })
	}()
}

func (a *App) cosSystemExtraContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosSysExtraGetState()
	cur, _ := s.client.tenantInfo()
	if st.tenant != cur {
		st.tab = "digest"
	}
	st.tenant = cur
	if st.tab == "" {
		st.tab = "digest"
	}
	a.cosSysExtraLoadTab(s, st.tab)
	canWrite := cosRoleCanManageConsole(s)
	ui.Column(c.Key("cos-system-extra")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "系统扩展 · 每日应收定时 / AI 模型 / 数据驻留 / SCIM 令牌").
				FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
		})
		ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Margin(0, 12, 2, 6).Children(func() {
			for _, tb := range []struct{ id, label string }{{"digest", "每日应收定时"}, {"models", "AI 模型"}, {"residency", "数据驻留"}, {"scim", "SCIM 令牌"}} {
				active := st.tab == tb.id
				b := ui.ButtonBase(c.Key(s.key("syx-tab-"+tb.id))).Shrink(0).Radius(999).Padding(3.25, 9.75).AlignItems(ui.Center).Label(tb.label)
				if active {
					b.Background(p.Primary.Alpha(0.12))
				}
				b.Children(func() {
					ink := p.MutedForeground
					if active {
						ink = p.Primary
					}
					ui.Text(c, tb.label).FontSize(textXs).TextColor(ink).MaxLines(1)
				})
				if b.Clicked() {
					st.tab = tb.id
				}
			}
		})
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				switch st.tab {
				case "digest":
					a.cosSysExtraDigestTab(c, s, p, st, canWrite)
				case "models":
					a.cosSysExtraModelsTab(c, p, st)
				case "residency":
					a.cosSysExtraResidencyTab(c, s, p, st, canWrite)
				case "scim":
					a.cosSysExtraScimTab(c, s, p, st, canWrite)
				}
			})
		})
	})
}

func (a *App) cosSysExtraDigestTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosSysExtraState, canWrite bool) {
	unavail := st.dgErr != "" && cosHumanTenantUnavailable(st.dgErr)
	ui.Text(c, "每日应收底稿定时（云端定时任务按北京时间执行；需启用盛包数据源插件）").FontSize(textXs).TextColor(p.MutedForeground).Wrap()
	if st.dgErr != "" {
		if unavail {
			// 租户专属（盛包）功能未启用：降噪为中性说明，不抢眼红错；原错误默认收起。
			ui.Text(c, cosHumanTenantUnavailableNotice("每日应收底稿")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			cosHumanTechFoldWithLabel(c, p, "syx-dg-unavail", "查看技术详情", st.dgErr)
		} else {
			cosHumanErrorBlock(c, p, "syx-dg-err", st.dgErr)
		}
	}
	if st.dgNote != "" && st.dgErr == "" {
		ui.Text(c, st.dgNote).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(2, 0, 0, 0).Wrap()
	}
	if st.dgView != nil && !unavail {
		channel := cosHumanChannelLabel(cosSysStr(st.dgView, "channel"))
		if channel == "" {
			channel = "默认渠道"
		}
		ui.Text(c, fmt.Sprintf("启用：%s · 执行时间：%s · 时区：%s · 渠道：%s · 下次执行：%s · 上次状态：%s",
			cosSysBoolText(st.dgView["enabled"]), orDash(cosSysStr(st.dgView, "time")),
			cosHumanTimezoneLabel(orDash(cosSysStr(st.dgView, "timezone"))), channel,
			orDash(cosSysStr(st.dgView, "next_run_text")), cosSysJobStatusLabel(cosSysStr(st.dgView, "last_run_status")))).
			FontSize(textXs).TextColor(p.Foreground).Margin(3, 0, 0, 0).Wrap()
		if e := cosSysStr(st.dgView, "last_run_error"); e != "" {
			ui.Text(c, "上次失败："+cosHumanErrorText(e)).FontSize(textXs).TextColor(p.Destructive).Wrap()
		}
		if cosSysStr(st.dgView, "is_default") == "true" {
			ui.Text(c, "当前为默认设置（09:00 启用）。").FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		}
		cosHumanTechFold(c, p, "syx-digest", cosHumanJSON(st.dgView))
	}
	if unavail {
		ui.Text(c, "当前租户无需配置此项。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		return
	}
	if canWrite {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.PopoverMenuButton(c, "启用："+cosHumanBool(st.dgEnabled), func(m *ui.Menu) {
				if m.Item("是").Checked(st.dgEnabled).Chosen() {
					st.dgEnabled = true
					st.dgConfirm = false
				}
				if m.Item("否").Checked(!st.dgEnabled).Chosen() {
					st.dgEnabled = false
					st.dgConfirm = false
				}
			})
			ui.TextInput(c.Key(s.key("syx-dg-time")), &st.dgTime).Width(100).Placeholder("HH:MM")
			if st.dgBusy {
				ui.Text(c, "保存中…").FontSize(textXs).TextColor(p.MutedForeground)
			} else if st.dgConfirm {
				ui.Text(c, "确认保存定时设置？").FontSize(textXs).TextColor(cvIndAmber(p)).Shrink(0)
				ui.Button(c, "取消").Key(s.key("syx-dg-cancel")).Shrink(0).OnClick(func() { st.dgConfirm = false })
				ui.Button(c, "确认保存").Key(s.key("syx-dg-ok")).Shrink(0).OnClick(func() { a.cosSysDigestSave(s) })
			} else {
				ui.Button(c, "保存定时").Key(s.key("syx-dg-save")).Shrink(0).OnClick(func() { st.dgConfirm = true; st.dgErr, st.dgNote = "", "" })
			}
		})
	} else {
		ui.Text(c, "只读成员仅可查看：修改需所有者或运营。").FontSize(textXs).TextColor(p.MutedForeground)
	}
}

func (a *App) cosSysExtraModelsTab(c *ui.Context, p *theme.Palette, st *cosSysExtraState) {
	if st.mdErr != "" {
		cosHumanErrorBlock(c, p, "syx-models-err", st.mdErr)
	}
	ui.Text(c, fmt.Sprintf("AI 可用模型（只读）· 共 %d 个", len(st.models))).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
	for _, m := range st.models {
		ui.Text(c, fmt.Sprintf("· %s（%s）· 提供方：%s · 最大输出：%d", m.Name, m.ID, cosSysProviderLabel(m.Provider), m.MaxTokens)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	if len(st.models) == 0 && st.mdLoaded {
		ui.Text(c, "暂无可展示模型。").FontSize(textXs).TextColor(p.MutedForeground)
	}
	if len(st.models) > 0 {
		cosHumanTechFold(c, p, "syx-models", cosHumanJSON(st.models))
	}
}

func (a *App) cosSysExtraResidencyTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosSysExtraState, canWrite bool) {
	if st.rsErr != "" {
		cosHumanErrorBlock(c, p, "syx-rs-err", st.rsErr)
	}
	if st.rsNote != "" && st.rsErr == "" {
		ui.Text(c, st.rsNote).FontSize(textXs).TextColor(cosIndGreen(p)).Wrap()
	}
	ui.Text(c, "数据驻留声明（区域与存储声明；下方展示当前支持能力）").FontSize(textXs).TextColor(p.MutedForeground).Wrap()
	if st.rsPolicy != nil {
		updater := cosSysStr(st.rsPolicy, "updated_by")
		if r := cosHumanRole(updater); r != "" && r != "成员" {
			updater = r
		}
		ui.Text(c, fmt.Sprintf("当前区域：%s · 存储声明：%s · 更新时间：%s · 更新人：%s",
			cosSysRegionLabel(cosSysStr(st.rsPolicy, "region")), orDash(cosSysStr(st.rsPolicy, "storage_declaration")),
			cosHumanTimeOrText(cosSysStr(st.rsPolicy, "updated_at")), orDash(updater))).
			FontSize(textXs).TextColor(p.Foreground).Margin(3, 0, 0, 0).Wrap()
	}
	if st.rsRegions != nil {
		ui.Text(c, "可选区域："+cosSysRegionsText(st.rsRegions)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	if st.rsCaps != nil {
		ui.Text(c, "支持能力："+cosSysCapsText(st.rsCaps)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	if st.rsPolicy != nil || st.rsRegions != nil || st.rsCaps != nil {
		tech := map[string]any{"policy": st.rsPolicy, "regions": st.rsRegions, "capabilities": st.rsCaps}
		cosHumanTechFold(c, p, "syx-residency", cosHumanJSON(tech))
	}
	if canWrite {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("syx-rs-region")), &st.rsRegion).Width(150).Placeholder("区域标识（≤40 字）")
			ui.TextInput(c.Key(s.key("syx-rs-decl")), &st.rsDecl).Grow(1).MinWidth(0).Placeholder("存储声明（≤300 字）")
			if st.rsBusy {
				ui.Text(c, "保存中…").FontSize(textXs).TextColor(p.MutedForeground)
			} else if st.rsConfirm {
				ui.Button(c, "取消").Key(s.key("syx-rs-cancel")).Shrink(0).OnClick(func() { st.rsConfirm = false })
				ui.Button(c, "确认保存").Key(s.key("syx-rs-ok")).Shrink(0).OnClick(func() { a.cosSysResidencySave(s) })
			} else {
				ui.Button(c, "保存声明").Key(s.key("syx-rs-save")).Shrink(0).OnClick(func() { st.rsConfirm = true; st.rsErr, st.rsNote = "", "" })
			}
		})
	}
}

func (a *App) cosSysExtraScimTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosSysExtraState, canWrite bool) {
	if st.scErr != "" {
		cosHumanErrorBlock(c, p, "syx-scim-err", st.scErr)
	}
	if st.scNote != "" && st.scErr == "" {
		ui.Text(c, st.scNote).FontSize(textXs).TextColor(cosIndGreen(p)).Wrap()
	}
	if st.scNewToken != "" {
		ui.Column(c.Key("syx-scim-token")).FillWidth().Padding(8).Margin(2, 0, 6, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
			ui.Text(c, "SCIM 令牌（仅本次展示明文，请立即保存）").FontSize(textXs).TextColor(cvIndAmber(p)).FontWeight(600).Wrap()
			ui.Text(c, st.scNewToken).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap().Selectable()
		})
	}
	if canWrite {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.TextInput(c.Key(s.key("syx-scim-name")), &st.scName).Grow(1).MinWidth(0).Placeholder("令牌名称（必填 ≤80）")
			if st.scBusy == "create" {
				ui.Text(c, "创建中…").FontSize(textXs).TextColor(p.MutedForeground)
			} else if st.scConfirm == "create" {
				ui.Button(c, "取消").Key(s.key("syx-scim-cancel")).Shrink(0).OnClick(func() { st.scConfirm = "" })
				ui.Button(c, "确认创建").Key(s.key("syx-scim-ok")).Shrink(0).OnClick(func() { a.cosSysScimCreate(s) })
			} else {
				ui.Button(c, "创建 SCIM 令牌").Key(s.key("syx-scim-create")).Shrink(0).OnClick(func() {
					if strings.TrimSpace(st.scName) == "" {
						st.scErr, st.scNote = "创建失败：令牌名称必填", ""
						return
					}
					st.scConfirm = "create"
					st.scErr, st.scNote, st.scNewToken = "", "", ""
				})
			}
		})
	}
	ui.Text(c, fmt.Sprintf("SCIM 令牌（%d 个）", len(st.scTokens))).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(8, 0, 4, 0)
	for _, tk := range st.scTokens {
		id := cosSysStr(tk, "id")
		line := fmt.Sprintf("编号 %s · 名称 %s · 前缀 %s · 创建时间 %s", orDash(id), orDash(cosSysStr(tk, "name")), orDash(cosSysStr(tk, "prefix")), cosHumanTimeOrText(cosSysStr(tk, "created_at")))
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(2, 0, 0, 0).Children(func() {
			ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
			if canWrite && st.scConfirm == id {
				ui.Button(c, "确认撤销").Key(s.key("syx-scim-del-ok-" + id)).Shrink(0).OnClick(func() { a.cosSysScimDelete(s, id) })
			} else if canWrite && st.scBusy == "" {
				ui.Button(c, "撤销").Key(s.key("syx-scim-del-" + id)).Shrink(0).OnClick(func() { st.scConfirm = id; st.scErr, st.scNote = "", "" })
			}
		})
	}
	if len(st.scTokens) > 0 {
		cosHumanTechFold(c, p, "syx-scim", cosHumanJSON(st.scTokens))
	}
}
