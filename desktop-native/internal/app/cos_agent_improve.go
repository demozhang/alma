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
	st.tenant, st.data, st.rows, st.err, st.moreErr = "", nil, nil, "", ""
	a.cosAgentImproveLoad(s, true)
}

func (a *App) cosAgentImproveSetKind(s *cosPanel, kind string) {
	st := cosAgentImproveGet()
	if st.kind == kind {
		return
	}
	st.kind = kind
	st.tenant, st.data, st.rows, st.err, st.moreErr = "", nil, nil, "", ""
	a.cosAgentImproveLoad(s, true)
}

func (a *App) cosAgentImproveSetStatus(s *cosPanel, status string) {
	st := cosAgentImproveGet()
	if st.status == status {
		return
	}
	st.status = status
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
	a.cosEnterSection(s, cosSecInventory)
	a.cosInventorySetView(s, view)
}

func (a *App) cosAgentImproveContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosAgentImproveEnsure(s)
	st := cosAgentImproveGet()
	ui.Column(c.Key("cos-agent-improve")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		if st.err != "" && st.data == nil {
			ui.Column(c).Padding(12).Children(func() {
				cosErrLine(c, p, st.err)
				ui.Button(c.Key(s.key("agent-improve-retry")), "重试").Shrink(0).OnClick(func() {
					a.cosAgentImproveRefresh(s)
				})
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
		lastValue, lastSub := "尚未运行", "WayLink 同步成功后会自动巡检"
		if sm.LastRun != nil {
			lastValue = orDash(sm.LastRun.AtLabel)
			lastSub = fmt.Sprintf("新建 %d · 更新 %d · 闭单 %d", sm.LastRun.Opened, sm.LastRun.Updated, sm.LastRun.Closed)
		}
		ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(8).Padding(4, 12, 4, 12).Children(func() {
			a.cosInvCard(c, s, p, "agent-open", "待处理工作项", itoa(sm.Tasks.Open)+" 项",
				fmt.Sprintf("共 %d 项 · 已关闭 %d", sm.Tasks.Total, sm.Tasks.Closed), sm.Tasks.Open > 0)
			a.cosInvCard(c, s, p, "agent-inventory", "库存核账", itoa(invCount)+" 项",
				fmt.Sprintf("来源负库存 %d 条", sm.Sources.NegativeInventory), false)
			a.cosInvCard(c, s, p, "agent-source", "源单补录", itoa(srcCount)+" 项",
				fmt.Sprintf("缺来源单号 %d 条（入库 %d / 出库 %d）",
					sm.Sources.SourceGap, sm.Sources.InboundMissing, sm.Sources.OutboundMissing),
				sm.Sources.SourceGap > 0)
			a.cosInvCard(c, s, p, "agent-last", "上次 Agent 巡检", lastValue, lastSub, false)
		})
		ui.Row(c).FillWidth().Shrink(0).Padding(4, 12, 4, 12).AlignItems(ui.Center).Gap(8).Children(func() {
			if s != nil && s.client != nil && s.client.cosCanOperate() {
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
					TextColor(p.MutedForeground).Shrink(0)
			}
			ui.Text(c, sm.Agent.AutoRun).FontSize(textXs).TextColor(p.MutedForeground).
				Grow(1).MinWidth(0).MaxLines(2).Wrap()
		})
		if st.runErr != "" {
			ui.Row(c).FillWidth().Shrink(0).Padding(0, 12, 0, 4).Children(func() { cosErrLine(c, p, st.runErr) })
		}
		ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Padding(4, 12, 2, 12).Children(func() {
			a.cosInvChip(c, s, p, "agent-kind-all", "全部 "+itoa(sm.Tasks.Total), st.kind == "", func() {
				a.cosAgentImproveSetKind(s, "")
			})
			a.cosInvChip(c, s, p, "agent-kind-inventory", "库存核账 "+itoa(invCount), st.kind == "inventory_reconcile", func() {
				a.cosAgentImproveSetKind(s, "inventory_reconcile")
			})
			a.cosInvChip(c, s, p, "agent-kind-source", "源单补录 "+itoa(srcCount), st.kind == "source_doc_missing", func() {
				a.cosAgentImproveSetKind(s, "source_doc_missing")
			})
		})
		ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Padding(2, 12, 4, 12).Children(func() {
			a.cosInvChip(c, s, p, "agent-status-open", "待处理 "+itoa(sm.Tasks.Open), st.status == "open", func() {
				a.cosAgentImproveSetStatus(s, "open")
			})
			a.cosInvChip(c, s, p, "agent-status-closed", "已关闭 "+itoa(sm.Tasks.Closed), st.status == "closed", func() {
				a.cosAgentImproveSetStatus(s, "closed")
			})
			a.cosInvChip(c, s, p, "agent-status-all", "全部状态 "+itoa(sm.Tasks.Total), st.status == "", func() {
				a.cosAgentImproveSetStatus(s, "")
			})
		})
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(4, 12, 10, 12).Children(func() {
				ui.Text(c, fmt.Sprintf("已加载 %d / 共 %d 条（Agent 最近巡检 %s）",
					len(st.rows), d.Total, lastValue)).
					FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 0)
				if len(st.rows) == 0 {
					if sm.Tasks.Total == 0 {
						cosEmptyLine(c, p, "还没有 Agent 工作项；点「运行 Agent 巡检」或等 WayLink 同步后自动生成")
					} else {
						cosEmptyLine(c, p, "当前筛选下没有工作项")
					}
				}
				for _, r := range st.rows {
					a.cosAgentImproveRow(c, s, p, r)
				}
				if st.moreErr != "" {
					cosErrLine(c, p, st.moreErr)
				}
				if len(st.rows) < d.Total {
					if st.moreLoading {
						ui.Text(c, "加载中…").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 4, 0)
					} else {
						ui.Button(c.Key(s.key("agent-improve-more")),
							fmt.Sprintf("加载更多（%d / %d）", len(st.rows), d.Total)).Shrink(0).
							OnClick(func() { a.cosAgentImproveLoad(s, false) })
					}
				}
				if len(d.Caveats) > 0 {
					ui.Column(c).FillWidth().Margin(8, 0, 0, 0).Gap(2).Children(func() {
						for _, cv := range d.Caveats {
							ui.Text(c, "· "+cv).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(2).Wrap()
						}
					})
				}
			})
		})
	})
}

func (a *App) cosAgentImproveRow(c *ui.Context, s *cosPanel, p *theme.Palette, r cosAgentImproveRow) {
	ui.Column(c).Key(s.key("agent-improve-"+r.ID)).FillWidth().Padding(8, 10).Margin(0, 0, 6, 0).
		Radius(radiusSm).Border(1, p.Border).Background(p.Card).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, r.KindLabel).FontSize(textXs).FontWeight(600).TextColor(p.Primary).Shrink(0).MaxLines(1)
			ui.Text(c, r.Title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			statusInk := p.Destructive
			if r.Status == "closed" {
				statusInk = p.MutedForeground
			}
			ui.Text(c, r.StatusLabel).FontSize(textXs).FontWeight(600).TextColor(statusInk).Shrink(0).MaxLines(1)
		})
		ui.Text(c, fmt.Sprintf("负责人 %s · 优先级 %s · 截止 %s", orDash(r.RoleLabel), orDash(r.PriorityLabel), orDash(r.DueLabel))).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
		if strings.TrimSpace(r.NextAction) != "" {
			ui.Text(c, "下一步："+r.NextAction).FontSize(textXs).TextColor(p.Foreground).
				Margin(2, 0, 0, 0).MaxLines(2).Wrap()
		}
		if strings.TrimSpace(r.LinkLabel) != "" {
			ui.Text(c, r.LinkLabel).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(2, 0, 0, 0).MaxLines(2).Wrap()
		}
		timeText := "Agent 建单 " + orDash(r.OpenedLabel) + " · 最后巡检 " + orDash(r.LastSyncedLabel)
		if r.Status == "closed" {
			timeText += " · 闭单 " + orDash(r.ClosedLabel)
		}
		ui.Text(c, timeText).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
		if r.Status == "open" {
			label, view := "去库存核账", "reconcile"
			if r.Kind == "source_doc_missing" {
				label, view = "去库存流水", "movement"
			}
			if mgBtn(c.Key(s.key("agent-improve-go-"+r.ID)), p, btnOpt{
				V: btnOutline, Sm: true, Label: label,
			}).Shrink(0).Margin(6, 0, 0, 0).Clicked() {
				a.cosAgentImproveGoInventory(s, view)
			}
		}
	})
}
