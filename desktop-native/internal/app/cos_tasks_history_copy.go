package app

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// 任务时间线（「智能体团队 · 会话」）文案层：
// 后端 History 里存的是 action 码（created / agent_chased / closed…）、内部 actor
// （agent:shengbao-fulfillment）和工程口吻的 note（建实例 / fulfillment_status=SIGNED）。
// 这些都不该原样端给用户；这里统一翻译成人话，并合并连续重复的每日催办记录。

var (
	cosHistCreatedRe       = regexp.MustCompile(`^命中\s*(R\d+)[，,]\s*按\s*(.+?)\s*建实例[。.]?$`)
	cosHistChasedChannelRe = regexp.MustCompile(`#([^\s]+)`)
	cosHistChasedCountRe   = regexp.MustCompile(`累计第\s*(\d+)\s*次`)
	cosHistShippedQtyRe    = regexp.MustCompile(`shipped_qty=([0-9]+(?:\.[0-9]+)?)`)
)

// cosTasksHistoryActorName 把 History.actor 转成可读的人名。
func cosTasksHistoryActorName(actor string) string {
	a := strings.TrimSpace(actor)
	if a == "" {
		return "系统"
	}
	lower := strings.ToLower(a)
	switch {
	case strings.Contains(lower, "履约值班") || strings.Contains(lower, "shengbao-fulfillment") || strings.HasPrefix(lower, "agent:"):
		return "履约值班助手"
	case strings.HasPrefix(lower, "approval:"):
		return "审批"
	case strings.HasPrefix(lower, "system:"):
		return "系统"
	case strings.HasPrefix(strings.ToUpper(a), "USR-"):
		// 规则设置/同步动作里写的是内部账号 ID，界面上不直接暴露；备注会说明是规则同步。
		return "系统"
	case strings.Contains(lower, "scheduler"):
		return "定时调度"
	case lower == "user" || lower == "unknown" || strings.HasPrefix(lower, "user:"):
		return "你"
	}
	return a
}

// cosTasksHistoryActionName 动作码 → 中文动作名；中文动作原样保留，未登记的内部码不直接暴露。
func cosTasksHistoryActionName(action string) string {
	raw := strings.TrimSpace(action)
	switch strings.ToLower(raw) {
	case "":
		return ""
	case "created":
		return "创建任务"
	case "agent_chased":
		return "任务催办"
	case "advanced":
		return "自动推进"
	case "confirm_ops":
		return "确认并推进"
	case "advance":
		return "人工推进"
	case "closed":
		return "平台核对后完成"
	case "reopened":
		return "重新打开"
	case "superseded":
		return "任务暂结"
	case "owner_synced":
		return "负责人更新"
	case "business_action_approved":
		return "业务动作已审批"
	case "business_action_executed":
		return "业务动作已执行"
	case "business_action_applied_unverified":
		return "业务动作待核对"
	}
	if cosHasHan(raw) {
		return cosPlainText(raw)
	}
	return "任务动态"
}

func cosHasHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

// cosTasksHistoryChasedText 催办记录：从后端备注里取出频道和累计次数，重写成一句人话。
// merged 是本次合并显示的连续记录条数，仅在备注没写累计次数时兜底。
func cosTasksHistoryChasedText(note string, merged int) string {
	note = strings.TrimSpace(note)
	count := merged
	if m := cosHistChasedCountRe.FindStringSubmatch(note); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			count = n
		}
	}
	channel := ""
	if m := cosHistChasedChannelRe.FindStringSubmatch(note); m != nil {
		channel = m[1]
	}
	prefix := "平台内"
	if channel != "" {
		prefix = "在 #" + channel + " "
		// 频道名与「催办」之间留空格，避免「履约催办」连读。
	}
	if count > 0 {
		return prefix + "催办（累计第 " + strconv.Itoa(count) + " 次）。"
	}
	return prefix + "催办。"
}

// cosTasksHistoryPlainNote 把工程口吻的备注改成用户能看懂的句子（不丢事实、不新增事实）。
func cosTasksHistoryPlainNote(action, note string) string {
	a := strings.ToLower(strings.TrimSpace(action))
	n := strings.TrimSpace(note)
	if n == "" {
		return ""
	}
	if a == "agent_chased" {
		return cosTasksHistoryChasedText(n, 1)
	}
	if a == "created" {
		if m := cosHistCreatedRe.FindStringSubmatch(n); m != nil {
			title := strings.TrimSpace(m[2])
			title = strings.TrimSpace(strings.TrimPrefix(title, m[1]))
			title = strings.Trim(title, " ·-—")
			if title != "" {
				return "命中规则 " + m[1] + "（" + title + "），已创建跟进任务。"
			}
			return "命中规则 " + m[1] + "，已创建跟进任务。"
		}
	}
	// 数量去掉无意义的 .0（20.0 件 → 20 件）；要在替换掉 shipped_qty= 之前处理。
	n = cosHistShippedQtyRe.ReplaceAllStringFunc(n, func(tok string) string {
		v := strings.TrimPrefix(tok, "shipped_qty=")
		if f, err := strconv.ParseFloat(v, 64); err == nil && f == float64(int64(f)) {
			return "shipped_qty=" + strconv.FormatInt(int64(f), 10)
		}
		return tok
	})
	n = strings.NewReplacer(
		"订单 fulfillment_status=SIGNED，回读自动关单", "订单在平台已显示签收，系统核对后已自动完成",
		"waylink 源侧发货事实 shipped_qty=", "平台记录已发货 ",
		"（替代人点击）", "（系统自动处理，无需人工点击）",
		"规则管理更新负责人/账号，同步到进行中实例", "规则管理里更新了负责人/账号，已同步到进行中的任务",
		"同步到进行中实例", "已同步到进行中的任务",
		"建实例", "已创建跟进任务",
		"回读自动关单", "系统核对后自动完成",
		"回读闭单", "平台核对后完成",
		"流程实例", "流程任务",
		"实例", "任务",
		"runner", "系统",
	).Replace(n)
	n = cosPlainText(n)
	n = strings.TrimSpace(n)
	if n != "" {
		r := []rune(n)
		if !strings.ContainsRune("。！？.!?", r[len(r)-1]) {
			n += "。"
		}
	}
	return n
}

// cosTasksHistoryEntryText 一条 History 的最终展示文案。
func cosTasksHistoryEntryText(h cosBoardHistoryItem, in cosBoardInstance) string {
	a := strings.ToLower(strings.TrimSpace(h.Action))
	note := strings.TrimSpace(h.Note)
	if a == "agent_chased" {
		return cosTasksHistoryChasedText(note, 1)
	}
	if t := cosTasksHistoryPlainNote(a, note); t != "" {
		// 后端人工动作可能直接是中文（「催办」「回读闭单」）：保留动作名，再接备注。
		if cosHasHan(h.Action) && a != "created" {
			label := strings.TrimSpace(cosPlainText(h.Action))
			if label != "" && !strings.HasPrefix(t, label) {
				return label + "：" + t
			}
		}
		return t
	}
	name := cosTasksHistoryActionName(h.Action)
	if name == "" {
		name = "任务动态"
	}
	return name + "。"
}

// cosTasksHistoryTone 时间线条目颜色语义：已结束=绿；Agent/系统=琥珀；人工=主色。
func cosTasksHistoryTone(h cosBoardHistoryItem, in cosBoardInstance, who string) string {
	a := strings.ToLower(strings.TrimSpace(h.Action))
	if a == "closed" || a == "superseded" || in.Status != "in_progress" {
		return "done"
	}
	switch {
	case who == "系统" || who == "定时调度" || strings.Contains(who, "助手"):
		return "agent"
	}
	return "human"
}

// cosTasksHistoryChasedSpan 合并连续的同 actor 催办记录，返回最后一名的下标。
func cosTasksHistoryChasedSpan(history []cosBoardHistoryItem, i int) int {
	j := i
	for j+1 < len(history) &&
		strings.EqualFold(strings.TrimSpace(history[j+1].Action), "agent_chased") &&
		strings.TrimSpace(history[j+1].Actor) == strings.TrimSpace(history[i].Actor) {
		j++
	}
	return j
}
