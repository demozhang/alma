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
