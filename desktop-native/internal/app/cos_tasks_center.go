package app

// COS「全部任务」任务中心（订单任务闭环台原型 v1 · 全部任务页）。
//
// 目标：一条任务 = 一个流程实例（订单 × 问题）。对齐 Orca RailPage：
//   - 列表态：工具条（状态下划线视图 / 搜索 / 刷新）+ 紧凑规则/范围筛选行 +
//     计数提示带 + 通栏表头/行（规则 pill、单号/问题、状态、客户/商品、账龄/参数、
//     下一步/负责人）；不再自动选中第一条，也不再列表 + 右详情并排。
//   - 详情态：点行进入同区域详情页；外层「全部任务」标题带通过本文件 init 注册的
//     provider 画「← 全部任务 + 标题 + meta」，内容用 Scroll 承载既有 cosTasksDetail
//     （单号 + 问题 + 状态、关键参数 chips、下一步/谁做、真实按钮、折叠证据、
//     智能体团队 会话/开始/团队）。旧「流程看板」保留为「流程看板」页签，仍由
//     cos_workflow_board.go 的 cosboardContent 渲染，原能力不丢。
//
// 数据与写口（全部复用既有真值，不新造后端接口）：
//   - 数据：GET /workflows（cosBoardPageFiltered，服务端支持 q/status/rule_id/mine/tab_counts；
//     一次 50 条，加载更多按 offset 续拉）。前端再按角色/账号做兜底过滤
//     （cosWorkRuleForRole + cosBoardMineMatch，兼容未部署服务端过滤的旧环境）。
//   - 推进：POST …/workflows/instances/{id}/advance（cosBoardAdvance，两步确认 + 可选备注）。
//   - 催办：POST /slack/channels/orders/messages（cosBoardPostMessage；草稿复用
//     cosBoardMentionDraft，人点才发；R5 找盛包数据运维）。
//   - 复制单号、去流程看板：本地动作 / 分区/页签切换。
//   - 只读角色（cosCanOperate=false：viewer/guest/sales）不画推进/催办/开始团队会话按钮。
//
// 口径：
//   - 状态筛选走后端 status（in_progress/closed/superseded）；展示时映射成
//     待你处理（进行中且可推进）/ Agent 跟进中（进行中等待回读）/ 已回读闭单
//     （已关闭且关闭原因含「回读/源端」）/ 已关闭 / 已替代。闭单只认源端回读。
//   - 规则 chips 来自现有带流程模板的规则（R1/R2/R3/R4/R5/R7/R8/R9/R10/R11）
//     加数据里实际出现的规则，再按角色可见规则收窄；不伪造「审批」规则（审批不在 /workflows）。
//   - 关键参数 chips 只从实例真实字段（break_info.reason、order.fulfillment_status、
//     order.business_date、created_at 账龄、history 条数、threshold_days）解析，
//     取不到就不出，不编数字。
//   - 智能体团队：会话 = 流程真实 History + 本页本地动作记录（开始会话/推进/催办）；
//     开始 = 按流程步骤（后端 steps）；团队 = owner/当前步骤/规则/系统派生，
//     未涉及当前步骤的成员标「未涉及/待命」，不编后端不存在的成员。
//   - 「开始团队会话」只记在本页时间线（不写后端、不启动外部 Agent），界面如实注明。
//
// 状态：包级单例 cosTasksSt（不动 cosboardSt 的数据，只共享规则筛选深链）。
// 只改本文件与 cos_ia_pages.go / 新测试；不改 cos_role_home*.go、cos_workflow_board.go。

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosTasksStatusFilter 状态筛选选项（键=服务端 status 真值；空=全部）。
type cosTasksFilterOpt struct {
	Key   string
	Label string
}

var cosTasksStatusOpts = []cosTasksFilterOpt{
	{"", "全部"},
	{"in_progress", "进行中"},
	{"closed", "已关闭"},
	{"superseded", "已替代"},
}

// cosTasksBaseRules 现有带流程模板的规则（与 cosAskRuleJump / cosRuleHasOrderRows 同口径，
// R6 无模板不列；数据里出现的其他规则会自动补到 chips）。
var cosTasksBaseRules = []string{"R1", "R2", "R3", "R4", "R5", "R7", "R8", "R9", "R10", "R11"}

// cosTasksRuleRoster 每规则的对接专家（从现有规则动作派生；未知规则不补人）。
var cosTasksRuleRoster = map[string][]struct{ Name, Role string }{
	"R1":  {{"数据运维", "核实平台数据是否准确或过期"}},
	"R2":  {{"财务经理", "核对签收单并补应收"}},
	"R3":  {{"盛包仓管", "安排自仓拣配"}},
	"R4":  {{"运营+司机", "催签收/查物流"}},
	"R5":  {{"盛包数据运维", "在 WayLink 补客户名"}},
	"R7":  {{"供应经理", "跟工厂交期"}},
	"R8":  {{"运营", "核对父子单状态"}},
	"R9":  {{"盛包仓管", "核实少拣/差异"}},
	"R10": {{"盛包仓管", "发出剩余货"}},
	"R11": {{"运营+司机", "核实签收异常"}},
	"R12": {{"财务经理", "催收逾期应收"}},
	"R14": {{"运营", "补齐客户档案"}},
	"R15": {{"财务经理", "确认调账或补送"}},
}

// cosTasksSessionEntry 会话时间线一条（真实 History / 本页动作 / 状态派生）。
type cosTasksSessionEntry struct {
	At   string
	Who  string
	Text string
	Tone string // agent | human | done | wait
}

// cosTasksHbStep 「开始」tab 一步（按后端流程 steps 推导）。
type cosTasksHbStep struct {
	Text  string
	By    string
	State string // done | current | todo
}

// cosTasksTeamMember 「团队」tab 一员（由 owner/当前步骤/规则/系统派生）。
type cosTasksTeamMember struct {
	Name  string
	Role  string
	State string
}

// cosTasksCenterState 任务中心页状态（包级单例；租户/账号切换时整页重置）。
type cosTasksCenterState struct {
	tenant     string // 数据所属租户
	identity   string // tenant|uid|role（换账号/角色重置）
	fetching   bool
	loading    bool
	err        string
	data       *cosBoardResp
	loaded     int // 已从服务端取到的实例数（原始条数，含本地过滤前）
	nextOff    int // 下一页 offset
	moreBusy   bool
	moreErr    string
	moreDone   bool
	fetchedSig string
	fetchedAt  time.Time

	q         string // 搜索（服务端 q + 本地兜底）
	rule      string // 规则筛选（与流程看板 cosboardSt.rule 深链同步）
	status    string // "" / in_progress / closed / superseded
	mine      bool   // 只看我的（服务端 mine=true + 本地 cosBoardMineMatch 兜底）
	seenRules map[string]bool

	openID        string          // 详情态打开的任务 ID（空=列表态；列表态不自动选中第一条）
	teamTab       string          // session | start | team
	tasksFoldOpen map[string]bool // 列表里「同类多条」的展开态（key=可见字段折叠键；默认折叠）
	evidenceOpen  map[string]bool
	sessionLog    map[string][]cosTasksSessionEntry // 本页本地动作记录（不冒充持久化）
	adv           map[string]*cosboardAdv
	mention       map[string]*cosboardMention
}

var cosTasksSt *cosTasksCenterState

func cosTasksGet() *cosTasksCenterState {
	if cosTasksSt == nil {
		cosTasksSt = &cosTasksCenterState{}
	}
	st := cosTasksSt
	if st.evidenceOpen == nil {
		st.evidenceOpen = map[string]bool{}
	}
	if st.sessionLog == nil {
		st.sessionLog = map[string][]cosTasksSessionEntry{}
	}
	if st.adv == nil {
		st.adv = map[string]*cosboardAdv{}
	}
	if st.mention == nil {
		st.mention = map[string]*cosboardMention{}
	}
	if st.tasksFoldOpen == nil {
		st.tasksFoldOpen = map[string]bool{}
	}
	if st.seenRules == nil {
		st.seenRules = map[string]bool{}
	}
	if st.teamTab == "" {
		st.teamTab = "session"
	}
	return st
}

// cosTasksResetView 清空整页视图态（租户/账号切换；不跨租户串数据/痕迹）。
func cosTasksResetView(st *cosTasksCenterState) {
	st.tenant = ""
	st.fetching, st.loading = false, false
	st.err = ""
	st.data = nil
	st.loaded, st.nextOff = 0, 0
	st.moreBusy, st.moreErr, st.moreDone = false, "", false
	st.fetchedSig = ""
	st.q, st.rule, st.status, st.mine = "", "", "", false
	st.openID, st.teamTab = "", "session"
	st.tasksFoldOpen = map[string]bool{}
	st.evidenceOpen = map[string]bool{}
	st.sessionLog = map[string][]cosTasksSessionEntry{}
	st.adv = map[string]*cosboardAdv{}
	st.mention = map[string]*cosboardMention{}
	st.seenRules = map[string]bool{}
}

// cosTasksSyncIdentity 换租户/换账号/换角色时重置本页（租户守卫）。
func (a *App) cosTasksSyncIdentity(st *cosTasksCenterState, s *cosPanel) {
	if st == nil || s == nil || s.client == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	uid, _, role, _, _ := s.client.myIdentity()
	sig := cur + "|" + uid + "|" + role
	if (st.tenant != "" && st.tenant != cur) || (st.identity != "" && st.identity != sig) {
		cosTasksResetView(st)
	}
	st.identity = sig
}

// cosTasksSig 筛选签名（任一筛选变化 → 重拉第一页）。
func cosTasksSig(st *cosTasksCenterState) string {
	m := "0"
	if st.mine {
		m = "1"
	}
	return strings.TrimSpace(st.q) + "|" + strings.TrimSpace(st.rule) + "|" + strings.TrimSpace(st.status) + "|" + m
}

// cosTasksNeedsFetch 是否需要首屏/筛选/刷新拉取（错误态不自动死循环）。
func cosTasksNeedsFetch(st *cosTasksCenterState, cur string) bool {
	if st.fetching || st.loading {
		return false
	}
	if st.tenant != cur {
		return true
	}
	if st.data == nil && st.err == "" {
		return true
	}
	if st.fetchedSig != cosTasksSig(st) {
		return true
	}
	return false
}

// cosTasksTotal 服务端总数（至少不小于已加载条数；不把本地过滤后的数字当总数）。
func cosTasksTotal(st *cosTasksCenterState) int {
	if st == nil || st.data == nil {
		return 0
	}
	total := st.data.Total
	if total < len(st.data.Instances) {
		total = len(st.data.Instances)
	}
	return total
}

// cosTasksFetch 拉第一页（50 条，带 q/status/rule_id/mine/tab_counts）；租户守卫：
// 响应回来时当前租户已变则丢弃。
func (a *App) cosTasksFetch(s *cosPanel) {
	if s == nil || s.client == nil {
		return
	}
	st := cosTasksGet()
	if st.fetching {
		return
	}
	if s.client.hc == nil {
		return // HTTP 客户端未初始化（测试/未登录）：不发起请求，避免空指针
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	client := s.client
	q := strings.TrimSpace(st.q)
	rule := strings.TrimSpace(st.rule)
	status := strings.TrimSpace(st.status)
	qf := cosBoardQFilters{Q: q, Mine: st.mine, TabCount: true}
	sig := cosTasksSig(st)
	st.fetching, st.loading, st.err = true, true, ""
	go func() {
		resp, err := cosFetchRetry2(func() (*cosBoardResp, error) {
			return client.cosBoardPageFiltered(50, 0, status, rule, qf)
		})
		if err != nil && a.cosAuthGone(s, err) {
			return
		}
		a.cosMutateState(s, func() {
			st.fetching, st.loading = false, false
			if cur2, _ := client.tenantInfo(); cur2 != cur {
				return // 租户守卫：切走后旧结果不回写
			}
			st.tenant = cur
			st.fetchedSig = sig
			st.fetchedAt = time.Now()
			if err != nil {
				st.err, st.data = err.Error(), nil
				st.loaded, st.nextOff = 0, 0
				st.moreBusy, st.moreErr, st.moreDone = false, "", false
				return
			}
			st.data, st.err = resp, ""
			st.loaded, st.nextOff = len(resp.Instances), len(resp.Instances)
			st.moreBusy, st.moreErr, st.moreDone = false, "", false
			if st.seenRules == nil {
				st.seenRules = map[string]bool{}
			}
			for i := range resp.Instances {
				if r := strings.TrimSpace(resp.Instances[i].RuleID); r != "" {
					st.seenRules[r] = true
				}
			}
			st.adv = map[string]*cosboardAdv{}
			st.mention = map[string]*cosboardMention{}
		})
	}()
}

// cosTasksLoadMore 加载更多（offset 续拉，按 id 去重；服务端忽略筛选返回重复行时如实报错）。
func (a *App) cosTasksLoadMore(s *cosPanel) {
	if s == nil || s.client == nil {
		return
	}
	st := cosTasksGet()
	if st.fetching || st.moreBusy || st.data == nil || st.moreDone {
		return
	}
	if s.client.hc == nil {
		return
	}
	if st.loaded >= cosTasksTotal(st) {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	client := s.client
	offset := st.nextOff
	if offset <= 0 {
		offset = len(st.data.Instances)
	}
	q := strings.TrimSpace(st.q)
	rule := strings.TrimSpace(st.rule)
	status := strings.TrimSpace(st.status)
	qf := cosBoardQFilters{Q: q, Mine: st.mine, TabCount: true}
	sig := cosTasksSig(st)
	st.moreBusy, st.moreErr = true, ""
	go func() {
		resp, err := cosFetchRetry2(func() (*cosBoardResp, error) {
			return client.cosBoardPageFiltered(50, offset, status, rule, qf)
		})
		if err != nil && a.cosAuthGone(s, err) {
			return
		}
		a.cosMutateState(s, func() {
			st.moreBusy = false
			if cur2, _ := client.tenantInfo(); cur2 != cur {
				return
			}
			if st.data == nil || st.fetchedSig != sig {
				return // 筛选已变，丢弃旧页
			}
			if err != nil {
				st.moreErr = err.Error()
				return
			}
			if len(resp.Instances) == 0 {
				st.moreDone = true
				return
			}
			seen := map[string]bool{}
			for i := range st.data.Instances {
				seen[st.data.Instances[i].ID] = true
			}
			added := 0
			for i := range resp.Instances {
				in := resp.Instances[i]
				if seen[in.ID] {
					continue
				}
				st.data.Instances = append(st.data.Instances, in)
				seen[in.ID] = true
				added++
				if r := strings.TrimSpace(in.RuleID); r != "" {
					st.seenRules[r] = true
				}
			}
			if added == 0 {
				st.moreErr = "刷新后没有拿到新的任务，可能还停留在原来的结果；可以调整筛选或重新打开这一页。"
				st.moreDone = true
				return
			}
			st.nextOff = offset + len(resp.Instances)
			st.loaded = len(st.data.Instances)
			if resp.Total > st.data.Total {
				st.data.Total = resp.Total
			}
		})
	}()
}

// ---- 纯函数（过滤/展示口径，测试靶）----

// cosTasksRuleVisible 规则对当前角色是否可见：owner/platform 全量；其余岗位按
// cosWorkRuleForRole（销售只 R5/R14、财务 R2/R12/R15、供应 R7、运营/仓管按岗位集合）。
func cosTasksRuleVisible(rule, role, roleLabel string, platform bool) bool {
	if role == "" || role == "owner" || platform {
		return true
	}
	return cosWorkRuleForRole(rule, roleLabel)
}

// cosTasksRuleChips 规则 chips：基础流程规则 + 数据中出现过的规则（按角色可见收窄，
// 当前筛选项若不在可见集合里也保留，方便看出/清除当前过滤）。
func cosTasksRuleChips(st *cosTasksCenterState, role, roleLabel string, platform bool) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(cosTasksBaseRules)+4)
	add := func(r string) {
		r = strings.ToUpper(strings.TrimSpace(r))
		if r == "" || seen[r] || !cosTasksRuleVisible(r, role, roleLabel, platform) {
			return
		}
		seen[r] = true
		out = append(out, r)
	}
	for _, r := range cosTasksBaseRules {
		add(r)
	}
	extras := make([]string, 0)
	if st != nil {
		for r := range st.seenRules {
			if !seen[strings.ToUpper(strings.TrimSpace(r))] {
				extras = append(extras, r)
			}
		}
		sort.Strings(extras)
		for _, r := range extras {
			add(r)
		}
		if cur := strings.TrimSpace(st.rule); cur != "" {
			add(cur)
		}
	}
	return out
}

// cosTasksQueryMatch 本地搜索兜底：只匹配真实字段（单号/内部对象号/流程名/规则号/
// 负责人/客户/商品/状态/当前步骤/更新人账号显示名/邮箱）。
func cosTasksQueryMatch(in cosBoardInstance, q string) bool {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return true
	}
	parts := []string{
		cosBoardSubject(in), in.ObjectID, in.WorkflowName, in.RuleID, in.Owner,
		in.StatusLabel, in.CurrentStep, in.CurrentStepName, in.Status,
	}
	if in.Order != nil {
		parts = append(parts, in.Order.OrderNo, in.Order.Customer, in.Order.Goods,
			in.Order.BusinessDate, in.Order.FulfillmentStatus)
	}
	if in.OwnerAccount != nil {
		parts = append(parts, in.OwnerAccount.ID, in.OwnerAccount.DisplayName, in.OwnerAccount.Email)
	}
	for _, p := range parts {
		if strings.Contains(strings.ToLower(strings.TrimSpace(p)), q) {
			return true
		}
	}
	return false
}

// cosTasksStatusMatch 状态筛选（空=全部；其余严格匹配服务端 status 真值）。
func cosTasksStatusMatch(in cosBoardInstance, status string) bool {
	st := strings.TrimSpace(status)
	if st == "" {
		return true
	}
	return strings.TrimSpace(in.Status) == st
}

// cosTasksFiltered 前端兜底过滤：角色可见规则 + 「我的」账号匹配 + 状态/规则/搜索。
// 服务端已按同样参数过滤；旧服务端忽略参数时这里保证不串角色/不串账号。
func cosTasksFiltered(insts []cosBoardInstance, st *cosTasksCenterState, role, roleLabel string, platform bool, uid, email string) []cosBoardInstance {
	out := make([]cosBoardInstance, 0, len(insts))
	if st == nil {
		return out
	}
	rule := strings.TrimSpace(st.rule)
	for _, in := range insts {
		if !cosTasksRuleVisible(in.RuleID, role, roleLabel, platform) {
			continue
		}
		if st.mine && !cosBoardMineMatch(in, uid, email) {
			continue
		}
		if !cosTasksStatusMatch(in, st.status) {
			continue
		}
		if rule != "" && !strings.EqualFold(strings.TrimSpace(in.RuleID), rule) {
			continue
		}
		if !cosTasksQueryMatch(in, st.q) {
			continue
		}
		out = append(out, in)
	}
	return out
}

// cosTasksReadbackClosed 是否源端回读闭单（已关单且关闭原因含「回读/源端」；缺失不算）。
func cosTasksReadbackClosed(in cosBoardInstance) bool {
	if in.Status == "in_progress" {
		return false
	}
	reason := strings.TrimSpace(in.CloseReasonLabel + " " + in.CloseReason)
	return strings.Contains(reason, "回读") || strings.Contains(reason, "源端")
}

// cosTasksStatusLabel 展示状态：待你处理 / 跟进中 / 已核对完成 / 已关闭 / 已替代。
func cosTasksStatusLabel(in cosBoardInstance) string {
	switch strings.TrimSpace(in.Status) {
	case "in_progress":
		if in.CanAdvance {
			return "待你处理"
		}
		return "跟进中"
	case "closed":
		if cosTasksReadbackClosed(in) {
			return "已核对完成"
		}
		return "已关闭"
	case "superseded":
		return "已替代"
	}
	if lbl := strings.TrimSpace(cosHumanWorkbenchText(in.StatusLabel)); lbl != "" {
		return lbl
	}
	return "其他"
}

// cosTasksStatusInk 状态徽标语义色。
func cosTasksStatusInk(p *theme.Palette, label string) ui.Color {
	switch label {
	case "待你处理":
		return p.Destructive
	case "跟进中":
		return cvIndAmber(p)
	case "已核对完成":
		return cosIndGreen(p)
	}
	return p.MutedForeground
}

// cosTasksSubject 源单号（Order.OrderNo；无则内部对象号；都没有写「未关联单号」）。
func cosTasksSubject(in cosBoardInstance) string {
	if s := strings.TrimSpace(cosBoardSubject(in)); s != "" {
		return s
	}
	return "未关联单号"
}

// cosTasksTitle 流程/问题短名（后端 workflow_name；空则规则号；再空「流程实例」）。
func cosTasksTitle(in cosBoardInstance) string {
	name := strings.TrimSpace(cosPlainText(cosHumanWorkbenchText(in.WorkflowName)))
	if name == "" {
		name = strings.TrimSpace(in.RuleID)
	}
	if name == "" {
		name = "流程实例"
	}
	return name
}

// cosTasksRowNote 内部行号副注（ObjectID 与源单号不同才显示）。
func cosTasksRowNote(in cosBoardInstance) string {
	sub := strings.TrimSpace(cosBoardSubject(in))
	oid := strings.TrimSpace(in.ObjectID)
	if oid == "" || oid == sub {
		return ""
	}
	if in.Order != nil || strings.EqualFold(strings.TrimSpace(in.ObjectType), "order") {
		return "内部行号 " + oid
	}
	return "对象 " + oid
}

// cosTasksOwnerLabel 负责人（owner_account.display_name 优先，回落 owner 文本，空写「未指派」）。
func cosTasksOwnerLabel(in cosBoardInstance) string {
	if in.OwnerAccount != nil {
		if d := strings.TrimSpace(in.OwnerAccount.DisplayName); d != "" {
			return d
		}
	}
	if o := strings.TrimSpace(in.Owner); o != "" {
		return cosHumanWorkbenchText(o)
	}
	return "未指派"
}

// cosTasksCurrentStep 当前步骤名 + 步骤负责人（从后端 steps 找当前步；名称回落 current_step_name）。
func cosTasksCurrentStep(in cosBoardInstance) (name, owner string) {
	for _, st := range in.Steps {
		if st.Key == in.CurrentStep {
			name = strings.TrimSpace(cosHumanWorkbenchText(st.Name))
			owner = strings.TrimSpace(cosHumanWorkbenchText(st.Owner))
			break
		}
	}
	if name == "" {
		name = strings.TrimSpace(cosHumanWorkbenchText(in.CurrentStepName))
	}
	if name == "" && !isBoardR5(in) {
		name = strings.TrimSpace(in.CurrentStep)
	}
	if isBoardR5(in) && in.CurrentStep == "ops_fix_customer" {
		name = "运营核对客户归属（先在承诺 OS 登记）"
	}
	return name, owner
}

// cosTasksNextText 列表行/详情共用的一句「下一步/等谁/闭单」。
func cosTasksNextText(in cosBoardInstance) string {
	switch strings.TrimSpace(in.Status) {
	case "in_progress":
		if in.CanAdvance {
			lbl := strings.TrimSpace(cosHumanWorkbenchText(in.AdvanceLabel))
			if lbl == "" {
				lbl = "确认当前步骤并推进"
			}
			return "下一步：" + lbl
		}
		step, _ := cosTasksCurrentStep(in)
		if step == "" {
			step = "平台核对"
		}
		return "等「" + cosPlainText(step) + "」核对"
	case "closed":
		prefix := "已关闭"
		if cosTasksReadbackClosed(in) {
			prefix = "已核对完成"
		}
		reason := strings.TrimSpace(cosHumanWorkbenchText(in.CloseReasonLabel))
		if reason == "" {
			reason = strings.TrimSpace(cosHumanWorkbenchText(in.CloseReason))
		}
		if reason != "" {
			return prefix + "：" + cosPlainText(reason)
		}
		return prefix + "（未记录结束原因）"
	case "superseded":
		reason := strings.TrimSpace(cosHumanWorkbenchText(in.CloseReasonLabel))
		if reason == "" {
			reason = strings.TrimSpace(cosHumanWorkbenchText(in.CloseReason))
		}
		if reason != "" {
			return "已替代：" + cosPlainText(reason)
		}
		return "已替代（原因未记录）"
	}
	return "状态：" + cosTasksStatusLabel(in)
}

// cosTasksChipsOf 关键参数 chips：只从实例真实字段解析/展示，取不到不出。
func cosTasksChipsOf(in cosBoardInstance, now time.Time) []cosIssueParam {
	out := make([]cosIssueParam, 0, 8)
	seen := map[string]bool{}
	add := func(label, value, tone string) {
		label, value = strings.TrimSpace(label), strings.TrimSpace(value)
		if value == "" {
			return
		}
		key := label + "=" + value
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, cosIssueParam{Label: label, Value: value, Tone: tone})
	}
	rule := cosPrimaryRuleCode(in.RuleID)
	reason, fs := "", ""
	if in.BreakInfo != nil {
		reason = strings.TrimSpace(in.BreakInfo.Reason)
	}
	if in.Order != nil {
		fs = strings.TrimSpace(in.Order.FulfillmentStatus)
	}
	// 文本解析型规则：只解析 break_info.reason / order.fulfillment_status 里明确出现的数字/字段。
	switch rule {
	case "R9", "R10", "R11", "R14", "R15":
		if strings.TrimSpace(reason) != "" || strings.TrimSpace(fs) != "" {
			for _, pr := range cosIssueParamsOf(rule, reason, fs) {
				add(pr.Label, pr.Value, pr.Tone)
			}
		}
	}
	if rule == "R5" {
		cust := ""
		if in.Order != nil {
			cust = strings.TrimSpace(in.Order.Customer)
		}
		if cust == "" {
			add("客户名", "缺失", "warn")
		}
	}
	if in.Order != nil {
		if cust := strings.TrimSpace(in.Order.Customer); cust != "" {
			add("客户", cust, "")
		}
		if biz := strings.TrimSpace(in.Order.BusinessDate); biz != "" {
			add("业务日", biz, "")
		}
		if fs != "" {
			lbl := cosFSLabel(fs)
			if lbl == "" || lbl == "—" {
				lbl = fs
			}
			add("状态", lbl, "")
		}
	}
	if age := cosBoardAgeDays(in, now); age >= 0 {
		add("账龄", itoa(age)+" 天", "")
	}
	if in.ThresholdDays != nil && *in.ThresholdDays > 0 {
		add("阈值", itoa(*in.ThresholdDays)+" 天", "")
	}
	if n := len(in.History); n > 0 {
		add("记录", itoa(n)+" 条", "")
	}
	return out
}

// cosTasksSessionOf 会话时间线（真实 History + 状态派生等待/闭单；不加伪造的巡检记录）。
func cosTasksSessionOf(in cosBoardInstance) []cosTasksSessionEntry {
	out := make([]cosTasksSessionEntry, 0, len(in.History)+2)
	for i := 0; i < len(in.History); i++ {
		h := in.History[i]
		// 连续的每日催办（累计第 1/2/3/4 次）合并成一行，避免时间线被重复记录刷屏。
		if strings.EqualFold(strings.TrimSpace(h.Action), "agent_chased") {
			j := cosTasksHistoryChasedSpan(in.History, i)
			latest := in.History[j]
			who := cosTasksHistoryActorName(latest.Actor)
			out = append(out, cosTasksSessionEntry{
				At: cosalertsTime(latest.At), Who: who,
				Text: cosTasksHistoryChasedText(latest.Note, j-i+1),
				Tone: cosTasksHistoryTone(latest, in, who),
			})
			i = j
			continue
		}
		who := cosTasksHistoryActorName(h.Actor)
		text := cosTasksHistoryEntryText(h, in)
		tone := cosTasksHistoryTone(h, in, who)
		out = append(out, cosTasksSessionEntry{At: cosalertsTime(h.At), Who: who, Text: text, Tone: tone})
	}
	if in.Status == "in_progress" && !in.CanAdvance {
		step, _ := cosTasksCurrentStep(in)
		if step == "" {
			step = "平台核对"
		}
		out = append(out, cosTasksSessionEntry{
			At: cosalertsTime(in.UpdatedAt), Who: "履约值班助手",
			Text: "跟进中：等「" + cosPlainText(step) + "」核对。", Tone: "wait"})
	}
	if in.Status != "in_progress" && cosTasksReadbackClosed(in) {
		closedAt := ""
		if t := strings.TrimSpace(in.ClosedAt); t != "" {
			closedAt = cosalertsTime(t)
		}
		out = append(out, cosTasksSessionEntry{
			At: closedAt, Who: "系统", Text: "平台核对符合条件，已自动完成。", Tone: "done"})
	}
	return out
}

// cosTasksHandbookOf 按后端 steps 推导开始页步骤：当前步之前=已完成；当前步=轮到你
// （进行中且可推进）或待回读；之后=待回读。步骤缺失返回空（不编手册）。
func cosTasksHandbookOf(in cosBoardInstance, roleLabel string) []cosTasksHbStep {
	steps := in.Steps
	if len(steps) == 0 {
		return nil
	}
	cur := -1
	for i, st := range steps {
		if st.Key == in.CurrentStep {
			cur = i
			break
		}
	}
	out := make([]cosTasksHbStep, 0, len(steps))
	for i, st := range steps {
		name := strings.TrimSpace(cosHumanWorkbenchText(st.Name))
		if name == "" {
			name = strings.TrimSpace(st.Key)
		}
		if name == "" {
			continue
		}
		by := strings.TrimSpace(cosHumanWorkbenchText(st.Owner))
		if by == "" {
			by = "履约值班助手"
		}
		state := "todo"
		switch {
		case cur >= 0 && i < cur:
			state = "done"
		case i == cur:
			if in.Status == "in_progress" && in.CanAdvance {
				state = "current"
			} else if in.Status != "in_progress" {
				state = "done"
			} else {
				state = "todo"
			}
		}
		if state == "current" && roleLabel != "" {
			by = roleLabel + "（你）"
		}
		out = append(out, cosTasksHbStep{Text: name, By: by, State: state})
	}
	return out
}

// cosTasksTeamOf 团队：履约值班 Agent + 你 + 负责人 + 当前步骤负责人 + 规则对接专家 +
// 系统；状态按实例状态推导（未涉及当前步骤的标「未涉及/待命」，不编成员）。
func cosTasksTeamOf(in cosBoardInstance, roleLabel string) []cosTasksTeamMember {
	you := "你"
	if roleLabel != "" {
		you = roleLabel + "（你）"
	}
	closed := in.Status != "in_progress"
	waiting := in.Status == "in_progress" && !in.CanAdvance
	agent := cosTasksTeamMember{Name: "履约值班助手", Role: "巡检 · 起草提醒 · 催办 · 跟进核对", State: "处理中"}
	me := cosTasksTeamMember{Name: you, Role: "确认并推进", State: "待你确认"}
	switch {
	case closed:
		agent.State = "已完成"
		me.State, me.Role = "已完成", "已确认并推进"
	case waiting:
		me.State, me.Role = "已完成", "已确认并推进"
	}
	members := []cosTasksTeamMember{agent, me}
	seen := map[string]bool{"履约值班助手": true, you: true, "系统": true}
	add := func(m cosTasksTeamMember) {
		name := strings.TrimSpace(m.Name)
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		m.Name = name
		members = append(members, m)
	}
	// 负责人（来自 owner_account.display_name / owner 文本）。
	if owner := strings.TrimSpace(cosTasksOwnerLabel(in)); owner != "" && owner != "未指派" {
		state := "待命"
		switch {
		case closed:
			state = "已完成"
		case waiting:
			state = "跟进中"
		case in.Status == "in_progress" && in.CanAdvance:
			state = "待命（等你确认）"
		}
		add(cosTasksTeamMember{Name: owner, Role: "任务负责人", State: state})
	}
	// 当前步骤负责人（仅当步骤真实存在且 owner 字段非空）。
	if stepName, stepOwner := cosTasksCurrentStep(in); strings.TrimSpace(stepOwner) != "" {
		state := "待命"
		switch {
		case closed:
			state = "已完成"
		case waiting:
			state = "等平台核对"
		case in.Status == "in_progress" && in.CanAdvance:
			state = "当前步骤负责人"
		}
		add(cosTasksTeamMember{Name: stepOwner, Role: "当前步骤：" + orDash(stepName), State: state})
	}
	// 规则对接专家（现有规则动作映射；未知规则不补人）。
	for _, m := range cosTasksRuleRoster[cosPrimaryRuleCode(in.RuleID)] {
		state := "未涉及"
		switch {
		case closed:
			state = "已完成"
		case waiting:
			state = "已提醒"
		case in.Status == "in_progress" && in.CanAdvance:
			state = "待命"
		}
		add(cosTasksTeamMember{Name: m.Name, Role: m.Role, State: state})
	}
	sys := cosTasksTeamMember{Name: "系统", Role: "平台核对后完成", State: "等平台核对"}
	if closed {
		sys.State = "已完成"
	}
	members = append(members, sys)
	return members
}

// cosTasksEvidenceOf 折叠证据：原因/断点 + 步骤 + 规则口径 + 关闭条件 + 真实 History。
func cosTasksEvidenceOf(in cosBoardInstance) string {
	var lines []string
	if br := in.BreakInfo; br != nil {
		label := "原因"
		if r := strings.TrimSpace(br.Rule); r != "" {
			label = "原因"
		}
		lines = append(lines, label+"："+orDash(cosPlainText(strings.TrimSpace(cosHumanWorkbenchText(br.Reason)))))
	}
	if len(in.Steps) > 0 {
		lines = append(lines, "步骤：")
		for _, st := range in.Steps {
			mark := "·"
			if st.Key == in.CurrentStep {
				mark = "▶"
			}
			line := fmt.Sprintf("%s %s（%s）", mark, cosPlainText(cosHumanWorkbenchText(st.Name)), orDash(cosPlainText(strings.TrimSpace(cosHumanWorkbenchText(st.Owner)))))
			if h := strings.TrimSpace(cosHumanWorkbenchText(st.Hint)); h != "" {
				line += " — " + cosPlainText(h)
			}
			lines = append(lines, line)
		}
	} else {
		lines = append(lines, "步骤：—（还没有配置处理步骤）")
	}
	if hint := cosWorkRuleHint(in.RuleID); hint != "" {
		lines = append(lines, "处理建议："+cosPlainText(hint))
	}
	if ag := strings.TrimSpace(cosHumanWorkbenchText(in.AgentStateLabel)); ag != "" {
		lines = append(lines, "当前进度："+cosPlainText(ag))
	}
	closeText := strings.TrimSpace(cosHumanWorkbenchText(in.CloseReasonLabel))
	if closeText == "" {
		closeText = strings.TrimSpace(cosHumanWorkbenchText(in.CloseReason))
	}
	if closeText != "" {
		lines = append(lines, "结束原因："+cosPlainText(closeText))
	}
	if len(in.History) > 0 {
		lines = append(lines, "进展记录：")
		for _, h := range in.History {
			actor := strings.TrimSpace(h.Actor)
			if actor == "" {
				actor = "系统"
			}
			text := strings.TrimSpace(h.Action)
			if text == "" {
				text = strings.TrimSpace(h.Note)
			} else if note := strings.TrimSpace(h.Note); note != "" && note != text {
				text += "：" + note
			}
			if text == "" {
				text = "流程更新"
			}
			lines = append(lines, fmt.Sprintf("%s %s：%s", cosalertsTime(h.At), cosPlainText(actor), cosPlainText(text)))
		}
	} else {
		lines = append(lines, "进展记录：暂无")
	}
	return strings.Join(lines, "\n")
}

// ---- 视图 ----

func init() {
	cosIATasksDetailProviders["tasks"] = cosTasksDetailBand
}

// cosTasksOpenInstance 详情态打开的任务（按 openID 在已加载实例里找；找不到返回 nil）。
func cosTasksOpenInstance(st *cosTasksCenterState) *cosBoardInstance {
	if st == nil || strings.TrimSpace(st.openID) == "" || st.data == nil {
		return nil
	}
	for i := range st.data.Instances {
		if st.data.Instances[i].ID == st.openID {
			return &st.data.Instances[i]
		}
	}
	return nil
}

// cosTasksDetailBand 「全部任务 · 任务」详情态的标题带信息（cosIATasksContent 调用）：
// 列表态返回 false（外层画「全部任务 + 分段 tabs」）；详情态返回标题（单号/问题短名）、
// meta（规则 · 状态 · 负责人等真实字段）与返回（清详情态回列表）。
func cosTasksDetailBand() (cosIATaskDetail, bool) {
	st := cosTasksSt
	if st == nil || strings.TrimSpace(st.openID) == "" {
		return cosIATaskDetail{}, false
	}
	d := cosIATaskDetail{
		title: "任务详情",
		back: func() {
			if cur := cosTasksSt; cur != nil {
				cur.openID = ""
				cur.teamTab = "session"
			}
		},
	}
	if in := cosTasksOpenInstance(st); in != nil {
		if title := strings.TrimSpace(cosBoardSubject(*in)); title != "" {
			d.title = title
		} else if title := strings.TrimSpace(cosTasksTitle(*in)); title != "" {
			d.title = title
		}
		parts := make([]string, 0, 4)
		if rule := strings.TrimSpace(in.RuleID); rule != "" {
			parts = append(parts, rule)
		}
		if lbl := cosTasksStatusLabel(*in); lbl != "" {
			parts = append(parts, lbl)
		}
		if owner := cosTasksOwnerLabel(*in); owner != "" {
			parts = append(parts, "负责人 "+owner)
		}
		d.meta = strings.Join(parts, " · ")
	}
	return d, true
}

// cosTasksCenterContent 「全部任务」的「任务」页签：列表态（工具条/紧凑筛选/通栏列表）
// 或详情态（Scroll + Padding(12,24) 承载既有 cosTasksDetail；外层标题带由
// cosIATasksContent 画）。
func (a *App) cosTasksCenterContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s == nil || s.client == nil {
		cosEmptyLine(c, p, "未登录或会话已失效")
		return
	}
	st := cosTasksGet()
	a.cosTasksSyncIdentity(st, s)
	uid, email, role, roleLabel, platform := s.client.myIdentity()
	ui.Column(c.Key("cos-tasks-center")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		if strings.TrimSpace(st.openID) != "" {
			cur, _ := s.client.tenantInfo()
			if cosTasksNeedsFetch(st, cur) {
				a.cosTasksFetch(s)
			}
			a.cosTasksDetailPage(c, s, p, st)
			return
		}
		// 列表态：工具条与筛选行先渲染（交互当帧改筛选），随后立刻判断是否重拉。
		a.cosTasksToolbar(c, s, p, st)
		a.cosTasksFilterBar(c, s, p, st, role, roleLabel, platform)
		cur, _ := s.client.tenantInfo()
		if cosTasksNeedsFetch(st, cur) {
			a.cosTasksFetch(s)
		}
		// 列表态每 60s 自动重拉一次：后台巡检/值班 Agent 可能已自动建/关流程，
		// 不能让页面一直停在旧快照；详情态不自动刷，避免冲掉正在填写的推进/催办内容。
		if strings.TrimSpace(st.openID) == "" && st.data != nil && !st.fetching && !st.loading &&
			st.fetchedSig == cosTasksSig(st) && !st.fetchedAt.IsZero() {
			const cosTasksAutoRefresh = 60 * time.Second
			if age := time.Since(st.fetchedAt); age >= cosTasksAutoRefresh {
				a.cosTasksFetch(s)
			} else {
				c.After(cosTasksAutoRefresh - age)
			}
		}
		if st.err != "" {
			a.cosTasksError(c, s, p, st)
			return
		}
		if st.data == nil {
			cosLoadingLine(c, p)
			return
		}
		list := cosTasksFiltered(st.data.Instances, st, role, roleLabel, platform, uid, email)
		a.cosTasksListPanel(c, s, p, st, list)
	})
}

// cosTasksToolbar 统一工具栏带（Orca RailPageToolbar）：左=状态下划线视图（全部/进行中/
// 已关闭/已替代，真实 st.status），右=搜索输入（真实绑定 st.q）+ 刷新。
func (a *App) cosTasksToolbar(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTasksCenterState) {
	cosOrcaToolbar(c, p, func() {
		for _, opt := range cosTasksStatusOpts {
			opt := opt
			cosOrcaViewTab(c, s, p, "tasks-status-"+opt.Key, opt.Label,
				strings.TrimSpace(st.status) == opt.Key, func() {
					if strings.TrimSpace(st.status) != opt.Key {
						st.status = opt.Key
					}
				})
		}
	}, func() {
		ui.TextInput(c.Key(s.key("tasks-search")), &st.q).Width(240).Height(28).Radius(6).
			Border(1, p.Input).Background(p.Background).Padding(0, 8).
			Placeholder("搜单号 / 对象 / 流程 / 负责人")
		if mgBtn(c.Key(s.key("tasks-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).
			Shrink(0).Clicked() {
			a.cosTasksFetch(s)
		}
	})
}

// cosTasksFilterBar 紧凑筛选行（工具条下方）：规则 chips + 范围（全部/我的）+ 口径说明。
func (a *App) cosTasksFilterBar(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTasksCenterState,
	role, roleLabel string, platform bool) {
	ui.Column(c).FillWidth().Shrink(0).Padding(6, 24, 6, 24).Gap(4).Children(func() {
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(4).Children(func() {
			ui.Text(c, "规则").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			rules := cosTasksRuleChips(st, role, roleLabel, platform)
			cosOrcaChip(c, s, p, "tasks-rule-all", "全部规则", strings.TrimSpace(st.rule) == "", func() {
				if strings.TrimSpace(st.rule) != "" {
					st.rule = ""
					cosTasksSyncBoardRuleFromTask(st)
				}
			})
			for _, r := range rules {
				r := r
				cosOrcaChip(c, s, p, "tasks-rule-"+r, r, strings.TrimSpace(st.rule) == r, func() {
					if strings.TrimSpace(st.rule) != r {
						st.rule = r
						cosTasksSyncBoardRuleFromTask(st)
					}
				})
			}
			ui.Box(c).Width(8).Shrink(0)
			ui.Text(c, "范围").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			cosOrcaChip(c, s, p, "tasks-scope-all", "全部", !st.mine, func() {
				if st.mine {
					st.mine = false
				}
			})
			cosOrcaChip(c, s, p, "tasks-scope-mine", "我的", st.mine, func() {
				if !st.mine {
					st.mine = true
				}
			})
		})
		cosLocalFilterNote(c, p, "说明：系统会自动建立流程、提醒跟进并核对平台结果；需要你确认的步骤不会由系统代替。进行中包括待你确认和系统跟进中；已结束或已替代以流程状态为准，能否结束只看平台核对结果。")
	})
}

// cosTasksError 错误块（列表态/详情态共用）：真实错误 + 重试。
func (a *App) cosTasksError(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTasksCenterState) {
	ui.Column(c).FillWidth().Shrink(0).Padding(12, 24).Children(func() {
		cosErrLine(c, p, st.err)
		ui.Row(c).FillWidth().Padding(0, 8, 0, 0).Children(func() {
			if mgBtn(c.Key(s.key("tasks-retry")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "重试"}).
				Shrink(0).Clicked() {
				a.cosTasksFetch(s)
			}
		})
	})
}

// cosTasksDetailPage 详情态内容：外层标题带已由 cosIATasksContent 画（← 全部任务 + 标题 +
// meta）；这里只用 Scroll + Padding(12,24) 承载既有 cosTasksDetail（无右栏/卡片边框）。
func (a *App) cosTasksDetailPage(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTasksCenterState) {
	if st.err != "" {
		a.cosTasksError(c, s, p, st)
		return
	}
	if st.data == nil {
		cosLoadingLine(c, p)
		return
	}
	in := cosTasksOpenInstance(st)
	if in == nil {
		ui.Column(c).FillWidth().Padding(12, 24).Children(func() {
			ui.Text(c, "该任务已不在当前已加载列表里（可能已变更或被筛掉），请返回列表查看最新数据。").
				FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		})
		return
	}
	ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(12, 24).Selectable().Children(func() {
			a.cosTasksDetail(c, s, p, st, *in, time.Now())
		})
	})
}

// cosTasksSyncBoardRuleFromTask 任务中心切规则时同步到流程看板的规则筛选（旧看板复用同一规则过滤）。
func cosTasksSyncBoardRuleFromTask(st *cosTasksCenterState) {
	if st == nil {
		return
	}
	cb := cosboardGetState()
	r := strings.TrimSpace(st.rule)
	if strings.TrimSpace(cb.rule) == r {
		return
	}
	cb.rule = r
	cb.data = nil
	cb.err = ""
	cb.loaded = 0
	cb.fetchedSig = ""
}

// cosTasksAdoptBoardRule 进入全部任务分区/切回任务页签时，采纳流程看板的规则过滤
// （cosboardOpenRule 深链 / 财务日报「看 R2 任务」等入口仍生效）。
func cosTasksAdoptBoardRule() {
	cb := cosboardSt
	if cb == nil {
		return
	}
	st := cosTasksGet()
	r := strings.TrimSpace(cb.rule)
	if strings.TrimSpace(st.rule) == r {
		return
	}
	st.rule = r
	st.data = nil
	st.err = ""
	st.loaded, st.nextOff = 0, 0
	st.fetchedSig = ""
	st.moreBusy, st.moreErr, st.moreDone = false, "", false
}

// cosTasksPushRuleToBoard 切到「流程看板」页签前，把任务中心的规则筛选同步给看板。
func cosTasksPushRuleToBoard() {
	st := cosTasksSt
	if st == nil {
		return
	}
	cb := cosboardGetState()
	r := strings.TrimSpace(st.rule)
	if strings.TrimSpace(cb.rule) == r {
		return
	}
	cb.rule = r
	cb.data = nil
	cb.err = ""
	cb.loaded = 0
	cb.fetchedSig = ""
}

// cosTasksStatusTone 列表状态 pill 语义色（浅色/深色都走 cosOrcaTone）。
func cosTasksStatusTone(label string) string {
	switch label {
	case "待你处理":
		return "red"
	case "跟进中":
		return "amber"
	case "已核对完成":
		return "green"
	}
	return "default"
}

// cosTasksRowParams 列表「账龄 · 参数」列的参数摘要：只取真实 chips，去掉已在相邻列
// 展示的客户/业务日/状态/账龄/阈值，避免同一条任务在同一行重复多遍。
func cosTasksRowParams(in cosBoardInstance, now time.Time) string {
	chips := cosTasksChipsOf(in, now)
	parts := make([]string, 0, len(chips))
	for _, ch := range chips {
		switch strings.TrimSpace(ch.Label) {
		case "客户", "业务日", "状态", "账龄", "阈值":
			continue
		}
		if v := strings.TrimSpace(ch.Label + " " + ch.Value); v != "" {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, " · ")
}

type cosTasksRowGroup struct {
	Label string
	Items []cosBoardInstance
}

// cosTasksGroupRows 按 Orca BotItemsList 的分组口径，把当前筛选结果按展示状态分组：
// 待你处理 → Agent 跟进中 → 已回读闭单 → 已关闭 → 已替代；未知标签按出现顺序放最后。
// 组内保持传入顺序（后端/筛选后的顺序），不重排不丢行。
func cosTasksGroupRows(list []cosBoardInstance) []cosTasksRowGroup {
	by := make(map[string][]cosBoardInstance, 5)
	for _, in := range list {
		lbl := cosTasksStatusLabel(in)
		by[lbl] = append(by[lbl], in)
	}
	out := make([]cosTasksRowGroup, 0, len(by))
	used := make(map[string]bool, len(by))
	for _, lbl := range []string{"待你处理", "跟进中", "已核对完成", "已关闭", "已替代"} {
		if items := by[lbl]; len(items) > 0 {
			out = append(out, cosTasksRowGroup{Label: lbl, Items: items})
			used[lbl] = true
		}
	}
	for _, in := range list {
		lbl := cosTasksStatusLabel(in)
		if used[lbl] {
			continue
		}
		used[lbl] = true
		if items := by[lbl]; len(items) > 0 {
			out = append(out, cosTasksRowGroup{Label: lbl, Items: items})
		}
	}
	return out
}

// cosTasksFoldKey 是列表「同类多条」的折叠键：按可见的任务类型字段聚合
// （状态、规则、标题、账龄、下一步），跨单号/客户合并，默认不逐单刷屏；
// 隐藏的实例差异（单号/客户/参数/记录数/负责人/步骤）不参与，展开后子行再显示。
func cosTasksFoldKey(in cosBoardInstance, now time.Time) string {
	rule := strings.TrimSpace(in.RuleID)
	if rule == "" {
		rule = "流程"
	}
	return strings.Join([]string{
		cosTasksStatusLabel(in),
		rule,
		cosTasksRowTitle(rule, in),
		strings.TrimSpace(cosBoardAgeText(cosBoardAgeDays(in, now))),
		strings.TrimSpace(cosTasksNextText(in)),
	}, "\x1f")
}

type cosTasksFoldGroup struct {
	Key   string
	Items []cosBoardInstance
}

// cosTasksFoldGroups 保持输入顺序，把折叠键相同的任务汇聚成一组（首条决定组位置）。
// 单条也成组（Items 长度 1），调用方照常渲染为直接可点的行。
func cosTasksFoldGroups(list []cosBoardInstance, now time.Time) []cosTasksFoldGroup {
	out := make([]cosTasksFoldGroup, 0, len(list))
	idx := make(map[string]int, len(list))
	for _, in := range list {
		k := cosTasksFoldKey(in, now)
		if i, ok := idx[k]; ok {
			out[i].Items = append(out[i].Items, in)
			continue
		}
		idx[k] = len(out)
		out = append(out, cosTasksFoldGroup{Key: k, Items: []cosBoardInstance{in}})
	}
	return out
}

// cosTasksFoldMeta 折叠头的第二行：多个单号只报数量，不拿首条单号冒充全部；
// 同组只有一个单号（同单多条实例）时显示该单号；再接共同的下一步。
func cosTasksFoldMeta(fg cosTasksFoldGroup) string {
	if len(fg.Items) == 0 {
		return ""
	}
	seen := make(map[string]bool, len(fg.Items))
	for _, in := range fg.Items {
		if subj := strings.TrimSpace(cosTasksSubject(in)); subj != "" {
			seen[subj] = true
		}
	}
	parts := make([]string, 0, 2)
	if len(seen) == 1 {
		for subj := range seen {
			parts = append(parts, subj)
		}
	} else if len(seen) > 1 {
		parts = append(parts, fmt.Sprintf("%d 个单号", len(seen)))
	}
	if next := strings.TrimSpace(cosTasksNextText(fg.Items[0])); next != "" {
		parts = append(parts, next)
	}
	return strings.Join(parts, " · ")
}

// cosTasksFoldLabel 折叠头的读屏/测试标签；与可见的标题/条数/下一步/账龄一致，
// 不含被折叠掉的具体单号，避免读屏误以为这行只代表首条任务。
func cosTasksFoldLabel(fg cosTasksFoldGroup, now time.Time) string {
	if len(fg.Items) == 0 {
		return ""
	}
	in := fg.Items[0]
	rule := strings.TrimSpace(in.RuleID)
	if rule == "" {
		rule = "流程"
	}
	parts := []string{cosTasksRowTitle(rule, in), fmt.Sprintf("%d 条", len(fg.Items))}
	if next := strings.TrimSpace(cosTasksNextText(in)); next != "" {
		parts = append(parts, next)
	}
	if age := strings.TrimSpace(cosBoardAgeText(cosBoardAgeDays(in, now))); age != "" {
		parts = append(parts, age)
	}
	return strings.Join(parts, " · ")
}

// cosTasksListPanel 通栏列表：真实计数提示带 + 表头 + 行（hairline）+ 加载更多。
func (a *App) cosTasksListPanel(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTasksCenterState, list []cosBoardInstance) {
	total := cosTasksTotal(st)
	countText := fmt.Sprintf("已加载 %d / 共 %d 条 · 当前可见 %d 条", st.loaded, total, len(list))
	if total > 0 && st.loaded >= total && !st.moreDone {
		countText += " · 已全部加载"
	}
	if st.moreDone && st.loaded < total {
		countText += " · 服务端未返回更多"
	}
	if st.mine {
		countText += " · 范围：我的"
	}
	cosOrcaNotice(c, p, countText)
	if st.mine && len(list) < len(st.data.Instances) {
		cosOrcaNotice(c, p, "「我的」只显示负责人绑定为你当前登录账号的任务；没有绑定负责人的不算在内。")
	}
	if len(list) == 0 {
		ui.Column(c).FillWidth().Padding(4, 24, 4, 24).Children(func() {
			if st.mine {
				cosEmptyLine(c, p, "当前筛选下没有分给你的任务（可关掉「我的」看全部，或调整规则/状态/搜索）")
			} else {
				cosEmptyLine(c, p, "没有符合条件的订单任务（调整规则 / 状态 / 搜索 / 范围筛选）")
			}
		})
		return
	}
	now := time.Now()
	foldCount := 0
	for _, g := range cosTasksGroupRows(list) {
		for _, fg := range cosTasksFoldGroups(g.Items, now) {
			if len(fg.Items) > 1 {
				foldCount++
			}
		}
	}
	if foldCount > 0 {
		cosOrcaNotice(c, p, "同类任务已合并显示：点带「▸ N 条」的行展开；点单行看详情。")
	}
	ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(2, 16, 12, 16).Children(func() {
			// Orca BotItemsList：按状态分组，组头 28px/12px semibold muted + 计数；组内为
			// BotItemRow 式行（状态图标 + muted 编号列 + 13px 标题 + 右侧 12px 账龄 + 两行 meta）。
			for gi, g := range cosTasksGroupRows(list) {
				if gi > 0 {
					ui.Box(c).Height(6)
				}
				ui.Row(c).FillWidth().Height(28).Padding(0, 8).AlignItems(ui.Center).Gap(5).Children(func() {
					ui.Text(c, g.Label).FontSize(cosTextMeta).FontWeight(600).
						TextColor(p.MutedForeground.Alpha(0.8)).Shrink(0).MaxLines(1)
					ui.Text(c, fmt.Sprintf("%d", len(g.Items))).FontSize(cosTextMeta).
						TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
				})
				for _, fg := range cosTasksFoldGroups(g.Items, now) {
					if len(fg.Items) == 1 {
						a.cosTasksRow(c, s, p, st, fg.Items[0], now)
						continue
					}
					open := st.tasksFoldOpen[fg.Key]
					a.cosTasksFoldRow(c, s, p, st, fg, now, open)
					if !open {
						continue
					}
					for i := range fg.Items {
						// 子行名带序号，供读屏/测试区分同一组的实例；点开仍是该实例详情。
						label := fmt.Sprintf("%s 同类第 %d 条", cosTasksSubject(fg.Items[i]), i+1)
						a.cosTasksRowDetail(c, s, p, st, fg.Items[i], now, label)
					}
				}
			}
			if total > st.loaded && !st.moreDone {
				lbl := fmt.Sprintf("加载更多（已加载 %d / 共 %d）", st.loaded, total)
				if st.moreBusy {
					lbl = "加载中…"
				}
				ui.Row(c).FillWidth().Padding(10, 8, 10, 8).Children(func() {
					if mgBtn(c.Key(s.key("tasks-more")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: lbl, Disabled: st.moreBusy}).
						Shrink(0).Clicked() && !st.moreBusy {
						a.cosTasksLoadMore(s)
					}
				})
			}
			if st.moreErr != "" {
				ui.Column(c).Padding(0, 8, 10, 8).Children(func() {
					cosHumanErrorBlock(c, p, "tasks-more-err", st.moreErr)
				})
			}
		})
	})
}

// Orca BotItemStatusIcon 对齐：待你处理=橙点、Agent 跟进中=黄半环、已回读=圆勾、
// 已关闭=灰圆勾、已替代=灰斜线；10–11px 图标放进 16px 槽，和 13px 标题同一行。
var (
	cosTasksGlyphWorking = lucideStroke(`<circle cx="12" cy="12" r="10"/><path d="M12 4.4a7.6 7.6 0 0 1 0 15.2z" fill="currentColor" stroke="none"/>`, "4.8")
	cosTasksGlyphWaiting = lucideStroke(`<circle cx="12" cy="12" r="10"/><path d="M4.4 12a7.6 7.6 0 0 0 15.2 0z" fill="currentColor" stroke="none"/>`, "4.8")
	cosTasksGlyphCheck   = lucideStroke(`<circle cx="12" cy="12" r="10"/><path d="m9 12 2 2 4-4"/>`, "4.2")
	cosTasksGlyphSlash   = lucideStroke(`<circle cx="12" cy="12" r="10"/><line x1="9" x2="15" y1="15" y2="9"/>`, "4.2")
)

// cosTasksStatusGlyph 按 Orca BotItemStatusIcon 的状态语义画左侧状态图标。
func cosTasksStatusGlyph(c *ui.Context, p *theme.Palette, label string) {
	switch label {
	case "待你处理":
		ui.Box(c).Width(10).Height(10).Radius(5).Background(cosWBOrangeInk(p)).Shrink(0)
	case "跟进中":
		ui.Icon(c, cosTasksGlyphWorking).Size(11, 11).TextColor(cvIndAmber(p)).Shrink(0)
	case "已核对完成":
		ui.Icon(c, cosTasksGlyphCheck).Size(11, 11).TextColor(cosIndGreen(p)).Shrink(0)
	case "已关闭":
		ui.Icon(c, cosTasksGlyphCheck).Size(11, 11).TextColor(p.MutedForeground).Shrink(0)
	case "已替代":
		ui.Icon(c, cosTasksGlyphSlash).Size(11, 11).TextColor(p.MutedForeground).Shrink(0)
	default:
		ui.Icon(c, cosTasksGlyphSlash).Size(11, 11).TextColor(p.MutedForeground).Shrink(0)
	}
}

// cosTasksRowTitle 行标题：左侧 muted 列已经显示规则号，任务名若以「R10 」这种规则前缀开头，
// 去掉重复前缀（仅在规则号后跟空白/冒号时剥离，避免 R1 误伤 R10）；其余标题原样显示。
func cosTasksRowTitle(rule string, in cosBoardInstance) string {
	title := cosTasksTitle(in)
	rule = strings.TrimSpace(rule)
	if rule == "" || rule == "流程" || title == rule || !strings.HasPrefix(title, rule) {
		return title
	}
	rest := title[len(rule):]
	if rest == "" || !(strings.HasPrefix(rest, " ") || strings.HasPrefix(rest, "　") ||
		strings.HasPrefix(rest, "：") || strings.HasPrefix(rest, ":")) {
		return title
	}
	if trimmed := strings.TrimSpace(strings.TrimLeft(rest, " 　：:")); trimmed != "" {
		return trimmed
	}
	return title
}

// cosTasksCompactMeta 列表默认两行版的第二行：单号 · 客户 · 下一步。
// 商品/业务日/阈值/参数/记录数/负责人/当前步骤不进默认列表，避免密密麻麻；
// 它们仍在详情页和折叠组展开后的子行里，信息不丢。
func cosTasksCompactMeta(in cosBoardInstance) string {
	parts := make([]string, 0, 3)
	if subj := strings.TrimSpace(cosTasksSubject(in)); subj != "" {
		parts = append(parts, subj)
	}
	if in.Order != nil {
		if v := strings.TrimSpace(in.Order.Customer); v != "" {
			parts = append(parts, "客户 "+v)
		}
	}
	if next := strings.TrimSpace(cosTasksNextText(in)); next != "" {
		parts = append(parts, next)
	}
	return strings.Join(parts, " · ")
}

// cosTasksRow 默认两行行（Orca BotItemRow 精简）：状态图标 + 编号 + 13px 标题 + 右侧账龄，
// 第二行只留「单号 · 客户 · 下一步」。整行可点进入详情页。
func (a *App) cosTasksRow(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTasksCenterState,
	in cosBoardInstance, now time.Time) {
	a.cosTasksRowLayout(c, s, p, st, in, now, cosTasksSubject(in), false)
}

// cosTasksRowDetail 折叠组展开后的子行：保留完整两行 meta（含商品/业务日/阈值/参数/
// 记录数/负责人/当前步骤），用来区分同组里参数不同的实例；点开仍是该实例详情。
func (a *App) cosTasksRowDetail(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTasksCenterState,
	in cosBoardInstance, now time.Time, label string) {
	a.cosTasksRowLayout(c, s, p, st, in, now, label, true)
}

// cosTasksFoldRow 「同类多条」折叠头：显示首条标题/精简 meta + 「▸ N 条 / ▾ N 条」。
// 点整行只展开/收起，不进入详情；默认折叠，状态分组计数仍是真实条数。
func (a *App) cosTasksFoldRow(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTasksCenterState,
	fg cosTasksFoldGroup, now time.Time, open bool) {
	in := fg.Items[0]
	rule := strings.TrimSpace(in.RuleID)
	if rule == "" {
		rule = "流程"
	}
	statusLabel := cosTasksStatusLabel(in)
	chevron := "▸"
	if open {
		chevron = "▾"
	}
	b := ui.ButtonBase(c.Key(s.key("tasks-fold-"+fg.Key))).FillWidth().Shrink(0).Radius(4).
		MinHeight(cosTableRowH()).Padding(cosTablePadY(), 8).Margin(0, 0, 1, 0).AlignItems(ui.Start).Label(cosTasksFoldLabel(fg, now))
	if b.Hovered() {
		b.Background(rowHover(p))
	}
	b.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(8).Children(func() {
			ui.Row(c).Width(16).Height(20).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				cosTasksStatusGlyph(c, p, statusLabel)
			})
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Text(c, rule).Width(30).Shrink(0).FontSize(cosTextRow).TextColor(p.MutedForeground).
						MaxLines(1)
					ui.Text(c, cosTasksRowTitle(rule, in)).FontSize(cosTextRow).TextColor(p.Foreground).
						Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
					ui.Text(c, fmt.Sprintf("%s %d 条", chevron, len(fg.Items))).Shrink(0).
						FontSize(cosTextMeta).TextColor(p.Primary).MaxLines(1)
					ui.Text(c, strings.TrimSpace(cosBoardAgeText(cosBoardAgeDays(in, now)))).Shrink(0).
						FontSize(cosTextMeta).TextColor(p.MutedForeground).MaxLines(1)
				})
				ui.Text(c, cosTasksFoldMeta(fg)).FontSize(cosTextMeta).TextColor(p.MutedForeground).
					MaxLines(1).Ellipsis("…").Margin(2, 0, 0, 0)
			})
		})
	})
	if b.Clicked() {
		if st.tasksFoldOpen == nil {
			st.tasksFoldOpen = map[string]bool{}
		}
		if open {
			delete(st.tasksFoldOpen, fg.Key)
		} else {
			st.tasksFoldOpen[fg.Key] = true
		}
	}
}

func (a *App) cosTasksRowLayout(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTasksCenterState,
	in cosBoardInstance, now time.Time, label string, detail bool) {
	rule := strings.TrimSpace(in.RuleID)
	if rule == "" {
		rule = "流程"
	}
	statusLabel := cosTasksStatusLabel(in)
	b := ui.ButtonBase(c.Key(s.key("tasks-row-"+in.ID))).FillWidth().Shrink(0).Radius(4).
		MinHeight(cosTableRowH()).Padding(cosTablePadY(), 8).Margin(0, 0, 1, 0).AlignItems(ui.Start).Label(label)
	if b.Hovered() {
		b.Background(rowHover(p))
	}
	b.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(8).Children(func() {
			// 状态槽：固定 16px 宽、20px 高，与 13px 标题首行对齐（Orca BotItemRow）。
			ui.Row(c).Width(16).Height(20).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				cosTasksStatusGlyph(c, p, statusLabel)
			})
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					// Orca 的 muted 编号列：这里用规则号；固定宽度让所有标题从同一列开始。
					ui.Text(c, rule).Width(30).Shrink(0).FontSize(cosTextRow).TextColor(p.MutedForeground).
						MaxLines(1)
					ui.Text(c, cosTasksRowTitle(rule, in)).FontSize(cosTextRow).TextColor(p.Foreground).
						Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
					ui.Text(c, strings.TrimSpace(cosBoardAgeText(cosBoardAgeDays(in, now)))).Shrink(0).
						FontSize(cosTextMeta).TextColor(p.MutedForeground).MaxLines(1)
				})
				if !detail {
					// 默认两行版：第二行只留「单号 · 客户 · 下一步」。
					if meta := cosTasksCompactMeta(in); meta != "" {
						ui.Text(c, meta).FontSize(cosTextMeta).TextColor(p.MutedForeground).
							MaxLines(1).Ellipsis("…").Margin(2, 0, 0, 0)
					}
					return
				}
				// 展开子行：身份 + 客户/商品 + 业务日/阈值 + 真实参数（区分同组实例用）。
				meta2 := make([]string, 0, 6)
				if subj := strings.TrimSpace(cosTasksSubject(in)); subj != "" {
					meta2 = append(meta2, subj)
				}
				if in.Order != nil {
					if v := strings.TrimSpace(in.Order.Customer); v != "" {
						meta2 = append(meta2, "客户 "+v)
					}
					if v := strings.TrimSpace(in.Order.Goods); v != "" {
						meta2 = append(meta2, "商品 "+v)
					}
					if v := strings.TrimSpace(in.Order.BusinessDate); v != "" {
						meta2 = append(meta2, "业务日 "+v)
					}
				}
				if in.ThresholdDays != nil && *in.ThresholdDays > 0 {
					meta2 = append(meta2, fmt.Sprintf("阈值 %d 天", *in.ThresholdDays))
				}
				if params := strings.TrimSpace(cosTasksRowParams(in, now)); params != "" {
					meta2 = append(meta2, params)
				}
				if note := strings.TrimSpace(cosTasksRowNote(in)); note != "" {
					meta2 = append(meta2, note)
				}
				if len(meta2) > 0 {
					ui.Text(c, strings.Join(meta2, " · ")).FontSize(cosTextMeta).TextColor(p.MutedForeground).
						MaxLines(1).Ellipsis("…").Margin(2, 0, 0, 0)
				}
				// 第三行：下一步 + 负责人 + 当前步骤（与详情页同一套真值函数）。
				meta3 := make([]string, 0, 3)
				if next := strings.TrimSpace(cosTasksNextText(in)); next != "" {
					meta3 = append(meta3, next)
				}
				owner := "负责人：" + cosTasksOwnerLabel(in)
				if step, stepOwner := cosTasksCurrentStep(in); step != "" {
					owner += " · 当前：" + step
					if strings.TrimSpace(stepOwner) != "" {
						owner += "（等 " + stepOwner + "）"
					}
				}
				meta3 = append(meta3, owner)
				ui.Text(c, strings.Join(meta3, " · ")).FontSize(cosTextMeta).TextColor(p.MutedForeground).
					MaxLines(1).Ellipsis("…").Margin(1, 0, 0, 0)
			})
		})
	})
	if b.Clicked() {
		st.openID = in.ID
		st.teamTab = "session"
	}
}

// cosTasksDetail 右详情：单号 + 问题 + 状态 → 参数 chips → 下一步/谁做 → 真实按钮 →
// 折叠证据 → 智能体团队（会话/开始/团队）。
func (a *App) cosTasksDetail(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTasksCenterState,
	in cosBoardInstance, now time.Time) {
	canOperate := s.client != nil && s.client.cosCanOperate()
	statusLabel := cosTasksStatusLabel(in)
	rule := strings.TrimSpace(in.RuleID)
	if rule == "" {
		rule = "流程"
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		g2Badge(c, rule, p.Primary, ui.Color{}, p.Border)
		ui.Text(c, cosTasksTitle(in)).FontSize(textBody).FontWeight(700).TextColor(p.Foreground).
			Grow(1).MinWidth(0).MaxLines(2).Wrap()
		g2Badge(c, statusLabel, cosTasksStatusInk(p, statusLabel), ui.Color{}, p.Border)
	})
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		ui.Text(c, "单号 "+cosTasksSubject(in)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
			Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
	})
	if note := cosTasksRowNote(in); note != "" {
		ui.Text(c, note).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
	}
	sub := make([]string, 0, 4)
	if in.Order != nil {
		for _, v := range []string{in.Order.Customer, in.Order.Goods, in.Order.BusinessDate} {
			if x := strings.TrimSpace(v); x != "" {
				sub = append(sub, x)
			}
		}
	}
	if len(sub) > 0 {
		ui.Text(c, strings.Join(sub, " · ")).FontSize(textXs).TextColor(p.MutedForeground).
			Margin(2, 0, 0, 0).Wrap()
	}
	cosIssueParamChips(c, p, cosTasksChipsOf(in, now))
	a.cosTasksNextBox(c, s, p, st, in, now, canOperate)
	// 真实写按钮：推进（可推进且可操作）+ 催办（进行中且可操作）。
	if in.Status == "in_progress" && in.CanAdvance && canOperate {
		a.cosTasksAdvanceBox(c, s, p, st, in)
	}
	if in.Status == "in_progress" && canOperate {
		a.cosTasksMentionBox(c, s, p, st, in)
	}
	ui.Row(c).FillWidth().Margin(8, 0, 0, 0).AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
		ui.Button(c.Key(s.key("tasks-copy-"+in.ID)), "复制单号").Shrink(0).OnClick(func() {
			c.WriteClipboard(cosTasksSubject(in))
			s.note = "已复制单号 " + cosTasksSubject(in)
		})
		ui.Button(c.Key(s.key("tasks-go-board-"+in.ID)), "去流程看板").Shrink(0).OnClick(func() {
			cosTasksPushRuleToBoard()
			cosIAGetState().tasksTab = "board"
		})
	})
	// 折叠证据（默认收起）。
	evOpen := st.evidenceOpen[in.ID]
	evLabel := "查看原因、步骤、卡点与记录"
	if evOpen {
		evLabel = "收起原因、步骤、卡点与记录"
	}
	evBtn := ui.ButtonBase(c.Key(s.key("tasks-ev-"+in.ID))).Shrink(0).Margin(8, 0, 0, 0).Label(evLabel)
	evBtn.Children(func() {
		ui.Text(c, evLabel).FontSize(textXs).TextColor(p.MutedForeground)
	})
	if evBtn.Clicked() {
		st.evidenceOpen[in.ID] = !evOpen
		evOpen = !evOpen
	}
	if evOpen {
		ui.Text(c, cosTasksEvidenceOf(in)).FontSize(textXs).TextColor(p.MutedForeground).
			Margin(4, 0, 0, 0).Padding(8).Radius(radiusXs).
			Background(p.Muted.Alpha(0.35)).Wrap()
	}
	// 智能体团队三 tab。
	a.cosTasksTeamTabs(c, s, p, st, in, canOperate)
}

// cosTasksNextBox 下一步/谁做/负责人/账龄/规则动作。
func (a *App) cosTasksNextBox(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTasksCenterState,
	in cosBoardInstance, now time.Time, canOperate bool) {
	step, stepOwner := cosTasksCurrentStep(in)
	ui.Column(c).FillWidth().Padding(8, 10).Radius(radiusSm).Margin(8, 0, 0, 0).
		Border(1, p.Border.Alpha(0.7)).Background(p.Muted.Alpha(0.25)).Children(func() {
		roleLabel := roleLabelOf(s)
		switch strings.TrimSpace(in.Status) {
		case "in_progress":
			if in.CanAdvance {
				lbl := strings.TrimSpace(cosHumanWorkbenchText(in.AdvanceLabel))
				if lbl == "" {
					lbl = "确认当前步骤并推进"
				}
				if canOperate {
					who := "你"
					if roleLabel != "" {
						who = roleLabel + "（你）"
					}
					ui.Text(c, "下一步 · "+who).FontSize(textXs).FontWeight(600).TextColor(p.Foreground)
					ui.Text(c, lbl).FontSize(textSm).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
				} else {
					ui.Text(c, "下一步 · 待有操作权限的负责人").FontSize(textXs).FontWeight(600).TextColor(p.Foreground)
					ui.Text(c, lbl+"（当前账号仅可查看）").FontSize(textSm).TextColor(p.MutedForeground).
						Margin(2, 0, 0, 0).Wrap()
				}
			} else {
				if step == "" {
					step = "平台核对"
				}
				line := "跟进中 · 等「" + cosPlainText(step) + "」核对"
				if strings.TrimSpace(stepOwner) != "" {
					line += "（等 " + stepOwner + "）"
				}
				ui.Text(c, line).FontSize(textSm).TextColor(p.Foreground).Wrap()
			}
		case "closed":
			title := "已关闭"
			if cosTasksReadbackClosed(in) {
				title = "已核对完成"
			}
			if ts := strings.TrimSpace(in.ClosedAt); ts != "" {
				title += " · " + cosalertsTime(ts)
			}
			ui.Text(c, title).FontSize(textXs).FontWeight(600).TextColor(p.Foreground)
			reason := strings.TrimSpace(cosHumanWorkbenchText(in.CloseReasonLabel))
			if reason == "" {
				reason = strings.TrimSpace(cosHumanWorkbenchText(in.CloseReason))
			}
			if reason != "" {
				ui.Text(c, cosPlainText(reason)).FontSize(textSm).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
			} else {
				ui.Text(c, "未记录结束原因").FontSize(textXs).TextColor(p.MutedForeground).
					Margin(2, 0, 0, 0).Wrap()
			}
			ui.Text(c, "平台核对符合条件后会自动结束，不需要再手动点完成。").FontSize(textXs).TextColor(p.MutedForeground).
				Margin(2, 0, 0, 0).Wrap()
		case "superseded":
			ui.Text(c, "已替代").FontSize(textXs).FontWeight(600).TextColor(p.Foreground)
			reason := strings.TrimSpace(cosHumanWorkbenchText(in.CloseReasonLabel))
			if reason == "" {
				reason = strings.TrimSpace(cosHumanWorkbenchText(in.CloseReason))
			}
			if reason != "" {
				ui.Text(c, cosPlainText(reason)).FontSize(textSm).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
			} else {
				ui.Text(c, "未记录替代原因").FontSize(textXs).TextColor(p.MutedForeground).
					Margin(2, 0, 0, 0).Wrap()
			}
		default:
			ui.Text(c, "状态："+cosTasksStatusLabel(in)).FontSize(textSm).TextColor(p.Foreground).Wrap()
		}
		owner := cosTasksOwnerLabel(in)
		ui.Text(c, "负责人："+owner).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
		ageText := cosBoardAgeText(cosBoardAgeDays(in, now))
		if th := in.ThresholdDays; th != nil && *th > 0 {
			ageText += fmt.Sprintf(" · 阈值 %d 天", *th)
		}
		ui.Text(c, ageText).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).MaxLines(1)
		if hint := cosWorkRuleHint(in.RuleID); hint != "" {
			ui.Text(c, "处理建议："+cosPlainText(hint)).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).Wrap()
		}
	})
}

// cosTasksAdvanceBox 可推进步的小表单（等价复用看板的安全逻辑）：备注（可空）→
// 「确认并推进」→ 第二步说明后果（进入下一步，由 runner 回读自动关单）→「确认推进」POST。
func (a *App) cosTasksAdvanceBox(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTasksCenterState,
	in cosBoardInstance) {
	if s.client == nil || !s.client.cosCanOperate() {
		return
	}
	adv := st.adv[in.ID]
	if adv == nil {
		adv = &cosboardAdv{}
		st.adv[in.ID] = adv
	}
	lbl := strings.TrimSpace(cosHumanWorkbenchText(in.AdvanceLabel))
	if lbl == "" {
		lbl = "推进当前步骤"
	}
	if adv != nil && adv.busy {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
			ui.Spinner(c).FontSize(textXs)
			ui.Text(c, "推进中…").FontSize(textXs).TextColor(p.MutedForeground)
		})
		return
	}
	if !adv.confirm {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
			ph := "备注（可留空）"
			if isBoardR5(in) {
				ph = "备注：已通知谁/核对结果（可留空）"
			}
			ui.TextInput(c.Key(s.key("tasks-adv-note-"+in.ID)), &adv.note).Grow(1).MinWidth(0).Placeholder(ph)
			gb := ui.PrimaryButton(c, "确认并推进").Key(s.key("tasks-adv-go-" + in.ID))
			gb.Shrink(0)
			if gb.Clicked() {
				adv.confirm, adv.err = true, ""
			}
		})
		if adv.err != "" {
			cosHumanErrorBlock(c, p, "tasks-adv-err-"+in.ID, adv.err)
		}
		return
	}
	line := "确认「确认并推进」？"
	nextName := strings.TrimSpace(cosPlainText(cosHumanWorkbenchText(cosboardNextStepName(in.Steps, in.CurrentStep))))
	if nextName != "" {
		line += "推进后进入「" + nextName + "」，系统会核对平台数据，符合条件时自动结束。"
	} else {
		line += "推进后会等平台核对结果。"
	}
	if lbl != "" {
		line += "（" + lbl + "）"
	}
	ui.Text(c, line).FontSize(textXs).TextColor(p.Foreground).Margin(6, 0, 0, 0).Wrap()
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
		ob := ui.PrimaryButton(c, "确认推进").Key(s.key("tasks-adv-ok-" + in.ID))
		ob.Shrink(0)
		if ob.Clicked() {
			a.cosTasksAdvanceSubmit(s, in, adv)
		}
		cb := ui.ButtonBase(c.Key(s.key("tasks-adv-cancel-" + in.ID))).Shrink(0).Label("取消")
		cb.Children(func() { ui.Text(c, "取消").FontSize(textXs).TextColor(p.MutedForeground) })
		if cb.Clicked() {
			adv.confirm = false
		}
		if strings.TrimSpace(adv.note) != "" {
			ui.Text(c, "备注："+strings.TrimSpace(adv.note)).FontSize(textXs).
				TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		}
	})
	if adv.err != "" {
		cosHumanErrorBlock(c, p, "tasks-adv-err-"+in.ID, adv.err)
	}
}

// cosTasksAdvanceSubmit 确认后 POST advance；成功清表单 + 本页会话记录 + 重拉任务中心；
// 失败把服务端 detail 原样显示在表单下。
func (a *App) cosTasksAdvanceSubmit(s *cosPanel, in cosBoardInstance, adv *cosboardAdv) {
	if s == nil || s.client == nil || !s.client.cosCanOperate() || adv == nil || adv.busy {
		return
	}
	lbl := strings.TrimSpace(cosHumanWorkbenchText(in.AdvanceLabel))
	if lbl == "" {
		lbl = "推进当前步骤"
	}
	adv.busy, adv.err = true, ""
	note := strings.TrimSpace(adv.note)
	action := cosboardAdvanceAction(in)
	client, id := s.client, in.ID
	go func() {
		res, err := client.cosBoardAdvance(id, action, note)
		a.cosMutateState(s, func() {
			adv.busy = false
			if err != nil {
				adv.err = err.Error()
				adv.confirm = false
				return
			}
			next := ""
			if res != nil && res.Instance != nil {
				next = cosHumanWorkbenchText(res.Instance.CurrentStepName)
			}
			st := cosTasksGet()
			delete(st.adv, id)
			text := "确认并推进（" + lbl + "）"
			if note != "" {
				text += "；备注：" + note
			}
			if next != "" {
				text += " → " + next
				s.note = "已推进（" + lbl + "）→ " + next
			} else {
				text += " → 等待平台核对"
				s.note = "已推进（" + lbl + "）→ 等待平台核对"
			}
			st.appendLog(id, "你", text)
			a.cosTasksFetch(s)
		})
	}()
}

// appendLog 追加一条本页本地动作记录（仅本页会话时间线，不冒充后端持久化）。
func (st *cosTasksCenterState) appendLog(id, who, text string) {
	if st.sessionLog == nil {
		st.sessionLog = map[string][]cosTasksSessionEntry{}
	}
	st.sessionLog[id] = append(st.sessionLog[id], cosTasksSessionEntry{
		At: time.Now().Format("15:04"), Who: who, Text: text, Tone: "human",
	})
}

// cosTasksMentionBox 催办小表单（复用看板草稿/频道/角色闸）：点一下展开草稿（可改）→
// 「发送」人点 → 发到 #订单·履约；成功后记本页会话 + toast，失败 RFC7807 原样显示。
func (a *App) cosTasksMentionBox(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTasksCenterState,
	in cosBoardInstance) {
	if s.client == nil || !s.client.cosCanOperate() {
		return
	}
	mt := st.mention[in.ID]
	if mt == nil {
		mt = &cosboardMention{}
		st.mention[in.ID] = mt
	}
	target := cosBoardMentionTargetFor(in, cosAlertMentionSelfName(s))
	if target == "" {
		return // 责任岗位是自己/无人可催：不画催办
	}
	action := "催办"
	if isBoardR5(in) {
		action = "催补名"
	}
	if !mt.open {
		lbl := "@" + target + " " + action + "（发到 #订单·履约）"
		b := ui.ButtonBase(c.Key(s.key("tasks-mention-" + in.ID))).Shrink(0).Label(lbl)
		b.Children(func() {
			ui.Text(c, lbl).FontSize(textXs).TextColor(p.Primary)
		})
		if b.Clicked() {
			mt.open, mt.err = true, ""
			if !mt.inited {
				mt.text, mt.inited = cosBoardMentionDraftTo(in, target), true
			}
		}
		return
	}
	ui.Column(c).FillWidth().Margin(6, 0, 0, 0).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.TextInput(c.Key(s.key("tasks-mention-text-"+in.ID)), &mt.text).Grow(1).MinWidth(0).
				Placeholder("要发到 #订单·履约 的消息")
			if mt.busy {
				ui.Text(c, "发送中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			} else {
				gb := ui.PrimaryButton(c, "发送").Key(s.key("tasks-mention-send-" + in.ID))
				gb.Shrink(0)
				if gb.Clicked() {
					a.cosTasksMentionSend(s, st, in, mt, target)
				}
			}
			cb := ui.ButtonBase(c.Key(s.key("tasks-mention-cancel-" + in.ID))).Shrink(0).Label("取消")
			cb.Children(func() { ui.Text(c, "取消").FontSize(textXs).TextColor(p.MutedForeground) })
			if cb.Clicked() {
				mt.open = false
			}
		})
		ui.Text(c, "发到 #订单·履约 · 提及："+target+" · 发布人=你（人点才发）").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1)
		if mt.err != "" {
			cosHumanErrorBlock(c, p, "tasks-mention-err-"+in.ID, mt.err)
		}
	})
}

// cosTasksMentionSend 发送催办草稿（人点）；成功记本页会话并清表单。
func (a *App) cosTasksMentionSend(s *cosPanel, st *cosTasksCenterState, in cosBoardInstance,
	mt *cosboardMention, target string) {
	if s == nil || s.client == nil || !s.client.cosCanOperate() || mt == nil || mt.busy {
		return
	}
	text := strings.TrimSpace(mt.text)
	if text == "" {
		mt.err = "消息不能为空"
		return
	}
	mt.busy, mt.err = true, ""
	client, id := s.client, in.ID
	go func() {
		err := client.cosBoardPostMessage(cosBoardChannelSlug, text)
		a.cosMutateState(s, func() {
			mt.busy = false
			if err != nil {
				mt.err = err.Error()
				return
			}
			mt.open, mt.inited, mt.text = false, false, ""
			s.note = "已发到 #订单·履约（@" + target + " 催办）"
			st.appendLog(id, "你", "已发催办到 #订单·履约（@"+target+"）："+text)
		})
	}()
}

// cosTasksTeamTabs 处理团队三 tab（进展 / 步骤 / 成员）。
func (a *App) cosTasksTeamTabs(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTasksCenterState,
	in cosBoardInstance, canOperate bool) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(12, 0, 0, 0).Children(func() {
		ui.Text(c, "处理团队").FontSize(textBody).FontWeight(700).TextColor(p.Foreground).Shrink(0)
		ui.Row(c).Shrink(0).Gap(2).Background(p.Muted.Alpha(0.5)).Radius(radiusSm).Padding(2).Children(func() {
			for _, tab := range []struct{ key, label string }{
				{"session", "进展"}, {"start", "步骤"}, {"team", "成员"},
			} {
				active := st.teamTab == tab.key
				bg := p.Background
				if active {
					bg = p.Primary
				}
				tb := ui.ButtonBase(c.Key(s.key("tasks-team-tab-"+tab.key))).Shrink(0).Padding(2, 8).Radius(radiusSm).
					Background(bg).Label(tab.label)
				fg := p.MutedForeground
				if active {
					fg = p.Background
				}
				tb.Children(func() { ui.Text(c, tab.label).FontSize(textXs).TextColor(fg).MaxLines(1) })
				if tb.Clicked() {
					st.teamTab = tab.key
				}
			}
		})
	})
	switch st.teamTab {
	case "start":
		a.cosTasksStartTab(c, s, p, st, in, canOperate)
	case "team":
		a.cosTasksTeamTab(c, s, p, st, in)
	default:
		a.cosTasksSessionTab(c, s, p, st, in)
	}
}

// cosTasksSessionTab 会话：流程真实 History + 状态派生 + 本页本地动作记录。
func (a *App) cosTasksSessionTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTasksCenterState,
	in cosBoardInstance) {
	entries := cosTasksSessionOf(in)
	if logs := st.sessionLog[in.ID]; len(logs) > 0 {
		entries = append(entries, logs...)
	}
	if len(entries) == 0 {
		ui.Text(c, "暂无任务动态（流程还没生成记录；你在本页的操作会记在这里）").FontSize(textXs).
			TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		return
	}
	ui.Text(c, "处理进展（系统自动记录）。本页点的「开始团队会话」只在这里留记录，不会通知别人或启动助手。").
		FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 2, 0).Wrap()
	ui.Column(c).FillWidth().Margin(4, 0, 0, 0).Children(func() {
		for _, e := range entries {
			ink := p.MutedForeground
			switch e.Tone {
			case "agent":
				ink = cvIndAmber(p)
			case "human":
				ink = p.Primary
			case "done":
				ink = cosIndGreen(p)
			}
			meta := strings.TrimSpace(e.Who)
			if strings.TrimSpace(e.At) != "" {
				meta += " · " + strings.TrimSpace(e.At)
			}
			ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).MaxLines(1)
			ui.Text(c, e.Text).FontSize(textXs).TextColor(ink).Margin(0, 0, 0, 2).Wrap()
		}
	})
}

// cosTasksStartTab 开始：按流程步骤（后端 steps）+ 开始团队会话（仅记录本页）。
func (a *App) cosTasksStartTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTasksCenterState,
	in cosBoardInstance, canOperate bool) {
	steps := cosTasksHandbookOf(in, roleLabelOf(s))
	if len(steps) == 0 {
		ui.Text(c, "这个流程还没有配置处理步骤。").FontSize(textXs).
			TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
	} else {
		ui.Column(c).FillWidth().Margin(4, 0, 0, 0).Children(func() {
			for _, hb := range steps {
				dot := p.MutedForeground
				stateTxt := "等平台核对"
				switch hb.State {
				case "done":
					dot = cosIndGreen(p)
					stateTxt = "已完成"
				case "current":
					dot = p.Primary
					stateTxt = "轮到你"
				}
				ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Margin(0, 0, 4, 0).Children(func() {
					ui.Box(c).Width(7).Height(7).Radius(999).Background(dot).Margin(3, 0, 0, 0).Shrink(0)
					ui.Column(c).Grow(1).MinWidth(0).Children(func() {
						ui.Text(c, hb.Text).FontSize(textXs).TextColor(p.Foreground).Wrap()
						ui.Text(c, hb.By+" · "+stateTxt).FontSize(textXs).TextColor(p.MutedForeground).
							MaxLines(1).Ellipsis("…")
					})
				})
			}
		})
	}
	started := false
	for _, e := range st.sessionLog[in.ID] {
		if strings.Contains(e.Text, "开始团队会话") {
			started = true
			break
		}
	}
	if !canOperate {
		ui.Text(c, "当前账号仅可查看：不能发起团队会话。").FontSize(textXs).
			TextColor(p.MutedForeground).Margin(8, 0, 0, 0).Wrap()
		return
	}
	ui.Row(c).FillWidth().Margin(8, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
		lbl := "开始团队会话"
		if started {
			lbl = "继续团队会话"
		}
		ui.Button(c.Key(s.key("tasks-start-session")), lbl).Shrink(0).OnClick(func() {
			if !started {
				// 只记在本页：不写后端、不通知或启动助手，也不推进任务。
				st.appendLog(in.ID, "你", "点了「开始团队会话」。仅在本页记录，不会通知别人或启动助手，也不会推进任务。")
				s.note = "已在本页记录开始团队会话（不会通知别人或启动助手，也不会推进任务）"
			} else {
				s.note = "本页已有开始团队会话的记录（不会通知别人或启动助手，也不会推进任务）"
			}
			st.teamTab = "session"
		})
		ui.Text(c, "仅在本页留一条记录，不会通知别人或启动助手；要推进任务，请用「确认并推进」或「催办」。").
			FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(2).Wrap()
	})
}

// cosTasksTeamTab 团队：成员在做什么/等什么/已完成/未涉及/待命（派生自真实字段）。
func (a *App) cosTasksTeamTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTasksCenterState,
	in cosBoardInstance) {
	members := cosTasksTeamOf(in, roleLabelOf(s))
	if len(members) == 0 {
		ui.Text(c, "该任务没有团队信息").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
		return
	}
	ui.Column(c).FillWidth().Margin(4, 0, 0, 0).Children(func() {
		for _, m := range members {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(0, 0, 3, 0).Children(func() {
				ui.Text(c, m.Name).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Shrink(0).MaxLines(1)
				ui.Text(c, m.Role).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).
					MaxLines(1).Ellipsis("…")
				ink := p.MutedForeground
				switch m.State {
				case "处理中", "已提醒", "跟进中", "待命（等你确认）", "当前步骤负责人":
					ink = cvIndAmber(p)
				case "待你确认", "等平台核对":
					ink = p.Primary
				case "已完成":
					ink = cosIndGreen(p)
				}
				ui.Text(c, m.State).FontSize(textXs).TextColor(ink).Shrink(0).MaxLines(1)
			})
		}
		ui.Text(c, "这里只列出这件事真实涉及的负责人、处理人和系统；还没轮到的标为「未涉及」或「待命」。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0).Wrap()
	})
}
