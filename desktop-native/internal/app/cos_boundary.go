package app

// 工作台渲染崩溃边界（小范围兜底，不吞所有异常）：
//   - 只包「左岗位栏 / 中页内容 / 右栏模块」三块；顶栏、toast、全局浮层不在里面。
//   - 某块渲染 panic 时拦一帧：清掉这块的加载态、写一条去重日志（同类同 key 只记一次，不刷屏），
//     画中文占位 + 「重试」+（可切时）「回到工作台 / 切到待办」，其余区域照常可用。
//   - 失败状态按 作用域+租户+账号+当前分区/模块 记录；下一帧不再重跑会 panic 的 body，直到用户点「重试」
//     或切换分区/模块（key 变了自然重画），避免每帧反复 panic/刷日志。
//   - 不伪造数据、不静默吞错：技术细节进日志，界面只给中文结果与下一步。

import (
	"fmt"
	"log"
	"runtime/debug"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosRenderFailure struct {
	Msg string
	At  time.Time
}

var (
	cosBoundaryMu     sync.Mutex
	cosBoundaryFailed = map[string]cosRenderFailure{}
)

// cosBoundaryKey 失败状态键：作用域 + 租户 + 账号，避免 A 账号/租户的坏页面挡住 B。
func cosBoundaryKey(s *cosPanel, scope string) string {
	tenant, account := "", ""
	if s != nil && s.client != nil {
		tenant, _ = s.client.tenantInfo()
		uid, email, _, _, _ := s.client.myIdentity()
		account = uid
		if account == "" {
			account = email
		}
	}
	return scope + "|" + tenant + "|" + account
}

func cosBoundaryLookup(key string) (cosRenderFailure, bool) {
	cosBoundaryMu.Lock()
	defer cosBoundaryMu.Unlock()
	f, ok := cosBoundaryFailed[key]
	return f, ok
}

func cosBoundaryRecord(key, what string, r any) cosRenderFailure {
	msg := fmt.Sprint(r)
	f := cosRenderFailure{Msg: msg, At: time.Now()}
	shouldLog := false
	cosBoundaryMu.Lock()
	if prev, ok := cosBoundaryFailed[key]; !ok || prev.Msg != msg {
		shouldLog = true
	}
	cosBoundaryFailed[key] = f
	cosBoundaryMu.Unlock()
	if shouldLog {
		log.Printf("cos render boundary: %s (%s): panic: %s\n%s", key, what, msg, debug.Stack())
	}
	return f
}

func cosBoundaryReset(key string) {
	cosBoundaryMu.Lock()
	delete(cosBoundaryFailed, key)
	cosBoundaryMu.Unlock()
}

// cosBoundaryResetAll 清空全部失败记录（测试隔离用；运行时不需要调用）。
func cosBoundaryResetAll() {
	cosBoundaryMu.Lock()
	cosBoundaryFailed = map[string]cosRenderFailure{}
	cosBoundaryMu.Unlock()
}

// cosBoundaryClearLoading 拦截 panic 后清掉常见加载态，避免重试后卡在「加载中」无限转圈。
func cosBoundaryClearLoading(s *cosPanel) {
	if s != nil {
		s.loading = false
	}
	if wi := cosWISt; wi != nil {
		wi.loading = false
	}
	if wb := cosWBSt; wb != nil {
		wb.modelLoading = false
	}
	if st := cosUnmannedGet(); st != nil {
		st.loading = false
	}
}

// cosSectionBoundary 包住一块渲染；body panic 时只拦这一块并画中文兜底。
// width > 0 用于右栏（保持右栏宽度与左分隔线）；否则占满当前容器。
// switchLabel/switchSec 非空且当前分区不是 switchSec 时提供「切换模块」按钮。
func (a *App) cosSectionBoundary(c *ui.Context, s *cosPanel, p *theme.Palette, scope, what string, width float32, switchLabel, switchSec string, body func()) {
	if c == nil || body == nil {
		return
	}
	key := cosBoundaryKey(s, scope)
	if f, ok := cosBoundaryLookup(key); ok {
		a.cosSectionBoundaryFallback(c, s, p, key, what, width, switchLabel, switchSec, f)
		return
	}
	func() {
		defer func() {
			if r := recover(); r != nil {
				f := cosBoundaryRecord(key, what, r)
				cosBoundaryClearLoading(s)
				a.cosSectionBoundaryFallback(c, s, p, key, what, width, switchLabel, switchSec, f)
			}
		}()
		body()
	}()
}

func (a *App) cosSectionBoundaryFallback(c *ui.Context, s *cosPanel, p *theme.Palette, key, what string, width float32, switchLabel, switchSec string, f cosRenderFailure) {
	prefix := "cos-boundary-"
	if s != nil {
		prefix = s.key("cos-boundary-")
	}
	col := ui.Column(c.Key(prefix + key))
	if width > 0 {
		col.Width(width).Shrink(0).FillHeight().Padding(16).
			BorderWidth(0, 0, 0, 1).BorderColor(p.Border.Alpha(0.7))
	} else {
		col.Grow(1).FillWidth().Padding(24)
	}
	col.Children(func() {
		ui.Column(c).FillWidth().MaxWidth(560).AlignSelf(ui.Start).Gap(8).Children(func() {
			ui.Text(c, what+"这次没有画出来").FontSize(textSm).FontWeight(600).TextColor(p.Foreground)
			ui.Text(c, "已拦截这一块，其他区域还能继续用。可以点「重试」重新加载，或切到别处再回来。").
				FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			ui.Text(c, "同类错误只记一条到运行日志；界面不伪造数据。").
				FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				if mgBtn(c.Key(prefix+"retry-"+key), p, btnOpt{V: btnOutline, Sm: true, Label: "重试"}).Shrink(0).Clicked() {
					cosBoundaryReset(key)
					c.Invalidate()
				}
				if switchLabel != "" && switchSec != "" && s != nil && s.section != switchSec {
					if mgBtn(c.Key(prefix+"switch-"+key), p, btnOpt{V: btnGhost, Sm: true, Label: switchLabel}).Shrink(0).Clicked() {
						cosBoundaryReset(key)
						a.cosEnterSection(s, switchSec)
					}
				}
			})
		})
	})
}
