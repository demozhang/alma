package app

// Agent 自主改进 v1（2026-12-30，按《运营梳理1.0》与本轮 brief 的 L3 白名单边界）：
//
// 数据源（COS 后端只读 + 本地工作项写口）：
//   GET  /v1/tenants/{t}/app-plugins/shengbao-waylink/agent-improvements
//        → 汇总（负库存/缺来源单号/工作项计数/上次巡检）+ 统一 WorkItem 行
//   POST .../agent-improvements/run
//        → 运行一次 Agent 巡检；只新增/更新/回读闭单本地工作项，不写 WayLink
//
// Agent 能自动做：扫描负库存 239 条、缺来源单号流水 81 条 → 自动建单；条件消失 → 自动闭单。
// Agent 不能自动做：改库存/期初/入库/出库、回写采购单号/批次/单价、改阈值、采购/补货、
// 改价/改账/赔付、对外承诺。所有运行写 EventLog，任务挂现有 work_items 统一表。

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosAgentImproveKindCount struct {
	Code  string `json:"code"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

type cosAgentImproveTaskSummary struct {
	Total  int                        `json:"total"`
	Open   int                        `json:"open"`
	Closed int                        `json:"closed"`
	ByKind []cosAgentImproveKindCount `json:"by_kind"`
	ByRole []cosAgentImproveKindCount `json:"by_role"`
}

type cosAgentImproveSources struct {
	NegativeInventory  int                `json:"negative_inventory"`
	NegativeByCategory map[string]int     `json:"negative_by_category"`
	NegativeByUnit     map[string]float64 `json:"negative_by_unit"`
	SnapshotMax        string             `json:"snapshot_max"`
	SourceGap          int                `json:"source_gap"`
	InboundMissing     int                `json:"inbound_missing"`
	OutboundMissing    int                `json:"outbound_missing"`
}

type cosAgentImproveLastRun struct {
	At                string `json:"at"`
	AtLabel           string `json:"at_label"`
	Trigger           string `json:"trigger"`
	Opened            int    `json:"opened"`
	Updated           int    `json:"updated"`
	Reopened          int    `json:"reopened"`
	Closed            int    `json:"closed"`
	Unchanged         int    `json:"unchanged"`
	NegativeInventory int    `json:"negative_inventory"`
	SourceGap         int    `json:"source_gap"`
}

type cosAgentImproveAgent struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Mode     string   `json:"mode"`
	AutoRun  string   `json:"auto_run"`
	CanAuto  []string `json:"can_auto"`
	NotAuto  []string `json:"not_auto"`
	Readback string   `json:"readback"`
}

type cosAgentImproveSummary struct {
	Tasks   cosAgentImproveTaskSummary `json:"tasks"`
	Sources cosAgentImproveSources     `json:"sources"`
	LastRun *cosAgentImproveLastRun    `json:"last_run"`
	Agent   cosAgentImproveAgent       `json:"agent"`
}

type cosAgentImproveRow struct {
	ID              string `json:"id"`
	Kind            string `json:"kind"`
	KindLabel       string `json:"kind_label"`
	ItemID          string `json:"item_id"`
	Title           string `json:"title"`
	Status          string `json:"status"`
	StatusLabel     string `json:"status_label"`
	Priority        int    `json:"priority"`
	PriorityLabel   string `json:"priority_label"`
	Role            string `json:"role"`
	RoleLabel       string `json:"role_label"`
	OpenedAt        string `json:"opened_at"`
	OpenedLabel     string `json:"opened_label"`
	DueAt           string `json:"due_at"`
	DueLabel        string `json:"due_label"`
	ClosedAt        string `json:"closed_at"`
	ClosedLabel     string `json:"closed_label"`
	LastSyncedAt    string `json:"last_synced_at"`
	LastSyncedLabel string `json:"last_synced_label"`
	LinkType        string `json:"link_type"`
	LinkID          string `json:"link_id"`
	LinkLabel       string `json:"link_label"`
	NextAction      string `json:"next_action"`
}

type cosAgentImproveResp struct {
	GeneratedAt string                 `json:"generated_at"`
	Summary     cosAgentImproveSummary `json:"summary"`
	Rows        []cosAgentImproveRow   `json:"rows"`
	Total       int                    `json:"total"`
	Limit       int                    `json:"limit"`
	Offset      int                    `json:"offset"`
	Caveats     []string               `json:"caveats"`
}

type cosAgentImproveRunResult struct {
	Opened            int    `json:"opened"`
	Updated           int    `json:"updated"`
	Reopened          int    `json:"reopened"`
	Closed            int    `json:"closed"`
	Unchanged         int    `json:"unchanged"`
	NegativeInventory int    `json:"negative_inventory"`
	SourceGap         int    `json:"source_gap"`
	RanAtLabel        string `json:"ran_at_label"`
}

type cosAgentImproveRunResp struct {
	OK  bool                     `json:"ok"`
	Run cosAgentImproveRunResult `json:"run"`
}

type cosAgentImproveState struct {
	tenant      string
	kind        string // ""=全部 / inventory_reconcile / source_doc_missing
	status      string // ""=全部 / open / closed
	openID      string // 当前打开详情的工作项 ID（列表态为空）
	data        *cosAgentImproveResp
	rows        []cosAgentImproveRow
	loading     bool
	moreLoading bool
	running     bool
	err         string
	moreErr     string
	runErr      string
	gen         int
}

var cosAgentImproveSt *cosAgentImproveState

func cosAgentImproveGet() *cosAgentImproveState {
	if cosAgentImproveSt == nil {
		cosAgentImproveSt = &cosAgentImproveState{status: "open"}
	}
	return cosAgentImproveSt
}

func (c *cosClient) cosAgentImproveList(kind, status string, limit, offset int) (*cosAgentImproveResp, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	vals := url.Values{}
	vals.Set("limit", strconv.Itoa(limit))
	vals.Set("offset", strconv.Itoa(offset))
	if strings.TrimSpace(kind) != "" {
		vals.Set("kind", strings.TrimSpace(kind))
	}
	if strings.TrimSpace(status) != "" {
		vals.Set("status", strings.TrimSpace(status))
	}
	path := "/v1/tenants/" + url.PathEscape(tenant) + "/app-plugins/" + cosAlertsPlugin +
		"/agent-improvements?" + vals.Encode()
	resp, err := c.do(http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		if resp.StatusCode == 404 {
			return nil, cosErrf(404, "当前租户没有库存数据源（盛包插件专属）")
		}
		return nil, cosErrf(resp.StatusCode, "Agent 改进清单拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosAgentImproveResp
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosAgentImproveRun() (*cosAgentImproveRunResp, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	path := "/v1/tenants/" + url.PathEscape(tenant) + "/app-plugins/" + cosAlertsPlugin +
		"/agent-improvements/run"
	resp, err := c.do(http.MethodPost, path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, cosErrf(resp.StatusCode, "Agent 巡检运行失败（HTTP %d）", resp.StatusCode)
	}
	var out cosAgentImproveRunResp
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (a *App) cosAgentImproveEnsure(s *cosPanel) {
	st := cosAgentImproveGet()
	if s == nil || s.client == nil || st.loading {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	if st.tenant == cur && (st.data != nil || st.err != "") {
		return
	}
	a.cosAgentImproveLoad(s, true)
}

func (a *App) cosAgentImproveLoad(s *cosPanel, reset bool) {
	st := cosAgentImproveGet()
	if s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	if !reset {
		if st.moreLoading || st.data == nil || len(st.rows) >= st.data.Total {
			return
		}
	}
	offset := 0
	if !reset {
		offset = len(st.rows)
	}
	st.gen++
	gen := st.gen
	kind, status := st.kind, st.status
	if reset {
		st.loading, st.err, st.moreErr = true, "", ""
		st.moreLoading = false
		st.openID = ""
		st.tenant, st.data, st.rows = cur, nil, nil
	} else {
		st.moreLoading, st.moreErr = true, ""
	}
	client := s.client
	go func() {
		d, err := client.cosAgentImproveList(kind, status, 50, offset)
		a.cosMutateState(s, func() {
			if cur2, _ := client.tenantInfo(); cur2 != cur || st.gen != gen {
				return
			}
			if reset {
				st.loading = false
				if err != nil {
					st.err, st.data, st.rows = err.Error(), nil, nil
					return
				}
				st.data, st.rows, st.err = d, append([]cosAgentImproveRow(nil), d.Rows...), ""
				return
			}
			st.moreLoading = false
			if err != nil {
				st.moreErr = err.Error()
				return
			}
			if d != nil {
				st.rows = append(st.rows, d.Rows...)
			}
		})
	}()
}

func (a *App) cosAgentImproveRefresh(s *cosPanel) {
	st := cosAgentImproveGet()
	st.openID = ""
	st.tenant, st.data, st.rows, st.err, st.moreErr = "", nil, nil, "", ""
	a.cosAgentImproveLoad(s, true)
}

func (a *App) cosAgentImproveSetKind(s *cosPanel, kind string) {
	st := cosAgentImproveGet()
	if st.kind == kind {
		return
	}
	st.kind = kind
	st.openID = ""
	st.tenant, st.data, st.rows, st.err, st.moreErr = "", nil, nil, "", ""
	a.cosAgentImproveLoad(s, true)
}

func (a *App) cosAgentImproveSetStatus(s *cosPanel, status string) {
	st := cosAgentImproveGet()
	if st.status == status {
		return
	}
	st.status = status
	st.openID = ""
	st.tenant, st.data, st.rows, st.err, st.moreErr = "", nil, nil, "", ""
	a.cosAgentImproveLoad(s, true)
}

func (a *App) cosAgentImproveRunNow(s *cosPanel) {
	st := cosAgentImproveGet()
	if st.running || s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	st.running, st.runErr = true, ""
	client := s.client
	go func() {
		_, err := client.cosAgentImproveRun()
		a.cosMutateState(s, func() {
			if cur2, _ := client.tenantInfo(); cur2 != cur {
				return
			}
			st.running = false
			if err != nil {
				st.runErr = err.Error()
				return
			}
			st.runErr = ""
			st.openID = ""
			st.tenant, st.data, st.rows, st.err, st.moreErr = "", nil, nil, "", ""
		})
		if err == nil {
			a.cosAgentImproveLoad(s, true)
		}
	}()
}

func cosAgentImproveCountOfKind(list []cosAgentImproveKindCount, code string) int {
	for _, x := range list {
		if x.Code == code {
			return x.Count
		}
	}
	return 0
}

func (a *App) cosAgentImproveGoInventory(s *cosPanel, view string) {
	cosAgentImproveGet().openID = ""
	a.cosEnterSection(s, cosSecInventory)
	a.cosInventorySetView(s, view)
}

// cosAgentImproveFindRow 在当前已载入的工作项里找详情行（找不到就不进详情）。
func cosAgentImproveFindRow(st *cosAgentImproveState, id string) (cosAgentImproveRow, bool) {
	if st == nil || strings.TrimSpace(id) == "" {
		return cosAgentImproveRow{}, false
	}
	for _, r := range st.rows {
		if r.ID == id {
			return r, true
		}
	}
	return cosAgentImproveRow{}, false
}

// cosAgentImproveDetailProvider 「全部任务」统一标题带的详情态提供者。
// 列表态返回 ok=false；点行后返回标题（工作项标题）、meta（类型·状态·负责人）与返回动作（清 openID）。
func cosAgentImproveDetailProvider() (cosIATaskDetail, bool) {
	st := cosAgentImproveSt
	if st == nil || strings.TrimSpace(st.openID) == "" {
		return cosIATaskDetail{}, false
	}
	r, ok := cosAgentImproveFindRow(st, st.openID)
	if !ok {
		st.openID = ""
		return cosIATaskDetail{}, false
	}
	meta := orDash(r.KindLabel) + " · " + orDash(r.StatusLabel) + " · 负责人 " + orDash(r.RoleLabel)
	return cosIATaskDetail{
		title: r.Title,
		meta:  meta,
		back:  func() { st.openID = "" },
	}, true
}

func init() {
	cosIATasksDetailProviders["agent"] = cosAgentImproveDetailProvider
}

// cosAgentImproveNoticeText 提示带的一行真实摘要（不造数：全部来自本次接口返回与当前状态）。
func cosAgentImproveNoticeText(st *cosAgentImproveState) string {
	if st == nil || st.data == nil {
		return ""
	}
	d := st.data
	sm := d.Summary
	invCount := cosAgentImproveCountOfKind(sm.Tasks.ByKind, "inventory_reconcile")
	srcCount := cosAgentImproveCountOfKind(sm.Tasks.ByKind, "source_doc_missing")
	last := "上次 Agent 巡检 尚未运行"
	if sm.LastRun != nil {
		last = fmt.Sprintf("上次 Agent 巡检 %s（新建 %d · 更新 %d · 闭单 %d）",
			orDash(sm.LastRun.AtLabel), sm.LastRun.Opened, sm.LastRun.Updated, sm.LastRun.Closed)
	}
	parts := []string{
		fmt.Sprintf("共 %d 项", sm.Tasks.Total),
		fmt.Sprintf("待处理 %d", sm.Tasks.Open),
		fmt.Sprintf("已关闭 %d", sm.Tasks.Closed),
		fmt.Sprintf("库存核账 %d", invCount),
		fmt.Sprintf("源单补录 %d", srcCount),
		fmt.Sprintf("已加载 %d / 共 %d 条", len(st.rows), d.Total),
		fmt.Sprintf("来源负库存 %d 条", sm.Sources.NegativeInventory),
		fmt.Sprintf("缺来源单号 %d 条（入库 %d / 出库 %d）",
			sm.Sources.SourceGap, sm.Sources.InboundMissing, sm.Sources.OutboundMissing),
		last,
	}
	if v := strings.TrimSpace(sm.Agent.AutoRun); v != "" {
		parts = append(parts, v)
	}
	return strings.Join(parts, " · ")
}

func (a *App) cosAgentImproveContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosAgentImproveEnsure(s)
	st := cosAgentImproveGet()
	if strings.TrimSpace(st.openID) != "" {
		if r, ok := cosAgentImproveFindRow(st, st.openID); ok {
			a.cosAgentImproveDetail(c, s, p, r)
			return
		}
		st.openID = ""
	}
	ui.Column(c.Key("cos-agent-improve")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		if st.err != "" && st.data == nil {
			ui.Column(c).Padding(12, 24).Children(func() {
				cosErrLine(c, p, st.err)
				if mgBtn(c.Key(s.key("agent-improve-retry")), p, btnOpt{
					V: btnOutlineSm, Sm: true, Label: "重试",
				}).Shrink(0).Clicked() {
					a.cosAgentImproveRefresh(s)
				}
			})
			return
		}
		if st.data == nil || st.loading {
			cosLoadingLine(c, p)
			return
		}
		d := st.data
		sm := d.Summary
		invCount := cosAgentImproveCountOfKind(sm.Tasks.ByKind, "inventory_reconcile")
		srcCount := cosAgentImproveCountOfKind(sm.Tasks.ByKind, "source_doc_missing")
		canOperate := s != nil && s.client != nil && s.client.cosCanOperate()
		// Orca RailPage 工具栏：左=状态下划线视图（真实 Tasks 计数），右=kind 筛选 + 运行巡检。
		cosOrcaToolbar(c, p, func() {
			cosOrcaViewTab(c, s, p, "agent-status-open", "待处理 "+itoa(sm.Tasks.Open), st.status == "open", func() {
				a.cosAgentImproveSetStatus(s, "open")
			})
			cosOrcaViewTab(c, s, p, "agent-status-closed", "已关闭 "+itoa(sm.Tasks.Closed), st.status == "closed", func() {
				a.cosAgentImproveSetStatus(s, "closed")
			})
			cosOrcaViewTab(c, s, p, "agent-status-all", "全部 "+itoa(sm.Tasks.Total), st.status == "", func() {
				a.cosAgentImproveSetStatus(s, "")
			})
		}, func() {
			cosOrcaChip(c, s, p, "agent-kind-all", "全部 "+itoa(sm.Tasks.Total), st.kind == "", func() {
				a.cosAgentImproveSetKind(s, "")
			})
			cosOrcaChip(c, s, p, "agent-kind-inventory", "库存核账 "+itoa(invCount), st.kind == "inventory_reconcile", func() {
				a.cosAgentImproveSetKind(s, "inventory_reconcile")
			})
			cosOrcaChip(c, s, p, "agent-kind-source", "源单补录 "+itoa(srcCount), st.kind == "source_doc_missing", func() {
				a.cosAgentImproveSetKind(s, "source_doc_missing")
			})
			if canOperate {
				label := "运行 Agent 巡检"
				if st.running {
					label = "Agent 巡检中…"
				}
				if mgBtn(c.Key(s.key("agent-improve-run")), p, btnOpt{
					V: btnPrimary, Sm: true, Label: label, Disabled: st.running,
				}).Shrink(0).Clicked() {
					a.cosAgentImproveRunNow(s)
				}
			} else {
				ui.Text(c, "只读账号可查看；运行巡检需 owner/运营。").FontSize(textXs).
					TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			}
		})
		if st.runErr != "" {
			ui.Row(c).FillWidth().Shrink(0).Padding(6, 24).Children(func() { cosErrLine(c, p, st.runErr) })
		}
		cosOrcaNotice(c, p, cosAgentImproveNoticeText(st))
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				switch {
				case len(st.rows) == 0:
					ui.Column(c).Padding(16, 24).Children(func() {
						if sm.Tasks.Total == 0 {
							cosEmptyLine(c, p, "还没有 Agent 工作项；点「运行 Agent 巡检」或等 WayLink 同步后自动生成")
						} else {
							cosEmptyLine(c, p, "当前筛选下没有工作项")
						}
					})
				default:
					cosOrcaListHead(c, p, func() {
						ui.Text(c, "类型").Width(76).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
						ui.Text(c, "标题").Grow(1).MinWidth(0).FontSize(11).FontWeight(600).
							TextColor(p.MutedForeground).MaxLines(1)
						ui.Text(c, "负责人").Width(64).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
						ui.Text(c, "优先级").Width(48).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
						ui.Text(c, "截止").Width(128).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
						ui.Text(c, "状态").Width(64).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
						ui.Text(c, "下一步").Width(220).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
					})
					for _, r := range st.rows {
						a.cosAgentImproveRow(c, s, p, r)
					}
				}
				if st.moreErr != "" {
					ui.Column(c).Padding(4, 24).Children(func() { cosErrLine(c, p, st.moreErr) })
				}
				if len(st.rows) < d.Total {
					ui.Row(c).FillWidth().Shrink(0).Padding(6, 24).AlignItems(ui.Center).Children(func() {
						if st.moreLoading {
							ui.Text(c, "加载中…").FontSize(textXs).TextColor(p.MutedForeground)
						} else if mgBtn(c.Key(s.key("agent-improve-more")), p, btnOpt{
							V: btnOutlineSm, Sm: true,
							Label: fmt.Sprintf("加载更多（%d / %d）", len(st.rows), d.Total),
						}).Shrink(0).Clicked() {
							a.cosAgentImproveLoad(s, false)
						}
					})
				}
				if len(d.Caveats) > 0 {
					ui.Column(c).FillWidth().Padding(8, 24, 12, 24).Gap(2).Children(func() {
						for _, cv := range d.Caveats {
							ui.Text(c, "· "+cv).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(2).Wrap()
						}
					})
				}
			})
		})
	})
}

// cosAgentImproveDetail 工作项详情（Orca 同区域详情页：外层统一标题带负责标题/meta/返回，这里只画详情体）。
func (a *App) cosAgentImproveDetail(c *ui.Context, s *cosPanel, p *theme.Palette, r cosAgentImproveRow) {
	ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(12, 24).Selectable().Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				tone := ""
				if r.Status != "closed" {
					tone = "red"
				}
				cosOrcaPill(c, p, orDash(r.StatusLabel), tone)
				ui.Text(c, fmt.Sprintf("负责人 %s · 优先级 %s · 截止 %s",
					orDash(r.RoleLabel), orDash(r.PriorityLabel), orDash(r.DueLabel))).
					FontSize(textSm).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
			})
			if strings.TrimSpace(r.NextAction) != "" {
				ui.Text(c, "下一步："+r.NextAction).FontSize(textSm).TextColor(p.Foreground).
					Margin(8, 0, 0, 0).Wrap()
			}
			if strings.TrimSpace(r.LinkLabel) != "" {
				ui.Text(c, r.LinkLabel).FontSize(textXs).TextColor(p.MutedForeground).
					Margin(6, 0, 0, 0).Wrap()
			}
			timeText := "Agent 建单 " + orDash(r.OpenedLabel) + " · 最后巡检 " + orDash(r.LastSyncedLabel)
			if r.Status == "closed" {
				timeText += " · 闭单 " + orDash(r.ClosedLabel)
			}
			ui.Text(c, timeText).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(6, 0, 0, 0).Wrap()
			detailLine := func(label, val string) {
				if strings.TrimSpace(val) == "" {
					return
				}
				ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(8).Margin(4, 0, 0, 0).Children(func() {
					ui.Text(c, label).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(72)
					ui.Text(c, val).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
				})
			}
			detailLine("类型", r.KindLabel)
			detailLine("工作项", r.ID)
			detailLine("对象", r.ItemID)
			if strings.TrimSpace(r.LinkType) != "" || strings.TrimSpace(r.LinkID) != "" {
				detailLine("关联", strings.TrimSpace(r.LinkType)+" · "+strings.TrimSpace(r.LinkID))
			}
			if r.Status == "open" {
				label, view := "去库存核账", "reconcile"
				if r.Kind == "source_doc_missing" {
					label, view = "去库存流水", "movement"
				}
				if mgBtn(c.Key(s.key("agent-improve-go-"+r.ID)), p, btnOpt{
					V: btnOutline, Sm: true, Label: label,
				}).Shrink(0).AlignSelf(ui.Start).Margin(10, 0, 0, 0).Clicked() {
					a.cosAgentImproveGoInventory(s, view)
				}
			}
		})
	})
}

func (a *App) cosAgentImproveRow(c *ui.Context, s *cosPanel, p *theme.Palette, r cosAgentImproveRow) {
	st := cosAgentImproveGet()
	title := strings.TrimSpace(r.Title)
	if title == "" {
		title = orDash(r.ID)
	}
	b := cosOrcaRow(c, s.key("agent-improve-"+r.ID), p, st.openID == r.ID, title, func() {
		st.openID = r.ID
	})
	b.BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.4)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, orDash(r.KindLabel)).Width(76).FontSize(textXs).FontWeight(600).
				TextColor(p.Primary).MaxLines(1).Ellipsis("…")
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, orDash(r.Title)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).
					MaxLines(1).Ellipsis("…")
				if ll := strings.TrimSpace(r.LinkLabel); ll != "" {
					ui.Text(c, ll).FontSize(10.5).TextColor(p.MutedForeground).
						Margin(1, 0, 0, 0).MaxLines(1).Ellipsis("…")
				}
			})
			ui.Text(c, orDash(r.RoleLabel)).Width(64).FontSize(textXs).TextColor(p.MutedForeground).
				MaxLines(1).Ellipsis("…")
			ui.Text(c, orDash(r.PriorityLabel)).Width(48).FontSize(textXs).TextColor(p.MutedForeground).
				MaxLines(1)
			ui.Text(c, orDash(r.DueLabel)).Width(128).FontSize(textXs).TextColor(p.MutedForeground).
				MaxLines(1).Ellipsis("…")
			ui.Column(c).Width(64).AlignItems(ui.Start).Children(func() {
				tone := ""
				if r.Status != "closed" {
					tone = "red"
				}
				cosOrcaPill(c, p, orDash(r.StatusLabel), tone)
			})
			ui.Text(c, orDash(r.NextAction)).Width(220).FontSize(textXs).TextColor(p.MutedForeground).
				MaxLines(1).Ellipsis("…")
		})
	})
}
