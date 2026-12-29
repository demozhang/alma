package app

// 无人车运营报警：低电量车辆（<15%）+ 任务延误（计划发车已过 >10 分钟仍未发车）。
// - 数据源：GET /v1/tenants/{t}/platform/ops-alerts（只读，阈值与 ops_autopilot 一致）；
// - 通知：独立 60s 轮询；首轮只建基线，新出现告警（低电车/延误任务）才发 Alma 原生 L2 通知；
// - 报警：今日运营/今日工作顶部报警横幅（列明细 + 交看板）+ 今日运营导航角标 + 红点；
// - 只读，不派车/不改任务/不代批。

import (
	"fmt"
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
	Severity         string   `json:"severity"`
	Text             string   `json:"text"`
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
		LowBatteryPct    float64 `json:"low_battery_pct"`
		TaskDelayMinutes int     `json:"task_delay_minutes"`
	} `json:"thresholds"`
	Counts struct {
		LowBattery          int `json:"low_battery"`
		LowBatteryOnline    int `json:"low_battery_online"`
		LowBatteryExecuting int `json:"low_battery_executing"`
		TaskDelay           int `json:"task_delay"`
		Total               int `json:"total"`
	} `json:"counts"`
	LowBattery    []cosOpsLowBattery `json:"low_battery"`
	TaskDelay     []cosOpsTaskDelay  `json:"task_delay"`
	VehiclesTotal int                `json:"vehicles_total"`
	TasksTotal    int                `json:"tasks_total"`
	TaskError     string             `json:"task_error"`
	Caveats       []string           `json:"caveats"`
}

type cosOpsAlertsState struct {
	mu      sync.Mutex
	tenant  string
	loading bool
	err     string
	data    *cosOpsAlerts
	at      time.Time
}

var cosOpsAlertsSt = &cosOpsAlertsState{}

func cosOpsAlertsSnapshot() *cosOpsAlerts {
	cosOpsAlertsSt.mu.Lock()
	defer cosOpsAlertsSt.mu.Unlock()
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
	// 角标只数要处理的：在线低电量 + 任务延误；离线停放/充电 0% 不刷角标（横幅里仍列出可展开）。
	return cosOpsAlertsActionableCount(cosOpsAlertsSt.data)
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
	return online + d.Counts.TaskDelay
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
		// 只对在线低电量发 L2 通知；离线/停放 0% 车保留在报警横幅「其他」里，不打断。
		if x.VehicleCode != "" && x.Online {
			out = append(out, "low_battery:"+x.VehicleCode)
		}
	}
	for _, x := range d.TaskDelay {
		if x.TaskNo != "" {
			out = append(out, "task_delay:"+x.TaskNo)
		}
	}
	return out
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
	cosOpsBaseline       map[string]bool
	cosOpsBaselineTenant string
)

// cosOpsAlertGate L2 门控：首轮/换租户只建基线；之后出现新告警才发 Alma 原生通知。
// 只在 60s 轮询 goroutine 调用（单写者，无需锁）。
func (a *App) cosOpsAlertGate(tenant string, d *cosOpsAlerts) {
	if d == nil {
		return
	}
	if cosOpsBaselineTenant != tenant {
		cosOpsBaselineTenant = tenant
		cosOpsBaseline = nil
	}
	keys := cosOpsAlertKeys(d)
	newKeys := cosNewOpsAlertKeys(cosOpsBaseline, keys)
	cur := map[string]bool{}
	for _, k := range keys {
		cur[k] = true
	}
	cosOpsBaseline = cur
	if len(newKeys) == 0 {
		return
	}
	low, delay := 0, 0
	for _, k := range newKeys {
		if strings.HasPrefix(k, "low_battery:") {
			low++
		} else if strings.HasPrefix(k, "task_delay:") {
			delay++
		}
	}
	parts := make([]string, 0, 3)
	if low > 0 {
		parts = append(parts, fmt.Sprintf("新增低电量车辆 %d 台", low))
	}
	if delay > 0 {
		parts = append(parts, fmt.Sprintf("新增任务延误 %d 条", delay))
	}
	detail := strings.Join(parts, " · ")
	if len(d.LowBattery) > 0 {
		focus := d.LowBattery[0]
		for _, x := range d.LowBattery {
			if x.Executing {
				focus = x
				break
			}
		}
		detail += "；" + focus.Text
	} else if len(d.TaskDelay) > 0 {
		detail += "；" + d.TaskDelay[0].Text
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

// cosOpsAlertsBanner 今日运营/今日工作顶部报警卡（低电量 + 任务延误）。
// 低电量重点显示「在线且执行任务」的车；在线无任务次之；离线/充电/0% 停放车折叠到其他。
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
	actionable := cosOpsAlertsActionableCount(d)
	border := p.Border
	bg := p.Muted.Alpha(0.25)
	titleInk := p.Foreground
	if total > 0 {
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
			if total == 0 {
				title = "✅ 无人车报警"
			}
			ui.Text(c, title).FontSize(textSm).FontWeight(600).TextColor(titleInk).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if total > 0 {
				if len(executing) > 0 {
					g2Badge(c, fmt.Sprintf("在线执行 %d", len(executing)), p.Destructive, ui.Color{}, p.Border)
				}
				g2Badge(c, fmt.Sprintf("低电量 %d", d.Counts.LowBattery), p.MutedForeground, ui.Color{}, p.Border)
				delayInk := p.MutedForeground
				if d.Counts.TaskDelay > 0 {
					delayInk = cvIndAmber(p)
				}
				g2Badge(c, fmt.Sprintf("任务延误 %d", d.Counts.TaskDelay), delayInk, ui.Color{}, p.Border)
			}
			rb := ui.ButtonBase(c.Key(s.key("ops-alerts-refresh"))).Shrink(0).Label("刷新")
			rb.Children(func() { ui.Text(c, "刷新").FontSize(textXs).TextColor(p.MutedForeground) })
			if rb.Clicked() {
				a.cosOpsAlertsEnsure(s, true)
			}
		})
		ui.Text(c, fmt.Sprintf("阈值：低电量 <%.0f%% · 任务延误=计划发车已过 >%d 分钟仍未发车（%s · 只读平台数据）",
			d.Thresholds.LowBatteryPct, d.Thresholds.TaskDelayMinutes, d.Day)).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		if d.TaskError != "" {
			ui.Text(c, "任务数据读取失败："+d.TaskError).FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
		}
		if total == 0 {
			ui.Text(c, "当前没有低电量车辆，也没有任务延误。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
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
