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

// cosPlatformTaskStatusLabel 平台任务状态中文：4 个 counts 键 + 平台 9 态/StatusEngine 派生态
// （dispatched/arrived/unloading/unloaded/settled/abnormal）。未知 raw 保留原样，供旧调用/测试兼容；
// 界面展示统一走 cosPlatformTaskStatusDisplay（未知英文枚举显示为「未知状态」，不露 raw）。
func cosPlatformTaskStatusLabel(st string) string {
	switch strings.ToLower(strings.TrimSpace(st)) {
	case "planned", "pending":
		return "计划"
	case "enroute", "in_transit":
		return "在途"
	case "dispatched":
		return "已派车"
	case "arrived":
		return "到站待卸"
	case "unloading":
		return "卸货中"
	case "unloaded":
		return "已卸货"
	case "completed":
		return "已完成"
	case "settled":
		return "已结算"
	case "cancelled", "canceled":
		return "已取消"
	case "abnormal", "exception", "failed":
		return "异常"
	case "":
		return "—"
	}
	return st
}

// cosPlatformTaskStatusDisplay 界面状态文案：已知状态中文；未知非中文枚举统一「未知状态」。
func cosPlatformTaskStatusDisplay(st string) string {
	raw := strings.TrimSpace(st)
	if raw == "" {
		return "—"
	}
	lbl := cosPlatformTaskStatusLabel(raw)
	if lbl == raw && !cosHumanHasHan(lbl) {
		return "未知状态"
	}
	return lbl
}

// cosTaskCount 任务计数：有 effective_counts 时优先（与状态列表同口径），缺失回退 counts。
func cosTaskCount(t *cosPlatformTasks, key string) int {
	if t == nil {
		return 0
	}
	if len(t.EffectiveCounts) > 0 {
		if v, ok := t.EffectiveCounts[key]; ok {
			return v
		}
	}
	return t.Counts[key]
}

// cosPlatformTaskStatusInk 任务状态语义色：在途=Primary；已派车/计划/到站待卸=琥珀；
// 已完成/已卸货/已结算=绿；异常=红；已取消=灰。
func cosPlatformTaskStatusInk(p *theme.Palette, st string) ui.Color {
	switch strings.ToLower(strings.TrimSpace(st)) {
	case "completed", "settled", "unloaded":
		return cosIndGreen(p)
	case "cancelled", "canceled":
		return p.MutedForeground
	case "planned", "pending", "dispatched", "arrived", "unloading":
		return cvIndAmber(p)
	case "abnormal", "exception", "failed":
		return p.Destructive
	}
	return p.Primary
}

// cosPlatformTaskMatchesSearch 任务本地搜索：任务号/任务 ID/车牌/车辆编号/起终点/状态中文/状态原值。
// 后端 platform/tasks 没有关键词参数 → 只在当前已加载的今日任务里过滤（UI 如实标注）。纯函数，测试靶。
func cosPlatformTaskMatchesSearch(t cosPlatformTask, q string) bool {
	hay := []string{t.TaskNo, t.PlateNo, t.VehicleCode, t.Origin, t.Dest,
		t.Status, t.EffectiveStatus,
		cosPlatformTaskStatusDisplay(t.Status), cosPlatformTaskStatusDisplay(t.EffectiveStatus)}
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

// cosActiveTasks 从平台任务里挑「进行中/待发」：enroute → dispatched → arrived → planned，
// 每类按计划发车时间升序；最多 n 条。arrived/dispatched 不再从默认列表消失。纯函数，测试靶。
func cosActiveTasks(items []cosPlatformTask, n int) []cosPlatformTask {
	activeRank := func(st string) int {
		switch strings.ToLower(strings.TrimSpace(st)) {
		case "enroute", "in_transit":
			return 0
		case "dispatched":
			return 1
		case "arrived":
			return 2
		case "planned", "pending":
			return 3
		}
		return -1
	}
	var act []cosPlatformTask
	for _, t := range items {
		st := t.EffectiveStatus
		if st == "" {
			st = t.Status
		}
		if activeRank(st) >= 0 {
			act = append(act, t)
		}
	}
	rank := func(t cosPlatformTask) int {
		st := t.EffectiveStatus
		if st == "" {
			st = t.Status
		}
		return activeRank(st)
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
		if ft := cosUXFetchedAtLabel(st.fetchedAt); ft != "" {
			meta += " · 读取于 " + ft
		}
	}
	// 右栏嵌入态由 activity bar 胶囊显示模块名，这里用盛包同款 cosOrcaHeader（44px）只显示
	// 数据日/来源，避免「今日运营」标题重复；独立页仍显示完整标题。
	cosOrcaHeader(c, s, p, "uvd-brief", "今日运营 · 任务与车辆（无人车）", meta, "", nil, nil, "", nil, nil)
	if st == nil {
		cosLoadingLine(c, p)
		return
	}
	if st.err != "" {
		ui.Column(c).Padding(12).Children(func() {
			if cosHumanHTTPStatusOf(st.err) == 403 {
				// 无权限是访问结果，不当空态；中文说明并保留 HTTP 状态可复制，不给无效重试按钮。
				cosErrLine(c, p, "平台任务不可用（HTTP 403）：没有权限查看今日运营（当前账号角色无权读取平台任务，可联系负责人/运营授权）")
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
	// 低电量/任务延误报警（有告警才显红；无告警显示绿色正常；数据只读）。
	a.cosOpsAlertsBanner(c, s, p)
	// 额外标识：数据可能过期 / 部分数据未取到（不归为空态，不隐藏已到手的数据）。
	if fr := cosUXFreshnessLabel(st.fetchedAt, time.Now()); fr != "" {
		ui.Row(c).FillWidth().Padding(6, 12).AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
			g2Badge(c, "数据可能过期", cvIndAmber(p), ui.Color{}, p.Border)
			ui.Text(c, fr).FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
		})
	}
	if st.partialErr != "" {
		ui.Row(c).FillWidth().Padding(6, 12).AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
			g2Badge(c, "部分数据未取到", cvIndAmber(p), ui.Color{}, p.Border)
			ui.Text(c, st.partialErr+"（已显示其余数据）").FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
			if mgBtn(c.Key(s.key("uvd-brief-partial-retry")), p, btnOpt{V: btnGhost, Sm: true, Label: "重试"}).Shrink(0).Clicked() {
				a.cosUnmannedReload(s)
			}
		})
	}
	// 顶部指标带（三段等高：值/副行；缺数据「—」不编）
	vehOnline, vehCharging, vehOffline := 0, 0, 0
	if v != nil {
		vehOnline = v.Counts["online"]
		vehCharging = v.Counts["charging"]
		vehOffline = v.Counts["offline"]
	}
	m := []cosMetric{
		{Label: "今日任务", Value: fmt.Sprintf("%d", t.Total),
			Delta: fmt.Sprintf("任务完成 %d · 任务取消 %d", cosTaskCount(t, "completed"), cosTaskCount(t, "cancelled"))},
		{Label: "进行中", Value: fmt.Sprintf("%d", cosTaskCount(t, "enroute")),
			Delta: fmt.Sprintf("计划待发 %d", cosTaskCount(t, "planned"))},
	}
	if v != nil {
		m = append(m,
			cosMetric{Label: "车辆", Value: fmt.Sprintf("%d", v.Total),
				Delta: fmt.Sprintf("在线 %d · 充电 %d · 离线 %d", vehOnline, vehCharging, vehOffline)},
			cosMetric{Label: "低电车辆", Value: fmt.Sprintf("%d", v.LowBattery),
				Delta: fmt.Sprintf("维保 %d 台", v.Maintenance)},
		)
	}
	a.cosMetricStrip(c, p, m)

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
				// 卡片级数据时间/来源：不依赖页头，卡片单独截图也说得清数据是哪天的、什么时候读的。
				cardMeta := fmt.Sprintf("数据日 %s · 来源 %s（只读）", orDash(t.Day), orDash(t.Source))
				if ft := cosUXFetchedAtLabel(st.fetchedAt); ft != "" {
					cardMeta += " · 读取于 " + ft
				}
				ui.Text(c, cardMeta).FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 0, 4).Wrap()
				cosUXCopyReceiptLine(c, p, st.copyNote)
				if q != "" {
					matched := cosSearchTasks(t.Items, q)
					ui.Text(c, fmt.Sprintf("今日任务 · 匹配 %d 条（今日共 %d）", len(matched), t.Total)).
						FontSize(textSm).FontWeight(600).TextColor(p.Foreground)
					if len(matched) == 0 {
						ui.Text(c, fmt.Sprintf("今日任务里没有匹配“%s”（已搜今日全部 %d 条）", q, t.Total)).
							FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
						ui.Text(c, "下一步：清空搜索查看「进行中与待发」，或换任务号/车牌/状态关键词。").
							FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 4, 0).Wrap()
						if mgBtn(c.Key(s.key("uvd-brief-clear-search")), p, btnOpt{V: btnOutlineSm, Label: "清除搜索"}).Shrink(0).Clicked() {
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
					cosEmptyState(c, p, "今日暂无任务", "平台今天还没有任务记录（真实空结果）。可以刷新，或去会话里问运营 Agent「今天有哪些任务？」。", "刷新", func() {
						a.cosUnmannedReload(s)
					})
					return
				}
				ui.Text(c, fmt.Sprintf("进行中与待发任务 · %d 条（今日共 %d）", len(act), t.Total)).
					FontSize(textSm).FontWeight(600).TextColor(p.Foreground)
				if len(act) == 0 {
					ui.Text(c, fmt.Sprintf("当前没有在途或待发任务（今日共 %d 条：已完成 %d · 已取消 %d）。可在上方搜索框查今日已完成/已取消任务。",
						t.Total, cosTaskCount(t, "completed"), cosTaskCount(t, "cancelled"))).
						FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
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
				ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
					ui.Text(c, orDash(tk.TaskNo)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Shrink(0).MaxLines(1)
					if no := strings.TrimSpace(tk.TaskNo); no != "" {
						// 任务号可复制：复制按钮 + 可见回执（行是普通容器，也仍可拖选）。
						cosUXCopyButton(c, s.key("unmanned-copy-"+no), p, "复制", no, "已复制任务号 "+no, func() {
							if st := cosUnmannedGet(); st != nil {
								st.copyNote = "已复制任务号 " + no
							}
						})
					}
					g2Badge(c, cosPlatformTaskStatusDisplay(stt), cosPlatformTaskStatusInk(p, stt), ui.Color{}, p.Border)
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
