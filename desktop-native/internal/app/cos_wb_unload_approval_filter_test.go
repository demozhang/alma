package app

// 2027-01-02 用户实撞：无到站/已取消任务的贴图卸货被模型说成“已生成确认卡，请点同意”。
// 工作台已按到站任务自动确认，旧 trip.unload 审批不能再变成通用待批卡让人点批准。
import "testing"

func TestCosAIApprovalsFromRespSkipsTripUnload(t *testing.T) {
	resp := &cosAIChatResp{PendingApprovals: []cosAIApproval{
		{ID: "APV-U1", Action: "trip.unload", ActionLabel: "确认卸货", Status: "pending"},
		{ID: "APV-U2", Action: " TRIP.UNLOAD ", ActionLabel: "旧卡", Status: "pending"},
		{ID: "APV-S1", Action: "delivery.schedule", ActionLabel: "安排派车", Status: "pending"},
	}}
	got := cosAIApprovalsFromResp(resp)
	if len(got) != 1 || got[0].ID != "APV-S1" || got[0].Action != "delivery.schedule" {
		t.Fatalf("trip.unload 不应渲染为通用待批卡，其他审批要保留：%+v", got)
	}
}
