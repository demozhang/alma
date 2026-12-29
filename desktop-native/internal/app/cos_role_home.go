package app

// COS 岗位首页「我的工作」（cos_role_home.go）：工作台分区（cosSecWorkbench）的岗位分流入口。
//
// 契约（2026-12-29 底座）：
//   - 调用点：cos_sections.go cosMainShell 的 `case cosSecWorkbench:` → a.cosRoleHomeContent(c, s, p)。
//   - owner / platform（cosRoleProfileOf(s)）走现有全局工作台 a.cosWorkbenchContent，语义不变。
//   - 其余岗位（ops / finance / supply / warehouse / sales）走 a.cosMyWorkHomeContent：
//     本轮是占位（沿用现有工作台），由岗位首页实现替换成三块「今天要办的事」：
//     待我确认的审批 / 待处理异常（本岗）/ 待我推进的流程。
//   - 只改本文件（和新增的 cos_role_home_test.go）；要动既有文件先在回报里提范围。

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosRoleHomeContent 工作台分区按岗位分流。
func (a *App) cosRoleHomeContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	switch cosRoleProfileOf(s) {
	case cosProfileOwner, cosProfilePlatform:
		a.cosWorkbenchContent(c, s, p)
	default:
		a.cosMyWorkHomeContent(c, s, p)
	}
}

// cosMyWorkHomeContent 岗位「我的工作」页（占位实现：先用现有工作台，待替换）。
func (a *App) cosMyWorkHomeContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosWorkbenchContent(c, s, p)
}
