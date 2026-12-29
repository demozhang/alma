package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosApprDateMatch(t *testing.T) {
	ap := cosApproval{RequestedAt: "2026-12-28T09:30:00Z"}
	cases := []struct {
		from, to string
		want     bool
	}{
		{"", "", true},
		{"2026-12-28", "2026-12-28", true},
		{"2026-12-27", "2026-12-29", true},
		{"2026-12-29", "", false},
		{"", "2026-12-27", false},
	}
	for _, c := range cases {
		if got := cosApprDateMatch(ap, c.from, c.to); got != c.want {
			t.Errorf("cosApprDateMatch(%q,%q) = %v, want %v", c.from, c.to, got, c.want)
		}
	}
	// 无 RequestedAt：只能被「不限」匹配，不该被有界区间匹配
	ap2 := cosApproval{}
	if cosApprDateMatch(ap2, "", "") != true || cosApprDateMatch(ap2, "2026-12-01", "2026-12-31") != false {
		t.Errorf("empty RequestedAt should fail bounded range")
	}
}

// TestCosApprovalsDateFilterRender 审批分区日期本地过滤渲染守卫：日期条 + 如实标注；
// 主文案无英文残留；筛选生效断言（日期范围内只剩一张）。
func TestCosApprovalsDateFilterRender(t *testing.T) {
	old := cosapprUISt
	st := &cosapprUIState{
		expanded: map[string]bool{}, reasons: map[string]*string{}, tab: "pending",
		dates: cosListFilterState{DatePreset: cosDatePresetYesterday, DateFrom: "2026-12-28", DateTo: "2026-12-28"},
	}
	cosapprUISt = st
	t.Cleanup(func() { cosapprUISt = old })
	cosListTextPrev = map[*string]string{}
	// 两张待批：一张 12-28 提出（在范围内），一张 12-27（范围外）
	a := &App{}
	panelState := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}, prefix: "cosm-", approvals: []cosApproval{
		{ID: "APV-1", Action: "platform.group_swap", Status: "pending", RequestedAt: "2026-12-28T01:00:00Z"},
		{ID: "APV-2", Action: "shengbao.purge_objects", Status: "pending", RequestedAt: "2026-12-27T01:00:00Z"},
	}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(1600).Children(func() {
			a.cosApprovalsContent(c, panelState, themeLightForTest())
		})
	}, 1120, 1620)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "approvals date filter", texts, []string{
		"日期", "昨天", "今天", "自定义",
		"审批接口没有日期参数——日期筛选仅对已拉取的列表本地过滤（关键词同理）。",
	})
	cosBatch2NoLeak(t, "approvals date filter", texts, []string{
		"RequestedAt", "date_from", "date_to", "YYYY-MM-DD", "{", "}",
	})
	// 12-28 那张（整组换车）显示、12-27 那张（清理待审批）被本地过滤
	if !strings.Contains(texts, "整组换车") || strings.Contains(texts, "清理待审批") {
		t.Fatalf("local date filter broken:\n%s", texts)
	}
}
