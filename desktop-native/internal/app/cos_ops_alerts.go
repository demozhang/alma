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
	id, _ := s.client.tenantInfo()
	if id == "" || !cosTenantIsUnmanned(s) {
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
	id, _ := s.client.tenantInfo()
	if id == "" || !cosTenantIsUnmanned(s) {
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
		cosOpsAlertBannerTab = ""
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
	if !cosNotifyReserve(cosNotifyKey("ops_alerts", tenant, newKeys...)) {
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
			Title:    fmt.Sprintf("承诺 OS：无人车报警新增 %d 条", n),
			Message:  detail,
			CTA:      "打开今日运营",
			Route:    cosRoute,
			Priority: true,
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
	id, _ := s.client.tenantInfo()
	if id == "" || !cosTenantIsUnmanned(s) {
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

// ---- 报警横幅 KPI 视图（2026-12-31 重构：状态头 + 分类 KPI + 当前分类详情）----

const (
	cosOpsAlertTabExecuting  = "executing"
	cosOpsAlertTabOnlineIdle = "online_idle"
	cosOpsAlertTabDelay      = "delay"
	cosOpsAlertTabUnload     = "unload"
	cosOpsAlertTabOther      = "other"
)

// cosOpsAlertBannerTab 横幅当前选中的报警分类（"" = 按优先级自动选择）。
// 与既有 cosOpsLowBattExpanded（报警页“其他低电”折叠）语义分离。
var cosOpsAlertBannerTab string

// cosOpsAlertBannerResetTab 复位横幅分类选择（测试/切租户辅助）。
func cosOpsAlertBannerResetTab() { cosOpsAlertBannerTab = "" }

// cosOpsSplitLowBattery 把低电量车辆分成：执行中 / 在线空闲 / 其他（离线、充电、无任务）。
func cosOpsSplitLowBattery(d *cosOpsAlerts) (executing, onlineIdle, others []cosOpsLowBattery) {
	if d == nil {
		return
	}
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
	return
}

// cosOpsLowBatteryTotal 低电合计台数：列表长度与 counts 取大值，避免只有 counts 或只有列表时漏数。
func cosOpsLowBatteryTotal(d *cosOpsAlerts) int {
	if d == nil {
		return 0
	}
	n := len(d.LowBattery)
	if d.Counts.LowBattery > n {
		n = d.Counts.LowBattery
	}
	ex, oi, other := cosOpsSplitLowBattery(d)
	if s := len(ex) + len(oi) + len(other); s > n {
		n = s
	}
	return n
}

func cosOpsTaskDelayTotal(d *cosOpsAlerts) int {
	if d == nil {
		return 0
	}
	n := len(d.TaskDelay)
	if d.Counts.TaskDelay > n {
		n = d.Counts.TaskDelay
	}
	return n
}

// cosOpsAlertCategoryCounts 5 个分类的数量（列表优先；列表整体缺失时用 counts 兜底，不编明细）。
func cosOpsAlertCategoryCounts(d *cosOpsAlerts) (executing, onlineIdle, delay, unload, other int) {
	if d == nil {
		return
	}
	ex, oi, ot := cosOpsSplitLowBattery(d)
	executing, onlineIdle, other = len(ex), len(oi), len(ot)
	if len(d.LowBattery) == 0 {
		if executing == 0 && d.Counts.LowBatteryExecuting > 0 {
			executing = d.Counts.LowBatteryExecuting
		}
		if onlineIdle == 0 && d.Counts.LowBatteryOnline > d.Counts.LowBatteryExecuting {
			if v := d.Counts.LowBatteryOnline - d.Counts.LowBatteryExecuting; v > 0 {
				onlineIdle = v
			}
		}
		total := d.Counts.LowBattery
		if total == 0 {
			total = d.Counts.LowBatteryOnline
		}
		if rem := total - executing - onlineIdle; rem > other {
			other = rem
		}
	}
	delay = len(d.TaskDelay)
	if delay == 0 && d.Counts.TaskDelay > 0 {
		delay = d.Counts.TaskDelay
	}
	unload = cosOpsUnloadCount(d)
	return
}

func cosOpsAlertTabCount(d *cosOpsAlerts, tab string) int {
	ex, oi, delay, unload, other := cosOpsAlertCategoryCounts(d)
	switch tab {
	case cosOpsAlertTabExecuting:
		return ex
	case cosOpsAlertTabOnlineIdle:
		return oi
	case cosOpsAlertTabDelay:
		return delay
	case cosOpsAlertTabUnload:
		return unload
	case cosOpsAlertTabOther:
		return other
	}
	return 0
}

// cosOpsAlertDefaultTab 默认选中优先级：
// 执行中低电 > 待卸货(error超时) > 任务延误 > 在线空闲低电 > 待卸货(warning) > 其他低电。
func cosOpsAlertDefaultTab(d *cosOpsAlerts) string {
	ex, oi, delay, unload, other := cosOpsAlertCategoryCounts(d)
	switch {
	case ex > 0:
		return cosOpsAlertTabExecuting
	case unload > 0 && cosOpsUnloadAnyError(d):
		return cosOpsAlertTabUnload
	case delay > 0:
		return cosOpsAlertTabDelay
	case oi > 0:
		return cosOpsAlertTabOnlineIdle
	case unload > 0:
		return cosOpsAlertTabUnload
	case other > 0:
		return cosOpsAlertTabOther
	}
	return ""
}

// cosOpsAlertBannerActiveTab 当前生效分类：手选分类刷新后变空则回自动选择（并清掉旧选择）。
func cosOpsAlertBannerActiveTab(d *cosOpsAlerts) string {
	if d == nil {
		return ""
	}
	if tab := cosOpsAlertBannerTab; tab != "" && cosOpsAlertTabCount(d, tab) > 0 {
		return tab
	}
	cosOpsAlertBannerTab = ""
	return cosOpsAlertDefaultTab(d)
}

// cosOpsAlertsAllClear 全清判定：低电、任务延误、待卸货都为 0，且任务数据读取没有报错。
func cosOpsAlertsAllClear(d *cosOpsAlerts) bool {
	if d == nil {
		return false
	}
	if strings.TrimSpace(d.TaskError) != "" {
		return false
	}
	return cosOpsLowBatteryTotal(d) == 0 && cosOpsTaskDelayTotal(d) == 0 && cosOpsUnloadCount(d) == 0
}

func cosOpsSortTaskDelays(items []cosOpsTaskDelay) []cosOpsTaskDelay {
	out := append([]cosOpsTaskDelay(nil), items...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].LateMinutes > out[j].LateMinutes })
	return out
}

// cosOpsAlertsHeaderMeta 报警独立页标题带的精简口径：数据时间和来源用用户能看懂的话。
// 低电/延误/待卸阈值移到各自指标卡副说明——窄栏（右栏约 460px）标题带只容一行，
// 长串阈值会被省略号截掉，连数据日都看不见；阈值跟着对应指标反而更好读。
func cosOpsAlertsHeaderMeta(d *cosOpsAlerts) string {
	if d == nil {
		return ""
	}
	return "截至 " + orDash(d.Day) + " · 来自车辆平台"
}

// cosOpsAlertsBanner 今日运营/今日工作顶部报警卡（状态头 + 分类 KPI + 当前分类详情）。
// 只读平台数据；交看板/卸货确认沿用既有动作；旧服务端缺 pending_unload 时按 0 优雅降级。
func (a *App) cosOpsAlertsBanner(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s == nil || s.client == nil {
		return
	}
	if !cosTenantIsUnmanned(s) {
		return
	}
	a.cosOpsAlertsEnsure(s, false)
	// 已交看板的报警刷新后仍要显示当前看板列状态；只读关联，不写平台/看板。
	a.cosBoardSyncEnsureIfAvailable(s, false)
	d := cosOpsAlertsSnapshot()
	if d == nil {
		if err := cosOpsAlertsErr(); err != "" {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Margin(0, 0, 6, 0).Children(func() {
				ui.Text(c, "无人车运营报警读取失败："+cosHumanErrorText(err)).FontSize(textXs).TextColor(p.Destructive).Grow(1).MinWidth(0).Wrap()
				if cosUXErrRetryable(err) {
					if mgBtn(c.Key(s.key("ops-alerts-banner-retry")), p, btnOpt{V: btnGhost, Sm: true, Label: "重试"}).Shrink(0).Clicked() {
						a.cosOpsAlertsEnsure(s, true)
						a.cosBoardSyncEnsureIfAvailable(s, true)
					}
				}
			})
		}
		return
	}
	execN, idleN, delayN, unloadN, otherN := cosOpsAlertCategoryCounts(d)
	lowTotal := cosOpsLowBatteryTotal(d)
	taskErr := strings.TrimSpace(d.TaskError)
	allClear := cosOpsAlertsAllClear(d)
	urgent := execN > 0 || (unloadN > 0 && cosOpsUnloadAnyError(d))
	hasAny := lowTotal > 0 || delayN > 0 || unloadN > 0 || taskErr != ""
	// Raycast：动作旁标快捷键；数字键 1..4 切换报警分类，输入框聚焦时不抢键。
	if c != nil && !c.TextFocused() {
		for _, k := range []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4} {
			if c.Shortcut(0, k) {
				if tab := cosOpsAlertShortcutTab(k, execN, idleN, delayN, unloadN); tab != "" {
					cosOpsAlertBannerTab = tab
				}
			}
		}
	}
	active := cosOpsAlertBannerActiveTab(d)
	border := p.Border
	bg := p.Muted.Alpha(0.25)
	if urgent {
		border = p.Destructive.Alpha(0.45)
		bg = p.Destructive.Alpha(0.06)
	} else if hasAny {
		border = cvIndAmber(p).Alpha(0.5)
		bg = cvIndAmber(p).Alpha(0.07)
	}
	ui.Column(c).FillWidth().Padding(14).Radius(radiusMd).Border(1, border).Background(bg).Margin(0, 0, 16, 0).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "无人车报警").FontSize(cosTitle).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			status, statusInk := "正常", cosIndGreen(p)
			if urgent {
				status, statusInk = "有紧急项 · 需立即处理", p.Destructive
			} else if hasAny {
				status, statusInk = "需关注", cvIndAmber(p)
			}
			g2Badge(c, status, statusInk, ui.Color{}, p.Border)
			if mgBtn(c.Key(s.key("ops-alerts-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
				a.cosOpsAlertsEnsure(s, true)
				a.cosBoardSyncEnsureIfAvailable(s, true)
			}
		})
		ui.Text(c, fmt.Sprintf("截至 %s · 车辆平台数据 · 低电共 %d 台", orDash(d.Day), lowTotal)).
			FontSize(cosTextMeta).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
		if taskErr != "" {
			ui.Text(c, "任务数据读取失败："+taskErr).FontSize(cosTextMeta).TextColor(p.Destructive).Margin(4, 0, 0, 0).Wrap()
		}
		// 2×2 分类大卡（2027-01-02 改版：原单行 4 张挤在 480 宽右栏里，每张约 100px、标签截断、字号 11px，
		// 创始人反馈「太拥挤、看不清、不好点」；2×2 后标签完整、可点面积翻倍，当前分类一眼高亮）。
		delayHint := "计划发车已过"
		if d.Thresholds.TaskDelayMinutes > 0 {
			delayHint = fmt.Sprintf("超 %d 分钟未发车", d.Thresholds.TaskDelayMinutes)
		}
		unloadHint := "需要你确认"
		if unloadN > 0 && cosOpsUnloadAnyError(d) {
			unloadHint = "有超时未确认"
		}
		ui.Row(c).FillWidth().AlignItems(ui.Stretch).Gap(8).Margin(12, 0, 0, 0).Children(func() {
			a.cosOpsAlertKPICard(c, s, p, d, cosOpsAlertTabExecuting, "执行中低电", execN, "最需优先处理", active == cosOpsAlertTabExecuting, execN > 0)
			a.cosOpsAlertKPICard(c, s, p, d, cosOpsAlertTabOnlineIdle, "在线空闲低电", idleN, "建议充电", active == cosOpsAlertTabOnlineIdle, idleN > 0)
		})
		ui.Row(c).FillWidth().AlignItems(ui.Stretch).Gap(8).Margin(8, 0, 0, 0).Children(func() {
			a.cosOpsAlertKPICard(c, s, p, d, cosOpsAlertTabDelay, "任务延误", delayN, delayHint, active == cosOpsAlertTabDelay, delayN > 0)
			a.cosOpsAlertKPICard(c, s, p, d, cosOpsAlertTabUnload, "待卸货", unloadN, unloadHint, active == cosOpsAlertTabUnload, unloadN > 0)
		})
		a.cosOpsAlertOtherRow(c, s, p, otherN, active == cosOpsAlertTabOther)
		// 当前分类详情
		if active != "" {
			a.cosOpsAlertBannerDetail(c, s, p, d, active)
		} else if allClear {
			ui.Text(c, "当前没有低电量车辆，也没有任务延误或待卸货。").
				FontSize(textSm).TextColor(p.MutedForeground).Margin(10, 0, 0, 0).Wrap()
		} else if taskErr != "" {
			ui.Text(c, "任务数据读取失败，暂时无法判断任务延误；请刷新重试或查看全部报警。").
				FontSize(cosTextMeta).TextColor(cvIndAmber(p)).Margin(10, 0, 0, 0).Wrap()
		}
		// 交看板的常驻行内反馈：紧贴报警操作区，不再只靠屏幕底部 4 秒 toast。
		if note := strings.TrimSpace(s.boardNote); note != "" {
			ink := p.MutedForeground
			switch s.boardNoteTone {
			case "ok":
				ink = cosIndGreen(p)
			case "err":
				ink = p.Destructive
			}
			ui.Text(c, note).FontSize(cosTextMeta).TextColor(ink).Margin(8, 0, 0, 0).Wrap()
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(12, 0, 0, 0).Children(func() {
			ui.Text(c, "点「查看全部报警」可看全部分类明细并处理。").FontSize(cosTextMeta).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
			if mgBtn(c.Key(s.key("ops-alerts-view-all")), p, btnOpt{V: btnOutlineSm, Label: "查看全部报警"}).Shrink(0).Clicked() {
				a.cosEnterSection(s, cosSecOpsAlerts)
			}
		})
		if _, _, msg := cosOpsAlertsConfirmState(); msg != "" {
			ink := p.MutedForeground
			if strings.HasPrefix(msg, "没能确认已卸货") {
				ink = p.Destructive
			}
			ui.Text(c, msg).FontSize(cosTextMeta).TextColor(ink).Margin(6, 0, 0, 0).Wrap()
		}
	})
}

// cosOpsAlertKPICard 一张分类 KPI 卡（数量为 0 时不可点；当前选中态高亮）。
func (a *App) cosOpsAlertKPICard(c *ui.Context, s *cosPanel, p *theme.Palette, d *cosOpsAlerts, tab, label string, count int, hint string, active, clickable bool) {
	if count == 0 {
		hint = "无"
	}
	ink := p.Foreground
	switch tab {
	case cosOpsAlertTabExecuting:
		if count > 0 {
			ink = p.Destructive
		}
	case cosOpsAlertTabDelay, cosOpsAlertTabOnlineIdle:
		if count > 0 {
			ink = cvIndAmber(p)
		}
	case cosOpsAlertTabUnload:
		if count > 0 {
			if cosOpsUnloadAnyError(d) {
				ink = p.Destructive
			} else {
				ink = cvIndAmber(p)
			}
		}
	}
	if count == 0 {
		ink = p.MutedForeground
	}
	border := p.Border.Alpha(0.85)
	bg := p.Card
	if active {
		border = p.Primary.Alpha(0.65)
		bg = p.Primary.Alpha(0.08)
	}
	card := ui.ButtonBase(c.Key(s.key("ops-alert-kpi-"+tab))).Grow(1).Basis(0).MinWidth(0).Shrink(0).
		Padding(10, 12).Radius(radiusMd).Border(1, border).Background(bg).AlignItems(ui.Start).Label(label)
	if clickable && card.Hovered() && !active {
		card.Background(rowHover(p))
	}
	card.Children(func() {
		// ButtonBase 默认横向排布子元素；KPI 必须用竖向 Column 分三层（标签→数字→提示），
		// 否则三段会挤在同一行甚至重叠（右栏真实版式回归）。
		ui.Column(c).FillWidth().MinWidth(0).Gap(2).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, label).FontSize(textSm).FontWeight(500).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
				if clickable {
					if keyHint := cosOpsAlertShortcutHint(tab, count); keyHint != "" {
						cosKeycap(c, p, keyHint)
					}
				}
			})
			ui.Text(c, strconv.Itoa(count)).FontSize(20).FontWeight(650).TextColor(ink).Margin(2, 0, 0, 0)
			ui.Text(c, hint).FontSize(cosTextMeta).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
		})
	})
	if clickable {
		card.OnClick(func() { cosOpsAlertBannerTab = tab })
	}
}

// cosOpsAlertOtherRow 次要“其他低电（离线/充电/无任务）”行：显示真实数量，数量>0 可切换详情。
func (a *App) cosOpsAlertOtherRow(c *ui.Context, s *cosPanel, p *theme.Palette, n int, active bool) {
	border := p.Border.Alpha(0.85)
	bg := p.Card
	accent := p.Primary
	if active {
		border = p.Primary.Alpha(0.65)
		bg = p.Primary.Alpha(0.08)
	}
	row := ui.ButtonBase(c.Key(s.key("ops-alert-kpi-"+cosOpsAlertTabOther))).FillWidth().Shrink(0).Height(40).
		Padding(0, 12).Margin(8, 0, 0, 0).Radius(radiusMd).Border(1, border).Background(bg).AlignItems(ui.Center).Gap(8).Label("其他低电")
	if n > 0 && row.Hovered() && !active {
		row.Background(rowHover(p))
	}
	row.Children(func() {
		ui.Text(c, "其他低电（离线/充电/无任务）").FontSize(textSm).FontWeight(500).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		ui.Text(c, fmt.Sprintf("%d 台", n)).FontSize(textSm).FontWeight(600).TextColor(p.MutedForeground).Shrink(0)
		if active {
			ui.Text(c, "当前").FontSize(textSm).TextColor(accent).Shrink(0)
		} else if n > 0 {
			ui.Text(c, "查看 ›").FontSize(textSm).TextColor(accent).Shrink(0)
		}
	})
	if n > 0 {
		row.OnClick(func() { cosOpsAlertBannerTab = cosOpsAlertTabOther })
	}
}

// cosOpsAlertBannerDetail 当前分类详情（只显示当前分类；低电/延误/待卸货复用卡片行）。
func (a *App) cosOpsAlertBannerDetail(c *ui.Context, s *cosPanel, p *theme.Palette, d *cosOpsAlerts, tab string) {
	executing, onlineIdle, others := cosOpsSplitLowBattery(d)
	execN, idleN, delayN, unloadN, otherN := cosOpsAlertCategoryCounts(d)
	switch tab {
	case cosOpsAlertTabExecuting:
		ui.Text(c, fmt.Sprintf("执行中低电（%d 台）", execN)).FontSize(textBody).FontWeight(600).TextColor(p.Destructive).Margin(14, 0, 6, 0)
		a.cosOpsAlertBatteryCards(c, s, p, d, executing)
	case cosOpsAlertTabOnlineIdle:
		ui.Text(c, fmt.Sprintf("在线空闲低电（%d 台）", idleN)).FontSize(textBody).FontWeight(600).TextColor(cvIndAmber(p)).Margin(14, 0, 6, 0)
		a.cosOpsAlertBatteryCards(c, s, p, d, onlineIdle)
	case cosOpsAlertTabOther:
		ui.Text(c, fmt.Sprintf("其他低电（离线/充电/无任务，%d 台）", otherN)).FontSize(textBody).FontWeight(600).TextColor(p.Foreground).Margin(14, 0, 6, 0)
		a.cosOpsAlertBatteryCards(c, s, p, d, others)
	case cosOpsAlertTabDelay:
		ui.Text(c, fmt.Sprintf("任务延误（%d 条，按延误分钟降序）", delayN)).FontSize(textBody).FontWeight(600).TextColor(cvIndAmber(p)).Margin(14, 0, 6, 0)
		items := cosOpsSortTaskDelays(d.TaskDelay)
		if len(items) == 0 {
			if delayN > 0 {
				ui.Text(c, "任务延误明细未返回（查看全部报警或刷新重试）。").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
			}
			return
		}
		for i, x := range items {
			if i >= 6 {
				break
			}
			a.cosOpsAlertTaskRow(c, s, p, d, x)
		}
		if len(items) > 6 {
			ui.Text(c, fmt.Sprintf("另有 %d 条任务延误，查看全部报警可看全部。", len(items)-6)).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
	case cosOpsAlertTabUnload:
		label := fmt.Sprintf("待卸货（%d 条）", unloadN)
		if d.Thresholds.UnloadWaitMinutes > 0 {
			label = fmt.Sprintf("待卸货（%d 条 · 等待超 %.0f 分钟标红）", unloadN, d.Thresholds.UnloadWaitMinutes)
		}
		ui.Text(c, label).FontSize(textBody).FontWeight(600).TextColor(cvIndAmber(p)).Margin(14, 0, 6, 0)
		a.cosOpsUnloadRows(c, s, p, d)
		if unloadN > 0 && len(d.PendingUnload) == 0 {
			ui.Text(c, "待卸货明细未返回（查看全部报警或刷新重试）。").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		}
	}
}

// cosOpsAlertBatteryCards 当前低电分类的卡片行（不截断，避免漏看；全部明细仍可在报警页看）。
func (a *App) cosOpsAlertBatteryCards(c *ui.Context, s *cosPanel, p *theme.Palette, d *cosOpsAlerts, items []cosOpsLowBattery) {
	if len(items) == 0 {
		ui.Text(c, "该分类没有可展示的明细（后端未返回列表）。").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		return
	}
	for _, x := range items {
		a.cosOpsAlertBatteryRow(c, s, p, d, x)
	}
}

var cosOpsLowBattExpanded bool

// cosOpsAlertBoardAction 一条报警的看板动作：已关联显示状态+打开看板；未关联显示「交看板」。
func (a *App) cosOpsAlertBoardAction(c *ui.Context, s *cosPanel, p *theme.Palette, ref cosBoardRef, title, detail, link string) {
	key := ref.Key()
	if s.boardBusy != nil && s.boardBusy[key] {
		ui.Text(c, "交看板中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
		return
	}
	if _, ok := cosBoardSyncGet(ref); ok {
		a.cosBoardStatusBadge(c, p, ref)
		ob := ui.ButtonBase(c.Key(s.key("ops-alert-board-open-" + ref.Key()))).Shrink(0).Label("打开看板")
		ob.Children(func() { ui.Text(c, "打开看板").FontSize(textXs).TextColor(p.Primary) })
		if ob.Clicked() {
			a.cosOpenBoardPage()
		}
		return
	}
	if s.boardErrs != nil && strings.TrimSpace(s.boardErrs[key]) != "" {
		ui.Column(c).Shrink(0).AlignItems(ui.End).Children(func() {
			rb := ui.ButtonBase(c.Key(s.key("ops-alert-board-retry-" + ref.Key()))).Shrink(0).Label("重试")
			rb.Children(func() { ui.Text(c, "重试").FontSize(textXs).TextColor(p.Primary) })
			if rb.Clicked() {
				a.cosSendToBoardRef(s, title, detail, link, ref, "无人车报警")
			}
			ui.Text(c, "交看板失败").FontSize(10).TextColor(p.Destructive).MaxLines(1)
		})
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

// cosOpsAlertsCancelUnload 收起待卸确认卡，不发任何请求。
func cosOpsAlertsCancelUnload() {
	cosOpsAlertsSt.mu.Lock()
	defer cosOpsAlertsSt.mu.Unlock()
	if cosOpsAlertsSt.unloadBusy != "" {
		return
	}
	cosOpsAlertsSt.unloadArmed = ""
	cosOpsAlertsSt.unloadMsg = ""
}

// cosOpsAlertsConfirmUnload 卸货二次确认：第一击在卡片里展开「确认这单已经卸完了吗？」的确认卡，
// 第二击才发写口；必须由本人再次确认，确认后会记名并向车辆平台核对。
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
		cosOpsAlertsSt.unloadMsg = "没能确认已卸货：缺少任务编号，请刷新后再试。"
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
				cosOpsAlertsSt.unloadMsg = "没能确认已卸货：" + cosHumanError(err)
			} else {
				cosOpsAlertsSt.unloadMsg = "已确认卸货：" + item.TaskNo
			}
			cosOpsAlertsSt.mu.Unlock()
			// 成功后立刻强刷报警（后端已清缓存），条目会消失；失败留着 msg 供人看。
			a.cosOpsAlertsEnsure(s, true)
		})
	}()
}

// cosOpsAlertUnloadRows 待卸货卡片行（limit>0 时最多展示 limit 条；<=0 不限制）。
func (a *App) cosOpsAlertUnloadRows(c *ui.Context, s *cosPanel, p *theme.Palette, d *cosOpsAlerts, limit int) {
	if d == nil {
		return
	}
	n := len(d.PendingUnload)
	for i, x := range d.PendingUnload {
		if limit > 0 && i >= limit {
			break
		}
		x := x
		a.cosOpsAlertUnloadRow(c, s, p, x)
	}
	if limit > 0 && n > limit {
		ui.Text(c, fmt.Sprintf("… 另有 %d 条待卸货，查看全部报警可看全部", n-limit)).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
}

// cosOpsUnloadRows 卸货通知卡片行（横幅当前分类详情最多 8 条）。
func (a *App) cosOpsUnloadRows(c *ui.Context, s *cosPanel, p *theme.Palette, d *cosOpsAlerts) {
	a.cosOpsAlertUnloadRows(c, s, p, d, 8)
}

// cosUVDTaskIDText any 形式的 task_id（JSON float64 / string / nil）→ 可复制文本；0/nil 返回空。
func cosUVDTaskIDText(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case float64:
		if t == 0 {
			return ""
		}
		return fmt.Sprintf("%.0f", t)
	case int:
		if t == 0 {
			return ""
		}
		return itoa(t)
	case string:
		return strings.TrimSpace(t)
	default:
		return strings.TrimSpace(fmt.Sprint(v))
	}
}

// cosUVDUnloadCopyText 待卸货卡复制文案：任务号 + 任务ID + 落库状态(raw)。
// 未知状态原样保留 raw；代点时同时保留原任务号。
func cosUVDUnloadCopyText(x cosOpsPendingUnload) string {
	taskNo := strings.TrimSpace(x.ConfirmTaskNo)
	if taskNo == "" {
		taskNo = strings.TrimSpace(x.TaskNo)
	}
	parts := make([]string, 0, 4)
	if taskNo != "" {
		parts = append(parts, "任务号 "+taskNo)
	}
	id := cosUVDTaskIDText(x.ConfirmTaskID)
	if id == "" {
		id = cosUVDTaskIDText(x.TaskID)
	}
	if id != "" {
		parts = append(parts, "任务ID "+id)
	}
	parts = append(parts, "源平台落库状态 "+cosUVDTaskStatusLabelWithRaw(x.Status))
	if orig := strings.TrimSpace(x.TaskNo); orig != "" && orig != taskNo {
		parts = append(parts, "原任务号 "+orig)
	}
	return strings.Join(parts, " · ")
}

// cosOpsAlertUnloadRow 一张待卸货卡片：待卸徽标（统一映射派生）/ 任务号 / 车牌 / 路线 /
// 等待分钟 / 代点标记 + 负责人或运营二次确认（其他人只能查看，不显示操作按钮）。
// 确认逻辑沿用 cosOpsAlertsConfirmUnload 不变；徽标明确不把 completed 写成已卸货。
func (a *App) cosOpsAlertUnloadRow(c *ui.Context, s *cosPanel, p *theme.Palette, x cosOpsPendingUnload) {
	armed, busy, _ := cosOpsAlertsConfirmState()
	id := fmt.Sprint(x.ConfirmTaskID)
	ink := p.Foreground
	border := p.Border.Alpha(0.75)
	bg := p.Muted.Alpha(0.16)
	badgeInk := cvIndAmber(p)
	if x.Severity == "error" {
		ink = p.Destructive
		border = p.Destructive.Alpha(0.3)
		bg = p.Destructive.Alpha(0.05)
		badgeInk = p.Destructive
	}
	taskNo := strings.TrimSpace(x.ConfirmTaskNo)
	if taskNo == "" {
		taskNo = strings.TrimSpace(x.TaskNo)
	}
	if taskNo == "" {
		taskNo = "—"
	}
	badge := cosUVDTaskUnloadBadge(x.Status)
	if x.Severity == "error" {
		badge = "等待超时"
	}
	stMeta := cosUVDTaskStatusMetaOf(x.Status)
	ui.Column(c).FillWidth().Padding(10, 12).Margin(0, 0, 8, 0).Radius(radiusMd).
		Border(1, border).Background(bg).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			be := g2Badge(c, badge, badgeInk, ui.Color{}, p.Border)
			if stMeta.Raw != "" {
				tip := stMeta.A11y + "；待卸队列标记：" + badge
				be.Label(tip).Tooltip(tip)
			}
			ui.Text(c, "任务 "+taskNo).FontSize(textBody).FontWeight(600).TextColor(ink).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if (ghostIcon{w: 18, radius: radiusMd, icon: 11, fg: p.MutedForeground, hoverBg: p.Muted.Alpha(.5)}).build(c, p, luCopy, "复制任务号/ID/状态").Clicked() {
				c.WriteClipboard(cosUVDUnloadCopyText(x))
			}
			if x.Proxy {
				g2Badge(c, "代点", p.Primary, ui.Color{}, p.Border)
			}
			if cosRoleCanWriteCard(s) {
				if busy == id {
					ui.Spinner(c).FontSize(textXs)
				} else if armed == id {
					if mgBtn(c.Key(s.key("ops-alert-unload-cancel-top-"+id)), p, btnOpt{V: btnGhost, Sm: true, Label: "取消"}).Shrink(0).Clicked() {
						cosOpsAlertsCancelUnload()
					}
				} else {
					if mgBtn(c.Key(s.key("ops-alert-unload-"+id)), p, btnOpt{V: btnOutlineSm, Label: "确认已卸货"}).Shrink(0).Clicked() {
						a.cosOpsAlertsConfirmUnload(s, &x)
					}
				}
			}
		})
		meta := make([]string, 0, 4)
		plate := strings.TrimSpace(x.PlateNo)
		if plate != "" {
			meta = append(meta, "车牌 "+plate)
		}
		o, de := strings.TrimSpace(x.Origin), strings.TrimSpace(x.Dest)
		if o != "" || de != "" {
			if o == "" {
				o = "—"
			}
			if de == "" {
				de = "—"
			}
			meta = append(meta, "路线 "+o+" → "+de)
		}
		if x.WaitingMinutes != nil {
			meta = append(meta, fmt.Sprintf("已等待 %.0f 分钟", *x.WaitingMinutes))
		} else {
			meta = append(meta, "等待时间未知")
		}
		if plate == "" && o == "" && de == "" {
			if txt := cosOpsAlertHumanText(x.Text); txt != "" {
				meta = append(meta, txt)
			}
		}
		ui.Text(c, strings.Join(meta, " · ")).FontSize(cosTextMeta).LineHeight(lhSm).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		if armed == id && busy != id && cosRoleCanWriteCard(s) {
			ui.Column(c).FillWidth().Padding(8, 10).Margin(8, 0, 0, 0).Radius(radiusSm).
				Border(1, p.Primary.Alpha(0.35)).Background(p.Primary.Alpha(0.06)).Gap(4).Children(func() {
				ui.Text(c, "确认这单已经卸完了吗？").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Wrap()
				ui.Text(c, "确认后会记下你的名字，并立刻向车辆平台核对结果；核对失败不算完成。").
					FontSize(textXs).TextColor(p.MutedForeground).Wrap()
				ui.Row(c).Gap(6).AlignItems(ui.Center).Margin(2, 0, 0, 0).Children(func() {
					if mgBtn(c.Key(s.key("ops-alert-unload-confirm-"+id)), p, btnOpt{V: btnPrimary, Sm: true, Label: "确认已卸货"}).Shrink(0).Clicked() {
						a.cosOpsAlertsConfirmUnload(s, &x)
					}
					if mgBtn(c.Key(s.key("ops-alert-unload-cancel-"+id)), p, btnOpt{V: btnGhost, Sm: true, Label: "先不确认"}).Shrink(0).Clicked() {
						cosOpsAlertsCancelUnload()
					}
				})
			})
		}
	})
}
