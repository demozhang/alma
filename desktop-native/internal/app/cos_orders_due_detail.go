package app

// 订单监控任务卡（备货/发货/验收/关单）里的红色「超期 N 天」：
// 点击该单本行红色标记 → 弹出这笔订单的只读生命周期详情（单号、当前节点/路径、
// 断点/建议动作、命中告警、节点时间线）。只调只读 orderLifecycleOf；不调
// cosOrderObjectOf，因此 cosOrderLifecycleView 不会渲染「照这单再下一单」的写动作。
// 原有「点单号 → 下方订单列表搜索」保持不变。

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosOrdersDueDetailState struct {
	open    bool
	gen     int
	orderNo string
	sample  cosOrdersTaskSample
	notes   []string // 规则命中/负责人/原因等上下文（可选；订单监控入口带入）
	loading bool
	err     string
	lc      *cosOrderLifecycle
}

var cosOrdersDueDetailSt *cosOrdersDueDetailState

func cosOrdersDueDetail() *cosOrdersDueDetailState {
	if cosOrdersDueDetailSt == nil {
		cosOrdersDueDetailSt = &cosOrdersDueDetailState{}
	}
	return cosOrdersDueDetailSt
}

// cosOrdersTaskOverdueClickable 是否把这条样例订单的超期标记做成可点详情入口。
// 纯函数，守卫测试靶：非超期、或没有单号（无法查询）时保持普通文字。
func cosOrdersTaskOverdueClickable(s cosOrdersTaskSample) bool {
	return s.DueState == "overdue" && strings.TrimSpace(s.OrderNo) != ""
}

func (a *App) cosOrdersDueDetailOpen(s *cosPanel, x cosOrdersTaskSample) {
	a.cosOrdersDueDetailOpenNotes(s, x, nil)
}

// cosOrdersDueDetailOpenNotes 打开详情并附带上下文说明（规则/负责人/原因）。
func (a *App) cosOrdersDueDetailOpenNotes(s *cosPanel, x cosOrdersTaskSample, notes []string) {
	st := cosOrdersDueDetail()
	st.gen++
	gen := st.gen
	st.open = true
	st.orderNo = strings.TrimSpace(x.OrderNo)
	st.sample = x
	st.notes = append([]string(nil), notes...)
	st.loading = true
	st.err = ""
	st.lc = nil
	client := s.client
	if client == nil {
		st.loading = false
		st.err = "COS 客户端未就绪"
		return
	}
	orderNo := st.orderNo
	go func() {
		lc, err := client.orderLifecycleOf(orderNo)
		a.cosMutateState(s, func() {
			if !st.open || st.gen != gen {
				return
			}
			st.loading = false
			if err != nil {
				st.err = err.Error()
				return
			}
			st.lc = lc
			st.err = ""
		})
	}()
}

func (a *App) cosOrdersDueDetailClose() {
	st := cosOrdersDueDetail()
	st.gen++
	st.open = false
	st.loading = false
	st.err = ""
	st.lc = nil
	st.sample = cosOrdersTaskSample{}
	st.orderNo = ""
	st.notes = nil
}

func (a *App) cosOrdersDueDetailReload(s *cosPanel) {
	st := cosOrdersDueDetail()
	if !st.open {
		return
	}
	a.cosOrdersDueDetailOpenNotes(s, st.sample, st.notes)
}

// cosOrdersDueDetailOverlay 只读详情弹层。背景点击或 Esc 关闭；关闭按钮同样可用。
func (a *App) cosOrdersDueDetailOverlay(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosOrdersDueDetail()
	if !st.open {
		return
	}
	ui.Overlay(c, func() {
		back := ui.ButtonBase(c.Key(s.key("orders-due-back"))).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Label("Close").Modal()
		back.Center()
		if back.Clicked() || back.OverlayShortcut(0, ui.KeyEscape) {
			a.cosOrdersDueDetailClose()
		}
		back.Children(func() {
			panel := ui.Column(c.Key(s.key("orders-due-panel"))).Width(760).Padding(12).Radius(radiusMd).
				Border(1, p.Border).Background(p.Popover)
			panel.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, "订单详情").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
						Grow(1).MinWidth(0).MaxLines(1)
					cb := ui.ButtonBase(c.Key(s.key("orders-due-close"))).Shrink(0).Label("关闭")
					cb.Children(func() {
						ui.Text(c, "关闭").FontSize(textXs).TextColor(p.MutedForeground)
					})
					if cb.Clicked() {
						a.cosOrdersDueDetailClose()
					}
				})
				x := st.sample
				who := strings.TrimSpace(x.Customer)
				if g := strings.TrimSpace(x.Goods); g != "" {
					if who != "" {
						who += " · "
					}
					who += g
				}
				ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
					if who != "" {
						ui.Text(c, who).FontSize(textSm).TextColor(p.Foreground).MaxLines(2).Wrap()
					}
					if lb := strings.TrimSpace(x.StatusLabel); lb != "" {
						g2Badge(c, lb, p.MutedForeground, ui.Color{}, p.Border)
					}
					// 只在到期状态明确时显示红徽标；报警样例没有到期口径，不显示「业务日 —」。
					if strings.TrimSpace(x.DueState) != "" {
						due := cosOrdersTaskDueText(x)
						g2Badge(c, due, p.Destructive, ui.Color{}, p.Border)
					}
				})
				for _, note := range st.notes {
					if note = strings.TrimSpace(note); note != "" {
						ui.Text(c, note).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
					}
				}
				ui.Column(c).FillWidth().Margin(6, 0, 0, 0).Children(func() {
					switch {
					case st.loading:
						cosLoadingLine(c, p)
					case st.err != "":
						cosErrLine(c, p, st.err)
						rb := ui.ButtonBase(c.Key(s.key("orders-due-retry"))).Shrink(0).Label("重试")
						rb.Children(func() {
							ui.Text(c, "重试").FontSize(textXs).TextColor(p.Primary)
						})
						if rb.Clicked() {
							a.cosOrdersDueDetailReload(s)
						}
					case st.lc != nil:
						ui.Scroll(c).FillWidth().MaxHeight(560).Children(func() {
							// obj=nil：只展示只读生命周期，不触发「照这单再下一单」。
							a.cosOrderLifecycleView(c, s, p, st.lc, nil, "due")
						})
					}
				})
			})
		})
	})
}
