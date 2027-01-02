package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
)

// UVD-OS-04 立即发车（POST /platform/tasks/{id}/dispatch）：
// 只对源平台待发车且已配车的任务开放；owner/ops 两击确认后才写；只读账号无入口。

func TestCosOpsCanDispatchTask(t *testing.T) {
	cases := []struct {
		name                string
		status, code, plate string
		taskID              int
		want                bool
	}{
		{"待发车且已配车", "planned", "V1", "", 1, true},
		{"待发车只有车牌", "planned", "", "鲁B1", 2, true},
		{"大小写/空白归一", " Planned ", "V1", "", 3, true},
		{"待发车未配车", "planned", "", "", 4, false},
		{"已在途", "enroute", "V1", "", 5, false},
		{"已发车", "dispatched", "V1", "", 6, false},
		{"无任务 ID", "planned", "V1", "", 0, false},
	}
	for _, tc := range cases {
		if got := cosOpsCanDispatchTask(tc.status, tc.code, tc.plate, tc.taskID); got != tc.want {
			t.Errorf("%s: got=%v want=%v", tc.name, got, tc.want)
		}
	}
}

type cosDispatchWriteLog struct {
	mu     sync.Mutex
	writes []string
	body   map[string]any
}

func newCosDispatchTestServer(t *testing.T) (*httptest.Server, *cosDispatchWriteLog) {
	t.Helper()
	lg := &cosDispatchWriteLog{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/dispatch"):
			b, _ := io.ReadAll(r.Body)
			lg.mu.Lock()
			lg.writes = append(lg.writes, r.URL.Path)
			lg.body = map[string]any{}
			_ = json.Unmarshal(b, &lg.body)
			lg.mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"platform_status":200}`))
		case r.Method == http.MethodPost:
			lg.mu.Lock()
			lg.writes = append(lg.writes, r.URL.Path)
			lg.mu.Unlock()
			_, _ = w.Write([]byte(`{}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv, lg
}

func (l *cosDispatchWriteLog) WritePaths() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.writes...)
}

func TestCosOpsDispatchBoardRowTwoClickAndRoleGate(t *testing.T) {
	oldOps, oldUnmanned := cosOpsSt, cosUnmannedSt
	t.Cleanup(func() { cosOpsSt, cosUnmannedSt = oldOps, oldUnmanned })

	srv, lg := newCosDispatchTestServer(t)
	cosOpsSt = &cosOpsState{tenant: "TEN-UVD", day: "2027-01-02"}
	cosUnmannedSt = &cosUnmannedState{tenant: "TEN-UVD"}
	panel := &cosPanel{
		client: &cosClient{tenant: "TEN-UVD", role: "owner", base: srv.URL, hc: srv.Client()},
		prefix: "uvd-",
	}
	a := New()
	g := cosOpsGroup{VehicleCode: "V1", VehiclePlate: "鲁B30001T", Tasks: []cosOpsPlanRow{
		{TaskID: 278500, TaskNo: "DP-270102-001", VehicleCode: "V1", VehiclePlate: "鲁B30001T", Status: "planned",
			Origin: "甲", Dest: "乙", PlannedDepartAt: "2027-01-02T15:00:00"},
		{TaskID: 278501, TaskNo: "DP-270102-002", Status: "planned", Origin: "甲", Dest: "乙"},
		{TaskID: 278502, TaskNo: "DP-270102-003", VehicleCode: "V1", VehiclePlate: "鲁B30001T", Status: "enroute"},
	}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(620).Height(700).Children(func() {
			a.cosOpsGroupBlock(c, panel, themeLightForTest(), g)
		})
	}, 640, 720)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "立即发车") {
		t.Fatalf("已配车的待发车任务应有「立即发车」\n%s", texts)
	}
	// 未配车的待发车任务与在途任务都不渲染「立即发车」。
	for _, tc := range []struct {
		name string
		g    cosOpsGroup
	}{
		{"未配车", cosOpsGroup{Tasks: []cosOpsPlanRow{{TaskID: 278600, TaskNo: "DP-UNASSIGNED", Status: "planned"}}}},
		{"在途", cosOpsGroup{VehicleCode: "V1", VehiclePlate: "鲁B30001T", Tasks: []cosOpsPlanRow{{TaskID: 278601, TaskNo: "DP-ENROUTE", VehicleCode: "V1", Status: "enroute"}}}},
	} {
		ng := tc.g
		nt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(620).Height(400).Children(func() {
				a.cosOpsGroupBlock(c, panel, themeLightForTest(), ng)
			})
		}, 640, 420)
		nt.Frame()
		if strings.Contains(strings.Join(nt.Texts(), "\n"), "立即发车") {
			t.Fatalf("%s 任务不应有「立即发车」入口", tc.name)
		}
	}
	if err := tt.Click("立即发车"); err != nil {
		t.Fatalf("点立即发车失败：%v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"确认现在让 DP-270102-001 发车吗？", "确认发车", "先不发车"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("确认块缺 %q\n%s", want, texts)
		}
	}
	if got := lg.WritePaths(); len(got) != 0 {
		t.Fatalf("第一次点击只展开确认，不应写：%v", got)
	}
	if err := tt.Click("先不发车"); err != nil {
		t.Fatalf("点先不发车失败：%v", err)
	}
	tt.Frame()
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "确认现在让 DP-270102-001 发车吗？") {
		t.Fatal("点先不发车后应关闭确认块")
	}
	if got := lg.WritePaths(); len(got) != 0 {
		t.Fatalf("取消不应写：%v", got)
	}

	// 再点一次并确认 → 恰好一次 dispatch 写。
	if err := tt.Click("立即发车"); err != nil {
		t.Fatalf("二次点立即发车失败：%v", err)
	}
	tt.Frame()
	if err := tt.Click("确认发车"); err != nil {
		t.Fatalf("点确认发车失败：%v", err)
	}
	tt.Frame()
	cosWaitFor(t, "dispatch 写入完成", func() bool {
		return len(lg.WritePaths()) == 1 && cosOpsGet().dispatchBusy == 0
	})
	got := lg.WritePaths()
	if got[0] != "/v1/tenants/TEN-UVD/platform/tasks/278500/dispatch" {
		t.Fatalf("写口路径不对：%s", got[0])
	}
	lg.mu.Lock()
	body := lg.body
	lg.mu.Unlock()
	if body["immediate"] != true {
		t.Fatalf("dispatch body immediate 应为 true：%+v", body)
	}
	st := cosOpsGet()
	if st.msg != "已下发发车：DP-270102-001" {
		t.Fatalf("成功回执不对：%q", st.msg)
	}
	if st.dispatchConfirmID != 0 || st.dispatchBusy != 0 {
		t.Fatalf("写后应清空确认态：%+v", st)
	}

	// 只读账号：没有任何写入口，只有中性说明。
	cosOpsSt = &cosOpsState{tenant: "TEN-UVD", day: "2027-01-02"}
	viewer := &cosPanel{client: &cosClient{tenant: "TEN-UVD", role: "viewer"}, prefix: "uvd-"}
	vt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(620).Height(700).Children(func() {
			a.cosOpsGroupBlock(c, viewer, themeLightForTest(), g)
		})
	}, 640, 720)
	vt.Frame()
	vtexts := strings.Join(vt.Texts(), "\n")
	for _, forbidden := range []string{"立即发车", "确认发车", "派车", "改车", "整组换车"} {
		if strings.Contains(vtexts, forbidden) {
			t.Fatalf("只读账号不应看到写入口 %q\n%s", forbidden, vtexts)
		}
	}
}

func TestCosOpsDispatchSuggestionAction(t *testing.T) {
	oldOps, oldAlerts, oldUnmanned := cosOpsSt, cosOpsAlertsSt, cosUnmannedSt
	t.Cleanup(func() { cosOpsSt, cosOpsAlertsSt, cosUnmannedSt = oldOps, oldAlerts, oldUnmanned })

	srv, lg := newCosDispatchTestServer(t)
	d := cosReplaceTestAlerts()
	cosOpsAlertsSt = &cosOpsAlertsState{tenant: "TEN-UVD", data: d}
	cosOpsSt = &cosOpsState{tenant: "TEN-UVD", day: "2027-01-01"}
	cosUnmannedSt = &cosUnmannedState{tenant: "TEN-UVD"}
	panel := &cosPanel{
		client: &cosClient{tenant: "TEN-UVD", role: "owner", base: srv.URL, hc: srv.Client()},
		prefix: "uvd-",
	}
	a := New()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(640).Height(700).Children(func() {
			a.cosOpsReplaceSection(c, panel, themeLightForTest())
		})
	}, 660, 720)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "立即发车") {
		t.Fatalf("延误建议卡应提供「立即发车」\n%s", texts)
	}
	if err := tt.Click("立即发车"); err != nil {
		t.Fatalf("点立即发车失败：%v", err)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "确认现在让 DP-200 发车吗？") {
		t.Fatal("建议卡内应展开确认块")
	}
	if got := lg.WritePaths(); len(got) != 0 {
		t.Fatalf("确认前不应写：%v", got)
	}
	if err := tt.Click("确认发车"); err != nil {
		t.Fatalf("点确认发车失败：%v", err)
	}
	tt.Frame()
	cosWaitFor(t, "建议卡 dispatch 写入完成", func() bool {
		return len(lg.WritePaths()) == 1
	})
	if got := lg.WritePaths(); got[0] != "/v1/tenants/TEN-UVD/platform/tasks/278499/dispatch" {
		t.Fatalf("写口路径不对：%s", got[0])
	}
}
