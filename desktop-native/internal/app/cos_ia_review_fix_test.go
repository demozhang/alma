package app

import (
	"strings"
	"testing"
)

// 审阅修复守卫：R5「已核对并通知 IT」必须真实 @ 盛包数据运维（后端按 "@display_name" 识别 mention）。
func TestCosRoleHomeR5NotifyTextMentionsDataOps(t *testing.T) {
	got := cosRoleHomeR5NotifyText(cosAlertRule{Rule: "R5", Samples: []cosAlertSample{{ExternalID: "3076"}}})
	for _, want := range []string{"@盛包数据运维", "源端 WayLink", "3076"} {
		if !strings.Contains(got, want) {
			t.Fatalf("R5 通知文本缺 %q：%s", want, got)
		}
	}
	if strings.HasPrefix(strings.TrimSpace(got), "已核对") {
		t.Fatalf("R5 通知文本没有以 @ 开头，后端不会记录 mention：%s", got)
	}
}

// 只读角色（viewer/sales）在「全部任务」不应看到仍带写入口的「跟单」页签；有操作权限才显示。
func TestCosIATaskTabsByOperate(t *testing.T) {
	op := cosIATaskTabs(true)
	if len(op) != 3 || op[2].id != "follow" || op[2].label != "跟单" {
		t.Fatalf("可操作角色应看到 任务/按规则/跟单，got %+v", op)
	}
	ro := cosIATaskTabs(false)
	if len(ro) != 2 {
		t.Fatalf("只读角色只应看到 任务/按规则，got %+v", ro)
	}
	for _, tab := range ro {
		if tab.id == "follow" {
			t.Fatalf("只读角色不应看到跟单页签：%+v", ro)
		}
	}
}
