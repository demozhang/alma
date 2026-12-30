package app

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// ---- 测试夹具（从 cosSourceData 构造；只放白名单字段，凭据值只进 detail 文本用于脱敏校验）----

func dataAgentPlugin(id, name string, status string) *cosSourceData {
	return &cosSourceData{
		Plugins: []cosDataPlugin{{ID: id, Name: name, Status: status, DataURL: "/fetch"}},
		Per:     map[string]*cosDataPluginState{},
	}
}

func dataAgentState(d *cosSourceData, id string, fn func(*cosDataPluginState)) {
	if d.Per == nil {
		d.Per = map[string]*cosDataPluginState{}
	}
	st := &cosDataPluginState{
		Status:     &cosDataPluginStatus{Auth: cosDataSourceAuth{Known: true, OK: boolPtr(true)}, DataFresh: true},
		Sync:       &cosDataSyncState{},
		Batches:    &cosDataBatchesResp{},
		Credential: &cosDataSourceCredential{Configured: true},
	}
	if fn != nil {
		fn(st)
	}
	d.Per[id] = st
}

func dataAgentReset(t *testing.T) {
	t.Helper()
	oldA, oldS := cosDataAgentSt, cossourceSt
	t.Cleanup(func() { cosDataAgentSt, cossourceSt = oldA, oldS })
	cosDataAgentSt = &cosDataAgentState{}
	cossourceSt = &cossourcesState{}
}

// ---- 脱敏守卫 ----

func TestCosDataAgentScrub(t *testing.T) {
	secret := "Xq7F3k9Lm2Vt8Rw1Za5Nc6Bd0Ep4HsJgTyUu3Qi9OnM" // 32+ 位随机串
	in := strings.Join([]string{
		"api_key=sk-SECRETKEY1234567890",
		"secret: abcdefghijklmnopqrstuvwxyz123456",
		"token=TOKEN-123",
		"password: P@ssw0rd!",
		"Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.abc.def",
		"sk-abcdefghijklmnop12345678",
		"密钥=我的密码",
		secret,
	}, "\n")
	out := cosDataAgentScrub(in)
	for _, bad := range []string{
		"sk-SECRETKEY1234567890", "abcdefghijklmnopqrstuvwxyz123456", "TOKEN-123",
		"P@ssw0rd!", "eyJhbGciOiJIUzI1NiJ9.abc.def", "sk-abcdefghijklmnop12345678", "我的密码", secret,
	} {
		if strings.Contains(out, bad) {
			t.Errorf("脱敏后仍泄露 %q：%s", bad, out)
		}
	}
	if !strings.Contains(out, "已脱敏") {
		t.Errorf("脱敏后缺少「已脱敏」标记：%s", out)
	}
}

// 快照进 prompt 的紧凑文本不能带凭据（detail 里塞 token/secret 也要被洗掉）。
func TestCosDataAgentSnapTextNoLeak(t *testing.T) {
	d := dataAgentPlugin("p1", "盛包 waylink", "active")
	dataAgentState(d, "p1", func(st *cosDataPluginState) {
		st.Status.Auth = cosDataSourceAuth{Known: true, OK: boolPtr(false),
			Detail: "令牌过期，请更新 api_key=SUPER-SECRET-TOKEN-VALUE"}
		st.Sync.Objects = []cosDataSyncObject{
			{ObjectType: "order", IncompleteReason: "页码中断，engine_token=ANOTHER-SECRET"},
		}
		st.Batches = &cosDataBatchesResp{Batches: []cosDataBatch{
			{Status: "failed", IncompleteReason: "Bearer abcdefghijklmnopqrstuvwxyz123456"},
		}}
	})
	snap := cosDataAgentSnapshot(d)
	text := cosDataAgentSnapText(snap)
	for _, bad := range []string{"SUPER-SECRET-TOKEN-VALUE", "ANOTHER-SECRET", "abcdefghijklmnopqrstuvwxyz123456"} {
		if strings.Contains(text, bad) {
			t.Errorf("快照文本泄露 %q：%s", bad, text)
		}
	}
}

// ---- 五场景诊断 ----

func TestCosDataAgentDiagnoseScenarios(t *testing.T) {
	// ① 无数据：空快照 → 只给 info「未安装应用插件」。
	if f := cosDataAgentDiagnose(&cosDataAgentSnap{}); len(f) != 1 || f[0].Level != "info" || !strings.Contains(f[0].Issue, "未安装应用插件") {
		t.Fatalf("无数据场景结论 = %+v", f)
	}

	// ② 全正常：active + 认证成功 + 数据新鲜 + 无对象异常 → 无 bad/warn。
	d := dataAgentPlugin("p1", "盛包 waylink", "active")
	dataAgentState(d, "p1", func(st *cosDataPluginState) {
		st.Status.Auth = cosDataSourceAuth{Known: true, OK: boolPtr(true)}
		st.Status.DataFresh = true
		st.Status.LastSyncAt = "2026-12-30T10:00:00Z"
	})
	if f := cosDataAgentDiagnose(cosDataAgentSnapshot(d)); len(f) != 0 {
		t.Fatalf("全正常场景应无结论：%+v", f)
	}

	// ③ 认证失败 → bad「认证失败」，证据带脱敏详情。
	d = dataAgentPlugin("p1", "盛包 waylink", "active")
	dataAgentState(d, "p1", func(st *cosDataPluginState) {
		st.Status.Auth = cosDataSourceAuth{Known: true, OK: boolPtr(false), Detail: "令牌过期"}
	})
	f := cosDataAgentDiagnose(cosDataAgentSnapshot(d))
	if len(f) == 0 || f[0].Level != "bad" || !strings.Contains(f[0].Issue, "认证失败") || !strings.Contains(f[0].Evidence, "令牌过期") {
		t.Fatalf("认证失败场景结论 = %+v", f)
	}

	// ④ 同步失败：最近批次 failed → bad「同步批次异常」。
	d = dataAgentPlugin("p1", "盛包 waylink", "active")
	dataAgentState(d, "p1", func(st *cosDataPluginState) {
		st.Batches = &cosDataBatchesResp{Batches: []cosDataBatch{{Status: "failed", IncompleteReason: "源端超时"}}}
	})
	f = cosDataAgentDiagnose(cosDataAgentSnapshot(d))
	hit := false
	for _, x := range f {
		if x.Level == "bad" && strings.Contains(x.Issue, "同步批次异常") {
			hit = true
		}
	}
	if !hit {
		t.Fatalf("同步失败场景应含 bad「同步批次异常」：%+v", f)
	}

	// ⑤ 对象缺失：sync-state 有对象不完整 → warn「对象同步不完整」。
	d = dataAgentPlugin("p1", "盛包 waylink", "active")
	dataAgentState(d, "p1", func(st *cosDataPluginState) {
		st.Sync.Objects = []cosDataSyncObject{{ObjectType: "order", IncompleteReason: "页码中断"}}
	})
	f = cosDataAgentDiagnose(cosDataAgentSnapshot(d))
	hit = false
	for _, x := range f {
		if x.Level == "warn" && strings.Contains(x.Issue, "对象同步不完整") && strings.Contains(x.Evidence, "订单") {
			hit = true
		}
	}
	if !hit {
		t.Fatalf("对象缺失场景应含 warn「对象同步不完整」：%+v", f)
	}
}

// 坏结论永远排在好结论前（bad→warn→info）。
func TestCosDataAgentDiagnoseOrdering(t *testing.T) {
	d := dataAgentPlugin("p1", "盛包 waylink", "active")
	dataAgentState(d, "p1", func(st *cosDataPluginState) {
		st.Status.Auth = cosDataSourceAuth{Known: true, OK: boolPtr(false), Detail: "令牌过期"}
		st.Sync.Objects = []cosDataSyncObject{{ObjectType: "order", IncompleteReason: "页码中断"}}
	})
	f := cosDataAgentDiagnose(cosDataAgentSnapshot(d))
	if len(f) < 2 || f[0].Level != "bad" {
		t.Fatalf("排序应 bad 在前：%+v", f)
	}
	for i := 1; i < len(f); i++ {
		if rankOfFinding(f[i]) < rankOfFinding(f[i-1]) {
			t.Fatalf("结论未按 bad→warn→info 排序：%+v", f)
		}
	}
}

func rankOfFinding(f cosDataAgentFinding) int {
	switch f.Level {
	case "bad":
		return 0
	case "warn":
		return 1
	default:
		return 2
	}
}

// ---- 总结行 / chips / 提问组装 ----

func TestCosDataAgentSummaryAndChips(t *testing.T) {
	if got := cosDataAgentSummaryLine(&cosDataAgentSnap{Plugins: []cosDataAgentSnapPlugin{{}}}, nil); !strings.Contains(got, "全部正常") {
		t.Fatalf("全正常总结 = %q", got)
	}
	bad := cosDataAgentSummaryLine(&cosDataAgentSnap{Plugins: []cosDataAgentSnapPlugin{{}}},
		[]cosDataAgentFinding{{Level: "bad"}, {Level: "warn"}, {Level: "warn"}})
	if !strings.Contains(bad, "异常 1 条") || !strings.Contains(bad, "注意 2 条") {
		t.Fatalf("异常总结 = %q", bad)
	}
	chips := cosDataAgentChips()
	if len(chips) < 4 || !containsStr(chips, "哪些数据源异常？") || !containsStr(chips, "认证失败怎么办？") {
		t.Fatalf("chips = %v", chips)
	}
}

func containsStr(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func TestCosDataAgentAskQuestionEmbedsSnapshot(t *testing.T) {
	d := dataAgentPlugin("p1", "盛包 waylink", "active")
	dataAgentState(d, "p1", func(st *cosDataPluginState) {
		st.Status.Auth = cosDataSourceAuth{Known: true, OK: boolPtr(false), Detail: "令牌过期"}
	})
	q := cosDataAgentAskQuestion("哪些数据源异常？", cosDataAgentSnapshot(d))
	if !strings.HasPrefix(q, "哪些数据源异常？") || !strings.Contains(q, "现场快照") || !strings.Contains(q, "认证失败") || !strings.Contains(q, "不要编造") {
		t.Fatalf("提问未内嵌脱敏快照与约束：%q", q)
	}
	if strings.Contains(q, "已脱敏") && strings.Contains(q, "SUPER-SECRET") {
		t.Fatalf("提问不应带凭据：%q", q)
	}
}

// ---- AI 失败降级（中文、不露 raw）----

func TestCosDataAgentAskErrorChinese(t *testing.T) {
	// 500 + 英文详情里带 secret → 中文 + 不泄露。
	secret := "api_key=SUPER-SECRET-TOKEN-VALUE"
	err500 := cosErrf(500, "AI 回答失败（HTTP 500）：%s", secret)
	got := cosDataAgentAskError(err500)
	if strings.Contains(got, "SUPER-SECRET-TOKEN-VALUE") || strings.Contains(got, "AI 回答失败") {
		t.Fatalf("降级提示泄露 raw：%q", got)
	}
	if !strings.Contains(got, "确定性诊断卡片不受影响") {
		t.Fatalf("降级提示应说明确定性卡片不受影响：%q", got)
	}
	// 超时 → 中文。
	if got := cosDataAgentAskError(errors.New("context deadline exceeded")); !strings.Contains(got, "超时") && !strings.Contains(got, "稍后") {
		t.Fatalf("超时降级 = %q", got)
	}
	// 空错误 → 空。
	if got := cosDataAgentAskError(nil); got != "" {
		t.Fatalf("nil 错误应空：%q", got)
	}
}

// 完整问答链路：成功落答案、失败落中文错误（不依赖真模型速度）。
func TestCosDataAgentAskSuccessAndFailure(t *testing.T) {
	newSrv := func(mode string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/tenants/TEN-X/chat" {
				t.Errorf("路径 = %q", r.URL.Path)
			}
			w.Header().Set("Content-Type", "application/json")
			if mode == "fail" {
				w.WriteHeader(500)
				_, _ = io.WriteString(w, `{"detail":"internal error api_key=SUPER-SECRET-TOKEN-VALUE"}`)
				return
			}
			_, _ = io.WriteString(w, `{"answer":"有 1 个数据源认证失败，请去数据源页更新凭据。","model":"deepseek-flash","trace_id":"TRACE-DA","tool_trace":[]}`)
		}))
	}

	// 成功
	dataAgentReset(t)
	d := dataAgentPlugin("p1", "盛包 waylink", "active")
	dataAgentState(d, "p1", func(st *cosDataPluginState) {
		st.Status.Auth = cosDataSourceAuth{Known: true, OK: boolPtr(false), Detail: "令牌过期"}
	})
	cossourceSt = &cossourcesState{data: d}
	srv := newSrv("ok")
	defer srv.Close()
	panel := &cosPanel{client: &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X"}}
	a := &App{}
	a.cosDataAgentAsk(panel, "哪些数据源异常？")

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st := cosDataAgentGet()
		if !st.busy && len(st.msgs) >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	st := cosDataAgentGet()
	if len(st.msgs) != 2 || st.msgs[0].Role != "user" || st.msgs[1].Role != "assistant" {
		t.Fatalf("成功链路 messages = %+v", st.msgs)
	}
	if st.busy || st.err != "" {
		t.Fatalf("成功后 busy=%v err=%q", st.busy, st.err)
	}

	// 失败：st.err 中文且不泄露。
	st.forTenant("") // 换租户清空（模拟重开）
	st.msgs = nil
	srvFail := newSrv("fail")
	defer srvFail.Close()
	panel.client = &cosClient{base: srvFail.URL, hc: srvFail.Client(), tenant: "TEN-X"}
	a.cosDataAgentAsk(panel, "哪些数据源异常？")
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st := cosDataAgentGet()
		if !st.busy {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	st = cosDataAgentGet()
	if st.busy {
		t.Fatal("失败后应回到空闲")
	}
	if st.err == "" || !strings.Contains(st.err, "确定性诊断卡片不受影响") {
		t.Fatalf("失败后 err = %q", st.err)
	}
	if strings.Contains(st.err, "SUPER-SECRET-TOKEN-VALUE") || strings.Contains(st.err, "internal error") {
		t.Fatalf("失败降级泄露 raw：%q", st.err)
	}
}

// ---- 渲染：viewer 只读 + 入口 + 跳转 ----

// viewer 打开面板：能看到只读说明 + 确定性结论 + 快捷问题，但没有写按钮（面板本身零写动作）。
func TestCosDataAgentRenderViewerReadonly(t *testing.T) {
	dataAgentReset(t)
	d := dataAgentPlugin("p1", "盛包 waylink", "active")
	dataAgentState(d, "p1", func(st *cosDataPluginState) {
		st.Status.Auth = cosDataSourceAuth{Known: true, OK: boolPtr(false), Detail: "令牌过期"}
	})
	panel := &cosPanel{client: &cosClient{tenant: "TEN-X", role: "viewer"}, prefix: "t-"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(900).Children(func() {
			a.cosDataAgentPanel(c, panel, themeLightForTest(), d)
		})
	}, 1120, 920)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"数据对齐助手", "只读成员", "认证失败", "哪些数据源异常？", "发送", "重新读取快照"} {
		if !strings.Contains(texts, want) {
			t.Errorf("viewer 面板缺 %q\n%s", want, texts)
		}
	}
	// 面板只有只读动作（chips/发送/重读快照/收起/跳转），写动作（认证探测/手动同步）
	// 仍由所有者或运营在数据源页内确认——viewer 说明文案明确点出这一点。
	if !strings.Contains(texts, "写操作仍由所有者或运营在页内确认") {
		t.Errorf("viewer 说明应明确写动作归属：%s", texts)
	}
}

// owner 打开面板：不显示「只读成员」说明（该说明只给 viewer）。
func TestCosDataAgentRenderOwnerNoViewerNote(t *testing.T) {
	dataAgentReset(t)
	d := dataAgentPlugin("p1", "盛包 waylink", "active")
	dataAgentState(d, "p1", nil)
	panel := &cosPanel{client: &cosClient{tenant: "TEN-X", role: "owner"}, prefix: "t-"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(900).Children(func() {
			a.cosDataAgentPanel(c, panel, themeLightForTest(), d)
		})
	}, 1120, 920)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "只读成员") {
		t.Errorf("owner 不应显示 viewer 专属说明：%s", texts)
	}
	if !strings.Contains(texts, "全部正常") {
		t.Errorf("owner 面板应有总结行：%s", texts)
	}
}

// 数据源页入口按钮 + 打开面板后出现跳转链接（映射与权限）。
func TestCosDataAgentEntryAndJumpRender(t *testing.T) {
	dataAgentReset(t)
	d := dataAgentPlugin("p1", "盛包 waylink", "active")
	dataAgentState(d, "p1", func(st *cosDataPluginState) {
		st.Sync.Objects = []cosDataSyncObject{{ObjectType: "order", IncompleteReason: "页码中断"}}
	})
	cossourceSt = &cossourcesState{tenant: "TEN-X", data: d}
	panel := &cosPanel{client: &cosClient{tenant: "TEN-X"}, prefix: "t-", section: cosSecSources}
	a := &App{}
	// 入口按钮
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(900).Children(func() {
			a.cossourcesContent(c, panel, themeLightForTest())
		})
	}, 1120, 920)
	tt.Frame()
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "数据对齐助手") {
		t.Fatalf("数据源页缺助手入口：%s", texts)
	}

	// 打开后：面板含「对象同步不完整」结论 + 跳转「去映射与权限」。
	cosDataAgentGet().open = true
	tt2 := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(900).Children(func() {
			a.cosDataAgentPanel(c, panel, themeLightForTest(), d)
		})
	}, 1120, 920)
	tt2.Frame()
	texts := strings.Join(tt2.Texts(), "\n")
	for _, want := range []string{"对象同步不完整", "去映射与权限", "订单：页码中断"} {
		if !strings.Contains(texts, want) {
			t.Errorf("面板缺 %q\n%s", want, texts)
		}
	}
}

// 入口按钮点击在控制台 drill-in 无目标租户时不 panic（只读问诊不写、不发请求）。
func TestCosDataAgentToggleSafe(t *testing.T) {
	dataAgentReset(t)
	panel := &cosPanel{client: &cosClient{tenant: "TEN-X"}, prefix: "t-"}
	a := &App{}
	a.cosDataAgentToggle(panel)
	if !cosDataAgentGet().open {
		t.Fatal("toggle 后应打开")
	}
	a.cosDataAgentToggle(panel)
	if cosDataAgentGet().open {
		t.Fatal("再次 toggle 应关闭")
	}
}
