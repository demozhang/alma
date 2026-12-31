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
		ui.Text(c, "当前角色只读：上传 Excel 预览需 owner/ops（card writer）。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 6).Wrap()
		return
	}
	st := cosPlanImportGetState()
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(0, 0, 6, 0).Children(func() {
		label := "上传 Excel 预览"
		if st.open {
			label = "收起 Excel 预览"
		}
		ui.Button(c, label).Key(s.key("plan-import-toggle")).Shrink(0).
			OnClick(func() { st.open = !st.open })
		ui.Text(c, "仅预览，未写平台；预计配车需确认导入后由平台 suggest_fill 预览").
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
	ui.Column(c.Key("cos-plan-import")).FillWidth().Padding(10).Margin(0, 0, 8, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Text(c, "上传 Excel 预览（只读）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground)
		ui.Text(c, "仅预览，未写平台；预计配车需确认导入后由平台 suggest_fill 预览").
			FontSize(textXs).TextColor(cvIndAmber(p)).Margin(3, 0, 0, 0).Wrap()
		ui.Text(c, "支持 .xlsx / .xls / .xlsm，单文件 ≤8MB；平台固定 apply=false，只做 import-daily-plan 预览。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		// 文件选择
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
			if st.filename != "" {
				ui.Text(c, fmt.Sprintf("已选：%s（%s）", st.filename, cosWBFormatBytes(len(st.content)))).
					FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
			} else {
				ui.Text(c, "未选择文件").FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0)
			}
			ui.Button(c, "选择文件").Key(s.key("plan-import-pick")).Shrink(0).Disabled(st.busy).
				OnClick(func() { a.cosPlanImportPickFile(s) })
		})
		// 日期 / 城市
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("plan-import-date")), &st.taskDate).Width(130).
				Placeholder("排布日期 YYYY-MM-DD").Disabled(st.busy)
			ui.TextInput(c.Key(s.key("plan-import-city")), &st.uploadCity).Grow(1).MinWidth(0).
				Placeholder("上传城市（必填）").Disabled(st.busy)
		})
		// 严格模式 / 覆盖重传 / 强制覆盖
		ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(10).Margin(6, 0, 0, 0).Children(func() {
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
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(7, 0, 0, 0).Children(func() {
			if st.busy {
				ui.Text(c, "预览中…").FontSize(textXs).TextColor(p.MutedForeground)
			} else {
				ui.Button(c, "开始预览").Key(s.key("plan-import-submit")).Shrink(0).
					OnClick(func() { a.cosPlanImportSubmit(s) })
				ui.Text(c, "仅预览，不写平台").FontSize(textXs).TextColor(p.MutedForeground)
			}
		})
		if st.err != "" {
			ui.Text(c, st.err).FontSize(textXs).TextColor(p.Destructive).Margin(4, 0, 0, 0).Wrap()
		}
		if st.result != nil {
			a.cosPlanImportResultView(c, p, st.result)
		}
	})
}

func (a *App) cosPlanImportResultView(c *ui.Context, p *theme.Palette, res *cosPlanImportPreviewResp) {
	ui.Column(c.Key("cos-plan-import-result")).FillWidth().Margin(8, 0, 0, 0).Children(func() {
		ui.Text(c, "平台预览结果（只读）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground)
		pv := res.Preview
		if len(pv) == 0 {
			ui.Text(c, "平台未返回 preview 预览计数（不显示 0 假数据）。").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
		} else {
			parts := make([]string, 0, 9)
			add := func(label string, keys ...string) {
				if n, ok := cosPlanImportPreviewInt(pv, keys...); ok {
					parts = append(parts, fmt.Sprintf("%s %d", label, n))
				}
			}
			add("将新增", "created_tasks", "created")
			add("新路线", "new_routes")
			add("更新", "reused_updated", "updated")
			add("保持", "reused_kept", "kept")
			add("移除", "removed_trashed", "removed")
			add("跳过", "skipped_count", "skipped")
			add("已取消未复活", "skipped_cancelled")
			add("平台总行", "total_rows")
			if len(parts) > 0 {
				ui.Text(c, strings.Join(parts, " · ")).FontSize(textXs).TextColor(p.Foreground).
					Margin(3, 0, 0, 0).Wrap()
			} else {
				ui.Text(c, "平台预览未返回可识别的计数项。").FontSize(textXs).
					TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
			}
			// 平台只读预览的警告计数；平台返回 confirm_required 时如实提示，但不提供落库令牌/按钮。
			if n, ok := cosPlanImportPreviewInt(pv, "warning_count"); ok {
				ui.Text(c, fmt.Sprintf("平台警告 %d 条", n)).FontSize(textXs).
					TextColor(cvIndAmber(p)).Margin(3, 0, 0, 0).Wrap()
			}
			if cr, ok := pv["confirm_required"].(bool); ok && cr {
				ui.Text(c, "平台要求二次确认（涉及取消/改站）；本轮只读预览未执行落库。").
					FontSize(textXs).TextColor(cvIndAmber(p)).Margin(3, 0, 0, 0).Wrap()
			}
			// 警告
			if raw, ok := pv["warnings"]; ok && raw != nil {
				if n, isNum := cosPlanImportRawInt(raw); isNum {
					ui.Text(c, fmt.Sprintf("警告：%d 条（未返回逐条明细）", n)).FontSize(textXs).
						TextColor(cvIndAmber(p)).Margin(3, 0, 0, 0).Wrap()
				} else if items, isList := cosPlanImportAnySlice(raw); isList {
					if len(items) == 0 {
						ui.Text(c, "警告：无").FontSize(textXs).TextColor(p.MutedForeground).
							Margin(3, 0, 0, 0).Wrap()
					} else {
						ui.Text(c, fmt.Sprintf("警告（%d）", len(items))).FontSize(textXs).FontWeight(600).
							TextColor(cvIndAmber(p)).Margin(5, 0, 0, 0)
						for _, it := range items {
							ui.Text(c, "· "+it).FontSize(textXs).TextColor(cvIndAmber(p)).Wrap()
						}
					}
				}
			}
			// 重复行
			if raw, ok := pv["duplicate_row_warnings"]; ok && raw != nil {
				if items, isList := cosPlanImportAnySlice(raw); isList {
					if len(items) == 0 {
						ui.Text(c, "重复行警告：无").FontSize(textXs).TextColor(p.MutedForeground).
							Margin(3, 0, 0, 0).Wrap()
					} else {
						ui.Text(c, fmt.Sprintf("重复行警告（%d）", len(items))).FontSize(textXs).
							FontWeight(600).TextColor(cvIndAmber(p)).Margin(5, 0, 0, 0)
						for _, it := range items {
							ui.Text(c, "· "+it).FontSize(textXs).TextColor(cvIndAmber(p)).Wrap()
						}
					}
				}
			}
			// 跳过明细
			if raw, ok := pv["skipped_rows"]; ok && raw != nil {
				if items, isList := cosPlanImportAnySlice(raw); isList {
					if len(items) == 0 {
						ui.Text(c, "跳过明细：无").FontSize(textXs).TextColor(p.MutedForeground).
							Margin(3, 0, 0, 0).Wrap()
					} else {
						ui.Text(c, fmt.Sprintf("跳过明细（%d）", len(items))).FontSize(textXs).
							FontWeight(600).TextColor(p.Foreground).Margin(5, 0, 0, 0)
						for _, it := range items {
							ui.Text(c, "· "+it).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
						}
					}
				}
			}
			// 平台闸门提示
			if raw, ok := pv["fake_plan_gate"]; ok && raw != nil {
				gate := cosPlanImportItemText(raw)
				if gate == "" || gate == "{}" || gate == "暂无" {
					gate = "无"
				}
				ui.Text(c, "平台闸门提示："+gate).FontSize(textXs).TextColor(p.MutedForeground).
					Margin(3, 0, 0, 0).Wrap()
			}
		}
		// 文件统计（本机只读解析）
		fs := res.FileStats
		ui.Text(c, "文件统计（本机只读解析）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).
			Margin(7, 0, 0, 0)
		if !fs.Available {
			ui.Text(c, "文件统计不可用："+cosPlanImportFileStatsReason(fs)).FontSize(textXs).
				TextColor(cvIndAmber(p)).Margin(2, 0, 0, 0).Wrap()
		} else {
			ui.Text(c, fmt.Sprintf("总行 %d · 合并块 %d（总块 %d） · 车辆数 %d · 空车牌待派行 %d",
				fs.TotalRows, fs.MergedBlocks, fs.BlocksTotal, fs.DistinctPlates, fs.BlankPlateRows)).
				FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
			if len(fs.MissingColumns) > 0 {
				ui.Text(c, "缺列："+strings.Join(fs.MissingColumns, "、")).FontSize(textXs).
					TextColor(cvIndAmber(p)).Margin(2, 0, 0, 0).Wrap()
			} else {
				ui.Text(c, "缺列：无").FontSize(textXs).TextColor(p.MutedForeground).
					Margin(2, 0, 0, 0).Wrap()
			}
		}
		// 明确只读边界 + 配车预览需后续确认导入（不编预计配车数）
		ui.Text(c, "仅预览，未写平台；预计配车需确认导入后由平台 suggest_fill 预览").
			FontSize(textXs).TextColor(cvIndAmber(p)).Margin(7, 0, 0, 0).Wrap()
		if reason := strings.TrimSpace(res.AssignmentPreview.Reason); reason != "" {
			ui.Text(c, "配车预览说明："+reason).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(2, 0, 0, 0).Wrap()
		}
		meta := make([]string, 0, 3)
		if res.Source != "" {
			meta = append(meta, "来源 "+res.Source)
		}
		if res.DryRun {
			meta = append(meta, "dry_run=true")
		}
		if res.OK {
			meta = append(meta, "ok=true")
		}
		if len(meta) > 0 {
			ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(2, 0, 0, 0).Wrap()
		}
	})
}
