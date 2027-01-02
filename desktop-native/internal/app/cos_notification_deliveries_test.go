package app

// 通知投递账 P0「投递记录」折叠测试（cos_notification_deliveries.go）：
// 展开才拉后端（GET /v1/tenants/{t}/notifications/{id}/deliveries）、真实行中文人话、
// 空态直说「暂无投递记录」、404 如实报错、没有 notification_id 不出折叠。

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
)

func cosDeliveriesTestSetup(t *testing.T, items []cosMention, handler http.HandlerFunc) (*cosPanel, *httptest.Server) {
	t.Helper()
	oldR, oldM, oldT, oldA, oldD := cosReadsSt, cosmentionsSt, cosMessageTodosSt, cosapprUISt, cosDeliverySt
	t.Cleanup(func() {
		cosReadsSt, cosmentionsSt, cosMessageTodosSt, cosapprUISt, cosDeliverySt = oldR, oldM, oldT, oldA, oldD
	})
	cosReadsSt = &cosReadsStore{path: filepath.Join(t.TempDir(), "reads.json"), reads: map[string][]string{}}
	cosmentionsSt = &cosmentionsState{tenant: "TEN-X", data: &cosMentionsResp{Items: items, Count: len(items)}}
	cosMessageTodosSt = &cosMessageTodosState{tenant: "TEN-X", data: &cosMessageTodosResp{Items: nil, Count: 0}}
	cosapprUISt = &cosapprUIState{expanded: map[string]bool{}, reasons: map[string]*string{}}
	cosDeliverySt = &cosDeliveryState{open: map[string]bool{}, byID: map[string]*cosDeliveryEntry{}, fetching: map[string]bool{}}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c := cosRoleHomeTestClient("ops", "运营经理", "USR-OPS")
	c.tenant = "TEN-X"
	c.base = srv.URL
	c.hc = srv.Client()
	panel := cosRoleHomeTestPanel(c)
	panel.section = cosSecInbox
	return panel, srv
}

func cosDeliveriesRender(a *App, panel *cosPanel) *ui.Tester {
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Height(800).Children(func() {
			a.cosmentionsContent(c, panel, themeLightForTest())
		})
	}, 920, 820)
	tt.Frame()
	return tt
}

func TestCosMentionDeliveriesFoldLoadsRowsAndHidesWhenCollapsed(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	panel, _ := cosDeliveriesTestSetup(t,
		[]cosMention{{ID: "M1", Sender: "张三", Channel: "ops", CreatedAt: "2026-12-31T00:00:00Z",
			Text: "看下这单", NotificationID: "NTF-1"}},
		func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			calls = append(calls, r.Method+" "+r.URL.Path)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"notification_id":"NTF-1","count":2,"items":[
				{"id":"NDL-1","channel":"workbench","status":"delivered","reason":"","delivered_at":"2026-12-31T01:00:00Z"},
				{"id":"NDL-2","channel":"notify","status":"skipped","reason":"priority_not_l2","delivered_at":"2026-12-31T01:00:00Z"}]}`)
		})
	a := &App{}
	tt := cosDeliveriesRender(a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "投递记录") {
		t.Fatalf("有 notification_id 应显示投递记录折叠\n%s", texts)
	}
	if strings.Contains(texts, "工作台 · 已送达") {
		t.Fatalf("折叠未展开时不应显示投递行\n%s", texts)
	}
	mu.Lock()
	before := len(calls)
	mu.Unlock()
	if before != 0 {
		t.Fatalf("未展开不应拉取投递记录，实际调用 %v", calls)
	}
	if err := tt.Click("投递记录"); err != nil {
		t.Fatalf("点投递记录失败：%v", err)
	}
	cosWaitFor(t, "投递记录数据", func() bool {
		e := cosDeliveryGetState().byID["NTF-1"]
		return e != nil && !e.loading && (e.data != nil || e.err != "")
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"收起投递记录",
		"工作台 · 已送达",
		"弹窗提醒 · 已跳过 · 非 L2 打断级，仅留痕不打扰",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("展开后应显示 %q\n%s", want, texts)
		}
	}
	mu.Lock()
	gotCalls := append([]string(nil), calls...)
	mu.Unlock()
	if len(gotCalls) != 1 || gotCalls[0] != "GET /v1/tenants/TEN-X/notifications/NTF-1/deliveries" {
		t.Fatalf("投递记录请求 = %v", gotCalls)
	}
	if err := tt.Click("收起投递记录"); err != nil {
		t.Fatalf("收起失败：%v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "工作台 · 已送达") {
		t.Errorf("收起后不应再显示投递行\n%s", texts)
	}
	if !strings.Contains(texts, "投递记录") {
		t.Errorf("收起后应仍可再次展开\n%s", texts)
	}
}

func TestCosMentionDeliveriesEmptyAndErrorStates(t *testing.T) {
	panel, _ := cosDeliveriesTestSetup(t,
		[]cosMention{{ID: "M2", Sender: "李四", Channel: "ops", CreatedAt: "2026-12-31T00:00:00Z",
			Text: "空投递", NotificationID: "NTF-EMPTY"}},
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"notification_id":"NTF-EMPTY","items":[],"count":0}`)
		})
	tt := cosDeliveriesRender(&App{}, panel)
	if err := tt.Click("投递记录"); err != nil {
		t.Fatalf("点投递记录失败：%v", err)
	}
	cosWaitFor(t, "空投递记录", func() bool {
		e := cosDeliveryGetState().byID["NTF-EMPTY"]
		return e != nil && !e.loading && e.data != nil
	})
	tt.Frame()
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "暂无投递记录") {
		t.Errorf("空投递应直说暂无投递记录\n%s", texts)
	}

	// 404：如实报错（不吞、不编空态）
	panel2, _ := cosDeliveriesTestSetup(t,
		[]cosMention{{ID: "M3", Sender: "王五", Channel: "ops", CreatedAt: "2026-12-31T00:00:00Z",
			Text: "别人的通知", NotificationID: "NTF-404"}},
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(404)
			fmt.Fprint(w, `{"code":"NOTIFICATION_NOT_FOUND","detail":"通知不存在或不属于当前账号。"}`)
		})
	tt2 := cosDeliveriesRender(&App{}, panel2)
	if err := tt2.Click("投递记录"); err != nil {
		t.Fatalf("点投递记录失败：%v", err)
	}
	cosWaitFor(t, "404 错误", func() bool {
		e := cosDeliveryGetState().byID["NTF-404"]
		return e != nil && !e.loading && e.err != ""
	})
	tt2.Frame()
	texts := strings.Join(tt2.Texts(), "\n")
	if !strings.Contains(texts, "通知不存在或不属于当前账号") {
		t.Errorf("404 应显示中文人话错误\n%s", texts)
	}
	if strings.Contains(texts, "暂无投递记录") {
		t.Errorf("出错不能伪装成空投递\n%s", texts)
	}
}

func TestCosMentionWithoutNotificationIDHasNoDeliveriesFold(t *testing.T) {
	panel, _ := cosDeliveriesTestSetup(t,
		[]cosMention{{ID: "M4", Sender: "赵六", Channel: "ops", CreatedAt: "2026-12-31T00:00:00Z",
			Text: "历史提及，没有投递账"}},
		func(w http.ResponseWriter, r *http.Request) {
			t.Errorf("没有 notification_id 不应发起请求：%s", r.URL.Path)
		})
	tt := cosDeliveriesRender(&App{}, panel)
	if texts := strings.Join(tt.Texts(), "\n"); strings.Contains(texts, "投递记录") {
		t.Errorf("没有 notification_id 不应显示投递记录折叠\n%s", texts)
	}
}
