package app

// 插件工具原生页（2026-12-29 P0-④）：
//   字段发现 POST /app-plugins/discover-fields（不落库）
//   预览对齐 POST /app-plugins/{id}/preview-align（只读真读）
//   Skill 文档 GET /app-plugins/{id}/skill-doc
// 三者为 require_card_writer 的向导辅助口；viewer 只读说明不显示表单。

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecPluginTools = "plugin-tools"

type cosDiscoverField struct {
	Name       string         `json:"name"`
	Sample     any            `json:"sample"`
	Suggested  string         `json:"suggested"`
	Confidence string         `json:"confidence"`
	Inferred   map[string]any `json:"inferred"`
}

type cosDiscoverFieldsResp struct {
	Rows                int                `json:"rows"`
	Fields              []cosDiscoverField `json:"fields"`
	SuggestedMap        map[string]string  `json:"suggested_map"`
	Unmapped            []string           `json:"unmapped"`
	SuggestedIDField    *string            `json:"suggested_id_field"`
	SuggestedConfidence map[string]string  `json:"suggested_confidence"`
	IDCheck             map[string]any     `json:"id_check"`
	Note                string             `json:"note"`
}

type cosPreviewMapping struct {
	Source  string `json:"source"`
	Target  string `json:"target"`
	Meaning string `json:"meaning"`
	Unit    string `json:"unit"`
}

type cosPreviewAlignResp struct {
	OK              bool                `json:"ok"`
	PluginID        string              `json:"plugin_id"`
	AccessMode      string              `json:"access_mode"`
	WillSync        bool                `json:"will_sync"`
	Note            string              `json:"note"`
	Rows            int                 `json:"rows"`
	SampleRows      []any               `json:"sample_rows"`
	IDCheck         map[string]any      `json:"id_check"`
	AlignmentReport map[string]any      `json:"alignment_report"`
	MappingPreview  []cosPreviewMapping `json:"mapping_preview"`
	ReadOnly        bool                `json:"read_only"`
}

type cosSkillDocResp struct {
	PluginID     string         `json:"plugin_id"`
	ObjectCounts map[string]int `json:"object_counts"`
	Markdown     string         `json:"markdown"`
}

type cosPluginToolPlugin struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Icon string `json:"icon"`
}

func (c *cosClient) cosPluginToolsListFor(tenant string) ([]cosPluginToolPlugin, error) {
	b, err := c.cosTenantGetBytesFor(tenant, "/app-plugins")
	if err != nil {
		return nil, err
	}
	r, err := cosDecodeSource[struct {
		Plugins []cosPluginToolPlugin `json:"plugins"`
	}](b)
	if err != nil {
		return nil, err
	}
	return r.Plugins, nil
}

func (c *cosClient) cosPluginDiscoverFieldsFor(tenant string, body map[string]any) (*cosDiscoverFieldsResp, error) {
	var out cosDiscoverFieldsResp
	// 保留 code 的错误构造（DISCOVER_FETCH_FAILED 等）→ cosHumanErrorText 中文映射；
	// 插件工具页与新建向导共用（都经 cosErrLine/cosHumanErrorText 转中文）。
	if err := c.cosWizardPostJSONFor(tenant, "/app-plugins/discover-fields", body, &out, 60*time.Second); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosPluginPreviewAlignFor(tenant, pluginID string, body map[string]any) (*cosPreviewAlignResp, error) {
	var out cosPreviewAlignResp
	if err := c.cosWizardPostJSONFor(tenant, "/app-plugins/"+pluginID+"/preview-align", body, &out, 60*time.Second); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosPluginSkillDocFor(tenant, pluginID string) (*cosSkillDocResp, error) {
	b, err := c.cosTenantGetBytesFor(tenant, "/app-plugins/"+pluginID+"/skill-doc")
	if err != nil {
		return nil, err
	}
	r, err := cosDecodeSource[cosSkillDocResp](b)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func cosInferredLine(in map[string]any) string {
	if len(in) == 0 {
		return ""
	}
	parts := make([]string, 0, 4)
	for _, kk := range []struct{ key, label string }{{"type", "类型"}, {"unit", "单位"}, {"reason", "原因"}, {"meaning", "含义"}} {
		v, ok := in[kk.key]
		if !ok {
			continue
		}
		s := strings.TrimSpace(fmt.Sprint(v))
		if s == "" || s == "<nil>" || s == "null" {
			continue
		}
		val := s
		if kk.key == "type" || kk.key == "reason" || kk.key == "meaning" {
			val = cosHumanInferredValue(s)
		}
		if val == "" {
			continue
		}
		parts = append(parts, kk.label+"："+val)
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, " · ")
}

func cosCompactJSON(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	s := string(raw)
	if len([]rune(s)) > 1200 {
		s = string([]rune(s)[:1200]) + "…"
	}
	return s
}

type cospluginToolsState struct {
	tenant   string
	fetching bool
	loading  bool
	err      string
	plugins  []cosPluginToolPlugin
	selected string
	tab      string // discover | preview | skill
	busy     string
	// discover
	dDataURL    string
	dToken      string
	dSourcePath string
	dObjectType string
	dIDField    string
	dRes        *cosDiscoverFieldsResp
	dErr        string
	// preview
	pDataURL    string
	pToken      string
	pSourcePath string
	pRes        *cosPreviewAlignResp
	pErr        string
	// skill doc
	sRes *cosSkillDocResp
	sErr string
}

var cospluginToolsSt *cospluginToolsState

func cospluginToolsGetState() *cospluginToolsState {
	if cospluginToolsSt == nil {
		cospluginToolsSt = &cospluginToolsState{tab: "discover", dObjectType: "customer"}
	}
	return cospluginToolsSt
}

func (a *App) cospluginToolsEnsure(s *cosPanel) {
	st := cospluginToolsGetState()
	cur, _ := s.client.tenantInfo()
	if st.fetching || st.loading {
		return
	}
	if st.plugins != nil && st.tenant == cur && st.err == "" {
		return
	}
	a.cospluginToolsFetch(s)
}

func (a *App) cospluginToolsFetch(s *cosPanel) {
	st := cospluginToolsGetState()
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
		list, err := cosFetchRetry2(func() ([]cosPluginToolPlugin, error) { return s.client.cosPluginToolsListFor(cur) })
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.fetching, st.loading = false, false })
			return
		}
		a.cosMutateState(s, func() {
			st.fetching, st.loading = false, false
			if err != nil {
				st.tenant, st.err, st.plugins = cur, err.Error(), nil
				return
			}
			changed := st.tenant != cur
			st.tenant, st.plugins, st.err = cur, list, ""
			if changed {
				st.selected, st.busy, st.tab = "", "", "discover"
				st.dDataURL, st.dToken, st.dSourcePath, st.dIDField = "", "", "", ""
				st.dObjectType, st.pDataURL, st.pToken, st.pSourcePath = "customer", "", "", ""
				st.dRes, st.dErr, st.pRes, st.pErr, st.sRes, st.sErr = nil, "", nil, "", nil, ""
			}
			if st.selected == "" && len(list) > 0 {
				st.selected = list[0].ID
			}
		})
	}()
}

func (a *App) cosPluginToolDiscover(s *cosPanel) {
	st := cospluginToolsGetState()
	if st.busy != "" {
		return
	}
	st.dErr = ""
	if strings.TrimSpace(st.dDataURL) == "" {
		st.dErr = "请填写数据地址"
		return
	}
	obj := strings.TrimSpace(st.dObjectType)
	if obj == "" {
		obj = "customer"
	}
	body := map[string]any{
		"data_url": strings.TrimSpace(st.dDataURL), "token": st.dToken,
		"source_path": strings.TrimSpace(st.dSourcePath), "object_type": obj,
		"base_url": cosDefaultBaseURL(), "id_field": strings.TrimSpace(st.dIDField),
	}
	cur, _ := s.client.tenantInfo()
	st.busy = "discover"
	go func() {
		res, err := s.client.cosPluginDiscoverFieldsFor(cur, body)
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
				st.dErr, st.dRes = "字段发现失败："+err.Error(), nil
				return
			}
			st.dRes, st.dErr = res, ""
		})
	}()
}

func (a *App) cosPluginToolPreview(s *cosPanel) {
	st := cospluginToolsGetState()
	if st.busy != "" {
		return
	}
	st.pErr = ""
	if st.selected == "" {
		st.pErr = "请先选择插件"
		return
	}
	body := map[string]any{
		"data_url": strings.TrimSpace(st.pDataURL), "token": st.pToken,
		"source_url": cosDefaultBaseURL(), "source_path": strings.TrimSpace(st.pSourcePath),
	}
	cur, _ := s.client.tenantInfo()
	pid := st.selected
	st.busy = "preview"
	go func() {
		res, err := s.client.cosPluginPreviewAlignFor(cur, pid, body)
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
				st.pErr, st.pRes = "预览对齐失败："+err.Error(), nil
				return
			}
			st.pRes, st.pErr = res, ""
		})
	}()
}

func (a *App) cosPluginToolSkill(s *cosPanel) {
	st := cospluginToolsGetState()
	if st.busy != "" {
		return
	}
	st.sErr = ""
	if st.selected == "" {
		st.sErr = "请先选择插件"
		return
	}
	cur, _ := s.client.tenantInfo()
	pid := st.selected
	st.busy = "skill"
	go func() {
		res, err := s.client.cosPluginSkillDocFor(cur, pid)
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
				st.sErr, st.sRes = "读取 Skill 文档失败："+err.Error(), nil
				return
			}
			st.sRes, st.sErr = res, ""
		})
	}()
}

func (a *App) cospluginToolsContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cospluginToolsGetState()
	cur, _ := s.client.tenantInfo()
	if !st.fetching && (st.tenant != cur || (st.plugins == nil && st.err == "")) {
		a.cospluginToolsFetch(s)
	}
	if st.tenant == cur && st.err != "" {
		ui.Column(c).Children(func() {
			cosErrLine(c, p, st.err)
			ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
				ui.Button(c, "重试").Key(s.key("ptools-retry")).Shrink(0).OnClick(func() { a.cospluginToolsFetch(s) })
			})
		})
		return
	}
	if st.plugins == nil || st.tenant != cur {
		cosLoadingLine(c, p)
		return
	}
	canWrite := cosRoleCanManageConsole(s)
	ui.Column(c.Key("cos-plugin-tools")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Text(c, "插件工具 · 字段发现 / 预览对齐 / Skill 文档（均只读，不写入数据库；需所有者或运营操作）").
			FontSize(textSm).TextColor(p.MutedForeground).Margin(12, 12, 4, 6).MaxLines(1)
		if !canWrite {
			ui.Text(c, "当前角色只读：插件工具需要所有者或运营操作。").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 12, 4, 12).Wrap()
			return
		}
		// 插件选择
		ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Margin(0, 12, 2, 6).Children(func() {
			for _, pl := range st.plugins {
				label := pl.Name
				if label == "" {
					label = pl.ID
				}
				active := st.selected == pl.ID
				b := ui.ButtonBase(c.Key(s.key("ptools-plugin-"+pl.ID))).Shrink(0).Radius(999).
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
					st.pRes, st.pErr, st.sRes, st.sErr = nil, "", nil, ""
				}
			}
		})
		// tabs
		ui.Row(c).FillWidth().Shrink(0).Gap(6).Margin(0, 12, 2, 6).Children(func() {
			for _, tb := range []struct{ id, label string }{{"discover", "字段发现"}, {"preview", "预览对齐"}, {"skill", "Skill 文档"}} {
				active := st.tab == tb.id
				b := ui.ButtonBase(c.Key(s.key("ptools-tab-"+tb.id))).Shrink(0).Radius(999).
					Padding(3.25, 9.75).AlignItems(ui.Center).Label(tb.label)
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
				case "discover":
					a.cosPluginDiscoverView(c, s, p, st)
				case "preview":
					a.cosPluginPreviewView(c, s, p, st)
				case "skill":
					a.cosPluginSkillView(c, s, p, st)
				}
			})
		})
	})
}

func (a *App) cosPluginDiscoverView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cospluginToolsState) {
	ui.Text(c, "字段发现（只读预览，不写入数据库）").
		FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
	ui.TextInput(c.Key(s.key("pt-discover-url")), &st.dDataURL).FillWidth().Margin(4, 0, 0, 0).
		Placeholder("数据地址（必填；站内可填相对路径）")
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		ui.TextInput(c.Key(s.key("pt-discover-obj")), &st.dObjectType).Width(110).Placeholder("对象类型")
		ui.TextInput(c.Key(s.key("pt-discover-path")), &st.dSourcePath).Grow(1).MinWidth(0).Placeholder("数据路径（点分，可空）")
		ui.TextInput(c.Key(s.key("pt-discover-id")), &st.dIDField).Width(120).Placeholder("主键字段（可空）")
	})
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		ui.TextInput(c.Key(s.key("pt-discover-token")), &st.dToken).Grow(1).MinWidth(0).Placeholder("访问凭证（可空）")
		if st.busy == "discover" {
			ui.Text(c, "发现中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		} else {
			ui.Button(c, "开始发现").Key(s.key("pt-discover-run")).Shrink(0).OnClick(func() { a.cosPluginToolDiscover(s) })
		}
	})
	if st.dErr != "" {
		cosErrLine(c, p, st.dErr)
		return
	}
	if st.dRes == nil {
		return
	}
	r := st.dRes
	ui.Text(c, fmt.Sprintf("拉取 %d 行 · 识别 %d 个字段 · 建议映射 %d 个 · 未映射 %d 个", r.Rows, len(r.Fields), len(r.SuggestedMap), len(r.Unmapped))).
		FontSize(textXs).TextColor(p.Foreground).Margin(8, 0, 0, 0).Wrap()
	if r.Note != "" {
		s, _ := cosHumanDetailSummary(r.Note)
		ui.Text(c, "说明："+s).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	if idc := len(r.IDCheck) > 0; idc {
		s := cosHumanMapText(r.IDCheck)
		if s == "" || s == "暂无" {
			s = "详见技术详情"
		}
		ui.Text(c, "主键检查："+s).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	if len(r.SuggestedMap) > 0 {
		keys := make([]string, 0, len(r.SuggestedMap))
		for k := range r.SuggestedMap {
			keys = append(keys, k)
		}
		for i := 0; i < len(keys); i++ {
			for j := i + 1; j < len(keys); j++ {
				if keys[j] < keys[i] {
					keys[i], keys[j] = keys[j], keys[i]
				}
			}
		}
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, cosHumanDataFieldLabel(k)+" → "+cosHumanDataFieldLabel(r.SuggestedMap[k]))
		}
		ui.Text(c, "建议映射："+strings.Join(parts, "；")).FontSize(textXs).TextColor(p.Foreground).Margin(4, 0, 0, 0).Wrap()
	}
	for _, f := range r.Fields {
		line := cosHumanDataFieldLabel(f.Name)
		if f.Suggested != "" {
			line += " → " + cosHumanDataFieldLabel(f.Suggested)
			if f.Confidence != "" {
				conf := cosHumanTerm(f.Confidence)
				if conf == "" {
					conf = "已推断"
				}
				line += "（置信 " + conf + "）"
			}
		} else {
			line += "（未映射）"
		}
		if f.Sample != nil {
			sample := cosHumanSampleInline(f.Sample)
			if sample == "" {
				sample = "详见技术详情"
			}
			line += " · 样例：" + sample
		}
		if inf := cosInferredLine(f.Inferred); inf != "" {
			line += " · " + inf
		}
		ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	if len(r.Unmapped) > 0 {
		ui.Text(c, "未映射字段："+strings.Join(r.Unmapped, "、")).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
	}
	cosHumanTechFoldWithLabel(c, p, "pt-discover-raw", "查看技术详情", cosHumanJSON(r))
}

func (a *App) cosPluginPreviewView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cospluginToolsState) {
	ui.Text(c, "预览对齐 · 插件 "+st.selected+"（只读试读，不写入）").
		FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
	ui.TextInput(c.Key(s.key("pt-preview-url")), &st.pDataURL).FillWidth().Margin(4, 0, 0, 0).
		Placeholder("数据地址（可空；留空用插件已配置地址）")
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		ui.TextInput(c.Key(s.key("pt-preview-path")), &st.pSourcePath).Grow(1).MinWidth(0).Placeholder("数据路径（可空）")
		ui.TextInput(c.Key(s.key("pt-preview-token")), &st.pToken).Grow(1).MinWidth(0).Placeholder("访问凭证（可空，留空用已存凭据）")
		if st.busy == "preview" {
			ui.Text(c, "预览中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		} else {
			ui.Button(c, "预览对齐").Key(s.key("pt-preview-run")).Shrink(0).OnClick(func() { a.cosPluginToolPreview(s) })
		}
	})
	if st.pErr != "" {
		cosErrLine(c, p, st.pErr)
		return
	}
	if st.pRes == nil {
		return
	}
	r := st.pRes
	access := cosSourceAccessLabel(r.AccessMode)
	if access == "" {
		access = "未知接入方式"
	}
	ui.Text(c, fmt.Sprintf("只读：%s · 将同步：%s · 行数：%d · 接入方式：%s",
		cosHumanBool(r.ReadOnly), cosHumanBool(r.WillSync), r.Rows, access)).
		FontSize(textXs).TextColor(p.Foreground).Margin(8, 0, 0, 0).Wrap()
	if r.Note != "" {
		s, _ := cosHumanDetailSummary(r.Note)
		ui.Text(c, "说明："+s).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	if len(r.IDCheck) > 0 {
		s := cosHumanMapText(r.IDCheck)
		if s == "" || s == "暂无" {
			s = "详见技术详情"
		}
		ui.Text(c, "主键检查："+s).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	for _, m := range r.MappingPreview {
		line := "字段映射：" + cosHumanDataFieldLabel(m.Source) + " → " + cosHumanDataFieldLabel(m.Target)
		if m.Meaning != "" {
			s, _ := cosHumanDetailSummary(m.Meaning)
			line += "（" + s + "）"
		}
		if m.Unit != "" {
			line += " · 单位 " + cosHumanUnitLabel(m.Unit)
		}
		ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	if len(r.AlignmentReport) > 0 {
		s := cosHumanMapText(r.AlignmentReport)
		if s == "" || s == "暂无" {
			s = "详见技术详情"
		}
		ui.Text(c, "对齐报告："+s).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
	}
	if len(r.SampleRows) > 0 {
		sample := cosHumanSampleInline(r.SampleRows[0])
		if sample == "" {
			sample = "详见技术详情"
		}
		ui.Text(c, fmt.Sprintf("样例行 %d 行：%s", len(r.SampleRows), sample)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	cosHumanTechFoldWithLabel(c, p, "pt-preview-raw", "查看技术详情", cosHumanJSON(r))
}

func (a *App) cosPluginSkillView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cospluginToolsState) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, "Skill 文档 · 插件 "+st.selected).FontSize(textXs).FontWeight(600).
			TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
		if st.busy == "skill" {
			ui.Text(c, "加载中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		} else {
			ui.Button(c, "加载 Skill 文档").Key(s.key("pt-skill-run")).Shrink(0).OnClick(func() { a.cosPluginToolSkill(s) })
		}
	})
	if st.sErr != "" {
		cosErrLine(c, p, st.sErr)
		return
	}
	if st.sRes == nil {
		return
	}
	keys := make([]string, 0, len(st.sRes.ObjectCounts))
	for k := range st.sRes.ObjectCounts {
		keys = append(keys, k)
	}
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s %d", cosSourceObjectLabel(k), st.sRes.ObjectCounts[k]))
	}
	ui.Text(c, "对象计数："+strings.Join(parts, " · ")).FontSize(textXs).TextColor(p.Foreground).Margin(8, 0, 0, 0).Wrap()
	ui.Text(c, st.sRes.Markdown).FontSize(textXs).TextColor(p.Foreground).Margin(6, 0, 0, 0).Wrap().Selectable()
}
