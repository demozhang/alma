package app

// 工作台待发草稿与发送长度预检（2026-12-31 Orca 第二轮第 1 批）：
//   - 草稿（输入文本/图片/附件/@待发/通知引用/附件错误）按「岗位 + 会话」隔离；
//     切岗位、切本地/来源会话只做“存当前、载目标”，不再把 A 岗位的草稿、图片、待发 @ 带到 B 岗位。
//   - 内存草稿池按「租户 + 账号 + 岗位 + 会话」隔离；文字/通知引用/待发 @ 另由
//     cos_wb_draft_store.go 落盘（图片/附件不落盘，恢复时如实提示），跨重启可恢复。
//   - 发送前按后端 ChatIn.question 的 2000 字上限预检；含引用通知/系统补充后的最终问句也校验，避免发出去才 422。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
)

// cosWBQuestionWarnRunes 输入接近上限的提示阈值（仍可发送）。
const cosWBQuestionWarnRunes = 1800

// cosWBDraft 是待发态快照。存取时对切片/指针做浅拷贝，避免和运行时状态共享底层数组。
type cosWBDraft struct {
	Input           string
	Images          []string
	ImageNames      []string
	ImageThumbs     []ui.ImageSource
	ImagePurpose    string
	Attachments     []cosWBPendingAttachment
	PendingMentions []cosWBMentionMember
	Notice          *cosWBChatQuote
	AttachErr       string
	// DroppedAttached 表示从本机草稿恢复时，原草稿带过图片/附件但未随草稿落盘，
	// 需要提示用户重新添加（只在从落盘草稿载入时置位）。
	DroppedAttached bool
}

func cosWBDraftScopeKey(roleKey, sessionID string) string {
	return strings.TrimSpace(roleKey) + "\x00" + strings.TrimSpace(sessionID)
}

func cosWBCloneQuote(q *cosWBChatQuote) *cosWBChatQuote {
	if q == nil {
		return nil
	}
	c := *q
	return &c
}

func cosWBDraftCapture(wb *cosWBState) cosWBDraft {
	d := cosWBDraft{
		Input:        wb.input,
		ImagePurpose: wb.imagePurpose,
		AttachErr:    wb.attachErr,
		Notice:       cosWBCloneQuote(wb.notice),
	}
	if len(wb.images) > 0 {
		d.Images = append([]string(nil), wb.images...)
	}
	if len(wb.imageNames) > 0 {
		d.ImageNames = append([]string(nil), wb.imageNames...)
	}
	if len(wb.imageThumbs) > 0 {
		d.ImageThumbs = append([]ui.ImageSource(nil), wb.imageThumbs...)
	}
	if len(wb.attachments) > 0 {
		d.Attachments = append([]cosWBPendingAttachment(nil), wb.attachments...)
	}
	if len(wb.pendingMentions) > 0 {
		d.PendingMentions = append([]cosWBMentionMember(nil), wb.pendingMentions...)
	}
	return d
}

// empty 判断草稿是否没有任何需要恢复的内容（只有空白输入不算草稿）。
func (d cosWBDraft) empty() bool {
	return strings.TrimSpace(d.Input) == "" && len(d.Images) == 0 && len(d.Attachments) == 0 &&
		len(d.PendingMentions) == 0 && d.Notice == nil && strings.TrimSpace(d.AttachErr) == ""
}

func cosWBDraftClearFields(wb *cosWBState) {
	wb.input = ""
	wb.images, wb.imageNames, wb.imageThumbs = nil, nil, nil
	wb.imagePurpose = ""
	wb.attachments = nil
	wb.pendingMentions = nil
	wb.notice = nil
	wb.attachErr = ""
	wb.draftLostAttach = false
}

// cosWBDraftStore 把当前待发态存入「岗位 + 会话」草稿槽；没有草稿内容时删掉旧槽。
func cosWBDraftStore(wb *cosWBState, roleKey, sessionID string) {
	if wb == nil {
		return
	}
	d := cosWBDraftCapture(wb)
	key := cosWBDraftScopeKey(roleKey, sessionID)
	if d.empty() {
		if wb.drafts != nil {
			delete(wb.drafts, key)
		}
		return
	}
	if wb.drafts == nil {
		wb.drafts = map[string]cosWBDraft{}
	}
	wb.drafts[key] = d
}

// cosWBDraftRestore 载入「岗位 + 会话」草稿；没有草稿则清空全部待发态，
// 不让上一岗位/会话的残留继续留在输入区。调用前应已把旧草稿 store 到旧 key。
func cosWBDraftRestore(wb *cosWBState, roleKey, sessionID string) {
	if wb == nil {
		return
	}
	cosWBDraftClearFields(wb)
	if wb.drafts == nil {
		return
	}
	d, ok := wb.drafts[cosWBDraftScopeKey(roleKey, sessionID)]
	if !ok {
		return
	}
	wb.input = d.Input
	wb.imagePurpose = cosWBNormalizeImageChoice(d.ImagePurpose)
	wb.attachErr = d.AttachErr
	wb.notice = cosWBCloneQuote(d.Notice)
	if len(d.Images) > 0 {
		wb.images = append([]string(nil), d.Images...)
	}
	if len(d.ImageNames) > 0 {
		wb.imageNames = append([]string(nil), d.ImageNames...)
	}
	if len(d.ImageThumbs) > 0 {
		wb.imageThumbs = append([]ui.ImageSource(nil), d.ImageThumbs...)
	}
	if len(d.Attachments) > 0 {
		wb.attachments = append([]cosWBPendingAttachment(nil), d.Attachments...)
	}
	if len(d.PendingMentions) > 0 {
		wb.pendingMentions = append([]cosWBMentionMember(nil), d.PendingMentions...)
	}
	wb.draftLostAttach = d.DroppedAttached
}

// cosWBQuestionRunes 与后端 ChatIn.question 一致，按 Unicode 字符（rune）计数。
func cosWBQuestionRunes(text string) int {
	return len([]rune(strings.TrimSpace(text)))
}

// cosWBQuestionLimitError 发送前长度预检：原文本身和最终问句（含引用通知/系统补充）都不能超过 2000 字。
// 返回空字符串表示通过；传入 quote 让重试/队列在改动状态前先校验（不静默丢消息）。
func cosWBQuestionLimitError(s *cosPanel, text string, quote *cosWBChatQuote) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	if n := cosWBQuestionRunes(text); n > cosWBQuestionMaxRunes {
		return fmt.Sprintf("问题最多 %d 字，当前 %d 字；请拆短后再发，长文可改用 PDF/Excel 附件", cosWBQuestionMaxRunes, n)
	}
	effQuote := quote
	if effQuote != nil && effQuote.RoleKey != "" && effQuote.RoleKey != cosWBChatRoleKey(s) {
		effQuote = nil
	}
	question := cosWBQuestionWithQuote(cosDataAskAugment(text), effQuote)
	if n := len([]rune(question)); n > cosWBQuestionMaxRunes {
		return fmt.Sprintf("问题加上引用/系统补充后共 %d 字，超过上限 %d 字；请缩短后再发", n, cosWBQuestionMaxRunes)
	}
	return ""
}

// cosWBSendLimitError 按当前待发通知引用校验即将发送的问题。
func cosWBSendLimitError(s *cosPanel, wb *cosWBState, text string) string {
	if wb == nil {
		return ""
	}
	return cosWBQuestionLimitError(s, text, wb.notice)
}
