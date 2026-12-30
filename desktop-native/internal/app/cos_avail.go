package app

// 按租户数据源可用性自动裁剪导航（2026-12-28 派单·创始人「把用户和不同企业应用
// 重新刷新和梳理一遍，没用的删掉 功能对齐了」；依据
// docs/plans/2026-12-27-用户×企业应用×功能对齐表.md 实测真值）。
//
// 真值：
//   · 「今日运营/运营 KPI/订单监控/报警通知」= 盛包插件专属数据源——无人车租户 404
//     （「当前租户没有该数据源（盛包插件专属）」）；
//   · 「提及我」对平台管理员恒 403（TENANT_FORBIDDEN，非租户成员）；
//   · 「学习闭环/决策账」两租户都有 → 分析组保留；
//   · 审批/待办/工作台/卸货确认 两租户都有。
//
// 机制：每租户首次进入探一次（一次探 4 个盛包专属 + 提及我），结果缓存进本会话
// （换租户按新租户重新探）；判定依据=现有错误码（404 / 403 / 200 三态），不猜不硬编码
// 租户 id。不可用的分区从导航裁掉；若当前正停在被裁的分区，内容区只给一行小字提示
// （撤掉原来满屏的「换到盛包」大空态）。

import (
	"errors"
	"sync"
	"time"
)

const (
	// 2026-12-30 性能：探针只用于「裁掉不可用分区」，不该抢首屏的 6 个同域连接。
	// 进页面先延迟 1.5s 再发，并发限制 2 路；结果按「租户|账号|角色」跨刷新缓存 6 小时，
	// 二次打开不再发 9 个探针（原来 operations-kpi/mentions 等要 6~9s，把工作台请求排到 13s+）。
	cosAvailProbeDelay   = 1500 * time.Millisecond
	cosAvailProbeWorkers = 2
	cosAvailPrefTTL      = 6 * time.Hour
	cosAvailPrefKey      = "cos.avail.v1"
)

type cosAvailPrefEntry struct {
	Hidden []string `json:"hidden"`
	At     int64    `json:"at"`
}

func cosAvailPrefID(id, uid, role string) string { return id + "|" + uid + "|" + role }

// cosAvailLoadSaved 读跨刷新缓存：命中且未过期 → 直接回填隐藏集合，不再探。
func cosAvailLoadSaved(id, uid, role string) (map[string]bool, bool) {
	var all map[string]cosAvailPrefEntry
	if !artPrefGet(cosAvailPrefKey, &all) {
		return nil, false
	}
	e, ok := all[cosAvailPrefID(id, uid, role)]
	if !ok || e.At == 0 || time.Since(time.Unix(e.At, 0)) > cosAvailPrefTTL {
		return nil, false
	}
	hidden := make(map[string]bool, len(e.Hidden))
	for _, k := range e.Hidden {
		hidden[k] = true
	}
	return hidden, true
}

func cosAvailSave(id, uid, role string, hidden map[string]bool) {
	all := map[string]cosAvailPrefEntry{}
	_ = artPrefGet(cosAvailPrefKey, &all) // 未设置时保持空草稿
	keys := make([]string, 0, len(hidden))
	for k := range hidden {
		keys = append(keys, k)
	}
	all[cosAvailPrefID(id, uid, role)] = cosAvailPrefEntry{Hidden: keys, At: time.Now().Unix()}
	artPrefSet(cosAvailPrefKey, all)
}

// cosAvailMu 缓存并发保护（探针 goroutine 回主线程写走 cosMutateState；读在主线程渲染）。
var cosAvailMu sync.Mutex

// cosAvailByTenant 租户 → 不可见分区集合（probed=true 后才生效；未探完时全显示）。
var cosAvailByTenant = map[string]*cosAvailEntry{}

// cosAvailProbing 正在探的租户（防重复起探针）。
var cosAvailProbing = map[string]bool{}

type cosAvailEntry struct {
	hidden map[string]bool // 分区 → 隐藏
}

// cosAvailHiddenByErr 探测结果三态判定（纯函数，测试靶）：
//
//	err == nil（200）           → 可见
//	*cosHTTPError 404           → 隐藏（盛包插件专属数据源：当前租户没有该数据源）
//	*cosHTTPError 403           → 隐藏（非租户成员：提及我 TENANT_FORBIDDEN）
//	其它（网络/5xx/未知）        → 可见（瞬时故障不藏功能；下次进会话再探）
func cosAvailHiddenByErr(err error) bool {
	if err == nil {
		return false
	}
	var he *cosHTTPError
	if errors.As(err, &he) {
		return he.Status == 403 || he.Status == 404
	}
	return false
}

// cosAvailKeyUnload 「卸货确认」可用性键（不是分区——入口按钮用）：trip.unload 只在
// 无人车租户启用（curl 实测：盛包 TEN-39A preview → 403 FEATURE_NOT_AVAILABLE
// 「当前工作区未启用该功能。」；无人车 TEN-2304 → 200 eligible）；创始人「右边卸货
// 确认是无人车的」。
const cosAvailKeyUnload = "unload"

// cosUnloadProbePlate 探测用无害车牌（只读 preview dry-run，不写库；任何合法车牌都行，
// 结果是否 eligible 不影响判定——只看错误码）。
const cosUnloadProbePlate = "鲁B30054T"

// cosAvailUnloadHidden 卸货确认可用性判定——直接复用 cosAvailHiddenByErr 同一三态
// （不造第二套）：200/nil → 可见；403（FEATURE_NOT_AVAILABLE）/404 → 隐藏；
// 5xx/网络 → 可见（瞬时故障不藏入口）。纯函数，测试靶。
func cosAvailUnloadHidden(err error) bool { return cosAvailHiddenByErr(err) }

// cosAvailHiddenFor 该租户该分区是否应隐藏（未探完 → 不隐藏）。
func cosAvailHiddenFor(tenant, sec string) bool {
	cosAvailMu.Lock()
	defer cosAvailMu.Unlock()
	av := cosAvailByTenant[tenant]
	if av == nil {
		return false
	}
	return av.hidden[sec]
}

// cosSectionHiddenForMain 主栏分区隐藏判定：成员与角色页永远不按“盛包专属数据源”
// 裁剪（viewer 也可见权限矩阵；成员清单 403 在页内分段提示，不能误报租户不可用）。
func cosSectionHiddenForMain(tenant, sec string) bool {
	if sec == cosSecMembers {
		return false
	}
	return cosAvailHiddenFor(tenant, sec)
}

// cosAvailHiddenHint 被裁后的小字提示（一行）。纯函数，测试靶。
func cosAvailHiddenHint(sec string) string {
	if sec == cosSecMentions {
		return "「提及我」仅对租户成员可见——当前账号不是该租户成员，此分区已隐藏"
	}
	switch sec {
	case cosSecVehicles, cosSecReconcile, cosSecPlan, cosSecBilling, cosSecVehicleOps:
		return "该分区是「无人车」专属数据源，当前租户不可用，已隐藏 —— 顶栏「换租户」可切到无人车租户"
	case cosSecBrief, cosSecKPI, cosSecOrders, cosSecFollow, cosSecAlerts, cosSecBoard, cosSecRules, cosSecOrderMonitor:
		return "该分区是「盛包」专属数据源，当前租户不可用，已隐藏 —— 顶栏「换租户」可切回盛包"
	default:
		return "该分区对当前租户不可用，已隐藏 —— 顶栏「换租户」可切换租户"
	}
}

// cosAvailEnsure 确保当前租户的可用性探测已发起（幂等；已探完/探中立即返回）。
// 在主线程路径调用（cosMainShell / cosSetTenant / cosAfterLoginMain）。
func (a *App) cosAvailEnsure(s *cosPanel) {
	id, _ := s.client.tenantInfo()
	if id == "" {
		return
	}
	uid, _, role, _, _ := s.client.myIdentity()
	cosAvailMu.Lock()
	_, done := cosAvailByTenant[id]
	probing := cosAvailProbing[id]
	if !done && !probing {
		if hidden, ok := cosAvailLoadSaved(id, uid, role); ok {
			cosAvailByTenant[id] = &cosAvailEntry{hidden: hidden}
			done = true
		} else {
			cosAvailProbing[id] = true
		}
	}
	cosAvailMu.Unlock()
	if done || probing {
		return
	}
	go func() {
		time.Sleep(cosAvailProbeDelay) // 让我的工作的首屏取数先发
		// 首屏取数还在途就继续让路（最多 8s）：操作 KPI/订单生命周期这些重探针与
		// alerts 抢服务端 CPU，实测把 alerts 从 2.7s 拖到 5.9s、整页拖到 8.5s。
		for i := 0; i < 40 && cosRoleHomeBusy.Load(); i++ {
			time.Sleep(200 * time.Millisecond)
		}
		if cur, _ := s.client.tenantInfo(); cur != id {
			// 延迟期间切了租户：旧租户的探针不发了，结果不能记到旧租户键上。
			cosAvailMu.Lock()
			delete(cosAvailProbing, id)
			cosAvailMu.Unlock()
			return
		}
		// 探测 9 组，最多 2 路并发：每组返回需要隐藏的 key，主 goroutine 汇总后处理依赖关系。
		ch := make(chan []string, 9)
		sem := make(chan struct{}, cosAvailProbeWorkers)
		probe := func(fn func() []string) {
			go func() {
				sem <- struct{}{}
				defer func() { <-sem }()
				ch <- fn()
			}()
		}
		probe(func() []string {
			out := []string{}
			if _, err := s.client.brief(); cosAvailHiddenByErr(err) {
				// 今日运营两态（无人车版）：盛包专属 brief 404 但 platform/tasks 可用 → 不裁。
				if _, uerr := s.client.platformTasks(); cosAvailHiddenByErr(uerr) {
					out = append(out, cosSecBrief)
				}
			}
			return out
		})
		probe(func() []string {
			if _, err := s.client.kpi(); cosAvailHiddenByErr(err) {
				return []string{cosSecKPI}
			}
			return nil
		})
		probe(func() []string {
			if _, err := s.client.orderLifecycle(); cosAvailHiddenByErr(err) {
				return []string{cosSecOrders}
			}
			return nil
		})
		probe(func() []string {
			if _, err := s.client.cosAlerts(); cosAvailHiddenByErr(err) {
				return []string{cosSecAlerts}
			}
			return nil
		})
		probe(func() []string {
			if _, err := s.client.mentions(1); cosAvailHiddenByErr(err) { // 只判 200/403/404，不拉 100 条
				return []string{cosSecMentions}
			}
			return nil
		})
		probe(func() []string {
			if _, err := s.client.intentUnloadPreview(cosUnloadProbePlate); cosAvailUnloadHidden(err) {
				return []string{cosAvailKeyUnload}
			}
			return nil
		})
		probe(func() []string {
			if err := s.client.platformVehiclesAvailableProbe(); cosAvailHiddenByErr(err) {
				return []string{cosSecVehicles}
			}
			return nil
		})
		probe(func() []string {
			if err := s.client.cosReconcileAvailableProbe(); cosAvailHiddenByErr(err) {
				return []string{cosSecReconcile}
			}
			return nil
		})
		probe(func() []string {
			if err := s.client.platformPlanTasksAvailableProbe(); cosAvailHiddenByErr(err) {
				return []string{cosSecPlan}
			}
			return nil
		})
		hidden := map[string]bool{}
		for i := 0; i < 9; i++ {
			for _, k := range <-ch {
				hidden[k] = true
			}
		}
		// 依赖关系（不再发重复探针）
		if hidden[cosSecKPI] {
			hidden[cosSecOrderMonitor] = true
		}
		if hidden[cosSecAlerts] {
			hidden[cosSecBoard] = true
			hidden[cosSecRules] = true
		}
		if hidden[cosSecReconcile] {
			hidden[cosSecBilling] = true
		}
		// 线路车效与车辆管理同一租户闸：车辆隐藏则跟随隐藏（盛包不再发 403 探针）；
		// 仅无人车租户需补一次 vehicle-ops-report 探针。
		if hidden[cosSecVehicles] {
			hidden[cosSecVehicleOps] = true
		} else if err := s.client.cosVehicleOpsAvailableProbe(); cosAvailHiddenByErr(err) {
			hidden[cosSecVehicleOps] = true
		}
		if cur, _ := s.client.tenantInfo(); cur != id {
			// 探测期间切走：丢弃结果（切回时重新探）。
			cosAvailMu.Lock()
			delete(cosAvailProbing, id)
			cosAvailMu.Unlock()
			return
		}
		cosAvailSave(id, uid, role, hidden)
		a.cosMutateState(s, func() {
			cosAvailMu.Lock()
			cosAvailByTenant[id] = &cosAvailEntry{hidden: hidden}
			delete(cosAvailProbing, id)
			cosAvailMu.Unlock()
			// 探针完成时若当前分区恰好被隐藏（探针前点中/命令面板进入/残留分区），
			// 回退到工作台，避免停在「该分区不可用」死胡同/误导提示。
			if s.section != "" && cosNavEntryHidden(id, s.section) && s.section != cosSecWorkbench {
				s.section = cosSecWorkbench
			}
		})
	}()
}

// cosAvailReset 退出登录/换账号时清缓存（换租户不清——按租户键控各探各的）。
func cosAvailReset() {
	cosAvailMu.Lock()
	cosAvailByTenant = map[string]*cosAvailEntry{}
	cosAvailProbing = map[string]bool{}
	cosAvailMu.Unlock()
}

// cosNavFilter 导航裁剪（纯函数，测试靶）：把该租户不可用的分区从导航项里去掉。
func cosNavFilter(entries []cosNavEntry, hidden map[string]bool) []cosNavEntry {
	out := make([]cosNavEntry, 0, len(entries))
	for _, e := range entries {
		if hidden[e.sec] {
			continue
		}
		out = append(out, e)
	}
	return out
}

// cosAvailHasShengbaoHidden 当前租户是否被裁了盛包专属分区（工作台头提示「换到盛包」用）。
func cosAvailHasShengbaoHidden(tenant string) bool {
	for _, sec := range []string{cosSecBrief, cosSecKPI, cosSecOrders, cosSecAlerts} {
		if cosAvailHiddenFor(tenant, sec) {
			return true
		}
	}
	return false
}
