package app

import (
	"os"
	"strings"
	"testing"
)

// 收口守卫：顶栏/工作台/审批菜单不再保留旧控制台外跳；邀请链接暂保留为唯一公开落地页。
func TestCosCutoverNoConsoleEntry(t *testing.T) {
	for _, fn := range []string{"cos_sections.go", "cos_workbench.go", "cos_appr22.go", "menus_app.go", "cos_base_wasm.go", "cos_base_native.go", "cos_my_2fa.go"} {
		b, err := os.ReadFile(fn)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		for _, bad := range []string{"OpenCosConsole", "去控制台", `ui.Button(c, "控制台")`, "打开完整控制台", "/console/slack.html"} {
			if strings.Contains(s, bad) {
				t.Errorf("%s still contains console entry %q", fn, bad)
			}
		}
	}
	b, err := os.ReadFile("cos_members_write.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "/console/invite.html?token=") {
		t.Error("invite accept URL should stay as sole public landing until replaced")
	}
}
