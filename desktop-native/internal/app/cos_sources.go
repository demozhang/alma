package app

// 数据源与同步状态（原生页，2026-12-29 统一 Web 页面切片 #2；页内写操作
// 走 cos_sources_write.go / cos_sources_config.go / cos_sources_wl.go）。
//
// 数据源页接口（列表/状态只读；写操作走 cos_sources_write.go / cos_sources_config.go / cos_sources_wl.go）：
//   GET /v1/tenants/{t}/app-plugins                         → 插件清单
//   GET /v1/tenants/{t}/app-plugins/{id}/status             → 发布/新鲜/对账/认证/自动同步
//   GET /v1/tenants/{t}/app-plugins/{id}/sync-state         → 各对象最近同步/完整扫描/不完整原因
//   GET /v1/tenants/{t}/app-plugins/{id}/batches?limit=5    → 最近同步批次 + 对齐报告
//   GET /v1/tenants/{t}/ops/health                          → 最近 24h 调度运行健康
//
// 2026-12-29 P0-④：本页已原生化认证探测/手动同步/插件配置与凭据/能力版本/Work Ledger 模式；
// config 仅原样回传不展示，GET 出现脱敏 *** 时禁止保存（防破坏原值）。

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecSources = "sources"

// ---- 接口模型（按本地 8010 实测响应字段）----

type cosDataPlugin struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Icon        string `json:"icon"`
	Description string `json:"description"`
	PluginType  string `json:"plugin_type"`
	AccessMode  string `json:"access_mode"`
	Status      string `json:"status"`
	DataURL     string `json:"data_url"`
	ActionsURL  string `json:"actions_url"`
	UpdatedAt   string `json:"updated_at"`
	// 注意：不解析 config（可能含 engine_token/secret）；编辑配置时按需单独拉取并仅在编辑态持有。
}

type cosDataSourceAuth struct {
	Known    bool   `json:"known"`
	OK       *bool  `json:"ok"`
	Detail   string `json:"detail"`
	ProbedAt string `json:"probed_at"`
}

type cosDataAutoSync struct {
	Enabled         bool `json:"enabled"`
	IntervalSeconds int  `json:"interval_seconds"`
}

type cosDataPluginStatus struct {
	PluginID                string            `json:"plugin_id"`
	Published               bool              `json:"published"`
	DataFresh               bool              `json:"data_fresh"`
	Reconciled              bool              `json:"reconciled"`
	Auth                    cosDataSourceAuth `json:"auth"`
	LastSyncAt              string            `json:"last_sync_at"`
	LastCompleteScanAt      string            `json:"last_complete_scan_at"`
	CompleteWatermarkFrozen bool              `json:"complete_watermark_frozen"`
	DataFreshWindowHours    int               `json:"data_fresh_window_hours"`
	AutoSync                *cosDataAutoSync  `json:"auto_sync"`
}

type cosDataSyncObject struct {
	ObjectType         string `json:"object_type"`
	LastSyncAt         string `json:"last_sync_at"`
	LastCompleteScanAt string `json:"last_complete_scan_at"`
	IncompleteReason   string `json:"incomplete_reason"`
}

type cosDataSyncState struct {
	LastSyncAt              string              `json:"last_sync_at"`
	LastCompleteScanAt      string              `json:"last_complete_scan_at"`
	CompleteWatermarkFrozen bool                `json:"complete_watermark_frozen"`
	LastIncompleteReason    string              `json:"last_incomplete_reason"`
	Objects                 []cosDataSyncObject `json:"objects"`
}

type cosDataBatchReport struct {
	TotalRows       int     `json:"total_rows"`
	AlignedRows     int     `json:"aligned_rows"`
	MissingIDRows   int     `json:"missing_id_rows"`
	DuplicateIDRows int     `json:"duplicate_id_rows"`
	UnmappedCount   int     `json:"unmapped_count"`
	CoveragePct     float64 `json:"coverage_pct"`
}

type cosDataBatch struct {
	ID               string              `json:"id"`
	ObjectType       string              `json:"object_type"`
	Status           string              `json:"status"`
	IncompleteReason string              `json:"incomplete_reason"`
	TotalRows        int                 `json:"total_rows"`
	AlignedRows      int                 `json:"aligned_rows"`
	Report           *cosDataBatchReport `json:"report"`
	CreatedAt        string              `json:"created_at"`
}

type cosDataBatchesResp struct {
	Count   int            `json:"count"`
	Batches []cosDataBatch `json:"batches"`
}

type cosDataJobHour struct {
	OK     int `json:"ok"`
	Failed int `json:"failed"`
}

type cosDataJob struct {
	Job        string           `json:"job"`
	Label      string           `json:"label"`
	LastStatus string           `json:"last_status"`
	LastError  string           `json:"last_error"`
	LastRunAt  string           `json:"last_run_at"`
	Runs24h    int              `json:"runs_24h"`
	OK24h      int              `json:"ok_24h"`
	Failed24h  int              `json:"failed_24h"`
	Hourly     []cosDataJobHour `json:"hourly"`
}

type cosDataHealth struct {
	WindowHours int          `json:"window_hours"`
	Since       string       `json:"since"`
	GeneratedAt string       `json:"generated_at"`
	Jobs        []cosDataJob `json:"jobs"`
	Notes       []string     `json:"notes"`
}

type cosDataPluginState struct {
	Status        *cosDataPluginStatus
	Sync          *cosDataSyncState
	Batches       *cosDataBatchesResp
	Credential    *cosDataSourceCredential
	CredentialErr string
	WorkLedger    *cosWorkLedgerModeResp
	WorkLedgerErr string
	Err           string
}

type cosSourceAppLink struct {
	AppID       string `json:"app_id"`
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	PluginOwned string `json:"plugin_owned"`
}

type cosSourceData struct {
	Plugins   []cosDataPlugin
	Per       map[string]*cosDataPluginState
	Health    *cosDataHealth
	HealthErr string
	// 应用市场同名应用映射（app_id → 来源应用；数据源页显示「来源应用」入口用）。
	Apps    map[string]cosSourceAppLink
	AppsErr string
}

// ---- 拉取（按显式租户，换租户不串数据）----

func (c *cosClient) cosTenantGetBytesFor(tenant, path string) ([]byte, error) {
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	resp, err := c.do("GET", "/v1/tenants/"+url.PathEscape(tenant)+path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		msg := ""
		var pe struct {
			Detail any    `json:"detail"`
			Title  string `json:"title"`
		}
		if json.Unmarshal(body, &pe) == nil {
			if s, ok := pe.Detail.(string); ok && strings.TrimSpace(s) != "" {
				msg = s
			} else if strings.TrimSpace(pe.Title) != "" {
				msg = pe.Title
			}
		}
		if msg == "" {
			msg = fmt.Sprintf("拉取失败（HTTP %d）", resp.StatusCode)
		}
		return nil, cosErrf(resp.StatusCode, "%s", msg)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
}

func cosDecodeSource[T any](b []byte) (T, error) {
	var v T
	err := json.Unmarshal(b, &v)
	return v, err
}

// cosSourceDataFor 按租户拉一轮数据源状态（一页所需全部只读 GET）。
func (c *cosClient) cosSourceDataFor(tenant string) (*cosSourceData, error) {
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
	out := &cosSourceData{Plugins: pr.Plugins, Per: map[string]*cosDataPluginState{}}
	for _, pl := range pr.Plugins {
		st := &cosDataPluginState{}
		base := "/app-plugins/" + url.PathEscape(pl.ID)
		if b, err := c.cosTenantGetBytesFor(tenant, base+"/status"); err != nil {
			st.Err = err.Error()
		} else if v, derr := cosDecodeSource[cosDataPluginStatus](b); derr != nil {
			st.Err = derr.Error()
		} else {
			st.Status = &v
		}
		if b, err := c.cosTenantGetBytesFor(tenant, base+"/sync-state"); err != nil {
			if st.Err == "" {
				st.Err = err.Error()
			}
		} else if v, derr := cosDecodeSource[cosDataSyncState](b); derr != nil {
			if st.Err == "" {
				st.Err = derr.Error()
			}
		} else {
			st.Sync = &v
		}
		if b, err := c.cosTenantGetBytesFor(tenant, base+"/batches?limit=5"); err != nil {
			if st.Err == "" {
				st.Err = err.Error()
			}
		} else if v, derr := cosDecodeSource[cosDataBatchesResp](b); derr != nil {
			if st.Err == "" {
				st.Err = derr.Error()
			}
		} else {
			st.Batches = &v
		}
		if cs, cerr := c.cosPluginCredentialStateFor(tenant, pl.ID); cerr != nil {
			st.CredentialErr = cerr.Error()
		} else {
			st.Credential = cs
		}
		if wl, werr := c.cosPluginWorkLedgerModeFor(tenant, pl.ID); werr != nil {
			st.WorkLedgerErr = werr.Error()
		} else {
			st.WorkLedger = wl
		}
		out.Per[pl.ID] = st
	}
	if b, err := c.cosTenantGetBytesFor(tenant, "/ops/health"); err != nil {
		out.HealthErr = err.Error()
	} else if h, derr := cosDecodeSource[cosDataHealth](b); derr != nil {
		out.HealthErr = derr.Error()
	} else {
		out.Health = &h
	}
	// 应用↔数据源双向入口（2026-12-30 P0 G2）：拉应用市场清单找同名应用；
	// 失败不阻断数据源页（只影响「来源应用」徽标）。
	out.Apps = map[string]cosSourceAppLink{}
	if b, err := c.cosTenantGetBytesFor(tenant, "/slack/apps"); err != nil {
		out.AppsErr = err.Error()
	} else if v, derr := cosDecodeSource[struct {
		Items []cosSourceAppLink `json:"items"`
	}](b); derr != nil {
		out.AppsErr = derr.Error()
	} else {
		for _, it := range v.Items {
			out.Apps[it.AppID] = it
		}
	}
	return out, nil
}

// ---- 纯函数文案（测试靶）----

func cosSourceObjectLabel(objectType string) string {
	return cosHumanObjectTypeLabel(objectType)
}

func cosSourceAutoSyncText(a *cosDataAutoSync) string {
	if a == nil {
		return "自动同步：未配置"
	}
	if !a.Enabled {
		return "自动同步：未开启"
	}
	if a.IntervalSeconds > 0 {
		return fmt.Sprintf("自动同步：开 · 每 %d 秒", a.IntervalSeconds)
	}
	return "自动同步：开"
}

func cosSourceAuthText(a cosDataSourceAuth) string {
	if !a.Known {
		return "认证：未探测"
	}
	if a.OK != nil && *a.OK {
		out := "认证：正常"
		if ts := strings.TrimSpace(a.ProbedAt); ts != "" {
			out += " · 探测于 " + cosalertsTime(ts)
		}
		return out
	}
	out := "认证：失败"
	if d := strings.TrimSpace(a.Detail); d != "" {
		if s := cosHumanSourceConnDetail(d); s != "" {
			out += "（" + s + "）"
		} else if s, _ := cosHumanSourceSummary(d); s != "" && s != "详情见技术详情" {
			out += "（" + s + "）"
		}
	}
	if ts := strings.TrimSpace(a.ProbedAt); ts != "" {
		out += " · 探测于 " + cosalertsTime(ts)
	}
	return out
}

func cosSourceAccessLabel(mode string) string {
	s := strings.TrimSpace(mode)
	switch strings.ToLower(s) {
	case "read_only":
		return "只读接入"
	case "read_write":
		return "读写接入"
	case "":
		return ""
	}
	if cosHumanHasHan(s) {
		return s
	}
	return "其他接入方式"
}

func cosSourceBatchStatusLabel(status string) string {
	s := strings.TrimSpace(status)
	switch strings.ToLower(s) {
	case "success":
		return "成功"
	case "failed", "error":
		return "失败"
	case "running", "pending":
		return "进行中"
	case "":
		return "未知"
	}
	if cosHumanHasHan(s) {
		return s
	}
	return "其他状态"
}

// cosSourceFreshBadge 数据新鲜徽标三态（纯函数，测试靶）：从未同步=中性「暂无同步数据」
// （插件从未成功同步时给「数据不新鲜」会误导运营以为数据过期）；之后新鲜=绿、过期=琥珀。
func cosSourceFreshBadge(st *cosDataPluginStatus) (label string, green, amber bool) {
	if st == nil {
		return "", false, false
	}
	if !st.DataFresh {
		if strings.TrimSpace(st.LastSyncAt) == "" && strings.TrimSpace(st.LastCompleteScanAt) == "" {
			return "暂无同步数据", false, false
		}
		return "数据不新鲜", false, true
	}
	return "数据新鲜", true, false
}

// cosSourceReconBadge 对账徽标（纯函数，测试靶）：已对账=灰；有同步记录但未对账=中性提示；
// 从未同步不显示（不是对账问题）。
func cosSourceReconBadge(st *cosDataPluginStatus) (string, bool) {
	if st == nil {
		return "", false
	}
	if st.Reconciled {
		return "已对账", true
	}
	if strings.TrimSpace(st.LastSyncAt) != "" {
		return "未对账", true
	}
	return "", false
}

func cosSourceBatchSummary(b cosDataBatch) string {
	label := cosSourceBatchStatusLabel(b.Status)
	if b.Report != nil && b.Report.TotalRows > 0 {
		return fmt.Sprintf("%s · %d/%d 行 · %.1f%%", label, b.Report.AlignedRows, b.Report.TotalRows, b.Report.CoveragePct)
	}
	if b.TotalRows > 0 {
		return fmt.Sprintf("%s · %d/%d 行", label, b.AlignedRows, b.TotalRows)
	}
	return label
}

func cosSourceJobStatusLabel(j cosDataJob) string {
	st := strings.TrimSpace(j.LastStatus)
	switch {
	case strings.EqualFold(st, "ok"), strings.EqualFold(st, "success"), strings.EqualFold(st, "succeeded"):
		return "最近成功"
	case strings.EqualFold(st, "running"), strings.EqualFold(st, "pending"):
		return "进行中"
	case st == "" && j.Failed24h == 0 && j.OK24h > 0:
		return "最近成功"
	case st == "":
		return "暂无记录"
	case strings.EqualFold(st, "failed"), strings.EqualFold(st, "error"):
		return "最近失败"
	}
	if cosHumanHasHan(st) {
		return st
	}
	if j.Failed24h > 0 {
		return "最近失败"
	}
	return "状态未知"
}

// ---- 状态与拉取 ----

type cossourcesState struct {
	tenant       string
	fetching     bool
	loading      bool
	err          string
	data         *cosSourceData
	busyPlugin   string
	confirmSync  string
	confirmProbe string
	pluginErr    map[string]string
	pluginNote   map[string]string
	wlMode       map[string]string
	wlReason     map[string]*string
	wlErr        map[string]string
	wlNote       map[string]string
	confirmMode  map[string]bool
}

var cossourceSt *cossourcesState

func cossourceGetState() *cossourcesState {
	if cossourceSt == nil {
		cossourceSt = &cossourcesState{}
	}
	return cossourceSt
}

func (a *App) cossourcesEnsure(s *cosPanel) {
	st := cossourceGetState()
	cur, _ := cosConsoleDrillTenant(s)
	if st.fetching || st.loading {
		return
	}
	if st.data != nil && st.err == "" && st.tenant == cur {
		return
	}
	a.cossourcesFetch(s)
}

func (a *App) cossourcesFetch(s *cosPanel) {
	st := cossourceGetState()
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
		data, err := cosFetchRetry2(func() (*cosSourceData, error) { return s.client.cosSourceDataFor(cur) })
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
			changedTenant := st.tenant != cur
			st.tenant, st.data, st.err = cur, data, ""
			if changedTenant {
				st.busyPlugin, st.confirmSync, st.confirmProbe = "", "", ""
				st.pluginErr, st.pluginNote = map[string]string{}, map[string]string{}
				st.wlMode, st.wlReason, st.wlErr, st.wlNote = map[string]string{}, map[string]*string{}, map[string]string{}, map[string]string{}
				st.confirmMode = map[string]bool{}
				cosSourcesPluginEditSt = nil
			}
			if st.pluginErr == nil {
				st.pluginErr = map[string]string{}
			}
			if st.pluginNote == nil {
				st.pluginNote = map[string]string{}
			}
		})
	}()
}

// ---- 视图 ----

func (a *App) cossourcesContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cossourceGetState()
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
		a.cossourcesFetch(s)
	}
	if st.tenant == cur && st.err != "" {
		ui.Column(c).Children(func() {
			cosErrLine(c, p, st.err)
			ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
				ui.Button(c, "重试").Key(s.key("sources-retry")).Shrink(0).OnClick(func() { a.cossourcesFetch(s) })
			})
		})
		return
	}
	if st.data == nil || st.tenant != cur {
		cosLoadingLine(c, p)
		return
	}
	d := st.data
	wizCanWrite := cosRoleCanManageConsole(s) && !cosConsoleMode(s)
	ui.Column(c.Key("cos-sources")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 12).AlignItems(ui.Center).Children(func() {
			head := fmt.Sprintf("数据源与同步 · 插件 %d 个", len(d.Plugins))
			if d.Health != nil && d.Health.WindowHours > 0 {
				head += fmt.Sprintf(" · 调度窗口 %d 小时", d.Health.WindowHours)
			}
			ui.Text(c, head).FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
			a.cosAdminGuideLinkButton(c, s, p, "sources-guide")
			if wizCanWrite {
				ui.Button(c, "＋添加数据源").Key(s.key("sources-new")).Shrink(0).OnClick(func() {
					a.cosWizardOpen(s)
				})
			}
			// 数据对齐助手入口（应用内智能体 MVP，2026-12-30；只读问诊，viewer 也可用）。
			agentOpen := cosDataAgentGet().open
			agentLabel := "数据对齐助手"
			if agentOpen {
				agentLabel = "收起助手"
			}
			ui.Button(c, agentLabel).Key(s.key("data-agent-entry")).Shrink(0).OnClick(func() {
				a.cosDataAgentToggle(s)
			})
		})
		// 新建数据源向导（owner/ops；平台控制台 drill-in 只读不渲染写入口）。
		if wiz := cosWizardGetState(); wiz != nil && wiz.open && wizCanWrite {
			a.cosSourceWizardView(c, s, p, wiz)
		}
		ui.Text(c, "原生操作：认证探测、手动同步、插件基础配置与凭据更新均在页内完成（所有者或运营可改，只读成员仅查看）。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 8).Wrap()
		if cosDataAgentGet().open {
			a.cosDataAgentPanel(c, s, p, d)
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				if len(d.Plugins) == 0 {
					if wizCanWrite {
						cosEmptyLine(c, p, "本租户未安装应用插件。点右上角「＋添加数据源」接入第一个数据源。")
					} else if s.client.platform {
						cosEmptyLine(c, p, "本租户未安装应用插件。可点右上角「查看使用指南」了解六步接入流程（控制台钻取只读）。")
					} else {
						cosEmptyLine(c, p, "本租户未安装应用插件。")
					}
				}
				for _, pl := range d.Plugins {
					a.cosSourcePluginCard(c, s, p, d, pl)
				}
				a.cosSourceHealthSection(c, p, d)
			})
		})
	})
}

func (a *App) cosSourcePluginCard(c *ui.Context, s *cosPanel, p *theme.Palette, d *cosSourceData, pl cosDataPlugin) {
	ps := d.Per[pl.ID]
	ui.Column(c.Key("cos-source-"+pl.ID)).FillWidth().Padding(10).Margin(0, 0, 8, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			icon := strings.TrimSpace(pl.Icon)
			if icon == "" {
				icon = "🧩"
			}
			ui.Text(c, icon+" "+cosHumanSourcePluginName(pl.ID, pl.Name)).FontSize(textSm).FontWeight(600).
				TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if strings.EqualFold(pl.Status, "active") {
				g2Badge(c, "启用", cosIndGreen(p), ui.Color{}, p.Border)
			} else {
				g2Badge(c, "停用", p.MutedForeground, ui.Color{}, p.Border)
			}
			if mode := cosSourceAccessLabel(pl.AccessMode); mode != "" {
				g2Badge(c, mode, p.MutedForeground, ui.Color{}, p.Border)
			}
			if ps != nil && ps.Status != nil {
				if fl, fg, fa := cosSourceFreshBadge(ps.Status); fl != "" {
					ink := p.MutedForeground
					if fg {
						ink = cosIndGreen(p)
					} else if fa {
						ink = cvIndAmber(p)
					}
					g2Badge(c, fl, ink, ui.Color{}, p.Border)
				}
				if rl, _ := cosSourceReconBadge(ps.Status); rl != "" {
					g2Badge(c, rl, p.MutedForeground, ui.Color{}, p.Border)
				}
				if ps.Status.CompleteWatermarkFrozen {
					g2Badge(c, "完整水位冻结", p.Destructive, ui.Color{}, p.Border)
				}
			}
		})
		if desc := strings.TrimSpace(pl.Description); desc != "" {
			if ds, fold := cosHumanSourceSummary(desc); ds != "" {
				ui.Text(c, ds).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
				if fold {
					cosHumanTechFoldWithLabel(c, p, "source-desc-"+pl.ID, "查看技术详情", desc)
				}
			}
		}
		// 摘要行：类型 / 更新时间 / 自动同步 / 新鲜窗口。
		meta := make([]string, 0, 4)
		if v := strings.TrimSpace(pl.PluginType); v != "" {
			meta = append(meta, "类型 "+cosHumanSourcePluginTypeLabel(v))
		}
		if v := strings.TrimSpace(pl.UpdatedAt); v != "" {
			meta = append(meta, "更新 "+cosalertsTime(v))
		}
		if ps != nil && ps.Status != nil {
			meta = append(meta, cosSourceAutoSyncText(ps.Status.AutoSync))
			if ps.Status.DataFreshWindowHours > 0 {
				meta = append(meta, fmt.Sprintf("新鲜窗口 %d 小时", ps.Status.DataFreshWindowHours))
			}
		}
		if len(meta) > 0 {
			ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		}
		if ps != nil && ps.Status != nil {
			lastSync := orDash(cosalertsTime(strings.TrimSpace(ps.Status.LastSyncAt)))
			lastComplete := orDash(cosalertsTime(strings.TrimSpace(ps.Status.LastCompleteScanAt)))
			ui.Text(c, "最近同步 "+lastSync+" · 最近完整扫描 "+lastComplete).FontSize(textXs).
				TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
			auth := cosSourceAuthText(ps.Status.Auth)
			authInk := p.MutedForeground
			if ps.Status.Auth.Known && (ps.Status.Auth.OK == nil || !*ps.Status.Auth.OK) {
				authInk = p.Destructive
			}
			ui.Text(c, auth).FontSize(textXs).TextColor(authInk).Margin(3, 0, 0, 0).Wrap()
			if d := strings.TrimSpace(ps.Status.Auth.Detail); d != "" {
				if _, fold := cosHumanSourceSummary(d); fold {
					cosHumanTechFoldWithLabel(c, p, "source-auth-"+pl.ID, "查看技术详情", d)
				}
			}
		}
		if isPlaceholderDataURL(pl.DataURL) {
			ui.Text(c, "数据地址为空或为示例占位地址：认证探测会失败；接入真实数据前请先配置真实地址。").
				FontSize(textXs).TextColor(cvIndAmber(p)).Margin(4, 0, 0, 0).Wrap()
		}
		// 应用↔数据源双向入口（2026-12-30 P0 G2）：来源应用徽标 + 去应用市场/映射与权限。
		if appLink, ok := d.Apps[pl.ID]; ok {
			label := strings.TrimSpace(appLink.Name)
			if label == "" {
				label = appLink.AppID
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				g2Badge(c, "来源应用 "+label, cosIndGreen(p), ui.Color{}, p.Border)
				ui.Text(c, "该数据源由应用「"+label+"」登记：同步状态在这里看，应用在「应用市场」看。").FontSize(textXs).
					TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
			})
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.Text(c, "数据对齐入口：").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			ui.Button(c, "映射与权限").Key(s.key("source-cfg-" + pl.ID)).Shrink(0).OnClick(func() {
				a.cosConfigCenterOpenPlugin(s, pl.ID)
			})
			if _, ok := d.Apps[pl.ID]; ok {
				ui.Button(c, "去应用市场").Key(s.key("source-app-" + pl.ID)).Shrink(0).OnClick(func() {
					a.cosEnterSection(s, cosSecApps)
				})
			}
		})
		// 原生数据源动作（认证探测/手动同步 + 凭据状态）；写门槛 owner/ops 由服务端兜底。
		a.cosSourceActions(c, s, p, pl, ps)
		a.cosSourcePluginEditCard(c, s, p, pl, ps)
		a.cosSourceWorkLedgerCard(c, s, p, pl, ps)
		if ps != nil && ps.Err != "" {
			cosHumanErrorBlock(c, p, "source-state-err-"+pl.ID, "部分状态读取失败："+ps.Err)
		}
		// 对象同步状态（sync-state.objects）。
		if ps != nil && ps.Sync != nil {
			ui.Text(c, fmt.Sprintf("对象同步状态 · %d 项", len(ps.Sync.Objects))).FontSize(textXs).
				TextColor(p.MutedForeground).Margin(8, 0, 2, 0)
			if reason := strings.TrimSpace(ps.Sync.LastIncompleteReason); reason != "" {
				s, fold := cosHumanSourceSummary(reason)
				ui.Text(c, "最近一次不完整原因："+s).FontSize(textXs).TextColor(cvIndAmber(p)).Margin(2, 0, 0, 0).Wrap()
				if fold {
					cosHumanTechFoldWithLabel(c, p, "source-last-inc-"+pl.ID, "查看技术详情", reason)
				}
			}
			if len(ps.Sync.Objects) == 0 {
				ui.Text(c, "暂无对象同步记录（该插件可能不走对象同步）。").FontSize(textXs).
					TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
			for oi, ob := range ps.Sync.Objects {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
					ui.Text(c, cosSourceObjectLabel(ob.ObjectType)).FontSize(textXs).TextColor(p.Foreground).
						Shrink(0).Width(122).MaxLines(1).Ellipsis("…")
					line := "同步 " + orDash(cosalertsTime(strings.TrimSpace(ob.LastSyncAt))) +
						" · 完整 " + orDash(cosalertsTime(strings.TrimSpace(ob.LastCompleteScanAt)))
					ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
					if strings.TrimSpace(ob.IncompleteReason) != "" {
						g2Badge(c, "不完整", cvIndAmber(p), ui.Color{}, p.Border)
					}
				})
				if r := strings.TrimSpace(ob.IncompleteReason); r != "" {
					s, fold := cosHumanSourceSummary(r)
					ui.Text(c, "　原因："+s).FontSize(textXs).TextColor(cvIndAmber(p)).Margin(1, 0, 0, 0).Wrap()
					if fold {
						cosHumanTechFoldWithLabel(c, p, fmt.Sprintf("source-obj-inc-%s-%d", pl.ID, oi), "查看技术详情", r)
					}
				}
			}
		}
		// 最近同步批次（batches?limit=5）。
		if ps != nil && ps.Batches != nil {
			ui.Text(c, fmt.Sprintf("最近同步批次（共 %d 批，显示最近 %d 批）", ps.Batches.Count, len(ps.Batches.Batches))).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(8, 0, 2, 0)
			if len(ps.Batches.Batches) == 0 {
				ui.Text(c, "暂无同步批次记录。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
			}
			for bi, b := range ps.Batches.Batches {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
					ui.Text(c, strings.TrimSpace(b.ID)+" · "+cosSourceObjectLabel(b.ObjectType)).FontSize(textXs).
						TextColor(p.Foreground).Shrink(0).MaxLines(1)
					ui.Text(c, cosSourceBatchSummary(b)).FontSize(textXs).TextColor(p.MutedForeground).
						Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
					ui.Text(c, orDash(cosalertsTime(strings.TrimSpace(b.CreatedAt)))).FontSize(textXs).
						TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
				})
				if r := strings.TrimSpace(b.IncompleteReason); r != "" {
					s, fold := cosHumanSourceSummary(r)
					ui.Text(c, "　不完整原因："+s).FontSize(textXs).TextColor(cvIndAmber(p)).Margin(1, 0, 0, 0).Wrap()
					if fold {
						cosHumanTechFoldWithLabel(c, p, fmt.Sprintf("source-batch-inc-%s-%d", pl.ID, bi), "查看技术详情", r)
					}
				}
			}
		}
		// 原始插件清单/ID 只放默认收起的技术详情。
		cosHumanTechFoldWithLabel(c, p, "source-plugin-raw-"+pl.ID, "查看技术详情", cosHumanJSON(pl))
	})
}

func (a *App) cosSourceHealthSection(c *ui.Context, p *theme.Palette, d *cosSourceData) {
	if strings.TrimSpace(d.HealthErr) != "" {
		cosHumanErrorBlock(c, p, "source-health-err", "调度健康读取失败："+d.HealthErr)
		return
	}
	h := d.Health
	if h == nil {
		return
	}
	ui.Text(c, fmt.Sprintf("调度健康 · 最近 %d 小时 · %d 个任务", h.WindowHours, len(h.Jobs))).
		FontSize(textXs).TextColor(p.MutedForeground).Margin(10, 0, 2, 0)
	if len(h.Jobs) == 0 {
		ui.Text(c, "最近窗口内没有调度运行记录。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
	}
	for _, j := range h.Jobs {
		ui.Column(c.Key("cos-source-job-"+j.Job)).FillWidth().Padding(8).Margin(0, 0, 6, 0).
			Radius(radiusSm).Border(1, p.Border).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				label := cosHumanSourceJobLabel(j.Job, j.Label)
				ui.Text(c, label).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
				if j.Failed24h > 0 || (j.LastStatus != "" && !strings.EqualFold(j.LastStatus, "ok")) {
					g2Badge(c, cosSourceJobStatusLabel(j), p.Destructive, ui.Color{}, p.Border)
				} else {
					g2Badge(c, cosSourceJobStatusLabel(j), cosIndGreen(p), ui.Color{}, p.Border)
				}
			})
			ui.Text(c, fmt.Sprintf("24h 运行 %d · 成功 %d · 失败 %d · 最近运行 %s",
				j.Runs24h, j.OK24h, j.Failed24h, orDash(cosalertsTime(strings.TrimSpace(j.LastRunAt))))).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
			if e := strings.TrimSpace(j.LastError); e != "" {
				msg := cosHumanErrorText(e)
				ui.Text(c, "最近错误："+msg).FontSize(textXs).TextColor(p.Destructive).Margin(3, 0, 0, 0).Wrap()
				if msg != e {
					cosHumanTechFoldWithLabel(c, p, "source-job-err-"+j.Job, "查看技术详情", e)
				}
			}
		})
	}
	if len(h.Notes) > 0 {
		rawNotes := strings.Join(h.Notes, "；")
		if ns, fold := cosHumanSourceSummary(rawNotes); ns != "" {
			ui.Text(c, ns).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 2, 0).Wrap()
			if fold {
				cosHumanTechFoldWithLabel(c, p, "source-health-notes", "查看技术详情", rawNotes)
			}
		}
	}
}

// isPlaceholderDataURL 标记占位/空数据地址（如 aichat 的 example.com 占位），
// 原生页显式提示认证探测会如实失败，避免用户误以为页面坏了。
func isPlaceholderDataURL(u string) bool {
	t := strings.ToLower(strings.TrimSpace(u))
	return t == "" || strings.Contains(t, "example.com") || strings.Contains(t, "placeholder")
}
