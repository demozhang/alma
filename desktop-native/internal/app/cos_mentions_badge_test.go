package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestCosNavMentionsBadge 新 IA「通知归档」的未读角标：下个角色被 @ 后不打开列表也能看到。
func TestCosNavMentionsBadge(t *testing.T) {
	oldR, oldM := cosReadsSt, cosmentionsSt
	t.Cleanup(func() { cosReadsSt, cosmentionsSt = oldR, oldM })
	cosReadsSt = &cosReadsStore{reads: map[string][]string{"TEN-X": {"M1"}}}
	cosmentionsSt = &cosmentionsState{tenant: "TEN-X", data: &cosMentionsResp{Items: []cosMention{{ID: "M1"}, {ID: "M2"}}}}
	s := cosRoleHomeTestPanel(cosRoleHomeTestClient("ops", "运营经理", "USR-OPS"))
	if got := cosNavItemBadge(s, cosSecMentions); got != 1 {
		t.Fatalf("未读提及角标 = %d，want 1", got)
	}
	if got := cosNavItemBadge(s, cosSecAlerts); got != 0 {
		t.Fatalf("其它分区角标不应受影响，got %d", got)
	}
	s.client.tenant = "TEN-Y"
	if got := cosNavItemBadge(s, cosSecMentions); got != 0 {
		t.Fatalf("换租户后不得显示旧租户角标，got %d", got)
	}
}

// TestCosReadsMarkReadWorksWithoutFilePath 已读必须能在内存生效（WASM 无 $HOME、path 为空）：
// 原 markRead 在 path=="" 时早退，通知归档打开后角标永远清不掉。
func TestCosReadsMarkReadWorksWithoutFilePath(t *testing.T) {
	s := &cosReadsStore{reads: map[string][]string{}}
	s.markRead("TEN-X", []string{"M1", "M2"})
	if got := cosUnreadCount(s.readsFor("TEN-X"), []string{"M1", "M2", "M3"}); got != 1 {
		t.Fatalf("已读内存生效后未读 = %d，want 1", got)
	}
	if got := len(s.readsFor("TEN-X")); got != 2 {
		t.Fatalf("已读条数 = %d，want 2", got)
	}
}

func TestCosMentionIsAgentDigest(t *testing.T) {
	if !cosMentionIsAgentDigest(cosMention{Text: "🤖 履约值班 Agent · 待办催办 · 2026-12-30\n..."}) {
		t.Fatal("待办催办应识别为机器人值班通知")
	}
	if !cosMentionIsAgentDigest(cosMention{Text: "📌 履约值班员 · R4 签收催办日报 · 2026-12-30\n..."}) {
		t.Fatal("R4 日报应识别为机器人值班通知")
	}
	if cosMentionIsAgentDigest(cosMention{Text: "张三：这单我看一下"}) {
		t.Fatal("普通提及不应画处理入口")
	}
}

func TestCosMentionCardShowsHandlingEntryForAgentDigest(t *testing.T) {
	panel := cosRoleHomeTestPanel(cosRoleHomeTestClient("ops", "运营经理", "USR-OPS"))
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(800).Children(func() {
			a.cosMentionCard(c, panel, themeLightForTest(), cosMention{
				ID: "M9", Sender: "履约值班 Agent", Channel: "orders", CreatedAt: "2026-12-30T03:40:00Z",
				Text: "🤖 履约值班 Agent · 待办催办 · 2026-12-30\n需要你处理：\n• 单号 SO-1 · 任务：R5 缺客户名补录流程 · 当前：运营核对并补客户名 · 下一步：点「已核对并提交」\n怎么处理：打开承诺 OS →「我的工作」→「待你处理·拍板」按单号找任务",
			})
		})
	}, 1220, 820)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"去全部任务看单", "单号 SO-1", "下一步：点「已核对并提交」", "查看通知原文", "查看说明"} {
		if !strings.Contains(texts, want) {
			t.Errorf("机器人催办卡缺 %q\n%s", want, texts)
		}
	}
	// 值班摘要不再直接把整段长文铺开：原文/说明默认折叠，按需展开。
	if strings.Contains(texts, "怎么处理：打开承诺 OS") {
		t.Errorf("机器人催办卡默认不应铺开长说明：\n%s", texts)
	}
	// 处理入口收口到统一处理窗口：「处理」不再是跳到工作台，而是在当前页弹处理单。
	if _, ok := tt.Find("处理"); !ok {
		t.Errorf("机器人催办卡缺「处理」窗口入口\n%s", texts)
	}
}
