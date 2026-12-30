package app

// COS 岗位入口（role profile）：一个系统、多套岗位入口。
//
// 方案（2026-12-29 批准）：不拆系统、不改底层数据，只按岗位做前端减法——
// 首页从「功能目录」换成「今天要办的事」，左栏只留本岗入口，其余收进「更多」或隐藏；
// 后端权限与审批分工继续强制校验（前端收口不是权限）。
//
// 本文件是契约表：身份 → 岗位映射 + 各岗位的导航表 / 默认落点 / 外壳开关，全部纯函数
// （表驱动测试见 cos_profile_test.go）。消费方：
//   - 首页：cos_role_home.go 的 cosRoleHomeContent（cosMainShell 的 cosSecWorkbench 分支）
//   - 导航：cos_sections.go / cos_palette.go —— ProfileNav / ProfileMore / ProfileHides /
//     ProfileAllows / ProfileHome / ProfileCanSwitchTenant
//   - 外壳：sidebar*.go / artifacts_rail.go / cos_scope.go —— ProfileShowsAlmaChrome

import "strings"

// cosRoleProfile 岗位 key（cosRoleProfileOf 的输出）。
type cosRoleProfile string

const (
	cosProfilePlatform  cosRoleProfile = "platform"  // 平台管理员：独立系统管理台（cos_console.go），不混业务岗位菜单
	cosProfileOwner     cosRoleProfile = "owner"     // 所有者：全局工作台 + 完整控制台
	cosProfileOps       cosRoleProfile = "ops"       // 运营经理（base ops；未知自定义角色兜底也落这里）
	cosProfileFinance   cosRoleProfile = "finance"   // 财务经理
	cosProfileSupply    cosRoleProfile = "supply"    // 供应经理
	cosProfileWarehouse cosRoleProfile = "warehouse" // 仓管（本地/预发暂无此角色，先按中文名留口）
	cosProfileSales     cosRoleProfile = "sales"     // 销售经理（base viewer，只读）
)

// cosRoleProfileOf 当前面板所属岗位；nil 安全（无 client 时按 owner = 保持旧全量行为）。
func cosRoleProfileOf(s *cosPanel) cosRoleProfile {
	if s == nil || s.client == nil {
		return cosProfileOwner
	}
	c := s.client
	c.mu.Lock()
	role, label, platform := c.role, c.roleLabel, c.platform
	c.mu.Unlock()
	return cosRoleProfileFor(role, label, platform)
}

// cosRoleProfileFor 身份 → 岗位（纯函数，测试靶）。
//
// 输入是 /auth/me 的 role（owner/ops/viewer/guest）与 role_label（自定义系统角色中文名，
// 见 cos_native_panel.go 的 cosRoleDisplay）。规则：
//   - platform（tenant_id 为空）→ platform，优先于 role / role_label；
//   - owner → owner（自定义角色名不覆盖 owner）；
//   - ops / 空 → 按 role_label 中文名细分：含「财务」→ finance、含「供应」→ supply、
//     含「仓」→ warehouse、含「销售」→ sales；其余（含空、含「运营」、未知）→ ops 兜底；
//   - viewer / guest → sales（只读岗位；后端 cosCanDecide/cosCanOperate 已拦写口）。
//
// 「未知 ops 自定义角色 → 运营岗」是兜底假设：以后新增岗位角色需在此加分支。
func cosRoleProfileFor(role, roleLabel string, platform bool) cosRoleProfile {
	if platform {
		return cosProfilePlatform
	}
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "owner":
		return cosProfileOwner
	case "viewer", "guest":
		return cosProfileSales
	}
	label := strings.TrimSpace(roleLabel)
	switch {
	case label == "":
		return cosProfileOps
	case strings.Contains(label, "财务"):
		return cosProfileFinance
	case strings.Contains(label, "供应"):
		return cosProfileSupply
	case strings.Contains(label, "仓"):
		return cosProfileWarehouse
	case strings.Contains(label, "销售"):
		return cosProfileSales
	}
	return cosProfileOps
}

// cosNavGroupMore 岗位「更多」折叠组头（收 ProfileMore 的低频入口；默认收起）。
const cosNavGroupMore = "更多"

// cosProfileNavEntry 岗位导航一项：section + 显示文字（非 owner 的「工作台」=「我的工作」）。
type cosProfileNavEntry struct {
	Sec   string
	Label string
}

// cosProfileNavSpec 一个岗位的导航表：Top=左栏顶层（按序）；More=「更多」折叠组（默认收起）。
// 不在 Top/More 里的现有导航 section 一律隐藏（ProfileHides）。owner / platform 不在表里
// = 不裁剪（沿用现有全量导航）。
//
// 2026-12-30 订单任务闭环台原型 v1（创始人 12-30 确认）：盛包等非无人车租户的导航收口为
// 我的工作 / 全部任务 / 订单 / 总览 / 分析 / 资料与规则 / 通知归档（AI 助手收进「资料」组，
// 保留可达）。旧入口不再单独列导航，功能归位到这些页里的 tabs（见 cos_ia_pages.go）；
// 无人车租户在 cosNavList 层率先走旧全量导航（含 报警/通知/车辆组，二期再改），不套本表。
//
// 各租户岗位（ops/finance/supply/warehouse/sales）统一这套入口：原型是岗位共用的
// 「订单任务闭环台」，财务/供应/仓管都需要 我的工作/全部任务/订单/总览/分析/资料/通知归档。
// 角色收口仍走 ProfileAllows/ProfileHides（导航 + ⌘K 共用），写口仍由 cosCanOperate /
// cosRoleCanManageConsole 等既有门禁拦截；sales（viewer）看到的是只读页面。
type cosProfileNavSpec struct {
	Top  []cosProfileNavEntry
	More []cosProfileNavEntry
}

// cosRoleNavEntries 非无人车租户各岗位的新导航（原型口径）。
// 注意：cosSecBoard=全部任务、cosSecBrief=总览、cosSecWorkspaceFiles=资料与规则、
// cosSecMentions=通知归档（section 字符串不变，深链/旧路由兼容）。
func cosRoleNavEntries() []cosProfileNavEntry {
	return []cosProfileNavEntry{
		{cosSecWorkbench, "我的工作"},
		{cosSecInbox, "岗位收件箱"},
		{cosSecBoard, "全部任务"},
		{cosSecOrders, "订单"},
		{cosSecCustomers, "客户"},
		{cosSecInventory, "库存"},
		{cosSecBrief, "总览"},
		{cosSecAnalysis, "分析"},
		{cosSecWorkspaceFiles, "资料与规则"},
		{cosSecMentions, "通知归档"},
		{cosSecAI, "AI 助手"},
	}
}

var cosProfileNavSpecs = map[cosRoleProfile]cosProfileNavSpec{
	cosProfileOps:       {Top: cosRoleNavEntries()},
	cosProfileFinance:   {Top: cosRoleNavEntries()},
	cosProfileSupply:    {Top: cosRoleNavEntries()},
	cosProfileWarehouse: {Top: cosRoleNavEntries()},
	cosProfileSales:     {Top: cosRoleNavEntries()},
}

// cosProfileAllSections 导航/命令面板会碰到的全部 section（含不在左栏但参与「隐藏」判定
// 的审批/待办/提及/平台管理）。ProfileHides = 本集合 − (Top ∪ More)。
var cosProfileAllSections = []string{
	cosSecWorkbench, cosSecInbox, cosSecWork, cosSecBrief,
	cosSecAlerts, cosSecOrders, cosSecCustomers, cosSecInventory, cosSecWorkLedger, cosSecAI, cosSecWorkspaceFiles,
	cosSecFollow, cosSecOrderMonitor, cosSecBoard, cosSecKPI, cosSecLearning, cosSecLedger, cosSecProprietary,
	cosSecAnalysis, // 2026-12-30 新 IA 的「分析」单入口（内部 tabs 复用 KPI/账本/学习/决策/专有）
	cosSecVehicles, cosSecPlan, cosSecReconcile, cosSecBilling, cosSecVehicleOps,
	cosSecApprovals, cosSecTodo, cosSecMentions,
	cosSecOpsAlerts, cosSecNotify,
	cosSecPlatformAdmin,
}

// ProfileNav 岗位顶层导航；owner / platform 返回 nil（不裁剪，沿用现有全量导航）。
func ProfileNav(p cosRoleProfile) []cosProfileNavEntry {
	spec, ok := cosProfileNavSpecs[p]
	if !ok {
		return nil
	}
	return append([]cosProfileNavEntry(nil), spec.Top...)
}

// ProfileMore 岗位「更多」折叠组（默认收起，低频入口）；无/不裁剪返回 nil。
func ProfileMore(p cosRoleProfile) []cosProfileNavEntry {
	spec, ok := cosProfileNavSpecs[p]
	if !ok {
		return nil
	}
	return append([]cosProfileNavEntry(nil), spec.More...)
}

// ProfileHides 岗位要隐藏的 section（不在 Top 也不在 More）；owner / platform 返回 nil。
func ProfileHides(p cosRoleProfile) []string {
	spec, ok := cosProfileNavSpecs[p]
	if !ok {
		return nil
	}
	keep := map[string]bool{}
	for _, e := range spec.Top {
		keep[e.Sec] = true
	}
	for _, e := range spec.More {
		keep[e.Sec] = true
	}
	var out []string
	for _, sec := range cosProfileAllSections {
		if !keep[sec] {
			out = append(out, sec)
		}
	}
	return out
}

// ProfileAllows 岗位是否允许看到/进入该 section（导航 + ⌘K 共用口径）。
// owner / platform 一律 true；其余岗位限 Top ∪ More，「设置」始终可达（顶栏齿轮）。
func ProfileAllows(p cosRoleProfile, sec string) bool {
	spec, ok := cosProfileNavSpecs[p]
	if !ok {
		return true
	}
	if sec == cosSecSettings {
		return true
	}
	for _, e := range spec.Top {
		if e.Sec == sec {
			return true
		}
	}
	for _, e := range spec.More {
		if e.Sec == sec {
			return true
		}
	}
	return false
}

// ProfileHome 登录 / 换租户后的默认落点（section）。租户岗位的首页都是工作台分区
// （由 cosRoleHomeContent 按岗位渲染「我的工作」/ 全局工作台）；平台管理员落系统管理台。
func ProfileHome(p cosRoleProfile) string {
	if p == cosProfilePlatform {
		return cosSecPlatformAdmin
	}
	return cosSecWorkbench
}

// ProfileCanSwitchTenant 顶栏是否显示「换租户」。
// 只对平台管理员为真：commitment-os /v1/tenants 对绑了台账的账号只返回自己那一个租户
// （core/app/api/tenants.py list_tenants：「账号绑了台账 → 只返回那一个」），租户账号
// 没有第二个租户可切（现有 cosTopbarTenantMenu 的条件 len(s.tenants) > 1 || platform
// 实际也只对平台管理员成立）。
func ProfileCanSwitchTenant(p cosRoleProfile) bool {
	return p == cosProfilePlatform
}

// ProfileShowsAlmaChrome 是否显示 Alma 通用外壳（机器人列表、终端/产物图标、个人 | 工作区切换）。
// 只对 owner 为真；租户岗位只留工作区（看岗位导航），平台管理员走控制台模式自己的导航。
func ProfileShowsAlmaChrome(p cosRoleProfile) bool {
	return p == cosProfileOwner
}
