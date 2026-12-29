package app

// COS 审批深化包（切片 2'2，2026-12-28，创始人「要有详情和按钮能操作，能编辑」）：
// 详情下钻 / 理由可编辑 / 过期展示 / 关键词过滤 / processed 历史 tab。
// 七字段（责任主体/委派链）不做——后端未就绪，等后端清单见回报。
//
// 真值（值班实测 2026-12-27 + 本会话 curl 复核 2026-12-28，cookie ~/.alma-cos-session.json）：
//   - 列表 payload 已带大半详情（不用二次请求就能展开）；
//   - platform.group_swap payload：summary{task_count, old/new_vehicle_code,
//     old/new_vehicle_plate, new_vehicle_status, battery_pct, conflict_count,
//     conflict_task_nos[], assign_gate, billing_warn, eligible, risk{level,reasons[]}}；
//     params{day, old/new_vehicle, allow_conflict, source:"ops-autopilot"}；
//     另有 candidate_options[]{rank,vin,plate_no,battery_pct,vehicle_status,distance_km}、
//     autopilot_reason（payload 顶层，如 "late"）；
//   - 实测在场：无人车运营台账 7 张 pending + 50 张 expired group_swap——过期是真场景；
//   - processed：approvals?status=approved|rejected，行有 decided_at/decided_by/reason/
//     decision_verb（rejected 实测 reason 可为空串，如实显示「无理由」）。
//   - decide 端点 {reviewer,reason} 不变；空理由回落默认文案（s.origin+批准/驳回）。
//
// 红线：只读列表 + 既有 approve/reject 写口；payload 缺字段显示「无」不编数；
// 状态控件（详情展开/理由/过滤/tab）Key 全部构造前 Context.Key 设。

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ---- UI 状态（包级单例；详情展开/理由输入/过滤/tab/已处理数据）----

type cosapprUIState struct {
	expanded map[string]bool    // 详情展开态（按审批 id）
	reasons  map[string]*string // 每卡理由输入（Go 不能取 map 元素地址，存指针；nil/空=回落默认）
	filter   string             // 过滤关键词（纯前端）
	dates    cosListFilterState // 提出日期本地过滤（后端审批接口没有日期参数）
	selected string             // 双栏审批选中的审批 id（单 Y；不在列表就回落第一张）
	// pendingReturn 回跳记忆（2'6）：待办「去处理」跳转时记 cosSecApprovals；
	// 处理完自动回待办。进其他分区即作废（手切=不回了）。
	pendingReturn string
	tab           string            // "pending"（默认）| "done"
	processed     *cosapprProcessed // 已处理 tab 数据（切 tab 拉一次+手动刷新联动）
	wbFilter      string            // 工作台筛选 chip："" 全部 | overdue 超时 | auto/check/judge/none 分诊桶
	wbFocus       bool              // 工作台「逐条处理」模式（Superhuman：一屏一条大卡+大按钮）
	wbFocusKey    string            // 逐条处理当前卡 key（空/失效回落第一张）
	wbSel         string            // 工作台队列 J/K 选中（key: ap-…/todo-…/mention-…）
	lastReason    string            // 上一次用过的审批理由（理由快捷 chip「上次：…」）
}

var cosapprUISt *cosapprUIState

func cosapprUI() *cosapprUIState {
	if cosapprUISt == nil {
		cosapprUISt = &cosapprUIState{expanded: map[string]bool{}, reasons: map[string]*string{}}
	}
	return cosapprUISt
}

type cosapprProcessed struct {
	tenant             string // 数据属于哪个租户（换租户重拉）
	fetching, loading  bool
	err                string
	approved, rejected []cosApproval
}

// ---- 过期/时间/理由/过滤（纯函数或轻状态）----

// cosApprExpired 是否已过期；expires_at 解析不了不判过期（不编语义）。
func cosApprExpired(ap cosApproval, now time.Time) bool {
	ts := strings.TrimSpace(ap.ExpiresAt)
	if ts == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return false
	}
	return t.Before(now)
}

// cosApprTime RFC3339 → 本地时区可读格式；解析不了原样返回（不编）。
func cosApprTime(ts string) string {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(ts))
	if err != nil {
		return ts
	}
	return t.Local().Format("2006-01-02 15:04")
}

// cosApprReason 取该卡理由输入指针（懒建；空=发送时回落默认文案）。
func cosApprReason(s *cosPanel, ap cosApproval) *string {
	st := cosapprUI()
	if p, ok := st.reasons[ap.ID]; ok {
		return p
	}
	v := ""
	st.reasons[ap.ID] = &v
	return &v
}

// cosApprReasonText 读某卡已填理由（去空白；未填/无输入返回空）。
func cosApprReasonText(id string) string {
	if p := cosapprUI().reasons[id]; p != nil {
		return strings.TrimSpace(*p)
	}
	return ""
}

// cosApprDateMatch 提出日期本地过滤：RequestedAt 的日期部分落在闭区间 [from,to]；
// from/to 空=不限。后端 /approvals 没有 q/date 参数，只能本地筛并如实标注。纯函数，测试靶。
func cosApprDateMatch(ap cosApproval, from, to string) bool {
	d := strings.TrimSpace(ap.RequestedAt)
	if len(d) >= 10 {
		d = d[:10]
	}
	if from != "" && d < from {
		return false
	}
	if to != "" && d > to {
		return false
	}
	return true
}

// cosApprMatch 过滤框子串匹配：action/摘要描述/payload.summary 的字符串值
// （含车牌，因为车牌就在 summary 里）——纯前端，零请求。
func cosApprMatch(ap cosApproval, q string) bool {
	q = strings.TrimSpace(strings.ToLower(q))
	if q == "" {
		return true
	}
	hay := strings.ToLower(ap.Action + " " + ap.describe())
	if sum, ok := ap.Payload["summary"].(map[string]any); ok {
		for k, v := range sum {
			if s, ok := v.(string); ok {
				hay += " " + strings.ToLower(k+" "+s) // 测试抓到的 bug：值不转小写，大写字母查询漏匹配
			}
		}
	}
	return strings.Contains(hay, q)
}

// ---- 详情下钻 ----

// cosApprDetail 按 action 白话分区展示；未知 action 走 summary 键值对如实展示。
func (a *App) cosApprDetail(c *ui.Context, s *cosPanel, p *theme.Palette, ap cosApproval) {
	ui.Column(c).FillWidth().Margin(8, 0, 0, 0).Padding(8).Radius(radiusMd).
		Background(p.Muted.Alpha(0.35)).Children(func() {
		if ap.Action == "platform.group_swap" {
			a.cosApprGroupSwapDetail(c, p, ap)
			return
		}
		// 盛包清理待审批（shengbao.purge_objects）：对象类型/数量/申请人/理由/影响范围/关联单号。
		if ap.Action == "shengbao.purge_objects" {
			a.cosApprPurgeDetail(c, s, p, ap)
			return
		}
		// 对账补漏（reconcile.backfill_missing 实测 payload）：白话分区
		// 「29 单 · 合计 ¥647.93 · 跳过 1 单」+ 候选明细前 10 条 + 展开全部。
		if strings.Contains(ap.Action, "reconcile") || strings.Contains(ap.Action, "backfill") {
			a.cosApprReconcileDetail(c, s, p, ap)
			return
		}
		// 其余 action（未知）：payload.summary 用中文字段标签展示，不露英文 key；缺就如实说无。
		sum, _ := ap.Payload["summary"].(map[string]any)
		if len(sum) == 0 {
			ui.Text(c, "暂无更多详情").FontSize(textXs).LineHeight(lhXs).
				TextColor(p.MutedForeground)
			return
		}
		keys := make([]string, 0, len(sum))
		for k := range sum {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			label := cosHumanKeyLabel(k)
			if label == "" {
				label = "其他信息"
			}
			cosApprLine(c, p, label, cosHumanValue(sum[k]))
		}
	})
}

// cosApprGroupSwapDetail 换车详情：换车对/新车状态/影响任务/冲突/风险逐条/
// 资格/来源/日 + 候选车前 3。缺字段不编。
func (a *App) cosApprGroupSwapDetail(c *ui.Context, p *theme.Palette, ap cosApproval) {
	sum, _ := ap.Payload["summary"].(map[string]any)
	params, _ := ap.Payload["params"].(map[string]any)
	if len(sum) == 0 {
		ui.Text(c, "暂无更多详情").FontSize(textXs).LineHeight(lhXs).
			TextColor(p.MutedForeground)
		return
	}
	str := func(m map[string]any, k string) string { v, _ := m[k].(string); return v }
	pair := orDash(str(sum, "old_vehicle_plate"))
	if v := str(sum, "old_vehicle_code"); v != "" {
		pair += "（" + v + "）"
	}
	pair += " → " + orDash(str(sum, "new_vehicle_plate"))
	if v := str(sum, "new_vehicle_code"); v != "" {
		pair += "（" + v + "）"
	}
	cosApprLine(c, p, "换车对", pair)
	var tail []string
	if v := str(sum, "new_vehicle_status"); v != "" {
		st := cosHumanTerm(v)
		if st == "" {
			st = "其他状态"
		}
		tail = append(tail, "状态 "+st)
	}
	if b, ok := sum["battery_pct"].(float64); ok {
		tail = append(tail, fmt.Sprintf("电量 %.0f%%", b))
	}
	cosApprLine(c, p, "新车", strings.Join(tail, " · "))
	if n, ok := sum["task_count"].(float64); ok {
		cosApprLine(c, p, "影响任务", fmt.Sprintf("%d 趟", int(n)))
	}
	if n, ok := sum["conflict_count"].(float64); ok {
		d := fmt.Sprintf("%d 条", int(n))
		if nos, ok := sum["conflict_task_nos"].([]any); ok && len(nos) > 0 {
			parts := make([]string, 0, len(nos))
			for _, v := range nos {
				if s, ok := v.(string); ok {
					parts = append(parts, s)
				}
			}
			if len(parts) > 0 {
				d += "：" + strings.Join(parts, "、")
			}
		}
		cosApprLine(c, p, "冲突", d)
	}
	if risk, ok := sum["risk"].(map[string]any); ok {
		lv := str(risk, "level")
		if lv != "" {
			lv = riskLabel(lv)
		}
		cosApprLine(c, p, "风险", "等级 "+orDash(lv))
		if reasons, ok := risk["reasons"].([]any); ok {
			for _, r := range reasons {
				if s, ok := r.(string); ok && strings.TrimSpace(s) != "" {
					ui.Text(c, "· "+s).FontSize(textXs).LineHeight(lhXs).
						TextColor(p.MutedForeground).Margin(2, 0, 0, 12).Wrap()
				}
			}
		}
	}
	if e, ok := sum["eligible"].(bool); ok {
		cosApprLine(c, p, "资格", map[bool]string{true: "可换", false: "不可换"}[e])
	}
	if w, ok := sum["billing_warn"].(bool); ok && w {
		cosApprLine(c, p, "计费警示", "有")
	}
	if v := str(params, "day"); v != "" {
		cosApprLine(c, p, "日", v)
	}
	if src := str(params, "source"); src != "" {
		d := cosHumanTerm(src)
		if d == "" {
			if cosHumanHasHan(src) {
				d = src
			} else {
				d = "其他来源"
			}
		}
		if ar := str(ap.Payload, "autopilot_reason"); ar != "" {
			reason := cosHumanTerm(ar)
			if reason == "" {
				if cosHumanHasHan(ar) {
					reason = ar
				} else {
					reason = "系统触发"
				}
			}
			d += " · 提案原因 " + reason
		}
		cosApprLine(c, p, "来源", d)
	}
	// 候选车前 3（candidate_options 有就列）。
	if opts, ok := ap.Payload["candidate_options"].([]any); ok {
		n := 0
		for _, o := range opts {
			if n == 3 {
				break
			}
			m, ok := o.(map[string]any)
			if !ok {
				continue
			}
			n++
			rank := n
			if r, ok := m["rank"].(float64); ok {
				rank = int(r)
			}
			d := orDash(str(m, "plate_no"))
			if b, ok := m["battery_pct"].(float64); ok {
				d += fmt.Sprintf(" · 电量 %.0f%%", b)
			}
			if v := str(m, "vehicle_status"); v != "" {
				st := cosHumanTerm(v)
				if st == "" {
					st = "其他状态"
				}
				d += " · " + st
			}
			if km, ok := m["distance_km"].(float64); ok {
				d += fmt.Sprintf(" · %.1f 公里", km)
			}
			cosApprLine(c, p, fmt.Sprintf("候选 %d", rank), d)
		}
	}
}

// cosApprLine 详情一行：键（辅助色定宽）+ 值（前景色换行）。
func cosApprLine(c *ui.Context, p *theme.Palette, k, v string) {
	ui.Row(c).FillWidth().Margin(3, 0, 0, 0).AlignItems(ui.Start).Children(func() {
		ui.Text(c, k).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Shrink(0)
		ui.Text(c, " "+v).FontSize(textXs).LineHeight(lhXs).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
	})
}

// cosApprVal payload 值的白话格式：nil/空串→「无」；数字去尾零；列表/嵌套如实展开。
func cosApprVal(v any) string {
	switch x := v.(type) {
	case nil:
		return "无"
	case string:
		if strings.TrimSpace(x) == "" {
			return "无"
		}
		return x
	case bool:
		return map[bool]string{true: "是", false: "否"}[x]
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1e15 {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case []any:
		if len(x) == 0 {
			return "无"
		}
		parts := make([]string, 0, len(x))
		for _, e := range x {
			parts = append(parts, cosApprVal(e))
		}
		return strings.Join(parts, "、")
	case map[string]any:
		if len(x) == 0 {
			return "无"
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, k+"="+cosApprVal(x[k]))
		}
		return strings.Join(parts, "；")
	default:
		return fmt.Sprint(v)
	}
}

// ---- processed 历史 tab（只读；切 tab 拉一次 + 手动刷新联动）----

// cosapprProcessedEnsure 切到「已处理」时拉一次（幂等；同租户不重拉，
// 换租户/手动刷新置 nil 后重拉）。
func (a *App) cosapprProcessedEnsure(s *cosPanel) {
	st := cosapprUI()
	if st.processed == nil {
		st.processed = &cosapprProcessed{}
	}
	ps := st.processed
	if ps.fetching || ps.loading {
		return
	}
	cur, _ := s.client.tenantInfo()
	if (ps.approved != nil || ps.rejected != nil) && ps.err == "" && ps.tenant == cur {
		return
	}
	if ps.err != "" && ps.tenant == cur {
		return // 同租户已报错不自动重试
	}
	ps.fetching, ps.loading, ps.err = true, true, ""
	go func() {
		ap, e1 := s.client.approvalsByStatus("approved")
		var rj []cosApproval
		var e2 error
		if e1 == nil {
			rj, e2 = s.client.approvalsByStatus("rejected") // approved 挂了就不拉第二页
		}
		a.cosMutateState(s, func() {
			ps.fetching, ps.loading, ps.tenant = false, false, cur
			if e1 != nil {
				ps.err, ps.approved, ps.rejected = e1.Error(), nil, nil
				return
			}
			ps.approved, ps.rejected, ps.err = ap, rj, ""
			if e2 != nil {
				// approved 已到手、rejected 挂了：如实显示已到手部分+错误行。
				ps.err = e2.Error()
			}
		})
	}()
}

// cosapprProcessedContent 已处理列表：只读卡片，按 decided_at 新→旧。
func (a *App) cosapprProcessedContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosapprProcessedEnsure(s)
	ps := cosapprUI().processed
	if ps == nil {
		return
	}
	if ps.err != "" && ps.approved == nil {
		cosErrLine(c, p, ps.err)
		return
	}
	if ps.loading && ps.approved == nil {
		cosLoadingLine(c, p)
		return
	}
	all := append(append([]cosApproval{}, ps.approved...), ps.rejected...)
	sort.SliceStable(all, func(i, j int) bool { return all[i].DecidedAt > all[j].DecidedAt })
	// 日期本地过滤（后端审批接口没有日期参数；关键词过滤在待批 tab，已处理 tab 用日期）
	st := cosapprUI()
	from, to := "", ""
	if cosDateIsValid(st.dates.DateFrom) {
		from = strings.TrimSpace(st.dates.DateFrom)
	}
	if cosDateIsValid(st.dates.DateTo) {
		to = strings.TrimSpace(st.dates.DateTo)
	}
	if from != "" || to != "" {
		filtered := all[:0]
		for _, ap := range all {
			if cosApprDateMatch(ap, from, to) {
				filtered = append(filtered, ap)
			}
		}
		all = filtered
	}
	ui.Column(c.Key("cos-appr-done")).Grow(1).MinHeight(0).MinWidth(0).FillWidth().Children(func() {
		if ps.err != "" {
			cosErrLine(c, p, "部分失败："+ps.err+"（已显示拿到的部分）")
		}
		if len(all) == 0 {
			cosEmptyLine(c, p, "没有已处理的审批 ✓")
			return
		}
		// 结构对齐 KPI 分区（真机验证过边距正常的形态）：Padding(12) 包裹列 + 卡片
		// Margin(0,0,8,0)——创始人 2026-12-27 报已处理卡「都顶到最右边」，旧结构
		// 卡片自带左右 Margin 直挂 Scroll，右缘贴边。
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				for _, ap := range all {
					a.cosapprProcessedCard(c, p, ap)
				}
			})
		})
	})
}

// cosapprProcessedCard 已处理只读卡：动作 · 结果 · 理由 · 时间/人。
func (a *App) cosapprProcessedCard(c *ui.Context, p *theme.Palette, ap cosApproval) {
	verb := "已处理"
	switch ap.Status {
	case "approved":
		verb = "已批准"
	case "rejected":
		verb = "已驳回"
	}
	ui.Column(c.Key("ap-done-"+ap.ID)).FillWidth().Padding(10).Margin(0, 0, 8, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().Children(func() {
			ui.Text(c, cosApprovalDisplayTitle(ap)).FontSize(textSm).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(2).Wrap()
			ui.Badge(c, verb)
		})
		reason := strings.TrimSpace(ap.Reason)
		if reason == "" {
			reason = "无理由" // rejected 实测可为空串，如实
		}
		ui.Text(c, "理由："+reason).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).
			Margin(4, 0, 0, 0).MaxLines(2).Wrap()
		meta := cosApprTime(ap.DecidedAt)
		if who := strings.TrimSpace(ap.DecidedBy); who != "" {
			meta = who + " · " + meta
		}
		ui.Text(c, meta).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
	})
}

// cosApprPlateLine 审批小字里的车牌行：group_swap 取 summary 旧→新牌（PROBE 实测
// old_vehicle_plate/new_vehicle_plate）；别的 action 返回空不编。
func cosApprPlateLine(ap cosApproval) string {
	if ap.Action != "platform.group_swap" {
		return ""
	}
	sum, _ := ap.Payload["summary"].(map[string]any)
	str := func(k string) string { v, _ := sum[k].(string); return strings.TrimSpace(v) }
	old, nw := str("old_vehicle_plate"), str("new_vehicle_plate")
	switch {
	case old != "" && nw != "":
		return old + " → " + nw
	case nw != "":
		return nw
	case old != "":
		return old
	}
	return ""
}

// cosApprMoreMenu 审批的「…」低频操作菜单（取经 P2·GitHub/Notion 式收纳）：复制审批号 /
// 复制审批号 / 重新诊断——不把低频钮铺在卡上。
func (a *App) cosApprMoreMenu(c *ui.Context, s *cosPanel, p *theme.Palette, ap cosApproval, section string) ui.Element {
	return ui.PopoverMenuButton(c, "…", func(m *ui.Menu) {
		if m.Item("复制审批号").Chosen() {
			c.WriteClipboard(ap.ID)
		}
		if m.Item("重新诊断").Chosen() {
			a.cosDiagStart(s, section, "ap-"+ap.ID, cosDiagPromptApproval(ap))
		}
	})
}

// cosApprovalFacts 审批卡内容摘要一行（创始人截图「对账补漏，待确认」只有标题没内容——
// 工作台行/双栏列表/详情共用；纯函数，测试靶）：
//
//	· 换车（group_swap）：cosApprPlateLine 旧牌 → 新牌；
//	· 对账补漏（reconcile/backfill）：payload.summary{eligible_count, total_cents, skipped}
//	  + payload.day + 首条候选（candidates[0].task_no/plate_no/amount_cents，真值见
//	  reconcile.backfill_missing：29 条 · ¥647.93 · 跳过 1 · 业务日 2026-12-27）；
//	· 其它：payload.summary 里的字符串值（键=值，按 key 排序）。
//
// 缺字段如实略过；不编。
func cosApprovalFacts(ap cosApproval) string {
	if pl := cosApprPlateLine(ap); pl != "" {
		return pl
	}
	if ap.Action == "shengbao.purge_objects" {
		// 2026-12-28 创始人「显示待审批的详细内容」：待清对象类型/条数/申请人/理由（完整清单见详情）。
		parts := []string{fmt.Sprintf("%d 条", cosPurgeCount(ap)), "订单快照（清理候选）"}
		if who := cosMemberLabel(cosPurgeRequester(ap)); who != "" {
			parts = append(parts, "申请人 "+who)
		}
		if r := cosPurgeReason(ap); r != "" {
			parts = append(parts, "理由 "+r)
		}
		return strings.Join(parts, " · ")
	}
	sum, _ := ap.Payload["summary"].(map[string]any)
	if strings.Contains(ap.Action, "backfill") || strings.Contains(ap.Action, "reconcile") {
		var parts []string
		if n, ok := sum["eligible_count"].(float64); ok {
			parts = append(parts, fmt.Sprintf("%d 条", int(n)))
		}
		if c, ok := sum["total_cents"].(float64); ok {
			parts = append(parts, fmt.Sprintf("¥%.2f", c/100))
		}
		if k, ok := sum["skipped"].(float64); ok && k > 0 {
			parts = append(parts, fmt.Sprintf("跳过 %d", int(k)))
		}
		if d, ok := ap.Payload["day"].(string); ok && strings.TrimSpace(d) != "" {
			parts = append(parts, "业务日 "+d)
		}
		if c0 := cosFirstCandidate(ap); c0 != "" {
			parts = append(parts, "首条 "+c0)
		}
		return strings.Join(parts, " · ")
	}
	// 其它 action：payload.summary 的字符串值用中文标签展示（不吐英文 key）。
	if len(sum) > 0 {
		keys := make([]string, 0, len(sum))
		for k := range sum {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var parts []string
		for _, k := range keys {
			raw, isStr := sum[k].(string)
			var anyVal any = sum[k]
			if _, ok := sum[k].(string); !ok {
				if !cosHumanTimeKey(k) {
					continue
				}
			} else if strings.TrimSpace(raw) == "" {
				continue
			}
			label := cosHumanKeyLabel(k)
			if label == "" {
				label = "其他信息"
			}
			val := cosHumanKeyValueText(k, anyVal)
			if (val == "" || val == "暂无") && isStr {
				val = cosHumanWorkbenchText(raw)
			}
			if val == "" || val == "暂无" {
				continue
			}
			parts = append(parts, label+"："+val)
		}
		return strings.Join(parts, " · ")
	}
	return ""
}

// cosFirstCandidate 对账补漏的候选首条：task_no 车牌 ¥金额（缺字段略过）。
func cosFirstCandidate(ap cosApproval) string {
	cs, ok := ap.Payload["candidates"].([]any)
	if !ok || len(cs) == 0 {
		return ""
	}
	m, ok := cs[0].(map[string]any)
	if !ok {
		return ""
	}
	var parts []string
	if no, _ := m["task_no"].(string); strings.TrimSpace(no) != "" {
		parts = append(parts, strings.TrimSpace(no))
	}
	if plate, _ := m["plate_no"].(string); strings.TrimSpace(plate) != "" {
		parts = append(parts, strings.TrimSpace(plate))
	}
	if c, ok := m["amount_cents"].(float64); ok {
		parts = append(parts, fmt.Sprintf("¥%.2f", c/100))
	}
	return strings.Join(parts, " ")
}

// ---- 对账补漏详情（reconcile.backfill_missing，2026-12-28 派单）----
// 真值（curl 实测 TEN-2304 APV-8389C992A5FF4A2A）：payload.summary{eligible_count:29,
// total_cents:64793, skipped:1} · day 2026-12-27 · candidates[29]{task_no, amount_cents,
// plate_no, vehicle_code, origin_site_name, dest_site_name, completed_at} · task_nos[29]。
// 金额分→元 ÷100（29 单 64793 分 = ¥647.93；量级教训照旧）。

// cosReconcileSummaryLine 「29 单 · 合计 ¥647.93 · 跳过 1 单 · 业务日 …」（纯函数，测试靶）。
func cosReconcileSummaryLine(ap cosApproval) string {
	sum, _ := ap.Payload["summary"].(map[string]any)
	var parts []string
	if n, ok := sum["eligible_count"].(float64); ok {
		parts = append(parts, fmt.Sprintf("%d 单", int(n)))
	}
	if c, ok := sum["total_cents"].(float64); ok {
		parts = append(parts, fmt.Sprintf("合计 ¥%.2f", c/100))
	}
	if k, ok := sum["skipped"].(float64); ok && k > 0 {
		parts = append(parts, fmt.Sprintf("跳过 %d 单", int(k)))
	}
	if d, ok := ap.Payload["day"].(string); ok && strings.TrimSpace(d) != "" {
		parts = append(parts, "业务日 "+strings.TrimSpace(d))
	}
	return strings.Join(parts, " · ")
}

// cosReconcileCandLine 一条候选：OP-49736524 · 鲁B50301T · ¥9.90 · 小橘充电站 → 532DLD064 · 12-27 17:23
// （缺字段略过，不编；纯函数，测试靶）。
func cosReconcileCandLine(m map[string]any) string {
	str := func(k string) string {
		v, _ := m[k].(string)
		return strings.TrimSpace(v)
	}
	var parts []string
	if no := str("task_no"); no != "" {
		parts = append(parts, no)
	}
	if pl := str("plate_no"); pl != "" {
		parts = append(parts, pl)
	}
	if c, ok := m["amount_cents"].(float64); ok {
		parts = append(parts, fmt.Sprintf("¥%.2f", c/100))
	}
	o, d := str("origin_site_name"), str("dest_site_name")
	if o != "" || d != "" {
		parts = append(parts, orDash(o)+" → "+orDash(d))
	}
	if t := str("completed_at"); t != "" {
		parts = append(parts, cosalertsTime(t))
	}
	return strings.Join(parts, " · ")
}

// cosApprReconcileDetail 对账补漏详情：一行汇总 + 候选明细（前 10 条，可展开全部）。
func (a *App) cosApprReconcileDetail(c *ui.Context, s *cosPanel, p *theme.Palette, ap cosApproval) {
	if line := cosReconcileSummaryLine(ap); line != "" {
		ui.Text(c, line).FontSize(textXs).TextColor(p.Foreground).Wrap()
	}
	cs, _ := ap.Payload["candidates"].([]any)
	if len(cs) == 0 {
		// 没有 candidates 就如实说无（有 task_nos 就报条数，不编明细）。
		if tn, ok := ap.Payload["task_nos"].([]any); ok && len(tn) > 0 {
			ui.Text(c, fmt.Sprintf("暂无候选明细（任务编号 %d 个）", len(tn))).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
			return
		}
		ui.Text(c, "暂无更多详情").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		return
	}
	key := "appr-rc-all-" + ap.ID
	all := cosapprUI().expanded[key]
	limit := len(cs)
	if !all && limit > 10 {
		limit = 10
	}
	for i := 0; i < limit; i++ {
		m, ok := cs[i].(map[string]any)
		if !ok {
			continue
		}
		ui.Text(c, cosReconcileCandLine(m)).FontSize(textXs).TextColor(p.MutedForeground).
			Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
	}
	if len(cs) > 10 {
		lbl := fmt.Sprintf("展开全部 %d 条 ▾", len(cs))
		if all {
			lbl = "收起 ▴"
		}
		// 行内小文字钮（包在 Row 里：Column 裸 Button 会被拉满整行）。
		ui.Row(c).FillWidth().Margin(2, 0, 0, 0).AlignItems(ui.Center).Children(func() {
			b := ui.ButtonBase(c.Key(s.key(key))).Shrink(0).Label(lbl)
			b.Children(func() { ui.Text(c, lbl).FontSize(textXs).TextColor(p.MutedForeground) })
			if b.Clicked() {
				ast := cosapprUI()
				if ast.expanded[key] {
					delete(ast.expanded, key)
				} else {
					ast.expanded[key] = true
				}
			}
		})
	}
}
