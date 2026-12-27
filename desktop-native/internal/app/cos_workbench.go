package app

// COS 工作台（运营视角 IA 重组·阶段一，2026-12-28）：审批+待办+提及我三源合并
// 一张流，默认分区。依据：commitment-os docs/plans/2026-12-27-运营视角COS客户端设计.md
// ——「运营要的是要办什么→为什么→点哪个按钮办完；不是报表浏览」。
//
// 紧急度排序（设计文档 §2 钉死）：审批 > L2 待办 > 三桶（待回复/接力/复核）> 提及。
// 卡片三行格式（§3）：要办什么（粗体一句话）/ 为什么找你（证据小字）/ 怎么办（行内
// 小按钮：主操作 Primary + 次操作）。动作全部复用既有写口（cosDecide /
// cosInboxActionButtons→cosInboxDoAction），不新造；危险动作（驳回）两步确认+可填理由。
// 审批双栏不重复建设：审批项「详情」→ 进审批分区选中该张（2'6 机制）。

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecWorkbench = "workbench"

// cosWorkbenchContent 工作台：三源合一流 + 分区头一句「这分区干嘛的」。
func (a *App) cosWorkbenchContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	// 分区头：一句人话 + 要办计数（非零才列源）。
	na, nTodo, nBucket, nMention := 0, 0, 0, 0
	for _, ap := range s.approvals {
		_ = ap
		na++
	}
	if s.inbox != nil {
		for _, it := range s.inbox.Items {
			if _, ok := cosTodoNotifyBuckets[it.Bucket]; ok {
				nBucket++
			} else if it.Bucket == "stuck" || it.Priority >= 3 {
				nTodo++
			}
		}
	}
	mt, _ := s.client.tenantInfo()
	mst := cosmentionsGetState()
	if mst.data != nil && mst.tenant == mt {
		nMention = len(mst.data.Items)
	}
	total := na + nTodo + nBucket
	segs := []string{}
	if na > 0 {
		segs = append(segs, fmt.Sprintf("审批 %d", na))
	}
	if nTodo > 0 {
		segs = append(segs, fmt.Sprintf("待办 %d", nTodo))
	}
	if nBucket > 0 {
		segs = append(segs, fmt.Sprintf("通知 %d", nBucket))
	}
	if nMention > 0 {
		segs = append(segs, fmt.Sprintf("提及 %d", nMention))
	}
	hdr := "这里办找你做的事：审批、待办和 @ 你的消息，就地办完不跳页"
	if total+nMention > 0 {
		hdr = fmt.Sprintf("要办 %d 件（%s）", total+nMention, strings.Join(segs, " · "))
	}
	ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, hdr).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
	})

	if total+nMention == 0 {
		if s.err != "" || s.inboxErr != "" {
			// 源没到位如实说，不拿空态冒充「没有事」。
			if s.err != "" {
				cosErrLine(c, p, "审批："+s.err)
			}
			if s.inboxErr != "" {
				cosErrLine(c, p, "待办："+s.inboxErr)
			}
			return
		}
		ui.Column(c).Padding(12).Children(func() {
			cosEmptyLine(c, p, "都办完了 ✓ —— 新审批、待办和 @ 你的消息会出现在这里；底部对话框随时问助手")
		})
		return
	}

	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).Padding(12).Children(func() {
			// 1) 审批（最急）
			for i := range s.approvals {
				a.cosWorkbenchApprovalCard(c, s, p, &s.approvals[i])
			}
			// 2) L2 待办，3) 三桶（收件箱已排：L2 在前；这里按桶再分层）
			if s.inbox != nil {
				for _, it := range s.inbox.Items {
					if _, ok := cosTodoNotifyBuckets[it.Bucket]; ok {
						continue
					}
					if it.Bucket == "stuck" || it.Priority >= 3 {
						a.cosWorkbenchTodoCard(c, s, p, it, "待办", cvIndAmber(p))
					}
				}
				for _, it := range s.inbox.Items {
					if _, ok := cosTodoNotifyBuckets[it.Bucket]; ok {
						a.cosWorkbenchTodoCard(c, s, p, it, "通知", cvIndAmber(p))
					}
				}
			}
			// 4) 提及我（最后）
			if mst.data != nil && mst.tenant == mt {
				for _, m := range mst.data.Items {
					a.cosWorkbenchMentionCard(c, s, p, m)
				}
			}
		})
	})
}

// cosWorkbenchApprovalCard 审批卡：要办什么=describe 一句话 / 为什么=风险+过期+金额 /
// 怎么办=批准 Primary 直办、驳回两步确认+可填理由、详情进双栏。
func (a *App) cosWorkbenchApprovalCard(c *ui.Context, s *cosPanel, p *theme.Palette, ap *cosApproval) {
	expired := cosApprExpired(*ap, time.Now())
	ui.Column(c.Key("wb-ap-"+ap.ID)).FillWidth().Padding(10).Margin(0, 0, 8, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		// 行1：来源徽标 + 要办什么（粗体一句话）
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			g2Badge(c, "审批", cvIndAmber(p), ui.Color{}, p.Border)
			title := firstLine(ap.describe())
			if title == "" {
				title = "有一张待批审批" // describe 空不拿 raw action 顶（基准：raw 不上屏）
			}
			ui.Text(c, title).FontSize(textSm).FontWeight(600).
				TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
			if r := ap.risk(); r != "" {
				g2Badge(c, "风险 "+riskLabel(r), cosRiskColor(p, r), ui.Color{}, p.Border)
			}
		})
		// 行2：为什么找你（证据小字）
		why := []string{ap.Action}
		if ts := strings.TrimSpace(ap.ExpiresAt); ts != "" {
			if expired {
				why = append(why, "已过期 "+cosApprTime(ts))
			} else {
				why = append(why, "过期于 "+cosApprTime(ts))
			}
		}
		if cents := ap.amountCents(); cents > 0 {
			why = append(why, fmt.Sprintf("金额 ¥%.2f", float64(cents)/100))
		}
		ui.Text(c, strings.Join(why, " · ")).FontSize(textXs).TextColor(p.MutedForeground).
			Margin(4, 0, 0, 0).MaxLines(1)
		// 行3：怎么办（行内小按钮）
		rejectKey := "wb-reject-" + ap.ID
		confirming := cosapprUI().expanded[rejectKey]
		ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Children(func() {
			if expired {
				ui.Text(c, "已过期只读——回审批分区处理").FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
				return
			}
			if !confirming {
				ui.PrimaryButton(c, "批准").Key(s.key("wb-ap-ok-" + ap.ID)).Shrink(0).
					OnClick(func() { a.cosDecide(s, ap.ID, true) })
				ui.Button(c.Key(s.key(rejectKey)), "驳回").Shrink(0).Margin(8, 0, 0, 0).
					OnClick(func() { cosapprUI().expanded[rejectKey] = true })
				detail := ui.ButtonBase(c.Key(s.key("wb-ap-detail-"+ap.ID))).Shrink(0).Margin(8, 0, 0, 0)
				detail.Children(func() {
					ui.Text(c, "详情").FontSize(textXs).TextColor(p.MutedForeground)
				})
				if detail.Clicked() {
					ast := cosapprUI()
					ast.selected = ap.ID
					a.cosEnterSection(s, cosSecApprovals)
				}
				return
			}
			// 驳回两步确认：可填理由（复用审批分区理由输入指针，空=默认文案）。
			ui.TextInput(c.Key(s.key("wb-ap-reason-"+ap.ID)), cosApprReason(s, *ap)).
				Grow(1).MinWidth(0).Margin(0, 8, 0, 0).Placeholder("驳回理由（可留空）")
			ui.PrimaryButton(c, "确认驳回").Key(s.key("wb-ap-rgo-"+ap.ID)).Shrink(0).Margin(8, 0, 0, 0).
				OnClick(func() {
					delete(cosapprUI().expanded, rejectKey)
					a.cosDecide(s, ap.ID, false)
				})
			cancel := ui.ButtonBase(c.Key(s.key("wb-ap-rcancel-"+ap.ID))).Shrink(0).Margin(8, 0, 0, 0)
			cancel.Children(func() {
				ui.Text(c, "取消").FontSize(textXs).TextColor(p.MutedForeground)
			})
			if cancel.Clicked() {
				delete(cosapprUI().expanded, rejectKey)
			}
		})
	})
}

// cosWorkbenchTodoCard 待办/通知卡：L2 与三桶共用（徽标区分），动作复用待办单源。
func (a *App) cosWorkbenchTodoCard(c *ui.Context, s *cosPanel, p *theme.Palette, it cosInboxItem, badge string, badgeCol ui.Color) {
	ui.Column(c.Key("wb-todo-"+it.RefID)).FillWidth().Padding(10).Margin(0, 0, 8, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			g2Badge(c, badge, badgeCol, ui.Color{}, p.Border)
			ui.Text(c, it.Title).FontSize(textSm).FontWeight(600).
				TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
		})
		// 为什么：桶（中文）· 多久前 · 摘要一句
		why := fmt.Sprintf("%s · %s 前", cosTodoBucketLabel(it.Bucket), cosAgeLabel(it.AgeMinutes))
		if sum := strings.TrimSpace(it.Summary); sum != "" {
			why += " · " + firstLine(sum)
		}
		ui.Text(c, why).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).MaxLines(1)
		ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Children(func() {
			a.cosInboxActionButtons(c, s, it)
		})
	})
}

// cosWorkbenchMentionCard 提及卡：发送人一句话 + 正文 2 行 + 展开全文/控制台。
func (a *App) cosWorkbenchMentionCard(c *ui.Context, s *cosPanel, p *theme.Palette, m cosMention) {
	key := "wb-mention-" + m.ID
	full := cosapprUI().expanded[key]
	ui.Column(c.Key(key)).FillWidth().Padding(10).Margin(0, 0, 8, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			g2Badge(c, "提及", p.MutedForeground, ui.Color{}, p.Border)
			ui.Text(c, orDash(m.Sender)+" 在 "+orDash(m.Channel)+" @了你").FontSize(textSm).FontWeight(600).
				TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
			ui.Text(c, cosalertsTime(m.CreatedAt)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
		})
		txt := m.Text
		if !full {
			if r := []rune(txt); len(r) > 120 {
				txt = string(r[:120]) + "…"
			}
		}
		ui.Text(c, txt).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).
			Margin(4, 0, 0, 0).Wrap()
		ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Children(func() {
			toggle := ui.ButtonBase(c.Key(s.key(key + "-full"))).Shrink(0)
			toggle.Children(func() {
				ui.Text(c, map[bool]string{true: "收起", false: "展开全文"}[full]).
					FontSize(textXs).TextColor(p.MutedForeground)
			})
			if toggle.Clicked() {
				ast := cosapprUI()
				if ast.expanded[key] {
					delete(ast.expanded, key)
				} else {
					ast.expanded[key] = true
				}
			}
			console := ui.ButtonBase(c.Key(s.key(key+"-console"))).Shrink(0).Margin(8, 0, 0, 0)
			console.Children(func() {
				ui.Text(c, "去控制台看上下文").FontSize(textXs).TextColor(p.MutedForeground)
			})
			if console.Clicked() {
				a.OpenCosConsoleWindow()
			}
		})
	})
}

// firstLine 取一句话（多行摘要只上第一行，全文在详情/展开里）。
func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\n"); i >= 0 {
		return s[:i]
	}
	return s
}
