package app

// 资源池状态卡（P0-1 余下 / A-agent §8.3）：替代「智能体团队」里的假成员形象。
//
// 数据源（只读）：GET /v1/tenants/{t}/resource-pool
//   → {execution_resources, in_progress, queued, closed, released_today, reattached_today,
//      released_reattach_today, top_business_line, business_lines[], resources[],
//      scheduling_logs_total, counts{}, note}
//
// P0 只有一个单进程「流程控制执行器」；池化调度与调度日志后置（D-09 待拍）。
// 五字段：执行资源数 / 在办 / 排队 / 今日释放·重挂 / 业务线占用最多。只读，不写数据。

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosResourcePoolResource struct {
	ResourceID   string `json:"resource_id"`
	ResourceKey  string `json:"resource_key"`
	Name         string `json:"name"`
	Kind         string `json:"kind"`
	BusinessLine string `json:"business_line"`
	Executors    int    `json:"executors"`
	Note         string `json:"note"`
}

type cosResourcePoolLine struct {
	Ring  string `json:"ring"`
	Label string `json:"label"`
	Open  int    `json:"open"`
}

type cosResourcePoolSummary struct {
	ExecutionResources    int                       `json:"execution_resources"`
	InProgress            int                       `json:"in_progress"`
	Queued                int                       `json:"queued"`
	Closed                int                       `json:"closed"`
	ReleasedToday         int                       `json:"released_today"`
	ReattachedToday       int                       `json:"reattached_today"`
	ReleasedReattachToday int                       `json:"released_reattach_today"`
	TopBusinessLine       *cosResourcePoolLine      `json:"top_business_line"`
	BusinessLines         []cosResourcePoolLine     `json:"business_lines"`
	Resources             []cosResourcePoolResource `json:"resources"`
	SchedulingLogsTotal   int                       `json:"scheduling_logs_total"`
	Note                  string                    `json:"note"`
}

type cosResourcePoolState struct {
	tenant  string
	loading bool
	err     string
	data    *cosResourcePoolSummary
	gen     int
}

var cosResourcePoolSt *cosResourcePoolState

func cosResourcePoolGet() *cosResourcePoolState {
	if cosResourcePoolSt == nil {
		cosResourcePoolSt = &cosResourcePoolState{}
	}
	return cosResourcePoolSt
}

func (c *cosClient) cosResourcePool() (*cosResourcePoolSummary, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	resp, err := c.do("GET", "/v1/tenants/"+tenant+"/resource-pool", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		if resp.StatusCode == 404 {
			return nil, cosErrf(404, "当前租户没有资源池数据源")
		}
		return nil, cosErrf(resp.StatusCode, "资源池拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosResourcePoolSummary
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (a *App) cosResourcePoolEnsure(s *cosPanel) {
	st := cosResourcePoolGet()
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
	a.cosResourcePoolLoad(s)
}

func (a *App) cosResourcePoolLoad(s *cosPanel) {
	st := cosResourcePoolGet()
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
	st.tenant = cur
	client := s.client
	go func() {
		d, err := client.cosResourcePool()
		a.cosMutateState(s, func() {
			if cur2, _ := client.tenantInfo(); cur2 != cur || st.gen != gen {
				return
			}
			st.loading = false
			if err != nil {
				st.err, st.data = err.Error(), nil
				return
			}
			st.data, st.err = d, ""
		})
	}()
}

// cosResourcePoolSummaryText 总览摘要行（总览只放摘要；完整卡在我的工作 → 智能体团队 · 团队）。
func cosResourcePoolSummaryText(rp *cosResourcePoolSummary) string {
	if rp == nil {
		return ""
	}
	top := "—"
	if rp.TopBusinessLine != nil && rp.TopBusinessLine.Ring != "" {
		top = fmt.Sprintf("%s %s（%d 单）", rp.TopBusinessLine.Ring, rp.TopBusinessLine.Label, rp.TopBusinessLine.Open)
	}
	return fmt.Sprintf("资源池：执行资源 %d · 在办 %d · 排队 %d · 今日释放/重挂 %d · 占用最多 %s（池化调度后置 D-09；完整卡在我的工作 → 智能体团队 · 团队）",
		rp.ExecutionResources, rp.InProgress, rp.Queued, rp.ReleasedReattachToday, top)
}

// cosResourcePoolCard 资源池五字段卡（只读）：执行资源数 / 在办 / 排队 / 今日释放·重挂 / 业务线占用最多。
func (a *App) cosResourcePoolCard(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosResourcePoolEnsure(s)
	st := cosResourcePoolGet()
	if st.err != "" && st.data == nil {
		cosErrLine(c, p, st.err)
		return
	}
	if st.data == nil {
		ui.Text(c, "资源池加载中…").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
		return
	}
	rp := st.data
	topValue, topSub := "—", "暂无未闭单委托"
	if rp.TopBusinessLine != nil && rp.TopBusinessLine.Ring != "" {
		topValue = rp.TopBusinessLine.Ring
		topSub = fmt.Sprintf("%s · %d 单在办", rp.TopBusinessLine.Label, rp.TopBusinessLine.Open)
	}
	ui.Row(c).FillWidth().Wrap().Gap(8).Margin(4, 0, 0, 0).Children(func() {
		a.cosInvCard(c, s, p, "rp-exec", "执行资源数", fmt.Sprintf("%d", rp.ExecutionResources),
			"单进程流程控制（D-09 池化后置）", false)
		a.cosInvCard(c, s, p, "rp-inprogress", "在办", fmt.Sprintf("%d", rp.InProgress),
			"已受托/等回读/挂起/升维", false)
		a.cosInvCard(c, s, p, "rp-queued", "排队", fmt.Sprintf("%d", rp.Queued),
			"待受托（pending）", false)
		a.cosInvCard(c, s, p, "rp-release", "今日释放·重挂", fmt.Sprintf("%d", rp.ReleasedReattachToday),
			fmt.Sprintf("释放 %d · 重挂 %d", rp.ReleasedToday, rp.ReattachedToday), false)
		a.cosInvCard(c, s, p, "rp-top", "业务线占用最多", topValue, topSub, false)
	})
	if rp.Note != "" {
		ui.Text(c, rp.Note).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
	}
	for _, r := range rp.Resources {
		meta := fmt.Sprintf("%s · %s · 业务线 %s · 执行资源 %d · %s", r.ResourceID, r.Name, r.BusinessLine, r.Executors, r.Note)
		ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	if len(rp.BusinessLines) > 0 {
		line := ""
		for i, bl := range rp.BusinessLines {
			if i > 0 {
				line += "；"
			}
			line += fmt.Sprintf("%s %s %d 单", bl.Ring, bl.Label, bl.Open)
		}
		ui.Text(c, "业务线占用："+line).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	ui.Text(c, fmt.Sprintf("调度日志 %d 条（池化调度后置 D-09；委托催办/回读留痕在分析 → 工作账本后续接入）", rp.SchedulingLogsTotal)).
		FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
}
