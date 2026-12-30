package app

import (
	"os"
	"strings"
	"testing"
)

// 左最外的「工作台/设置」rail 已删除：模块都在右栏、设置入口保留在顶栏；
// sbSimpleCard 直接画岗位 Agent 侧栏，不再包一层 rail。
func TestCosWorkbenchHasNoLeftAppRail(t *testing.T) {
	sb, err := os.ReadFile("sidebar.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(sb), "cosSidebarWithWorkbenchRail") {
		t.Errorf("sidebar.go 仍在包左 rail；应直接 sidebarBody()")
	}
	if !strings.Contains(string(sb), "\t\tsidebarBody()\n") {
		t.Errorf("sidebar.go 应直接渲染 sidebarBody()")
	}
	if _, err := os.Stat("cos_wb_rail.go"); !os.IsNotExist(err) {
		t.Errorf("cos_wb_rail.go 应已删除（左 rail 不再使用）")
	}
	sec, err := os.ReadFile("cos_sections.go")
	if err != nil {
		t.Fatal(err)
	}
	// 设置入口留在顶栏（cosMainShell 的右上角刷新/设置/退出组）。
	if !strings.Contains(string(sec), `cosTopGhostButton(c, s.key("settings"), "设置"`) {
		t.Errorf("顶栏「设置」入口不应丢失")
	}
}
