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
		cosalertsSt = &cosalertsState{}
	}
	return cosalertsSt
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

// ---- 视图 ----

// cosalertsContent 报警通知分区：当前报警卡 + 流程通知卡（失败在前）。
func (a *App) cosalertsContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosalertsGetState()
	cur, _ := s.client.tenantInfo()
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
	al, wf := st.data.Alerts, st.data.Wf
	ui.Column(c.Key("cos-alerts")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		// 分区头：统计 + 刷新
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, fmt.Sprintf("报警 %d 类 · 通知 %d 条 · %s",
				len(al.Alerts), len(wf.Notifications), cosalertsAgentLabel(wf))).
				FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
			// 业务规则只读清单/详情入口（原生页，写操作仍在旧控制台）。
			rb := ui.ButtonBase(c.Key(s.key("alerts-rules-entry"))).Shrink(0).Radius(999).
				Padding(3.25, 9.75).AlignItems(ui.Center).Label("业务规则")
			rb.Children(func() { ui.Text(c, "业务规则").FontSize(textXs).TextColor(p.Primary) })
			if rb.Clicked() {
				a.cosEnterRules(s, "")
			}
			// 「问 Agent」头部按钮已删（单 X）：入口唯一=底部常驻对话框；逐卡有「问助手」。
		})
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			// 结构对齐 KPI 形态（右缘贴边根治）：Padding(12) 包裹+侧距归零。
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				// 按分工筛（角色 chips）：各角色只看自己负责的规则卡。
				a.cosAlertsOwnerChips(c, p, al.Alerts)
				// 当前报警（error 在前）；头部带重算时间（generated_at，空则不编）
				alHead := "当前报警"
				if ts := strings.TrimSpace(al.GeneratedAt); ts != "" {
					alHead += " · 重算于 " + cosalertsTime(ts)
				}
				a.cosAlertsSectionHead(c, p, alHead, len(al.Alerts))
				if len(al.Alerts) == 0 {
					ui.Text(c, "当前没有规则命中 ✓").FontSize(textBody).TextColor(p.MutedForeground).
						Margin(0, 0, 10, 0)
				}
				shown := 0
				for _, r := range cosalertsSortRules(al.Alerts) {
					if !cosAlertMatchesOwner(r.Owner, cosalertsGetState().ownerFilter) {
						continue
					}
					shown++
					a.cosAlertsRuleCard(c, s, p, r)
				}
				if shown == 0 {
					ui.Text(c, "该角色当前没有命中的规则 ✓").FontSize(textBody).
						TextColor(p.MutedForeground).Margin(0, 0, 10, 0)
				}
				// 最近通知（失败在前，其余保持后端顺序：新→旧）
				a.cosAlertsSectionHead(c, p, "最近通知（只列有业务进展或失败）", len(wf.Notifications))
				if hidden := wf.HiddenNoop + wf.HiddenRoutine; hidden > 0 {
					ui.Text(c, fmt.Sprintf("已隐藏 %d 条例行记录（无变化空跑 %d、例行建单/替代 %d），运行记录仍可审计",
						hidden, wf.HiddenNoop, wf.HiddenRoutine)).
						FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 6, 0).Wrap()
				}
				if lr := wf.LastRun; lr != nil {
					ui.Text(c, "最近一次巡检 "+cosalertsTime(lr.At)+"："+cosalertsLastRunLabel(lr)).
						FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 6, 0).Wrap()
				}
				if len(wf.Notifications) == 0 {
					ui.Text(c, "最近没有需要关注的通知 ✓（值班 Agent 只在有业务进展（关单/重开/推进）或失败时通知）").
						FontSize(textBody).TextColor(p.MutedForeground).Margin(0, 0, 10, 0).Wrap()
				}
				for _, n := range cosalertsSortNotes(wf.Notifications) {
					a.cosAlertsNoteCard(c, s, p, n)
				}
			})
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

func (a *App) cosAlertsSectionHead(c *ui.Context, p *theme.Palette, label string, n int) {
	// 分组头压成 11px 小字+计数（P0-4 Linear 分组标题）；卡内列已 Padding(12)。
	ui.Text(c, fmt.Sprintf("%s · %d", label, n)).FontSize(textXs).TextColor(p.MutedForeground).
		Margin(8, 0, 4, 0)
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
	// 严重度语义色徽标（词汇表：error=红 / warn=琥珀 / 其余灰）——共用状态徽标组件。
	label := "提示"
	switch r.Severity {
	case "error":
		label = "错误"
	case "warn":
		label = "警告"
	}
	card := ui.Column(c.Key("alerts-rule-"+r.Rule)).FillWidth().Padding(10).Margin(0, 0, 8, 0).
		Radius(radiusSm).Border(1, p.Border)
	card.Children(func() {
		// 行1：规则号+标题一行（粗体）+ 严重度徽标。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, r.Rule+" "+r.Title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			cosStatusPill(c, p, label)
		})
		// 行2：计数 + 责任人（小字）。
		ui.Text(c, fmt.Sprintf("%d 条命中 · 负责人 %s", r.Count, orDash(r.Owner))).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
		// 行3：摘要（默认 2 行折叠，展开就地）。
		if sum := strings.TrimSpace(r.Summary); sum != "" {
			key := "alert-rule-full-" + r.Rule
			full := cosapprUI().expanded[key]
			if full {
				ui.Text(c, sum).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
			} else {
				ui.Text(c, sum).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).MaxLines(2).Wrap()
			}
			if len([]rune(sum)) > 60 { // 长才需要展开钮（短没有意义）
				tb := ui.ButtonBase(c.Key(s.key(key))).Shrink(0).Margin(2, 0, 0, 0)
				tb.Children(func() {
					ui.Text(c, map[bool]string{true: "收起", false: "展开"}[full]).
						FontSize(textXs).TextColor(p.MutedForeground)
				})
				if tb.Clicked() {
					ast := cosapprUI()
					if ast.expanded[key] {
						delete(ast.expanded, key)
					} else {
						ast.expanded[key] = true
					}
				}
			}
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

func (a *App) cosAlertsNoteCard(c *ui.Context, s *cosPanel, p *theme.Palette, n cosWfNote) {
	failed := n.Status != "ok"
	ui.Column(c.Key("alerts-note-"+n.ID)).FillWidth().Padding(10).Margin(0, 0, 8, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, orDash(n.Title)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if failed {
				cosStatusPill(c, p, "失败")
			} else {
				cosStatusPill(c, p, "成功")
			}
		})
		if sum := strings.TrimSpace(n.Summary); sum != "" {
			key := "alert-note-full-" + n.ID
			full := cosapprUI().expanded[key]
			if full {
				ui.Text(c, sum).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
			} else {
				ui.Text(c, sum).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).MaxLines(2).Wrap()
			}
			if len([]rune(sum)) > 60 {
				tb := ui.ButtonBase(c.Key(s.key(key))).Shrink(0).Margin(2, 0, 0, 0)
				tb.Children(func() {
					ui.Text(c, map[bool]string{true: "收起", false: "展开"}[full]).
						FontSize(textXs).TextColor(p.MutedForeground)
				})
				if tb.Clicked() {
					ast := cosapprUI()
					if ast.expanded[key] {
						delete(ast.expanded, key)
					} else {
						ast.expanded[key] = true
					}
				}
			}
		}
		ui.Text(c, cosalertsTime(n.At)+" · "+orDash(n.Trigger)).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
	})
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
