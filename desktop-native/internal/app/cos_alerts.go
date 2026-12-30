package app

// COS 主栏功能区 P2 切片：报警通知（2026-12-27，设计：commitment-os
// docs/plans/2026-12-27-COS-Alma-功能区与整体UI设计.md §4 功能分区表）。
//
// 内容：流程报警与通知的只读列表。数据源与控制台「报警与通知」页
// （console/slack.html paintAlerts）同源：
//
//	GET /v1/tenants/{t}/app-plugins/shengbao-waylink/alerts?object_type=order
//	  → {alerts:[{rule,severity,title,summary,count,owner,action,samples[]}],
//	     counts:{error,warn,info}, generated_at, ...}
//	GET /v1/tenants/{t}/app-plugins/shengbao-waylink/workflows?limit=1
//	  → {notifications:[{id,kind,title,summary,at,status,trigger,
//	     created,closed,superseded,unchanged,reopened,advanced}],
//	     notifications_hidden_noop, notifications_hidden_routine,
//	     last_run:{id,at,status,...,error}, counts:{...}, agent:{...,latest_run}}
//
// 通知只列有业务进展（关单/重开/推进）或失败的巡检——后端已过滤 routine
// （notification_rule 写死此口径），客户端不再造过滤；被隐藏的条数如实展示一行。
//
// 真值细节与实测数字见 worktree 根 PROBE-alerts.md（字段不猜，实测钉死）。
// 红线：只读聚合；不新造写操作/后端 API；缺数据如实空态；租户没装盛包插件
// （两端点 404 PLUGIN_NOT_FOUND）时如实提示换租户。
//
// 模式照 P1（cos_sections.go）：客户端只读方法挂 *cosClient（Go 允许同类型
// 方法分散多文件）；本分区状态用本文件的包级单例 cosalertsSt，不动 cosPanel。

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	cosSecAlerts = "alerts"
	// cosAlertsPlugin 是数据源插件 id（与控制台/「今日运营」同源；PROBE 实测：
	// 别的租户两端点回 404 PLUGIN_NOT_FOUND）。
	cosAlertsPlugin = "shengbao-waylink"
)

// ---- 客户端只读方法（挂 *cosClient，同 P1 模式）----

// cosAlertRule 是一条规则命中的报警（R1–R8 字典，severity=error/warn/info）。
type cosAlertRule struct {
	Rule     string `json:"rule"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Summary  string `json:"summary"`
	Count    int    `json:"count"`
	Owner    string `json:"owner"`
	Action   string `json:"action"`
	// Samples 只有非订单级规则（R6/R12/R14/R15）在客户端展示用；订单级规则仍走「看订单」。
	Samples []cosAlertSample `json:"samples"`
}

// cosAlertSample 是 alert.samples 的最小投影（R12 应收 / R14 客户档案 / R15 对账行）。
type cosAlertSample struct {
	ExternalID  string `json:"external_id"`
	ObjectType  string `json:"object_type"`
	Customer    string `json:"customer"`
	Goods       string `json:"goods"`
	Status      string `json:"status"`
	Reason      string `json:"reason"`
	OrderNo     string `json:"order_no"`
	BusinessDay string `json:"business_date"`
}

// cosAlertsResp 是 alerts 端点响应（本分区只用 alerts/counts/generated_at）。
type cosAlertsResp struct {
	Alerts      []cosAlertRule `json:"alerts"`
	Counts      map[string]int `json:"counts"`
	GeneratedAt string         `json:"generated_at"`
}

// cosWfNote 是一条流程通知（一次巡检运行；后端只留有业务进展或失败的）。
// status != "ok" 即失败巡检（L2 排前判据）。
type cosWfNote struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Title      string `json:"title"`
	Summary    string `json:"summary"`
	At         string `json:"at"`
	Status     string `json:"status"`
	Trigger    string `json:"trigger"`
	Created    int    `json:"created"`
	Closed     int    `json:"closed"`
	Superseded int    `json:"superseded"`
	Unchanged  int    `json:"unchanged"`
	Reopened   int    `json:"reopened"`
	Advanced   int    `json:"advanced"`
}

// cosWfLastRun 是最近一次巡检运行记录（last_run；null = 从没巡检过）。
type cosWfLastRun struct {
	ID         string `json:"id"`
	At         string `json:"at"`
	Status     string `json:"status"`
	Trigger    string `json:"trigger"`
	Created    int    `json:"created"`
	Reopened   int    `json:"reopened"`
	Advanced   int    `json:"advanced"`
	Closed     int    `json:"closed"`
	Superseded int    `json:"superseded"`
	Unchanged  int    `json:"unchanged"`
	Error      string `json:"error"`
}

// cosWfOverview 是 workflows 端点响应（本分区只用通知相关的段）。
type cosWfOverview struct {
	Notifications []cosWfNote    `json:"notifications"`
	HiddenNoop    int            `json:"notifications_hidden_noop"`
	HiddenRoutine int            `json:"notifications_hidden_routine"`
	LastRun       *cosWfLastRun  `json:"last_run"`
	Counts        map[string]int `json:"counts"`
	Agent         struct {
		Name      string `json:"name"`
		Status    string `json:"status"`
		LatestRun *struct {
			Status    string `json:"status"`
			CreatedAt string `json:"created_at"`
		} `json:"latest_run"`
	} `json:"agent"`
}

// cosAlertsData 是分区一次拉取的两份数据。
type cosAlertsData struct {
	Alerts *cosAlertsResp
	Wf     *cosWfOverview
}

// cosShengbaoGet 发一个盛包插件 GET，404 翻成「换租户」提示（两端点同口径，
// PROBE 实测 404 body 是 {"code":"PLUGIN_NOT_FOUND"}）。
func (c *cosClient) cosShengbaoGet(path string) ([]byte, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	return c.cosShengbaoGetFor(tenant, path)
}

// cosShengbaoGetFor 按显式租户拉盛包插件 GET（换租户时旧请求不会串到新租户）。
func (c *cosClient) cosShengbaoGetFor(tenant, path string) ([]byte, error) {
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	resp, err := c.do("GET", "/v1/tenants/"+tenant+"/app-plugins/"+cosAlertsPlugin+path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		if resp.StatusCode == 404 {
			return nil, cosErrf(404, "当前租户没有「报警与通知」数据源（盛包插件专属）")
		}
		return nil, cosErrf(resp.StatusCode, "拉取失败（HTTP %d）", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	return b, nil
}

// cosAlerts 拉规则命中报警（控制台同源：?object_type=order）。
func (c *cosClient) cosAlerts() (*cosAlertsResp, error) {
	b, err := c.cosShengbaoGet("/alerts?object_type=order")
	if err != nil {
		return nil, err
	}
	var out cosAlertsResp
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// cosWfOverviewGET 拉流程工作流总览（通知列表在后端已过滤 routine，与 limit 无关，
// PROBE 实测 limit=1 仍回全量通知）。
func (c *cosClient) cosWfOverviewGET() (*cosWfOverview, error) {
	b, err := c.cosShengbaoGet("/workflows?limit=1")
	if err != nil {
		return nil, err
	}
	var out cosWfOverview
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- 分区状态（本文件包级单例，不动 cosPanel 结构体）----

type cosalertsState struct {
	tenant   string // 数据属于哪个租户（换租户/退出后据此重拉）
	loading  bool
	fetching bool // 渲染线程同步置位，防重复起 goroutine
	err      string
	data     *cosAlertsData
	// ownerFilter 按分工筛：只看某个角色的规则卡（空=全部）。创始人 2026-12-28
	// 「运营和其他角色根据自己分工在客户端处理自己的任务」。
	ownerFilter string
	// subview 列表态视图：rules（按规则，默认）| notes（最近通知）。
	subview string
	// openRule 规则详情态（Orca：列表点行 → 同区域详情页，不再列表/详情同屏）。
	// 空 = 列表态；取值=规则号（R1…）。
	openRule string
}

// cosAlertOwnerOrder 分工角色（真值：alerts rules[].owner 实测出现过的值；owner 可能
// 是「仓管/运营履约」共管 → 共管规则在两个角色下都出现）。
var cosAlertOwnerOrder = []string{"运营履约", "仓管", "供应经理", "财务", "数据运维", "运营+司机"}

// cosAlertOwners 一条规则的负责角色（按 / 或 + 拆开去空白；别名归一）。
// 「运营+司机」保留为共管角色；其它组合（如 R15「财务+运营」）拆成各自角色；
// 1129 里的单字「运营」（R14 客户档案）归到现有「运营履约」chip。
func cosAlertOwners(owner string) []string {
	out := make([]string, 0, 4)
	add := func(t string) {
		t = strings.TrimSpace(t)
		if t == "" {
			return
		}
		if t == "运营" {
			t = "运营履约"
		}
		for _, e := range out {
			if e == t {
				return
			}
		}
		out = append(out, t)
	}
	for _, seg := range strings.Split(owner, "/") {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		if seg == "运营+司机" {
			add(seg)
			continue
		}
		for _, part := range strings.Split(seg, "+") {
			add(part)
		}
	}
	return out
}

// cosAlertMatchesOwner 规则是否归该角色（空筛选=全部）。纯函数，测试靶。
func cosAlertMatchesOwner(owner, filter string) bool {
	f := strings.TrimSpace(filter)
	if f == "" {
		return true
	}
	for _, o := range cosAlertOwners(owner) {
		if o == f {
			return true
		}
	}
	return false
}

var cosalertsSt *cosalertsState

func cosalertsGetState() *cosalertsState {
	if cosalertsSt == nil {
		cosalertsSt = &cosalertsState{subview: "rules"}
	}
	if cosalertsSt.subview == "" {
		cosalertsSt.subview = "rules"
	}
	return cosalertsSt
}

// cosAlertsSyncTenant 换租户时清详情/子视图/角色筛选（界面状态不跨租户），
// 数据仍由 cosalertsFetch 按租户重拉。
func cosAlertsSyncTenant(st *cosalertsState, cur string) {
	if st.tenant == cur {
		return
	}
	st.openRule = ""
	st.subview = "rules"
	st.ownerFilter = ""
}

// cosalertsEnsure 进入分区/发现租户变了就拉一次（幂等；拉取中或数据已是本租户的不重拉）。
func (a *App) cosalertsEnsure(s *cosPanel) {
	st := cosalertsGetState()
	cur, _ := s.client.tenantInfo()
	if st.fetching || st.loading {
		return
	}
	if st.data != nil && st.err == "" && st.tenant == cur {
		return
	}
	a.cosalertsFetch(s)
}

// cosalertsFetch 拉两份数据写进单例状态（分区内「刷新」按钮与租户切换重拉共用）。
func (a *App) cosalertsFetch(s *cosPanel) {
	st := cosalertsGetState()
	if st.fetching {
		return
	}
	cur, _ := s.client.tenantInfo()
	// 换租户：旧租户的规则详情/子视图不带到新租户。
	cosAlertsSyncTenant(st, cur)
	// fetching 在渲染线程同步置位（cosalertsContent 渲染中调用本函数），
	// 清除走 cosMutateState（主线程回调），不会重复起 goroutine。
	st.fetching, st.loading, st.err = true, true, ""
	go func() {
		al, err := cosFetchRetry2(func() (*cosAlertsResp, error) { return s.client.cosAlerts() })
		var wf *cosWfOverview
		if err == nil {
			wf, err = cosFetchRetry2(func() (*cosWfOverview, error) { return s.client.cosWfOverviewGET() })
		}
		if err != nil && a.cosAuthGone(s, err) {
			return // 阶段三：401 自愈回登录页
		}
		a.cosMutateState(s, func() {
			st.fetching, st.loading, st.tenant = false, false, cur
			if err != nil {
				st.err, st.data = err.Error(), nil
				return
			}
			st.data, st.err = &cosAlertsData{Alerts: al, Wf: wf}, ""
		})
	}()
}

// ---- 视图（Orca RailPage：通栏列表 + 详情页；标题带/返回由外层统一壳提供）----

// 统一「全部任务」的页签详情注册：按规则页签在详情态由外层画
// 「← 全部任务 + 规则标题 + meta」，列表态仍画「全部任务 + tabs」。
func init() {
	cosIATasksDetailProviders["rules"] = cosAlertsRuleDetailProvider
}

// cosAlertsRuleDetailProvider 「按规则」页签详情态：返回当前打开规则的标题/meta/返回；
// 列表态返回 false。换租户（外层 IA state 已切到新租户）时清详情态，避免带旧租户规则。
func cosAlertsRuleDetailProvider() (cosIATaskDetail, bool) {
	st := cosalertsGetState()
	cur := cosIAGetState().tenant
	if cur != "" && st.tenant != cur {
		st.openRule = ""
		st.subview = "rules"
		st.ownerFilter = ""
		return cosIATaskDetail{}, false
	}
	rule := strings.TrimSpace(st.openRule)
	if rule == "" {
		return cosIATaskDetail{}, false
	}
	title := rule
	meta := ""
	found := false
	if st.data != nil && st.data.Alerts != nil {
		for _, r := range st.data.Alerts.Alerts {
			if strings.TrimSpace(r.Rule) != rule {
				continue
			}
			found = true
			if t := strings.TrimSpace(r.Rule + " " + r.Title); t != "" {
				title = t
			}
			meta = fmt.Sprintf("%d 条命中 · 负责人 %s · 严重度 %s",
				r.Count, orDash(r.Owner), cosAlertsSeverityLabel(r.Severity))
			break
		}
	}
	if !found {
		meta = "当前命中列表中没有这条规则"
	}
	return cosIATaskDetail{title: title, meta: meta, back: func() {
		cosalertsGetState().openRule = ""
	}}, true
}

// cosAlertsSeverityLabel 严重度中文标签（error=错误 / warn=警告 / 其余=提示）。
func cosAlertsSeverityLabel(severity string) string {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "error":
		return "错误"
	case "warn":
		return "警告"
	}
	return "提示"
}

// cosAlertsSeverityTone 严重度语义色（与 cosStatusPill 同口径：错误=红/警告=琥珀/其余=灰）。
func cosAlertsSeverityTone(severity string) string {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "error":
		return "red"
	case "warn":
		return "amber"
	}
	return ""
}

// cosalertsContent 报警通知分区（按规则 / 最近通知）：通栏列表 + 规则详情页。
// 本函数不画 52px 标题带：列表/详情的标题带由「全部任务」外层统一壳按 provider 绘制。
func (a *App) cosalertsContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosalertsGetState()
	cur, _ := s.client.tenantInfo()
	cosAlertsSyncTenant(st, cur)
	// 换租户/退出后不拿旧租户的账当新的看：租户不一致就重拉。
	if !st.fetching && (st.tenant != cur || (st.data == nil && st.err == "")) {
		a.cosalertsFetch(s)
	}
	if st.err != "" {
		ui.Column(c).Children(func() {
			cosErrLine(c, p, st.err)
			// 数据源不可用已被导航裁剪拦截（cos_avail.go）；可用租户的真实错误如实显示。
			ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
				ui.Button(c, "重试").Key(s.key("alerts-retry")).Shrink(0).OnClick(func() { a.cosalertsFetch(s) })
			})
		})
		return
	}
	if st.data == nil {
		cosLoadingLine(c, p)
		return
	}
	al, wf := &cosAlertsResp{}, &cosWfOverview{}
	if st.data.Alerts != nil {
		al = st.data.Alerts
	}
	if st.data.Wf != nil {
		wf = st.data.Wf
	}
	// 规则详情态：替换列表同区域；外层统一壳画「← 全部任务 + 标题 + meta」。
	if rule := strings.TrimSpace(st.openRule); rule != "" {
		ui.Column(c.Key("cos-alerts")).Grow(1).MinHeight(0).FillWidth().Children(func() {
			// 旧「异常」分区直调本函数（无人车导航）没有外层返回带：补一个返回列表入口，
			// 统一壳（section=cosSecBoard）不重复画。
			if s != nil && s.section == cosSecAlerts {
				ui.Row(c).FillWidth().Shrink(0).Padding(10, 24, 0, 24).Children(func() {
					if mgBtn(c.Key(s.key("alerts-detail-back")), p, btnOpt{V: btnGhost, Sm: true, Label: "← 返回规则列表"}).Clicked() {
						st.openRule = ""
					}
				})
			}
			ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Padding(14, 24, 24, 24).Selectable().Children(func() {
					a.cosAlertsRuleDetailPage(c, s, p, al, rule)
				})
			})
		})
		return
	}
	sub := st.subview
	if sub != "notes" {
		sub = "rules"
	}
	nRules, nNotes := len(al.Alerts), len(wf.Notifications)
	ui.Column(c.Key("cos-alerts")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		// 工具栏：左=下划线视图切换（真实计数），右=业务规则入口。
		cosOrcaToolbar(c, p, func() {
			cosOrcaViewTab(c, s, p, "alerts-rules", "按规则 "+itoa(nRules), sub == "rules", func() {
				st.subview = "rules"
			})
			cosOrcaViewTab(c, s, p, "alerts-notes", "最近通知 "+itoa(nNotes), sub == "notes", func() {
				st.subview = "notes"
			})
		}, func() {
			// 业务规则只读清单/详情入口（原生页，写操作仍在旧控制台）。
			rb := ui.ButtonBase(c.Key(s.key("alerts-rules-entry"))).Shrink(0).Radius(999).
				Padding(3.25, 9.75).AlignItems(ui.Center).Label("业务规则")
			rb.Children(func() { ui.Text(c, "业务规则").FontSize(textXs).TextColor(p.Primary) })
			if rb.Clicked() {
				a.cosEnterRules(s, "")
			}
		})
		// 角色分工筛选（仅按规则视图；真实计数来自 al.Alerts）。
		if sub == "rules" {
			ui.Row(c).FillWidth().Shrink(0).Padding(7, 24, 7, 24).Children(func() {
				a.cosAlertsOwnerChips(c, p, al.Alerts)
			})
		}
		// 提示带：统计 / 重算时间 / Agent 状态 / 隐藏例行数 / 最近巡检（全部真值，空则不编）。
		a.cosAlertsNotices(c, p, al, wf, sub == "notes")
		ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
			if sub == "notes" {
				a.cosAlertsNotesList(c, s, p, wf)
				return
			}
			a.cosAlertsRulesList(c, s, p, al)
		})
	})
}

// cosAlertsNotices 提示带：把原页头的统计、generated_at、隐藏例行数、最近巡检
// 全部如实放进 OrcaNotice（不编数、不丢信息）。
func (a *App) cosAlertsNotices(c *ui.Context, p *theme.Palette, al *cosAlertsResp, wf *cosWfOverview, notesView bool) {
	nRules, nNotes := 0, 0
	generatedAt := ""
	if al != nil {
		nRules = len(al.Alerts)
		generatedAt = strings.TrimSpace(al.GeneratedAt)
	}
	if wf != nil {
		nNotes = len(wf.Notifications)
	}
	agent := "巡检状态未知"
	if wf != nil {
		agent = cosalertsAgentLabel(wf)
	}
	line := fmt.Sprintf("报警 %d 类 · 通知 %d 条 · %s", nRules, nNotes, agent)
	if generatedAt != "" {
		line += " · 当前报警重算于 " + cosalertsTime(generatedAt)
	}
	if notesView {
		line += " · 最近通知只列有业务进展或失败"
	}
	cosOrcaNotice(c, p, line)
	if wf == nil {
		return
	}
	if hidden := wf.HiddenNoop + wf.HiddenRoutine; hidden > 0 {
		cosOrcaNotice(c, p, fmt.Sprintf("已隐藏 %d 条例行记录（无变化空跑 %d、例行建单/替代 %d），运行记录仍可审计",
			hidden, wf.HiddenNoop, wf.HiddenRoutine))
	}
	if lr := wf.LastRun; lr != nil {
		cosOrcaNotice(c, p, "最近一次巡检 "+cosalertsTime(lr.At)+"："+cosalertsLastRunLabel(lr))
	}
}

// cosAlertsRulesList 按规则通栏列表（严重度→命中数排序；角色筛选照旧）。
func (a *App) cosAlertsRulesList(c *ui.Context, s *cosPanel, p *theme.Palette, al *cosAlertsResp) {
	if al == nil || len(al.Alerts) == 0 {
		ui.Column(c).Padding(14, 24, 14, 24).Children(func() {
			ui.Text(c, "当前没有规则命中 ✓").FontSize(textBody).TextColor(p.MutedForeground).Wrap()
		})
		return
	}
	st := cosalertsGetState()
	rules := cosalertsSortRules(al.Alerts)
	filtered := make([]cosAlertRule, 0, len(rules))
	for _, r := range rules {
		if cosAlertMatchesOwner(r.Owner, st.ownerFilter) {
			filtered = append(filtered, r)
		}
	}
	if len(filtered) == 0 {
		ui.Column(c).Padding(14, 24, 14, 24).Children(func() {
			ui.Text(c, "该角色当前没有命中的规则 ✓").FontSize(textBody).TextColor(p.MutedForeground).Wrap()
		})
		return
	}
	cosOrcaListHead(c, p, func() {
		ui.Text(c, "规则").Grow(1).MinWidth(0).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
		ui.Text(c, "严重度").Width(52).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
		ui.Text(c, "命中").Width(64).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
		ui.Text(c, "负责人").Width(110).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
		ui.Text(c, "下一步").Width(220).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
	})
	for _, r := range filtered {
		a.cosAlertsRuleRow(c, s, p, r)
	}
}

// cosAlertsRuleRow 一条规则通栏行：规则号+标题、严重度 pill、命中数、负责人、下一步；
// 整行可点进入规则详情页（不在列表同屏展开规则卡）。
func (a *App) cosAlertsRuleRow(c *ui.Context, s *cosPanel, p *theme.Palette, r cosAlertRule) {
	rule := strings.TrimSpace(r.Rule)
	title := strings.TrimSpace(r.Title)
	label := strings.TrimSpace(rule + " " + title)
	if label == "" {
		label = "规则"
	}
	b := cosOrcaRow(c, s.key("alerts-rule-row-"+rule), p, false, label, func() {
		cosalertsGetState().openRule = rule
	})
	b.BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.4)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(6).Children(func() {
				if rule != "" {
					ui.Text(c, rule).FontSize(textXs).FontWeight(600).TextColor(p.Primary).Shrink(0).MaxLines(1)
				}
				ui.Text(c, orDash(title)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
					Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			})
			ui.Row(c).Width(52).AlignItems(ui.Center).Children(func() {
				cosOrcaPill(c, p, cosAlertsSeverityLabel(r.Severity), cosAlertsSeverityTone(r.Severity))
			})
			ui.Text(c, fmt.Sprintf("%d 条", r.Count)).FontSize(textXs).TextColor(p.Foreground).
				Width(64).MaxLines(1)
			ui.Text(c, orDash(r.Owner)).FontSize(textXs).TextColor(p.MutedForeground).
				Width(110).MaxLines(1).Ellipsis("…")
			hint := cosWorkRuleHint(rule)
			if hint == "" {
				hint = "—"
			}
			ui.Text(c, hint).FontSize(textXs).TextColor(p.MutedForeground).
				Width(220).MaxLines(1).Ellipsis("…")
		})
	})
}

// cosAlertsNotesList 最近通知通栏列表（失败在前，其余保持后端顺序：新→旧）。
func (a *App) cosAlertsNotesList(c *ui.Context, s *cosPanel, p *theme.Palette, wf *cosWfOverview) {
	notes := []cosWfNote(nil)
	if wf != nil {
		notes = wf.Notifications
	}
	if len(notes) == 0 {
		ui.Column(c).Padding(14, 24, 14, 24).Children(func() {
			ui.Text(c, "最近没有需要关注的通知 ✓（值班 Agent 只在有业务进展（关单/重开/推进）或失败时通知）").
				FontSize(textBody).TextColor(p.MutedForeground).Wrap()
		})
		return
	}
	cosOrcaListHead(c, p, func() {
		ui.Text(c, "最近通知（只列有业务进展或失败）").Grow(1).MinWidth(0).FontSize(11).
			FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
		ui.Text(c, "状态").Width(56).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
		ui.Text(c, "时间 · 触发").Width(150).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
	})
	for _, n := range cosalertsSortNotes(notes) {
		a.cosAlertsNoteRow(c, s, p, n)
	}
}

// cosAlertsRuleDetailPage 规则详情体：找到当前规则渲染既有完整规则内容（说明折叠、
// SOP 问助手、样例行/复制全部、原有动作）；规则已不在当前命中列表时如实说明。
func (a *App) cosAlertsRuleDetailPage(c *ui.Context, s *cosPanel, p *theme.Palette, al *cosAlertsResp, rule string) {
	if al != nil {
		for _, r := range al.Alerts {
			if strings.TrimSpace(r.Rule) == rule {
				a.cosAlertsRuleCard(c, s, p, r)
				return
			}
		}
	}
	ui.Text(c, "当前命中列表中没有规则 "+rule+"（可能已刷新或已恢复）").
		FontSize(textBody).TextColor(p.MutedForeground).Wrap()
}

// cosAlertsNoteRow 一条通知通栏行（非圆角卡）：标题、失败/成功 pill、摘要（超 60 字可展开）、
// 时间与触发来源，全部用真实通知字段。
func (a *App) cosAlertsNoteRow(c *ui.Context, s *cosPanel, p *theme.Palette, n cosWfNote) {
	failed := n.Status != "ok"
	ui.Column(c.Key("alerts-note-"+n.ID)).FillWidth().Shrink(0).Padding(8, 24).
		BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.4)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, orDash(n.Title)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
					MaxLines(1).Ellipsis("…")
				if sum := strings.TrimSpace(n.Summary); sum != "" {
					key := "alert-note-full-" + n.ID
					full := cosapprUI().expanded[key]
					if full {
						ui.Text(c, sum).FontSize(textXs).TextColor(p.MutedForeground).
							Margin(3, 0, 0, 0).Wrap()
					} else {
						ui.Text(c, sum).FontSize(textXs).TextColor(p.MutedForeground).
							Margin(3, 0, 0, 0).MaxLines(2).Wrap()
					}
					if len([]rune(sum)) > 60 {
						lbl := map[bool]string{true: "收起", false: "展开"}[full]
						if mgBtn(c.Key(s.key(key)), p, btnOpt{V: btnGhost, Sm: true, Label: lbl}).Clicked() {
							ast := cosapprUI()
							if ast.expanded[key] {
								delete(ast.expanded, key)
							} else {
								ast.expanded[key] = true
							}
						}
					}
				}
			})
			ui.Row(c).Width(56).AlignItems(ui.Start).Children(func() {
				if failed {
					cosOrcaPill(c, p, "失败", "red")
				} else {
					cosOrcaPill(c, p, "成功", "green")
				}
			})
			ui.Text(c, cosalertsTime(n.At)+" · "+orDash(n.Trigger)).FontSize(textXs).
				TextColor(p.MutedForeground).Width(150).MaxLines(2).Wrap()
		})
	})
}

// cosAlertsOwnerChips 按分工筛 chips：全部 + 各角色（计数=该角色负责的规则数）。
func (a *App) cosAlertsOwnerChips(c *ui.Context, p *theme.Palette, rules []cosAlertRule) {
	st := cosalertsGetState()
	counts := map[string]int{"": len(rules)}
	for _, r := range rules {
		for _, o := range cosAlertOwners(r.Owner) {
			counts[o]++
		}
	}
	opts := []string{""}
	for _, o := range cosAlertOwnerOrder {
		if counts[o] > 0 {
			opts = append(opts, o)
		}
	}
	row := ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Margin(2, 0, 6, 0)
	row.Children(func() {
		for _, o := range opts {
			o := o
			label := "全部 " + itoa(counts[""])
			if o != "" {
				label = o + " " + itoa(counts[o])
			}
			b := ui.ButtonBase(c.Key("alerts-owner-"+o)).Shrink(0).Radius(999).
				Padding(3.25, 9.75).AlignItems(ui.Center).Label(label)
			active := st.ownerFilter == o
			switch {
			case active:
				b.Background(p.Primary.Alpha(0.12))
			case b.Hovered():
				b.Background(p.Muted.Alpha(0.6))
			}
			b.Children(func() {
				ink := p.MutedForeground
				if active {
					ink = p.Primary
				}
				ui.Text(c, label).FontSize(textXs).TextColor(ink).MaxLines(1)
			})
			if b.Clicked() && st.ownerFilter != o {
				st.ownerFilter = o
			}
		}
	})
}

// cosRuleHasOrderRows 规则命中是否能落到「看订单」下钻（按 order-progress 的 rule_hits）。
// R6（同步健康）/ R12（应收）/ R13（售后）/ R14（客户档案）/ R15（对账行）不是订单级命中，
// 不看订单，改展示 samples 只读样例（不硬塞 0 行空表）。
func cosRuleHasOrderRows(rule string) bool {
	switch strings.TrimSpace(rule) {
	case "R1", "R2", "R3", "R4", "R5", "R7", "R8", "R9", "R10", "R11":
		return true
	}
	return false
}

// cosAlertSampleLine 把一条 sample 拼成一行可读摘要（不硬截断：完整文本进默认收起
// 的详情/「复制全部」/交看板，视觉截断由渲染侧 MaxLines+Ellipsis 负责——2026-12-29
// 截图反馈：120 字硬截断丢信息）。
func cosAlertSampleLine(sp cosAlertSample) string {
	parts := make([]string, 0, 5)
	for _, v := range []string{sp.ExternalID, sp.Customer, sp.Goods, sp.Status, sp.Reason} {
		if s := strings.TrimSpace(v); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " · ")
}

func (a *App) cosAlertsRuleCard(c *ui.Context, s *cosPanel, p *theme.Palette, r cosAlertRule) {
	// 规则详情体（不再套圆角卡；外层详情页统一 padding/滚动/标题带）。
	// 严重度语义色徽标（词汇表：error=红 / warn=琥珀 / 其余灰）。
	label := cosAlertsSeverityLabel(r.Severity)
	card := ui.Column(c.Key("alerts-rule-" + r.Rule)).FillWidth()
	card.Children(func() {
		// 行1：规则号+标题一行（粗体）+ 严重度徽标。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, r.Rule+" "+r.Title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			cosOrcaPill(c, p, label, cosAlertsSeverityTone(r.Severity))
		})
		// 行2：计数 + 责任人（小字）。
		ui.Text(c, fmt.Sprintf("%d 条命中 · 负责人 %s", r.Count, orDash(r.Owner))).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
		// 行3：下一步短动作（谁做什么）放首屏；完整规则说明默认收起——用户反馈
		// 「整体问题解释一堆文字，关键参数和怎么处理下步没有」，别再铺摘要长句。
		if hint := cosWorkRuleHint(r.Rule); hint != "" {
			ui.Text(c, "下一步："+hint).FontSize(textXs).TextColor(p.Foreground).Margin(4, 0, 0, 0).Wrap()
		}
		if sum := strings.TrimSpace(r.Summary); sum != "" {
			cosOMFold(c, p, "alert-rule-"+r.Rule, "查看规则说明", "收起规则说明", sum)
		}
		// Alma Skill（SOP 可见化）：规则对应的驻场 SOP，可一键按 SOP 问 COS 助手。
		if sk, ok := cosAlmaSkillForRule(r.Rule); ok {
			ui.Row(c).FillWidth().Margin(3, 0, 0, 0).AlignItems(ui.Center).Gap(4).Children(func() {
				ui.Icon(c, cosIDigest).Size(11, 11).Shrink(0).TextColor(p.MutedForeground)
				ui.Text(c, "小诺 Skill · "+sk.Name+"（"+sk.ID+"）").FontSize(textXs).TextColor(p.MutedForeground).
					Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				sb := ui.ButtonBase(c.Key(s.key("alerts-skill-" + r.Rule))).Shrink(0).Label("按 SOP 问助手")
				sb.Children(func() { ui.Text(c, "按 SOP 问助手").FontSize(textXs).TextColor(p.Primary) })
				if sb.Clicked() {
					a.cosAskOpenFor(s, cosSecAlerts, "请按小诺 skill "+sk.ID+"（"+sk.Name+"）诊断 "+r.Rule+" "+r.Title+
						"（命中 "+itoa(r.Count)+" 条，负责人 "+orDash(r.Owner)+"）：只给 3 条最该先做的动作与负责人，不要执行任何写操作。")
				}
			})
		}
		// 非订单级规则（R6/R12/R14/R15）：只读样例行（默认 4 条单行截断、可选中）；
		// 「查看全部（共 N 条）」展开完整文本；「复制全部」把全部样例行写剪贴板。
		if !cosRuleHasOrderRows(r.Rule) {
			samples := r.Samples
			if len(samples) > 0 {
				key := "alert-samples-full-" + r.Rule
				open := cosapprUI().expanded[key]
				show := samples
				if !open && len(show) > 4 {
					show = show[:4]
				}
				for _, sp := range show {
					if line := cosAlertSampleLine(sp); line != "" {
						txt := ui.Text(c, "· "+line).FontSize(textXs).TextColor(p.MutedForeground).
							Margin(2, 0, 0, 0).Selectable()
						if open {
							txt.Wrap()
						} else {
							txt.MaxLines(1).Ellipsis("…")
						}
					}
				}
				ui.Row(c).FillWidth().Shrink(0).Gap(6).Children(func() {
					if len(samples) > 4 {
						lbl := fmt.Sprintf("查看全部（共 %d 条）", len(samples))
						if open {
							lbl = "收起样例"
						}
						tb := ui.ButtonBase(c.Key(s.key(key))).Shrink(0).Label(lbl)
						tb.Children(func() { ui.Text(c, lbl).FontSize(textXs).TextColor(p.MutedForeground) })
						if tb.Clicked() {
							ast := cosapprUI()
							if ast.expanded[key] {
								delete(ast.expanded, key)
							} else {
								ast.expanded[key] = true
							}
						}
					}
					cb := ui.ButtonBase(c.Key(s.key("alerts-samples-copy-" + r.Rule))).Shrink(0).Label("复制全部")
					cb.Children(func() { ui.Text(c, "复制全部").FontSize(textXs).TextColor(p.Primary) })
					if cb.Clicked() {
						var lines []string
						for _, sp := range samples {
							if line := cosAlertSampleLine(sp); line != "" {
								lines = append(lines, line)
							}
						}
						c.WriteClipboard(strings.Join(lines, "\n"))
						s.note = "已复制 " + itoa(len(lines)) + " 条样例行"
					}
				})
			}
		}
		// 行4：右下小钮（常显）：看订单 ▾（命中该规则的订单下钻，前端筛）+ 建议调整
		// （规则提案，走既有审批线）+ 去处理（R4/R5 跳订单）。
		ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Justify(ui.End).Children(func() {
			a.cosAlertMentionBtn(c, s, p, r)
			if cosRuleHasOrderRows(r.Rule) {
				a.cosRuleOrdersBtn(c, s, p, r.Rule)
			}
			// 交看板：把这条规则命中交给 Alma 看板让 Agent 长期跟踪（只建待办卡，不自动跑、不写库）。
			tb := ui.ButtonBase(c.Key(s.key("alerts-board-" + r.Rule))).Shrink(0).Label("交看板")
			tb.Children(func() { ui.Text(c, "交看板").FontSize(textXs).TextColor(p.Primary) })
			if tb.Clicked() {
				detail := fmt.Sprintf("规则 %s %s · 命中 %d 条 · 负责人 %s\n%s", r.Rule, r.Title, r.Count, orDash(r.Owner), r.Summary)
				n := 0
				for _, sp := range r.Samples {
					line := cosAlertSampleLine(sp)
					if line == "" {
						continue
					}
					detail += "\n· " + line
					n++
					if n >= 3 {
						break
					}
				}
				a.cosSendToBoard(s, "跟进 "+r.Rule+" "+r.Title, detail, "alma://cos/alerts")
			}
			// 规则详情：原生规则页展开该条（写操作/完整管理仍可从规则页深链旧控制台）。
			rd := ui.ButtonBase(c.Key(s.key("alerts-rule-detail-" + r.Rule))).Shrink(0).Label("规则详情")
			rd.Children(func() { ui.Text(c, "规则详情").FontSize(textXs).TextColor(p.MutedForeground) })
			if rd.Clicked() {
				a.cosEnterRules(s, r.Rule)
			}
			a.cosSuggestBtn(c, s, p, "alert-"+r.Rule, r.Rule, r.Rule+" "+r.Title)
			if jump := cosAskRuleJump(r.Rule); jump != "" {
				jb := ui.ButtonBase(c.Key(s.key("alerts-jump-" + r.Rule))).Shrink(0).Label("去处理")
				jb.Children(func() {
					ui.Text(c, "去处理").FontSize(textXs).TextColor(p.Primary)
				})
				if jb.Clicked() {
					if jump == cosSecBoard {
						a.cosboardOpenRule(s, r.Rule)
					} else {
						a.cosEnterSection(s, jump)
					}
				}
			}
		})
		// 建议调整小表单（open 才画）：① 为什么 ② 改成什么 → 提交建议。
		a.cosSuggestForm(c, s, p, "alert-"+r.Rule, r.Rule)
		// 一键催办（open 才画）：@负责人 → 发 #订单·履约。
		a.cosAlertMentionPanel(c, s, p, r)
	})
	// 「看订单 ▾」展开区（open 才画）：命中该规则的订单（前端按 rule_hits 筛）+ 单笔生命周期。
	a.cosRuleOrdersSection(c, s, p, r.Rule)
}

// ---- 纯函数（可测）----

// cosalertsSortRules 按 severity（error→warn→info）排序，同级按命中条数降序；
// 稳定排序，未知 severity 排最后。
func cosalertsSortRules(in []cosAlertRule) []cosAlertRule {
	rank := func(s string) int {
		switch s {
		case "error":
			return 0
		case "warn":
			return 1
		case "info":
			return 2
		default:
			return 3
		}
	}
	out := append([]cosAlertRule(nil), in...)
	sort.SliceStable(out, func(i, j int) bool {
		if rank(out[i].Severity) != rank(out[j].Severity) {
			return rank(out[i].Severity) < rank(out[j].Severity)
		}
		return out[i].Count > out[j].Count
	})
	return out
}

// cosalertsSortNotes 失败通知（status != "ok"）排前，其余保持后端顺序（新→旧）。
func cosalertsSortNotes(in []cosWfNote) []cosWfNote {
	fail := func(n cosWfNote) int {
		if n.Status != "ok" {
			return 0
		}
		return 1
	}
	out := append([]cosWfNote(nil), in...)
	sort.SliceStable(out, func(i, j int) bool { return fail(out[i]) < fail(out[j]) })
	return out
}

// cosalertsTime RFC3339 UTC → 本地「月-日 时:分」；解不出就原样返回（不编时间）。
func cosalertsTime(iso string) string {
	t, err := time.Parse(time.RFC3339, iso)
	if err != nil {
		return iso
	}
	return t.Local().Format("01-02 15:04")
}

// cosalertsAgentLabel 顶行里的巡检 Agent 状态一句话。
func cosalertsAgentLabel(wf *cosWfOverview) string {
	lr := wf.Agent.LatestRun
	if lr == nil {
		return "巡检 Agent 未运行"
	}
	state := "巡检成功"
	if lr.Status != "ok" {
		state = "巡检失败"
	}
	return state + " · " + cosalertsTime(lr.CreatedAt)
}

// cosalertsLastRunLabel 最近一次巡检的一句话（成功给进展计数，失败给错误）。
func cosalertsLastRunLabel(lr *cosWfLastRun) string {
	if lr.Status != "ok" {
		return "失败 · " + orDash(lr.Error)
	}
	return fmt.Sprintf("完成 · 新建 %d、替代 %d、关单 %d、重开 %d、推进 %d、未变 %d（例行记录，不通知）",
		lr.Created, lr.Superseded, lr.Closed, lr.Reopened, lr.Advanced, lr.Unchanged)
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

// ---- 异常卡「一键催办」（创始人 2026-12-28：客户端方便运营一键操作 ①）----
//
// 抽到该规则卡上一个「一键催办」→ 草稿（@负责人 + 规则 + 命中数）→ 确认发送 →
// POST /slack/channels/orders/messages（#订单·履约；与看板 @催办同一接口，人点才发）。

// cosAlertMentionRole 规则 owner 文字 → 频道 @ 的账号显示名（成员目录实测：
// 盛包运营履约 / 盛包仓管 / 盛包供应经理 / 盛包财务 / 盛包数据运维；运营+司机 → 盛包运营履约）。
func cosAlertMentionRole(owner string) []string {
	m := map[string]string{
		"运营履约": "盛包运营履约", "仓管": "盛包仓管", "供应经理": "盛包供应经理",
		"财务": "盛包财务", "财务经理": "盛包财务", "数据运维": "盛包数据运维",
		"运营": "盛包运营履约", "运营经理": "盛包运营履约", "运营+司机": "盛包运营履约",
	}
	var out []string
	seen := map[string]bool{}
	for _, p := range strings.FieldsFunc(owner, func(r rune) bool { return r == '/' || r == '+' }) {
		if a := m[strings.TrimSpace(p)]; a != "" && !seen[a] {
			seen[a] = true
			out = append(out, a)
		}
	}
	return out
}

// cosAlertMentionBaseName 去掉显示名末尾的括号后缀（如「盛包运营履约（测试）」→
// 「盛包运营履约」）。只用于识别当前账号是不是规则负责人，不改写频道要 @ 的账号名。
func cosAlertMentionBaseName(name string) string {
	s := strings.TrimSpace(name)
	for {
		cut := false
		for _, pair := range [][2]string{{"（", "）"}, {"(", ")"}} {
			if !strings.HasSuffix(s, pair[1]) {
				continue
			}
			if i := strings.LastIndex(s, pair[0]); i > 0 {
				s = strings.TrimSpace(s[:i])
				cut = true
				break
			}
		}
		if !cut {
			return s
		}
	}
}

// cosAlertMentionTargets 规则负责人 → 实际要 @ 的账号显示名，去掉当前登录账号自己。
// 例：R10 负责人「运营履约」，运营履约账号自己看时返回空（不催办自己）；
// R9 负责人「仓管/运营履约」→ 运营履约账号只 @ 盛包仓管。
func cosAlertMentionTargets(owner, selfName string) []string {
	self := strings.TrimSpace(selfName)
	base := cosAlertMentionBaseName(self)
	var out []string
	for _, t := range cosAlertMentionRole(owner) {
		if self != "" && (t == self || t == base) {
			continue
		}
		out = append(out, t)
	}
	return out
}

// cosAlertMentionSelfName 当前登录账号的显示名：优先 /auth/me 的 display_name；
// 缺了则从成员缓存按 userID / email 找。
func cosAlertMentionSelfName(s *cosPanel) string {
	if s == nil || s.client == nil {
		return ""
	}
	if n := strings.TrimSpace(s.client.userName); n != "" {
		return n
	}
	if it, ok := cosMemberCache.items[strings.TrimSpace(s.client.userID)]; ok {
		if n := strings.TrimSpace(it.DisplayName); n != "" {
			return n
		}
	}
	email := strings.ToLower(strings.TrimSpace(s.client.email))
	if email != "" {
		for _, it := range cosMemberCache.items {
			if strings.ToLower(strings.TrimSpace(it.Email)) == email {
				if n := strings.TrimSpace(it.DisplayName); n != "" {
					return n
				}
			}
		}
	}
	return ""
}

func cosAlertMentionDraftFromTargets(r cosAlertRule, targets []string) string {
	at := make([]string, 0, len(targets))
	for _, t := range targets {
		at = append(at, "@"+t)
	}
	prefix := strings.Join(at, " ")
	if prefix != "" {
		prefix += " "
	}
	return prefix + "请跟进：" + r.Rule + " " + r.Title + " · 命中 " + itoa(r.Count) + " 条（负责人 " + orDash(r.Owner) + "）—— 承诺 OS 异常"
}

// cosAlertMentionDraft 一键催办草稿（纯函数，测试靶；不传当前账号时保留全部负责人）。
func cosAlertMentionDraft(r cosAlertRule) string {
	return cosAlertMentionDraftFromTargets(r, cosAlertMentionRole(r.Owner))
}

// cosAlertMentionDraftFor 当前账号的催办草稿：只 @ 别人，绝不 @ 自己。
func cosAlertMentionDraftFor(r cosAlertRule, selfName string) string {
	return cosAlertMentionDraftFromTargets(r, cosAlertMentionTargets(r.Owner, selfName))
}

type cosAlertMention struct {
	open    bool
	inited  bool
	text    string
	busy    bool
	err     string
	userKey string // 草稿归属账号（换账号/退出重登后不复用上一个人的草稿）
}

var cosAlertMentionSt = map[string]*cosAlertMention{}

func cosAlertMentionOf(rule string) *cosAlertMention {
	m := cosAlertMentionSt[rule]
	if m == nil {
		m = &cosAlertMention{}
		cosAlertMentionSt[rule] = m
	}
	return m
}

func (a *App) cosAlertMentionBtn(c *ui.Context, s *cosPanel, p *theme.Palette, r cosAlertRule) {
	if s.client == nil || !s.client.cosCanOperate() {
		return
	}
	self := cosAlertMentionSelfName(s)
	if len(cosAlertMentionTargets(r.Owner, self)) == 0 {
		// 规则负责人只有当前账号自己：催办自己没有意义，直接去处理。
		ui.Text(c, "由你负责").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		return
	}
	m := cosAlertMentionOf(r.Rule)
	uk := strings.TrimSpace(s.client.userID)
	if uk == "" {
		uk = strings.TrimSpace(s.client.email)
	}
	if m.userKey != uk {
		m.open, m.inited, m.text, m.err, m.userKey = false, false, "", "", uk
	}
	lbl := "一键催办"
	if m.open {
		lbl = "收起催办"
	}
	b := ui.ButtonBase(c.Key(s.key("alerts-mention-" + r.Rule))).Shrink(0).Label(lbl)
	b.Children(func() { ui.Text(c, lbl).FontSize(textXs).TextColor(p.Primary) })
	if b.Clicked() {
		m.open = !m.open
		m.err = ""
		if m.open && !m.inited {
			m.text, m.inited = cosAlertMentionDraftFor(r, self), true
		}
	}
}

func (a *App) cosAlertMentionPanel(c *ui.Context, s *cosPanel, p *theme.Palette, r cosAlertRule) {
	m := cosAlertMentionOf(r.Rule)
	if !m.open || len(cosAlertMentionTargets(r.Owner, cosAlertMentionSelfName(s))) == 0 {
		return
	}
	ui.Column(c).FillWidth().Margin(4, 0, 0, 0).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.TextInput(c.Key(s.key("alerts-mention-text-"+r.Rule)), &m.text).Grow(1).MinWidth(0).
				Placeholder("要发到 #订单·履约 的催办消息")
			if m.busy {
				ui.Text(c, "发送中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			} else {
				gb := ui.PrimaryButton(c, "确认发送").Key(s.key("alerts-mention-send-" + r.Rule))
				gb.Shrink(0)
				if gb.Clicked() {
					text := strings.TrimSpace(m.text)
					if text == "" {
						m.err = "消息不能为空"
					} else {
						m.busy, m.err = true, ""
						client := s.client
						go func() {
							err := client.cosBoardPostMessage("orders", text)
							a.cosMutateState(s, func() {
								m.busy = false
								if err != nil {
									m.err = err.Error()
									return
								}
								m.open, m.inited, m.text = false, false, ""
								s.note = "已发到 #订单·履约（" + r.Rule + " 一键催办）"
							})
						}()
					}
				}
			}
			cb := ui.ButtonBase(c.Key(s.key("alerts-mention-cancel-" + r.Rule))).Shrink(0).Label("取消")
			cb.Children(func() { ui.Text(c, "取消").FontSize(textXs).TextColor(p.MutedForeground) })
			if cb.Clicked() {
				m.open = false
			}
		})
		ui.Text(c, "发到 #订单·履约 · 只 @ 其他负责人 · 发布人=你（人点才发）").FontSize(textXs).
			TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1)
		if m.err != "" {
			ui.Text(c, m.err).FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
		}
	})
}
