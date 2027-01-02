package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 创始人 2027-01-02 截图（排车 / 派车 · 今日排班候选车）：
// 一车一行小字挤在一起看不清 → 改成「一车一卡」：车牌（13/600）+ VIN + 状态/电量/距离/在场/冲突/当前车
// 用胶囊与指标展示，操作统一 mgBtn（选它 / 确认派车 / 换一台 / 取消 / 带理由强制改派）。
// 本测试同时守住交互：点「选它」只进确认态不发写；「换一台」退回列表。
func TestCosOpsPickerCandCards(t *testing.T) {
	old := cosOpsSt
	t.Cleanup(func() { cosOpsSt = old })
	b35, b8, d03 := 35.0, 8.0, 0.3
	cosOpsSt = &cosOpsState{
		tenant: "TEN-X", pickTaskID: 31, pickTaskNo: "DP-270102-031-3", pickCur: "X60233",
		cands: []cosOpsCandidate{
			{VIN: "LHTCA2B36SA6AA028", PlateNo: "X60282", VehicleStatus: "online", BatteryPct: &b35, DistanceKM: &d03, OnSite: true},
			{VIN: "LHTDA4B47SYAFA026", PlateNo: "X6S5925", VehicleStatus: "offline", BatteryPct: &b8, ConflictWith: "DP-270102-010-1"},
		},
	}
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}, prefix: "cosm-"}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(560).Height(700).Children(func() {
			(&App{}).cosOpsPickerBlock(c, panel, themeLightForTest())
		})
	}, 580, 720)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, w := range []string{
		"给 DP-270102-031-3 派车/改车（当前：X60233）", "候选车 2 台",
		"X60282", "在线", "电量 35%", "距 0.3km", "在场",
		"X6S5925", "离线", "电量 8%", "冲突",
		"选它", "取消",
	} {
		if !strings.Contains(texts, w) {
			t.Fatalf("候选车卡缺 %q\n--- texts ---\n%s", w, texts)
		}
	}
	if err := tt.Click("选它"); err != nil {
		t.Fatalf("点选它失败：%v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, w := range []string{"确认把 DP-270102-031-3 派给 X60282（LHTCA2B36SA6AA028）？", "确认派车", "换一台"} {
		if !strings.Contains(texts, w) {
			t.Fatalf("确认态缺 %q\n--- texts ---\n%s", w, texts)
		}
	}
	if cosOpsSt.pickCand == nil || cosOpsSt.pickCand.PlateNo != "X60282" {
		t.Fatalf("pickCand 不对：%+v", cosOpsSt.pickCand)
	}
	if cosOpsSt.pickBusy {
		t.Fatal("点选它只应进确认态，不应触发写请求")
	}
	if err := tt.Click("换一台"); err != nil {
		t.Fatalf("点换一台失败：%v", err)
	}
	tt.Frame()
	if cosOpsSt.pickCand != nil {
		t.Fatal("换一台后应回到候选列表")
	}
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "候选车 2 台") {
		t.Fatalf("换一台后未回到列表\n%s", texts)
	}
}
