package app

// 工作台只读快照（R-17 / P0-1 第二增量）：我的工作 / 总览建议条 / 价值流看板共用同一份「截至 HH:MM」。
//
// 数据源：GET /v1/tenants/{t}/workbench-snapshot
//   → {snapshot_id, as_of, as_of_label, refresh_seconds(60), stale_after_seconds(120),
//      counts{...}, total, delegations[...], sync{available,last_sync_at,delay_minutes,source_stale}, note}
//
// 规则：60s 自动刷新 + 手动刷新（我的工作头部「刷新」复用）；超过 2 个周期（2min）置灰；
// 源端同步延迟 >60 分钟 → 标 R1 数据运维卡（不是置灰）。只读；本文件不写任何数据。

import (
	"fmt"
	"time"
)

type cosWorkbenchSync struct {
	Available    bool   `json:"available"`
	LastSyncAt   string `json:"last_sync_at"`
	DelayMinutes *int   `json:"delay_minutes"`
	SourceStale  bool   `json:"source_stale"`
}

type cosWorkbenchSnapshot struct {
	SnapshotID        string                `json:"snapshot_id"`
	AsOf              string                `json:"as_of"`
	AsOfLabel         string                `json:"as_of_label"`
	RefreshSeconds    int                   `json:"refresh_seconds"`
	StaleAfterSeconds int                   `json:"stale_after_seconds"`
	Counts            map[string]int        `json:"counts"`
	Total             int                   `json:"total"`
	Delegations       []cosDelegation       `json:"delegations"`
	Cards             []cosConfirmationCard `json:"cards"`
	PendingCards      int                   `json:"pending_cards"`
	Sync              cosWorkbenchSync      `json:"sync"`
	ValueStream       *cosValueStream       `json:"value_stream"`
	Note              string                `json:"note"`
}

type cosWorkbenchState struct {
	tenant    string
	loading   bool
	err       string
	data      *cosWorkbenchSnapshot
	fetchedAt time.Time
	gen       int
	nudging   map[string]bool
	nudgeErr  string
	// P0-1 第四增量：委托卡内嵌详情/回执（不跳页）+ 下一步建议展开态。
	details       map[string]*cosDelegationDetailResp
	detailLoading map[string]bool
	detailErr     map[string]string
	detailOpen    map[string]bool
	hintOpen      map[string]bool
	// P0-2 价值流看板（V-01）：include=value_stream 时由快照一并返回；wantStream 由总览置位。
	wantStream bool
	streamOpen map[string]bool
	// P0-3 前端接入：待确认卡批准/驳回进行中 + 错误文本。
	cardBusy map[string]bool
	cardErr  string
	// 第1增量：最近一次待确认卡决定的真实结果（按租户隔离；只展示后端 write_status，不假报源端已刷新）。
	cardResults map[string]string
	// P0-2 第三增量：看板环下钻——完整问题单列表（按环懒加载）。
	issues        map[string]*cosValueStreamIssues
	issuesLoading map[string]bool
	issuesErr     map[string]string
}

var cosWorkbenchSt *cosWorkbenchState

func (st *cosWorkbenchState) ensureMaps() {
	if st.nudging == nil {
		st.nudging = map[string]bool{}
	}
	if st.details == nil {
		st.details = map[string]*cosDelegationDetailResp{}
	}
	if st.detailLoading == nil {
		st.detailLoading = map[string]bool{}
	}
	if st.detailErr == nil {
		st.detailErr = map[string]string{}
	}
	if st.detailOpen == nil {
		st.detailOpen = map[string]bool{}
	}
	if st.hintOpen == nil {
		st.hintOpen = map[string]bool{}
	}
	if st.streamOpen == nil {
		st.streamOpen = map[string]bool{}
	}
	if st.cardBusy == nil {
		st.cardBusy = map[string]bool{}
	}
	if st.cardResults == nil {
		st.cardResults = map[string]string{}
	}
	if st.issues == nil {
		st.issues = map[string]*cosValueStreamIssues{}
	}
	if st.issuesLoading == nil {
		st.issuesLoading = map[string]bool{}
	}
	if st.issuesErr == nil {
		st.issuesErr = map[string]string{}
	}
}

func cosWorkbenchGet() *cosWorkbenchState {
	if cosWorkbenchSt == nil {
		cosWorkbenchSt = &cosWorkbenchState{}
	}
	cosWorkbenchSt.ensureMaps()
	return cosWorkbenchSt
}

// cosWorkbenchSnapshot 拉工作台快照（只读）。
func (c *cosClient) cosWorkbenchSnapshot(includeStream bool) (*cosWorkbenchSnapshot, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	path := "/v1/tenants/" + tenant + "/workbench-snapshot"
	if includeStream {
		path += "?include=value_stream"
	}
	resp, err := c.do("GET", path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		if resp.StatusCode == 404 {
			return nil, cosErrf(404, "当前租户没有工作台快照数据源")
		}
		return nil, cosErrf(resp.StatusCode, "工作台快照拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosWorkbenchSnapshot
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (a *App) cosWorkbenchEnsure(s *cosPanel) {
	st := cosWorkbenchGet()
	if s == nil || s.client == nil || s.client.hc == nil || st.loading {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	if st.tenant == cur && (st.data != nil || st.err != "") {
		return
	}
	a.cosWorkbenchLoad(s)
}

func (a *App) cosWorkbenchLoad(s *cosPanel) {
	st := cosWorkbenchGet()
	if s == nil || s.client == nil || s.client.hc == nil || st.loading {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	st.gen++
	gen := st.gen
	st.loading, st.err = true, ""
	client := s.client
	go func() {
		d, err := client.cosWorkbenchSnapshot(st.wantStream)
		a.cosMutateState(s, func() {
			if cur2, _ := client.tenantInfo(); cur2 != cur || st.gen != gen {
				return
			}
			st.loading = false
			if err != nil {
				st.err, st.data = err.Error(), nil
				return
			}
			st.data, st.err, st.tenant, st.fetchedAt = d, "", cur, time.Now()
		})
	}()
}

// cosWorkbenchRefresh 手动刷新（我的工作头部「刷新」/催办成功后）。
func (a *App) cosWorkbenchRefresh(s *cosPanel) {
	st := cosWorkbenchGet()
	if st.loading {
		return
	}
	st.tenant, st.data, st.err = "", nil, ""
	a.cosWorkbenchEnsure(s)
}

// cosWorkbenchAutoRefresh 每帧轻量检查：距上次拉取达到 refresh_seconds（默认 60s）就重拉一次。
// loading 期间不重复触发；无 http client 的本地/测试通道不拉。
func (a *App) cosWorkbenchAutoRefresh(s *cosPanel) {
	st := cosWorkbenchGet()
	if st.loading || st.data == nil || s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" || cur != st.tenant {
		return
	}
	refresh := st.data.RefreshSeconds
	if refresh <= 0 {
		refresh = 60
	}
	if time.Since(st.fetchedAt) >= time.Duration(refresh)*time.Second {
		a.cosWorkbenchLoad(s)
	}
}

// cosWorkbenchHeader 快照头：截至 HH:MM + 刷新周期 + 源端延迟提示；stale=超过 2 个周期（置灰）。
func cosWorkbenchHeader(st *cosWorkbenchState) (text string, stale bool) {
	if st == nil || st.data == nil {
		return "", false
	}
	label := st.data.AsOfLabel
	if label == "" {
		label = "—"
	}
	refresh := st.data.RefreshSeconds
	if refresh <= 0 {
		refresh = 60
	}
	staleAfter := st.data.StaleAfterSeconds
	if staleAfter <= 0 {
		staleAfter = 120
	}
	text = fmt.Sprintf("快照截至 %s · %ds 自动刷新", label, refresh)
	if !st.fetchedAt.IsZero() && time.Since(st.fetchedAt) > time.Duration(staleAfter)*time.Second {
		stale = true
		text += " · 已超过 2 个周期，等待刷新"
	}
	if st.data.Sync.Available && st.data.Sync.SourceStale {
		msg := " · 源端同步延迟"
		if st.data.Sync.DelayMinutes != nil {
			msg = fmt.Sprintf(" · 源端同步延迟 %d 分钟", *st.data.Sync.DelayMinutes)
		}
		text += msg + "，需数据运维核实（R1）"
	}
	return text, stale
}
