package app

// 真停止生成（2026-12-31）：先调后端取消接口（幂等，审计+记账），再取消本地读流。
// 排队消息不自动发送；已生成半截保留并标「已停止生成」，不冒充失败/完成。
import (
	"strings"
	"time"
)

func (a *App) cosWBStop(s *cosPanel) {
	wb := cosWBGet()
	if wb == nil || !wb.busy || wb.cancelRequested {
		return
	}
	client := s.client
	cancel := wb.streamCancel
	if cancel == nil {
		return
	}
	wb.cancelRequested = true
	wb.status = "正在停止…"
	turnID := strings.TrimSpace(wb.turnID)
	if client == nil || turnID == "" {
		// turn 事件还没到（极短窗口）：直接断开本地流；服务端会在断开时停止上游。
		cancel()
		return
	}
	cur, _ := client.tenantInfo()
	if cur == "" {
		cancel()
		return
	}
	go func() {
		done := make(chan struct{}, 1)
		go func() {
			_, _ = client.chatCancelTurn(cur, turnID)
			done <- struct{}{}
		}()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			// 取消接口超时也不让前端一直转：断开本地流；服务端取消请求仍在途。
		}
		cancel()
	}()
}

// cosWBStopAndSendNext 仅在 busy 且当前岗位队列非空时可用：走真 cosWBStop 停止当前 turn
// （保留已生成半截），并在本轮真正结束（busy=false）后只发送队首一条。新标志只在本机内存，
// 切岗位/会话/租户或新一轮发送时清理；普通 cosWBStop 不置位、不自动发送。
func (a *App) cosWBStopAndSendNext(s *cosPanel) {
	wb := cosWBGet()
	if wb == nil || s == nil || !wb.busy || wb.cancelRequested || wb.stopThenSend {
		return
	}
	roleKey := cosWBChatRoleKey(s)
	if len(wb.queue[roleKey]) == 0 {
		return
	}
	wb.stopThenSend, wb.stopThenSendRole = true, roleKey
	a.cosWBStop(s)
	if !wb.cancelRequested {
		// 停止没有真正启动（例如流取消器尚未就绪）：撤销标志，避免之后意外自动发；
		// 队首仍留在队列里，可重试。
		wb.stopThenSend, wb.stopThenSendRole = false, ""
		wb.attachErr = "停止未生效，当前回答仍在进行；下一条仍保留在队列中"
	}
}
