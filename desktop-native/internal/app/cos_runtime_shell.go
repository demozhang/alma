package app

// 统一 Runtime 共享壳（H-20270102-02）· 与 Alma 统一工作台的集成入口。
//
// 集成方式（最小侵入、不跳页）：
//   - 顶栏「收件箱」入口默认隐藏（仅 adapter Ready 后可见，viewer 只读查看）；点击在当前 content 区域
//     打开统一 Runtime 覆盖层（cosRTOverlay），关闭后回到原分区原位置（原分区状态未动）；
//   - 地址栏深链 #/work-item/:id、#/approval/:id、#/alert/:id、#/receipt/:id、#/work-inbox?筛选
//     在 cosMainShell 渲染前应用（cosRTEnsure().ApplyURL()），只切覆盖层状态并 replaceState，
//     不整页导航/刷新；
//   - 常驻对话侧栏在宿主线程数据就绪时直接渲染 cosWorkbenchThread（同一线程/同一 composer），
//     数据未就绪回退到共享卡片的只读视图；
//   - 默认数据源为本地只读样例（mock adapter），不连真实后端、不写业务库、不调用旧写口。

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// 收件箱图标（lucide inbox）。
var cosIRuntimeInbox = lucide(`<polyline points="22 12 16 12 14 15 10 15 8 12 2 12"/><path d="M5.45 5.11 2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z"/>`)

// cosRTRuntimeEntryOverride 测试/本地验证可显式开启入口（默认 nil=按适配器/后端能力判定）。
var cosRTRuntimeEntryOverride *bool

// cosRTRuntimeEntryVisible 顶栏入口与深链默认隐藏：未接后端（仅本地 mock 样例）时不往生产界面
// 塞样例数据；H-20270102-01 契约接入远程适配器/能力字段后自动可见（可回退）。
func cosRTRuntimeEntryVisible() bool {
	if cosRTRuntimeEntryOverride != nil {
		return *cosRTRuntimeEntryOverride
	}
	st := cosRTEnsure()
	return st != nil && st.AdapterReady()
}

// cosRTSessionActor 从登录会话（cosPanel）派生前端呈现用 actor（不参与授权；服务端按会话硬校验）。
func cosRTSessionActor(s *cosPanel) cosRTActor {
	if s == nil || s.client == nil {
		return cosRTActor{}
	}
	c := s.client
	role := strings.ToLower(strings.TrimSpace(c.role))
	return cosRTActor{
		UserID:        strings.TrimSpace(c.userID),
		Name:          strings.TrimSpace(c.userName),
		Role:          role,
		TenantKey:     strings.TrimSpace(c.tenant),
		Viewer:        role == "viewer",
		PlatformDrill: c.platform,
	}
}

// cosRTSessionScope 登录会话隔离键（租户+账号+角色+平台身份）；切换时清空前端会话态避免串号。
func cosRTSessionScope(s *cosPanel) string {
	if s == nil || s.client == nil {
		return ""
	}
	c := s.client
	p := "tenant"
	if c.platform {
		p = "platform"
	}
	return strings.Join([]string{strings.TrimSpace(c.tenant), strings.TrimSpace(c.userID), strings.ToLower(strings.TrimSpace(c.role)), p}, "|")
}

// cosRTBindSession 在打开覆盖层/应用深链之前绑定登录会话作用域：
// 首次绑定时保留本次 URL 深链（先绑再 ApplyURL，深链首帧不被重置）；
// 作用域真变化时 SetSessionScope 会重置会话态并清旧 hash（不重放旧对象）。
func (a *App) cosRTBindSession(s *cosPanel) {
	if s == nil || s.client == nil {
		return
	}
	if s.client.userID == "" && s.client.role == "" && s.client.tenant == "" {
		return
	}
	st := cosRTEnsure()
	st.SetSessionScope(cosRTSessionScope(s), cosRTSessionActor(s))
}

// cosRTOpenFromTopbar 顶栏「收件箱」：先绑定会话作用域再打开覆盖层（避免首帧被 SetSessionScope 重置，
// M5）；第一次打开覆盖层；已在覆盖层则回到收件箱首页。不切 section、不跳页；原页面数据/滚动/筛选保持不变。
func (a *App) cosRTOpenFromTopbar(s *cosPanel) {
	a.cosRTBindSession(s)
	st := cosRTEnsure()
	if st.Open {
		st.BackToInbox()
		return
	}
	st.OpenInbox()
}

// cosRTOverlay 覆盖层入口（同一 content 区域渲染；不导航）。
func (a *App) cosRTOverlay(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosRTEnsure()
	// 会话隔离（幂等）：作用域已在主壳/顶栏打开前绑定；这里再调一次只更新 actor，不会重置已打开的覆盖层。
	a.cosRTBindSession(s)
	// 常驻对话侧栏：宿主线程就绪时复用 cosWorkbenchThread（同一线程/同一 composer）。
	st.Dock.HostThread = func(ctx *ui.Context, pal *theme.Palette) bool {
		return a.cosRTDockThread(ctx, s, pal)
	}
	// 审批卡「去审批中心」入口：既有审批中心页面（只读/既有审批线；不属于原地写闭环）。
	st.OpenApprovalCenter = func() {
		st.CloseOverlay()
		a.cosEnterSection(s, cosSecApprovalCenter)
	}
	cosRTOverlayView(c, p, st)
}

// cosRTDockThread 在常驻侧栏里渲染工作台同一线程（复用 cosWorkbenchThread 全链路）。
// 返回 false = 线程数据尚未加载（调用方回退到共享卡片的只读样例视图）。
func (a *App) cosRTDockThread(c *ui.Context, s *cosPanel, p *theme.Palette) bool {
	if s == nil || s.client == nil {
		return false
	}
	wb := cosWBGet()
	if wb == nil {
		return false
	}
	if cosTenantIsUnmanned(s) {
		a.cosWorkbenchThread(c, s, p, nil, wb, nil)
		return true
	}
	wi := cosWIGet()
	if wi == nil || wi.data == nil || wi.err != "" {
		return false
	}
	a.cosWorkbenchThread(c, s, p, wi, wb, wi.data)
	return true
}

// cosRTSyncDeepLink 主壳每帧调用：先绑定会话作用域，再应用地址栏 hash/query 深链
// （首次绑定保留当前深链；作用域真变化时 SetSessionScope 已清旧 hash 且旧深链被跳过）。
func (a *App) cosRTSyncDeepLink(s *cosPanel) {
	if !cosRTRuntimeEntryVisible() {
		return
	}
	a.cosRTBindSession(s)
	st := cosRTEnsure()
	st.ApplyURL()
}
