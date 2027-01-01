package app

// 无人车版「今日运营」（2026-12-28 创始人：「运营主要还是经营指标 任务指标 整体订单和
// 任务进行情况 不论是无人车还是盛包」）。
//
// 背景：盛包专属的 operations-brief 在无人车租户 404（今日运营/订单/KPI 被可用性裁掉），
// 无人车租户的今日运营是空的。真值（curl TEN-2304 2026-12-28 + openapi 参数核对）：
//   GET /v1/tenants/{t}/platform/tasks[?day=] → {day, total:421, counts:{enroute:7,
//       completed:227, cancelled:181, planned:6}, effective_counts:{…}, items:[{task_no,
//       task_date, status, effective_status, planned_depart_at, completed_at, plate_no,
//       vehicle_code, origin, dest, …}], read_only, source}
//   GET /v1/tenants/{t}/platform/vehicle-summary → {total:97, counts:{offline:29, online:48,
//       charging:20}, maintenance:2, low_battery:15, read_only, source}
//   GET /v1/tenants/{t}/screen-brief[?screen=home&day=] → {title, day, generated_at,
//       lines:[{tone: warn|ok|info, text}], source}（两租户都有）
//   · platform/tasks、vehicle-summary：无人车 200，盛包 403 FEATURE_NOT_AVAILABLE → 只看可用性走。
//   · 盛包仍走 operations-brief（cosBriefContent 原路不动）。
// 红线：只读 GET；不新造写口；缺数据如实「—」不编。

import (
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ---- 数据模型 ----

type cosPlatformTask struct {
	TaskNo             string `json:"task_no"`
	TaskDate           string `json:"task_date"`
	Status             string `json:"status"`
	EffectiveStatus    string `json:"effective_status"`
	PlannedDepartAt    string `json:"planned_depart_at"`
	CompletedAt        string `json:"completed_at"`
	PlateNo            string `json:"plate_no"`
	VehicleCode        string `json:"vehicle_code"`
	Origin             string `json:"origin"`
	Dest               string `json:"dest"`
	TaskID             int    `json:"task_id"`
	ArrivedAt          string `json:"arrived_at"`
	UnloadedAt         string `json:"unloaded_at"`
	Billing            int    `json:"billing"` // OP- 空车判定（billing=0）
	CanProxyUnload     *bool  `json:"can_proxy_unload"`
	ProxyUnloadWhy     string `json:"proxy_unload_why"`
	UnloadTargetTaskID int    `json:"unload_target_task_id"`
	UnloadTargetTaskNo string `json:"unload_target_task_no"`
	// 平台行另有 unload_target_can_proxy_unload / unload_target_proxy_unload_why：
	// 有货单代点目标分支（confirm 目标与自身 task_id 不同），2026-12-29 与后端
	// pending_unload_candidate 同口径时用到。
	UnloadTargetCanProxyUnload *bool  `json:"unload_target_can_proxy_unload"`
	UnloadTargetProxyUnloadWhy string `json:"unload_target_proxy_unload_why"`
}

type cosPlatformTasks struct {
	Day             string            `json:"day"`
	Total           int               `json:"total"`
	Counts          map[string]int    `json:"counts"`
	EffectiveCounts map[string]int    `json:"effective_counts"`
	Items           []cosPlatformTask `json:"items"`
	ReadOnly        bool              `json:"read_only"`
	Source          string            `json:"source"`
}

type cosVehicleSummary struct {
	Total       int            `json:"total"`
	Counts      map[string]int `json:"counts"`
	Maintenance int            `json:"maintenance"`
	LowBattery  int            `json:"low_battery"`
	Source      string         `json:"source"`
}

type cosScreenBriefLine struct {
	Tone string `json:"tone"`
	Text string `json:"text"`
}

type cosScreenBrief struct {
	Title       string               `json:"title"`
	Day         string               `json:"day"`
	GeneratedAt string               `json:"generated_at"`
	Lines       []cosScreenBriefLine `json:"lines"`
	Source      string               `json:"source"`
}

// ---- 客户端只读方法 ----

func (c *cosClient) getTenantJSON(path string, out any, errLabel string) error {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return fmt.Errorf("未登录")
	}
	resp, err := c.do("GET", "/v1/tenants/"+tenant+path, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		if resp.StatusCode == 404 || resp.StatusCode == 403 {
			return cosErrf(resp.StatusCode, "%s不可用（HTTP %d）", errLabel, resp.StatusCode)
		}
		return cosErrf(resp.StatusCode, "%s拉取失败（HTTP %d）", errLabel, resp.StatusCode)
	}
	return decodeJSONBody(resp.Body, out)
}

func (c *cosClient) platformTasks() (*cosPlatformTasks, error) {
	var out cosPlatformTasks
	if err := c.getTenantJSON("/platform/tasks", &out, "平台任务"); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) vehicleSummary() (*cosVehicleSummary, error) {
	var out cosVehicleSummary
	if err := c.getTenantJSON("/platform/vehicle-summary", &out, "车辆概况"); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) screenBrief() (*cosScreenBrief, error) {
	var out cosScreenBrief
	if err := c.getTenantJSON("/screen-brief", &out, "值班解释"); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- 状态（包级单例）----

type cosUnmannedState struct {
	tenant  string
	loading bool
	err     string
	tasks   *cosPlatformTasks
	veh     *cosVehicleSummary
	screen  *cosScreenBrief
	search  string // 任务本地搜索（后端 platform/tasks 只有 day 参数，无关键词）
}

var cosUnmannedSt *cosUnmannedState

func cosUnmannedGet() *cosUnmannedState {
	if cosUnmannedSt == nil {
		cosUnmannedSt = &cosUnmannedState{}
	}
	return cosUnmannedSt
}

// cosUnmannedEnsure 拉无人车今日运营三件套（幂等；换租户重拉）。
func (a *App) cosUnmannedEnsure(s *cosPanel) {
	st := cosUnmannedGet()
	cur, _ := s.client.tenantInfo()
	// 换租户清掉旧租户的任务搜索词；cosUnmannedReload 会把 tenant 置空再重拉，此时不清。
	if st.tenant != "" && st.tenant != cur {
		st.search = ""
	}
	if st.loading {
		return
	}
	if st.tasks != nil && st.tenant == cur {
		return
	}
	c := s.client
	if c == nil {
		return
	}
	if c.hc == nil {
		// 测试/未登录态没有 HTTP 客户端：不拉取，避免空指针；真实运行态必有 hc。
		return
	}
	st.loading, st.err, st.tenant = true, "", cur
	go func() {
		tasks, e1 := c.platformTasks()
		var veh *cosVehicleSummary
		var screen *cosScreenBrief
		if e1 == nil {
			veh, _ = c.vehicleSummary()
			screen, _ = c.screenBrief()
		}
		a.cosMutateState(s, func() {
			st.loading = false
			if e1 != nil {
				st.err = e1.Error()
				return
			}
			st.tasks, st.veh, st.screen, st.err = tasks, veh, screen, ""
		})
	}()
}

// cosUnmannedReload 强制重拉无人车今日运营三件套（写动作成功后刷新状态用）。
func (a *App) cosUnmannedReload(s *cosPanel) {
	st := cosUnmannedGet()
	a.cosMutateState(s, func() {
		st.tasks, st.veh, st.screen, st.err, st.loading, st.tenant = nil, nil, nil, "", false, ""
	})
	a.cosUnmannedEnsure(s)
}

// cosUnmannedAvailable 该租户是否走无人车版今日运营（无 brief 数据源但有 platform/tasks）。
// 用当前租户可用性缓存 + 已在手的无人车数据判定：不额外发请求。
func cosUnmannedAvailable() bool {
	st := cosUnmannedGet()
	return st.tasks != nil && st.err == ""
}

// ---- 纯函数 ----

// cosPlatformTaskStatusLabel 平台任务状态中文（counts 键真值：planned/enroute/completed/cancelled）。
func cosPlatformTaskStatusLabel(st string) string {
	switch st {
	case "planned":
		return "计划"
	case "enroute":
		return "在途"
	case "completed":
		return "已完成"
	case "cancelled":
		return "已取消"
	case "":
		return "—"
	}
	return st
}

// cosPlatformTaskStatusInk 任务状态语义色：在途=Primary；计划=琥珀；完成=绿；取消=灰。
func cosPlatformTaskStatusInk(p *theme.Palette, st string) ui.Color {
	switch st {
	case "completed":
		return cosIndGreen(p)
	case "cancelled":
		return p.MutedForeground
	case "planned":
		return cvIndAmber(p)
	}
	return p.Primary
}

// cosPlatformTaskMatchesSearch 任务本地搜索：任务号/任务 ID/车牌/车辆编号/起终点/状态中文/状态原值。
// 后端 platform/tasks 没有关键词参数 → 只在当前已加载的今日任务里过滤（UI 如实标注）。纯函数，测试靶。
func cosPlatformTaskMatchesSearch(t cosPlatformTask, q string) bool {
	hay := []string{t.TaskNo, t.PlateNo, t.VehicleCode, t.Origin, t.Dest,
		t.Status, t.EffectiveStatus, cosPlatformTaskStatusLabel(t.Status), cosPlatformTaskStatusLabel(t.EffectiveStatus)}
	if t.TaskID > 0 {
		hay = append(hay, itoa(t.TaskID))
	}
	return cosMatchText(q, hay...)
}

// cosSearchTasks 在当日全部已加载任务里按关键词过滤（不再只看「进行中/待发」前 10 条）：
// 已完成/已取消任务也能被搜到；结果按 在途→待发→已完成→已取消→其它 排序，同状态按计划发车时间升序。
// 空查询返回 nil（调用方保留原「进行中与待发」视图）。纯函数，测试靶。
func cosSearchTasks(items []cosPlatformTask, q string) []cosPlatformTask {
	q = strings.TrimSpace(q)
	if q == "" {
		return nil
	}
	out := make([]cosPlatformTask, 0, len(items))
	for _, tk := range items {
		if cosPlatformTaskMatchesSearch(tk, q) {
			out = append(out, tk)
		}
	}
	rank := func(t cosPlatformTask) int {
		st := t.EffectiveStatus
		if st == "" {
			st = t.Status
		}
		switch st {
		case "enroute":
			return 0
		case "planned":
			return 1
		case "completed":
			return 2
		case "cancelled":
			return 3
		}
		return 4
	}
	sort.SliceStable(out, func(i, j int) bool {
		if rank(out[i]) != rank(out[j]) {
			return rank(out[i]) < rank(out[j])
		}
		return out[i].PlannedDepartAt < out[j].PlannedDepartAt
	})
	return out
}

// cosActiveTasks 从平台任务里挑「进行中/待发」（enroute 在前、planned 次之），
// 每类按计划发车时间升序；最多 n 条。纯函数，测试靶。
func cosActiveTasks(items []cosPlatformTask, n int) []cosPlatformTask {
	var act []cosPlatformTask
	for _, t := range items {
		st := t.EffectiveStatus
		if st == "" {
			st = t.Status
		}
		if st == "enroute" || st == "planned" {
			act = append(act, t)
		}
	}
	rank := func(t cosPlatformTask) int {
		st := t.EffectiveStatus
		if st == "" {
			st = t.Status
		}
		if st == "enroute" {
			return 0
		}
		return 1
	}
	sort.SliceStable(act, func(i, j int) bool {
		if rank(act[i]) != rank(act[j]) {
			return rank(act[i]) < rank(act[j])
		}
		return act[i].PlannedDepartAt < act[j].PlannedDepartAt
	})
	if n > 0 && len(act) > n {
		act = act[:n]
	}
	return act
}

// cosToneInk screen-brief line tone → 语义色（warn 琥珀 / ok 绿 / 其余灰）。
func cosToneInk(p *theme.Palette, tone string) ui.Color {
	switch tone {
	case "warn":
		return cvIndAmber(p)
	case "ok", "good":
		return cosIndGreen(p)
	case "error":
		return p.Destructive
	}
	return p.MutedForeground
}

// ---- 视图 ----

// cosUnmannedBriefContent 无人车版「今日运营」：任务指标 + 车辆指标 + 值班解释 + 进行中任务。
func (a *App) cosUnmannedBriefContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosUnmannedEnsure(s)
	st := cosUnmannedGet()
	meta := ""
	if st != nil && st.tasks != nil {
		meta = "数据日 " + orDash(st.tasks.Day) + " · 来源 " + orDash(st.tasks.Source) + "（只读）"
	}
	// 右栏嵌入态由 activity bar 胶囊显示模块名，这里用盛包同款 cosOrcaHeader（44px）只显示
	// 数据日/来源，避免「今日运营」标题重复；独立页仍显示完整标题。
	cosOrcaHeader(c, s, p, "uvd-brief", "今日运营 · 任务与车辆（无人车）", meta, "", nil, nil, "", nil, nil)
	if st.err != "" {
		ui.Column(c).Padding(12).Children(func() {
			cosErrLine(c, p, st.err)
		})
		return
	}
	if st.tasks == nil {
		cosLoadingLine(c, p)
		return
	}
	t, v := st.tasks, st.veh
	// 低电量/任务延误报警（有告警才显红；无告警显示绿色正常；数据只读）。
	a.cosOpsAlertsBanner(c, s, p)
	// 顶部指标带（三段等高：值/副行；缺数据「—」不编）
	vehOnline, vehCharging, vehOffline := 0, 0, 0
	if v != nil {
		vehOnline = v.Counts["online"]
		vehCharging = v.Counts["charging"]
		vehOffline = v.Counts["offline"]
	}
	m := []cosMetric{
		{Label: "今日任务", Value: fmt.Sprintf("%d", t.Total),
			Delta: fmt.Sprintf("完成 %d · 取消 %d", t.Counts["completed"], t.Counts["cancelled"])},
		{Label: "进行中", Value: fmt.Sprintf("%d", t.Counts["enroute"]),
			Delta: fmt.Sprintf("计划待发 %d", t.Counts["planned"])},
	}
	if v != nil {
		m = append(m,
			cosMetric{Label: "车辆", Value: fmt.Sprintf("%d", v.Total),
				Delta: fmt.Sprintf("在线 %d · 充电 %d · 离线 %d", vehOnline, vehCharging, vehOffline)},
			cosMetric{Label: "低电车辆", Value: fmt.Sprintf("%d", v.LowBattery),
				Delta: fmt.Sprintf("维保 %d 台", v.Maintenance)},
		)
	}
	// 静态汇总条：今日任务/进行中/车辆/低电车辆。原 cosMetricStrip 大卡在 480–509px 右栏占约 180px
	// （且这些只是静态说明、没有点击动作），2027-01-01 创始人截图反馈压住下方任务列表/改车/装卸。
	// 改为紧凑内联摘要（仍全部真实字段+副注；窄栏自动换行，不再抢走下方可操作区的可视高度）。
	a.cosUVDSummaryStrip(c, p, m)

	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).Padding(12).Children(func() {
			// 值班解释（screen-brief lines；tone 语义色点 + 原文）
			if sc := st.screen; sc != nil && len(sc.Lines) > 0 {
				a.cosBriefCard(c, p, func() {
					ui.Text(c, sc.Title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground)
					for _, ln := range sc.Lines {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
							ui.Box(c).Width(6).Height(6).Radius(3).Background(cosToneInk(p, ln.Tone))
							ui.Text(c, ln.Text).FontSize(textXs).LineHeight(lhXs).TextColor(p.Foreground).
								Grow(1).MinWidth(0).Wrap()
						})
					}
				})
			}
			// 整体任务进行情况：无搜索词时 = 进行中/待发任务（enroute 在前、计划发车升序；最多 10 条）；
			// 有搜索词时 = 当日全部已加载任务里匹配项（含已完成/已取消），不再先截前 10 条。
			act := cosActiveTasks(t.Items, 10)
			q := strings.TrimSpace(st.search)
			// 本地搜索（后端没有关键词参数 → 仅当日已加载任务本地过滤）
			ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Margin(8, 0, 0, 0).Children(func() {
				cosListSearchInput(c, p, s.key("unmanned"), "搜索", "搜任务号 / 车牌 / 起终点 / 状态", &st.search, nil)
				if q != "" {
					cosLocalFilterNote(c, p, fmt.Sprintf("后端任务接口没有关键词参数——仅搜今日已加载任务（数据日 %s）；不搜历史/跨日。", orDash(t.Day)))
				}
			})
			a.cosBriefCard(c, p, func() {
				if q != "" {
					matched := cosSearchTasks(t.Items, q)
					ui.Text(c, fmt.Sprintf("今日任务 · 匹配 %d 条（今日共 %d）", len(matched), t.Total)).
						FontSize(textSm).FontWeight(600).TextColor(p.Foreground)
					if len(matched) == 0 {
						ui.Text(c, fmt.Sprintf("今日任务里没有匹配“%s”（已搜今日全部 %d 条）", q, t.Total)).
							FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
						return
					}
					for _, tk := range matched {
						a.cosUnmannedBriefTaskRow(c, s, p, tk, true)
					}
					return
				}
				ui.Text(c, fmt.Sprintf("进行中与待发任务 · %d 条（今日共 %d）", len(act), t.Total)).
					FontSize(textSm).FontWeight(600).TextColor(p.Foreground)
				if len(act) == 0 {
					ui.Text(c, "当前没有在途或待发任务").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
					return
				}
				for _, tk := range act {
					a.cosUnmannedBriefTaskRow(c, s, p, tk, false)
				}
			})
			// 排车 / 派车 / 换车 / 装卸确认（2026-12-28 创始人「在客户端实现排车、派车、换车和装卸确认」）
			a.cosOpsCard(c, s, p, t)

		})
	})
}

// cosUVDSummaryStrip 无人车今日运营的紧凑静态汇总条（无点击动作，纯 info）：
// 每项同一行「标签 + 数值 + 真实副注」，窄右栏自动换行；对齐既有 textXs/textSm 字阶，
// 不使用 cosMetricStrip 的大数字卡占位。保持全部真实字段，不编造/不隐藏 0。
func (a *App) cosUVDSummaryStrip(c *ui.Context, p *theme.Palette, metrics []cosMetric) {
	if len(metrics) == 0 {
		return
	}
	ui.Column(c).FillWidth().Shrink(0).Padding(0, 10, 6, 10).Children(func() {
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(10).Padding(5, 8).Radius(radiusSm).
			Border(1, p.Border.Alpha(0.55)).Background(p.Muted.Alpha(0.18)).Children(func() {
			for _, m := range metrics {
				m := m
				ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
					ui.Text(c, m.Label).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
					ui.Text(c, m.Value).FontSize(textSm).FontWeight(650).TextColor(p.Foreground).Shrink(0).MaxLines(1)
					if d := strings.TrimSpace(m.Delta); d != "" {
						ui.Text(c, d).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
					}
				})
			}
		})
	})
}

// cosUnmannedBriefTaskRow 今日运营任务行（原「进行中/待发」与搜索结果共用）：
// 任务号、状态徽标、车牌、起终点；搜索时对已完成任务优先展示完成时间。
func (a *App) cosUnmannedBriefTaskRow(c *ui.Context, s *cosPanel, p *theme.Palette, tk cosPlatformTask, searchResult bool) {
	stt := tk.EffectiveStatus
	if stt == "" {
		stt = tk.Status
	}
	timeRaw := tk.PlannedDepartAt
	if searchResult && stt == "completed" && tk.CompletedAt != "" {
		timeRaw = tk.CompletedAt
	}
	ui.Column(c.Key(s.key("unmanned-act-"+tk.TaskNo))).FillWidth().Padding(7, 9).Margin(0, 4, 0, 0).
		Radius(radiusSm).Border(1, p.Border.Alpha(0.75)).Background(p.Card).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, orDash(tk.TaskNo)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Shrink(0).MaxLines(1)
					g2Badge(c, cosPlatformTaskStatusLabel(stt), cosPlatformTaskStatusInk(p, stt), ui.Color{}, p.Border)
					ui.Text(c, orDash(tk.PlateNo)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
				})
				ui.Text(c, orDash(tk.Origin)+" → "+orDash(tk.Dest)).FontSize(textXs).TextColor(p.MutedForeground).
					MaxLines(1).Ellipsis("…")
			})
			if timeRaw != "" {
				ui.Text(c, cosalertsTime(timeRaw)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			}
		})
	})
}

// cosUnmannedBriefTry briefErr 时的无人车回退：brief 报「盛包专属数据源」不可用时，
// 若 platform/tasks 数据源可用 → 渲染无人车版今日运营并返回 true（加载中先骨架也 true）；
// 不可用（403 → st.err 落定）或其它错误 → false，让调用方走原错误行。
func (a *App) cosUnmannedBriefTry(c *ui.Context, s *cosPanel, p *theme.Palette) bool {
	st := cosUnmannedGet()
	if st.err != "" {
		return false
	}
	if st.tasks == nil && !st.loading {
		if !strings.Contains(s.briefErr, "盛包") {
			return false // 不是「盛包专属数据源」类错误（网络/5xx）→ 不切无人车版
		}
		a.cosUnmannedEnsure(s)
	}
	if st.tasks != nil || st.loading {
		a.cosUnmannedBriefContent(c, s, p)
		return true
	}
	return false
}
