package app

import "testing"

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
