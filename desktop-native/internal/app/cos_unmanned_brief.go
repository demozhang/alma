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
	"io"
	"sort"
	"strings"
	"time"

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
	DispatchedAt       string `json:"dispatched_at"`
	EnrouteAt          string `json:"enroute_at"`
	CancelledAt        string `json:"cancelled_at"`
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
		// 保留响应体（RFC7807 code/detail/request_id）给中文映射与诊断标识；主文案仍走 cosHumanErrorText。
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		detail := strings.TrimSpace(string(b))
		if resp.StatusCode == 404 || resp.StatusCode == 403 {
			if detail != "" {
				return cosErrf(resp.StatusCode, "%s不可用（HTTP %d）：%s", errLabel, resp.StatusCode, detail)
			}
			return cosErrf(resp.StatusCode, "%s不可用（HTTP %d）", errLabel, resp.StatusCode)
		}
		if detail != "" {
			return cosErrf(resp.StatusCode, "%s拉取失败（HTTP %d）：%s", errLabel, resp.StatusCode, detail)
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
	tenant     string
	loading    bool
	err        string
	tasks      *cosPlatformTasks
	veh        *cosVehicleSummary
	screen     *cosScreenBrief
	search     string // 任务本地搜索（后端 platform/tasks 只有 day 参数，无关键词）
	fetchedAt  time.Time
	partialErr string // 车辆概况/值班解释等部分数据未取到（不当作空态）
	copyNote   string // 最近一次复制回执（可见反馈）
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
		var partial []string
		if e1 == nil {
			if v, e2 := c.vehicleSummary(); e2 != nil {
				partial = append(partial, "车辆概况")
			} else {
				veh = v
			}
			if sc, e3 := c.screenBrief(); e3 != nil {
				partial = append(partial, "值班解释")
			} else {
				screen = sc
			}
		}
		a.cosMutateState(s, func() {
			st.loading = false
			if e1 != nil {
				st.err = e1.Error()
				return
			}
			st.tasks, st.veh, st.screen, st.err = tasks, veh, screen, ""
			st.fetchedAt = time.Now()
			st.partialErr = strings.Join(partial, "、")
		})
	}()
}

// cosUnmannedReload 强制重拉无人车今日运营三件套（写动作成功后刷新状态用）。
func (a *App) cosUnmannedReload(s *cosPanel) {
	st := cosUnmannedGet()
	a.cosMutateState(s, func() {
		st.tasks, st.veh, st.screen, st.err, st.loading, st.tenant = nil, nil, nil, "", false, ""
		st.fetchedAt, st.partialErr, st.copyNote = time.Time{}, "", ""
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

// cosPlatformTaskStatusLabel 平台任务状态中文（统一走 cos_uvd_task_status.go 的 9 态映射）。
// 保留旧函数名供既有测试/调用方使用；未知状态原样 raw、空值「—」。
func cosPlatformTaskStatusLabel(st string) string {
	return cosUVDTaskStatusLabel(st)
}

// cosPlatformTaskStatusInk 任务状态语义色（统一走 9 态映射的 Tone）。
func cosPlatformTaskStatusInk(p *theme.Palette, st string) ui.Color {
	return cosUVDTaskStatusInk(p, st)
}

// cosPlatformTaskMatchesSearch 任务本地搜索：任务号/任务 ID/车牌/车辆编号/起终点/状态中文/状态原值。
// 后端 platform/tasks 没有关键词参数 → 只在当前已加载的今日任务里过滤（UI 如实标注）。纯函数，测试靶。
func cosPlatformTaskMatchesSearch(t cosPlatformTask, q string) bool {
	hay := []string{t.TaskNo, t.PlateNo, t.VehicleCode, t.Origin, t.Dest,
		t.Status, t.EffectiveStatus, cosPlatformTaskStatusLabel(t.Status), cosPlatformTaskStatusLabel(t.EffectiveStatus),
		cosUVDTaskStatusGroupLabel(t.Status), cosUVDTaskStatusGroupLabel(t.EffectiveStatus)}
	if t.TaskID > 0 {
		hay = append(hay, itoa(t.TaskID))
	}
	return cosMatchText(q, hay...)
}

// cosSearchTasks 在当日全部已加载任务里按关键词过滤（不再只看「进行中/待发」前 10 条）：
// 已完成/已取消任务也能被搜到；结果按 9 态统一 Rank（enroute→arrived→abnormal→dispatched→planned→unloaded→unknown→终态）
// 排序，同 Rank 按计划发车时间升序。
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
	rank := func(t cosPlatformTask) int { return cosUVDTaskStatusRank(cosUVDTaskEffectiveStatus(t)) }
	sort.SliceStable(out, func(i, j int) bool {
		if rank(out[i]) != rank(out[j]) {
			return rank(out[i]) < rank(out[j])
		}
		return out[i].PlannedDepartAt < out[j].PlannedDepartAt
	})
	return out
}

// cosActiveTasks 从平台任务里挑「进行中与待发」：统一 9 态映射里所有非终态
// （待发车/已发车/在途/已到站/已卸货/异常）+ 未知态（不藏信息），按状态 Rank
// 再按计划发车时间升序；最多 n 条。纯函数，测试靶。
func cosActiveTasks(items []cosPlatformTask, n int) []cosPlatformTask {
	var act []cosPlatformTask
	for _, t := range items {
		if cosUVDTaskStatusInDefaultList(cosUVDTaskEffectiveStatus(t)) {
			act = append(act, t)
		}
	}
	rank := func(t cosPlatformTask) int { return cosUVDTaskStatusRank(cosUVDTaskEffectiveStatus(t)) }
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

// cosUVDSectionHead 今日运营右栏的分段标题（cosTitle 15.6/600 + 可选右侧动作/计数）。
// 2027-01-02 创始人截图反馈「设计太拥挤，根本没法看清楚全部，也不好操作和发现问题」：
// 分段靠大标题与留白分层，不再层层套卡片/细线分隔。
func cosUVDSectionHead(c *ui.Context, p *theme.Palette, title string, right func()) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(0, 0, 8, 0).Children(func() {
		ui.Text(c, title).FontSize(cosTitle).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
		if right != nil {
			right()
		}
	})
}

// cosUVDCard 今日运营面板里的卡片容器：圆角细边 + 卡底 + 12/14 内边距 + 段间 14 留白。
// 不用旧 cosBriefCard 的嵌入态细线（那套 4px 顶距会把卡片内容压得喘不过气）。
func cosUVDCard(c *ui.Context, p *theme.Palette, children func()) {
	ui.Column(c).FillWidth().Padding(12, 14).Margin(0, 0, 14, 0).Radius(radiusMd).
		Border(1, p.Border.Alpha(0.85)).Background(p.Card).Children(children)
}

// cosUnmannedBriefContent 无人车版「今日运营」：报警 → 今日概览 → 值班解释 → 今日任务 → 排车/装卸 → 只读查询。
// 2027-01-02 彻底改版（创始人截图反馈）：全部内容收进同一条滚动区（以前报警卡+汇总钉死在顶部，
// 占掉一半多高度，下面能滚的空间只剩一小截）；每段大标题 + 留白；正文 13px、元信息 12px
// （原满屏 11px）；报警分类改 2×2 大卡（标签完整、可点面积翻倍）；任务行改三层（任务号+状态 /
// 路线 / 车牌+时间）；时间用 2027-01-02 12:30 易读格式（不再裸露带 T/秒的 ISO 串）。
func (a *App) cosUnmannedBriefContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosUnmannedEnsure(s)
	st := cosUnmannedGet()
	meta := ""
	if st != nil && st.tasks != nil {
		meta = "截至 " + orDash(st.tasks.Day) + " · 来自" + cosUVDSourceLabel(st.tasks.Source)
		if ft := cosUXFetchedAtLabel(st.fetchedAt); ft != "" {
			meta += " · 读取于 " + ft
		}
	}
	// 右栏嵌入态由 activity bar 胶囊显示模块名，这里用盛包同款 cosOrcaHeader（44px）只显示
	// 数据日/来源，避免「今日运营」标题重复；独立页仍显示完整标题。
	cosOrcaHeader(c, s, p, "uvd-brief", "今日运营 · 任务与车辆（无人车）", meta, "", nil, nil, "", nil, func() {
		if mgBtn(c.Key(s.key("uvd-brief-refresh-all")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新全部"}).Shrink(0).Clicked() {
			a.cosUnmannedReload(s)
			a.cosOpsAlertsEnsure(s, true)
			a.cosBoardSyncEnsureIfAvailable(s, true)
		}
	})
	if st == nil {
		cosLoadingLine(c, p)
		return
	}
	if st.err != "" {
		ui.Column(c).Padding(12).Children(func() {
			if cosHumanHTTPStatusOf(st.err) == 403 {
				// 无权限是访问结果，不当空态；主文案中文说明不改写 st.err，
				// 诊断串仍取原始错误（保留 RFC7807 code / request_id），不给无效重试按钮。
				cosErrLineWithMessage(c, p, "没有权限查看今日运营（当前账号角色无权读取平台任务，可联系负责人/运营授权）", st.err)
				return
			}
			cosErrLine(c, p, st.err)
			if cosUXErrRetryable(st.err) {
				if mgBtn(c.Key(s.key("uvd-brief-retry")), p, btnOpt{V: btnOutlineSm, Label: "重试"}).Shrink(0).Clicked() {
					a.cosUnmannedReload(s)
				}
			}
		})
		return
	}
	if st.tasks == nil {
		cosLoadingLine(c, p)
		return
	}
	t, v := st.tasks, st.veh
	// 顶部指标（四格；缺数据「—」不编）
	vehOnline, vehCharging, vehOffline := 0, 0, 0
	if v != nil {
		vehOnline = v.Counts["online"]
		vehCharging = v.Counts["charging"]
		vehOffline = v.Counts["offline"]
	}
	// 顶部计数一律走有效状态口径（effective_counts 优先；缺字段退回落库 counts），
	// 文案写明“平台标记已完成”，避免与 COS 派工/审批/履约的“完成”混淆。
	counts, _ := cosUVDTaskDisplayCounts(t)
	activeN := cosUVDTaskActiveCount(counts)
	activeDelta := fmt.Sprintf("待发车 %d · 在途 %d · 到站 %d",
		cosUVDTaskStatusCount(counts, "planned"), cosUVDTaskStatusCount(counts, "enroute"), cosUVDTaskStatusCount(counts, "arrived"))
	if n := cosUVDTaskStatusCount(counts, "abnormal"); n > 0 {
		activeDelta += fmt.Sprintf(" · 异常 %d", n)
	}
	if n := cosUVDTaskStatusCount(counts, "dispatched"); n > 0 {
		activeDelta += fmt.Sprintf(" · 已发车 %d", n)
	}
	if n := cosUVDTaskStatusCount(counts, "unloaded"); n > 0 {
		activeDelta += fmt.Sprintf(" · 已卸货 %d", n)
	}
	m := []cosMetric{
		{Label: "今日任务", Value: fmt.Sprintf("%d", t.Total),
			Delta: fmt.Sprintf("平台标记已完成 %d · 已取消 %d",
				cosUVDTaskStatusCount(counts, "completed"), cosUVDTaskStatusCount(counts, "cancelled"))},
		{Label: "进行中与待发", Value: fmt.Sprintf("%d", activeN), Delta: activeDelta},
	}
	if v != nil {
		m = append(m,
			cosMetric{Label: "车辆", Value: fmt.Sprintf("%d", v.Total),
				Delta: fmt.Sprintf("在线 %d · 充电 %d · 离线 %d", vehOnline, vehCharging, vehOffline)},
			cosMetric{Label: "低电车辆", Value: fmt.Sprintf("%d", v.LowBattery),
				Delta: fmt.Sprintf("维保 %d 台", v.Maintenance)},
		)
	}

	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(14, 14, 20, 14).Children(func() {
			// ① 需要处理：低电量/任务延误/待卸货（有告警显红/黄；全清显绿）。
			a.cosOpsAlertsBanner(c, s, p)
			// 额外标识：数据可能过期 / 部分数据未取到（不归为空态，不隐藏已到手的数据）。
			if fr := cosUXFreshnessLabel(st.fetchedAt, time.Now()); fr != "" {
				ui.Row(c).FillWidth().Padding(8, 12).Margin(0, 0, 12, 0).Radius(radiusMd).
					Border(1, cvIndAmber(p).Alpha(0.35)).Background(cvIndAmber(p).Alpha(0.07)).
					AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
					g2Badge(c, "数据可能过期", cvIndAmber(p), ui.Color{}, p.Border)
					ui.Text(c, fr).FontSize(cosTextMeta).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
				})
			}
			if st.partialErr != "" {
				ui.Row(c).FillWidth().Padding(8, 12).Margin(0, 0, 12, 0).Radius(radiusMd).
					Border(1, cvIndAmber(p).Alpha(0.35)).Background(cvIndAmber(p).Alpha(0.07)).
					AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
					g2Badge(c, "部分数据未取到", cvIndAmber(p), ui.Color{}, p.Border)
					ui.Text(c, st.partialErr+"（已显示其余数据）").FontSize(cosTextMeta).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
					if mgBtn(c.Key(s.key("uvd-brief-partial-retry")), p, btnOpt{V: btnGhost, Sm: true, Label: "重试"}).Shrink(0).Clicked() {
						a.cosUnmannedReload(s)
					}
				})
			}
			// ② 今日概览 + 计数口径说明（按有效状态统计；与落库差异列出来，不藏原始计数）。
			a.cosUVDSummaryStrip(c, p, m, cosUVDTaskCountsBasis(t))
			// ③ 值班解释（screen-brief lines；tone 语义色点 + 原文）
			if sc := st.screen; sc != nil && len(sc.Lines) > 0 {
				ui.Column(c).FillWidth().Margin(0, 0, 16, 0).Children(func() {
					title := strings.TrimSpace(sc.Title)
					if title == "" {
						title = "值班解释"
					}
					cosUVDSectionHead(c, p, title, nil)
					for _, ln := range sc.Lines {
						ln := ln
						ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(8).Margin(8, 0, 0, 0).Children(func() {
							ui.Box(c).Width(6).Height(6).Radius(3).Margin(7, 0, 0, 0).Background(cosToneInk(p, ln.Tone)).Shrink(0)
							ui.Text(c, ln.Text).FontSize(textBody).LineHeight(lhSm).TextColor(p.Foreground).
								Grow(1).MinWidth(0).Wrap()
						})
					}
				})
			}
			// ④ 今日任务：无搜索词时 = 进行中/待发任务（enroute 在前、计划发车升序；最多 10 条）；
			// 有搜索词时 = 当日全部已加载任务里匹配项（含已完成/已取消），不再先截前 10 条。
			act := cosActiveTasks(t.Items, 10)
			q := strings.TrimSpace(st.search)
			ui.Column(c).FillWidth().Margin(0, 0, 16, 0).Children(func() {
				cosUVDSectionHead(c, p, "今日任务", nil)
				cosUXCopyReceiptLine(c, p, st.copyNote)
				if q == "" && !(t.Total == 0 && len(t.Items) == 0) {
					ui.Text(c, fmt.Sprintf("进行中与待发任务 · %d 条（今日共 %d）", len(act), t.Total)).
						FontSize(textBody).FontWeight(600).TextColor(p.Foreground)
					ui.Text(c, "含待发车/已发车/在途/已到站/已卸货/异常；已完成、已取消、已结算可在搜索里查看。").
						FontSize(cosTextMeta).LineHeight(lhSm).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
				}
				// 本地搜索（后端没有关键词参数 → 仅当日已加载任务本地过滤）
				ui.Column(c).FillWidth().Margin(10, 0, 0, 0).Children(func() {
					cosListSearchInput(c, p, s.key("unmanned"), "搜索", "搜任务号 / 车牌 / 起终点 / 状态", &st.search, nil)
					if q != "" {
						cosLocalFilterNote(c, p, fmt.Sprintf("这里只在今天已加载的任务里搜索（%s），暂不搜历史日期。", orDash(t.Day)))
					}
				})
				if q != "" {
					matched := cosSearchTasks(t.Items, q)
					ui.Text(c, fmt.Sprintf("今日任务 · 匹配 %d 条（今日共 %d）", len(matched), t.Total)).
						FontSize(textBody).FontWeight(600).TextColor(p.Foreground).Margin(12, 0, 0, 0)
					if len(matched) == 0 {
						ui.Text(c, fmt.Sprintf("今日任务里没有匹配“%s”（已搜今日全部 %d 条）", q, t.Total)).
							FontSize(cosTextMeta).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
						ui.Text(c, "下一步：清空搜索查看「进行中与待发」，或换任务号/车牌/状态关键词。").
							FontSize(cosTextMeta).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
						if mgBtn(c.Key(s.key("uvd-brief-clear-search")), p, btnOpt{V: btnOutlineSm, Label: "清除搜索"}).Shrink(0).Margin(8, 0, 0, 0).Clicked() {
							st.search = ""
						}
						return
					}
					for _, tk := range matched {
						a.cosUnmannedBriefTaskRow(c, s, p, tk, true)
					}
					return
				}
				if t.Total == 0 && len(t.Items) == 0 {
					cosEmptyState(c, p, "今日暂无任务", "平台今天还没有任务记录。可以刷新，或去会话里问运营助手「今天有哪些任务？」。", "刷新", func() {
						a.cosUnmannedReload(s)
					})
					return
				}
				if len(act) == 0 {
					ui.Text(c, fmt.Sprintf("当前没有在途或待发任务（今日共 %d 条：平台标记已完成 %d · 已取消 %d）。可在上方搜索框查今日已完成/已取消任务。",
						t.Total, cosUVDTaskStatusCount(counts, "completed"), cosUVDTaskStatusCount(counts, "cancelled"))).
						FontSize(cosTextMeta).TextColor(p.MutedForeground).Margin(8, 0, 0, 0).Wrap()
					return
				}
				for _, tk := range act {
					a.cosUnmannedBriefTaskRow(c, s, p, tk, false)
				}
				ui.Text(c, cosUVDTaskStatusLegend).FontSize(cosTextMeta).TextColor(p.MutedForeground).
					Margin(8, 0, 0, 0).Wrap()
			})
			// ⑤ 排车 / 派车 / 换车 / 装卸确认（2026-12-28 创始人「在客户端实现排车、派车、换车和装卸确认」）
			// 2027-01-01 12:14 CST 适配裁决：先放可操作卡，UP0-04 只读卡后移到它下面（仅调整顺序，
			// 不隐藏/不折叠/不改默认展开与任何只读功能）；2027-01-02 改版保持该顺序，只读卡仍紧跟其后。
			a.cosOpsCard(c, s, p, t)
			// ⑥ UP0-04 只读闭环：跨日待卸 / 查单 / 任务详情（全 GET，不触发写；旧后端 404 降级）
			a.cosUVDReadonlyCard(c, s, p)
		})
	})
}

// cosUVDSummaryStrip 无人车今日运营的「今日概览」：2×2 大数字卡（标签 12px / 数值 20px / 真实副注 12px），
// 缺数据不编；改版前是 11px 的紧凑内联小字（创始人反馈看不清），现改为标准指标卡并保留全部真实字段。
func (a *App) cosUVDSummaryStrip(c *ui.Context, p *theme.Palette, metrics []cosMetric, basis string) {
	if len(metrics) == 0 && strings.TrimSpace(basis) == "" {
		return
	}
	ui.Column(c).FillWidth().Shrink(0).Margin(0, 0, 16, 0).Children(func() {
		cosUVDSectionHead(c, p, "今日概览", nil)
		for i := 0; i < len(metrics); i += 2 {
			row := []cosMetric{metrics[i]}
			if i+1 < len(metrics) {
				row = append(row, metrics[i+1])
			}
			ui.Row(c).FillWidth().AlignItems(ui.Stretch).Gap(8).Margin(0, 0, 8, 0).Children(func() {
				for _, m := range row {
					m := m
					ui.Column(c).Grow(1).Basis(0).MinWidth(0).Padding(10, 12).Radius(radiusMd).
						Border(1, p.Border.Alpha(0.85)).Background(p.Card).Children(func() {
						ui.Text(c, m.Label).FontSize(cosTextMeta).FontWeight(500).TextColor(p.MutedForeground).MaxLines(1)
						ui.Text(c, m.Value).FontSize(20).FontWeight(650).TextColor(p.Foreground).Margin(2, 0, 0, 0).MaxLines(1)
						if d := strings.TrimSpace(m.Delta); d != "" {
							ui.Text(c, d).FontSize(cosTextMeta).LineHeight(lhSm).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
						}
					})
				}
				if len(row) == 1 {
					ui.Box(c).Grow(1).Basis(0)
				}
			})
		}
		if b := strings.TrimSpace(basis); b != "" {
			ui.Text(c, b).FontSize(cosTextMeta).LineHeight(lhSm).TextColor(p.MutedForeground).Wrap()
		}
	})
}

// cosUnmannedBriefTaskRow 今日运营任务行（原「进行中/待发」与搜索结果共用）：
// 任务号 + 统一 9 态状态徽标（图标+中文+语义色+可访问文本）+ 车牌 + 起终点；
// 搜索时对已完成任务优先展示完成时间。
// 落库态与有效态不同时，用非可点小字展示「落库状态：…（raw）」；任务号/ID/raw 状态
// 通过行内小复制按钮可复制（可点容器文字不可拖选，复制走内嵌按钮）。
func (a *App) cosUnmannedBriefTaskRow(c *ui.Context, s *cosPanel, p *theme.Palette, tk cosPlatformTask, searchResult bool) {
	stt := cosUVDTaskEffectiveStatus(tk)
	timeRaw := tk.PlannedDepartAt
	timeLabel := "计划发车 "
	if searchResult && stt == "completed" && tk.CompletedAt != "" {
		timeRaw = tk.CompletedAt
		timeLabel = "完成 "
	}
	ui.Column(c.Key(s.key("unmanned-act-"+tk.TaskNo))).FillWidth().Padding(10, 12).Margin(0, 8, 0, 0).
		Radius(radiusMd).Border(1, p.Border.Alpha(0.85)).Background(p.Card).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, orDash(tk.TaskNo)).FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).Shrink(0).MaxLines(1)
			cosUVDTaskStatusBadge(c, p, stt)
			ui.Box(c).Grow(1).MinWidth(0)
			if copyText := cosUVDTaskCopyText(tk); strings.TrimSpace(copyText) != "" {
				no := strings.TrimSpace(tk.TaskNo)
				keySuffix := no
				if keySuffix == "" {
					keySuffix = itoa(tk.TaskID)
				}
				receipt := "已复制任务信息"
				if no != "" {
					receipt = "已复制任务号 " + no
				}
				// 任务行复制：内容走 UP0-02 的 cosUVDTaskCopyText（任务号/ID/落库状态 raw/有效状态），
				// 按钮与可见回执保留 UP0-11 的 UX 层（mgBtn + 列表顶部回执行）。
				cosUXCopyButton(c, s.key("unmanned-copy-"+keySuffix), p, "复制", copyText, receipt, func() {
					if st := cosUnmannedGet(); st != nil {
						st.copyNote = receipt
					}
				})
			}
		})
		ui.Text(c, orDash(tk.Origin)+" → "+orDash(tk.Dest)).FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground).
			Margin(6, 0, 0, 0).Wrap()
		meta := make([]string, 0, 2)
		if plate := strings.TrimSpace(tk.PlateNo); plate != "" {
			meta = append(meta, "车牌 "+plate)
		}
		if tv := strings.TrimSpace(timeRaw); tv != "" {
			meta = append(meta, timeLabel+cosOpsAlertTime(tv))
		}
		if len(meta) > 0 {
			ui.Text(c, strings.Join(meta, " · ")).FontSize(cosTextMeta).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		}
		chain := cosDepartChainLine(cosDepartClock{
			PlannedAt: tk.PlannedDepartAt, DispatchedAt: tk.DispatchedAt, ArrivedAt: tk.ArrivedAt, Status: stt,
		}, time.Now())
		ui.Text(c, chain).FontSize(cosTextMeta).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		if diag := cosUVDTaskStatusDiagLine(tk); diag != "" {
			ui.Text(c, diag).Selectable().FontSize(cosTextMeta).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).MaxLines(2).Wrap()
		}
	})
}

// cosUnmannedErrSummary 值班摘要里的错误人话：403 明说无权限（不当空态/不露原始错误），
// 其余走 cosHumanErrorText（中文 + 保留状态码可读）。
func cosUnmannedErrSummary(raw string) string {
	if cosHumanHTTPStatusOf(raw) == 403 {
		return "没有权限查看今日运营；请确认当前账号角色，或联系负责人/运营授权。"
	}
	return cosHumanErrorText(raw)
}

// cosUnmannedBriefTry briefErr 时的无人车回退：brief 报「盛包专属数据源」不可用时，
// 若 platform/tasks 数据源可用 → 渲染无人车版今日运营并返回 true（加载中先骨架也 true）；
// 不可用（403 → st.err 落定）或其它错误 → false，让调用方走原错误行。
func (a *App) cosUnmannedBriefTry(c *ui.Context, s *cosPanel, p *theme.Palette) bool {
	st := cosUnmannedGet()
	if st.err != "" {
		// 已有无人车错误：仍走无人车版错误态（中文/诊断复制/重试），不落回旧 brief 错误行。
		a.cosUnmannedBriefContent(c, s, p)
		return true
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
