package app

// COS 主栏功能区 P1 切片（2026-12-27，设计：commitment-os
// docs/plans/2026-12-27-COS-Alma-功能区与整体UI设计.md，创始人拍板左窄导航）。
//
// COS 视图 = 顶栏 + 左窄导航 + 内容区。三个 section：
//   approvals 审批（已落地，卡片复用 cosApprovalCard）
//   todo      待办（GET /v1/tenants/{t}/inbox，L2 处置类在前）
//   brief     今日运营（GET .../app-plugins/shengbao-waylink/operations-brief）
//
// 真值（2026-12-27 实测钉死，别猜）：
//   inbox  → {generated_at, counts{}, levels:{L2,L1}, total,
//             items:[{bucket,ref_type,ref_id,title,summary,priority,
//                     age_minutes,draft_approval_id?,actions,thread}]}
//   brief  → {generated_at, overall:{state,headline,summary,verdict,verdict_label},
//             today_orders:{count,previous_day_count,delta,delta_percent,amount_total},
//             execution:{active_orders,in_progress,signed,signed_rate},
//             workflow:{total,in_progress,manual_pending,by_rule:[{rule,title,total,in_progress}]},
//             priorities:[{severity,category,title,evidence[],action}], sync:{data_fresh,last_sync_at}}
//   brief 只有盛包租户有（app-plugins/shengbao-waylink）；别的租户如实空态，不编数。
//
// 红线：只读聚合 + 既有审批线；不新造写操作；不动 Alma 原有结构。

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// decodeJSONBody 解 JSON 响应体。
func decodeJSONBody(r io.Reader, v any) error { return json.NewDecoder(r).Decode(v) }

// cosAfterLoginMain 主栏视图登录/换租户后的后台拉取：角标数据（待办）与可切租户列表。
func (a *App) cosAfterLoginMain(s *cosPanel) {
	// 控制台模式（平台管理员，无租户上下文）不拉租户业务数据：能力表/数据源探针/
	// 待办都会按 whoami 回落的租户 ID 发请求，被后端按 TENANT_FORBIDDEN 拒绝并留
	// 拒绝日志。只保留 /v1/tenants 列表（平台级只读，租户选择/选择器要用）。
	console := cosConsoleMode(s)
	if !console {
		a.cosTenantCapEnsure(s) // 登录后先加载能力注册表（缓存命中同步生效）
	}
	// 登录/会话恢复后的默认落点走岗位契约 ProfileHome（只在用户尚未选分区时落，
	// 不覆盖深链/已选分区；渲染刷新也不重设）。
	if s != nil && strings.TrimSpace(s.section) == "" {
		a.cosMutateState(s, func() { cosApplyProfileLanding(s) })
	}
	if !console {
		a.cosAvailEnsure(s) // 登录后即探当前租户的数据源可用性（cos_avail.go，幂等）
		go func() {
			want, _ := s.client.tenantInfo()
			in, err := s.client.inbox()
			a.cosMutateState(s, func() {
				if cur, _ := s.client.tenantInfo(); cur != want {
					return // 租户守卫
				}
				if err == nil {
					s.inbox = in
				}
			})
		}()
	}
	go func() {
		ts, err := s.client.listTenants()
		if err != nil {
			return
		}
		// 任务 A.3：上次持久化的租户不可访问时如实提示一次（whoami 已回落第一个）。
		fallback := s.client.consumeTenantFallback()
		a.cosMutateState(s, func() {
			s.tenants = ts
			cur, _ := s.client.tenantInfo()
			for i, t := range ts {
				if t.ID == cur {
					s.tenantIdx = i
					break
				}
			}
			if fallback {
				_, tn := s.client.tenantInfo()
				s.note = "上次的租户已不可访问，已回到：" + tn
			}
		})
	}()
}

// ---- 客户端只读方法 ----

type cosInboxItem struct {
	Bucket          string `json:"bucket"`
	RefType         string `json:"ref_type"`
	RefID           string `json:"ref_id"`
	Title           string `json:"title"`
	Summary         string `json:"summary"`
	Priority        int    `json:"priority"`
	AgeMinutes      int    `json:"age_minutes"`
	DraftApprovalID string `json:"draft_approval_id"`
	// Actions 服务端提供的处置动作（inbox items[].actions[] 真值 2026-12-27 实测：
	// {label, method, endpoint, body}）。创始人 2026-12-27「能处理的就在这个桌面端
	// 处理 不在跳转到web」：客户端按列表渲染按钮+两步确认，确认后 POST 并重拉。
	Actions []cosInboxAction `json:"actions"`
}

// cosInboxAction 服务端驱动的动作描述（见 cosInboxItem.Actions）。
type cosInboxAction struct {
	Label    string         `json:"label"`
	Method   string         `json:"method"`
	Endpoint string         `json:"endpoint"`
	Body     map[string]any `json:"body"`
	// URL 学习中心等只读跳转 action 用：实测 learning 桶 items.actions[] =
	// [{"label":"去学习中心","method":"GET","url":"/admin/learning"}]（无 endpoint）。
	URL string `json:"url"`
}

// cosInboxActionKind 服务端 action 的处置分派（纯函数，测试靶）：
//
//	GET + url           → "jump"（只读跳转，直接开链接）
//	POST + endpoint     → "write"（两步确认后 cosInboxDoAction）
//	其它（字段不全）     → ""（不渲染）
func cosInboxActionKind(act cosInboxAction) string {
	m := strings.ToUpper(strings.TrimSpace(act.Method))
	if m == "GET" && strings.TrimSpace(act.URL) != "" {
		return "jump"
	}
	if m == "POST" && strings.TrimSpace(act.Endpoint) != "" {
		return "write"
	}
	return ""
}

type cosInbox struct {
	Total  int            `json:"total"`
	Levels map[string]int `json:"levels"`
	Items  []cosInboxItem `json:"items"`
}

type cosBriefRule struct {
	Rule       string `json:"rule"`
	Title      string `json:"title"`
	Total      int    `json:"total"`
	InProgress int    `json:"in_progress"`
}

type cosBriefPriority struct {
	Severity string   `json:"severity"`
	Category string   `json:"category"`
	Title    string   `json:"title"`
	Evidence []string `json:"evidence"`
	Action   string   `json:"action"`
}

type cosBrief struct {
	GeneratedAt string `json:"generated_at"`
	Overall     struct {
		State        string `json:"state"`
		Headline     string `json:"headline"`
		Summary      string `json:"summary"`
		Verdict      string `json:"verdict"`
		VerdictLabel string `json:"verdict_label"`
	} `json:"overall"`
	TodayOrders struct {
		Count            int     `json:"count"`
		PreviousDayCount int     `json:"previous_day_count"`
		Delta            int     `json:"delta"`
		DeltaPercent     float64 `json:"delta_percent"`
		AmountTotal      float64 `json:"amount_total"`
		AmountCovered    int     `json:"amount_covered"` // 有金额的单数（PROBE 实测 153）——金额卡副行
		// Trend 真值（PROBE 2026-12-28 盛包实测）：[{date,count}] 近 7 日逐日新单——
		// 指标带迷你趋势的数据源（此前误以为无 history 不画，实数据在场）。
		Trend []struct {
			Date  string `json:"date"`
			Count int    `json:"count"`
		} `json:"trend"`
	} `json:"today_orders"`
	Execution struct {
		ActiveOrders int     `json:"active_orders"`
		InProgress   int     `json:"in_progress"`
		Signed       int     `json:"signed"`
		SignedRate   float64 `json:"signed_rate"`
	} `json:"execution"`
	Workflow struct {
		Total         int            `json:"total"`
		InProgress    int            `json:"in_progress"`
		ManualPending int            `json:"manual_pending"`
		ByRule        []cosBriefRule `json:"by_rule"`
	} `json:"workflow"`
	Priorities []cosBriefPriority `json:"priorities"`
	Sync       struct {
		DataFresh bool   `json:"data_fresh"`
		LastSync  string `json:"last_sync_at"`
	} `json:"sync"`
}

// inbox 拉收件箱（待办）：L2 处置类在前，L1 留痕类在后。
func (c *cosClient) inbox() (*cosInbox, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	return c.inboxFor(tenant)
}

// inboxFor 按显式租户拉待办（换租户时用；不依赖异步更新后的 c.tenant）。
func (c *cosClient) inboxFor(tenant string) (*cosInbox, error) {
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	resp, err := c.do("GET", "/v1/tenants/"+tenant+"/inbox?limit=50", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, cosErrf(resp.StatusCode, "待办拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosInbox
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// brief 拉今日运营总览（盛包数据源；别的租户会 404，调用方如实显示空态）。
func (c *cosClient) brief() (*cosBrief, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	resp, err := c.do("GET", "/v1/tenants/"+tenant+"/app-plugins/shengbao-waylink/operations-brief", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		if resp.StatusCode == 404 {
			return nil, cosErrf(404, "当前租户没有「今日运营」数据源（盛包插件专属）")
		}
		return nil, cosErrf(resp.StatusCode, "今日运营拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosBrief
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- 主栏功能区视图 ----

const (
	cosSecApprovals = "approvals"
	cosSecTodo      = "todo"
	cosSecBrief     = "brief"
)

// cosMainShell 登录后的主栏：顶栏 + 左窄导航 + 内容区。
// cosRoleCanManageConsole 角色门面（2026-12-28 创始人「2 套合成一个 web，角色不同看到的功能不一样」）：
// owner/ops/平台管理员 可进完整控制台与管理能力；viewer（销售经理只读等）不显示控制台与军团入口，
// 只保留工作台/今日工作/跟单/AI/运营/异常/订单/分析等只读或本岗功能。
func cosRoleCanManageConsole(s *cosPanel) bool {
	if s == nil || s.client == nil {
		return false
	}
	role := strings.ToLower(strings.TrimSpace(s.client.role))
	return role == "owner" || role == "ops" || s.client.platform
}

// cosRoleCanWriteCard owner/ops（后端 require_card_writer 同口径）；viewer 只读。
// 巡检触发 / AI 摘要 / 排布 Excel 预览入口都只对这一档显示。
func cosRoleCanWriteCard(s *cosPanel) bool {
	if s == nil || s.client == nil {
		return false
	}
	role := strings.ToLower(strings.TrimSpace(s.client.role))
	return role == "owner" || role == "ops"
}

// cosApplyProfileLanding 空分区时落岗位默认落点 ProfileHome（owner = 全域工作台分区，
// 平台管理员 = 系统管理台）；已有分区不覆盖（用户已选分区/深链/详情路由不被刷新重置）。
// 返回是否发生落点。
func cosApplyProfileLanding(s *cosPanel) bool {
	if s == nil || strings.TrimSpace(s.section) != "" {
		return false
	}
	// 2026-12-30 Orca 对齐：盛包等非无人车租户默认落统一「工作台」（对话主场），
	// 不再先落旧「我的工作」页；无人车保留 ProfileHome（其「工作台」是盛包专属，不可落）。
	if !cosTenantIsUnmanned(s) {
		if cosRoleProfileOf(s) == cosProfilePlatform {
			s.section = cosSecPlatformAdmin
		} else {
			s.section = cosSecInbox
		}
		return true
	}
	s.section = ProfileHome(cosRoleProfileOf(s))
	return true
}

func (a *App) cosMainShell(c *ui.Context, s *cosPanel, p *theme.Palette) {
	// 标题带（cosOrcaHeader）宽度感知（C-03）：按窗口宽扣除实际侧栏占用，窄屏据此折叠页签/动作。
	if c != nil {
		if winW, _ := c.Size(); winW > 0 {
			defer cosSetHeaderFrameW(winW - a.artSidebarOccupied())()
		}
	}
	// 能力注册表（去租户硬分支）：缓存命中同步生效；未命中异步拉取，失败回退旧判定。
	// 控制台模式用平台导航（cosConsoleNav），不读回落租户的能力表。
	if !cosConsoleMode(s) {
		a.cosTenantCapEnsure(s)
	}
	// 首次进入/刷新空分区：按岗位契约落 ProfileHome（owner = 全局工作台分区，
	// 平台管理员 = 系统管理台）；已有分区不覆盖（用户选择/详情路由保持）。
	cosApplyProfileLanding(s)
	// 每租户首次进入探一次数据源可用性（cos_avail.go；幂等）；控制台模式不探租户业务数据源。
	if !cosConsoleMode(s) {
		a.cosAvailEnsure(s)
		cosConsoleDrillClear() // 退出控制台模式即清「目标租户」选择（cos_console_drill.go）
	}
	a.cosPaletteKey(c, s) // ⌘K 搜索/命令面板（cos_palette.go）
	// 统一 Runtime 深链（#/work-item/:id、#/approval/:id、#/alert/:id、#/receipt/:id、#/work-inbox?筛选）：
	// 先绑定登录会话作用域（首帧不重置已开覆盖层/深链），再应用深链；只 replaceState，不刷新页面（H-20270102-02）。
	a.cosRTBindSession(s)
	a.cosRTSyncDeepLink(s)
	ui.Column(c).Fill().Children(func() {
		// 顶栏对齐 Alma 标题带（度量参考 mainpane.go topBar/topBarH，不搬它的结构）：
		// 同高、垂直居中，文字走标题带字阶（textSm/500/Foreground）。
		ui.Row(c).FillWidth().Height(topBarH).Shrink(0).Padding(0, 12, 0, 12).AlignItems(ui.Center).
			Background(p.Background).BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.75)).
			Shadow(0, 1, 2, 0, p.Border.Alpha(0.16)).DragWindow().Children(func() {
			_, tname := s.client.tenantInfo()
			who, _, _ := s.client.cosWhoAmI()
			rl := s.client.cosRoleDisplay()
			ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(7).Children(func() {
				if !cosWorkbenchSidebarActive() {
					a.cosScopePill(c, p, false)
				}
				if strings.TrimSpace(tname) != "" {
					ui.Text(c, tname).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
					ui.Text(c, "·").FontSize(textXs).TextColor(p.MutedForeground.Alpha(0.6)).Shrink(0)
				}
				if strings.TrimSpace(who) != "" {
					ui.Text(c, who).FontSize(textSm).LineHeight(lhSm).FontWeight(600).TextColor(p.Foreground).
						MinWidth(0).MaxLines(1).Ellipsis("…")
				}
				if strings.TrimSpace(rl) != "" {
					ui.Text(c, rl).FontSize(textXs).FontWeight(500).TextColor(p.MutedForeground).
						Padding(2, 7).Radius(999).Background(p.Muted.Alpha(0.65)).Shrink(0).MaxLines(1)
				}
			})
			ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(6).Children(func() {
				if cosRTRuntimeEntryVisible() {
					cosTopGhostButton(c, s.key("runtime-inbox"), "收件箱", cosRTEnsure().Open, cosIRuntimeInbox, p, func() {
						a.cosRTOpenFromTopbar(s)
					})
				}
				cosTopGhostButton(c, s.key("topbar-search"), "搜索", false, luSearch, p, func() {
					a.cosPaletteOpen(s)
				})
				cosTopRefreshButton(c, s.key("refresh"), "刷新", s.loading, p, func() { a.cosRefreshMain(s) })
				// 控制台模式隐藏「设置」（租户设置页在无租户上下文下几乎都不可用）；
				// 平台管理员进入租户视图时，顶栏常驻「← 系统管理」返回入口。
				if !cosConsoleMode(s) {
					settingsActive := s.section == cosSecSettings || cosSettingsContains(s.section)
					cosTopGhostButton(c, s.key("settings"), "设置", settingsActive, cosSectionIcon(cosSecSettings), p, func() {
						a.cosEnterSection(s, cosSecSettings)
					})
				}
				if s.client != nil && s.client.platform && !cosConsoleMode(s) {
					cosTopGhostButton(c, s.key("back-system"), "← 系统管理", false, nil, p, func() {
						a.cosBackToPlatformConsole(s)
					})
				}
				// 换租户只对平台管理员开放（ProfileCanSwitchTenant）；租户岗位隐藏。
				if ProfileCanSwitchTenant(cosRoleProfileOf(s)) {
					a.cosTopbarTenantMenu(c, s)
				}
				cosTopGhostButton(c, s.key("logout"), "退出", false, nil, p, func() { a.cosLogout(s) })
			})
		})
		a.cosPaletteOverlay(c, s, p)     // ⌘K 面板浮层（open 才画）
		a.cosTreatOverlay(c, s, p)       // 统一处理窗口（open 才画；详情/动作/下一件都在这里）
		a.cosOrderPatrolOverlay(c, s, p) // 订单巡检 Bot 报告（open 才画）
		// 主体：导航 | 内容（MinWidth(0)：Grow Row 缺它会保 min-content 宽顶出窗口右缘，创始人 2026-12-27 真机报）
		ui.Row(c).Grow(1).MinHeight(0).MinWidth(0).FillWidth().Children(func() {
			// 分区菜单统一在左工作区（cosSidebarNav，三个侧栏模式一致）。
			// 2026-12-30：去掉这里的 cosNavRail 备用导航——它在 prod 的 Herdr 侧栏模式下
			// 没有显示出来，导致承诺 OS 页面没有任何分区入口；左栏已固定显示 COS 导航。
			ui.Column(c.Key("cos-content")).Grow(1).MinWidth(0).FillHeight().Clip().Children(func() {
				// 控制台模式 + 租户级分区：内容顶部挂「目标租户」选择器（cos_console_drill.go）。
				if cosConsoleMode(s) && cosConsoleTenantSection(s.section) {
					a.cosConsoleDrillBar(c, s, p)
				}
				// 按租户数据源自动裁剪（cos_avail.go）：当前分区对本租户不可用 → 一行小字提示
				// （不再铺满屏「换到盛包」大空态）。
				curT, _ := s.client.tenantInfo()
				if cosSectionHiddenForMain(curT, s.section) {
					cosEmptyLine(c, p, cosAvailHiddenHint(s.section))
				} else if cosRTRuntimeEntryVisible() && cosRTEnsure().Open {
					// 统一 Runtime 共享壳覆盖层（同区域切换，不跳页；关闭后回到原分区原位置）。
					a.cosRTOverlay(c, s, p)
				} else {
					switchLabel := ""
					if s.section != cosSecInbox {
						switchLabel = "回到工作台"
					}
					a.cosSectionBoundary(c, s, p, "main:"+s.section, "这个页面", 0, switchLabel, cosSecInbox, func() {
						a.cosSettingsBreadcrumb(c, s, p)
						a.cosCoachStrip(c, s, p)
						switch s.section {
						case cosSecSettings:
							// 无人车进新统一壳设置首页；其它租户保持既有设置页。
							a.cosSettingsHomeContent(c, s, p)
						case cosSecPlatformAdmin:
							a.cosPlatformAdminContent(c, s, p)
						case cosSecWork:
							a.cosMyWorkContent(c, s, p)
						case cosSecKanban:
							a.cosKanbanContent(c, s, p)
						case cosSecFollow:
							a.cosFollowContent(c, s, p)
						case cosSecAI:
							a.cosAIContent(c, s, p)
						case cosSecTodo:
							a.cosTodoContent(c, s, p)
						case cosSecMentions:
							if cosTenantIsUnmanned(s) {
								a.cosmentionsContent(c, s, p)
							} else {
								// 通知归档（非无人车）= 右栏「通知」模块：主区保持会话，消息就地看、就地处理。
								a.cosUnifiedWorkbenchContent(c, s, p)
							}
						case cosSecBrief:
							if cosTenantIsUnmanned(s) {
								// 无人车：今日运营套进统一工作台壳（主区=今日运营，右栏=真实模块）。
								a.cosUVDWorkbenchContent(c, s, p)
							} else {
								// 2026-12-30 创始人确认「功能模块全移右栏」：主区只留会话；
								// 看板在右栏显示（cosWBRightTabsPanel 按 section 选 cosWorkbenchBoardView）。
								a.cosUnifiedWorkbenchContent(c, s, p)
							}
						case cosSecInbox:
							a.cosUnifiedWorkbenchContent(c, s, p)
						case cosSecAnalysis:
							if cosTenantIsUnmanned(s) {
								a.cosUVDWorkbenchContent(c, s, p)
							} else {
								// 分析 = 右栏模块（主区会话不动）。
								a.cosUnifiedWorkbenchContent(c, s, p)
							}
						case cosSecKPI:
							a.coskpiContent(c, s, p)
						case cosSecCustomers:
							if cosTenantIsUnmanned(s) {
								a.cosUVDWorkbenchContent(c, s, p)
							} else {
								// 客户 = 右栏模块（主区会话不动）。
								a.cosUnifiedWorkbenchContent(c, s, p)
							}
						case cosSecInventory:
							if cosTenantIsUnmanned(s) {
								a.cosUVDWorkbenchContent(c, s, p)
							} else {
								// 库存 = 右栏模块（主区会话不动）。
								a.cosUnifiedWorkbenchContent(c, s, p)
							}
						case cosSecOrders:
							if cosTenantIsUnmanned(s) {
								a.cosUVDWorkbenchContent(c, s, p)
							} else {
								// 订单 = 右栏模块（主区会话不动）。
								a.cosUnifiedWorkbenchContent(c, s, p)
							}
						case cosSecAlerts:
							a.cosalertsContent(c, s, p)
						case cosSecOpsAlerts:
							if cosTenantIsUnmanned(s) {
								a.cosUVDWorkbenchContent(c, s, p)
							} else {
								a.cosOpsAlertsContent(c, s, p)
							}
						case cosSecNotify:
							if cosTenantIsUnmanned(s) {
								a.cosUVDWorkbenchContent(c, s, p)
							} else {
								a.cosNotifyContent(c, s, p)
							}
						case cosSecRules:
							a.cosrulesContent(c, s, p)
						case cosSecApprovalCenter:
							a.cosapprovalcenterContent(c, s, p)
						case cosSecSources:
							a.cossourcesContent(c, s, p)
						case cosSecConnectors:
							a.cosconnectorsContent(c, s, p)
						case cosSecCapabilities:
							a.coscapabilitiesContent(c, s, p)
						case cosSecPluginTools:
							a.cospluginToolsContent(c, s, p)
						case cosSecWorkLedger:
							if cosTenantIsUnmanned(s) {
								a.cosUVDWorkbenchContent(c, s, p)
							} else {
								a.cosWLContent(c, s, p)
							}
						case cosSecAutomations:
							a.cosAutomationsContent(c, s, p)
						case cosSecWorkflows:
							a.cosWorkflowsContent(c, s, p)
						case cosSecApps:
							a.cosAppsContent(c, s, p)
						case cosSecNotices:
							a.cosNoticesContent(c, s, p)
						case cosSecWorkspaceFiles:
							if cosTenantIsUnmanned(s) {
								a.cosUVDWorkbenchContent(c, s, p)
							} else {
								// 资料 = 右栏模块（主区会话不动）。
								a.cosUnifiedWorkbenchContent(c, s, p)
							}
						case cosSecProprietary:
							a.cosProprietaryContent(c, s, p)
						case cosSecOnboarding:
							a.cosOnboardingContent(c, s, p)
						case cosSecOrderMonitor:
							a.cosOrderMonitorContent(c, s, p)
						case cosSecConfigCenter:
							a.cosConfigCenterContent(c, s, p)
						case cosSecSystem:
							a.cosSystemContent(c, s, p)
						case cosSecSysExtra:
							a.cosSystemExtraContent(c, s, p)
						case cosSecSsoGroups:
							a.cosSsoGroupsContent(c, s, p)
						case cosSecOpsIntel:
							if cosTenantIsUnmanned(s) {
								a.cosOpsIntelContent(c, s, p)
							} else {
								// 运维与智能 = 右栏模块（主区会话不动），与全部任务/分析/资料同一新壳模板。
								a.cosUnifiedWorkbenchContent(c, s, p)
							}
						case cosSecLlmGateway:
							a.cosLlmGatewayContent(c, s, p)
						case cosSecMy2FA:
							a.cosMy2FAContent(c, s, p)
						case cosSecVehicles:
							if cosTenantIsUnmanned(s) {
								a.cosUVDWorkbenchContent(c, s, p)
							} else {
								a.cosvehiclesContent(c, s, p)
							}
						case cosSecReconcile:
							if cosTenantIsUnmanned(s) {
								a.cosUVDWorkbenchContent(c, s, p)
							} else {
								a.cosreconcileContent(c, s, p)
							}
						case cosSecPlan:
							if cosTenantIsUnmanned(s) {
								a.cosUVDWorkbenchContent(c, s, p)
							} else {
								a.cosplanContent(c, s, p)
							}
						case cosSecPatrol:
							if cosTenantIsUnmanned(s) {
								a.cosUVDWorkbenchContent(c, s, p)
							} else {
								cosEmptyLine(c, p, "「巡检」仅无人车租户可用。")
							}
						case cosSecBilling:
							if cosTenantIsUnmanned(s) {
								a.cosUVDWorkbenchContent(c, s, p)
							} else {
								a.cosbillingContent(c, s, p)
							}
						case cosSecVehicleOps:
							if cosTenantIsUnmanned(s) {
								a.cosUVDWorkbenchContent(c, s, p)
							} else {
								a.cosVehicleOpsContent(c, s, p)
							}
						case cosSecMembers:
							a.cosmembersContent(c, s, p)
						case cosSecLearning:
							a.coslearningContent(c, s, p)
						case cosSecLedger:
							a.cosledgerContent(c, s, p)
						case cosSecBoard:
							if cosTenantIsUnmanned(s) {
								a.cosUVDWorkbenchContent(c, s, p)
							} else {
								// 全部任务/流程看板/按规则/Agent 改进/跟单 = 右栏模块（主区会话不动）。
								a.cosUnifiedWorkbenchContent(c, s, p)
							}
						case cosSecChatImport:
							// 对话转任务（聊天/会议记录 → 候选任务 → 人审）：全页，不写平台。
							a.cosChatImportContent(c, s, p)
						// 无人车「工作台」= 今日运营（真实任务与车辆）套统一壳；盛包=岗位首页（cosRoleHomeContent）。
						case cosSecWorkbench:
							if cosTenantIsUnmanned(s) {
								a.cosUVDWorkbenchContent(c, s, p)
							} else {
								a.cosWorkbenchHomeContent(c, s, p)
							}
						default:
							// 默认=工作台（运营视角 IA：运营 80% 时间在这）；审批双栏从
							// 工作台「详情」进入（2'6 闭环照旧可达）。
							a.cosUnifiedWorkbenchContent(c, s, p)
						}
					})
				}
				// 操作反馈 toast（右下角，4 秒自动消失）：在常驻对话条上方。
				a.cosToastView(c, s, p)
				a.cosAskDockView(c, s, p)
			})
		})
	})
}

// cosAskDockView 分区底部对话区（单 X）：展开=消息流抽屉，收起=单行输入。
// 单独成方法：统一工作台壳下显式打开 Alma 抽屉的回归测试直接渲染它，
// 不必为测一个显示门控去铺整张主壳（cosMainShell）。
func (a *App) cosAskDockView(c *ui.Context, s *cosPanel, p *theme.Palette) {
	// 底部常驻对话框：每个分区内容区底部固定，始终可见。
	// 例外：AI 助手分区正在与某个小诺助手对话时，该页自带输入条，
	// 再画全局「COS 助手」对话框就会出现两个输入框，故隐藏。
	askSt := cosAskGet()
	showAskDock := cosAskDockVisible(s.section, cosAIGet())
	// 统一工作台壳（盛包会话工作区 / 无人车今日运营）各视图属于同一工作台：
	// 不再在底部叠旧「问 COS 助手…」输入框（盛包自带会话输入区；无人车主区是
	// 今日运营、无会话输入，不再重复挂旧底栏）。
	if showAskDock && cosWorkbenchSidebarActive() {
		showAskDock = false
	}
	// 显式打开的 Alma 线程抽屉（「按 SOP 问助手」「诊断」「教练」等走
	// cosAskOpenFor）= 用户主动发起的对话：统一工作台壳平时不挂常驻底栏，
	// 但不能连这个已打开的抽屉也藏掉——否则线程已建、屏幕无反馈，引用/复制
	// 按钮与引用卡也无法触达（PR #4 入口可达性）。数据助手（mode=data）与
	// 未打开状态不进这个例外，统一壳现有行为不变。
	if askSt.open && askSt.mode != "data" {
		showAskDock = true
	}
	if !showAskDock {
		return
	}
	if askSt.open {
		a.cosAskDrawerView(c, s, p)
	} else {
		a.cosAskBarView(c, s, p)
	}
}

// cosNavRail 左窄导航：八分区 + 角标。
// 角标口径（钉死，2026-12-27 阶段一；2026-12-28 下沿补提及我；2'7 改待办）：
// 角标=需要你处理的条数——审批=待批数、
// 待办=L2 处置数+通知三桶（待回复/接力闸/待复核）之和（去重：三桶项已是 L2
// 不重复计；计数来自已加载 items，limit 50 超出部分不计）、
// 报警=失败巡检数、提及我=未读提及数（本地已读记忆，打开分区即清零）；
// 其余分区无角标。
func (a *App) cosNavRail(c *ui.Context, s *cosPanel, p *theme.Palette) {
	nav := ui.Column(c.Key("cos-nav")).Shrink(0).Width(132).FillHeight().Padding(8, 6, 8, 8).
		BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
	nav.Children(func() {
		a.cosNavListRows(c, s, p)
		a.cosNavBottomRows(c, s, p)
	})
}

// cosNavEntry 导航一行；group 非空=属于该折叠组（运营与分析 / 车辆运营）。
type cosNavEntry struct {
	sec   string
	label string
	badge int
	group string
}

const (
	cosNavGroupOps     = "运营与分析"
	cosNavGroupVehicle = "车辆运营"
	cosNavGroupAlma    = "小诺助理"
)

// cosNavGroupOpen 组展开态；默认全部收起；当前 section 属于某组时该组显示为展开。
// cosNavGroupCollapsed 记录用户主动收起当前激活组（点组头切换用）。
var cosNavGroupOpen = map[string]bool{}
var cosNavGroupCollapsed = map[string]bool{}

// cosNavItemBadge 单个导航项的角标（口径同旧 cosNavList：审批/待办/报警/通知/提及）。
func cosNavItemBadge(s *cosPanel, sec string) int {
	switch sec {
	case cosSecWorkbench:
		return cosWorkbenchBadgeTotal(s)
	case cosSecMentions:
		// 2026-12-30：下个角色被 @ 后，通知归档要看得到未读角标（原来新 IA 没角标，
		// 催办消息只躺在列表里、不打开就发现不了）。进入分区不再自动清零，
		// 按本地已读记忆与已加载条目计数，逐条查看/操作或「全部标为已读」才减。
		return cosMentionsUnread(s)
	case cosSecAlerts:
		ab := 0
		if st := cosalertsSt; st != nil && st.data != nil {
			for _, n := range st.data.Wf.Notifications {
				if n.Status != "ok" {
					ab++
				}
			}
		}
		return ab
	case cosSecOpsAlerts:
		return cosOpsAlertsBadgeCount(s)
	case cosSecNotify:
		return cosNotifyBadgeCount(s)
	}
	return 0
}

// cosNavList 侧栏导航：按租户/岗位分流（2026-12-30 订单任务闭环台原型 v1）。
//   - 无人车租户（cosTenantIsUnmanned）：真实功能列表（cosUVDNavItems），不再走旧全量导航；
//   - 其它租户：新 IA（cos_ia_pages.go 的 cosIANavList）——非 owner/platform 按岗位
//     ProfileNav/ProfileMore，owner/platform 不裁剪走全量新结构。
//
// ProfileHides/ProfileAllows 只收口导航/⌘K 可见性，不拦截 cosEnterSection 的程序化/详情跳转。
func cosNavList(s *cosPanel) []cosNavEntry {
	if cosTenantIsUnmanned(s) {
		return cosUVDNavList()
	}
	return cosIANavList(s)
}

// cosUVDNavList 无人车侧栏真实功能列表（cosUVDNavItems 映射为导航行，无折叠组、无盛包专属分区）。
func cosUVDNavList() []cosNavEntry {
	out := make([]cosNavEntry, 0, len(cosUVDNavItems))
	for _, it := range cosUVDNavItems {
		out = append(out, cosNavEntry{sec: it.sec, label: it.label})
	}
	return out
}

// —— 下面是旧折叠组导航（运营与分析 / 车辆运营）子系统。2026-12-30 起无人车改走
// cosUVDNavItems（真实功能列表）、盛包改走 cosIANavRows，旧全量导航 cosLegacyNavList
// 已删除；这些折叠组函数不再渲染任何侧栏，仅保留给既有守卫测试（cos_nav_settings_test.go
// 直接测 cosNavGroupExpanded/cosNavGroupAllHidden；btn_guard_test.go 登记 cosNavGroupHeader
// 为非文本按钮）。如后续清理，需同步删这些守卫断言。

// cosNavGroupEntries 返回某折叠组的成员（不含小组头）。
func cosNavGroupEntries(group string) []cosNavEntry {
	out := []cosNavEntry{}
	// 用一个最小 panel 不依赖 badge；直接复用纯表（badge=0）。
	switch group {
	case cosNavGroupOps:
		for _, x := range []struct{ sec, label string }{
			{cosSecFollow, "跟单"}, {cosSecOrderMonitor, "订单监控"}, {cosSecBoard, "流程看板"},
			{cosSecKPI, "运营 KPI"}, {cosSecLearning, "学习闭环"}, {cosSecLedger, "决策账"}, {cosSecProprietary, "专有智能账"},
		} {
			out = append(out, cosNavEntry{sec: x.sec, label: x.label, group: group})
		}
	case cosNavGroupVehicle:
		for _, x := range []struct{ sec, label string }{
			{cosSecVehicles, "车辆"}, {cosSecPlan, "排布"}, {cosSecReconcile, "对账"},
			{cosSecBilling, "计费"}, {cosSecVehicleOps, "线路车效"},
		} {
			out = append(out, cosNavEntry{sec: x.sec, label: x.label, group: group})
		}
	}
	return out
}

func cosNavGroupContains(group, sec string) bool {
	for _, e := range cosNavGroupEntries(group) {
		if e.sec == sec {
			return true
		}
	}
	return false
}

// cosNavGroupForSection 返回 section 所属折叠组（不属于返回空）。
func cosNavGroupForSection(sec string) string {
	for _, g := range []string{cosNavGroupOps, cosNavGroupVehicle} {
		if cosNavGroupContains(g, sec) {
			return g
		}
	}
	return ""
}

// cosNavGroupExpanded 当前组是否展开：默认收起；当前 section 属于该组时自动展开
// （从设置/⌘K/深链进入也能看到当前高亮）；用户主动点组头可收起。
func cosNavGroupExpanded(group, sec string) bool {
	if cosNavGroupCollapsed[group] {
		return false
	}
	return cosNavGroupOpen[group] || cosNavGroupContains(group, sec)
}

// cosProfileMoreHasSection 本岗位的「更多」组是否含该 section。
func cosProfileMoreHasSection(p cosRoleProfile, sec string) bool {
	for _, e := range ProfileMore(p) {
		if e.Sec == sec {
			return true
		}
	}
	return false
}

// cosProfileMoreExpanded 岗位「更多」组是否展开：默认收起；用户点开或当前分区属于
// 本岗位 More 时展开（用户主动收起可覆盖）。
func cosProfileMoreExpanded(s *cosPanel, p cosRoleProfile) bool {
	if cosNavGroupCollapsed[cosNavGroupMore] {
		return false
	}
	if cosNavGroupOpen[cosNavGroupMore] {
		return true
	}
	return s != nil && cosProfileMoreHasSection(p, s.section)
}

// cosNavGroupExpandedFor 单组展开判定：岗位「更多」按当前岗位的 More 表，其余沿用旧口径。
func cosNavGroupExpandedFor(s *cosPanel, group string) bool {
	if group == cosNavGroupMore {
		return cosProfileMoreExpanded(s, cosRoleProfileOf(s))
	}
	sec := ""
	if s != nil {
		sec = s.section
	}
	return cosNavGroupExpanded(group, sec)
}

// cosNavEntriesAllHidden 一组导航项是否对当前租户全部不可用。
func cosNavEntriesAllHidden(tenant string, entries []cosNavEntry) bool {
	if len(entries) == 0 {
		return false
	}
	for _, e := range entries {
		if !cosNavEntryHidden(tenant, e.sec) {
			return false
		}
	}
	return true
}

// cosNavGroupAllHidden 组内成员是否对当前租户全部不可用（如盛包看车辆运营）。
func cosNavGroupAllHidden(tenant, group string) bool {
	entries := cosNavGroupEntries(group)
	if len(entries) == 0 {
		return false
	}
	for _, e := range entries {
		if !cosNavEntryHidden(tenant, e.sec) {
			return false
		}
	}
	return true
}

// cosNavEntryHidden 导航项是否应对当前租户禁用（与可用性探针口径一致）。
func cosNavEntryHidden(tenant, sec string) bool {
	if cosAvailHiddenFor(tenant, sec) {
		return true
	}
	if sec == cosSecFollow && cosAvailHiddenFor(tenant, cosSecOrders) {
		return true
	}
	return false
}

// cosNavGroupHeader 折叠组头（26px 行高，沿用旧「分析」组头样式）。
// 2026-12-29 创始人「不可用的就不要显示了」：全隐藏组连组头一起不渲染（调用方跳过）。
func (a *App) cosNavGroupHeader(c *ui.Context, s *cosPanel, p *theme.Palette, group string) {
	expanded := cosNavGroupExpandedFor(s, group)
	hdr := ui.ButtonBase(c.Key("cos-nav-group-"+group)).FillWidth().Shrink(0).
		Height(26).Radius(6).Padding(0, 8).AlignItems(ui.Center).Label(group).Margin(0, 2, 2, 0)
	ink := p.MutedForeground.Alpha(0.85)
	if hdr.Hovered() {
		hdr.Background(p.Muted.Alpha(0.45))
		ink = p.Foreground
	}
	hdr.Children(func() {
		arrow := "▸"
		if expanded {
			arrow = "▾"
		}
		ui.Text(c, group).Grow(1).MinWidth(0).TextAlign(ui.Start).FontSize(textXs).FontWeight(600).TextColor(ink).MaxLines(1)
		ui.Text(c, arrow).FontSize(textXs).TextColor(p.MutedForeground.Alpha(0.65)).Shrink(0).MaxLines(1)
	})
	if hdr.Clicked() {
		if expanded {
			cosNavGroupCollapsed[group] = true
			delete(cosNavGroupOpen, group)
		} else {
			delete(cosNavGroupCollapsed, group)
			cosNavGroupOpen[group] = true
		}
	}
}

// cosNavListRows 侧栏导航行：非无人车走新 IA 分组导航（cosIANavRows）；无人车渲染
// 真实功能列表（cosUVDNavItems，无折叠组、无盛包专属分区）。可用性判定（cosNavEntryHidden）
// 与探针/回退逻辑不变。
func (a *App) cosNavListRows(c *ui.Context, s *cosPanel, p *theme.Palette) {
	curT, _ := s.client.tenantInfo()
	// 平台控制台模式（cos_console.go）：只渲染系统级导航，不渲染租户业务分区。
	if cosConsoleMode(s) {
		a.cosConsoleNavRows(c, s, p)
		return
	}
	if cosTenantIsUnmanned(s) {
		for _, it := range cosUVDNavItems {
			if cosNavEntryHiddenFor(s, curT, it.sec) {
				continue
			}
			a.cosNavRow(c, s, p, it.sec, it.label, cosNavItemBadge(s, it.sec))
		}
	} else {
		a.cosIANavRows(c, s, p)
	}
	// 对话转任务：最小导航入口（不进 cosNavList/cosUVDNavItems，保留既有导航表与守卫计数）。
	if cosChatImportNavVisible(s) {
		a.cosNavRow(c, s, p, cosSecChatImport, "对话转任务", 0)
	}
}

// cosNavBottomRows 侧栏底部：小诺助理折叠组 + 分隔线 + 设置入口（所有角色可见）。
// 控制台模式不渲染（平台管理员在系统管理里不需要租户侧的小诺助理入口）。
func (a *App) cosNavBottomRows(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if cosConsoleMode(s) {
		return
	}
	ui.Box(c).FillWidth().Height(1).Shrink(0).Background(p.Border).Margin(8, 4, 8, 4)
	almaOpen := cosNavGroupOpen[cosNavGroupAlma]
	hdr := ui.ButtonBase(c.Key("cos-nav-group-"+cosNavGroupAlma)).FillWidth().Shrink(0).
		Height(26).Radius(6).Padding(0, 8).AlignItems(ui.Center).Label(cosNavGroupAlma).Margin(0, 2, 2, 0)
	ink := p.MutedForeground.Alpha(0.85)
	if hdr.Hovered() {
		hdr.Background(p.Muted.Alpha(0.45))
		ink = p.Foreground
	}
	hdr.Children(func() {
		arrow := "▸"
		if almaOpen {
			arrow = "▾"
		}
		ui.Text(c, cosNavGroupAlma).Grow(1).MinWidth(0).TextAlign(ui.Start).FontSize(textXs).FontWeight(600).TextColor(ink).MaxLines(1)
		ui.Text(c, arrow).FontSize(textXs).TextColor(p.MutedForeground.Alpha(0.65)).Shrink(0).MaxLines(1)
	})
	if hdr.Clicked() {
		cosNavGroupOpen[cosNavGroupAlma] = !almaOpen
	}
	if almaOpen {
		a.cosAlmaLinkRow(c, s, p, "ask", "COS 助手", "查 COS 台账（只读真值）", cosIAsk, func() {
			a.cosOpenCurrentAskInAlma(s)
		})
		a.cosAlmaLinkRow(c, s, p, "duty", "COS 值班", "打开 COS 值班机器人（小诺会话）", cosIDuty, func() {
			a.cosOpenDutyInAlma(s)
		})
		a.cosAlmaLinkRow(c, s, p, "digest", "深挖今天", "开小诺协作房间深挖今日摘要与 Top 报警", cosIDigest, func() {
			a.cosEnterSection(s, cosSecWorkbench)
			a.cosDigestStart(s)
		})
		a.cosAlmaLinkRow(c, s, p, "board", "看板", "打开跟进看板（查看已交事项与进展）", cosIBoard, func() {
			a.cosOpenBoardPage()
		})
		// 集成审阅：Alma 通用外壳/军团入口只对 owner（ProfileShowsAlmaChrome）；
		// 非 owner 租户岗位（含 ops/finance…）不再显示军团。
		if ProfileShowsAlmaChrome(cosRoleProfileOf(s)) {
			a.cosAlmaLinkRow(c, s, p, "legion", "军团", "打开军团（项目工作区里多 Agent 并行）", cosILegion, func() {
				a.cosOpenLegionPage()
			})
		}
	}
}

// cosSidebarNav 左工作区分区菜单（COS 视图活跃时左栏显示分区列表）。
func (a *App) cosSidebarNav(c *ui.Context, p *theme.Palette) {
	s := cosMainSt
	if s == nil {
		return
	}
	// 只保留左侧标题；外层 Orvia 是唯一返回入口（避免与顶部头像重复的返回按钮）。
	sbTitle := "分区导航"
	if cosConsoleMode(cosMainSt) {
		sbTitle = "系统导航"
	}
	ui.Row(c).FillWidth().Shrink(0).Padding(10, 12, 6, 12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, sbTitle).FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground.Alpha(0.85)).Grow(1).MinWidth(0).MaxLines(1)
	})
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(4, 8, 10, 8).Children(func() {
			a.cosNavListRows(c, s, p)
			a.cosNavBottomRows(c, s, p)
		})
	})
}

func (a *App) cosNavRow(c *ui.Context, s *cosPanel, p *theme.Palette, sec, label string, badge int) {
	active := s.section == sec
	b := ui.ButtonBase(c.Key("cos-nav-"+sec)).FillWidth().Shrink(0).Height(30).Radius(6).Padding(0, 8).
		Gap(6).AlignItems(ui.Center).Label(label).Margin(0, 0, 2, 0).
		BorderWidth(2, 0, 0, 0)
	ink := p.Foreground.Alpha(0.76)
	if active {
		b.BorderColor(p.Primary)
		b.Background(p.Primary.Alpha(0.10))
		ink = p.Foreground
	} else {
		b.BorderColor(p.Border.Alpha(0))
		if b.Hovered() {
			b.Background(rowHover(p))
			ink = p.Foreground
		}
	}
	iconInk := p.MutedForeground
	if active {
		iconInk = cosPrimaryInk(p)
	}
	b.Children(func() {
		ui.Icon(c, cosSectionIcon(sec)).Size(14, 14).Shrink(0).TextColor(iconInk)
		w := ui.Text(c, label).Grow(1).MinWidth(0).TextAlign(ui.Start).FontSize(textSm).TextColor(ink).MaxLines(1)
		if active || badge > 0 {
			w.FontWeight(600)
		}
		if badge > 0 {
			sbCountBadge(c, p, itoa(badge), p.MutedForeground)
		}
	})
	if b.Clicked() {
		if sec == cosSecRules {
			cosrulesGetState().focus = ""
		}
		a.cosEnterSection(s, sec)
	}
}

// cosBackToPlatformConsole 平台管理员从租户视图回系统管理：Web 先清租户 cookie 再回 /（网关
// 会按平台身份落到 ?open=platform-admin 控制台）；桌面端直接切回系统管理分区。
func (a *App) cosBackToPlatformConsole(s *cosPanel) {
	if cosWebMode() {
		cosWebWriteCookie(cosAlmaTenantCookie, "", 0)
		cosWebNavigate("/")
		return
	}
	if st := cosPlatformAdminGetState(); st != nil {
		st.tab = "tenants"
		st.confirm, st.actErr, st.note = "", "", ""
	}
	if s != nil {
		a.cosEnterSection(s, cosSecPlatformAdmin)
	}
}

// cosTopbarTenantMenu 顶栏「换租户」下拉：普通账号列出可切换租户；平台管理员
// 额外给「系统管理 · 租户管理」入口（直接进租户管理 tab），Web 下再给「全部租户…」。
func (a *App) cosTopbarTenantMenu(c *ui.Context, s *cosPanel) {
	// 换租户只对平台管理员开放（ProfileCanSwitchTenant）；租户岗位（含 owner）不渲染。
	if !ProfileCanSwitchTenant(cosRoleProfileOf(s)) {
		return
	}
	_, curID := s.client.tenantInfo()
	ui.PopoverMenuButton(c, "换租户", func(m *ui.Menu) {
		for _, t := range s.tenants {
			it := m.Item(t.Name).Checked(t.ID == curID)
			if it.Chosen() {
				picked := t
				if cosWebMode() && s.client.platform {
					cosWebWriteCookie(cosAlmaTenantCookie, picked.ID, 28800)
					cosWebNavigate("/?tenant=" + picked.ID)
					return
				}
				a.cosSetTenant(s, picked)
			}
		}
		if s.client != nil && s.client.platform {
			if m.Item("系统管理 · 租户管理").Chosen() {
				if cosWebMode() {
					// 创始人 2026-12-29：回全局系统管理台要先清租户 cookie，否则网关按 cookie
					// 仍路由到租户实例；清完整页回 /，网关（feat/platform-admin-console）
					// 会把平台管理员带 ?open=platform-admin 引到全局控制台。
					cosWebWriteCookie(cosAlmaTenantCookie, "", 0)
					cosWebNavigate("/")
					return
				}
				// 非 Web（桌面端）：无 cookie/网关语义，页内直接切到租户管理 tab。
				if st := cosPlatformAdminGetState(); st != nil {
					st.tab = "tenants"
					st.confirm, st.actErr, st.note = "", "", ""
				}
				a.cosEnterSection(s, cosSecPlatformAdmin)
			}
		}
		if cosWebMode() && s.client.platform {
			if m.Item("全部租户…").Chosen() {
				cosWebNavigate("/alma-tenant-select")
			}
		}
	})
}

// cosEnterSection 切分区；进了没拉过的分区就拉一次。
// cosBackTarget /cos 内按返回时的落点：设置中心回进入前的分区（没有则工作台）；
// 其它 COS 分区统一回岗位工作台，绝不退出到旧 Alma 页面。
func cosBackTarget(s *cosPanel) string {
	if s == nil {
		return ""
	}
	if s.section == cosSecSettings || cosSettingsContains(s.section) {
		if s.settingsFrom != "" && s.settingsFrom != cosSecSettings && !cosSettingsContains(s.settingsFrom) {
			return s.settingsFrom
		}
	}
	return cosSecInbox
}

func (a *App) cosEnterSection(s *cosPanel, sec string) {
	// 切分区清掉无状态错误行的复制回执，避免把上一页的「已复制」带到新页面。
	cosUXCopyReset()
	// 设置入口记下来源分区：设置页仍走旧壳，侧栏的 Alma 返回箭头会调用全局 goBack；
	// 有了来源分区，返回才能回到设置前的工作台/模块，而不是退到进 /cos 之前的旧页面。
	if s != nil {
		if sec == cosSecSettings && s.section != "" && s.section != cosSecSettings && !cosSettingsContains(s.section) {
			s.settingsFrom = s.section
		} else if sec != cosSecSettings && !cosSettingsContains(sec) {
			// 离开设置域（去了普通 COS 分区）就忘掉旧来源，避免下次从其它入口进设置成员页时用错返回落点。
			s.settingsFrom = ""
		}
	}
	// 新 IA 归位页：进入分区时回到该页默认 tab（深链 cosEnterSection(cosSecBoard) 仍进任务看板，
	// cosboardOpenRule 仍跳看板带 rule 过滤）。
	cosIAOnSectionEnter(sec)
	// 功能模块移入右栏后，进入模块 section = 右栏切到该模块；清掉「规则」摘要单例，section 映射优先。
	cosWBRightOnSectionEnter(s, sec)
	// 激活组自动展开：进入折叠组成员时清掉用户主动收起标记。
	if g := cosNavGroupForSection(sec); g != "" {
		delete(cosNavGroupCollapsed, g)
	}
	// 岗位「更多」组同理：从「去处理」/⌘K/深链进入 More 成员时展开当前组的折叠态。
	// 注意：这里只做展示展开，不做 ProfileAllows 拦截——审批/待办/提及等详情路由必须可达。
	if cosProfileMoreHasSection(cosRoleProfileOf(s), sec) {
		delete(cosNavGroupCollapsed, cosNavGroupMore)
	}
	// 2'6 回跳记忆：「去审批」进审批保留；手进其他分区=作废（用户不回了）。
	if pr := cosapprUI(); pr.pendingReturn != "" && sec != pr.pendingReturn {
		pr.pendingReturn = ""
	}
	a.cosMutateState(s, func() { s.section = sec })
	// 常驻对话随分区走：换分区收起展开态并停旧分区轮询（创始人 2026-12-27
	// 「换到别的栏目，这个对话不消失 还是在这儿」——对话是一区一份，换区即收起；
	// 再进该分区时线程与历史都在，展开即恢复）。
	if st := cosAskGet(); st.open {
		st.gen++
		st.open = false
		st.pending, st.generating = "", false
	}
	a.cosCoachOnSection(s, sec)
	switch sec {
	case cosSecWorkbench:
		// 工作台三源：审批靠轮询/刷新保鲜；待办与提及缺则拉（同各自分区的 ensure 路数）。
		if s.inbox == nil && s.inboxErr == "" {
			go func() {
				in, err := s.client.inbox()
				a.cosMutateState(s, func() {
					if err != nil {
						s.inboxErr = err.Error()
						return
					}
					s.inbox, s.inboxErr = in, ""
				})
			}()
		}
		// 用 Ensure（同步置 fetching）：财务日报短卡同一帧也会 Ensure，避免两个请求并发重复拉。
		a.cosmentionsEnsure(s)
	case cosSecTodo:
		if s.inbox == nil && s.inboxErr == "" {
			go func() {
				want, _ := s.client.tenantInfo()
				in, err := s.client.inbox()
				a.cosMutateState(s, func() {
					if cur, _ := s.client.tenantInfo(); cur != want {
						return // 租户守卫
					}
					if err != nil {
						s.inboxErr = err.Error()
						return
					}
					s.inbox, s.inboxErr = in, ""
				})
			}()
		}
	case cosSecBrief:
		if s.brief == nil && s.briefErr == "" {
			go func() {
				bf, err := s.client.brief()
				a.cosMutateState(s, func() {
					if err != nil {
						s.briefErr = err.Error()
						return
					}
					s.brief, s.briefErr = bf, ""
				})
			}()
		}
	case cosSecKPI:
		// 租户变了 coskpiEnsure 里会作废重拉；这里只管进入。
		a.coskpiEnsure(s)
	case cosSecCustomers:
		a.cosCustomersEnsure(s)
	case cosSecInventory:
		a.cosInventoryEnsure(s)
	case cosSecOrders:
		a.cosordersEnsure(s)
	case cosSecAlerts:
		a.cosalertsEnsure(s)
	case cosSecOpsAlerts:
		a.cosOpsAlertsEnsure(s, false)
	case cosSecNotify:
		a.cosNotifyEnsure(s)
	case cosSecInbox:
		// 统一工作台：每次进入重拉收件箱（源端回读会核销过期自动委托）；停留中由 cosWIEnsure 按 TTL 刷新。
		a.cosWIFetch(s)
	case cosSecRules:
		a.cosrulesEnsure(s)
	case cosSecApprovalCenter:
		a.cosapprovalcenterEnsure(s)
	case cosSecSources:
		a.cossourcesEnsure(s)
	case cosSecConnectors:
		a.cosconnectorsEnsure(s)
	case cosSecCapabilities:
		a.coscapabilitiesEnsure(s)
	case cosSecPluginTools:
		a.cospluginToolsEnsure(s)
	case cosSecWorkLedger:
		a.cosWLEnsure(s)
	case cosSecAutomations:
		a.cosAutomationsEnsure(s)
	case cosSecWorkflows:
		a.cosWorkflowsEnsure(s)
	case cosSecApps:
		a.cosAppsEnsure(s)
	case cosSecNotices:
		a.cosNoticesEnsure(s)
	case cosSecWorkspaceFiles:
		a.cosWorkspaceFilesEnsure(s)
	case cosSecProprietary:
		a.cosPropEnsure(s)
	case cosSecOnboarding:
		a.cosOnboardingEnsure(s)
	case cosSecOrderMonitor:
		a.cosOrderMonitorEnsure(s)
	case cosSecConfigCenter:
		a.cosConfigCenterEnsure(s)
	case cosSecSystem:
		// 系统与安全：内容首帧按 tab 懒加载（cosSystemContent → cosSystemLoadTab）
	case cosSecSysExtra:
		// 系统扩展：内容首帧按 tab 懒加载
	case cosSecSsoGroups:
		// SSO 与用户组：内容首帧按 tab 懒加载
	case cosSecOpsIntel:
		// 运维与智能：内容首帧按 tab 懒加载
	case cosSecLlmGateway:
		// LLM 网关：内容首帧按 tab 懒加载
	case cosSecMy2FA:
		// 我的 2FA：内容首帧加载
	case cosSecSettings:
		// 设置中心纯前端无网络请求
	case cosSecPlatformAdmin:
		a.cosPlatformAdminEnsure(s)
	case cosSecVehicles:
		a.cosvehiclesEnsure(s)
	case cosSecReconcile:
		a.cosreconcileEnsure(s)
	case cosSecPlan:
		a.cosplanEnsure(s)
	case cosSecPatrol:
		a.cosPatrolEnsure(s)
	case cosSecBilling:
		a.cosbillingEnsure(s)
	case cosSecVehicleOps:
		a.cosVehicleOpsEnsure(s)
	case cosSecMembers:
		a.cosmembersEnsure(s)
	case cosSecMentions:
		a.cosmentionsEnsure(s)
	case cosSecLearning:
		a.coslearningEnsure(s)
	case cosSecLedger:
		a.cosledgerEnsure(s)
	case cosSecBoard:
		a.cosboardEnsure(s)
	case cosSecChatImport:
		a.cosChatImportEnsure(s)
	}
}

// cosRefreshMain 刷新当前分区 + 角标数据（审批数、待办数）。
// 顶栏「刷新」是唯一刷新入口（分区内重复刷新按钮已删）：先按当前分区
// 触发对应 fetch（渲染线程同步调，同各分区旧刷新按钮），再进原有 goroutine。
func (a *App) cosRefreshMain(s *cosPanel) {
	// 手动刷新也重取自动调度状态/自动化规则（工作台重新渲染时 cosWBExecEnsure 会再拉）。
	cosWBExecInvalidate()
	a.cosMutateState(s, func() { s.loading, s.err, s.note = true, "", "" })
	a.cosRefreshSectionData(s)
	if cosConsoleMode(s) {
		// 控制台模式只刷平台分区数据（cosRefreshSectionData 已按分区分发），
		// 不拉租户待批/待办/今日运营（无租户上下文，会被后端拒绝）。
		a.cosMutateState(s, func() { s.loading = false })
		return
	}
	go func() {
		want, _ := s.client.tenantInfo() // 租户守卫：切走后旧结果不回写
		s.client.fetchApprovalSettings()
		list, err1 := s.client.pending()
		in, err2 := s.client.inbox()
		var bf *cosBrief
		var err3 error
		if s.section == cosSecBrief || s.brief != nil {
			bf, err3 = s.client.brief()
		}
		if err1 != nil && a.cosAuthGone(s, err1) {
			return // 阶段三：会话过期自愈回登录页
		}
		a.cosMutateState(s, func() {
			if cur, _ := s.client.tenantInfo(); cur != want {
				return
			}
			s.loading = false
			if err1 != nil {
				s.err = err1.Error()
				return
			}
			s.approvals, s.err = list, ""
			if err2 == nil {
				s.inbox = in
			}
			if err3 == nil {
				s.brief, s.briefErr = bf, ""
			}
		})
	}()
}

// cosRefreshSectionData 按当前分区刷对应数据（五个数据分区各自复用所在分区
// 文件的 fetch 入口，保持各自 goroutine + cosMutateState 回写的现有风格）；
// 只碰当前分区状态，不清别的分区。approvals/todo/brief 由 cosRefreshMain
// 的 goroutine 直接拉，不走这里。
func (a *App) cosRefreshSectionData(s *cosPanel) {
	switch s.section {
	case cosSecWorkbench:
		if cosTenantIsUnmanned(s) {
			// 无人车工作台 = 今日运营：刷新重拉平台任务/车辆/值班解释。
			a.cosUnmannedReload(s)
		} else {
			// 新 IA 我的工作：重拉三栏数据（不丢详情/本页记忆）。
			a.cosRoleHomeRefresh(s)
		}
	case cosSecAI:
		// 小诺 AI 助手目录：作废缓存重新拉（对话保留）。
		if st := cosAIGet(); st != nil {
			st.tenant = ""
			st.err = ""
			a.cosAIEnsure(s)
		}
	case cosSecCustomers:
		a.cosCustomersRefresh(s)
	case cosSecInventory:
		a.cosInventoryRefresh(s)
	case cosSecKPI:
		st := coskpiGet()
		st.data, st.dataErr = nil, "" // 作废当前值让 Ensure 重拉；历史趋势保留，失败时 coskpiLoad 如实报错
		a.coskpiEnsure(s)
	case cosSecOrders:
		if !cosTenantIsUnmanned(s) {
			// 新 IA「订单」：订单中心 tab 刷新列表+选中详情；阶段总览 tab 重拉旧看板。
			if ost := cosOCGetState(); ost != nil && ost.tab == cosOCTabStage {
				cosordersSt = nil
				a.cosordersEnsure(s)
			} else {
				a.cosOrderCenterRefresh(s, cosOCGetState())
			}
		} else {
			cosordersSt = nil // 同旧刷新按钮：作废重拉（含同租户出错标记）
			a.cosordersEnsure(s)
		}
	case cosSecBrief:
		// 非无人车「看板」= 统一工作台新 View 模板：刷新价值流快照（真实 workbench-snapshot）。
		// 无人车保持旧今日运营页（cosRefreshMain 里另有 brief 刷新）。
		if !cosTenantIsUnmanned(s) {
			st := cosWorkbenchGet()
			if !st.loading {
				st.tenant, st.data, st.err = "", nil, ""
				st.wantStream = true
			}
			a.cosWorkbenchEnsureStream(s)
		}
	case cosSecAnalysis:
		// 新 IA「分析」单入口：按当前 tab 刷新对应数据（各 tab 复用既有 fetch 入口）。
		ia := cosIAGetState()
		switch ia.analysisTab {
		case "delay":
			ds := cosDelayGet()
			ds.data, ds.err = nil, ""
			a.cosDelayAttributionEnsure(s)
		case "work-ledger":
			a.cosWLFetch(s)
		case "learning":
			a.coslearningFetch(s)
		case "decision":
			a.cosledgerFetch(s)
		case "proprietary":
			a.cosPropFetch(s)
		default:
			st := coskpiGet()
			st.data, st.dataErr = nil, ""
			a.coskpiEnsure(s)
		}
	case cosSecAlerts:
		a.cosalertsFetch(s)
	case cosSecOpsAlerts:
		a.cosOpsAlertsEnsure(s, true)
	case cosSecNotify:
		a.cosNotifyFetch(s)
	case cosSecInbox:
		a.cosWIFetch(s)
	case cosSecRules:
		a.cosrulesFetch(s)
	case cosSecApprovalCenter:
		a.cosapprovalcenterFetch(s)
	case cosSecSources:
		a.cossourcesFetch(s)
	case cosSecConnectors:
		a.cosconnectorsFetch(s)
	case cosSecCapabilities:
		a.coscapabilitiesFetch(s)
	case cosSecPluginTools:
		a.cospluginToolsFetch(s)
	case cosSecWorkLedger:
		a.cosWLFetch(s)
	case cosSecAutomations:
		a.cosAutomationsFetch(s)
	case cosSecWorkflows:
		a.cosWorkflowsFetch(s)
	case cosSecApps:
		a.cosAppsFetch(s)
	case cosSecNotices:
		a.cosNoticesFetchPlugins(s)
	case cosSecWorkspaceFiles:
		a.cosWorkspaceFilesFetch(s)
		if cosIAGetState().docsTab == "rules" {
			a.cosrulesFetch(s)
		}
	case cosSecProprietary:
		a.cosPropFetch(s)
	case cosSecOnboarding:
		a.cosOnboardingFetch(s)
	case cosSecOrderMonitor:
		a.cosOrderMonitorFetch(s)
	case cosSecConfigCenter:
		a.cosConfigCenterFetch(s)
	case cosSecSystem:
		// 系统与安全：内容首帧按 tab 懒加载
	case cosSecSysExtra:
		// 系统扩展：内容首帧按 tab 懒加载
	case cosSecSsoGroups:
		// SSO 与用户组：内容首帧按 tab 懒加载
	case cosSecOpsIntel:
		// 运维与智能：内容首帧按 tab 懒加载
	case cosSecLlmGateway:
		a.cosLlmGatewayRefresh(s)
	case cosSecMy2FA:
		// 我的 2FA：内容首帧加载
	case cosSecSettings:
		// 设置中心纯前端无网络请求
	case cosSecPlatformAdmin:
		a.cosPlatformAdminRefresh(s)
	case cosSecVehicles:
		a.cosvehiclesFetch(s)
	case cosSecReconcile:
		a.cosreconcileFetch(s)
	case cosSecPlan:
		a.cosplanFetch(s)
	case cosSecPatrol:
		a.cosPatrolReload(s)
	case cosSecBilling:
		a.cosbillingFetch(s)
	case cosSecVehicleOps:
		a.cosVehicleOpsFetch(s)
	case cosSecMembers:
		a.cosmembersFetch(s)
	case cosSecMentions:
		a.cosmentionsFetch(s)
	case cosSecApprovals:
		// 手动刷新联动「已处理」tab：置空下次进 tab 重拉一次（待批由 cosRefreshMain 直拉）。
		if st := cosapprUI(); st.tab == "done" {
			st.processed = nil
		}
	case cosSecLearning:
		a.coslearningFetch(s)
	case cosSecLedger:
		a.cosledgerFetch(s)
	case cosSecBoard:
		// 新 IA「全部任务」：按当前 tab 刷新（无人车租户仍是旧流程看板）。
		if cosTenantIsUnmanned(s) {
			a.cosboardFetch(s)
		} else {
			switch cosIAGetState().tasksTab {
			case "rules":
				a.cosalertsFetch(s)
			case "follow":
				cosFollowGet().tenant = ""
				a.cosFollowEnsure(s)
			default:
				// 新 IA「全部任务 · 任务」是新任务中心，顶栏刷新要刷它，而不是隐藏旧看板。
				a.cosTasksFetch(s)
			}
		}
	}
}

// cosSetTenant 顶栏下拉直选（切片 2'4 任务 A，替掉旧 cosCycleTenant 循环）：
// 切到选中租户、重拉当前视图，并把选中租户持久化进会话文件（任务 A.2：
// saveSession 带 tenant，600 权限、不新增密钥；重启后 whoami 恢复）。
// cosSwitchToShengbaoBtn 空态里的真动作按钮（创始人 2026-12-27「界面太丑」：
// 空态不能只有一行「换到盛包租户可看」的说明，要给能点的按钮）。
// 租户列表没加载到就如实提示走顶栏，不假装能切。
func (a *App) cosSwitchToShengbaoBtn(c *ui.Context, s *cosPanel, p *theme.Palette) {
	found := -1
	for i, t := range s.tenants {
		if v, ok := cosTenantCapForTenant(t.ID, cosCapKeyShengbaoWorkspace); ok {
			if v {
				found = i
				break
			}
			continue
		}
		if strings.Contains(t.Name, "盛包") {
			found = i
			break
		}
	}
	if found < 0 {
		ui.Text(c, "租户列表未加载，请用顶栏「换租户」").FontSize(textXs).TextColor(p.MutedForeground).Margin(8, 0, 0, 0)
		return
	}
	b := ui.ButtonBase(c.Key("cos-switch-shengbao")).Shrink(0).Height(28).Radius(6).Padding(0, 12).
		AlignItems(ui.Center).Label("换到盛包").Margin(8, 0, 0, 0)
	fg := p.Foreground.Alpha(0.85)
	if b.Hovered() {
		b.Background(rowHover(p))
		fg = p.Foreground
	}
	fg = fadeColor(b, fgKey{}, fg, 150*time.Millisecond)
	b.Children(func() {
		ui.Text(c, "换到盛包").FontSize(textSm).TextColor(fg).MaxLines(1)
	})
	if b.Clicked() {
		a.cosSetTenant(s, s.tenants[found])
	}
}

// cosSwitchToUnmannedLedgerBtn 当前租户是空演示租户（如旧「无人车运营」TEN-AV…）时，
// 空态给真动作按钮切到真实无人车台账（按能力表 unmanned_workspace 识别；未加载时回退旧展示名）。
func (a *App) cosSwitchToUnmannedLedgerBtn(c *ui.Context, s *cosPanel, p *theme.Palette) {
	found := -1
	for i, t := range s.tenants {
		if v, ok := cosTenantCapByIDKnownUnmanned(t.ID); ok {
			if v {
				found = i
				break
			}
			continue
		}
		if strings.Contains(t.Name, "无人车运营台账") {
			found = i
			break
		}
	}
	if found < 0 {
		ui.Text(c, "租户列表未加载，请用顶栏「换租户」").FontSize(textXs).TextColor(p.MutedForeground).Margin(8, 0, 0, 0)
		return
	}
	b := ui.ButtonBase(c.Key("cos-switch-unmanned-ledger")).Shrink(0).Height(28).Radius(6).Padding(0, 12).
		AlignItems(ui.Center).Label("切到无人车运营台账").Margin(8, 0, 0, 0)
	fg := p.Foreground.Alpha(0.85)
	if b.Hovered() {
		b.Background(rowHover(p))
		fg = p.Foreground
	}
	fg = fadeColor(b, fgKey{}, fg, 150*time.Millisecond)
	b.Children(func() {
		ui.Text(c, "切到无人车运营台账").FontSize(textSm).TextColor(fg).MaxLines(1)
	})
	if b.Clicked() {
		a.cosSetTenant(s, s.tenants[found])
	}
}

// cosIsEmptyUnmannedDemo 当前租户是无人车但无平台数据（真实台账名含「台账」；旧演示租户没有数据源）。
// 能力表已加载优先按 unmanned_workspace；未加载/旧后端回退旧展示名。
func cosIsEmptyUnmannedDemo(id, name string) bool {
	if v, ok := cosTenantCapForTenant(id, cosCapKeyUnmannedWorkspace); ok {
		if !v {
			return false
		}
		if strings.Contains(name, "台账") {
			return false
		}
		return cosAvailHiddenFor(id, cosSecBrief)
	}
	if strings.Contains(name, "台账") {
		return false
	}
	if strings.Contains(name, "无人车") {
		return cosAvailHiddenFor(id, cosSecBrief)
	}
	return false
}

func (a *App) cosSetTenant(s *cosPanel, next cosTenant) {
	a.cosMutateState(s, func() {
		cosAskReset() // 换租户清空 COS 助手对话/在途回答（跨租户隔离）
		cosAIReset()
		for i, t := range s.tenants {
			if t.ID == next.ID {
				s.tenantIdx = i
				break
			}
		}
		s.client.mu.Lock()
		s.client.tenant, s.client.tenantName = next.ID, next.Name
		s.client.mu.Unlock()
		// 换租户清空分区数据，避免拿旧租户的账当新的看。
		s.approvals, s.inbox, s.inboxErr, s.brief, s.briefErr, s.note = nil, nil, "", nil, "", "已切到 "+next.Name
		// 审批分工缓存按租户隔离（approvalSettings() 只在 apprCfgTenant==tenant 时生效）。
		s.client.saveSession()  // 任务 A.2：选中租户持久化
		a.cosTenantCapEnsure(s) // 新租户能力表（按租户缓存；未缓存时拉取，失败回退旧判定）
		a.cosAvailEnsure(s)     // 新租户首次进入探一次数据源可用性（cos_avail.go，幂等）
		// 拉新租户数据必须等租户切换落定后再起 goroutine：cosMutateState 是异步更新队列，
		// 此前在队列外立刻起 goroutine 会读到旧 c.tenant，把旧租户待批写进新租户视图
		// （2026-12-28 真机：管理员切到盛包后工作台仍挂无人车「对账补漏」审批）。
		go func() {
			want := next.ID // 租户守卫：切走后旧请求结果不得回写（创始人「2个企业数据又混了」）
			// 显式按 want 拉：即使期间又换租户也不会拉错租户；设置先行，审批列表渲染时分工已就位。
			s.client.fetchApprovalSettingsFor(want)
			list, err := s.client.pendingFor(want)
			in, _ := s.client.inboxFor(want)
			a.cosMutateState(s, func() {
				if cur, _ := s.client.tenantInfo(); cur != want {
					return
				}
				if err == nil {
					s.approvals = list
				}
				if in != nil {
					s.inbox = in
				}
			})
		}()
	})
}

// ---- 三个分区内容 ----

// cosApprovalsContent 审批分区：待批/已处理两个 tab + 关键词过滤 + 详情下钻卡片。
func (a *App) cosApprovalsContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s.err != "" {
		cosErrLine(c, p, s.err)
	}
	if s.loading {
		cosLoadingLine(c, p)
		return
	}
	st := cosapprUI()
	// 头：两个 tab + 过滤框（仅待批 tab）+ 问 Agent
	ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 12).AlignItems(ui.Center).Children(func() {
		a.cosapprTabBtn(c, p, st, "pending", fmt.Sprintf("待批 %d", len(s.approvals)))
		a.cosapprTabBtn(c, p, st, "done", "已处理")
		if st.tab == "pending" {
			// 过滤框（纯前端子串）；TextInput 有状态：Key 构造前设。
			ui.TextInput(c.Key(s.key("appr-filter")), &st.filter).Grow(1).MinWidth(0).
				Margin(8, 0, 0, 0).Placeholder("过滤：动作 / 车牌 / 理由")
		}
		// 「问 Agent」头部按钮已删（单 E 跟单 X）：入口唯一=底部常驻对话框。
	})
	// 提出日期本地过滤（后端 /approvals 没有日期参数，只能本地筛并如实标注）
	cosDateRangeBar(c, p, s.key("appr"), &st.dates, cosDayPresets(), nil)
	if st.dates.cosListActive() {
		cosLocalFilterNote(c, p, "审批接口没有日期参数——日期筛选仅对已拉取的列表本地过滤（关键词同理）。")
	}
	if st.tab == "done" {
		a.cosapprProcessedContent(c, s, p)
		return
	}
	if len(s.approvals) == 0 {
		ui.Text(c, "没有待批审批 ✓").FontSize(textBody).TextColor(p.MutedForeground).Padding(12).Wrap()
		// 空态教会界面（基准 §3）：本来有什么/为什么空/下一步。
		ui.Text(c, "Agent 提案的新审批会出现在这里；批准/驳回历史看「已处理」标签。").
			FontSize(textXs).TextColor(p.MutedForeground).Padding(0, 12, 12, 12)
		return
	}
	// 过滤后的列表（纯前端，零请求）。
	from, to := "", ""
	if cosDateIsValid(st.dates.DateFrom) {
		from = strings.TrimSpace(st.dates.DateFrom)
	}
	if cosDateIsValid(st.dates.DateTo) {
		to = strings.TrimSpace(st.dates.DateTo)
	}
	var list []cosApproval
	for _, ap := range s.approvals {
		if cosApprMatch(ap, st.filter) && cosApprDateMatch(ap, from, to) {
			list = append(list, ap)
		}
	}
	if len(list) == 0 {
		msg := "没有匹配的审批"
		if q := strings.TrimSpace(st.filter); q != "" {
			msg += "（关键词：" + q + "）"
		}
		if st.dates.cosListActive() {
			msg += "（日期范围内）"
		}
		msg += "——清空过滤可看全部 " + fmt.Sprintf("%d", len(s.approvals)) + " 张待批"
		cosEmptyLine(c, p, msg)
		return
	}
	// 双栏（单 Y，Quorum Runs 列表→detail 移植）：宽窗左列表右详情；窄窗列表收起为下拉。
	// 选中项不在列表（过滤/新拉）就回落第一张。
	selID := st.selected
	found := false
	for _, ap := range list {
		if ap.ID == selID {
			found = true
			break
		}
	}
	if !found {
		selID = list[0].ID
	}
	var sel *cosApproval
	for i := range list {
		if list[i].ID == selID {
			sel = &list[i]
			break
		}
	}
	w, _ := c.Size()
	narrow := w < 760 // 窄窗保底：列表收起为下拉直选（同租户下拉的 PopoverMenuButton 机制）
	if narrow {
		label := "选择审批"
		if sel != nil {
			label = cosApprovalDisplayTitle(*sel)
		}
		ui.PopoverMenuButton(c, label, func(m *ui.Menu) {
			for i := range list {
				ap := &list[i]
				t := cosApprovalActionText(*ap)
				if d := ap.describe(); d != "" {
					if r := []rune(d); len(r) > 28 {
						d = string(r[:28]) + "…"
					}
					t += " · " + d
				}
				it := m.Item(t).Checked(ap.ID == selID)
				if it.Chosen() {
					cosapprUI().selected = ap.ID
				}
			}
		}).Margin(12, 12, 4, 12)
	}
	ui.Row(c).Grow(1).MinHeight(0).MinWidth(0).FillWidth().Children(func() {
		if !narrow {
			// 左列：待批列表（标题行=可读摘要+风险徽标，选中高亮）。
			left := ui.Column(c.Key("appr-list")).Shrink(0).Width(280).FillHeight().
				BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
			left.Children(func() {
				ui.Scroll(c).Grow(1).FillWidth().Children(func() {
					ui.Column(c).Padding(8).Children(func() {
						for i := range list {
							a.cosApprListRow(c, s, p, &list[i], selID)
						}
					})
				})
			})
		}
		// 右列：选中项详情（下钻+会签+理由+操作；常驻条在内容区底部，双栏不压它）。
		right := ui.Column(c.Key("appr-detail")).Grow(1).MinWidth(0).FillHeight()
		right.Children(func() {
			if sel == nil {
				// 空态教会界面（基准 §3）。
				cosEmptyLine(c, p, "没有待批审批 ✓ —— Agent 提案的新审批会出现在这里，批准/驳回历史看「已处理」标签。")
				return
			}
			a.cosApprDetailPane(c, s, p, sel)
		})
	})
}

// cosApprListRow 双栏左列一行：action+风险徽标（语义色）+可读摘要；选中 Muted 底高亮。
func (a *App) cosApprListRow(c *ui.Context, s *cosPanel, p *theme.Palette, ap *cosApproval, selID string) {
	if cosIsPurgeApproval(*ap) {
		a.cosMembersEnsure(s)
	}
	b := ui.ButtonBase(c.Key(s.key("appr-row-"+ap.ID))).FillWidth().Shrink(0).Radius(radiusMd).
		Padding(8).AlignItems(ui.Start).Margin(0, 0, 4, 0)
	if ap.ID == selID {
		b.Background(p.Primary.Alpha(0.1)) // 选中=Primary 淡底（基准 §2 语义色词汇表）
	} else if b.Hovered() {
		b.Background(p.Muted.Alpha(0.5)) // 悬停态（基准 §3 全状态）
	}
	b.Children(func() {
		// 运营 IA 紧凑（值班 ⑧）：标题 1 行 600 + 风险徽标 + 车牌小字。
		title := firstLine(ap.describe())
		if title == "" || title == ap.Action {
			title = cosApprovalDisplayTitle(*ap)
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
			ui.Text(c, title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if s.client != nil && s.client.cosCanDecideApproval(*ap) {
				g2Badge(c, "待我批", p.Primary, ui.Color{}, p.Border)
			}
			if r := ap.risk(); r != "" {
				g2Badge(c, riskLabel(r), cosRiskColor(p, r), ui.Color{}, p.Border)
			}
		})
		// 小字：车牌（有就显示）· 动作中文名（原始 action 只进技术详情）。
		sub := cosApprovalActionText(*ap)
		if f := cosApprovalFacts(*ap); f != "" {
			sub = f + " · " + sub
		}
		ui.Text(c, sub).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
	})
	if b.Clicked() {
		cosapprUI().selected = ap.ID
	}
}

// cosApprDetailPane 双栏右列：选中项详情（摘要/过期/下钻/会签/理由/操作）——
// 原卡片里的详情下钻/理由编辑/批准驳回都移到这里（Quorum detail 移植）。
func (a *App) cosApprDetailPane(c *ui.Context, s *cosPanel, p *theme.Palette, ap *cosApproval) {
	expired := cosApprExpired(*ap, time.Now())
	paneTitle := firstLine(ap.describe())
	if paneTitle == "" || paneTitle == ap.Action {
		paneTitle = cosApprovalDisplayTitle(*ap)
	}
	ui.Column(c).Grow(1).FillWidth().Padding(12).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, paneTitle).FontSize(cosTitle).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
			if !expired && s.client != nil && s.client.cosCanDecideApproval(*ap) {
				g2Badge(c, "待我批", p.Primary, ui.Color{}, p.Border)
			}
			if r := ap.risk(); r != "" {
				g2Badge(c, "风险 "+riskLabel(r), cosRiskColor(p, r), ui.Color{}, p.Border)
			}
			if expired {
				ui.Badge(c, "已过期")
			}
			a.cosApprMoreMenu(c, s, p, *ap, cosSecApprovals) // 低频操作收「…」
		})
		if cents := ap.amountCents(); cents > 0 {
			ui.Text(c, fmt.Sprintf("金额 ¥%.2f", float64(cents)/100)).FontSize(textSm).TextColor(p.Foreground).Margin(4, 0, 0, 0)
		}
		if actText := cosApprovalActionText(*ap); actText != "" && actText != paneTitle {
			ui.Text(c, actText).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).MaxLines(1).Ellipsis("…")
		}
		if d := strings.TrimSpace(ap.describe()); d != "" && d != firstLine(ap.describe()) {
			ui.Text(c, d).FontSize(textSm).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		}
		// 内容摘要（对账补漏等非换车审批：条数/金额/业务日/首条候选——真值来自 payload）。
		if facts := cosApprovalFacts(*ap); facts != "" && cosApprPlateLine(*ap) == "" {
			ui.Text(c, facts).FontSize(textSm).TextColor(p.Foreground).Margin(4, 0, 0, 0).Wrap()
		}
		if ts := strings.TrimSpace(ap.ExpiresAt); ts != "" {
			suffix := ""
			if expired {
				suffix = "（已过期，只读）"
			}
			ui.Text(c, "过期 "+cosApprTime(ts)+suffix).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
		}
		// 清理待审批：明细直接展开（对象类型/数量/申请人/理由/影响范围/关联单号）——
		// 2026-12-28 创始人「显示待审批的详细内容」+ 评审「没有清单/条数/申请人/理由无法判断」。
		if ap.Action == "shengbao.purge_objects" {
			ui.Column(c).FillWidth().Margin(6, 0, 0, 0).Padding(8).Radius(radiusMd).
				Background(p.Muted.Alpha(0.35)).Children(func() {
				a.cosApprPurgeDetail(c, s, p, *ap)
			})
		} else {
			// 详情：默认折叠，「详情」小文字就地开合（payload 已带详情，零二次请求）。
			detKey := "appr-det-full-" + ap.ID
			detFull := cosapprUI().expanded[detKey]
			detBtn := ui.ButtonBase(c.Key(s.key(detKey))).Shrink(0).Margin(4, 0, 0, 0)
			detBtn.Children(func() {
				ui.Text(c, map[bool]string{true: "收起详情 ▾", false: "详情 ▸"}[detFull]).
					FontSize(textXs).TextColor(p.MutedForeground)
			})
			if detBtn.Clicked() {
				ast := cosapprUI()
				if ast.expanded[detKey] {
					delete(ast.expanded, detKey)
				} else {
					ast.expanded[detKey] = true
				}
			}
			if detFull {
				a.cosApprDetail(c, s, p, *ap) // 下钻（payload 已带详情，零二次请求）
			}
		}
		// 会签展示位（Quorum 式多模型合议，诚实版）：后端未就绪，如实空态+预留结构。
		// 预留数据形：[]struct{ Model, Stance string; Reason string }（stance: agree/disagree/silent）。
		ui.Text(c, "会签").FontSize(cosTitle).FontWeight(600).TextColor(p.Foreground).Margin(12, 0, 0, 0)
		ui.Text(c, "暂无会签（后端就绪后显示多模型建议与异议）").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		// 上下文折叠块（取经 P1·Zendesk 右列上下文）：时间线 + 来源证据，默认折叠。
		ctxKey := "appr-ctx-" + ap.ID
		ctxOpen := cosapprUI().expanded[ctxKey]
		ctxBtn := ui.ButtonBase(c.Key(s.key(ctxKey))).Shrink(0).Margin(10, 0, 0, 0)
		ctxBtn.Children(func() {
			ui.Text(c, map[bool]string{true: "上下文 ▾", false: "上下文 ▸"}[ctxOpen]).
				FontSize(textXs).TextColor(p.MutedForeground)
		})
		if ctxBtn.Clicked() {
			ast := cosapprUI()
			if ast.expanded[ctxKey] {
				delete(ast.expanded, ctxKey)
			} else {
				ast.expanded[ctxKey] = true
			}
		}
		if ctxOpen {
			if strings.TrimSpace(ap.RequestedAt) != "" {
				cosApprLine(c, p, "提出", cosApprTime(ap.RequestedAt))
			}
			if strings.TrimSpace(ap.ExpiresAt) != "" {
				cosApprLine(c, p, "过期", cosApprTime(ap.ExpiresAt))
			}
			cosApprLine(c, p, "审批号", ap.ID)
			if params, ok := ap.Payload["params"].(map[string]any); ok {
				if src, ok := params["source"].(string); ok && src != "" {
					cosApprLine(c, p, "来源", cosHumanValue(src))
				}
			}
			if ar, ok := ap.Payload["autopilot_reason"].(string); ok && ar != "" {
				cosApprLine(c, p, "提案原因", cosHumanValue(ar))
			}
			if rb, ok := ap.Payload["requested_by"].(string); ok && strings.TrimSpace(rb) != "" {
				cosApprLine(c, p, "提出人", rb)
			}
		}
		tech := map[string]any{"action": ap.Action, "status": ap.Status, "id": ap.ID, "payload": ap.Payload}
		if strings.TrimSpace(ap.RequestedAt) != "" {
			tech["requested_at"] = ap.RequestedAt
		}
		if strings.TrimSpace(ap.DecidedAt) != "" {
			tech["decided_at"] = ap.DecidedAt
		}
		cosHumanTechFold(c, p, "appr-"+ap.ID, cosHumanJSON(tech))
		// AI 诊断（①）：带对象的一次诊断——结论落审批右列（AI 辅助位）；未诊断给「诊断」钮。
		diagKey := "ap-" + ap.ID
		prompt := cosDiagPromptApproval(*ap)
		var dAccept func()
		dLabel := ""
		if lbl, ok := cosApprDiagAccept(s, *ap, cosDiagGet().verdict[diagKey]); ok {
			dLabel = lbl
			if lbl == "驳回" {
				dAccept = func() { a.cosDecide(s, ap.ID, false) }
			} else {
				dAccept = func() { a.cosDecide(s, ap.ID, true) }
			}
		}
		if !a.cosDiagLine(c, s, p, cosSecApprovals, diagKey, prompt, dLabel, dAccept) {
			ui.Row(c).FillWidth().Margin(10, 0, 0, 0).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "AI 诊断").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0)
				a.cosDiagBtn(c, s, p, cosSecApprovals, diagKey, prompt)
			})
		}
		if s.client != nil && !s.client.cosCanDecide() {
			ui.Text(c, "只读账号 · 仅查看").FontSize(textXs).TextColor(p.MutedForeground).Margin(8, 0, 0, 0)
			return
		}
		if s.client != nil && !s.client.cosCanDecideApproval(*ap) {
			ui.Text(c, "不在你的审批分工 · 仅查看").FontSize(textXs).TextColor(p.MutedForeground).Margin(8, 0, 0, 0)
			return
		}
		// 理由可编辑（默认回落 s.origin+批准/驳回；空=默认）；Key 构造前设。
		if !expired {
			ui.TextInput(c.Key(s.key("appr-reason-"+ap.ID)), cosApprReason(s, *ap)).FillWidth().
				Margin(8, 0, 0, 0).Placeholder("理由（默认：" + s.origin + "批准/驳回）")
			// 理由快捷 chip（取经 P2·Zendesk 宏）：默认文案 / 上一次用过的——点即填入。
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(2, 0, 0, 0).Children(func() {
				def := ui.ButtonBase(c.Key(s.key("appr-reason-def-" + ap.ID))).Shrink(0).Label("默认文案")
				def.Children(func() { ui.Text(c, "默认文案").FontSize(textXs).TextColor(p.MutedForeground) })
				if def.Clicked() {
					*cosApprReason(s, *ap) = ""
				}
				if lr := cosapprUI().lastReason; lr != "" {
					chip := ui.ButtonBase(c.Key(s.key("appr-reason-last-" + ap.ID))).Shrink(0).
						Label("上次：" + cosDiagClip(lr, 18))
					chip.Children(func() {
						ui.Text(c, "上次："+cosDiagClip(lr, 18)).FontSize(textXs).TextColor(p.MutedForeground)
					})
					if chip.Clicked() {
						*cosApprReason(s, *ap) = lr
					}
				}
			})
		}
		ui.Row(c).FillWidth().Margin(8, 0, 0, 0).Children(func() {
			if expired {
				expNote := "该审批已过期（" + cosApprTime(ap.ExpiresAt) + "），请求未发出"
				ui.Button(c.Key(s.key("ap-ok-"+ap.ID)), "批准").Shrink(0).OnClick(func() { s.note = expNote })
				ui.Button(c.Key(s.key("ap-no-"+ap.ID)), "驳回").Margin(8, 0, 0, 0).Shrink(0).OnClick(func() { s.note = expNote })
				return
			}
			ui.PrimaryButton(c, "批准").Key("ap-ok-" + ap.ID).OnClick(func() { a.cosDecide(s, ap.ID, true) })
			ui.Button(c, "驳回").Key("ap-no-"+ap.ID).Margin(8, 0, 0, 0).OnClick(func() { a.cosDecide(s, ap.ID, false) })
		})
	})
}

// cosapprTabBtn 审批分区的 tab 按钮（选中态 Muted 底）；Key 构造前设。
func (a *App) cosapprTabBtn(c *ui.Context, p *theme.Palette, st *cosapprUIState, tab, label string) {
	b := ui.ButtonBase(c.Key("cos-appr-tab-"+tab)).Shrink(0).Radius(radiusMd).
		Padding(3.25, 9.75).AlignItems(ui.Center).Label(label).Margin(0, 6, 0, 0)
	if st.tab == tab {
		b.Background(p.Muted)
	}
	if b.Clicked() && st.tab != tab {
		st.tab = tab
	}
}

// cosTodoContent 待办分区：L2 处置类在前（角标同源），卡片只读。
func (a *App) cosTodoContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s.inboxErr != "" {
		cosErrLine(c, p, s.inboxErr)
		return
	}
	if s.inbox == nil {
		cosLoadingLine(c, p)
		return
	}
	in := s.inbox
	if len(in.Items) == 0 {
		ui.Text(c, "没有待办 ✓").FontSize(textBody).TextColor(p.MutedForeground).Padding(12)
		return
	}
	// 运营 IA：分区头先一句人话。
	ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 2, 12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "待办与通知：有人等你回/接力/复核的事（就地两步确认办完）").
			FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
	})
	// L2 在前，L1 在后（priority 高者优先；收件箱已按此排，这里稳定展示）。
	ui.Row(c).FillWidth().Shrink(0).Padding(12, 0, 4, 12).AlignItems(ui.Center).Children(func() {
		hdr := fmt.Sprintf("待办 %d 条（L2 处置 %d）", in.Total, in.Levels["L2"])
		// 三桶段（2'7 控制台「通知」并入；非零才显示不凑数）：计数来自已加载的
		// items（limit 50）——total 超出时分段只盖已加载部分，如实不编。
		var segs []string
		for _, b := range []string{"reply", "relay_gate", "review"} {
			n := 0
			for _, it := range in.Items {
				if it.Bucket == b {
					n++
				}
			}
			if n > 0 {
				segs = append(segs, fmt.Sprintf("%s %d", cosTodoNotifyBuckets[b], n))
			}
		}
		if len(segs) > 0 {
			hdr += " · " + strings.Join(segs, " · ")
		}
		ui.Text(c, hdr).
			FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
		// 「问 Agent」头部按钮已删（单 X）：入口唯一=底部常驻对话框。
	})
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		// 结构对齐 KPI 形态（创始人 2026-12-27 报待办卡右缘贴边）：Padding(12) 包裹+卡片侧距归零。
		ui.Column(c).FillWidth().Padding(12).Children(func() {
			for _, it := range in.Items {
				a.cosTodoCard(c, s, it, p)
			}
		})
	})
}

// cosInboxDoAction 两步确认后执行一条服务端提供的动作：POST endpoint+body，
// 成功重拉 inbox 并如实报结果；失败显示错误不假装成功。
func (a *App) cosInboxDoAction(s *cosPanel, act cosInboxAction) {
	if s.client != nil && !s.client.cosCanOperate() {
		a.cosMutateState(s, func() { s.note = "当前账号是只读(viewer)，不能执行：" + act.Label })
		return
	}
	want, _ := s.client.tenantInfo()
	a.cosMutateState(s, func() { s.note = act.Label + " 执行中…" })
	go func() {
		err := s.client.doAction(act.Method, act.Endpoint, act.Body)
		a.cosMutateState(s, func() {
			if err != nil {
				s.note = ""
				s.inboxErr = act.Label + " 失败：" + err.Error()
				return
			}
			s.note = act.Label + " 已完成"
			s.inboxErr = ""
		})
		if err == nil {
			go func() {
				in, e := s.client.inbox()
				a.cosMutateState(s, func() {
					if cur, _ := s.client.tenantInfo(); !cosPollApplyAllowed(cur, want) {
						return // 租户守卫：切走后旧回写丢弃
					}
					if e == nil {
						s.inbox = in
					}
				})
			}()
			// 通知独立页与工作台共用同一个动作出口；办完后同步刷新通知列表（含角标）。
			a.cosNotifyFetch(s)
		}
	}()
}

func (a *App) cosTodoCard(c *ui.Context, s *cosPanel, it cosInboxItem, p *theme.Palette) {
	l2 := it.Bucket == "stuck" || it.Priority >= 3
	notify := cosTodoNotifyBuckets[it.Bucket] // 三桶标签（空=非通知桶）
	card := ui.Column(c.Key("todo-"+it.RefID)).FillWidth().Padding(10).Margin(0, 0, 8, 0).
		Radius(radiusSm).Border(1, p.Border)
	card.Children(func() {
		// 行1（Linear 式干净行）：标题 + 徽标 + 计时（SLA 变色：>24h 琥珀 >72h 红）。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
			ui.Text(c, it.Title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if l2 {
				// L2=需要你处置=警告语义（橙）。
				g2Badge(c, "L2 处置", cvIndAmber(p), ui.Color{}, p.Border)
			}
			if notify != "" {
				if it.Bucket == "review" {
					g2Badge(c, notify, p.MutedForeground, ui.Color{}, p.Border)
				} else {
					g2Badge(c, notify, cvIndAmber(p), ui.Color{}, p.Border)
				}
			}
			ui.Text(c, cosAgeLabel(it.AgeMinutes)+"前").FontSize(textXs).
				TextColor(cosSLAInk(p, it.AgeMinutes)).Shrink(0).MaxLines(1)
		})
		hasSummary := strings.TrimSpace(it.Summary) != ""
		key := "todo-full-" + it.RefID
		full := cosapprUI().expanded[key]
		if hasSummary {
			// 摘要默认 1 行（干净）；展开全文后在卡内 Wrap（点击 hover 区的「展开全文」）。
			if full {
				ui.Text(c, it.Summary).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
			} else {
				ui.Text(c, fmt.Sprintf("%s · %s", cosTodoBucketLabel(it.Bucket), firstLine(it.Summary))).
					FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).MaxLines(1).Ellipsis("…")
			}
		} else {
			ui.Text(c, cosTodoBucketLabel(it.Bucket)).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
		}
		// 动作行常显（创始人 2026-12-27「这些功能在哪儿」：hover 隐藏=找不到；通用验收项：
		// 功能入口不许藏 hover/手势）。card.Hovered() 只做高亮。
		if true {
			ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Children(func() {
				if hasSummary {
					tb := ui.ButtonBase(c.Key(s.key(key))).Shrink(0).Margin(0, 0, 6, 0).
						Label(map[bool]string{true: "收起", false: "展开全文"}[full])
					tb.Children(func() {
						ui.Text(c, map[bool]string{true: "收起", false: "展开全文"}[full]).
							FontSize(textXs).TextColor(p.MutedForeground)
					})
					if tb.Clicked() {
						st := cosapprUI()
						if st.expanded[key] {
							delete(st.expanded, key)
						} else {
							st.expanded[key] = true
						}
					}
				}
				// AI 诊断（①）：带对象的一次诊断（复用底部对话框线程）。
				a.cosDiagBtn(c, s, p, cosSecTodo, "todo-"+it.RefID, cosDiagPromptTodo(it))
				// 服务端提供的处置动作（两步确认）——待办分区与工作台共用单源。
				a.cosInboxActionButtons(c, s, p, it)
				if it.DraftApprovalID != "" {
					ui.Button(c, "去审批").Key("todo-go-" + it.RefID).OnClick(func() {
						// 2'6 处理闭环：直达该审批（双栏选中+右列详情即展开），并记回跳。
						ast := cosapprUI()
						ast.selected = it.DraftApprovalID
						ast.pendingReturn = cosSecApprovals
						found := false
						for _, ap := range s.approvals {
							if ap.ID == it.DraftApprovalID {
								found = true
								break
							}
						}
						if !found {
							s.note = "该待办的审批 " + it.DraftApprovalID + " 不在待批列表（可能已处理或已过期），已展示第一张待批"
						}
						a.cosEnterSection(s, cosSecApprovals)
					})
				}
			})
		}
		// 诊断行（①AI 诊断）：已诊断/诊断中/失败 → 常显（结论 + [采纳][看依据]）。
		diagKey := "todo-" + it.RefID
		prompt := cosDiagPromptTodo(it)
		var accept func()
		acceptLabel := ""
		if act, ok := cosTodoDiagAccept(it, cosDiagGet().verdict[diagKey]); ok {
			act := act
			accept = func() { a.cosInboxDoAction(s, act) }
			acceptLabel = act.Label
		}
		a.cosDiagLine(c, s, p, cosSecTodo, diagKey, prompt, acceptLabel, accept)
		// 主动巡检（bucket=proactive）：看详情 ▾ → 就地展开计数/草稿列表/告警明细。
		if it.Bucket == "proactive" {
			a.cosProactiveSection(c, s, p, it)
		}
	})
}

// cosTodoConfirming 该待办是否处于某种确认/展开态（hover 动作行需保持可见，
// 否则鼠标移向确认钮时行消失）。纯读 UI 状态。
func cosTodoConfirming(it cosInboxItem) bool {
	st := cosapprUI()
	for k := range st.expanded {
		if strings.HasPrefix(k, "todo-act-"+it.RefID) || strings.HasPrefix(k, "diag-ok-todo-"+it.RefID) ||
			k == "todo-full-"+it.RefID {
			return true
		}
	}
	return false
}

// cosSLAInk SLA 计时变色（大厂取经 P1）：>72h 红（超期），>24h 琥珀（该管了），
// 其余 Muted。age 单位分钟。
func cosSLAInk(p *theme.Palette, ageMinutes int) ui.Color {
	switch {
	case ageMinutes >= 72*60:
		return p.Destructive
	case ageMinutes >= 24*60:
		return cvIndAmber(p)
	}
	return p.MutedForeground
}

// cosInboxActionButtons 一条待办的服务端处置动作（两步确认）——待办分区与
// 工作台共用单源。Key 构造前 Context.Key 设。
func (a *App) cosInboxActionButtons(c *ui.Context, s *cosPanel, p *theme.Palette, it cosInboxItem) {
	// 运营 IA：第一条动作（验收类）=主操作 Primary；其余（返工类）=次操作 outline；
	// 都走两步确认（危险动作两步确认），就地完成不跳页。
	first := true
	for i, act := range it.Actions {
		if cosInboxActionKind(act) == "" {
			continue
		}
		if cosInboxActionKind(act) == "jump" {
			// 只读跳转（如「去学习中心」）：直接开控制台页面（base+url），不写任何东西。
			jb := ui.ButtonBase(c.Key(s.key("todo-act-" + it.RefID + "-" + strconv.Itoa(i)))).Shrink(0).Label(act.Label)
			jb.Children(func() { ui.Text(c, act.Label).FontSize(textXs).TextColor(cosPrimaryInk(p)) })
			if jb.Clicked() {
				openExternalWeb(cosBaseURL() + act.URL)
			}
			continue
		}
		confKey := "todo-act-" + it.RefID + "-" + strconv.Itoa(i)
		conf := cosapprUI().expanded[confKey]
		label := act.Label
		if conf {
			label = "确认：" + act.Label + "？"
		}
		do := func() {
			ast := cosapprUI()
			if !conf {
				ast.expanded[confKey] = true // 第一步：进入确认态
				return
			}
			delete(ast.expanded, confKey) // 第二步：执行
			a.cosInboxDoAction(s, act)
		}
		if first {
			first = false
			ui.PrimaryButton(c, label).Key(s.key(confKey)).Shrink(0).OnClick(do)
			continue
		}
		ui.Button(c.Key(s.key(confKey)), label).Shrink(0).OnClick(do) // 间距交给所在 Row 的 Gap(6)
	}
}

// cosTodoNotifyBuckets 通知三桶（2'7 控制台「通知」频道并入待办）：它们本质是待办
// ——有人等你回/等你接力/等你复核。PROBE（2026-12-28 curl 实测）：review 桶在场
// （盛包 3 条，字段同 stuck 形状：bucket/ref_type/ref_id/title/summary/priority/
// age_minutes/expires_in_minutes/actions[]）；reply 与 relay_gate 本期无实际样本，
// 按同一端点契约渲染，出现即如实显示。actions[] 里的端点是 POST（写操作）——
// 客户端一律不调，「去处理」开控制台，写操作在控制台（只读线）。
var cosTodoNotifyBuckets = map[string]string{
	"reply":      "待回复",
	"relay_gate": "接力闸",
	"review":     "待复核",
}

// cosTodoBucketLabel 桶名→中文（设计基准：raw 字段名不上屏）；未知桶如实原样。
func cosTodoBucketLabel(bucket string) string {
	if l, ok := cosTodoNotifyBuckets[bucket]; ok {
		return l
	}
	switch bucket {
	case "todo":
		return "待办"
	case "stuck":
		return "卡住"
	case "approval":
		return "待审批"
	case "proactive":
		return "主动巡检"
	case "learning":
		return "学习"
	}
	return bucket
}

// cosTodoBadgeCount 待办角标=L2 数+通知三桶之和（去重：三桶项自身已是 L2 就不
// 重复计——L2 判定与卡片同源 stuck/priority>=3）。纯函数，测试靶。
func cosTodoBadgeCount(levels map[string]int, items []cosInboxItem) int {
	n := levels["L2"]
	for _, it := range items {
		if _, ok := cosTodoNotifyBuckets[it.Bucket]; ok && it.Bucket != "stuck" && it.Priority < 3 {
			n++
		}
	}
	return n
}

func cosAgeLabel(min int) string {
	switch {
	case min < 60:
		return fmt.Sprintf("%d 分钟", min)
	case min < 60*24:
		return fmt.Sprintf("%d 小时", min/60)
	default:
		return fmt.Sprintf("%d 天", min/1440)
	}
}

// cosBriefContent 今日运营分区：结论 hero + 今日新单 + 存量 + 规则卡点 + 首要风险。
func (a *App) cosBriefContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s.briefErr != "" {
		// 今日运营两态（2026-12-28 创始人「经营指标/任务指标/整体订单和任务进行情况，
		// 不论是无人车还是盛包」）：盛包 operations-brief 不可用（404 盛包专属）时 →
		// 看是不是无人车租户（platform/tasks 可用）→ 渲染无人车版今日运营；都不是才示错。
		if a.cosUnmannedBriefTry(c, s, p) {
			return
		}
		ui.Column(c).Padding(12).Children(func() {
			ui.Text(c, cosHumanErrorText(s.briefErr)).FontSize(textBody).TextColor(p.MutedForeground)
		})
		return
	}
	if s.brief == nil {
		cosLoadingLine(c, p)
		return
	}
	bf := s.brief
	// 资源池摘要行（P0-1：总览只放摘要；完整卡在我的工作 → 智能体团队 · 团队）。
	a.cosResourcePoolEnsure(s)
	a.cosWorkbenchEnsureStream(s)
	// 分区头压短（创始人截图 6）：一句够。
	ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 0, 12).Children(func() {
		ui.Text(c, "今日运营 · 数字与要盯的事").
			FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
	})
	// P0-2 总览定序（R-16 前四层）：一句话（V-06）→ 建议条 ≤3（V-04 基础版）→ 价值流看板（V-01）→ 资源池摘要 → 既有指标带/问题队列。
	a.cosValueStreamTop(c, s, p)
	a.cosValueStreamBoard(c, s, p)
	if rp := cosResourcePoolGet(); rp.data != nil {
		ui.Text(c, cosResourcePoolSummaryText(rp.data)).FontSize(textXs).TextColor(p.MutedForeground).
			Padding(4, 12, 0, 0).MaxLines(2).Wrap()
	}
	// 顶部指标带（三段等高，创始人截图 5）：今日新单+环比 / 金额 / 存量签收率 / 人工待办占比。
	// 迷你趋势：today_orders.trend 真值在场（近 7 日逐日新单，PROBE 2026-12-28）——有就画。
	{
		ro, ex, wf := bf.TodayOrders, bf.Execution, bf.Workflow
		var trend []float64
		for _, t := range ro.Trend {
			trend = append(trend, float64(t.Count))
		}
		amtDelta := ""
		if ro.AmountCovered > 0 {
			amtDelta = fmt.Sprintf("%d 单有金额", ro.AmountCovered)
		}
		a.cosMetricStrip(c, p, []cosMetric{
			{Label: "今日新单", Value: fmt.Sprintf("%d", ro.Count),
				Delta:       cosMetricDelta(ro.Count, ro.PreviousDayCount, ro.DeltaPercent),
				Directional: true, Up: ro.Delta >= 0, GoodUp: true, Trend: trend,
				// 死数据→活入口（创始人 2026-12-28）：数字都能点去处理。
				Hint: "订单监控 ›", OnClick: func() { a.cosEnterSection(s, cosSecOrders) }},
			{Label: "金额", Value: fmt.Sprintf("¥%.2f", ro.AmountTotal), Delta: amtDelta,
				Hint: "订单监控 ›", OnClick: func() { a.cosEnterSection(s, cosSecOrders) }},
			// SignedRate 后端已是百分数（52.7 而非 0.527，2026-12-27 盛包真机实测：
			// 指标带曾再乘 100 显成 5270.0%）——直接用，不再乘。
			{Label: "存量签收率", Value: fmt.Sprintf("%.1f%%", ex.SignedRate),
				Delta: fmt.Sprintf("已签收 %d / 存量 %d", ex.Signed, ex.ActiveOrders),
				Hint:  "订单监控 ›", OnClick: func() { a.cosEnterSection(s, cosSecOrders) }},
			{Label: "人工待办占比", Value: fmt.Sprintf("%.0f%%", float64(wf.ManualPending)/float64(maxF(wf.Total, 1))*100),
				Delta: fmt.Sprintf("人工待办 %d / 流程 %d", wf.ManualPending, wf.Total),
				Hint:  "流程看板 ›", OnClick: func() { a.cosEnterSection(s, cosSecBoard) }},
		})
	}
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).Padding(12).Children(func() {
			// 0. 待处理问题单（用户要求：所有功能都要明确什么单、有什么问题、怎么处理）。
			//    数据只用已按角色过滤的报警样例，不绕过分工；没有样例不造单号。
			a.cosBriefIssueQueue(c, s, p)
			// 1. 首要风险置顶（2026-12-29 截图）：先盯风险再读结论；每条补一行「怎么办」
			//    （1 行截断，点击展开完整+证据）；「展开全部 N 条 ▾」小文字钮在卡标题行右侧。
			if len(bf.Priorities) > 0 {
				cosSectionCard(c, p, "首要风险", func() {
					if len(bf.Priorities) > 3 {
						key := "brief-risks-full"
						full := cosapprUI().expanded[key]
						lbl := "展开全部 ▾"
						if full {
							lbl = "收起 ▴"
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
				}, func() {
					show := bf.Priorities
					if !cosapprUI().expanded["brief-risks-full"] && len(show) > 3 {
						show = show[:3]
					}
					for i, pr := range show {
						a.cosBriefRiskRow(c, s, p, i, pr)
					}
				})
			}
			// 2. 总体结论（结论分行，2026-12-29 截图）：卡标题一行，结论粗体单行、
			//    摘要独立成段（默认 3 行，长才出「展开 ▾」）、事实行垫底。
			cosSectionCard(c, p, "总体结论", func() {
				sum := strings.TrimSpace(bf.Overall.Summary)
				if len([]rune(sum)) > 80 {
					key := "brief-summary-full"
					full := cosapprUI().expanded[key]
					lbl := "展开 ▾"
					if full {
						lbl = "收起 ▴"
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
			}, func() {
				verdict := strings.TrimSpace(bf.Overall.VerdictLabel)
				if verdict == "" {
					verdict = cosHumanTerm(bf.Overall.Verdict)
				}
				if verdict == "" {
					verdict = "已生成"
				}
				ui.Text(c, verdict).FontSize(textBody).FontWeight(600).TextColor(p.Foreground).Wrap()
				sum := strings.TrimSpace(bf.Overall.Summary)
				if sum != "" {
					if cosapprUI().expanded["brief-summary-full"] {
						ui.Text(c, sum).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
					} else {
						ui.Text(c, sum).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).MaxLines(3).Wrap()
					}
				}
				ex, wf := bf.Execution, bf.Workflow
				ui.Text(c, fmt.Sprintf("存量 %d 单 · 履约中 %d · 流程 %d 条 · 进行中 %d",
					ex.ActiveOrders, ex.InProgress, wf.Total, wf.InProgress)).
					FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).MaxLines(1)
			})
			// 3. 阶段卡片（2026-12-29 截图）：今日四任务（备货/发货/验收/关单）各一张
			//    tile（阶段名/单数/「今日到期 · 超期」副注，超期红值）；整卡可点去订单监控。
			a.cosordersEnsure(s)
			if ost := cosordersSt; ost != nil && ost.board != nil && len(ost.board.Tasks) > 0 {
				cosSectionCard(c, p, "今日任务指标", func() {
					jb := ui.ButtonBase(c.Key(s.key("brief-task-go"))).Shrink(0).Label("订单监控 ›")
					jb.Children(func() { ui.Text(c, "订单监控 ›").FontSize(textXs).TextColor(cosPrimaryInk(p)) })
					if jb.Clicked() {
						a.cosEnterSection(s, cosSecOrders)
					}
				}, func() {
					row := ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(8)
					row.Children(func() {
						for _, t := range ost.board.Tasks {
							t := t
							accent := ui.Color{}
							var sub []string
							if t.Overdue > 0 {
								accent = p.Destructive
								sub = append(sub, fmt.Sprintf("超期 %d", t.Overdue))
							}
							sub = append(sub, fmt.Sprintf("今日到期 %d", t.DueToday))
							cosStatTile(c, p, t.Label, fmt.Sprintf("%d 单", t.Count), accent, cosTileOpts{
								Sub:     strings.Join(sub, " · "),
								Key:     "brief-task-" + t.Key,
								OnClick: func() { a.cosEnterSection(s, cosSecOrders) },
							})
						}
					})
				})
			}
			// 4. 规则卡点（截图 3）：前 3 条 + 细进度条（占最大条比例，语义色）；
			//    R4/R5 可点跳订单监控（cosAskRuleJump 现成映射，其余不猜）；
			//    「展开全部 N 条 ▾」小文字钮在卡标题行右侧。
			var ruleRows []cosBriefRule
			for _, r := range bf.Workflow.ByRule {
				if r.InProgress > 0 {
					ruleRows = append(ruleRows, r)
				}
			}
			if len(ruleRows) > 0 {
				cosSectionCard(c, p, "规则卡点（进行中）", func() {
					if len(ruleRows) > 3 {
						key := "brief-rules-full"
						full := cosapprUI().expanded[key]
						lbl := "展开全部 ▾"
						if full {
							lbl = "收起 ▴"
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
				}, func() {
					show := ruleRows
					if !cosapprUI().expanded["brief-rules-full"] && len(show) > 3 {
						show = show[:3]
					}
					max := 1
					for _, r := range show {
						if r.InProgress > max {
							max = r.InProgress
						}
					}
					for _, r := range show {
						a.cosBriefRuleRow(c, s, p, r, max)
					}
				})
			}
			// 数据新鲜度（时间本地化；小字尾行）
			ui.Text(c, fmt.Sprintf("数据更新于 %s · 新鲜度 %s", cosalertsTime(bf.GeneratedAt), freshLabel(bf.Sync.DataFresh))).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 8)
		})
	})
	// 今日运营也能点问题单里的订单看详情（只读；复用订单监控/弹层）。
	a.cosOrdersDueDetailOverlay(c, s, p)
}

// cosBriefIssueQueue 今日运营顶部的「待处理问题单」：规则命中落到具体订单（哪单/什么问题/
// 怎么处理）。只用已按角色过滤的 /alerts 样例（不绕过分工）；没有样例的规则不造单号。
func (a *App) cosBriefIssueQueue(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s == nil || s.client == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	// 测试/无 HTTP 客户端的调用不触发后台拉取；真实客户端（登录后 base+hc 均在场）才拉。
	if strings.TrimSpace(s.client.base) != "" && s.client.hc != nil {
		a.cosalertsEnsure(s)
	}
	st := cosalertsSt
	var resp *cosAlertsResp
	loading, errMsg := false, ""
	if st != nil {
		if st.tenant == cur && st.data != nil {
			resp = st.data.Alerts
		} else {
			loading = st.loading || st.fetching
			if st.tenant == cur {
				errMsg = st.err
			}
		}
	}
	cosSectionCard(c, p, "待处理问题单", func() {
		if mgBtn(c.Key(s.key("brief-issue-all")), p, btnOpt{V: btnGhost, Sm: true, Label: "异常页全部 ›"}).Shrink(0).Clicked() {
			a.cosEnterSection(s, cosSecAlerts)
		}
	}, func() {
		if resp == nil {
			msg := "当前没有可用的报警样例。"
			if loading {
				msg = "正在加载问题单…"
			} else if errMsg != "" {
				msg = "问题单暂时读取失败。"
			}
			ui.Text(c, msg).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			if errMsg != "" {
				rb := ui.Button(c.Key(s.key("brief-issue-retry")), "重试").Shrink(0)
				rb.OnClick(func() { a.cosalertsFetch(s) })
			}
			return
		}
		// 多给一条（前 4 条规则）：owner 视角下 R1/R2/R11/R10 都能落到具体单，
		// 其余规则由隐藏提示 + 「异常页全部 ›」兜底。
		rules, hiddenRules, hiddenHits := cosOMFocusRules(resp.Alerts, 4, 2)
		if len(rules) == 0 {
			ui.Text(c, "当前没有需要处理的命中问题单。").FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			return
		}
		ui.Text(c, "按严重度与命中量列出具体订单；点订单看详情与处理步骤。").
			FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		for _, r := range rules {
			a.cosIssueRuleBlock(c, s, p, r, "brief")
		}
		if hiddenRules > 0 {
			ui.Text(c, fmt.Sprintf("另有 %d 条规则（共 %d 条命中）未展开，点「异常页全部 ›」查看。", hiddenRules, hiddenHits)).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		}
	})
}

// cosBriefRuleRow 一条规则卡点：R号 标题 …… 条数（右对齐）+ 细进度条（占最大条比例，
// 语义色=对应报警严重度[已加载才知]；未加载用 Primary 中性，不编）。可跳的整行可点。
func (a *App) cosBriefRuleRow(c *ui.Context, s *cosPanel, p *theme.Palette, r cosBriefRule, max int) {
	ink := cosBriefRuleInk(p, r.Rule)
	ratio := float32(r.InProgress) * 100 / float32(maxF(max, 1))
	body := func() {
		ui.Column(c).FillWidth().MinWidth(0).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, r.Rule+" "+r.Title).FontSize(textXs).TextColor(p.Foreground).
					Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				ui.Text(c, fmt.Sprintf("%d 条", r.InProgress)).FontSize(textXs).TextColor(p.MutedForeground).
					Shrink(0).Width(52).TextAlign(ui.End).MaxLines(1)
			})
			cosBar(c, p, ratio, ink)
		})
	}
	// 行：左 = 可点跳转主体（R4/R5 跳订单监控）或纯内容；右 = 「建议调整」小文字钮（规则提案）。
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(2, 0, 0, 0).Children(func() {
		if jump := cosAskRuleJump(r.Rule); jump != "" {
			b := ui.ButtonBase(c.Key(s.key("brief-rule-" + r.Rule))).Grow(1).MinWidth(0).Shrink(0).
				Radius(radiusXs).Padding(4).AlignItems(ui.Start).Label(r.Rule + " " + r.Title)
			if b.Hovered() {
				b.Background(p.Muted.Alpha(0.4))
			}
			b.Children(body)
			if b.Clicked() {
				if jump == cosSecBoard {
					a.cosboardOpenRule(s, r.Rule)
				} else {
					a.cosEnterSection(s, jump)
				}
			}
		} else {
			col := ui.Column(c).Grow(1).MinWidth(0).Children(body)
			_ = col
		}
		a.cosSuggestBtn(c, s, p, "brief-"+r.Rule, r.Rule, r.Rule+" "+r.Title)
	})
	a.cosSuggestForm(c, s, p, "brief-"+r.Rule, r.Rule)
}

// cosBriefRuleInk 规则严重度语义色：报警数据已加载就按同一规则查（error 红/warn 琥珀/
// info 灰）；没加载用 Primary 中性——不编严重度。
func cosBriefRuleInk(p *theme.Palette, rule string) ui.Color {
	if st := cosalertsSt; st != nil && st.data != nil && st.data.Alerts != nil {
		for _, r := range st.data.Alerts.Alerts {
			if r.Rule == rule {
				switch r.Severity {
				case "error":
					return p.Destructive
				case "warn":
					return cvIndAmber(p)
				}
				return p.MutedForeground
			}
		}
	}
	return cosPrimaryInk(p)
}

// cosBriefRiskRow 一条首要风险：色点 + 类别:标题 / 「怎么办」1 行截断 / 点击展开完整+证据；
// 展开后右下一颗「问 COS 助手 ›」（预填该卡内容发首条，2026-12-28「死数据」：
// 风险要能直接问出处治）。
func (a *App) cosBriefRiskRow(c *ui.Context, s *cosPanel, p *theme.Palette, idx int, pr cosBriefPriority) {
	key := fmt.Sprintf("brief-risk-%d", idx)
	open := cosapprUI().expanded[key]
	ink := cvIndAmber(p)
	if pr.Severity == "error" {
		ink = p.Destructive
	}
	wrap := func(txt string) {
		ui.Text(c, txt).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	ui.Column(c).FillWidth().Margin(2, 0, 0, 0).Children(func() {
		b := ui.ButtonBase(c.Key(s.key(key))).FillWidth().Shrink(0).Radius(radiusXs).Padding(4).
			AlignItems(ui.Start).Label(pr.Category + "：" + pr.Title)
		if b.Hovered() {
			b.Background(p.Muted.Alpha(0.4))
		}
		b.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Box(c).Width(6).Height(6).Radius(3).Background(ink)
				ui.Text(c, pr.Category+"："+pr.Title).FontSize(textSm).TextColor(p.Foreground).
					Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			})
			if act := strings.TrimSpace(pr.Action); act != "" {
				if open {
					wrap("怎么办：" + act)
				} else {
					ui.Text(c, "怎么办："+act).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
				}
			}
			if open {
				for _, ev := range pr.Evidence {
					wrap("证据：" + ev)
				}
			}
		})
		if b.Clicked() {
			ast := cosapprUI()
			if ast.expanded[key] {
				delete(ast.expanded, key)
			} else {
				ast.expanded[key] = true
			}
		}
		if open {
			ui.Row(c).FillWidth().Justify(ui.End).Children(func() {
				qb := ui.ButtonBase(c.Key(s.key(key + "-ask"))).Shrink(0).Label("问 COS 助手 ›")
				qb.Children(func() {
					ui.Text(c, "问 COS 助手 ›").FontSize(textXs).TextColor(cosPrimaryInk(p))
				})
				if qb.Clicked() {
					lines := []string{"【承诺 OS · 首要风险】" + pr.Category + "：" + pr.Title}
					if act := strings.TrimSpace(pr.Action); act != "" {
						lines = append(lines, "系统建议："+act)
					}
					for i, ev := range pr.Evidence {
						if i >= 2 {
							break
						}
						lines = append(lines, "证据："+ev)
					}
					lines = append(lines, "这条风险我现在能做什么？需要先看哪些数据？")
					a.cosAskOpenData(s, cosSecBrief, cosAskJoin(lines...))
				}
			})
		}
	})
}

func (a *App) cosBriefCard(c *ui.Context, p *theme.Palette, children func()) ui.Element {
	if cosWBEmbeddedModule {
		card := ui.Column(c).FillWidth().Padding(4, 0, 7, 0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.45))
		card.Margin(0, 0, 8, 0)
		card.Children(children)
		return card
	}
	card := ui.Column(c).Radius(radiusMd).Border(1, p.Border.Alpha(0.85)).Background(p.Card).Padding(12)
	card.Margin(0, 0, 10, 0)
	card.Children(children)
	return card
}

func freshLabel(fresh bool) string {
	if fresh {
		return "正常"
	}
	return "可能滞后（以页面标注时间为准）"
}

func maxF(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// cosClearSections 退出/换账号时清分区数据，避免拿旧租户的账当新的看。
func cosClearSections(s *cosPanel) {
	// 分区置空而不是写死 workbench：下次登录由 ProfileHome（岗位契约）决定默认落点。
	s.section, s.inbox, s.inboxErr = "", nil, ""
	s.brief, s.briefErr = nil, ""
	s.tenants, s.tenantIdx = nil, 0
	cosrulesSt = nil
	cossourceSt = nil
	cosmembersSt = nil
	cosapprovalcenterSt = nil
	cosCoachReset()
	cosAskReset()
	cosAIReset()
	cosvehiclesSt = nil
	cosreconcileSt = nil
	cosplanSt = nil
	cosbillingSt = nil
	cosconnectorsSt = nil
	coscapabilitiesSt = nil
	cospluginToolsSt = nil
	cosWLSt = nil
	cosAutomationsSt = nil
	cosWorkflowsSt = nil
	cosAppsSt = nil
	cosNoticesSt = nil
	cosWorkspaceFilesSt = nil
	cosVehicleOpsSt = nil
	cosPropSt = nil
	cosOnboardingSt = nil
	cosOrderMonitorSt = nil
	cosConfigCenterSt = nil
	cosGroupSwapSt = nil
	cosReconOpsSt = nil
	cosSystemSt = nil
	cosPlatformAdminSt = nil
	cosAdminGuideSt = nil
	cosSysExtraSt = nil
	cosSsoGroupsSt = nil
	cosNavGroupOpen = map[string]bool{}
	cosNavGroupCollapsed = map[string]bool{}
	cosOpsIntelSt = nil
	cosMy2FASt = nil
	cosLlmGatewaySt = nil
	cosPlatformLlmSt = nil
	cosConsoleDrillSt = nil
}
