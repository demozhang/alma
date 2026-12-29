package app

// 下单弹框模糊查询守卫（创始人截图：客户/商品要能模糊查询）：
// 纯函数（候选解析/副信息/联系人补全）+ 契约（URL limit=20&q=、错误分类）
// + 渲染级（输入→防抖拉取→候选出现→点击填入+自动补全空字段、无匹配/失败中文提示、
// 乱序响应丢弃）。全部 httptest，不起真网。

import (
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// ---- 纯函数 ----

func TestCosQuickPickParse(t *testing.T) {
	objs := []cosOrderObjRow{
		// 真机形状（2026-12-29 实测 local-8010 customer 对象）
		{ExternalID: "W0152", Fields: map[string]any{
			"customer_name": "武圣羊汤", "customer_code": "W0152", "region": "北京"}},
		{ExternalID: "W0152-2", Fields: map[string]any{
			"customer_name": "武圣羊汤", "customer_code": "W0152"}}, // 同名去重
		{ExternalID: "X", Fields: map[string]any{
			"customer_name": "  ", "customer_code": "X"}}, // 空名跳过
		{ExternalID: "W0103", Fields: map[string]any{
			"customer_name": "满姐饺子", "customer_code": "W0103", "sales_rep": "孔园清"}},
	}
	rows := cosQuickPickParse("customer", objs)
	if len(rows) != 2 {
		t.Fatalf("customer rows = %d, want 2（空名/同名去重）: %+v", len(rows), rows)
	}
	if rows[0].Name != "武圣羊汤" || rows[0].Sub != "W0152 · 北京" {
		t.Fatalf("row0 = %+v", rows[0])
	}
	if rows[1].Name != "满姐饺子" || rows[1].Sub != "W0103 · 孔园清" {
		t.Fatalf("row1 = %+v", rows[1])
	}
	// 真机形状（product 对象）：goods_name + spu_code + category_name
	prows := cosQuickPickParse("product", []cosOrderObjRow{
		{Fields: map[string]any{"goods_name": "【武圣羊汤】专属链接【WL】餐具包", "spu_code": "SPU-9", "category_name": "餐具"}},
		{Fields: map[string]any{"goods_name": "无编码商品", "category_name": "其他"}}, // 无编码不崩
	})
	if len(prows) != 2 || prows[0].Sub != "SPU-9 · 餐具" || prows[1].Sub != "其他" {
		t.Fatalf("product rows = %+v", prows)
	}
}

func TestCosQuickPickContactAutofill(t *testing.T) {
	// 别名兼容：contact/phone/addr 也认
	recv, phone, addr := cosQuickPickContact(map[string]any{
		"contact_name": "李四", "phone": "13800000000", "address": "北京市朝阳区"})
	if recv != "李四" || phone != "13800000000" || addr != "北京市朝阳区" {
		t.Fatalf("contact = %q %q %q", recv, phone, addr)
	}
	recv, phone, addr = cosQuickPickContact(map[string]any{
		"contact": "王五", "mobile": "13900000000", "addr": "海淀区"})
	if recv != "王五" || phone != "13900000000" || addr != "海淀区" {
		t.Fatalf("alias contact = %q %q %q", recv, phone, addr)
	}
	// 没有这些字段（真机现状）→ 全空，不编
	if r, p, a := cosQuickPickContact(map[string]any{"customer_name": "武圣羊汤"}); r != "" || p != "" || a != "" {
		t.Fatalf("no contact fields must be empty: %q %q %q", r, p, a)
	}
	// 只补空字段：收货人已有 张三 保留，电话/地址空 → 补
	q := &cosQuickOrderState{fields: [7]string{"武圣羊汤", "餐具", "1", "", "张三", "", ""}}
	cosQuickPickAutofill(q, cosQuickPickRow{Fields: map[string]any{
		"contact_name": "李四", "phone": "13800000000", "address": "北京市朝阳区"}})
	if q.fields[4] != "张三" {
		t.Fatalf("收货人已填必须保留：%q", q.fields[4])
	}
	if q.fields[5] != "13800000000" || q.fields[6] != "北京市朝阳区" {
		t.Fatalf("空字段没补：%q %q", q.fields[5], q.fields[6])
	}
}

// ---- 契约：请求 URL 与解析 ----

func TestCosQuickPickObjectsContract(t *testing.T) {
	var gotPath, gotQuery string
	c, done := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery = r.URL.Path, r.URL.RawQuery
		_, _ = w.Write([]byte(`{"objects":[{"external_id":"W0152","fields":{"customer_name":"武圣羊汤","customer_code":"W0152"}}],"total":1}`))
	})
	defer done()
	rows, err := c.cosQuickPickObjects("customer", "武圣")
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if gotPath != "/v1/tenants/TEN-TEST/app-plugins/shengbao-waylink/objects/customer" {
		t.Fatalf("path = %q", gotPath)
	}
	qv, _ := url.ParseQuery(gotQuery)
	if qv.Get("limit") != "20" || qv.Get("q") != "武圣" {
		t.Fatalf("query = %q（limit=20&q=武圣）", gotQuery)
	}
	if len(rows) != 1 || rows[0].Name != "武圣羊汤" || rows[0].Sub != "W0152" {
		t.Fatalf("rows = %+v", rows)
	}
	// 未登录（tenant 空）→ 中文错误，不发请求
	if _, err := (&cosClient{base: "http://127.0.0.1:1"}).cosQuickPickObjects("customer", "x"); err == nil ||
		!strings.Contains(err.Error(), "未登录") {
		t.Fatalf("未登录错误不对：%v", err)
	}
	// 500 → 类型化错误，经 cosHumanErrorText 有中文人话
	var c2, done2 = newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		_, _ = w.Write([]byte("boom"))
	})
	defer done2()
	if _, err := c2.cosQuickPickObjects("product", "餐具"); err == nil {
		t.Fatal("500 应报错")
	} else if !strings.Contains(err.Error(), "HTTP 500") {
		t.Fatalf("500 错误应带状态码：%v", err)
	} else if h := cosHumanErrorText(err.Error()); !strings.Contains(h, "服务暂时不可用") {
		t.Fatalf("500 人话不对：%q", h)
	}
}

// ---- 渲染级 ----

// TestCosQuickOrderPickRender 输入 q → 候选出现 → 点击填入 + 自动补全空字段；
// 已填收货人保留；商品同路径；无匹配/失败中文提示。
func TestCosQuickOrderPickRender(t *testing.T) {
	savedSt := cosQuickOrderSt
	savedDeb := cosQuickPickDebounce
	cosQuickPickDebounce = 0 // 防抖走真实 timer 但不等待
	defer func() { cosQuickOrderSt = savedSt; cosQuickPickDebounce = savedDeb }()
	cosQuickOrderSt = &cosQuickOrderState{open: true, pickC: &cosQuickPickState{}, pickP: &cosQuickPickState{}}
	q := cosQuickOrderSt
	q.fields[2] = "1"

	custBody := func(qv string) string {
		switch qv {
		case "武圣":
			return `{"objects":[{"external_id":"W0152","fields":{"customer_name":"武圣羊汤","customer_code":"W0152","contact_name":"李四","phone":"13800000000","address":"北京市朝阳区"}}],"total":1}`
		case "不存在客":
			return `{"objects":[],"total":0}`
		case "坏":
			return ""
		default:
			return `{"objects":[],"total":0}`
		}
	}
	var mu sync.Mutex
	var reqs []string
	c, done := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		reqs = append(reqs, r.URL.RawQuery)
		mu.Unlock()
		qv := r.URL.Query().Get("q")
		switch r.URL.Path {
		case "/v1/tenants/TEN-TEST/app-plugins/shengbao-waylink/objects/customer":
			if qv == "坏" {
				w.WriteHeader(500)
				_, _ = w.Write([]byte("boom"))
				return
			}
			_, _ = w.Write([]byte(custBody(qv)))
		case "/v1/tenants/TEN-TEST/app-plugins/shengbao-waylink/objects/product":
			if qv == "餐具" {
				_, _ = w.Write([]byte(`{"objects":[{"external_id":"P1","fields":{"goods_name":"【武圣羊汤】专属链接【WL】餐具包","spu_code":"SPU-9","category_name":"餐具"}}],"total":1}`))
				return
			}
			_, _ = w.Write([]byte(`{"objects":[],"total":0}`))
		default:
			w.WriteHeader(404)
		}
	})
	defer done()

	panel := &cosPanel{client: c}
	app := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(1100).Height(900).Children(func() {
			app.cosQuickOrderPanel(ctx, panel, themeLightForTest())
		})
	}, 1120, 920)
	tt.Frame()
	waitText := func(want, msg string) {
		t.Helper()
		for i := 0; i < 300; i++ {
			tt.Frame()
			if tt.HasText(want) {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("%s：等 %q 未出现\ntexts: %s", msg, want, strings.Join(tt.Texts(), "\n"))
	}
	hasReq := func(want string) bool {
		mu.Lock()
		defer mu.Unlock()
		for _, r := range reqs {
			if r == want {
				return true
			}
		}
		return false
	}
	// 标签定位输入框（label 宽 56、gap 6，点输入区中部）：
	focusRow := func(label string) {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("找不到标签 %q", label)
		}
		tt.ClickAt(r.X+150, r.Y+r.H/2)
		tt.Frame()
	}

	// 1) 客户：输入「武圣」→ 候选出现
	focusRow("客户")
	tt.Type("武圣")
	waitText("武圣羊汤", "客户候选")
	if !hasReq("limit=20&q=%E6%AD%A6%E5%9C%A3") {
		mu.Lock()
		rs := append([]string(nil), reqs...)
		mu.Unlock()
		t.Fatalf("客户请求参数不对：%v", rs)
	}
	// 2) 点击候选 → 客户名填入 + 空的收货人/电话/地址自动补全；
	//    候选框几何：在输入行下方、窗口内（不裁剪/不遮到输入）。
	labelRect, _ := tt.Find("客户")
	candRect, ok := tt.Find("武圣羊汤")
	if !ok || candRect.Y < labelRect.Y+labelRect.H {
		t.Fatalf("候选不在输入框下方：label=%+v cand=%+v", labelRect, candRect)
	}
	if candRect.X < 0 || candRect.Y < 0 || candRect.X+candRect.W > 1120 || candRect.Y+candRect.H > 920 {
		t.Fatalf("候选超出窗口：%+v", candRect)
	}
	if err := tt.Click("武圣羊汤"); err != nil {
		t.Fatalf("点候选失败：%v", err)
	}
	tt.Frame()
	if q.fields[0] != "武圣羊汤" {
		t.Fatalf("客户未填入：%q", q.fields[0])
	}
	if q.fields[4] != "李四" || q.fields[5] != "13800000000" || q.fields[6] != "北京市朝阳区" {
		t.Fatalf("收货人/电话/地址未自动补全：%q %q %q", q.fields[4], q.fields[5], q.fields[6])
	}
	// 3) 已填收货人保留：再选一次，张三 不被覆盖
	q.fields[4] = "张三"
	q.fields[5] = ""
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("武圣")
	waitText("武圣羊汤", "第二次候选")
	if err := tt.Click("武圣羊汤"); err != nil {
		t.Fatalf("再点候选失败：%v", err)
	}
	tt.Frame()
	if q.fields[4] != "张三" {
		t.Fatalf("已填收货人必须保留：%q", q.fields[4])
	}
	if q.fields[5] != "13800000000" {
		t.Fatalf("空的电话应补全：%q", q.fields[5])
	}
	// 4) 商品：输入「餐具」→ 点击候选填入
	focusRow("商品")
	tt.Type("餐具")
	waitText("【武圣羊汤】专属链接【WL】餐具包", "商品候选")
	if err := tt.Click("【武圣羊汤】专属链接【WL】餐具包"); err != nil {
		t.Fatalf("点商品候选失败：%v", err)
	}
	tt.Frame()
	if q.fields[1] != "【武圣羊汤】专属链接【WL】餐具包" {
		t.Fatalf("商品未填入：%q", q.fields[1])
	}
	// 5) 无匹配：中文提示，手动输入保留
	focusRow("客户")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("不存在客")
	waitText("未找到匹配，可继续手动输入", "无匹配提示")
	if q.fields[0] != "不存在客" {
		t.Fatalf("无匹配时手动输入应保留：%q", q.fields[0])
	}
	// 6) 失败：中文提示 + 重试入口，不卡死
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("坏")
	waitText("点击重试", "失败提示")
	if q.pickC.err == "" || !strings.Contains(q.pickC.err, "服务暂时不可用") {
		t.Fatalf("失败状态不对：%q", q.pickC.err)
	}
}

// TestCosQuickPickSeqGuard 乱序响应：旧请求后返回不得覆盖新结果。
func TestCosQuickPickSeqGuard(t *testing.T) {
	savedSt := cosQuickOrderSt
	savedDeb := cosQuickPickDebounce
	cosQuickPickDebounce = 0
	defer func() { cosQuickOrderSt = savedSt; cosQuickPickDebounce = savedDeb }()
	cosQuickOrderSt = &cosQuickOrderState{open: true, pickC: &cosQuickPickState{}, pickP: &cosQuickPickState{}}
	q := cosQuickOrderSt

	firstArrived := make(chan struct{}, 1)
	releaseFirst := make(chan struct{})
	c, done := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("q") {
		case "武": // 慢请求：先到、后回
			firstArrived <- struct{}{}
			<-releaseFirst
			_, _ = w.Write([]byte(`{"objects":[{"external_id":"X1","fields":{"customer_name":"武大郎烧饼","customer_code":"X1"}}],"total":1}`))
		case "武圣": // 快请求：后发先回
			_, _ = w.Write([]byte(`{"objects":[{"external_id":"W0152","fields":{"customer_name":"武圣羊汤","customer_code":"W0152"}}],"total":1}`))
		default:
			_, _ = w.Write([]byte(`{"objects":[],"total":0}`))
		}
	})
	defer done()

	panel := &cosPanel{client: c}
	app := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(1100).Height(900).Children(func() {
			app.cosQuickOrderPanel(ctx, panel, themeLightForTest())
		})
	}, 1120, 920)
	tt.Frame()
	r, ok := tt.Find("客户")
	if !ok {
		t.Fatal("找不到客户标签")
	}
	tt.ClickAt(r.X+150, r.Y+r.H/2)
	tt.Frame()
	tt.Type("武")
	select { // 等第一个（慢）请求到达服务端
	case <-firstArrived:
	case <-time.After(5 * time.Second):
		t.Fatal("第一个请求没到服务端")
	}
	// 换成「武圣」→ 快请求返回并生效
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("武圣")
	deadline := time.Now().Add(5 * time.Second)
	for len(q.pickC.cands) == 0 || q.pickC.cands[0].Name != "武圣羊汤" {
		tt.Frame()
		if time.Now().After(deadline) {
			t.Fatalf("快请求没生效：%+v err=%q", q.pickC.cands, q.pickC.err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	// 放行慢请求 → 其过期响应必须被丢弃
	close(releaseFirst)
	time.Sleep(200 * time.Millisecond)
	tt.Frame()
	if len(q.pickC.cands) != 1 || q.pickC.cands[0].Name != "武圣羊汤" {
		t.Fatalf("过期响应覆盖了新结果：%+v", q.pickC.cands)
	}
}
