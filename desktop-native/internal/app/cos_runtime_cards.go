package app

// 统一 Runtime 共享壳（H-20270102-02）· 共享组件（下）：Approval / Receipt / Alert / 看板 / 常驻对话侧栏 / 壳覆盖层。
// 规范：PR #390/#391 + 前端基线 §3.4–3.10 / §5 / §7。
// 红线：写动作只经既有 Action Gate / H-23 审批链路（此处为 adapter 接口 + mock）；
// 不新增写口、不直调旧的直连确认卸货写口、不跳页、不假成功、不假回滚。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ---- Approval 审批卡 ----

func cosRTApprovalExpiryText(ap cosRTApprovalVM) string {
	if ap.Expired {
		if strings.TrimSpace(ap.ExpiresAt) != "" {
			return "已过期（有效期至 " + cosRTFormatAsOf(ap.ExpiresAt, "") + "）"
		}
		return "已过期"
	}
	if strings.TrimSpace(ap.ExpiresAt) == "" {
		return "未提供"
	}
	out := "有效期至 " + cosRTFormatAsOf(ap.ExpiresAt, "")
	if ap.TTLRemainingMs > 0 {
		mins := (ap.TTLRemainingMs + 59999) / 60000
		out += fmt.Sprintf("（剩余约 %d 分钟）", mins)
	}
	return out
}

func cosRTApprovalLimitsText(l cosRTApprovalLimits) string {
	if !l.HasLimits {
		return "未提供"
	}
	return fmt.Sprintf("日限额 %d · 今日已用 %d · 剩余 %d", l.PerDay, l.UsedToday, l.Remaining)
}

// cosRTApprovalCard 审批卡：改什么/为什么/影响谁/最坏结果/怎么恢复 + 证据 + 过期 + 限额 +
// 审批人≠申请人 + 两击确认 + 驳回必填原因；viewer/平台管理员/本人/AI 不渲染可批按钮。
func cosRTApprovalCard(c *ui.Context, p *theme.Palette, st *cosRTStore, inline bool) {
	loading := st.Approval.Loading
	errMsg := st.Approval.Err
	note := st.Approval.Note
	rejectOpen := st.Approval.RejectOpen
	var ap cosRTApprovalVM
	hasAP := false
	if st.Approval.Data != nil {
		ap = *st.Approval.Data
		hasAP = true
	}
	var rc *cosRTReceiptVM
	if st.Approval.Receipt != nil {
		r := *st.Approval.Receipt
		rc = &r
	}
	actor := st.Actor

	ui.Column(c).FillWidth().Grow(1).MinHeight(0).Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(8, 14, 6, 14).AlignItems(ui.Center).Gap(8).Children(func() {
			if !inline {
				if cosRTBtn(c, "rt-ap-back", p, "返回收件箱", btnGhost, false) {
					st.CloseApproval()
				}
			}
			ui.Text(c, "审批卡").FontSize(15).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			if hasAP {
				cosOrcaPill(c, p, ap.StatusLabelZH(), ap.StatusTone())
				if h := cosRTH23StateLabel(ap.H23State); h != "" {
					cosOrcaPill(c, p, h, cosRTH23StateTone(ap.H23State))
				}
			}
			ui.Row(c).Grow(1).MinWidth(0)
			if !inline && st.OpenApprovalCenter != nil {
				if cosRTBtn(c, "rt-ap-center", p, "去审批中心", btnGhost, false) {
					st.OpenApprovalCenter()
				}
			}
			if !inline {
				if cosRTBtn(c, "rt-ap-close", p, "关闭审批", btnGhost, false) {
					st.CloseApproval()
				}
			}
		})
		if loading && !hasAP {
			cosRTLoadingView(c, p, "正在读取审批…")
			return
		}
		if strings.TrimSpace(errMsg) != "" {
			ui.Column(c).Padding(0, 14, 10, 14).Children(func() {
				cosRTErrorView(c, p, "读取审批失败：", errMsg, func() { st.OpenApproval(st.ApprovalRetryID()) })
			})
			return
		}
		if !hasAP {
			cosEmptyState(c, p, "未打开审批", "请从工作收件箱或回执打开一条审批。", "", nil)
			return
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(4, 14, 16, 14).Children(func() {
				cosRTBox(c, p, func() {
					ui.Text(c, ap.ActionLabelZH).FontSize(textBody).FontWeight(600).
						TextColor(p.Foreground).Wrap()
					cosHumanTechFoldWithLabel(c, p, "rt-ap-action-"+ap.ID, "查看动作标识", "动作标识："+cosRTOrMissing(ap.ActionID)+" · 决策："+cosRTOrMissing(ap.DecisionID))
					cosRTSectionTitle(c, p, "改什么")
					ui.Text(c, cosRTOrMissing(ap.Change.What)).FontSize(textSm).TextColor(p.Foreground).Wrap()
					cosRTSectionTitle(c, p, "为什么")
					ui.Text(c, cosRTOrMissing(ap.Change.Why)).FontSize(textSm).TextColor(p.Foreground).Wrap()
					cosRTSectionTitle(c, p, "影响谁")
					ui.Text(c, cosRTOrMissing(ap.Change.Whom)).FontSize(textSm).TextColor(p.Foreground).Wrap()
					cosRTSectionTitle(c, p, "最坏结果")
					ui.Text(c, cosRTOrMissing(ap.Change.WorstCase)).FontSize(textSm).TextColor(p.Foreground).Wrap()
					cosRTSectionTitle(c, p, "怎么恢复")
					ui.Text(c, cosRTOrMissing(ap.Change.Recovery)).FontSize(textSm).TextColor(p.Foreground).Wrap()
					if ap.Change.ExternalWrite {
						cosRTNoteBox(c, p, "外部平台写不可回滚：误写只能在源平台人工修复并保留审计；不会出现「已回滚」假回执。", "amber")
					}
				})
				cosRTBox(c, p, func() {
					cosRTSectionTitle(c, p, "申请与审批（申请人 ≠ 审批人）")
					req := cosRTPartyName(ap.RequesterName, ap.RequesterID, ap.RequesterKind)
					if strings.TrimSpace(ap.RequesterRole) != "" && cosRTHumanPartyKind(ap.RequesterKind) {
						req += " · " + ap.RequesterRole
					}
					cosRTKV(c, p, "申请人", req)
					cand := "未提供"
					if len(ap.ApproverCandidates) > 0 {
						cand = strings.Join(ap.ApproverCandidates, "、")
					}
					cosRTKV(c, p, "审批人范围", cand)
					if !cosRTHumanPartyKind(ap.RequesterKind) {
						cosRTNoteBox(c, p, "AI/系统不能作为申请人：需由真人重新提交申请。", "red")
					}
					if ap.RequesterIsApprover || (strings.TrimSpace(ap.ApproverID) != "" && ap.ApproverID == ap.RequesterID) {
						cosRTNoteBox(c, p, "申请人本人不可审批自己的申请，需另一位有权限的人处理。", "amber")
					}
					ui.Text(c, "审批人须为申请人以外的另一位有审批权限的真人（服务端硬拒自批/代批）。").
						FontSize(textXs).TextColor(p.MutedForeground).Wrap()
					cosRTKV(c, p, "有效期", cosRTApprovalExpiryText(ap))
					cosRTKV(c, p, "限额", cosRTApprovalLimitsText(ap.Limits))
					cosRTKV(c, p, "数据截至", cosRTFormatAsOf(ap.DataAsOf, ""))
					if strings.TrimSpace(ap.DecidedBy) != "" {
						cosRTKV(c, p, "决定人 / 时间", ap.DecidedBy+" · "+cosRTFormatAsOf(ap.DecidedAt, ""))
					}
					if strings.TrimSpace(ap.ReasonZH) != "" {
						cosRTKV(c, p, "决定原因", ap.ReasonZH)
					}
					cosRTIDCopy(c, p, "rt-ap-copy-ap", "审批 ID", ap.ID)
					if ap.WorkItemID != "" {
						cosRTIDCopy(c, p, "rt-ap-copy-wi", "工作项 ID", ap.WorkItemID)
					}
				})
				cosRTBox(c, p, func() {
					cosRTSectionTitle(c, p, "前后差异（写前后以回执回读为准）")
					cosRTDiffRows(c, p, ap.Diff)
				})
				cosRTBox(c, p, func() {
					cosRTSectionTitle(c, p, "证据")
					cosRTEvidenceList(c, p, ap.EvidenceRefs)
				})
				// 动作区
				cosRTBox(c, p, func() {
					cosRTSectionTitle(c, p, "审批动作")
					if strings.TrimSpace(note) != "" {
						cosRTNoteBox(c, p, note, "amber")
					}
					if actor.Viewer || actor.PlatformDrill {
						cosRTNoteBox(c, p, cosRTReadonlyNote(actor), "")
						return
					}
					isPending := strings.EqualFold(ap.Status, "pending")
					if !isPending {
						ui.Text(c, "该审批已结束（"+ap.StatusLabelZH()+"），不可再操作。刷新后仍为终态。").
							FontSize(textXs).TextColor(p.MutedForeground).Wrap()
						return
					}
					canApprove, whyApprove := cosRTApprovalCanAct(actor, ap, "approve")
					canReject, whyReject := cosRTApprovalCanAct(actor, ap, "reject")
					if !canApprove && !canReject {
						cosRTNoteBox(c, p, whyApprove, "")
						return
					}
					if ap.Expired || strings.EqualFold(ap.H23State, "expired") {
						cosRTNoteBox(c, p, "审批已过期，请重新提交申请（过期后不可批准/驳回）。", "")
						return
					}
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
						if canApprove {
							if cosRTBtn(c, "rt-ap-approve", p, "批准", btnPrimary, false) {
								st.ApprovalApproveClick()
							}
						} else if strings.TrimSpace(whyApprove) != "" {
							ui.Text(c, whyApprove).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
						}
						if canReject {
							if cosRTBtn(c, "rt-ap-reject", p, "驳回", btnOutline, false) {
								st.ApprovalRejectOpen()
							}
						} else if canApprove && strings.TrimSpace(whyReject) != "" && whyReject != whyApprove {
							ui.Text(c, whyReject).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
						}
					})
					if canApprove {
						ui.Text(c, "首次点击只展开确认，不会提交；再次点击才发送。批准后由服务端执行并回读，外部写不可回滚。").
							FontSize(textXs).TextColor(p.MutedForeground).Wrap()
					}
					if canReject && rejectOpen {
						ui.Column(c).FillWidth().Padding(6, 8).Radius(radiusSm).Background(p.Muted.Alpha(0.028)).
							Border(1, p.Border.Alpha(0.55)).Margin(4, 0, 0, 0).Children(func() {
							ui.Text(c, "驳回原因（必填，中文说明）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground)
							ui.TextAreaBase(c.Key("rt-ap-reject-reason"), &st.Approval.RejectReason).
								Lines(2, 4).MinHeight(52).FillWidth().Margin(2, 0, 4, 0).Padding(6).
								Radius(radiusSm).Background(p.Background).Border(1, p.Input)
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
								if cosRTBtn(c, "rt-ap-reject-confirm", p, "确认驳回", btnOutline, false) {
									st.ApprovalRejectClick()
								}
								if cosRTBtn(c, "rt-ap-reject-cancel", p, "取消", btnGhost, false) {
									st.ApprovalRejectCancel()
								}
								ui.Text(c, "填写后首次点击确认、再次点击才提交；驳回不会调用平台写口。").FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
							})
						})
					}
				})
				if rc != nil {
					cosRTReceiptCard(c, p, st, rc, "approval")
				}
			})
		})
	})
}

func (st *cosRTStore) ApprovalRetryID() string {
	if st.Approval.Data != nil && strings.TrimSpace(st.Approval.Data.ID) != "" {
		return st.Approval.Data.ID
	}
	return strings.TrimSpace(st.Approval.retryID)
}

// ---- Action Receipt 回执卡 ----

func cosRTContainsNext(list []string, want string) bool {
	for _, x := range list {
		if strings.EqualFold(strings.TrimSpace(x), want) {
			return true
		}
	}
	return false
}

func cosRTReceiptExternalNote(state string) bool {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "failed", "mismatch", "unknown", "unknown_reconcile":
		return true
	}
	return false
}

// cosRTReceiptCard 回执卡：已提交/处理中/已回读/失败/未知严格区分；readback/proxy_used/
// idempotent_replay/approval_id 显式展示；未知只读对账不盲重试；失败不假回滚。
func cosRTReceiptCard(c *ui.Context, p *theme.Palette, st *cosRTStore, rc *cosRTReceiptVM, scope string) {
	if rc == nil {
		return
	}
	r := *rc
	if r.Readback != nil {
		r.Readback = append([]cosRTReadbackField(nil), r.Readback...)
	}
	note := st.receiptNote(r.ID)
	_ = scope
	actor := st.Actor
	state := strings.ToLower(strings.TrimSpace(r.State))
	if state == "unknown_reconcile" {
		state = "unknown"
	}
	cosRTBox(c, p, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
			ui.Text(c, "动作回执").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			cosOrcaPill(c, p, cosRTReceiptStateLabel(r.State), cosRTReceiptStateTone(r.State))
			ui.Text(c, cosRTOrMissing(r.ActionLabelZH)).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		})
		if strings.TrimSpace(r.MessageZH) != "" {
			ui.Text(c, r.MessageZH).FontSize(textSm).TextColor(p.Foreground).Wrap()
		}
		if strings.TrimSpace(r.NextStepZH) != "" {
			ui.Text(c, "下一步："+r.NextStepZH).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		}
		if state == "verified" && r.IdempotentReplay != nil && *r.IdempotentReplay {
			cosRTNoteBox(c, p, "幂等重放，未重复执行：同一幂等键同参返回首次结果。", "green")
		}
		if cosRTReceiptExternalNote(r.State) {
			cosRTNoteBox(c, p, "外部平台写不可回滚：如误写需在源平台人工修复并保留审计；不显示假的「已回滚/已撤销」。", "amber")
		}
		if strings.TrimSpace(note) != "" {
			cosRTNoteBox(c, p, note, "amber")
		}
		if strings.TrimSpace(r.PlatformResponseSummary) != "" {
			cosRTKV(c, p, "平台返回摘要", r.PlatformResponseSummary)
		}
		// 回读字段：期望 vs 实际；缺字段写「未提供」不补 0。
		cosRTSectionTitle(c, p, "回读核验（期望 vs 实际）")
		if len(r.Readback) == 0 {
			ui.Text(c, "回读字段：未提供（尚未回读，不判成功）。").FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		} else {
			for _, f := range r.Readback {
				actual := cosRTOrMissing(f.Actual)
				if !f.Present {
					actual = "未提供"
				}
				mark := "一致"
				tone := "green"
				if !f.Matched {
					mark = "不一致"
					tone = "red"
				}
				fg, _ := cosOrcaTone(p, tone)
				ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Wrap().Children(func() {
					ui.Text(c, cosRTOrMissing(f.Field)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Width(92).MaxLines(1)
					ui.Text(c, "期望 "+cosRTOrMissing(f.Expected)+" · 实际 "+actual).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
					ui.Text(c, mark).FontSize(textXs).FontWeight(600).TextColor(fg).Shrink(0)
				})
			}
			if strings.TrimSpace(r.ReadbackCheckedAt) != "" {
				ui.Text(c, "回读时间："+cosRTFormatAsOf(r.ReadbackCheckedAt, "")).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			}
		}
		if len(r.Mismatch) > 0 {
			ui.Column(c).FillWidth().Padding(6, 8).Radius(radiusSm).Background(p.Destructive.Alpha(0.06)).
				Border(1, p.Destructive.Alpha(0.35)).Margin(2, 0, 2, 0).Children(func() {
				ui.Text(c, "回读不符项").FontSize(textXs).FontWeight(600).TextColor(p.Destructive)
				for _, m := range r.Mismatch {
					ui.Text(c, "· "+m).FontSize(textXs).TextColor(p.Destructive).Wrap()
				}
			})
		}
		if strings.TrimSpace(r.ErrorMessageZH) != "" {
			ui.Text(c, "失败原因："+r.ErrorMessageZH).FontSize(textXs).TextColor(p.Destructive).Wrap()
		}
		cosRTBox(c, p, func() {
			cosRTSectionTitle(c, p, "执行与审计标识")
			cosRTKV(c, p, "代理执行", cosRTBoolText(r.ProxyUsed, "是（服务端代理，凭据不出服务端）", "否"))
			cosRTKV(c, p, "代理重试", cosRTBoolText(r.ProxyRetried, "是", "否"))
			cosRTKV(c, p, "幂等重放", cosRTBoolText(r.IdempotentReplay, "是（未重复执行）", "否"))
			cosRTKV(c, p, "审批 ID", cosRTOrMissing(r.ApprovalID))
			cosRTKV(c, p, "幂等摘要", cosRTOrMissing(cosRTShortHash(r.IdempotencyKeyHash)))
			if r.DurationMs >= 0 {
				cosRTKV(c, p, "耗时", fmt.Sprintf("%d 毫秒", r.DurationMs))
			} else {
				cosRTKV(c, p, "耗时", "未提供")
			}
			cosRTKV(c, p, "更新时间", cosRTFormatAsOf(r.UpdatedAt, ""))
			cosRTKV(c, p, "数据截至", cosRTFormatAsOf(r.UpdatedAt, ""))
			if r.EventLogID != "" {
				cosRTIDCopy(c, p, "rt-rc-copy-audit", "审计 ID", r.EventLogID)
			} else {
				ui.Text(c, "审计 ID：未提供").FontSize(textXs).TextColor(p.MutedForeground)
			}
			if r.ID != "" {
				cosRTIDCopy(c, p, "rt-rc-copy-id", "回执 ID", r.ID)
			}
			if r.CommandID != "" {
				cosRTIDCopy(c, p, "rt-rc-copy-cmd", "命令 ID", r.CommandID)
			}
			if r.TraceID != "" {
				cosRTIDCopy(c, p, "rt-rc-copy-trace", "追踪号", r.TraceID)
			} else {
				ui.Text(c, "跨系统追踪号：未提供（平台 task_events 跨系统 trace 待建）").FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			}
		})
		if strings.TrimSpace(r.ErrorCode) != "" || strings.TrimSpace(r.ErrorDetail) != "" {
			raw := strings.TrimSpace(strings.Join([]string{r.ErrorCode, r.ErrorDetail}, " · "))
			cosHumanTechFoldWithLabel(c, p, "rt-rc-err-"+r.ID, "查看技术详情", raw)
		}
		// 下一步：只按服务端 allowed_next 显示；只读导航（查看审计/查看工作项证据）viewer 也可用，
		// 写/恢复动作（对账/重试/停用）仅写角色（owner/ops 且非只读/平台管理员）渲染。
		if len(r.AllowedNext) > 0 {
			cosRTSectionTitle(c, p, "下一步（仅显示服务端允许的入口）")
			canWrite := cosRTActorCanWrite(actor) && !actor.Viewer && !actor.PlatformDrill
			if !canWrite {
				ui.Text(c, cosRTReadonlyNote(actor)).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
				if canWrite && cosRTContainsNext(r.AllowedNext, "reconcile") && (state == "unknown") {
					if cosRTBtn(c, "rt-rc-reconcile", p, "只读对账核验", btnPrimary, false) {
						st.ReconcileReceiptTwoClick(r.ID)
					}
				}
				if canWrite && cosRTContainsNext(r.AllowedNext, "manual") {
					if cosRTBtn(c, "rt-rc-manual", p, "转人工核验", btnOutline, false) {
						st.SetReceiptNote(r.ID, "请由有权限的人在源平台人工核验；本页不会自动重试，也不会假回滚。")
					}
				}
				if canWrite && cosRTContainsNext(r.AllowedNext, "retry") {
					if cosRTBtn(c, "rt-rc-retry", p, "重试（幂等安全）", btnOutline, false) {
						st.SetReceiptNote(r.ID, "重试需由真人重新提交并沿用同一幂等键；本页不自动重发。")
					}
				}
				if canWrite && cosRTContainsNext(r.AllowedNext, "breaker") {
					if cosRTBtn(c, "rt-rc-breaker", p, "一键停用（熔断）", btnDanger, false) {
						st.BreakerOpenConfirm()
					}
				}
				if cosRTContainsNext(r.AllowedNext, "audit") {
					if cosRTBtn(c, "rt-rc-audit", p, "查看审计", btnOutline, false) {
						if strings.TrimSpace(r.EventLogID) != "" {
							st.SetReceiptNote(r.ID, "审计事件 "+r.EventLogID+"：可在事件查询按审计 ID 查找（只读）。")
						} else {
							st.SetReceiptNote(r.ID, "审计事件：未提供（尚未返回审计 ID，不编造）。")
						}
					}
				}
				if cosRTContainsNext(r.AllowedNext, "evidence") && strings.TrimSpace(r.WorkItemID) != "" {
					if cosRTBtn(c, "rt-rc-evidence", p, "查看工作项证据", btnOutline, false) {
						st.OpenWorkItem(r.WorkItemID)
					}
				}
			})
		}
		if r.IdempotentReplay == nil && state == "verified" {
			ui.Text(c, "幂等重放标记：未提供").FontSize(textXs).TextColor(p.MutedForeground)
		}
		if st.BreakerOpen {
			ui.Column(c).FillWidth().Padding(6, 8).Radius(radiusSm).Background(p.Destructive.Alpha(0.06)).
				Border(1, p.Destructive.Alpha(0.35)).Margin(4, 0, 0, 0).Children(func() {
				ui.Text(c, "一键停用（熔断）：立即阻断写动作并转只读；重置需 owner 填写原因。").FontSize(textXs).FontWeight(600).TextColor(p.Destructive).Wrap()
				ui.Text(c, "停用原因（必填）").FontSize(textXs).TextColor(p.MutedForeground)
				ui.TextInput(c.Key("rt-breaker-reason"), &st.BreakerReason).FillWidth().Height(28).Radius(radiusSm).
					Background(p.Background).Border(1, p.Input).Padding(0, 8)
				if strings.TrimSpace(st.BreakerNote) != "" {
					ui.Text(c, st.BreakerNote).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
				}
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					if cosRTBtn(c, "rt-breaker-confirm", p, "确认停用", btnDanger, false) {
						st.BreakerTripClick()
					}
					if cosRTBtn(c, "rt-breaker-cancel", p, "取消", btnGhost, false) {
						st.BreakerCancel()
					}
				})
			})
		}
	})
}

// ---- Alert 报警抽屉 ----

// cosRTAlertDrawerView 报警中心：L2 置顶、L1 留痕；L0 不进收件箱（只画提示条数）；
// task_error 明确「读不到，不显示为 0」；确认/忽略/升级/转工作项/关单全部服务端允许且写角色才显示。
func cosRTAlertDrawerView(c *ui.Context, p *theme.Palette, st *cosRTStore) {
	loading := st.Alerts.Loading
	errMsg := st.Alerts.Err
	focus := st.Alerts.FocusID
	rawList := append([]cosRTAlertVM(nil), st.Alerts.Data...)
	evOpen := map[string]bool{}
	for k, v := range st.Alerts.EvidenceOpen {
		evOpen[k] = v
	}
	actionOpen := map[string]string{}
	for k, v := range st.Alerts.ActionOpen {
		actionOpen[k] = v
	}
	notes := map[string]string{}
	for k, v := range st.Alerts.Notes {
		notes[k] = v
	}
	actor := st.Actor
	var visible []cosRTAlertVM
	hiddenL0 := 0
	for _, a := range rawList {
		if strings.EqualFold(a.Level, "L0") {
			hiddenL0++
			continue
		}
		visible = append(visible, a)
	}
	// 排序：聚焦优先，其后 L2 → L1（稳定）。
	ordered := make([]cosRTAlertVM, 0, len(visible))
	if focus != "" {
		for _, a := range visible {
			if a.ID == focus {
				ordered = append(ordered, a)
			}
		}
	}
	for _, lvl := range []string{"L2", "L1", ""} {
		for _, a := range visible {
			lv := strings.ToUpper(strings.TrimSpace(a.Level))
			if (lvl == "" && (lv == "L2" || lv == "L1")) || (lvl != "" && lv != lvl) {
				continue
			}
			if a.ID == focus {
				continue
			}
			ordered = append(ordered, a)
		}
	}
	ui.Column(c).FillWidth().Grow(1).MinHeight(0).Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(8, 14, 6, 14).AlignItems(ui.Center).Gap(8).Children(func() {
			if cosRTBtn(c, "rt-alert-back", p, "返回收件箱", btnGhost, false) {
				st.CloseAlerts()
			}
			ui.Text(c, "报警（需处置 / 留痕）").FontSize(15).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			ui.Text(c, "来源："+st.SourceNote()).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if cosRTBtn(c, "rt-alert-close", p, "关闭", btnGhost, false) {
				st.CloseAlerts()
			}
		})
		if loading && len(rawList) == 0 {
			cosRTLoadingView(c, p, "正在读取报警…")
			return
		}
		if strings.TrimSpace(errMsg) != "" {
			ui.Column(c).Padding(0, 14, 10, 14).Children(func() {
				cosRTErrorView(c, p, "读取报警失败：", errMsg, func() { st.LoadAlerts() })
			})
			return
		}
		if len(ordered) == 0 {
			cosEmptyState(c, p, "当前没有需要处置的报警", "数据源返回为空（不是读取失败）；L0 静默项仅审计可查。", "", nil)
			return
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(4, 14, 16, 14).Children(func() {
				if actor.Viewer || actor.PlatformDrill {
					cosRTNoteBox(c, p, cosRTReadonlyNote(actor), "")
				}
				if hiddenL0 > 0 {
					ui.Text(c, fmt.Sprintf("L0 静默 %d 条仅审计可查（不进收件箱、不弹通知）。", hiddenL0)).
						FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 6, 0).Wrap()
				}
				for _, a := range ordered {
					a := a
					isFocus := focus != "" && a.ID == focus
					card := ui.Column(c).FillWidth().Padding(9).Radius(radiusSm).
						Border(1, p.Border.Alpha(0.85)).Background(p.Card).Gap(4).Margin(0, 0, 8, 0)
					if isFocus {
						card.Border(1, p.Primary.Alpha(0.6)).Background(p.Muted.Alpha(0.035))
					}
					card.Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
							cosOrcaPill(c, p, cosRTLevelLabel(a.Level), cosRTLevelTone(a.Level))
							ui.Text(c, a.Title).FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).
								Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
							cosOrcaPill(c, p, a.StateLabelZH(), map[bool]string{true: "blue", false: ""}[a.State == "linked" || a.State == "acked"])
						})
						meta := a.KindLabelZH() + " · " + cosRTSeverityLabel(a.Severity) + " · " + cosRTOrMissing(a.OwnerRole) + " · 发生 " + cosRTFormatAsOf(a.OccurredAt, "")
						if strings.TrimSpace(a.EntityID) != "" {
							meta += " · " + cosRTEntityLabel(a.EntityType) + " " + a.EntityID
						}
						ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
						if strings.TrimSpace(a.WhyZH) != "" {
							ui.Text(c, "为什么报："+a.WhyZH).FontSize(textXs).TextColor(p.Foreground).Wrap()
						}
						if a.TaskError {
							note := strings.TrimSpace(a.ErrorNoteZH)
							if note == "" {
								note = "平台任务读取失败，暂无任务数据（读不到，不显示为 0）"
							}
							cosRTNoteBox(c, p, note, "amber")
						}
						if a.State == "ignored" || a.State == "closed" {
							m := "已处理"
							if a.State == "ignored" {
								m = "已忽略"
							} else {
								m = "已关单"
							}
							if strings.TrimSpace(a.ClosedBy) != "" {
								m += " · " + a.ClosedBy
							}
							if strings.TrimSpace(a.ClosedNoteZH) != "" {
								m += "：" + a.ClosedNoteZH
							}
							ui.Text(c, m).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
						}
						// 证据（展开/收起）
						showEv := evOpen[a.ID] || isFocus
						if showEv {
							cosRTEvidenceList(c, p, a.EvidenceRefs)
						}
						if strings.TrimSpace(notes[a.ID]) != "" {
							cosRTNoteBox(c, p, notes[a.ID], "amber")
						}
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
							if cosRTBtn(c, "rt-al-ev-"+a.ID, p, map[bool]string{true: "收起证据", false: "查看证据"}[showEv], btnGhost, false) {
								st.AlertToggleEvidence(a.ID)
							}
							if strings.TrimSpace(a.WorkItemID) != "" {
								// 只读导航：viewer/平台管理员也可打开同一工作项查看证据（不是写动作）。
								if cosRTBtn(c, "rt-al-go-"+a.ID, p, "去处理", btnPrimary, false) {
									st.AlertOpenWorkItem(a.ID)
								}
							}
							if !actor.Viewer && !actor.PlatformDrill && cosRTActorCanWrite(actor) && a.State != "closed" && a.State != "ignored" {
								if a.Linkable || strings.TrimSpace(a.WorkItemID) != "" {
									linkLabel := "转工作项"
									if st.alertTapped(a.ID, "to_workitem") {
										linkLabel = "再次点击转工作项"
									}
									if cosRTBtn(c, "rt-al-link-"+a.ID, p, linkLabel, btnOutline, false) {
										st.AlertTap(a.ID, "to_workitem")
									}
								}
								if a.Ackable && a.State == "open" {
									ackLabel := "确认报警"
									if st.alertTapped(a.ID, "ack") {
										ackLabel = "再次点击确认报警"
									}
									if cosRTBtn(c, "rt-al-ack-"+a.ID, p, ackLabel, btnOutline, false) {
										st.AlertTap(a.ID, "ack")
									}
								}
								if a.Escalatable && a.State != "escalated" {
									escLabel := "升级"
									if st.alertTapped(a.ID, "escalate") {
										escLabel = "再次点击升级"
									}
									if cosRTBtn(c, "rt-al-esc-"+a.ID, p, escLabel, btnOutline, false) {
										st.AlertTap(a.ID, "escalate")
									}
								}
								if a.Ignorable {
									label := "忽略"
									if actionOpen[a.ID] == "ignore" {
										label = "确认忽略"
									}
									if cosRTBtn(c, "rt-al-ign-"+a.ID, p, label, btnGhost, false) {
										if actionOpen[a.ID] == "ignore" {
											st.AlertAction(a.ID, "ignore")
										} else {
											st.AlertOpenAction(a.ID, "ignore")
										}
									}
								}
								labelClose := "关单"
								if actionOpen[a.ID] == "close" {
									labelClose = "确认关单"
								}
								if cosRTBtn(c, "rt-al-close-"+a.ID, p, labelClose, btnGhost, false) {
									if actionOpen[a.ID] == "close" {
										st.AlertAction(a.ID, "close")
									} else {
										st.AlertOpenAction(a.ID, "close")
									}
								}
							}
						})
						if !actor.Viewer && !actor.PlatformDrill && cosRTActorCanWrite(actor) &&
							(actionOpen[a.ID] == "ignore" || actionOpen[a.ID] == "close") {
							ui.Text(c, "原因 / 结论（必填，中文）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground)
							ui.TextAreaBase(c.Key("rt-al-reason-"+a.ID), st.AlertReason(a.ID)).
								Lines(2, 4).MinHeight(46).FillWidth().Padding(6).Radius(radiusSm).
								Background(p.Background).Border(1, p.Input)
						}
					})
				}
			})
		})
	})
}

// AlertOpenWorkItem 报警「去处理」：打开同一工作项（不是新建/跳旧页）。
func (st *cosRTStore) AlertOpenWorkItem(alertID string) {
	for _, a := range st.Alerts.Data {
		if a.ID == alertID && strings.TrimSpace(a.WorkItemID) != "" {
			id := a.WorkItemID
			st.AlertOpen = false
			st.Alerts.FocusID = ""
			st.OpenWorkItem(id)
			return
		}
	}
	st.Alerts.Note = "该报警尚未关联工作项；可点「转工作项」创建或关联（按指纹去重）。"
}

// ---- 运营看板（基础） ----

func cosRTDashboardView(c *ui.Context, p *theme.Palette, st *cosRTStore) {
	loading := st.Dash.Loading
	errMsg := st.Dash.Err
	var d *cosRTDashboardVM
	if st.Dash.Data != nil {
		x := *st.Dash.Data
		d = &x
	}
	ui.Column(c).FillWidth().Grow(1).MinHeight(0).Children(func() {
		if loading && d == nil {
			cosRTLoadingView(c, p, "正在读取运营看板…")
			return
		}
		if strings.TrimSpace(errMsg) != "" {
			ui.Column(c).Padding(0, 14, 10, 14).Children(func() {
				cosRTErrorView(c, p, "读取看板失败：", errMsg, func() { st.OpenDashboard() })
			})
			return
		}
		if d == nil {
			cosEmptyState(c, p, "暂无看板数据", "看板数据源未返回内容；未采集指标显示「待采集」，不补 0。", "", nil)
			return
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(6, 14, 16, 14).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, "运营看板（基础）").FontSize(15).FontWeight(600).TextColor(p.Foreground).Shrink(0)
					ui.Text(c, "数据截至 "+cosRTFormatAsOf(d.AsOf, "")+" · 来源："+st.SourceNote()).
						FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				})
				if strings.TrimSpace(d.NoteZH) != "" {
					cosRTNoteBox(c, p, d.NoteZH, "")
				}
				ui.Row(c).FillWidth().AlignItems(ui.Start).Wrap().Gap(8).Children(func() {
					cosStatTile(c, p, "自主闭环率（含审批）", cosRTKPIValueText(d.WithApproval), cosRTCollectedColor(p, d.WithApproval),
						cosTileOpts{Sub: kpiSub(d.WithApproval), Key: "rt-kpi-with"})
					cosStatTile(c, p, "自主闭环率（不含审批）", cosRTKPIValueText(d.WithoutApproval), cosRTCollectedColor(p, d.WithoutApproval),
						cosTileOpts{Sub: kpiSub(d.WithoutApproval), Key: "rt-kpi-without"})
					cosStatTile(c, p, "关键字段准确率", cosRTKPIValueText(d.Accuracy), cosRTCollectedColor(p, d.Accuracy),
						cosTileOpts{Sub: kpiSub(d.Accuracy), Key: "rt-kpi-acc"})
					cosStatTile(c, p, "SLA 达成率", cosRTKPIValueText(d.SLA), cosRTCollectedColor(p, d.SLA),
						cosTileOpts{Sub: kpiSub(d.SLA), Key: "rt-kpi-sla"})
					cosStatTile(c, p, "人工接管率", cosRTKPIValueText(d.ManualTakeover), cosRTCollectedColor(p, d.ManualTakeover),
						cosTileOpts{Sub: kpiSub(d.ManualTakeover), Key: "rt-kpi-takeover"})
					cosStatTile(c, p, "回读一致率", cosRTKPIValueText(d.ReadbackConsist), cosRTCollectedColor(p, d.ReadbackConsist),
						cosTileOpts{Sub: kpiSub(d.ReadbackConsist), Key: "rt-kpi-readback"})
					cosStatTile(c, p, "审计覆盖率", cosRTKPIValueText(d.AuditCoverage), cosRTCollectedColor(p, d.AuditCoverage),
						cosTileOpts{Sub: kpiSub(d.AuditCoverage), Key: "rt-kpi-audit"})
				})
				ui.Row(c).FillWidth().AlignItems(ui.Start).Wrap().Gap(8).Margin(4, 0, 0, 0).Children(func() {
					if d.CountsCollected {
						cosStatTile(c, p, "待审批", itoa(d.PendingApproval), cosRTCountColor(p, d.PendingApproval),
							cosTileOpts{Sub: "点开看同一队列", Key: "rt-dash-pending", OnClick: func() { st.DashboardDrill(cosRTTabApproval) }})
						cosStatTile(c, p, "执行中", itoa(d.Executing), cosRTCountColor(p, d.Executing),
							cosTileOpts{Sub: "点开看同一队列", Key: "rt-dash-exec", OnClick: func() { st.DashboardDrill(cosRTTabExecuting) }})
						cosStatTile(c, p, "失败", itoa(d.Failed), cosRTCountColor(p, d.Failed),
							cosTileOpts{Sub: "点开看同一队列", Key: "rt-dash-failed", OnClick: func() { st.DashboardDrill(cosRTTabAbnormal) }})
						cosStatTile(c, p, "熔断次数", itoa(d.BreakerTrips), cosRTCountColor(p, d.BreakerTrips),
							cosTileOpts{Sub: "点开看报警", Key: "rt-dash-breaker", OnClick: func() { st.OpenAlerts(d.BreakerAlertID) }})
					} else {
						cosStatTile(c, p, "待审批 / 执行中 / 失败 / 熔断", "待采集", p.MutedForeground,
							cosTileOpts{Sub: "计数未采集，不显示为 0", Key: "rt-dash-counts-uncollected"})
					}
				})
				cosRTBox(c, p, func() {
					cosRTSectionTitle(c, p, "零容忍指标（未实测显示「待实测」，不编 0）")
					cosRTKV(c, p, "重复副作用", cosRTZeroToleranceText(d.DuplicateCount))
					cosRTKV(c, p, "越权 / 未授权写", cosRTZeroToleranceText(d.UnauthorizedCount))
				})
				cosRTBox(c, p, func() {
					cosRTSectionTitle(c, p, "分桶（样本不足不给结论）")
					if len(d.Buckets) == 0 {
						ui.Text(c, "分桶：待采集").FontSize(textXs).TextColor(p.MutedForeground)
					}
					for _, b := range d.Buckets {
						line := fmt.Sprintf("%s · 应闭环 %d · 已闭环 %d", b.Label, b.Total, b.Closed)
						if !b.Sufficient {
							n := strings.TrimSpace(b.Note)
							if n == "" {
								n = "样本不足"
							}
							line += " · " + n
						} else if strings.TrimSpace(b.Note) != "" {
							line += " · " + b.Note
						}
						ui.Text(c, line).FontSize(textXs).TextColor(p.Foreground).Wrap()
					}
				})
				cosRTBox(c, p, func() {
					cosRTSectionTitle(c, p, "交接班摘要（真实事项确定性生成）")
					for _, s := range d.ShiftSummary {
						ui.Text(c, "· "+s).FontSize(textXs).TextColor(p.Foreground).Wrap()
					}
				})
				ui.Text(c, "说明：含审批 / 不含审批双指标并列，不互相替代；口径由 H-20270102-01 度量契约采集基线后冻结。").
					FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			})
		})
	})
}

func kpiSub(v cosRTKPIValue) string {
	if v.Collected && strings.TrimSpace(v.Note) != "" {
		return v.Note
	}
	if strings.TrimSpace(v.Note) != "" {
		return v.Note
	}
	return "未采集"
}

func cosRTCollectedColor(p *theme.Palette, v cosRTKPIValue) ui.Color {
	if v.Collected {
		return p.Primary
	}
	return p.MutedForeground
}

func cosRTCountColor(p *theme.Palette, n int) ui.Color {
	if n > 0 {
		return cvIndAmber(p)
	}
	return p.MutedForeground
}

// ---- 常驻 Agent 对话侧栏 ----

func cosRTDockRefLabel(ref *cosRTRef) string {
	if ref == nil {
		return "未引用对象"
	}
	kind := map[string]string{"work_item": "工作项", "approval": "审批", "receipt": "回执", "alert": "报警", "task": "任务", "vehicle": "车辆"}[ref.Kind]
	if kind == "" {
		kind = "对象"
	}
	out := kind
	if name := strings.TrimSpace(ref.Name); name != "" {
		out += " " + name
	}
	return out + "（" + ref.ID + "）"
}

// cosRTDockCard 会话内结构化卡片预览（同组件族样式；点按钮打开同一对象抽屉，不在对话里提交/审批）。
func cosRTDockCard(c *ui.Context, p *theme.Palette, st *cosRTStore, m cosRTAgentMessage) {
	if m.WorkItem != nil {
		w := *m.WorkItem
		cosRTBox(c, p, func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Children(func() {
				cosOrcaPill(c, p, w.StatusLabelZH(), cosRTStatusTone(w.Status))
				ui.Text(c, w.TypeLabelZH()+" · "+w.Title).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(2).Wrap()
			})
			ui.Text(c, "下一步："+w.NextStep()).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			if cosRTBtn(c, "rt-dock-open-wi-"+w.ID, p, "打开工作项", btnOutline, false) {
				st.OpenWorkItem(w.ID)
			}
		})
	}
	if m.Decision != nil {
		d := *m.Decision
		cosRTBox(c, p, func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Children(func() {
				cosOrcaPill(c, p, d.OutcomeLabelZH(), "blue")
				ui.Text(c, "决策 "+d.ID).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			})
			ui.Text(c, d.ReasonZH).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		})
	}
	if m.Approval != nil {
		a := *m.Approval
		cosRTBox(c, p, func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Children(func() {
				cosOrcaPill(c, p, a.StatusLabelZH(), a.StatusTone())
				ui.Text(c, "审批 "+a.ID+" · "+a.ActionLabelZH).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			})
			ui.Text(c, "改什么："+a.Change.What).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			if cosRTBtn(c, "rt-dock-open-ap-"+a.ID, p, "打开审批卡", btnOutline, false) {
				st.OpenApproval(a.ID)
			}
		})
	}
	if m.Receipt != nil {
		r := *m.Receipt
		cosRTBox(c, p, func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Children(func() {
				cosOrcaPill(c, p, cosRTReceiptStateLabel(r.State), cosRTReceiptStateTone(r.State))
				ui.Text(c, "回执 "+r.ID).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			})
			ui.Text(c, r.MessageZH).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			if cosRTBtn(c, "rt-dock-open-rc-"+r.ID, p, "打开回执", btnOutline, false) {
				st.OpenReceipt(r.ID)
			}
		})
	}
}

// cosRTAgentDockView 常驻 Agent 对话侧栏：宽屏复用 cosWorkbenchThread 全链路（HostThread）；
// 独立/测试态渲染证据/卡片/拒答与只读输入（不新造第二个提交/审批入口）。
func cosRTAgentDockView(c *ui.Context, p *theme.Palette, st *cosRTStore) {
	// 快照
	ref := st.Dock.Reference
	if ref != nil {
		r := *ref
		ref = &r
	}
	msgs := append([]cosRTAgentMessage(nil), st.Dock.Messages...)
	host := st.Dock.HostThread
	ui.Column(c).FillWidth().FillHeight().MinHeight(0).Background(p.Background).Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(8, 10, 6, 10).AlignItems(ui.Center).Gap(6).
			BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.6)).Children(func() {
			ui.Text(c, "运营助手（常驻）").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
			if cosRTBtn(c, "rt-dock-close", p, "收起", btnGhost, false) {
				st.DockClose()
			}
		})
		ui.Column(c).FillWidth().Shrink(0).Padding(5, 10, 5, 10).Gap(3).BorderWidth(0, 0, 1, 0).
			BorderColor(p.Border.Alpha(0.4)).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "引用："+cosRTDockRefLabel(ref)).FontSize(textXs).TextColor(p.MutedForeground).
					Grow(1).MinWidth(0).MaxLines(2).Wrap()
				if ref != nil {
					if cosRTBtn(c, "rt-dock-clear-ref", p, "清除引用", btnGhost, false) {
						st.DockClearReference()
					}
				}
			})
			ui.Text(c, "只读对话：写动作请到审批卡由真人提交、另一位真人审批；本侧栏不代批、不提交。").
				FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		})
		if host != nil {
			// 复用 cosWorkbenchThread 全链路（同一线程/同一 composer/同一卡片渲染）。
			// host 返回 false 表示宿主线程数据尚未就绪 → 回退到共享卡片的只读样例视图。
			if host(c, p) {
				return
			}
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(8, 10, 8, 10).Gap(6).Children(func() {
				if len(msgs) == 0 {
					ui.Text(c, "可直接问已引用对象的只读问题（证据带来源与数据截至）；写请求会被拒答并指引到审批卡。").
						FontSize(textXs).TextColor(p.MutedForeground).Wrap()
				}
				for _, m := range msgs {
					m := m
					if m.Role == "user" {
						ui.Column(c).FillWidth().AlignSelf(ui.End).MaxWidth(260).Padding(6, 9).Radius(radiusSm).
							Background(p.Muted).Children(func() {
							ui.Text(c, m.Text).FontSize(textXs).TextColor(p.Foreground).Wrap()
						})
						continue
					}
					if m.Refusal {
						ui.Column(c).FillWidth().Padding(6, 8).Radius(radiusSm).Background(cvIndAmber(p).Alpha(0.06)).
							BorderWidth(2, 0, 0, 0).BorderColor(cvIndAmber(p).Alpha(0.65)).Children(func() {
							ui.Text(c, "只读 / 待补").FontSize(textXs).FontWeight(600).TextColor(cvIndAmber(p))
							ui.Text(c, m.Text).FontSize(textXs).TextColor(p.Foreground).Wrap()
						})
					} else {
						ui.Text(c, m.Text).FontSize(textXs).TextColor(p.Foreground).Wrap()
					}
					if len(m.EvidenceRefs) > 0 {
						ui.Text(c, "证据："+cosRTEvidenceRefsText(m.EvidenceRefs)).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
					}
					if strings.TrimSpace(m.SourceLabel) != "" || strings.TrimSpace(m.AsOf) != "" {
						line := "来源：" + cosRTOrMissing(m.SourceLabel)
						if strings.TrimSpace(m.AsOf) != "" {
							line += " · 数据截至 " + m.AsOf
						}
						ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
					}
					cosRTDockCard(c, p, st, m)
				}
			})
		})
		// 只读输入：无写提交/审批按钮；发送只读问题或拒答指引。
		ui.Column(c).FillWidth().Shrink(0).Padding(8, 10, 10, 10).Gap(4).
			BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.6)).Children(func() {
			ui.Text(c, "只读提问（写动作请走审批卡）").FontSize(textXs).TextColor(p.MutedForeground)
			box := ui.Column(c).FillWidth().Padding(5).Radius(radiusSm).Border(1, p.Border).Background(p.ComposerBg)
			box.Children(func() {
				ui.TextAreaBase(c.Key("rt-dock-input"), &st.Dock.Input).Lines(1, 4).MinHeight(44).FillWidth().
					Padding(3, 4).FontSize(textXs).TextColor(p.Foreground).Background(ui.Transparent).BorderWidth(0)
			})
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "Enter 发送只读问题").FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
				if cosRTBtn(c, "rt-dock-send", p, "发送", btnPrimary, false) {
					st.DockSubmit()
				}
			})
		})
	})
}

// ---- 统一壳覆盖层（同一区域切换，不跳页；来源页保持原样） ----

func cosRTOverlayView(c *ui.Context, p *theme.Palette, st *cosRTStore) {
	// 快照：本帧的显示分支在渲染回调前确定。
	mode := st.Mode
	alertOpen := st.AlertOpen
	hasDetail := st.Detail.Loading || st.Detail.Err != "" || st.Detail.Item != nil
	hasApproval := st.Approval.Loading || st.Approval.Err != "" || st.Approval.Data != nil
	hasReceipt := st.Receipt.Loading || st.Receipt.Err != "" || st.Receipt.Data != nil
	dockOpen := st.Dock.Open
	inboxActive := mode != "dashboard" && !alertOpen && !hasDetail && !hasApproval && !hasReceipt
	ui.Column(c).FillWidth().Grow(1).FillHeight().MinHeight(0).Background(p.Background).Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Height(46).Padding(0, 12, 0, 12).AlignItems(ui.Center).Gap(8).
			BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.75)).Children(func() {
			ui.Text(c, "工作台 · 统一 Runtime").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			ui.Text(c, "同一壳 / 一套共享组件 / 一个 ID 链").FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			v := btnGhost
			if inboxActive {
				v = btnOutline
			}
			if cosRTBtn(c, "rt-ov-inbox", p, "收件箱", v, false) {
				st.BackToInbox()
			}
			if cosRTBtn(c, "rt-ov-dash", p, "运营看板", map[bool]btnVariant{true: btnOutline, false: btnGhost}[mode == "dashboard"], false) {
				st.OpenDashboard()
			}
			if cosRTBtn(c, "rt-ov-alerts", p, "报警中心", map[bool]btnVariant{true: btnOutline, false: btnGhost}[alertOpen], false) {
				st.OpenAlerts("")
			}
			dockLabel := "对话助手"
			if dockOpen {
				dockLabel = "收起助手"
			}
			if cosRTBtn(c, "rt-ov-dock", p, dockLabel, btnGhost, false) {
				st.DockToggle()
			}
			if cosRTBtn(c, "rt-ov-close", p, "关闭", btnGhost, false) {
				st.CloseOverlay()
			}
		})
		ui.Row(c).FillWidth().Grow(1).MinHeight(0).MinWidth(0).Children(func() {
			content := ui.Column(c).Grow(1).MinWidth(0).FillHeight().MinHeight(0)
			content.Children(func() {
				switch {
				case alertOpen:
					cosRTAlertDrawerView(c, p, st)
				case hasDetail:
					cosRTWorkItemDetailView(c, p, st)
				case hasApproval:
					cosRTApprovalCard(c, p, st, false)
				case hasReceipt:
					// 快照：点关闭/返回会清空 st.Receipt，同帧后续只用快照（避免闪一帧空态/空指针）。
					rcSnap := st.Receipt.Data
					loadingSnap := st.Receipt.Loading
					errSnap := st.Receipt.Err
					retryIDSnap := st.ReceiptRetryID()
					ui.Column(c).FillWidth().Grow(1).MinHeight(0).Children(func() {
						ui.Row(c).FillWidth().Shrink(0).Padding(8, 14, 6, 14).AlignItems(ui.Center).Gap(8).Children(func() {
							if cosRTBtn(c, "rt-rc-back", p, "返回收件箱", btnGhost, false) {
								st.CloseReceipt()
							}
							ui.Text(c, "回执详情").FontSize(15).FontWeight(600).TextColor(p.Foreground).Shrink(0)
							ui.Row(c).Grow(1).MinWidth(0)
							if cosRTBtn(c, "rt-rc-close", p, "关闭回执", btnGhost, false) {
								st.CloseReceipt()
							}
						})
						if rcSnap == nil {
							if loadingSnap {
								cosRTLoadingView(c, p, "正在读取回执…")
							} else if errSnap != "" {
								ui.Column(c).Padding(0, 14, 10, 14).Children(func() {
									cosRTErrorView(c, p, "读取回执失败：", errSnap, func() { st.OpenReceipt(retryIDSnap) })
								})
							} else {
								cosEmptyState(c, p, "尚无回执", "等待服务端执行/回读；未产生回执不判成功。", "", nil)
							}
							return
						}
						r := *rcSnap
						ui.Scroll(c).Grow(1).FillWidth().Children(func() {
							ui.Column(c).FillWidth().Padding(4, 14, 16, 14).Children(func() {
								cosRTReceiptCard(c, p, st, &r, "drawer")
							})
						})
					})
				case mode == "dashboard":
					cosRTDashboardView(c, p, st)
				default:
					cosRTInboxView(c, p, st)
				}
			})
			if dockOpen {
				ui.Column(c).Width(320).Shrink(0).FillHeight().MinHeight(0).
					BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.7)).Children(func() {
					cosRTAgentDockView(c, p, st)
				})
			}
		})
	})
}

func (st *cosRTStore) ReceiptRetryID() string {
	if st.Receipt.Data != nil && strings.TrimSpace(st.Receipt.Data.ID) != "" {
		return st.Receipt.Data.ID
	}
	return strings.TrimSpace(st.Receipt.retryID)
}
