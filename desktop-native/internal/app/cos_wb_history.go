package app

// 工作台输入框的 ↑/↓ 历史回填（Orca sent-prompt history 的本地版）：
//   - 每个「租户 + 账号 + 岗位 + 会话」一个历史盒，Up 从空框/刚回填的框取最近发过的问题，再 Up 更早，
//     Down 往新的走并回到空框；只在首行/末行接管，不抢多行编辑方向键（复用 inputHistory）。
//   - 只记真实发出的提问文本（不含图片/附件/系统补充）；连续重复折叠。

// wbHistory 工作台输入框的历史；存储走既有 prefs（测试用 ALMA_NATIVE_PREFS 隔离）。
var wbHistory = &inputHistory{pref: "cos.workbench.history.byBox"}

// cosWBHistoryBoxKey 历史盒键：与草稿/线程同一「租户|账号|岗位|会话」口径。
func cosWBHistoryBoxKey(s *cosPanel, roleKey, sessionID string) string {
	tenant, user := "", ""
	if s != nil && s.client != nil {
		tenant, _ = s.client.tenantInfo()
		uid, email, _, _, _ := s.client.myIdentity()
		user = cosWBThreadsAccount(uid, email)
	}
	return cosWBThreadKey(tenant, user, roleKey, cosWBThreadsThreadKeyForSession(sessionID))
}
