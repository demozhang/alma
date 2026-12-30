package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosResourcePoolClient(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"execution_resources":1,"in_progress":2,"queued":1,"closed":3,"released_today":1,"reattached_today":1,`+
			`"released_reattach_today":2,"top_business_line":{"ring":"F-06","label":"拣配/发货/改期","open":3},`+
			`"business_lines":[{"ring":"F-06","label":"拣配/发货/改期","open":3}],`+
			`"resources":[{"resource_id":"RP-X-FLOW","resource_key":"flow-control","name":"流程控制执行器","kind":"flow_control","business_line":"订单履约","executors":1,"note":"P0 单进程流程控制；池化调度后置（D-09 待拍）"}],`+
			`"scheduling_logs_total":0,"note":"P0 单进程流程控制（执行资源数=1）；池化调度与调度日志后置（D-09 待拍），不展示假的执行者形象。"}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	c.tenant = "TEN-RP"
	d, err := c.cosResourcePool()
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if gotPath != "/v1/tenants/TEN-RP/resource-pool" {
		t.Fatalf("path = %q", gotPath)
	}
	if d.ExecutionResources != 1 || d.InProgress != 2 || d.Queued != 1 || d.ReleasedReattachToday != 2 {
		t.Fatalf("summary = %+v", d)
	}
	if d.TopBusinessLine == nil || d.TopBusinessLine.Ring != "F-06" || d.TopBusinessLine.Open != 3 {
		t.Fatalf("top = %+v", d.TopBusinessLine)
	}
	if len(d.Resources) != 1 || d.Resources[0].ResourceID != "RP-X-FLOW" || d.SchedulingLogsTotal != 0 {
		t.Fatalf("resources = %+v", d.Resources)
	}
}

func TestCosResourcePoolSummaryText(t *testing.T) {
	rp := &cosResourcePoolSummary{
		ExecutionResources: 1, InProgress: 2, Queued: 1, ReleasedReattachToday: 2,
		TopBusinessLine: &cosResourcePoolLine{Ring: "F-06", Label: "拣配/发货/改期", Open: 3},
	}
	txt := cosResourcePoolSummaryText(rp)
	for _, want := range []string{
		"执行资源 1", "在办 2", "排队 1", "今日释放/重挂 2", "F-06 拣配/发货/改期（3 单）", "D-09",
	} {
		if !strings.Contains(txt, want) {
			t.Errorf("summary text missing %q: %s", want, txt)
		}
	}
	if strings.Contains(txt, "在线") || strings.Contains(strings.ToLower(txt), "bot") {
		t.Errorf("summary must not mention online bots: %s", txt)
	}
	if cosResourcePoolSummaryText(nil) != "" {
		t.Errorf("nil summary should be empty")
	}
}

func TestCosRoleHomeTeamTabShowsResourcePool(t *testing.T) {
	c := cosRoleHomeTestClient("ops", "运营经理", "USR-OPS")
	panel := cosRoleHomeTestPanel(c)
	old := cosResourcePoolSt
	cosResourcePoolSt = &cosResourcePoolState{tenant: "TEN-X", data: &cosResourcePoolSummary{
		ExecutionResources: 1, InProgress: 2, Queued: 1, Closed: 3,
		ReleasedToday: 1, ReattachedToday: 1, ReleasedReattachToday: 2,
		TopBusinessLine: &cosResourcePoolLine{Ring: "F-06", Label: "拣配/发货/改期", Open: 3},
		BusinessLines:   []cosResourcePoolLine{{Ring: "F-06", Label: "拣配/发货/改期", Open: 3}},
		Resources: []cosResourcePoolResource{{
			ResourceID: "RP-X-FLOW", Name: "流程控制执行器", BusinessLine: "订单履约", Executors: 1,
			Note: "P0 单进程流程控制；池化调度后置（D-09 待拍）",
		}},
		SchedulingLogsTotal: 0,
		Note:                "P0 单进程流程控制（执行资源数=1）；池化调度与调度日志后置（D-09 待拍），不展示假的执行者形象。",
	}}
	t.Cleanup(func() { cosResourcePoolSt = old })
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(1300).Height(900).Children(func() {
			a.cosRoleHomeTeamTab(ctx, panel, themeLightForTest(), cosBoardInstance{ID: "W-1"}, cosAlertRule{})
		})
	}, 1320, 920)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"资源池状态", "执行资源数", "在办", "排队", "今日释放·重挂", "业务线占用最多",
		"F-06", "拣配/发货/改期", "流程控制执行器", "RP-X-FLOW", "D-09",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("资源池卡缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "在线") || strings.Contains(strings.ToLower(texts), "bot") {
		t.Errorf("团队 tab 不应出现在线/bot 字样\n%s", texts)
	}
}
