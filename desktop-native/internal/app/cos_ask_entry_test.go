package app

import "testing"

// 2026-12-30 创始人「对话彻底修复 能查系统有结果」：
// 「小诺助理 → COS 助手」/ 命令面板的 COS 助手入口也必须走 COS 数据助手（data 模式），
// 不能再打开没有 COS 台账权限的 Alma 机器人线程。
func TestCosOpenCurrentAskUsesDataDrawer(t *testing.T) {
	old := cosAskSt
	t.Cleanup(func() { cosAskSt = old })
	cosAskSt = &cosAskState{thr: map[string]string{}, pages: map[string]*cosAskPage{}, dataMsgs: map[string][]cosDataAskMsg{}}
	panel := &cosPanel{}
	panel.section = cosSecWorkbench
	(&App{}).cosOpenCurrentAskInAlma(panel)
	st := cosAskGet()
	if !st.open || st.mode != "data" || st.section != cosSecWorkbench {
		t.Fatalf("COS 助手入口未走数据助手：open=%v mode=%q section=%q", st.open, st.mode, st.section)
	}
	if st.thr[cosSecWorkbench] != "" {
		t.Fatalf("不应再创建/使用 Alma 机器人线程：thr=%q", st.thr[cosSecWorkbench])
	}
}
