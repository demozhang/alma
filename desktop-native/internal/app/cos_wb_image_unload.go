package app

// 会话工作台「发图 = 卸货确认」（2026-12-31；恢复旧 Slack / 旧 console 已有能力到新版 Alma 会话工作台）。
//
// 旧流程（真值：commitment-os console/slack.html _chanImageChoice / _autoConfirmUnloadFromAnswer、
// console/app.js IMG_PURPOSES / autoConfirmPlatformUnloadFromAnswer）：
//   1. 用户上传图片后先选三选一：「1 卸货确认 / 2 异常 / 3 其他」（默认不选，不自动确认）；
//   2. 选「卸货确认」并发送：question 带「【图片分类：卸货确认】」+ ChatIn.image_purpose=unload_photo；
//   3. 助手回答里带后端生成的 unload_request（id/plate_no）→ 按回答里的任务号或车牌匹配
//      今日平台任务（/platform/tasks?day=，到站 arrived / 完成缺卸货钟 completed；OP- 空车排除）；
//   4. 唯一候选 → 调真实服务端代理 POST /platform/tasks/{id}/confirm-unload（owner/ops 闸、审计、
//      幂等回读、400「有货单」自动 proxy=true 重试一次都在后端/客户端既有规则里）；
//   5. 多候选 → 不自动写，给候选按钮让用户选择；回答判断不是卸货现场照 → 绝不写；
//   6. 写后显示真实结果（成功/失败/待处理），并作废本轮重复的本地 trip.unload 待批卡（既有 reject 口）。
//
// 红线：viewer 不显示入口、不可写；非无人车租户（能力注册表 unmanned_workspace=false）不出现三选一；
// AI 只辅助识别（trip.unload 卡里的车牌/回答里的任务号），写入始终由真实平台接口校验；不新造写口。

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	cosWBImagePurposeUnload    = "unload"
	cosWBImagePurposeException = "exception"
	cosWBImagePurposeOther     = "other"

	cosWBImageDefaultQuestion = "请看这张图片，说明图里的内容和关键信息。"

	cosWBUnloadStateLocating      = "locating"
	cosWBUnloadStatePendingChoice = "pending_choice"
	cosWBUnloadStateRunning       = "running"
	cosWBUnloadStateDone          = "done"
	cosWBUnloadStateAlreadyDone   = "already_done"
	cosWBUnloadStateFailed        = "failed"
	cosWBUnloadStateSkipped       = "skipped"
	cosWBUnloadStateCancelled     = "cancelled"
)

// cosAIUnloadRequest 是 /chat 响应里贴图确认卡的真实字段（后端 model.py unload_request）。
type cosAIUnloadRequest struct {
	ID          string `json:"id"`
	PlateNo     string `json:"plate_no"`
	ActionLabel string `json:"action_label"`
	Summary     string `json:"summary"`
	ExpiresAt   string `json:"expires_at"`
}

// cosWBUnloadCandidate 一个可确认卸货的真实候选（来自今日平台任务，口径同后端 pending_unload_candidate）。
type cosWBUnloadCandidate struct {
	TaskID  int    `json:"task_id"`
	TaskNo  string `json:"task_no"`
	PlateNo string `json:"plate_no,omitempty"`
	Proxy   bool   `json:"proxy,omitempty"`
}

// cosWBUnloadConfirm 贴图卸货确认在会话里的真实状态/回执（随消息落盘；不存任何密钥）。
type cosWBUnloadConfirm struct {
	State        string                 `json:"state"`
	Message      string                 `json:"message,omitempty"`
	Candidates   []cosWBUnloadCandidate `json:"candidates,omitempty"`
	TaskNos      []string               `json:"task_nos,omitempty"`
	ChosenTaskID int                    `json:"chosen_task_id,omitempty"`
	ApprovalID   string                 `json:"approval_id,omitempty"`
}

var (
	// 旧 Slack 同款：回答明确说不是现场照/要补拍时绝不自动写平台。
	cosWBUnloadRefuseRe = regexp.MustCompile(`不是卸货现场照|不是现场卸货照|不是现场照|不是卸货照片|并非卸货现场|不是卸货照|不算卸货|需要补.{0,8}照|需补.{0,8}照|需要补拍|需补拍`)
	// 旧 Slack 同款任务号：DP-261224-161 / OP-48852396 / DP-261224-M160728-0000。
	cosWBUnloadTaskNoRe = regexp.MustCompile(`\b(DP|OP)-[A-Za-z0-9]+(-[A-Za-z0-9]+)*\b`)
	// 车牌归一：去掉分隔符（· • - 空白）并大写（旧 taskUnloadTarget/autoConfirm 同口径）。
	cosWBPlateSepRe = regexp.MustCompile(`[·•\-\s]`)
)

// ---- 三选一：文案 / 结构化字段 / 可见性 ----

// cosWBImageUnloadChooserVisible 三选一是否显示：仅无人车能力（能力注册表优先、旧回退）且当前账号可写（owner/ops）。
// viewer 只读不显示入口；非无人车租户保持旧行为（不出现卸货确认选项）。
func cosWBImageUnloadChooserVisible(s *cosPanel) bool {
	if s == nil || s.client == nil {
		return false
	}
	return cosTenantIsUnmanned(s) && s.client.cosCanOperate()
}

func cosWBNormalizeImageChoice(choice string) string {
	switch strings.TrimSpace(choice) {
	case cosWBImagePurposeUnload:
		return cosWBImagePurposeUnload
	case cosWBImagePurposeException:
		return cosWBImagePurposeException
	case cosWBImagePurposeOther:
		return cosWBImagePurposeOther
	}
	return ""
}

func cosWBImagePurposeLabel(choice string) string {
	switch cosWBNormalizeImageChoice(choice) {
	case cosWBImagePurposeUnload:
		return "卸货确认"
	case cosWBImagePurposeException:
		return "异常"
	case cosWBImagePurposeOther:
		return "其他"
	}
	return ""
}

// cosWBImagePurposePrefix 旧 Slack 同款文本前缀（后端 _effective_image_purpose 兼容兜底）。
func cosWBImagePurposePrefix(choice string) string {
	if lbl := cosWBImagePurposeLabel(choice); lbl != "" {
		return "【图片分类：" + lbl + "】"
	}
	return ""
}

// cosWBImagePurposePayload 结构化 ChatIn 字段（与旧 _imageChoicePayload 同口径）：
// unload → unload_photo；exception/other → other + image_purpose_note 异常/其他；未选 → 空（调用方兜底 other）。
func cosWBImagePurposePayload(choice string) (purpose, note string) {
	switch cosWBNormalizeImageChoice(choice) {
	case cosWBImagePurposeUnload:
		return "unload_photo", ""
	case cosWBImagePurposeException:
		return "other", "异常"
	case cosWBImagePurposeOther:
		return "other", "其他"
	}
	return "", ""
}

// cosWBComposerImagePurpose 输入框内图片处理三选一（上传图片后、发送前出现；选中高亮；真实按钮可键盘/点击）。
func (a *App) cosWBComposerImagePurpose(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState) {
	if wb == nil || len(wb.images) == 0 || !cosWBImageUnloadChooserVisible(s) {
		return
	}
	choice := cosWBNormalizeImageChoice(wb.imagePurpose)
	ui.Column(c).FillWidth().Shrink(0).Padding(2, 4, 2, 4).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Wrap().Children(func() {
			ui.Text(c, "图片处理：").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			opts := []struct {
				key, label, tip string
			}{
				{cosWBImagePurposeUnload, "1 卸货确认", "识别车牌并按今日到站待卸任务调真实卸货确认；多候选需你选择，确认前不写入"},
				{cosWBImagePurposeException, "2 异常", "按图片异常发送说明，不自动确认卸货"},
				{cosWBImagePurposeOther, "3 其他", "按其他用途发送说明，不自动确认卸货"},
			}
			for _, opt := range opts {
				opt := opt
				v := btnGhost
				if choice == opt.key {
					v = btnPrimary
				}
				b := mgBtn(c.Key(s.key("wb-img-purpose-"+opt.key)), p, btnOpt{
					V: v, Sm: true, Label: opt.label, Disabled: wb.busy,
				})
				b.Shrink(0).Tooltip(opt.tip)
				if b.Clicked() && !wb.busy {
					wb.imagePurpose = opt.key
					wb.attachErr = ""
				}
			}
		})
		hint := "未选分类：不自动确认卸货（选「1 卸货确认」才会定位并确认）"
		switch choice {
		case cosWBImagePurposeUnload:
			hint = "已选：卸货确认 · 发送后按车牌/任务号定位今日到站待卸任务并调真实卸货确认；多候选需你选择"
		case cosWBImagePurposeException:
			hint = "已选：异常 · 不自动确认卸货"
		case cosWBImagePurposeOther:
			hint = "已选：其他 · 不自动确认卸货"
		}
		ui.Text(c, hint).FontSize(cosTextMeta).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).Wrap()
	})
}

// cosWBUserImagePurposeChip 用户气泡里的图片分类标签（让发送时选的分类在会话里可见）。
func cosWBUserImagePurposeChip(c *ui.Context, p *theme.Palette, m cosWorkChatMsg) {
	lbl := cosWBImagePurposeLabel(m.ImagePurpose)
	if lbl == "" {
		return
	}
	ui.Row(c).Gap(4).Margin(0, 0, 4, 0).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "图片分类："+lbl).FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).
			Padding(1, 6).Radius(5).Background(p.Card.Alpha(0.6))
	})
}

// ---- 纯函数：任务号/车牌/候选匹配（测试靶；与后端 pending_unload_candidate 同口径） ----

func cosWBAnswerRefusesUnload(answer string) bool {
	return cosWBUnloadRefuseRe.MatchString(answer)
}

func cosWBExtractTaskNos(answer string) []string {
	ms := cosWBUnloadTaskNoRe.FindAllString(answer, -1)
	if len(ms) == 0 {
		return nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		if !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	return out
}

func cosWBNormalizePlate(plate string) string {
	return strings.ToUpper(cosWBPlateSepRe.ReplaceAllString(strings.TrimSpace(plate), ""))
}

// cosWBMatchUnloadTargets 把今日平台任务行按「回答里的任务号 OR 车牌（归一后相等）」匹配成
// 可确认卸货候选（task_id/proxy 用 cosOpsUnloadConfirmTarget 与后端同口径；OP- 空车由
// cosOpsUnloadTargets 排除 completed 空车）。返回（待卸候选，已卸货任务号）。
func cosWBMatchUnloadTargets(items []cosPlatformTask, taskNos []string, plate string) ([]cosWBUnloadCandidate, []string) {
	noSet := map[string]bool{}
	for _, no := range taskNos {
		if no = strings.TrimSpace(no); no != "" {
			noSet[no] = true
		}
	}
	plate = cosWBNormalizePlate(plate)
	var targets []cosWBUnloadCandidate
	var already []string
	seen := map[int]bool{}
	for _, row := range items {
		no := strings.TrimSpace(row.TaskNo)
		rowPlate := cosWBNormalizePlate(row.PlateNo)
		matched := (no != "" && noSet[no]) || (plate != "" && rowPlate == plate)
		if !matched {
			continue
		}
		if tgs := cosOpsUnloadTargets([]cosPlatformTask{row}); len(tgs) > 0 {
			targetID, proxy := cosOpsUnloadConfirmTarget(row)
			if targetID <= 0 || seen[targetID] {
				continue
			}
			displayNo := no
			if row.UnloadTargetCanProxyUnload != nil && *row.UnloadTargetCanProxyUnload && row.UnloadTargetTaskID > 0 {
				if strings.TrimSpace(row.UnloadTargetTaskNo) != "" {
					displayNo = strings.TrimSpace(row.UnloadTargetTaskNo)
				}
			}
			seen[targetID] = true
			targets = append(targets, cosWBUnloadCandidate{
				TaskID: targetID, TaskNo: displayNo, PlateNo: strings.TrimSpace(row.PlateNo), Proxy: proxy,
			})
			continue
		}
		if row.UnloadedAt != "" && no != "" {
			already = append(already, no)
		}
	}
	return targets, already
}

func cosWBUnloadTaskLabel(c cosWBUnloadCandidate) string {
	if no := strings.TrimSpace(c.TaskNo); no != "" {
		return no
	}
	if c.TaskID > 0 {
		return fmt.Sprintf("任务 #%d", c.TaskID)
	}
	return "任务"
}

func cosWBUnloadCandidateDesc(c cosWBUnloadCandidate) string {
	parts := []string{cosWBUnloadTaskLabel(c)}
	if plate := strings.TrimSpace(c.PlateNo); plate != "" {
		parts = append(parts, "车牌 "+plate)
	}
	if c.Proxy {
		parts = append(parts, "代点确认")
	}
	return strings.Join(parts, " · ")
}

// cosWBFetchTasksForUnload 读今日平台任务：网络/5xx 重试一次，4xx 不重试（旧 Slack 同款稳定性）。
func cosWBFetchTasksForUnload(c *cosClient, day string) (*cosPlatformTasks, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		td, err := c.platformTasksForDay(day)
		if err == nil {
			return td, nil
		}
		lastErr = err
		var he *cosHTTPError
		if errors.As(err, &he) && he.Status >= 400 && he.Status < 500 {
			return nil, err
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("平台任务读取失败")
	}
	return nil, lastErr
}

// cosWBRejectDuplicateUnloadApproval 平台已确认卸货后作废本轮重复的本地 trip.unload 待批卡
// （旧 _rejectAutoConfirmedUnloadApproval 同款，走既有 /approvals/{id}/reject；失败不影响结果展示）。
func cosWBRejectDuplicateUnloadApproval(c *cosClient, approvalID string) {
	if c == nil || strings.TrimSpace(approvalID) == "" {
		return
	}
	_ = c.decide(strings.TrimSpace(approvalID), false, "已自动确认平台任务卸货，作废本次重复本地卸货卡")
}

// ---- 异步流程：定位 → 确认 / 多候选待选 ----

// cosWBRunAutoUnload 在 /chat/stream 正常完成后由 cosWBSend 后台调用：
// 用本轮 unload_request 与回答定位今日待卸任务，唯一候选调真实 confirm-unload；多候选只给选择不写。
func (a *App) cosWBRunAutoUnload(s *cosPanel, cur string, uc *cosWBUnloadConfirm, answer string, req *cosAIUnloadRequest) {
	if s == nil || s.client == nil || uc == nil {
		return
	}
	c := s.client
	finish := func(state, msg string, mutate func()) {
		a.cosMutateState(s, func() {
			if cur2, _ := c.tenantInfo(); cur2 != cur {
				return
			}
			uc.State = state
			uc.Message = msg
			if mutate != nil {
				mutate()
			}
			if wb := cosWBGet(); wb != nil {
				cosWBThreadsSavePanel(s, wb)
			}
		})
	}
	if !c.cosCanOperate() {
		finish(cosWBUnloadStateSkipped, "未自动确认：当前账号只读，不能确认卸货", nil)
		return
	}
	if req == nil || strings.TrimSpace(req.ID) == "" {
		finish(cosWBUnloadStateSkipped, "未自动确认：本轮没有生成卸货确认卡", nil)
		return
	}
	if cosWBAnswerRefusesUnload(answer) {
		finish(cosWBUnloadStateSkipped, "未自动确认：当前回答判断图片不足以确认卸货，请按提示补拍", nil)
		return
	}
	if curNow, _ := c.tenantInfo(); curNow != cur {
		finish(cosWBUnloadStateSkipped, "未自动确认：已切换租户", nil)
		return
	}
	taskNos := cosWBExtractTaskNos(answer)
	plate := cosWBNormalizePlate(req.PlateNo)
	if len(taskNos) == 0 && plate == "" {
		finish(cosWBUnloadStateSkipped, "未自动确认：没有找到与图片车牌对应的到站/已完成未记卸货任务", nil)
		return
	}
	td, err := cosWBFetchTasksForUnload(c, cosOpsToday())
	if err != nil {
		finish(cosWBUnloadStateFailed, "自动确认失败："+err.Error(), nil)
		return
	}
	targets, doneRows := cosWBMatchUnloadTargets(td.Items, taskNos, plate)
	if len(targets) == 0 && len(doneRows) > 0 {
		cosWBRejectDuplicateUnloadApproval(c, req.ID)
		finish(cosWBUnloadStateAlreadyDone,
			"✅ 平台已确认卸货："+strings.Join(doneRows, "、")+"（今日无待卸任务；该卡已作废，无需重复确认）",
			func() {
				uc.TaskNos = append([]string(nil), doneRows...)
				uc.ApprovalID = ""
			})
		return
	}
	if len(targets) == 0 {
		finish(cosWBUnloadStateSkipped, "未自动确认：没有找到与图片车牌对应的到站/已完成未记卸货任务", nil)
		return
	}
	if len(targets) > 1 {
		// 多候选绝不自动写：给候选选择；用户点具体任务才调真实写口。
		finish(cosWBUnloadStatePendingChoice,
			fmt.Sprintf("找到 %d 个可能匹配的待卸任务，请选择要确认卸货的任务（尚未写入）：", len(targets)),
			func() { uc.Candidates = append([]cosWBUnloadCandidate(nil), targets...) })
		return
	}
	cand := targets[0]
	if curNow, _ := c.tenantInfo(); curNow != cur {
		finish(cosWBUnloadStateSkipped, "未自动确认：已切换租户", nil)
		return
	}
	res, err := c.platformConfirmUnloadResult(cand.TaskID, cand.Proxy)
	if err != nil {
		finish(cosWBUnloadStateFailed, "确认卸货失败："+cosWBUnloadTaskLabel(cand)+"："+err.Error(), nil)
		return
	}
	cosWBRejectDuplicateUnloadApproval(c, req.ID)
	state := cosWBUnloadStateDone
	msg := "✅ 已自动确认卸货：" + cosWBUnloadTaskLabel(cand)
	if res != nil && res.AlreadyUnloaded {
		state = cosWBUnloadStateAlreadyDone
		msg = "✅ 平台已确认卸货：" + cosWBUnloadTaskLabel(cand) + "（幂等，无需重复确认）"
	}
	finish(state, msg, func() {
		uc.TaskNos = []string{cand.TaskNo}
		uc.ApprovalID = ""
	})
	a.cosMutateState(s, func() {
		if cur2, _ := c.tenantInfo(); cur2 != cur {
			return
		}
		a.cosOpsAlertsEnsure(s, true)
		a.cosUnmannedReload(s)
	})
}

// cosWBUnloadPick 多候选里用户选中一个任务后再真实写入（二次确认；viewer/非 owner/ops 忽略）。
func (a *App) cosWBUnloadPick(s *cosPanel, uc *cosWBUnloadConfirm, cand cosWBUnloadCandidate) {
	if s == nil || s.client == nil || uc == nil || uc.State != cosWBUnloadStatePendingChoice {
		return
	}
	if len(uc.Candidates) == 0 || !s.client.cosCanOperate() {
		return
	}
	found := false
	for _, it := range uc.Candidates {
		if it.TaskID == cand.TaskID {
			cand = it
			found = true
			break
		}
	}
	if !found || cand.TaskID <= 0 {
		return
	}
	c := s.client
	cur, _ := c.tenantInfo()
	approvalID := uc.ApprovalID
	uc.State = cosWBUnloadStateRunning
	uc.ChosenTaskID = cand.TaskID
	uc.Message = "正在确认卸货：" + cosWBUnloadTaskLabel(cand) + "…"
	if wb := cosWBGet(); wb != nil {
		cosWBThreadsSavePanel(s, wb)
	}
	go func() {
		if curNow, _ := c.tenantInfo(); curNow != cur {
			return
		}
		res, err := c.platformConfirmUnloadResult(cand.TaskID, cand.Proxy)
		if err == nil {
			cosWBRejectDuplicateUnloadApproval(c, approvalID)
		}
		a.cosMutateState(s, func() {
			if cur2, _ := c.tenantInfo(); cur2 != cur {
				return
			}
			if err != nil {
				uc.State = cosWBUnloadStateFailed
				uc.Message = "确认卸货失败：" + cosWBUnloadTaskLabel(cand) + "：" + err.Error()
			} else {
				uc.TaskNos = []string{cand.TaskNo}
				uc.Candidates = nil
				uc.ChosenTaskID = 0
				uc.ApprovalID = ""
				if res != nil && res.AlreadyUnloaded {
					uc.State = cosWBUnloadStateAlreadyDone
					uc.Message = "✅ 平台已确认卸货：" + cosWBUnloadTaskLabel(cand) + "（幂等，无需重复确认）"
				} else {
					uc.State = cosWBUnloadStateDone
					uc.Message = "✅ 已确认卸货：" + cosWBUnloadTaskLabel(cand)
				}
			}
			if wb := cosWBGet(); wb != nil {
				cosWBThreadsSavePanel(s, wb)
			}
		})
		if err == nil {
			a.cosMutateState(s, func() {
				if cur2, _ := c.tenantInfo(); cur2 != cur {
					return
				}
				a.cosOpsAlertsEnsure(s, true)
				a.cosUnmannedReload(s)
			})
		}
	}()
}

// cosWBUnloadCancel 多候选时用户取消：不写入平台，如实标已取消。
func (a *App) cosWBUnloadCancel(s *cosPanel, uc *cosWBUnloadConfirm) {
	if s == nil || s.client == nil || uc == nil || uc.State != cosWBUnloadStatePendingChoice {
		return
	}
	if !s.client.cosCanOperate() {
		return
	}
	uc.State = cosWBUnloadStateCancelled
	uc.Message = "已取消：未确认卸货（未写入平台）"
	uc.Candidates = nil
	uc.ChosenTaskID = 0
	if wb := cosWBGet(); wb != nil {
		cosWBThreadsSavePanel(s, wb)
	}
}

// ---- 渲染：会话内卸货确认结果 / 候选选择卡 ----

func (a *App) cosWBUnloadCard(c *ui.Context, s *cosPanel, p *theme.Palette, uc *cosWBUnloadConfirm, msgKey string) {
	if uc == nil {
		return
	}
	canOperate := s != nil && s.client != nil && s.client.cosCanOperate()
	stateLabel := "卸货确认"
	stateInk := p.MutedForeground
	msgInk := p.Foreground
	switch uc.State {
	case cosWBUnloadStateLocating:
		stateLabel = "定位中…"
	case cosWBUnloadStatePendingChoice:
		stateLabel = "待选择（未写入）"
		stateInk = cvIndAmber(p)
	case cosWBUnloadStateRunning:
		stateLabel = "确认中…"
	case cosWBUnloadStateDone:
		stateLabel = "已确认卸货"
		stateInk = cosIndGreen(p)
	case cosWBUnloadStateAlreadyDone:
		stateLabel = "平台已卸货"
		stateInk = cosIndGreen(p)
	case cosWBUnloadStateFailed:
		stateLabel = "确认失败"
		stateInk = p.Destructive
		msgInk = p.Destructive
	case cosWBUnloadStateSkipped:
		stateLabel = "未自动确认"
	case cosWBUnloadStateCancelled:
		stateLabel = "已取消"
	}
	ui.Column(c).FillWidth().Shrink(0).Margin(6, 0, 0, 0).Padding(8, 10).Radius(8).
		Border(1, p.Border).Background(p.Card).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			if uc.State == cosWBUnloadStateLocating || uc.State == cosWBUnloadStateRunning {
				ui.Spinner(c).FontSize(textXs)
			}
			// 这些是 COS 卸货确认动作的状态/回执，不是源平台任务状态（与源平台“已卸货”分开）。
			ui.Text(c, "卸货确认（COS 动作）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			ui.Text(c, stateLabel).FontSize(textXs).FontWeight(600).TextColor(stateInk).Shrink(0)
		})
		if msg := strings.TrimSpace(uc.Message); msg != "" {
			ui.Text(c, msg).FontSize(textSm).LineHeight(lhSm).TextColor(msgInk).Margin(3, 0, 0, 0).Wrap()
		}
		if uc.State == cosWBUnloadStatePendingChoice && len(uc.Candidates) > 0 {
			for _, cand := range uc.Candidates {
				cand := cand
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
					ui.Text(c, cosWBUnloadCandidateDesc(cand)).FontSize(textSm).TextColor(p.Foreground).
						Grow(1).MinWidth(0).Wrap()
					if canOperate {
						lbl := "确认 " + cosWBUnloadTaskLabel(cand)
						b := mgBtn(c.Key(s.key(fmt.Sprintf("wb-unload-pick-%s-%d", msgKey, cand.TaskID))), p, btnOpt{
							V: btnOutlineSm, Sm: true, Label: lbl,
						})
						b.Shrink(0).Tooltip("确认这个任务已卸货（真实调用平台 confirm-unload，写后显示回执）")
						if b.Clicked() {
							a.cosWBUnloadPick(s, uc, cand)
						}
					}
				})
			}
			if canOperate {
				if mgBtn(c.Key(s.key("wb-unload-cancel-"+msgKey)), p, btnOpt{
					V: btnGhost, Sm: true, Label: "取消（不确认）",
				}).Shrink(0).Clicked() {
					a.cosWBUnloadCancel(s, uc)
				}
			} else {
				ui.Text(c, "只读账号：不能确认卸货（等待有写权限的人处理）").
					FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
			}
		}
	})
}
