package app

// 主动巡检详情守卫：actions 分派（GET 跳转 / POST 两步确认）、计数行、manual_alerts
// 文本、草稿状态词、run JSON 解码（按 curl 实测形状）。

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCosInboxActionKind(t *testing.T) {
	cases := []struct {
		act  cosInboxAction
		want string
	}{
		// 实测 learning 桶 actions：{"label":"去学习中心","method":"GET","url":"/admin/learning"}
		{cosInboxAction{Label: "去学习中心", Method: "GET", URL: "/admin/learning"}, "jump"},
		{cosInboxAction{Label: "验收", Method: "POST", Endpoint: "/v1/x/accept"}, "write"},
		{cosInboxAction{Label: "验收", Method: "post", Endpoint: "/x"}, "write"},
		{cosInboxAction{Label: "空", Method: "GET"}, ""},                    // 没 url 不渲染
		{cosInboxAction{Label: "空", Method: "POST"}, ""},                   // 没 endpoint 不渲染
		{cosInboxAction{Label: "x", Method: "DELETE", Endpoint: "/x"}, ""}, // 只认 GET/POST
	}
	for _, tc := range cases {
		if got := cosInboxActionKind(tc.act); got != tc.want {
			t.Fatalf("kind(%+v)=%q want %q", tc.act, got, tc.want)
		}
	}
}

func TestCosProCountLine(t *testing.T) {
	s := cosProactiveSummary{Alerts: 15, Drafted: 9, Existing: 2, Cooldown: 1, Skipped: 3}
	got := cosProCountLine(s)
	for _, want := range []string{"告警 15", "换车草稿 9", "已存在 2 张", "冷却 1", "跳过 3"} {
		if !strings.Contains(got, want) {
			t.Fatalf("count line 缺 %q：%s", want, got)
		}
	}
	// 冷却 0 不写
	s2 := cosProactiveSummary{Alerts: 1, Drafted: 0, Existing: 0, Cooldown: 0, Skipped: 0}
	if strings.Contains(cosProCountLine(s2), "冷却") {
		t.Fatal("冷却 0 不该写")
	}
}

func TestCosProAlertText(t *testing.T) {
	if got := cosProAlertText(json.RawMessage(`{"kind":"vehicle_mismatch","text":"任务 T1 车不一致"}`)); got != "任务 T1 车不一致" {
		t.Fatalf("有 text 用 text：%q", got)
	}
	got := cosProAlertText(json.RawMessage(`{"kind":"weird","x":1}`))
	if !strings.Contains(got, "weird") {
		t.Fatalf("没 text 用原文：%q", got)
	}
	long := `"` + strings.Repeat("字", 200) + `"`
	if r := []rune(cosProAlertText(json.RawMessage(long))); len(r) > 122 {
		t.Fatalf("应截断：%d", len(r))
	}
}

func TestCosProDraftStatusLabel(t *testing.T) {
	cases := map[string]string{"pending": "待批", "approved": "已批", "rejected": "已驳", "expired": "已过期", "": "—", "weird": "weird"}
	for in, want := range cases {
		if got := cosProDraftStatusLabel(in); got != want {
			t.Fatalf("label(%q)=%q want %q", in, got, want)
		}
	}
}

func TestCosProactiveRunDecode(t *testing.T) {
	// 按 curl 实测（curl /agent/proactive/runs/PRA-F89C…）形状精简
	raw := `{"run":{"id":"PRA-F89C","trigger":"scheduler","goal":"g","day":"2026-12-27","status":"ok","duration_ms":1234,
		"summary":{"status":"ok","day":"2026-12-27","alerts":15,"drafted":9,"existing":2,"cooldown":1,"skipped":3,
		"drafts":[{"approval_id":"APV-D0B","status":"pending","old_vehicle":"V1","new_vehicle":"V2","old_plate":"鲁B20130T","new_plate":"鲁B20109T","task_count":1,"reason":"low_battery","existing":false,"candidate_rank":17}],
		"manual_alerts":[]}}}`
	var out struct {
		Run *cosProactiveRun `json:"run"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out.Run == nil {
		t.Fatalf("decode err=%v", err)
	}
	run := out.Run
	if run.ID != "PRA-F89C" || run.Summary.Alerts != 15 || run.Summary.Drafted != 9 || run.Summary.Existing != 2 {
		t.Fatalf("字段没解对：%+v", run.Summary)
	}
	if len(run.Summary.Drafts) != 1 || run.Summary.Drafts[0].ApprovalID != "APV-D0B" || run.Summary.Drafts[0].OldPlate != "鲁B20130T" {
		t.Fatalf("drafts 没解对：%+v", run.Summary.Drafts)
	}
}

func TestCosProDraftTitle(t *testing.T) {
	// 实测 shape：有牌
	d := cosProactiveDraft{OldPlate: "鲁B20130T", NewPlate: "鲁B20109T", OldVehicle: "V1", NewVehicle: "V2"}
	if got := cosProDraftTitle(d); got != "鲁B20130T → 鲁B20109T" {
		t.Fatalf("有牌：%q", got)
	}
	// 实测 drafts[2]/[3]：plate=None → 车架号 + 车牌缺（不编车牌）
	d2 := cosProactiveDraft{OldVehicle: "LHTCA2B39SA8GA058", NewVehicle: "LHTCG2B32SY6CA002"}
	got := cosProDraftTitle(d2)
	if got != "车架号 LHTCA2B39SA8GA058 → 车架号 LHTCG2B32SY6CA002（车牌缺）" {
		t.Fatalf("无牌：%q", got)
	}
	// 单边缺牌也标「车牌缺」
	d3 := cosProactiveDraft{OldPlate: "鲁B1", NewVehicle: "V9"}
	if got := cosProDraftTitle(d3); got != "鲁B1 → 车架号 V9（车牌缺）" {
		t.Fatalf("单边缺：%q", got)
	}
	// 全空
	if got := cosProDraftTitle(cosProactiveDraft{}); got != "— → —（车牌缺）" {
		t.Fatalf("全空：%q", got)
	}
}
