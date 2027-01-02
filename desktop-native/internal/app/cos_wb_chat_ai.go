package app

// 工作台对话的 AI 元信息（2026-12-31 第 1 增量）：
//   - choices/suggestions：后端 /chat 已返回的下一问卡片；
//   - usage：本轮真实 token/延迟/是否估算（上游没给 usage 时后端标 estimated）；
//   - deep：本轮是否深度分析（ChatIn.deep；后端 chat_deep 路由）。
//
// 只渲染后端真实返回的字段：缺 usage 不补 0、不猜能力，也不把「已生成审批 / 未接写口」
// 说成「源端已刷新」。

import (
	"fmt"
	"strings"
)

// cosAIChoice 是 /chat 响应 choices[] 的一项：label 用于展示，say 是点击后真正发出去的那句话。
type cosAIChoice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Say   string `json:"say"`
	Kind  string `json:"kind,omitempty"`
}

// cosAIUsage 是 /chat 响应 usage 的真实口径；estimated=true 表示上游未给 usage、后端按字符估算。
type cosAIUsage struct {
	PromptTokens     int  `json:"prompt_tokens"`
	CompletionTokens int  `json:"completion_tokens"`
	Estimated        bool `json:"estimated"`
	LatencyMS        int  `json:"latency_ms"`
}

// cosAIApproval 是 /chat 响应 pending_approvals[] 的真实审批项（Approval 体系的待批，不是确认卡）。
// 字段口径来自后端 model.py 的白名单：id/action/action_label/agent_id/status/requested_at/
// expires_at/reason/payload{summary,title,amount_cents,customer_id,order_id}。
type cosAIApproval struct {
	ID          string         `json:"id"`
	Action      string         `json:"action"`
	ActionLabel string         `json:"action_label"`
	AgentID     string         `json:"agent_id"`
	Status      string         `json:"status"`
	RequestedAt string         `json:"requested_at"`
	ExpiresAt   string         `json:"expires_at"`
	Reason      string         `json:"reason"`
	Payload     map[string]any `json:"payload,omitempty"`
}

// cosWBApprovalState 按真实 status（以及本会话已成功写入的状态）决定展示：
// approved/rejected 为已处理；pending/空为待批；其它状态如实标「状态」。
func cosWBApprovalState(ap cosAIApproval) (label string, resolved, pending bool) {
	switch strings.ToLower(strings.TrimSpace(ap.Status)) {
	case "approved", "approve":
		return "已批准", true, false
	case "rejected", "reject":
		return "已驳回", true, false
	case "", "pending":
		return "待批准", false, true
	default:
		return "已处理（" + strings.TrimSpace(ap.Status) + "）", true, false
	}
}

// cosWBApprovalTitle 审批卡主标题：优先后端已翻译的 action_label，其次 action；不编业务名。
func cosWBApprovalTitle(ap cosAIApproval) string {
	if s := strings.TrimSpace(ap.ActionLabel); s != "" {
		return s
	}
	if s := strings.TrimSpace(ap.Action); s != "" {
		return s
	}
	return "待批事项"
}

// cosWBApprovalDetail 审批卡说明：payload.summary 或 payload.title（白名单真实字段），再退 reason。
func cosWBApprovalDetail(ap cosAIApproval) string {
	if s := cosApprovalStr(ap.Payload, "summary"); s != "" {
		return s
	}
	if s := cosApprovalStr(ap.Payload, "title"); s != "" {
		return s
	}
	return strings.TrimSpace(ap.Reason)
}

// cosAIApprovalsFromResp 取 /chat 响应里的待批审批并去重（同 id 只留一张）；不改写业务语义。
func cosAIApprovalsFromResp(resp *cosAIChatResp) []cosAIApproval {
	if resp == nil || len(resp.PendingApprovals) == 0 {
		return nil
	}
	out := make([]cosAIApproval, 0, len(resp.PendingApprovals))
	seen := map[string]bool{}
	for _, ap := range resp.PendingApprovals {
		// 2027-01-02：卸货确认卡只由图片自动确认流程按到站/已完成任务处理；
		// 旧 trip.unload 审批即使还在库里，也不能渲染成通用“待你批准”卡。
		if strings.EqualFold(strings.TrimSpace(ap.Action), "trip.unload") {
			continue
		}
		id := strings.TrimSpace(ap.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ap.ID = id
		if strings.TrimSpace(ap.Status) == "" {
			ap.Status = "pending"
		}
		out = append(out, ap)
	}
	return out
}

// cosAIChoicesFromResp 取下一问卡片：优先 choices（带 say），旧后端只有 suggestions 时回退；
// 去空项、按 say 去重、最多 4 张（与后端上限一致），不编造。
func cosAIChoicesFromResp(resp *cosAIChatResp) []cosAIChoice {
	if resp == nil {
		return nil
	}
	out := make([]cosAIChoice, 0, 4)
	seen := map[string]bool{}
	add := func(ch cosAIChoice) {
		if len(out) >= 4 {
			return
		}
		ch.Label = strings.TrimSpace(ch.Label)
		ch.Say = strings.TrimSpace(ch.Say)
		if ch.Say == "" {
			ch.Say = ch.Label
		}
		if ch.Label == "" {
			ch.Label = ch.Say
		}
		if ch.Label == "" || ch.Say == "" || seen[ch.Say] {
			return
		}
		seen[ch.Say] = true
		out = append(out, ch)
	}
	for _, ch := range resp.Choices {
		add(ch)
	}
	if len(out) == 0 {
		for _, s := range resp.Suggestions {
			add(cosAIChoice{Label: s, Say: s, Kind: "follow_up"})
		}
	}
	return out
}

// cosWBUsageMeta 本轮模型/深度分析/tokens/耗时；没有 usage 且非 deep 的旧消息返回空，不硬凑。
func cosWBUsageMeta(m cosWorkChatMsg) string {
	if m.Usage == nil && !m.Deep {
		return ""
	}
	parts := make([]string, 0, 6)
	if s := strings.TrimSpace(m.Model); s != "" {
		parts = append(parts, s)
	}
	if m.Deep {
		parts = append(parts, "深度分析")
	}
	if u := m.Usage; u != nil {
		if u.PromptTokens > 0 || u.CompletionTokens > 0 {
			parts = append(parts, fmt.Sprintf("输入 %d tokens", u.PromptTokens),
				fmt.Sprintf("输出 %d tokens", u.CompletionTokens))
		}
		if u.LatencyMS > 0 {
			parts = append(parts, "耗时 "+cosWBUsageLatencyText(u.LatencyMS))
		}
		if u.Estimated {
			parts = append(parts, "tokens 为估算")
		}
	}
	return strings.Join(parts, " · ")
}

func cosWBUsageLatencyText(ms int) string {
	if ms >= 1000 {
		return fmt.Sprintf("%.1f 秒", float64(ms)/1000)
	}
	return fmt.Sprintf("%d 毫秒", ms)
}

// cosCardApproveOutcome 把后端真实 write_status 翻成人话，严禁把「已生成审批/未接写口」
// 说成已写源端。后端 approve_card 语义（confirmation_cards.py）：
//   - pending_approval：已创建业务动作审批，待执行与源端回读；
//   - replayed：复用已有业务动作审批（未重复创建），待执行与源端回读；
//   - not_wired：没接写口、未写源端；
//   - 空：旧后端/响应未带写状态，如实说不知道。
func cosCardApproveOutcome(card *cosConfirmationCard) string {
	if card == nil {
		return "已批准（未返回写状态，请以审批/回读结果为准）"
	}
	switch strings.TrimSpace(card.WriteStatus) {
	case "pending_approval":
		return "已批准：已生成业务动作审批，待执行与源端回读"
	case "replayed":
		return "已批准：对应业务动作审批已存在（未重复创建），待执行与源端回读"
	case "not_wired":
		return "已批准：仅记录决定，该动作尚未接写口，未写源端"
	case "":
		return "已批准（未返回写状态，请以审批/回读结果为准）"
	default:
		return "已批准：写状态 " + strings.TrimSpace(card.WriteStatus) + "（请以源端回读为准）"
	}
}
