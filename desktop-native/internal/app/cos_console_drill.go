package app

// 平台控制台「目标租户」drill-in 选择器（2026-12-29 方案 B 补充，创始人确认「补吧」）。
//
// 背景：控制台模式（?open=platform-admin + s.client.platform）下深链到 7 个租户级
// section（能力版本/应用市场/数据源/映射与权限/运维与智能/对账）时，平台管理员没有
// 租户上下文（c.tenant 为空），页面全量拉取失败/无数据。本文件补一个内存级「目标租户」
// 选择器：只作为这 6 个页面的请求上下文/筛选条件，绝不写 cos_alma_tenant cookie、
// 不切业务导航、不恢复租户轮询（cosPollSkip 保持跳过）。
//
// 口径（创始人口径）：tenant 查询参数只用于显式进入租户，drill 选择不落 URL；
// 选中状态是 App 内存（cosConsoleDrillSt），退出登录（cosClearSections）或退出
// 控制台模式（cosMainShell 首帧）即清空。

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosConsoleDrillState 目标租户选择（内存态；清空=回到「请先选择目标租户」）。
type cosConsoleDrillState struct {
	tenantID   string
	tenantName string
}

var cosConsoleDrillSt *cosConsoleDrillState

func cosConsoleDrillGetState() *cosConsoleDrillState {
	if cosConsoleDrillSt == nil {
		cosConsoleDrillSt = &cosConsoleDrillState{}
	}
	return cosConsoleDrillSt
}

// cosConsoleTenantSection 控制台里需要租户上下文的 7 个租户级分区（纯函数，测试靶）。
// 平台级三页（租户管理/平台治理/账号与角色，均在 cosSecPlatformAdmin 内）不受影响。
func cosConsoleTenantSection(sec string) bool {
	switch sec {
	case cosSecCapabilities, cosSecApps, cosSecSources, cosSecConfigCenter, cosSecOpsIntel, cosSecReconcile, cosSecLlmGateway:
		return true
	}
	return false
}

// cosConsoleDrillTenant 租户解析 helper 的控制台 override：控制台模式 + 租户级分区时
// 返回选中目标租户（未选=空），其余一律回落 s.client.tenantInfo()（现状不变）。
// 7 个页面所有 cur 取值点都改走这里，写口与读口同源，不会串租户。
func cosConsoleDrillTenant(s *cosPanel) (string, string) {
	if s == nil || s.client == nil {
		return "", ""
	}
	if cosConsoleMode(s) && cosConsoleTenantSection(s.section) {
		st := cosConsoleDrillGetState()
		if id := strings.TrimSpace(st.tenantID); id != "" {
			return id, st.tenantName
		}
		return "", ""
	}
	return s.client.tenantInfo()
}

// cosConsoleDrillNoTenant 控制台租户级分区且未选目标租户：不发请求、显示中性提示。
func cosConsoleDrillNoTenant(s *cosPanel) bool {
	return cosConsoleMode(s) && cosConsoleTenantSection(s.section) &&
		strings.TrimSpace(cosConsoleDrillGetState().tenantID) == ""
}

// cosConsoleDrillTenantLabel 选择器展示标签：名称 + ID（短于 9 位全称，否则尾 4 位）。
func cosConsoleDrillTenantLabel(id, name string) string {
	n, id := strings.TrimSpace(name), strings.TrimSpace(id)
	if id == "" {
		if n == "" {
			return "（未命名租户）"
		}
		return n
	}
	tail := id
	if len(id) > 8 {
		tail = "…" + id[len(id)-4:]
	}
	if n == "" {
		return id
	}
	return n + " · " + tail
}

// cosConsoleDrillSelect 选中目标租户：只写内存态。页面按 st.tenant != cur 自动清旧状态
// 并重拉（各页已有该守卫），这里不手动发请求。
func cosConsoleDrillSelect(t cosPlatformTenant) {
	st := cosConsoleDrillGetState()
	st.tenantID, st.tenantName = strings.TrimSpace(t.ID), strings.TrimSpace(t.Name)
}

// cosConsoleDrillClear 清除目标租户（幂等）：页面回到「请先选择目标租户」。
func cosConsoleDrillClear() {
	if cosConsoleDrillSt != nil {
		cosConsoleDrillSt.tenantID, cosConsoleDrillSt.tenantName = "", ""
	}
}

// cosConsoleDrillConfirmTag 写操作二次确认文案后缀：控制台 drill 时带「目标租户：名称（ID）」
// 保证操作者看得见写去哪；普通租户视图返回空串（文案不变）。
func cosConsoleDrillConfirmTag(s *cosPanel) string {
	if !cosConsoleMode(s) || !cosConsoleTenantSection(s.section) {
		return ""
	}
	id, name := cosConsoleDrillTenant(s)
	if strings.TrimSpace(id) == "" {
		return ""
	}
	return " · 目标租户：" + cosConsoleDrillTenantLabel(id, name)
}

// cosConsoleDrillListErrText 租户列表拉取失败的中文文案（固定文本，不露原始 err/URL）。
func cosConsoleDrillListErrText() string {
	return "目标租户列表拉取失败（服务暂时不可用或网络异常），请稍后重试。"
}

// cosConsoleDrillBar 控制台内容顶部的「目标租户」选择器：租户列表与「租户管理」页同源
// （复用 cosPlatformAdminState 与 GET /v1/tenants，幂等）；当前选中租户始终可见、可切换、
// 可清除；列表拉取失败走中文错误块 + 重试。
func (a *App) cosConsoleDrillBar(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosPlatformAdminEnsure(s)
	plat := cosPlatformAdminGetState()
	cosPlatformConsoleRestoreURL(s, plat)
	a.cosConsoleSyncHash(s, plat)
	drill := cosConsoleDrillGetState()
	ui.Column(c.Key(s.key("cos-drill"))).FillWidth().Shrink(0).Padding(12, 10, 4, 2).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			if cosConsoleMode(s) {
				ui.Button(c, "← 系统管理").Key(s.key("cos-drill-back")).Shrink(0).OnClick(func() {
					plat.tab = "tenants"
					plat.confirm, plat.actErr, plat.note = "", "", ""
					a.cosEnterSection(s, cosSecPlatformAdmin)
				})
			}
			ui.Text(c, "目标租户").FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Shrink(0)
			label := "请选择目标租户"
			if strings.TrimSpace(drill.tenantID) != "" {
				label = cosConsoleDrillTenantLabel(drill.tenantID, drill.tenantName)
			}
			ui.PopoverMenuButton(c, label, func(m *ui.Menu) {
				if plat.loading && !plat.loaded {
					m.Item("租户列表加载中…").Disabled(true)
					return
				}
				if len(plat.tenants) == 0 {
					m.Item("（暂无租户）").Disabled(true)
					return
				}
				for _, t := range plat.tenants {
					if m.Item(cosConsoleDrillTenantLabel(t.ID, t.Name)).Checked(drill.tenantID == t.ID).Chosen() {
						cosConsoleDrillSelect(t)
					}
				}
			})
			if strings.TrimSpace(drill.tenantID) != "" {
				ui.Button(c, "清除").Key(s.key("cos-drill-clear")).Shrink(0).OnClick(func() { cosConsoleDrillClear() })
			}
			if plat.loading {
				ui.Text(c, "加载中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			}
			ui.Box(c).Grow(1)
			ui.Button(c, "刷新租户列表").Key(s.key("cos-drill-reload")).Shrink(0).OnClick(func() {
				plat.err, plat.loaded = "", false
				a.cosPlatformAdminFetch(s)
			})
		})
		if strings.TrimSpace(drill.tenantID) != "" {
			ui.Text(c, "只读预览：以目标租户 "+cosConsoleDrillTenantLabel(drill.tenantID, drill.tenantName)+
				" 为上下文查看，不会改动数据；写入请由该租户所有者或运营操作。").FontSize(textXs).
				TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		}
		if plat.err != "" {
			cosHumanErrorBlock(c, p, s.key("cos-drill-err"), cosConsoleDrillListErrText())
			ui.Row(c).FillWidth().Margin(4, 0, 0, 0).Children(func() {
				ui.Button(c, "重试").Key(s.key("cos-drill-retry")).Shrink(0).OnClick(func() {
					plat.err, plat.loaded = "", false
					a.cosPlatformAdminFetch(s)
				})
			})
		}
	})
}

// cosConsoleDrillEmptyView 未选目标租户的中性空态（不红、不报错）：提示 + 指向顶部选择器。
func cosConsoleDrillEmptyView(c *ui.Context, p *theme.Palette) {
	ui.Column(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Text(c, "请先选择目标租户").FontSize(textBody).TextColor(p.Foreground).Padding(12, 12, 0, 12).Wrap()
		ui.Text(c, "用上方「目标租户」选择器选一个租户后，本页会按该租户拉取与渲染数据。").
			FontSize(textXs).TextColor(p.MutedForeground).Padding(0, 12, 12, 12).Wrap()
	})
}
