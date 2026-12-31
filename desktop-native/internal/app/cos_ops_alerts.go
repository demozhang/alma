package app

// 无人车运营报警：低电量车辆（<15%）+ 任务延误（计划发车已过 >10 分钟仍未发车）。
// - 数据源：GET /v1/tenants/{t}/platform/ops-alerts（只读，阈值与 ops_autopilot 一致）；
// - 通知：独立 60s 轮询；首轮只建基线，新出现告警（低电车/延误任务）才发 Alma 原生 L2 通知；
// - 报警：今日运营/今日工作顶部报警横幅（列明细 + 交看板）+ 今日运营导航角标 + 红点；
// - 只读，不派车/不改任务/不代批。

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosOpsLowBattery struct {
	Kind             string   `json:"kind"`
	VehicleCode      string   `json:"vehicle_code"`
	PlateNo          string   `json:"plate_no"`
	BatteryPercent   float64  `json:"battery_percent"`
	Status           string   `json:"status"`
	InMaintenance    bool     `json:"in_maintenance"`
	Online           bool     `json:"online"`
	Executing        bool     `json:"executing"`
	PendingTaskCount int      `json:"pending_task_count"`
	TaskNos          []string `json:"task_nos"`
	HasTasks         *bool    `json:"has_tasks"` // 后端 2026-12-29 新增：车辆有未完成任务（任务读失败为 null，旧服务端缺字段为 nil）
	Severity         string   `json:"severity"`
	Text             string   `json:"text"`
}

// cosOpsPendingUnload 待卸货通知（后端 2026-12-29 新增字段；运行中旧服务端缺整个
// pending_unload 列表，前端按 len==0 优雅降级不渲染卸货分区）。
type cosOpsPendingUnload struct {
	Kind            string   `json:"kind"`
	TaskID          any      `json:"task_id"`
	TaskNo          string   `json:"task_no"`
	ConfirmTaskID   any      `json:"confirm_task_id"` // 要确认卸货的目标任务 id（代点时与 task_id 不同），写口用它
	ConfirmTaskNo   string   `json:"confirm_task_no"`
	PlateNo         string   `json:"plate_no"`
	VehicleCode     string   `json:"vehicle_code"`
	Origin          string   `json:"origin"`
	Dest            string   `json:"dest"`
	Status          string   `json:"status"`
	ArrivedAt       string   `json:"arrived_at"`
	PlannedDepartAt string   `json:"planned_depart_at"`
	WaitingMinutes  *float64 `json:"waiting_minutes"` // 到站起等待分钟（缺到站时间为 null）
	Proxy           bool     `json:"proxy"`           // 有货单代点确认（服务端 own 判定）
	ProxyWhy        string   `json:"proxy_why"`
	Severity        string   `json:"severity"` // error=等待超阈值
	Text            string   `json:"text"`
}

type cosOpsTaskDelay struct {
	Kind            string `json:"kind"`
	TaskNo          string `json:"task_no"`
	TaskID          any    `json:"task_id"`
	PlateNo         string `json:"plate_no"`
	VehicleCode     string `json:"vehicle_code"`
	PlannedDepartAt string `json:"planned_depart_at"`
	Origin          string `json:"origin"`
	Dest            string `json:"dest"`
	LateMinutes     int    `json:"late_minutes"`
	Severity        string `json:"severity"`
	Text            string `json:"text"`
}

type cosOpsAlerts struct {
	ReadOnly    bool   `json:"read_only"`
	Source      string `json:"source"`
	Day         string `json:"day"`
	GeneratedAt string `json:"generated_at"`
	Thresholds  struct {
		LowBatteryPct     float64 `json:"low_battery_pct"`
		TaskDelayMinutes  int     `json:"task_delay_minutes"`
		UnloadWaitMinutes float64 `json:"unload_wait_minutes"` // 旧服务端缺字段为 0 → 阈值文案不展示
	} `json:"thresholds"`
	Counts struct {
		LowBattery          int `json:"low_battery"`
		LowBatteryOnline    int `json:"low_battery_online"`
		LowBatteryExecuting int `json:"low_battery_executing"`
		TaskDelay           int `json:"task_delay"`
		PendingUnload       int `json:"pending_unload"` // total 不含待卸货（旧语义），待卸货单独数
		Total               int `json:"total"`
	} `json:"counts"`
	LowBattery    []cosOpsLowBattery    `json:"low_battery"`
	TaskDelay     []cosOpsTaskDelay     `json:"task_delay"`
	PendingUnload []cosOpsPendingUnload `json:"pending_unload"`
	VehiclesTotal int                   `json:"vehicles_total"`
	TasksTotal    int                   `json:"tasks_total"`
	TaskError     string                `json:"task_error"`
	Caveats       []string              `json:"caveats"`
}

type cosOpsAlertsState struct {
	mu      sync.Mutex
	tenant  string
	loading bool
	err     string
	data    *cosOpsAlerts
	at      time.Time

	// 卸货确认（两击确认）交互态：armed=已选待再点的 confirm_task_id；busy=写口进行中；
	// msg=最近一次操作结果（成功/失败），报警卡底部展示。
	unloadArmed string
	unloadBusy  string
	unloadMsg   string
}

var cosOpsAlertsSt = &cosOpsAlertsState{}

func cosOpsAlertsSnapshot() *cosOpsAlerts {
	cosOpsAlertsSt.mu.Lock()
	defer cosOpsAlertsSt.mu.Unlock()
	return cosOpsAlertsSt.data
}

// cosOpsAlertsSnapshotFor 只返回当前登录租户的报警缓存，避免切租户首帧误用上一租户数据。
func cosOpsAlertsSnapshotFor(s *cosPanel) *cosOpsAlerts {
	if s == nil || s.client == nil {
		return nil
	}
	id, _ := s.client.tenantInfo()
	if id == "" {
		return nil
	}
	cosOpsAlertsSt.mu.Lock()
	defer cosOpsAlertsSt.mu.Unlock()
	if cosOpsAlertsSt.tenant != id {
		return nil
	}
	return cosOpsAlertsSt.data
}

func cosOpsAlertsErr() string {
	cosOpsAlertsSt.mu.Lock()
	defer cosOpsAlertsSt.mu.Unlock()
	return cosOpsAlertsSt.err
}

func cosOpsAlertsSet(tenant string, d *cosOpsAlerts, err error) {
	cosOpsAlertsSt.mu.Lock()
	defer cosOpsAlertsSt.mu.Unlock()
	cosOpsAlertsSt.tenant = tenant
	cosOpsAlertsSt.loading = false
	cosOpsAlertsSt.at = time.Now()
	if err != nil {
		cosOpsAlertsSt.err = err.Error()
		return
	}
	cosOpsAlertsSt.err = ""
	cosOpsAlertsSt.data = d
	// 已选/进行中的卸货条目消失（别人已确认/数据刷新）→ 清交互态，避免按钮悬在不存在
	// 的条目上（armed 的 id 与新数据对不上）。
	if cosOpsAlertsSt.unloadArmed != "" && !cosOpsHasUnloadID(d, cosOpsAlertsSt.unloadArmed) {
		cosOpsAlertsSt.unloadArmed = ""
	}
	if cosOpsAlertsSt.unloadBusy != "" && !cosOpsHasUnloadID(d, cosOpsAlertsSt.unloadBusy) {
		cosOpsAlertsSt.unloadBusy = ""
	}
}

func cosOpsAlertsBadgeCount(s *cosPanel) int {
	if s == nil || s.client == nil {
		return 0
	}
	id, tname := s.client.tenantInfo()
	if id == "" || !strings.Contains(tname, "无人车") {
		return 0
	}
	cosOpsAlertsSt.mu.Lock()
	defer cosOpsAlertsSt.mu.Unlock()
	if cosOpsAlertsSt.tenant != id || cosOpsAlertsSt.data == nil {
		return 0
	}
	// 角标只数要处理的：在线低电量 + 任务延误 + 待卸货（需点确认）；
	// 离线停放/充电 0% 不刷角标（横幅里仍列出可展开）。
	return cosOpsAlertsActionableCount(cosOpsAlertsSt.data)
}

// cosOpsUnloadCount 待卸货条数（后端 counts.pending_unload 缺字段时按列表数，优雅降级）。
func cosOpsUnloadCount(d *cosOpsAlerts) int {
	if d == nil {
		return 0
	}
	if d.Counts.PendingUnload > 0 {
		return d.Counts.PendingUnload
	}
	return len(d.PendingUnload)
}

func cosOpsAlertsActionableCount(d *cosOpsAlerts) int {
	if d == nil {
		return 0
	}
	online := d.Counts.LowBatteryOnline
	if online == 0 && len(d.LowBattery) > 0 {
		for _, x := range d.LowBattery {
			if x.Online {
				online++
			}
		}
	}
	return online + d.Counts.TaskDelay + cosOpsUnloadCount(d)
}

func (c *cosClient) platformOpsAlerts() (*cosOpsAlerts, error) {
	var out cosOpsAlerts
	if err := c.getTenantJSON("/platform/ops-alerts", &out, "无人车运营报警"); err != nil {
		return nil, err
	}
	return &out, nil
}

// cosOpsAlertsEnsure 拉取当前无人车租户的报警（节流 30s；force 忽略节流）。
func (a *App) cosOpsAlertsEnsure(s *cosPanel, force bool) {
	if s == nil || s.client == nil {
		return
	}
	id, tname := s.client.tenantInfo()
	if id == "" || !strings.Contains(tname, "无人车") {
		return
	}
	if s.client.hc == nil {
		// 测试/未登录态没有 HTTP 客户端：不拉取，避免空指针；真实运行态必有 hc。
		return
	}
	cosOpsAlertsSt.mu.Lock()
	if cosOpsAlertsSt.loading {
		cosOpsAlertsSt.mu.Unlock()
		return
	}
	if !force && cosOpsAlertsSt.tenant == id && cosOpsAlertsSt.data != nil && time.Since(cosOpsAlertsSt.at) < 30*time.Second {
		cosOpsAlertsSt.mu.Unlock()
		return
	}
	if cosOpsAlertsSt.tenant != "" && cosOpsAlertsSt.tenant != id {
		cosOpsAlertsSt.data = nil
		cosOpsAlertsSt.err = ""
	}
	cosOpsAlertsSt.loading = true
	cosOpsAlertsSt.tenant = id
	cosOpsAlertsSt.mu.Unlock()
	go func() {
		d, err := s.client.platformOpsAlerts()
		a.cosMutateState(s, func() {
			if cur, _ := s.client.tenantInfo(); cur != id {
				return
			}
			cosOpsAlertsSet(id, d, err)
		})
	}()
}

// cosOpsAlertKeys 用于 L2 新告警门控的稳定 key 集合。
func cosOpsAlertKeys(d *cosOpsAlerts) []string {
	if d == nil {
		return nil
	}
	out := make([]string, 0, len(d.LowBattery)+len(d.TaskDelay))
	for _, x := range d.LowBattery {
		// 在线低电 或 有任务低电（离线/停放但挂着未完成任务也发，修掉只看 x.Online 的漏报）；
		// 离线无任务/0% 停放车保留在报警横幅「其他」里，不打断。
		if x.VehicleCode != "" && (x.Online || cosOpsLowBatteryHasTasks(&x)) {
			out = append(out, "low_battery:"+x.VehicleCode)
		}
	}
	for _, x := range d.TaskDelay {
		if x.TaskNo != "" {
			out = append(out, "task_delay:"+x.TaskNo)
		}
	}
	// 待卸货通知：key 用 confirm_task_id（写口要确认的目标任务）。
	// 后端 pending_unload 缺字段 → 列表为空，不产生 key（优雅降级）。
	for _, x := range d.PendingUnload {
		if x.ConfirmTaskID != nil && fmt.Sprint(x.ConfirmTaskID) != "" {
			out = append(out, "unload_notice:"+fmt.Sprint(x.ConfirmTaskID))
		}
	}
	return out
}

// cosOpsLowBatteryHasTasks 低电车辆是否挂着未完成任务：has_tasks 优先
// （任务读失败为 null 不算），旧服务端缺字段时按 pending_task_count/task_nos 兜底。
func cosOpsLowBatteryHasTasks(x *cosOpsLowBattery) bool {
	if x == nil {
		return false
	}
	if x.HasTasks != nil && *x.HasTasks {
		return true
	}
	return x.PendingTaskCount > 0 || len(x.TaskNos) > 0
}

// cosNewOpsAlertKeys 相对上一轮新出现的告警 key（prev 为空首次只建基线不通知）。
func cosNewOpsAlertKeys(prev map[string]bool, cur []string) []string {
	if prev == nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, k := range cur {
		if !prev[k] && !seen[k] {
			out = append(out, k)
			seen[k] = true
		}
	}
	return out
}

var (
	cosOpsBaseline       map[string]bool // 会话内内存基线
	cosOpsBaselineTenant string
	cosOpsBaselineDay    string
)

// cosOpsBaselinePref 持久化基线在本地偏好（Web=localStorage / 桌面=文件）里的键。
const cosOpsBaselinePref = "cos.opsAlertsBaselines"

// cosOpsBaselineEntry 一个租户一天的基线：day + 已通知过的 key 列表（持久化时排序）。
type cosOpsBaselineEntry struct {
	Day  string   `json:"day"`
	Keys []string `json:"keys"`
}

// cosOpsBaselineLoad 读某租户的持久化基线（走 artPrefs：Web localStorage / 桌面文件）。
func cosOpsBaselineLoad(tenant string) (cosOpsBaselineEntry, bool) {
	var m map[string]cosOpsBaselineEntry
	if !artPrefGet(cosOpsBaselinePref, &m) {
		return cosOpsBaselineEntry{}, false
	}
	e, ok := m[tenant]
	return e, ok
}

// cosOpsBaselineSave 写某租户当天的基线（键排序保证可复现，多租户合并进同一偏好键）。
func cosOpsBaselineSave(tenant, day string, keys []string) {
	sorted := make([]string, len(keys))
	copy(sorted, keys)
	sort.Strings(sorted)
	m := map[string]cosOpsBaselineEntry{}
	var old map[string]cosOpsBaselineEntry
	if artPrefGet(cosOpsBaselinePref, &old) {
		m = old
	}
	m[tenant] = cosOpsBaselineEntry{Day: day, Keys: sorted}
	artPrefSet(cosOpsBaselinePref, m)
}

// cosOpsBaselinePrev 门控基线选择（纯函数便于测试）：
//   - 会话内同租户同天 → 用内存基线（增量，只报新出现的）；
//   - 否则读持久化基线：同天 → 以其为基线（重启/换租户首轮按天合并补发：当天已通知
//     过的不重复，应用关着时漏掉的新告警补上）；
//   - 持久化缺/异天 → nil（新的一天或首次：只建基线不轰炸）。
func cosOpsBaselinePrev(tenant, day, memTenant, memDay string, mem map[string]bool) map[string]bool {
	if mem != nil && memTenant == tenant && memDay == day {
		return mem
	}
	if e, ok := cosOpsBaselineLoad(tenant); ok && e.Day == day {
		prev := make(map[string]bool, len(e.Keys))
		for _, k := range e.Keys {
			prev[k] = true
		}
		return prev
	}
	return nil
}

// cosOpsAlertGate L2 门控：首轮/换租户/重启后按天合并基线，出现新告警才发 Alma 原生通知。
// 只在 60s 轮询 goroutine 调用（单写者，无需锁）。
func (a *App) cosOpsAlertGate(tenant string, d *cosOpsAlerts) {
	if d == nil {
		return
	}
	keys := cosOpsAlertKeys(d)
	prev := cosOpsBaselinePrev(tenant, d.Day, cosOpsBaselineTenant, cosOpsBaselineDay, cosOpsBaseline)
	newKeys := cosNewOpsAlertKeys(prev, keys)
	cur := map[string]bool{}
	for _, k := range keys {
		cur[k] = true
	}
	cosOpsBaselineTenant, cosOpsBaselineDay, cosOpsBaseline = tenant, d.Day, cur
	cosOpsBaselineSave(tenant, d.Day, keys)
	if len(newKeys) == 0 {
		return
	}
	low, delay, unload := 0, 0, 0
	for _, k := range newKeys {
		switch {
		case strings.HasPrefix(k, "low_battery:"):
			low++
		case strings.HasPrefix(k, "task_delay:"):
			delay++
		case strings.HasPrefix(k, "unload_notice:"):
			unload++
		}
	}
	parts := make([]string, 0, 3)
	if low > 0 {
		parts = append(parts, fmt.Sprintf("新增低电量车辆 %d 台", low))
	}
	if delay > 0 {
		parts = append(parts, fmt.Sprintf("新增任务延误 %d 条", delay))
	}
	if unload > 0 {
		parts = append(parts, fmt.Sprintf("新增待卸货 %d 条", unload))
	}
	detail := strings.Join(parts, " · ")
	// 明细优先贴本次新增的类别，避免「新增待卸货」却跟着低电车文案。
	focusText := ""
	if unload > 0 && len(d.PendingUnload) > 0 {
		focusText = d.PendingUnload[0].Text
	} else if delay > 0 && len(d.TaskDelay) > 0 {
		focusText = d.TaskDelay[0].Text
	} else if low > 0 && len(d.LowBattery) > 0 {
		focus := d.LowBattery[0]
		for _, x := range d.LowBattery {
			if x.Executing {
				focus = x
				break
			}
		}
		focusText = focus.Text
	}
	if focusText != "" {
		detail += "；" + focusText
	}
	n := len(newKeys)
	a.update(func() {
		a.qwNtNotify(qwNtNotification{
			Title:   fmt.Sprintf("承诺 OS：无人车报警新增 %d 条", n),
			Message: detail,
			CTA:     "打开今日运营",
			Route:   cosRoute,
			OnClick: func() {
				a.navigate(cosRoute)
				if s := cosMainSt; s != nil {
					a.cosEnterSection(s, cosSecBrief)
				}
			},
		})
	})
}

// cosPollOpsAlerts 60s 一轮：拉无人车报警 → 更新缓存/刷新 UI → 新告警 L2 通知。
// 非无人车租户/读取失败静默跳过（不打扰；页面手动刷新照常显示错误）。
func (a *App) cosPollOpsAlerts(s *cosPanel) {
	if s == nil || s.client == nil || !s.authed {
		return
	}
	id, tname := s.client.tenantInfo()
	if id == "" || !strings.Contains(tname, "无人车") {
		return
	}
	d, err := s.client.platformOpsAlerts()
	if err != nil {
		return
	}
	a.cosMutateState(s, func() {
		if cur, _ := s.client.tenantInfo(); cur != id {
			return
		}
		cosOpsAlertsSet(id, d, nil)
	})
	a.cosOpsAlertGate(id, d)
}

// cosOpsAlertsBanner 今日运营/今日工作顶部报警卡（低电量 + 任务延误 + 待卸货）。
// 低电量重点显示「在线且执行任务」的车；在线无任务次之；离线/充电/0% 停放车折叠到其他。
// 待卸货分区只在后端返回 pending_unload 列表时渲染（旧服务端缺字段自动降级不显示）。
func (a *App) cosOpsAlertsBanner(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s == nil || s.client == nil {
		return
	}
	if _, tname := s.client.tenantInfo(); !strings.Contains(tname, "无人车") {
		return
	}
	a.cosOpsAlertsEnsure(s, false)
	d := cosOpsAlertsSnapshot()
	if d == nil {
		if err := cosOpsAlertsErr(); err != "" {
			ui.Text(c, "无人车运营报警读取失败："+err).FontSize(textXs).TextColor(p.Destructive).Wrap().Margin(0, 0, 6, 0)
		}
		return
	}
	total := d.Counts.Total
	unloadN := cosOpsUnloadCount(d)
	// counts.total 不含待卸货（旧语义）：只看 total 会把只有待卸货的场景误显示成 ✅。
	hasAny := total > 0 || unloadN > 0
	actionable := cosOpsAlertsActionableCount(d)
	border := p.Border
	bg := p.Muted.Alpha(0.25)
	titleInk := p.Foreground
	if hasAny {
		if actionable > 0 {
			border = p.Destructive.Alpha(0.45)
			bg = p.Destructive.Alpha(0.08)
		} else {
			border = cvIndAmber(p).Alpha(0.5)
			bg = cvIndAmber(p).Alpha(0.08)
		}
	}
	var executing, onlineIdle, others []cosOpsLowBattery
	for _, x := range d.LowBattery {
		switch {
		case x.Executing:
			executing = append(executing, x)
		case x.Online:
			onlineIdle = append(onlineIdle, x)
		default:
			others = append(others, x)
		}
	}
	ui.Column(c).FillWidth().Padding(10).Radius(radiusSm).Border(1, border).Background(bg).Margin(0, 0, 10, 0).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			title := "⚠️ 无人车报警"
			if !hasAny {
				title = "✅ 无人车报警"
			}
			ui.Text(c, title).FontSize(textSm).FontWeight(600).TextColor(titleInk).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if hasAny {
				if len(executing) > 0 {
					g2Badge(c, fmt.Sprintf("在线执行 %d", len(executing)), p.Destructive, ui.Color{}, p.Border)
				}
				if d.Counts.LowBattery > 0 {
					g2Badge(c, fmt.Sprintf("低电量 %d", d.Counts.LowBattery), p.MutedForeground, ui.Color{}, p.Border)
				}
				if d.Counts.TaskDelay > 0 {
					g2Badge(c, fmt.Sprintf("任务延误 %d", d.Counts.TaskDelay), cvIndAmber(p), ui.Color{}, p.Border)
				}
				if unloadN > 0 {
					unloadInk := cvIndAmber(p)
					if cosOpsUnloadAnyError(d) {
						unloadInk = p.Destructive
					}
					g2Badge(c, fmt.Sprintf("待卸货 %d", unloadN), unloadInk, ui.Color{}, p.Border)
				}
			}
			rb := ui.ButtonBase(c.Key(s.key("ops-alerts-refresh"))).Shrink(0).Label("刷新")
			rb.Children(func() { ui.Text(c, "刷新").FontSize(textXs).TextColor(p.MutedForeground) })
			if rb.Clicked() {
				a.cosOpsAlertsEnsure(s, true)
			}
		})
		thr := fmt.Sprintf("阈值：低电量 <%.0f%% · 任务延误=计划发车已过 >%d 分钟仍未发车",
			d.Thresholds.LowBatteryPct, d.Thresholds.TaskDelayMinutes)
		if d.Thresholds.UnloadWaitMinutes > 0 { // 旧服务端缺字段为 0 → 不显示，不编造
			thr += fmt.Sprintf(" · 待卸货等待超 %.0f 分钟标红", d.Thresholds.UnloadWaitMinutes)
		}
		ui.Text(c, thr+fmt.Sprintf("（%s · 只读平台数据）", d.Day)).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		if d.TaskError != "" {
			ui.Text(c, "任务数据读取失败："+d.TaskError).FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
		}
		if !hasAny {
			ui.Text(c, "当前没有低电量车辆，也没有任务延误或待卸货。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			return
		}
		// 重点：在线且执行任务（低电风险最高）——默认全部列出（最多 8 台）。
		if len(executing) > 0 {
			ui.Text(c, fmt.Sprintf("重点：在线且执行任务（%d 台）", len(executing))).FontSize(textXs).FontWeight(600).TextColor(p.Destructive).Margin(6, 0, 2, 0)
			a.cosOpsLowBatteryRows(c, s, p, d, executing, 8)
		}
		// 次重点：在线但当前无任务（最多 3 台）。
		if len(onlineIdle) > 0 {
			ui.Text(c, fmt.Sprintf("在线低电 · 当前无任务（%d 台）", len(onlineIdle))).FontSize(textXs).FontWeight(600).TextColor(cvIndAmber(p)).Margin(6, 0, 2, 0)
			a.cosOpsLowBatteryRows(c, s, p, d, onlineIdle, 3)
		}
		// 其他：离线/充电/停放（0% 等）——折叠，避免 0% 停放车淹没在线执行车。
		if len(others) > 0 {
			label := fmt.Sprintf("其他离线/充电/无任务低电量 %d 台（含 0%% 停放车）", len(others))
			if cosOpsLowBattExpanded {
				label += " · 收起 ▴"
			} else {
				label += " · 展开 ▾"
			}
			tb := ui.ButtonBase(c.Key(s.key("ops-lowbatt-toggle"))).Shrink(0).Label(label)
			tb.Children(func() { ui.Text(c, label).FontSize(textXs).TextColor(p.MutedForeground) })
			if tb.Clicked() {
				cosOpsLowBattExpanded = !cosOpsLowBattExpanded
			}
			if cosOpsLowBattExpanded {
				a.cosOpsLowBatteryRows(c, s, p, d, others, 20)
			}
		}
		// 任务延误（按延误分钟从大到小；最多展示 6 条）
		if len(d.TaskDelay) > 0 {
			ui.Text(c, fmt.Sprintf("任务延误（%d 条）", d.Counts.TaskDelay)).FontSize(textXs).FontWeight(600).TextColor(cvIndAmber(p)).Margin(6, 0, 2, 0)
			for i, x := range d.TaskDelay {
				if i >= 6 {
					break
				}
				ref := cosBoardRef{Kind: "unmanned", RefID: "task_delay:" + x.TaskNo}
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Margin(1, 0, 0, 0).Children(func() {
					ui.Text(c, "· "+x.Text).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(2).Wrap()
					a.cosOpsAlertBoardAction(c, s, p, ref, "无人车任务延误 · "+x.TaskNo,
						fmt.Sprintf("%s · %s\n%s\n计划发车 %s · 起点 %s · 终点 %s · 已延误 %d 分钟", d.Day, x.TaskNo, x.Text, x.PlannedDepartAt, x.Origin, x.Dest, x.LateMinutes),
						"alma://cos/brief")
				})
			}
			if len(d.TaskDelay) > 6 {
				ui.Text(c, fmt.Sprintf("… 另有 %d 条任务延误", len(d.TaskDelay)-6)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
			}
		}
		// 卸货通知（到站未卸 / 完成缺卸货确认；后端 pending_unload 缺字段 → 列表空 → 不渲染）。
		if len(d.PendingUnload) > 0 {
			label := fmt.Sprintf("卸货通知（%d 条）", unloadN)
			if d.Thresholds.UnloadWaitMinutes > 0 {
				label = fmt.Sprintf("卸货通知（%d 条 · 等待超 %.0f 分钟标红）", unloadN, d.Thresholds.UnloadWaitMinutes)
			}
			ui.Text(c, label).FontSize(textXs).FontWeight(600).TextColor(cvIndAmber(p)).Margin(6, 0, 2, 0)
			a.cosOpsUnloadRows(c, s, p, d)
		}
		if _, _, msg := cosOpsAlertsConfirmState(); msg != "" {
			ink := p.MutedForeground
			if strings.HasPrefix(msg, "确认卸货失败") {
				ink = p.Destructive
			}
			ui.Text(c, msg).FontSize(textXs).TextColor(ink).Margin(4, 0, 0, 0).Wrap()
		}
	})
}

var cosOpsLowBattExpanded bool

func (a *App) cosOpsLowBatteryRows(c *ui.Context, s *cosPanel, p *theme.Palette, d *cosOpsAlerts, items []cosOpsLowBattery, limit int) {
	for i, x := range items {
		if i >= limit {
			break
		}
		ref := cosBoardRef{Kind: "unmanned", RefID: "low_battery:" + x.VehicleCode}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Margin(1, 0, 0, 0).Children(func() {
			text := cosOpsAlertHumanText(x.Text)
			if x.Executing && x.PendingTaskCount > 0 && len(x.TaskNos) > 0 {
				text += "（" + strings.Join(x.TaskNos, "、") + "）"
			}
			ui.Text(c, "· "+text).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(2).Wrap()
			a.cosOpsAlertBoardAction(c, s, p, ref, "无人车低电量 · "+x.PlateNo,
				fmt.Sprintf("%s · %s\n%s\n电量 %.0f%% · 状态 %s%s", d.Day, x.PlateNo, x.Text, x.BatteryPercent, x.Status,
					map[bool]string{true: " · 维修中", false: ""}[x.InMaintenance]),
				"alma://cos/brief")
		})
	}
	if len(items) > limit {
		ui.Text(c, fmt.Sprintf("… 另有 %d 台", len(items)-limit)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
	}
}

// cosOpsAlertBoardAction 一条报警的看板动作：已关联显示状态+打开看板；未关联显示「交看板」。
func (a *App) cosOpsAlertBoardAction(c *ui.Context, s *cosPanel, p *theme.Palette, ref cosBoardRef, title, detail, link string) {
	if _, ok := cosBoardSyncGet(ref); ok {
		a.cosBoardStatusBadge(c, p, ref)
		ob := ui.ButtonBase(c.Key(s.key("ops-alert-board-open-" + ref.Key()))).Shrink(0).Label("打开看板")
		ob.Children(func() { ui.Text(c, "打开看板").FontSize(textXs).TextColor(p.Primary) })
		if ob.Clicked() {
			a.cosOpenBoardPage()
		}
		return
	}
	bb := ui.ButtonBase(c.Key(s.key("ops-alert-board-" + ref.Key()))).Shrink(0).Label("交看板")
	bb.Children(func() { ui.Text(c, "交看板").FontSize(textXs).TextColor(p.Primary) })
	if bb.Clicked() {
		a.cosSendToBoardRef(s, title, detail, link, ref, "无人车报警")
	}
}

// cosOpsUnloadAnyError 待卸货里有没有等待超阈值的（error）条目（角标红色）。
func cosOpsUnloadAnyError(d *cosOpsAlerts) bool {
	if d == nil {
		return false
	}
	for _, x := range d.PendingUnload {
		if x.Severity == "error" {
			return true
		}
	}
	return false
}

// cosOpsHasUnloadID 待卸货列表里是否存在 confirm_task_id 为 id 的条目。
func cosOpsHasUnloadID(d *cosOpsAlerts, id string) bool {
	if d == nil {
		return false
	}
	for _, x := range d.PendingUnload {
		if fmt.Sprint(x.ConfirmTaskID) == id {
			return true
		}
	}
	return false
}

// cosOpsUnloadConfirmIDInt confirm_task_id 转写口路径参数（后端可能回 int/float/数字字符串）。
func cosOpsUnloadConfirmIDInt(x *cosOpsPendingUnload) (int, bool) {
	if x == nil {
		return 0, false
	}
	switch v := x.ConfirmTaskID.(type) {
	case float64:
		if v >= 1 && v < 1<<53 && v == math.Trunc(v) {
			return int(v), true
		}
	case int:
		if v > 0 {
			return v, true
		}
	case int64:
		if v > 0 {
			return int(v), true
		}
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
			return n, true
		}
	}
	return 0, false
}

// cosOpsAlertsConfirmState 读卸货确认交互态（armed/busy/msg）。
func cosOpsAlertsConfirmState() (armed, busy, msg string) {
	cosOpsAlertsSt.mu.Lock()
	defer cosOpsAlertsSt.mu.Unlock()
	return cosOpsAlertsSt.unloadArmed, cosOpsAlertsSt.unloadBusy, cosOpsAlertsSt.unloadMsg
}

// cosOpsAlertsConfirmUnload 卸货两击确认：第一击选中（按钮变「再点确认」），第二击发写口。
// 写口复用服务端代理 POST /platform/tasks/{confirm_task_id}/confirm-unload（body.proxy 用后端给的
// 代点标记，owner/ops 闸与服务端状态机保留）。viewer 无按钮不经过这里。
func (a *App) cosOpsAlertsConfirmUnload(s *cosPanel, item *cosOpsPendingUnload) {
	if s == nil || s.client == nil || item == nil {
		return
	}
	id := fmt.Sprint(item.ConfirmTaskID)
	cosOpsAlertsSt.mu.Lock()
	if cosOpsAlertsSt.unloadBusy != "" {
		cosOpsAlertsSt.mu.Unlock()
		return
	}
	if cosOpsAlertsSt.unloadArmed != id {
		cosOpsAlertsSt.unloadArmed = id
		cosOpsAlertsSt.unloadMsg = ""
		cosOpsAlertsSt.mu.Unlock()
		return
	}
	cosOpsAlertsSt.unloadArmed = ""
	cosOpsAlertsSt.unloadBusy = id
	cosOpsAlertsSt.unloadMsg = ""
	cosOpsAlertsSt.mu.Unlock()
	c := s.client
	cur, _ := c.tenantInfo()
	taskID, ok := cosOpsUnloadConfirmIDInt(item)
	if !ok {
		cosOpsAlertsSt.mu.Lock()
		cosOpsAlertsSt.unloadBusy = ""
		cosOpsAlertsSt.unloadMsg = "无法确认卸货：任务编号缺失（后端数据不全）"
		cosOpsAlertsSt.mu.Unlock()
		return
	}
	proxy := item.Proxy
	go func() {
		err := c.platformConfirmUnload(taskID, proxy)
		a.cosMutateState(s, func() {
			if cur2, _ := c.tenantInfo(); cur2 != cur {
				return
			}
			cosOpsAlertsSt.mu.Lock()
			cosOpsAlertsSt.unloadBusy = ""
			if err != nil {
				cosOpsAlertsSt.unloadMsg = "确认卸货失败：" + err.Error()
			} else {
				cosOpsAlertsSt.unloadMsg = "已确认卸货：" + item.TaskNo
			}
			cosOpsAlertsSt.mu.Unlock()
			// 成功后立刻强刷报警（后端已清缓存），条目会消失；失败留着 msg 供人看。
			a.cosOpsAlertsEnsure(s, true)
		})
	}()
}

// cosOpsUnloadRows 卸货通知行：文案 + owner/ops 两击确认（viewer 只读不显示按钮）。
func (a *App) cosOpsUnloadRows(c *ui.Context, s *cosPanel, p *theme.Palette, d *cosOpsAlerts) {
	const maxRows = 8
	armed, busy, _ := cosOpsAlertsConfirmState()
	for i, x := range d.PendingUnload {
		if i >= maxRows {
			break
		}
		x := x
		ink := p.Foreground
		if x.Severity == "error" {
			ink = p.Destructive
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Margin(1, 0, 0, 0).Children(func() {
			ui.Text(c, "· "+cosOpsAlertHumanText(x.Text)).FontSize(textXs).TextColor(ink).Grow(1).MinWidth(0).MaxLines(2).Wrap()
			if s.client.cosCanOperate() {
				id := fmt.Sprint(x.ConfirmTaskID)
				if busy == id {
					ui.Spinner(c).FontSize(textXs)
					return
				}
				label := "确认卸货"
				if armed == id {
					label = "再点确认"
				}
				b := ui.ButtonBase(c.Key(s.key("ops-alert-unload-"+id))).Shrink(0).Radius(6).
					Padding(2, 8).Border(1, p.Primary.Alpha(0.6)).Label(label)
				b.Children(func() { ui.Text(c, label).FontSize(textXs).TextColor(p.Primary) })
				if b.Clicked() {
					a.cosOpsAlertsConfirmUnload(s, &x)
				}
			}
		})
	}
	if len(d.PendingUnload) > maxRows {
		ui.Text(c, fmt.Sprintf("… 另有 %d 条待卸货", len(d.PendingUnload)-maxRows)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
	}
}
