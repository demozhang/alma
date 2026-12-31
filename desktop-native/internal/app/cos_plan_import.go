package app

// 排布 · 上传 Excel 只读预览（2026-12-31 P0）：
//   POST /v1/tenants/{t}/platform/plan/import-preview
//   JSON {filename, content_base64, task_date, upload_city, strict_no_skip, overwrite, force_overwrite, confirm_duplicates}
//
// 红线：只做平台 import-daily-plan 的 apply=false 预览；本页没有「确认导入/写平台」按钮。
// 平台预览不返回自动配车结果（没有落库任务，suggest_fill 无法预览），所以只展示固定说明，不编「预计配车数」。
// 权限：owner/ops（后端 require_card_writer 兜底）；viewer 只读不可点。

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	cosPlanImportMaxBytes = 8 << 20 // 解码后的文件 ≤8MB
	cosPlanImportTimeout  = 120 * time.Second
)

type cosPlanImportFileStats struct {
	Available      bool     `json:"available"`
	TotalRows      int      `json:"total_rows"`
	BlocksTotal    int      `json:"blocks_total"`
	MergedBlocks   int      `json:"merged_blocks"`
	DistinctPlates int      `json:"distinct_plates"`
	BlankPlateRows int      `json:"blank_plate_rows"`
	MissingColumns []string `json:"missing_columns"`
	Error          string   `json:"error"`
	Reason         string   `json:"reason"`
	Detail         string   `json:"detail"`
	ParseError     string   `json:"parse_error"`
}

type cosPlanImportAssignmentPreview struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason"`
}

type cosPlanImportPreviewResp struct {
	OK                bool                           `json:"ok"`
	Source            string                         `json:"source"`
	DryRun            bool                           `json:"dry_run"`
	Preview           map[string]any                 `json:"preview"`
	FileStats         cosPlanImportFileStats         `json:"file_stats"`
	AssignmentPreview cosPlanImportAssignmentPreview `json:"assignment_preview"`
}

type cosPlanImportState struct {
	tenant         string
	open           bool
	filename       string
	content        []byte
	taskDate       string
	uploadCity     string
	strictNoSkip   bool
	overwrite      bool
	forceOverwrite bool
	busy           bool
	err            string
	result         *cosPlanImportPreviewResp
}

var cosPlanImportSt *cosPlanImportState

func cosPlanImportGetState() *cosPlanImportState {
	if cosPlanImportSt == nil {
		cosPlanImportSt = &cosPlanImportState{strictNoSkip: true, overwrite: true, taskDate: cosOpsToday()}
	}
	return cosPlanImportSt
}

// cosPlanImportAllowedExt 仅接受 .xlsx / .xls / .xlsm（大小写不敏感）。
func cosPlanImportAllowedExt(name string) bool {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(name))) {
	case ".xlsx", ".xls", ".xlsm":
		return true
	}
	return false
}

// cosPlanImportAcceptFile 把一个真实文件字节收进待预览状态：格式、非空、≤8MB。
func cosPlanImportAcceptFile(st *cosPlanImportState, name string, b []byte) error {
	if st == nil {
		return fmt.Errorf("上传预览状态未就绪")
	}
	name = filepath.Base(strings.TrimSpace(name))
	if name == "" || name == "." {
		return fmt.Errorf("文件名无效")
	}
	if !cosPlanImportAllowedExt(name) {
		return fmt.Errorf("%s 不是支持的格式（仅 .xlsx / .xls / .xlsm）", name)
	}
	if len(b) == 0 {
		return fmt.Errorf("%s 是空文件，请重新选择", name)
	}
	if len(b) > cosPlanImportMaxBytes {
		return fmt.Errorf("%s 超过 8MB，请压缩后再试", name)
	}
	st.filename, st.content = name, b
	st.err, st.result = "", nil
	return nil
}

// cosPlanImportPayload 校验并构造后端 JSON 请求体（字段与计划文档 §3.1 一致）。
func cosPlanImportPayload(st *cosPlanImportState) (map[string]any, error) {
	if st == nil {
		return nil, fmt.Errorf("上传预览状态未就绪")
	}
	name := filepath.Base(strings.TrimSpace(st.filename))
	if name == "" || name == "." || st.content == nil {
		return nil, fmt.Errorf("请先选择 .xlsx / .xls / .xlsm 文件")
	}
	if !cosPlanImportAllowedExt(name) {
		return nil, fmt.Errorf("只支持 .xlsx / .xls / .xlsm 文件")
	}
	if len(st.content) == 0 {
		return nil, fmt.Errorf("文件为空，请重新选择")
	}
	if len(st.content) > cosPlanImportMaxBytes {
		return nil, fmt.Errorf("文件超过 8MB，请压缩后再试")
	}
	date := strings.TrimSpace(st.taskDate)
	if !cosDateIsValid(date) {
		return nil, fmt.Errorf("排布日期需 YYYY-MM-DD（有效日期）")
	}
	city := strings.TrimSpace(st.uploadCity)
	if city == "" {
		return nil, fmt.Errorf("请填写上传城市")
	}
	return map[string]any{
		"filename":           name,
		"content_base64":     base64.StdEncoding.EncodeToString(st.content),
		"task_date":          date,
		"upload_city":        city,
		"strict_no_skip":     st.strictNoSkip,
		"overwrite":          st.overwrite,
		"force_overwrite":    st.forceOverwrite,
		"confirm_duplicates": false,
	}, nil
}

func (c *cosClient) cosPlanImportPreviewFor(tenant string, body map[string]any) (*cosPlanImportPreviewResp, error) {
	var out cosPlanImportPreviewResp
	if err := c.cosPluginPostJSONFor(tenant, "/platform/plan/import-preview", body, &out, cosPlanImportTimeout); err != nil {
		return nil, err
	}
	return &out, nil
}

// cosPlanImportPickFile 选择 Excel（mygo.Dialog.Open；web 端走浏览器文件选择器）。
func (a *App) cosPlanImportPickFile(s *cosPanel) {
	st := cosPlanImportGetState()
	if st.busy {
		return
	}
	if a.win == nil {
		st.err = "文件选择不可用：窗口未就绪"
		return
	}
	win := a.win
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: win,
			Filters: []mygo.FileFilter{{
				Name:       "Excel",
				Extensions: []string{"xlsx", "xls", "xlsm"},
			}},
		})
		if err != nil {
			a.cosMutateState(s, func() { st.err = "选择文件失败：" + err.Error() })
			return
		}
		if len(paths) == 0 {
			return
		}
		path := paths[0]
		name := filepath.Base(path)
		if !cosPlanImportAllowedExt(name) {
			a.cosMutateState(s, func() {
				st.err = name + " 不是支持的格式（仅 .xlsx / .xls / .xlsm）"
			})
			return
		}
		if info, serr := os.Stat(path); serr == nil && info.Size() > cosPlanImportMaxBytes {
			a.cosMutateState(s, func() { st.err = name + " 超过 8MB，请压缩后再试" })
			return
		}
		b, rerr := os.ReadFile(path)
		if rerr != nil {
			a.cosMutateState(s, func() { st.err = "读取文件失败：" + name })
			return
		}
		a.cosMutateState(s, func() {
			if aerr := cosPlanImportAcceptFile(st, name, b); aerr != nil {
				st.err = aerr.Error()
			}
		})
	}()
}

func (a *App) cosPlanImportSubmit(s *cosPanel) {
	st := cosPlanImportGetState()
	if st.busy || s == nil || s.client == nil {
		return
	}
	body, err := cosPlanImportPayload(st)
	if err != nil {
		st.err, st.result = err.Error(), nil
		return
	}
	cur, _ := s.client.tenantInfo()
	if strings.TrimSpace(cur) == "" {
		st.err, st.result = "未登录或没有可用租户", nil
		return
	}
	st.busy, st.err, st.result = true, "", nil
	go func() {
		res, err := s.client.cosPlanImportPreviewFor(cur, body)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busy = false })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = false
			if now, _ := s.client.tenantInfo(); now != cur {
				return // 租户守卫：切走后旧结果不回写
			}
			if err != nil {
				st.err = "Excel 预览失败：" + err.Error()
				return
			}
			if res == nil {
				st.err = "Excel 预览失败：接口未返回内容"
				return
			}
			st.result = res
			if !res.OK {
				st.err = "Excel 预览未返回 ok=true，请核对平台返回"
			}
		})
	}()
}

// ---- 预览渲染辅助（测试靶）----

func cosPlanImportPreviewInt(pv map[string]any, keys ...string) (int, bool) {
	for _, k := range keys {
		v, ok := pv[k]
		if !ok || v == nil {
			continue
		}
		if n, ok := cosPlanImportRawInt(v); ok {
			return n, true
		}
	}
	return 0, false
}

func cosPlanImportRawInt(v any) (int, bool) {
	switch x := v.(type) {
	case float64:
		return int(x), true
	case float32:
		return int(x), true
	case int:
		return x, true
	case int64:
		return int(x), true
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return int(n), true
		}
	case string:
		var n int
		if _, err := fmt.Sscanf(strings.TrimSpace(x), "%d", &n); err == nil {
			return n, true
		}
	}
	return 0, false
}

func cosPlanImportItemText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	case map[string]any:
		if s := cosHumanMapText(x); s != "" && s != "暂无" {
			return s
		}
		if b, err := json.Marshal(x); err == nil {
			return string(b)
		}
		return fmt.Sprint(x)
	default:
		if b, err := json.Marshal(v); err == nil {
			return string(b)
		}
		return fmt.Sprint(v)
	}
}

func cosPlanImportAnySlice(v any) ([]string, bool) {
	switch x := v.(type) {
	case nil:
		return nil, false
	case []any:
		out := make([]string, 0, len(x))
		for _, it := range x {
			if s := cosPlanImportItemText(it); s != "" {
				out = append(out, s)
			}
		}
		return out, true
	case []string:
		return x, true
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return nil, true
		}
		return []string{s}, true
	case map[string]any:
		return []string{cosPlanImportItemText(x)}, true
	default:
		return []string{cosPlanImportItemText(x)}, true
	}
}

func cosPlanImportFileStatsReason(fs cosPlanImportFileStats) string {
	for _, s := range []string{fs.Error, fs.Reason, fs.Detail, fs.ParseError} {
		if v := strings.TrimSpace(s); v != "" {
			return v
		}
	}
	return "未返回失败原因"
}

// ---- 视图 ----

// cosPlanImportEntry 排布页顶部入口（仅 owner/ops；viewer 只读提示）。
func (a *App) cosPlanImportEntry(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if !cosRoleCanWriteCard(s) {
		ui.Text(c, "当前角色只读：上传 Excel 预览仅负责人或运营可用。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 6).Wrap()
		return
	}
	st := cosPlanImportGetState()
	label := "上传 Excel 预览"
	if st.open {
		label = "收起 Excel 预览"
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(0, 0, 8, 0).Children(func() {
		if mgBtn(c.Key(s.key("plan-import-toggle")), p, btnOpt{V: btnOutlineSm, Label: label}).Shrink(0).Clicked() {
			st.open = !st.open
		}
		ui.Text(c, "只读预览平台将做的改动，不会写入平台").
			FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
	})
	if st.open {
		a.cosPlanImportSection(c, s, p)
	}
}

func (a *App) cosPlanImportSection(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if !cosRoleCanWriteCard(s) {
		return
	}
	st := cosPlanImportGetState()
	cur, _ := s.client.tenantInfo()
	if st.tenant != cur {
		st.tenant = cur
		st.filename, st.content, st.err, st.result = "", nil, "", nil
		st.busy = false
		if !cosDateIsValid(st.taskDate) {
			st.taskDate = cosOpsToday()
		}
	}
	a.cosBriefCard(c.Key("cos-plan-import"), p, func() {
		// 面板头：标题 + 只读徽标 + 简短说明；只读边界只说一遍。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "上传 Excel 预览").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).Wrap()
			g2Badge(c, "只读预览", p.MutedForeground, p.Muted.Alpha(0.5), p.Border)
		})
		ui.Text(c, "先看清平台会怎么改与文件本身，确认前不会写入平台。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
		ui.Text(c, "仅预览，未写入平台；确认导入并生成任务后，才可由平台做配车预览（本页不提供导入/写平台按钮）。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		ui.Text(c, "支持 .xlsx / .xls / .xlsm，单文件 ≤8MB。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		// 文件选择行
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(8, 0, 0, 0).Children(func() {
			if st.filename != "" {
				ui.Text(c, fmt.Sprintf("已选：%s（%s）", st.filename, cosWBFormatBytes(len(st.content)))).
					FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
			} else {
				ui.Text(c, "未选择文件").FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
			}
			if mgBtn(c.Key(s.key("plan-import-pick")), p, btnOpt{V: btnOutlineSm, Label: "选择文件", Disabled: st.busy}).Shrink(0).Clicked() {
				a.cosPlanImportPickFile(s)
			}
		})
		// 日期 / 城市：带可见标签；placeholder 只留格式与必填。
		ui.Row(c).FillWidth().AlignItems(ui.End).Gap(8).Margin(8, 0, 0, 0).Children(func() {
			ui.Column(c).Width(132).Shrink(0).Children(func() {
				ui.Text(c, "排布日期").FontSize(textXs).FontWeight(500).TextColor(p.MutedForeground)
				ui.TextInput(c.Key(s.key("plan-import-date")), &st.taskDate).FillWidth().Margin(2, 0, 0, 0).
					Placeholder("YYYY-MM-DD").Disabled(st.busy)
			})
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, "上传城市").FontSize(textXs).FontWeight(500).TextColor(p.MutedForeground)
				ui.TextInput(c.Key(s.key("plan-import-city")), &st.uploadCity).FillWidth().Margin(2, 0, 0, 0).
					Placeholder("必填").Disabled(st.busy)
			})
		})
		// 严格模式 / 覆盖重传 / 强制覆盖（原键与默认值不变）
		ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(12).Margin(9, 0, 0, 0).Children(func() {
			if sCheckbox(c.Key(s.key("plan-import-strict")), p, "严格模式", st.strictNoSkip, st.busy) && !st.busy {
				st.strictNoSkip = !st.strictNoSkip
				st.result = nil
			}
			if sCheckbox(c.Key(s.key("plan-import-overwrite")), p, "覆盖重传", st.overwrite, st.busy) && !st.busy {
				st.overwrite = !st.overwrite
				st.result = nil
			}
			if sCheckbox(c.Key(s.key("plan-import-force")), p, "强制覆盖", st.forceOverwrite, st.busy) && !st.busy {
				st.forceOverwrite = !st.forceOverwrite
				st.result = nil
			}
		})
		// 只读预览提交（没有确认导入/写平台按钮）
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(10, 0, 0, 0).Children(func() {
			submitLabel := "开始预览"
			if st.busy {
				submitLabel = "预览中…"
			}
			if mgBtn(c.Key(s.key("plan-import-submit")), p, btnOpt{V: btnPrimary, Label: submitLabel, Disabled: st.busy, Spin: st.busy}).Shrink(0).Clicked() && !st.busy {
				a.cosPlanImportSubmit(s)
			}
			ui.Text(c, "只读，不写平台").FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
		})
		// 校验/请求错误：保留 st.err 原文，块状呈现。
		if st.err != "" {
			ui.Column(c).FillWidth().Margin(8, 0, 0, 0).Padding(8, 10).Radius(radiusSm).
				Border(1, p.Destructive.Alpha(0.35)).Background(p.Destructive.Alpha(0.06)).Children(func() {
				ui.Text(c, "预览未完成").FontSize(textXs).FontWeight(600).TextColor(p.Destructive)
				ui.Text(c, st.err).FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
			})
		}
		if st.result != nil {
			a.cosPlanImportResultView(c, s, p, st.result)
		}
	})
}

type cosPlanImportCountDef struct {
	label string
	keys  []string
}

// 平台预览计数：只在平台真实返回时展示；缺字段单独列明，不填 0。
var cosPlanImportCountDefs = []cosPlanImportCountDef{
	{"将新增", []string{"created_tasks", "created"}},
	{"新路线", []string{"new_routes"}},
	{"更新", []string{"reused_updated", "updated"}},
	{"保持", []string{"reused_kept", "kept"}},
	{"移除", []string{"removed_trashed", "removed"}},
	{"跳过", []string{"skipped_count", "skipped"}},
	{"已取消未复活", []string{"skipped_cancelled"}},
	{"平台总行", []string{"total_rows"}},
}

// cosPlanImportListData 解析平台明细字段：可能是逐条列表，也可能只有数字计数。
func cosPlanImportListData(pv map[string]any, key string) (items []string, count int, numeric bool) {
	raw, ok := pv[key]
	if !ok || raw == nil {
		return nil, 0, false
	}
	if n, isNum := cosPlanImportRawInt(raw); isNum {
		return nil, n, true
	}
	if list, isList := cosPlanImportAnySlice(raw); isList {
		return list, 0, false
	}
	return nil, 0, false
}

// cosPlanImportMetricRows 两列对齐的小指标行（复用 cosMetricRow，空色=默认前景色）。
func cosPlanImportMetricRows(c *ui.Context, p *theme.Palette, rows [][2]string) {
	if len(rows) == 0 {
		return
	}
	half := (len(rows) + 1) / 2
	ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(16).Margin(4, 0, 0, 0).Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			for i := 0; i < half; i++ {
				cosMetricRow(c, p, rows[i][0], rows[i][1], ui.Color{})
			}
		})
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			for i := half; i < len(rows); i++ {
				cosMetricRow(c, p, rows[i][0], rows[i][1], ui.Color{})
			}
		})
	})
}

// cosPlanImportTechInfo 折叠区原始技术信息：保留后端 reason、闸门与来源/开关，默认不展示。
func cosPlanImportTechInfo(res *cosPlanImportPreviewResp) string {
	lines := make([]string, 0, 7)
	lines = append(lines, "平台固定：apply=false · import-daily-plan 只读预览；suggest_fill 导入预览不执行")
	lines = append(lines, fmt.Sprintf("assignment_preview.available=%v", res.AssignmentPreview.Available))
	if reason := strings.TrimSpace(res.AssignmentPreview.Reason); reason != "" {
		lines = append(lines, "assignment_preview.reason："+reason)
	}
	if raw, ok := res.Preview["fake_plan_gate"]; ok && raw != nil {
		gate := strings.TrimSpace(cosPlanImportItemText(raw))
		if gate == "" || gate == "{}" || gate == "暂无" {
			gate = "无"
		}
		lines = append(lines, "平台闸门提示："+gate)
	}
	meta := make([]string, 0, 3)
	if res.Source != "" {
		meta = append(meta, "来源 "+res.Source)
	}
	meta = append(meta, fmt.Sprintf("dry_run=%v", res.DryRun), fmt.Sprintf("ok=%v", res.OK))
	lines = append(lines, strings.Join(meta, " · "))
	if len(res.Preview) > 0 {
		lines = append(lines, "preview 原始返回：\n"+cosHumanJSON(res.Preview))
	}
	return strings.Join(lines, "\n")
}

func (a *App) cosPlanImportResultView(c *ui.Context, s *cosPanel, p *theme.Palette, res *cosPlanImportPreviewResp) {
	ui.Column(c.Key("cos-plan-import-result")).FillWidth().Margin(10, 0, 0, 0).Padding(10).
		Radius(radiusSm).Border(1, p.Border.Alpha(0.85)).Background(p.Muted.Alpha(0.12)).Children(func() {
		ui.Text(c, "平台预览结果（只读）").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Wrap()
		pv := res.Preview
		// 改动计数：只用平台真实返回的字段；缺失的列出来，不补 0。
		if len(pv) == 0 {
			ui.Text(c, "平台未返回 preview 预览计数（不显示 0 假数据）。").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		} else {
			rows := make([][2]string, 0, len(cosPlanImportCountDefs))
			missing := make([]string, 0, len(cosPlanImportCountDefs))
			for _, def := range cosPlanImportCountDefs {
				if n, ok := cosPlanImportPreviewInt(pv, def.keys...); ok {
					rows = append(rows, [2]string{def.label, fmt.Sprintf("%d", n)})
				} else {
					missing = append(missing, def.label)
				}
			}
			if len(rows) > 0 {
				cosPlanImportMetricRows(c, p, rows)
			} else {
				ui.Text(c, "平台预览未返回可识别的计数项。").FontSize(textXs).
					TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
			}
			if len(missing) > 0 {
				ui.Text(c, "平台未返回："+strings.Join(missing, "、")+"（不填 0）").
					FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
			}
		}
		// confirm_required：平台要求二次确认时如实提示，但不提供确认/落库按钮。
		if cr, ok := pv["confirm_required"].(bool); ok && cr {
			ui.Column(c).FillWidth().Margin(7, 0, 0, 0).Padding(7, 9).Radius(radiusSm).
				Border(1, cvIndAmber(p).Alpha(0.35)).Background(cvIndAmber(p).Alpha(0.06)).Children(func() {
				ui.Text(c, "平台要求二次确认（涉及取消/改站）；本轮只读预览未执行落库。").
					FontSize(textXs).TextColor(cvIndAmber(p)).Wrap()
			})
		}
		// 警告 / 重复行 / 跳过明细：只在平台报告时成组展示。
		warnCount, hasWarnCount := cosPlanImportPreviewInt(pv, "warning_count")
		warnItems, warnNumeric, hasWarnNumeric := cosPlanImportListData(pv, "warnings")
		dupItems, dupNumeric, hasDupNumeric := cosPlanImportListData(pv, "duplicate_row_warnings")
		skipItems, skipNumeric, hasSkipNumeric := cosPlanImportListData(pv, "skipped_rows")
		skipCount, hasSkipCount := cosPlanImportPreviewInt(pv, "skipped_count", "skipped")
		warnReported := (hasWarnCount && warnCount > 0) || len(warnItems) > 0 || (hasWarnNumeric && warnNumeric > 0)
		dupReported := len(dupItems) > 0 || (hasDupNumeric && dupNumeric > 0)
		skipReported := len(skipItems) > 0 || (hasSkipNumeric && skipNumeric > 0) || (hasSkipCount && skipCount > 0)
		if hasWarnCount && warnCount > 0 {
			line := fmt.Sprintf("平台警告 %d 条", warnCount)
			if len(warnItems) == 0 {
				line += "（平台未返回逐条明细）"
			}
			ui.Text(c, line).FontSize(textXs).TextColor(cvIndAmber(p)).Margin(7, 0, 0, 0).Wrap()
		}
		if hasWarnNumeric && warnNumeric > 0 && !(hasWarnCount && warnCount == warnNumeric) {
			ui.Text(c, fmt.Sprintf("警告：%d 条（未返回逐条明细）", warnNumeric)).
				FontSize(textXs).TextColor(cvIndAmber(p)).Margin(5, 0, 0, 0).Wrap()
		}
		if len(warnItems) > 0 {
			ui.Text(c, fmt.Sprintf("警告（%d）", len(warnItems))).FontSize(textXs).FontWeight(600).
				TextColor(cvIndAmber(p)).Margin(7, 0, 0, 0).Wrap()
			for _, it := range warnItems {
				ui.Text(c, "· "+it).FontSize(textXs).TextColor(cvIndAmber(p)).Margin(1, 0, 0, 0).Wrap()
			}
		}
		if len(dupItems) > 0 {
			ui.Text(c, fmt.Sprintf("重复行警告（%d）", len(dupItems))).FontSize(textXs).FontWeight(600).
				TextColor(cvIndAmber(p)).Margin(7, 0, 0, 0).Wrap()
			for _, it := range dupItems {
				ui.Text(c, "· "+it).FontSize(textXs).TextColor(cvIndAmber(p)).Margin(1, 0, 0, 0).Wrap()
			}
		} else if hasDupNumeric && dupNumeric > 0 {
			ui.Text(c, fmt.Sprintf("重复行警告：%d 条（未返回逐条明细）", dupNumeric)).
				FontSize(textXs).TextColor(cvIndAmber(p)).Margin(7, 0, 0, 0).Wrap()
		}
		if len(skipItems) > 0 {
			ui.Text(c, fmt.Sprintf("跳过明细（%d）", len(skipItems))).FontSize(textXs).FontWeight(600).
				TextColor(p.Foreground).Margin(7, 0, 0, 0).Wrap()
			for _, it := range skipItems {
				ui.Text(c, "· "+it).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).Wrap()
			}
		} else if hasSkipNumeric && skipNumeric > 0 {
			ui.Text(c, fmt.Sprintf("跳过明细：%d 条（未返回逐条明细）", skipNumeric)).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(7, 0, 0, 0).Wrap()
		} else if hasSkipCount && skipCount > 0 {
			ui.Text(c, "跳过明细未返回（平台仅返回跳过计数）。").FontSize(textXs).
				TextColor(p.MutedForeground).Margin(7, 0, 0, 0).Wrap()
		}
		if !warnReported && !dupReported && !skipReported {
			ui.Text(c, "平台未报告警告、重复行或跳过").FontSize(textXs).
				TextColor(p.MutedForeground).Margin(7, 0, 0, 0).Wrap()
		}
		// 文件统计（本机只读解析）
		fs := res.FileStats
		ui.Text(c, "文件统计（本机只读解析）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).
			Margin(10, 0, 0, 0).Wrap()
		if !fs.Available {
			ui.Text(c, "文件统计不可用："+cosPlanImportFileStatsReason(fs)).FontSize(textXs).
				TextColor(cvIndAmber(p)).Margin(3, 0, 0, 0).Wrap()
		} else {
			cosPlanImportMetricRows(c, p, [][2]string{
				{"总行", fmt.Sprintf("%d", fs.TotalRows)},
				{"合并块", fmt.Sprintf("%d", fs.MergedBlocks)},
				{"总块", fmt.Sprintf("%d", fs.BlocksTotal)},
				{"车辆数", fmt.Sprintf("%d", fs.DistinctPlates)},
				{"空车牌待派行", fmt.Sprintf("%d", fs.BlankPlateRows)},
			})
			if len(fs.MissingColumns) > 0 {
				ui.Text(c, "缺列："+strings.Join(fs.MissingColumns, "、")).FontSize(textXs).
					TextColor(cvIndAmber(p)).Margin(4, 0, 0, 0).Wrap()
			} else {
				ui.Text(c, "列齐全").FontSize(textXs).TextColor(cosIndGreen(p)).Margin(4, 0, 0, 0).Wrap()
			}
		}
		// 只读边界与配车说明：人话在前，原始 reason/技术字段收进折叠。
		if res.AssignmentPreview.Available {
			ui.Text(c, "配车预览：平台返回可用；本页只读展示现有字段，不提供落库/写平台按钮。").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(8, 0, 0, 0).Wrap()
		} else {
			ui.Text(c, "配车预览：当前只读导入预览不生成任务，也没有平台配车结果；确认导入并生成任务后才由平台做配车预览。").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(8, 0, 0, 0).Wrap()
		}
		cosHumanTechFoldWithLabel(c, p, s.key("plan-import-tech"), "查看技术信息", cosPlanImportTechInfo(res))
	})
}
