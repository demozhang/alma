package app

// COS 后台低频轮询（切片 2'5，2026-12-28）：COS 主界面首次出现后，每 5 分钟
// 低频拉一轮当前租户的关键数据（只拉 审批+收件箱——角标与 L2 口径的同源数据），
// 更新左窄导航角标，并对「新增待批」做 L2 门控。
//
// 口径与真值（钉死）：
//   - 起点/间隔：cosMainSt 首次创建（cosMainEnsure，cos_page.go）时 sync.Once 起
//     一条 goroutine；启动延迟 cosPollStartDelay 避开首屏，之后每 cosPollInterval
//     一轮；随 App 进程结束（无停机钩子，如实注明）。
//   - 跳过：未登录/无租户当轮不拉（无租户不拉）；COS 从未出现（cosMainSt==nil）
//     不启动。Alma 主窗没有可靠的窗口最小化/隐藏信号（mygo 只有应用级
//     mygo.Application.IsActive，而「用户不在看 COS」恰是 L2 要通知的场景），
//     所以不做窗口可见性判定——方案与理由随回报说明。
//   - 只读：仅 GET /v1/tenants/{t}/approvals?status=pending 与 /inbox?limit=50
//     （现有数据层方法 cosClient.pending/inbox），零新写操作。
//   - 角标：与手动刷新走同一状态字段（s.approvals / s.inbox → cosNavRail 读），
//     不搞两套计数；口径钉死见 cosNavRail 注释（审批=待批数、待办=L2 处置数、
//     报警=失败巡检数；其余分区无角标）。
//   - L2 门控：以上一轮成功轮询的待批 id 集合为基线；首轮只建基线不通知
//     （避免启动即轰炸）；之后出现基线里没有的新 id 才 macOS 本地通知，无新增
//     静默（L0 不通知不弹窗）。通知机制：osascript display notification——
//     Alma 仓内无现成系统通知件（读码核实：唯一 osascript 先例是 app_icon_sync
//     改图标），沿用 commitment-os runtime 巡检 notify_macos 的同款路数
//     （本机已验证可用），方案已在回报说明。
//   - 失败：轮询拉取失败当轮静默跳过（不打扰；手动刷新的错误路径照常如实显示）。

import (
	"fmt"
	"time"
)

const (
	cosPollInterval   = 5 * time.Minute  // 低频轮询间隔（派单口径：5 分钟）
	cosPollStartDelay = 30 * time.Second // 启动延迟：首屏/会话复核稳下来再进节奏
)

var cosPollStarted bool // sync.Once 语义（cosMainEnsure 主线程路径调用）

// cosPollBaseline 上一轮成功轮询的待批 id 集合；nil=还没建过基线（首轮不通知）。
// cosPollBaselineTenant 基线属于哪个租户：换租户必须重置，否则拿旧租户 id 比新租户。
var (
	cosPollBaseline       []string
	cosPollBaselineTenant string
	// 报警升级基线：上一轮 error 级规则 id（新 error 规则出现才 L2 提醒；首轮只建基线）。
	cosPollAlertBaseline       []string
	cosPollAlertBaselineTenant string
)

// cosPollApplyAllowed 租户守卫（2026-12-28 事故：切到「无人车运营」后工作台仍显示盛包清理审批）：
// 轮询结果只在「当前租户仍等于发起轮询时的租户」时写回；切走/切租户后旧结果丢弃。
func cosPollApplyAllowed(current, want string) bool {
	return want != "" && current == want
}

// cosPollSkip 本轮是否跳过（纯函数，测试靶）：平台控制台模式不启动租户业务轮询
// （创始人 2026-12-29 方案 B）；未登录/无租户照旧不拉。
func cosPollSkip(s *cosPanel) bool {
	if s == nil || s.client == nil {
		return true
	}
	if cosConsoleMode(s) {
		return true
	}
	id, _ := s.client.tenantInfo()
	return id == "" || !s.authed
}

// cosPollStart COS 主界面首次出现后启动低频轮询（幂等）。
func (a *App) cosPollStart(s *cosPanel) {
	if cosPollStarted {
		return
	}
	cosPollStarted = true
	go func() {
		time.Sleep(cosPollStartDelay)
		for {
			a.cosPollTick(s)
			time.Sleep(cosPollInterval)
		}
	}()
	// 无人车低电量/任务延误报警：60s 一轮（比审批/待办 5 分钟更及时；
	// 非无人车租户当轮直接跳过，不产生请求/不打扰；控制台模式同轮跳过）。
	go func() {
		time.Sleep(12 * time.Second)
		for {
			if s != nil && !cosConsoleMode(s) {
				a.cosPollOpsAlerts(s)
			}
			time.Sleep(60 * time.Second)
		}
	}()
}

// cosPollTick 一轮低频拉取：角标数据 + L2 基线对比。未登录/无租户/控制台模式当轮不拉。
func (a *App) cosPollTick(s *cosPanel) {
	if cosPollSkip(s) {
		return
	}
	id, _ := s.client.tenantInfo()
	list, err := s.client.pending()
	if err != nil {
		a.cosAuthGone(s, err) // 阶段三：会话过期自愈（其余错误静默跳过，不打扰）
		return
	}
	in, _ := s.client.inbox() // 待办计数尽力而为：失败只是待办角标不动，不拖累审批侧
	// 提及我也拉（未读角标保鲜，5 分钟一轮）：失败静默（角标不动）；已读只
	// 发生在用户查看/操作某条时（cosMentionLocalRead），轮询不碰已读。
	m, mErr := s.client.mentions(100)
	a.cosMutateState(s, func() {
		if cur, _ := s.client.tenantInfo(); !cosPollApplyAllowed(cur, id) {
			return // 租户守卫：拉取期间切了租户 → 旧结果不回写（不串租户）
		}
		s.approvals = list
		if in != nil {
			s.inbox = in
		}
		if mErr == nil {
			mst := cosmentionsGetState()
			mst.data, mst.err, mst.tenant = m, "", id
		}
	})
	if cosPollBaselineTenant != id {
		cosPollBaselineTenant = id
		cosPollBaseline = nil // 换租户重置 L2 基线（旧租户待批 id 不能拿来比新租户）
	}
	a.cosPollL2Gate(list)
	// 报警升级：有盛包插件才拉（无人车/别的租户 404 静默跳过）；首轮只建基线。
	if al, aerr := s.client.cosAlerts(); aerr == nil && al != nil {
		a.cosPollAlertGate(id, al.Alerts)
	}
}

// cosPollL2Gate 新增待批 L2 门控：相对上一轮基线有新 id 才通知；首轮只建基线。
// 只在轮询 goroutine 里跑（单写者），无并发访问 cosPollBaseline。
// 通知走 Alma 原生通知中心（qwNtNotify → 系统通知/卡片，点击回承诺 OS 工作台）。
func (a *App) cosPollL2Gate(list []cosApproval) {
	cur := make([]string, 0, len(list))
	for _, ap := range list {
		cur = append(cur, ap.ID)
	}
	prev := cosPollBaseline
	cosPollBaseline = cur
	if prev == nil {
		return // 首轮只建基线，不通知
	}
	newIDs := cosNewApprovalIDs(prev, cur)
	if len(newIDs) == 0 {
		return // L0 静默：无新增不通知
	}
	if !cosNotifyReserve(cosNotifyKey("approvals", cosPollBaselineTenant, newIDs...)) {
		return // 5 秒内同一批新待批已经提醒过：不重复打扰
	}
	n := len(newIDs)
	a.update(func() {
		a.qwNtNotify(qwNtNotification{
			Title:    fmt.Sprintf("承诺 OS：%d 张新待批", n),
			Message:  "去承诺 OS 工作台审批（批准/驳回由你亲手操作）",
			CTA:      "打开承诺 OS",
			Route:    cosRoute,
			Priority: true,
			OnClick: func() {
				a.navigate(cosRoute)
				if s := cosMainSt; s != nil {
					a.cosEnterSection(s, cosSecWorkbench)
				}
			},
		})
	})
}

// cosPollAlertGate 报警升级 L2 门控：相对上一轮 error 级规则集合出现新规则才提醒。
// 首轮/换租户只建基线；静默轮不打扰。纯判定见 cosNewErrorAlertRules。
func (a *App) cosPollAlertGate(tenant string, alerts []cosAlertRule) {
	if cosPollAlertBaselineTenant != tenant {
		cosPollAlertBaselineTenant = tenant
		cosPollAlertBaseline = nil
	}
	cur := make([]string, 0, len(alerts))
	byID := map[string]cosAlertRule{}
	for _, al := range alerts {
		if al.Severity == "error" && al.Count > 0 {
			cur = append(cur, al.Rule)
			byID[al.Rule] = al
		}
	}
	prev := cosPollAlertBaseline
	cosPollAlertBaseline = cur
	if prev == nil {
		return
	}
	newIDs := cosNewErrorAlertRules(prev, cur)
	if len(newIDs) == 0 {
		return
	}
	if !cosNotifyReserve(cosNotifyKey("alert_rules", tenant, newIDs...)) {
		return
	}
	first := byID[newIDs[0]]
	title := "承诺 OS 报警升级：" + first.Rule + " " + first.Title
	if len(newIDs) > 1 {
		title += fmt.Sprintf(" 等 %d 条", len(newIDs))
	}
	msg := first.Summary
	if msg == "" {
		msg = fmt.Sprintf("%d 条命中 · 负责人 %s", first.Count, orDash(first.Owner))
	}
	a.update(func() {
		a.qwNtNotify(qwNtNotification{
			Title:    title,
			Message:  msg,
			CTA:      "打开异常",
			Route:    cosRoute,
			Priority: true,
			OnClick: func() {
				a.navigate(cosRoute)
				if s := cosMainSt; s != nil {
					a.cosEnterSection(s, cosSecAlerts)
				}
			},
		})
	})
}

// cosNewErrorAlertRules 在 cur 不在 prev 的 error 规则 id（保序；纯函数，测试靶）。
func cosNewErrorAlertRules(prev, cur []string) []string {
	in := make(map[string]bool, len(prev))
	for _, id := range prev {
		in[id] = true
	}
	var out []string
	for _, id := range cur {
		if !in[id] {
			out = append(out, id)
		}
	}
	return out
}

// cosNewApprovalIDs 在 cur 不在 prev 的 id（保序；纯函数，测试靶）。
func cosNewApprovalIDs(prev, cur []string) []string {
	in := make(map[string]bool, len(prev))
	for _, id := range prev {
		in[id] = true
	}
	var out []string
	for _, id := range cur {
		if !in[id] {
			out = append(out, id)
		}
	}
	return out
}
