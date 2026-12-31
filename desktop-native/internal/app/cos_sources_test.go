package app

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCosSourceDataForDecodesAllAndDropsSecrets(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/tenants/TEN-X/app-plugins":
			fmt.Fprint(w, `{"plugins":[{"id":"p1","name":"盛包 waylink","icon":"🔗","description":"只读同步",
				"plugin_type":"custom","access_mode":"read_only","status":"active","data_url":"/fetch",
				"updated_at":"2026-12-28T05:07:54Z",
				"config":{"engine_token":"SUPER-SECRET-TOKEN","api_key":"SECRET-KEY"}}],"count":1}`)
		case r.URL.Path == "/v1/tenants/TEN-X/app-plugins/p1/status":
			fmt.Fprint(w, `{"plugin_id":"p1","published":true,"data_fresh":true,"reconciled":false,
				"auth":{"known":true,"ok":false,"detail":"令牌过期","probed_at":"2026-12-28T17:00:00Z"},
				"last_sync_at":"2026-12-28T17:10:48Z","last_complete_scan_at":"2026-12-28T17:10:48Z",
				"complete_watermark_frozen":true,"data_fresh_window_hours":24,
				"auto_sync":{"enabled":true,"interval_seconds":300}}`)
		case r.URL.Path == "/v1/tenants/TEN-X/app-plugins/p1/sync-state":
			fmt.Fprint(w, `{"plugin_id":"p1","last_sync_at":"2026-12-28T17:10:48Z","last_incomplete_reason":"",
				"objects":[{"object_type":"","last_sync_at":"2026-12-24T09:06:15Z","incomplete_reason":""},
				{"object_type":"order","last_sync_at":"2026-12-28T17:10:48Z","last_complete_scan_at":"2026-12-28T17:10:48Z","incomplete_reason":"页码中断"}]}`)
		case r.URL.Path == "/v1/tenants/TEN-X/app-plugins/p1/batches":
			if r.URL.Query().Get("limit") != "5" {
				t.Errorf("batches limit = %q, want 5", r.URL.Query().Get("limit"))
			}
			fmt.Fprint(w, `{"count":9,"batches":[{"id":"SBAT-1","object_type":"order","status":"success",
				"total_rows":30,"aligned_rows":30,"incomplete_reason":"","created_at":"2026-12-28T17:08:58Z",
				"report":{"total_rows":30,"aligned_rows":30,"coverage_pct":100.0}}]}`)
		case r.URL.Path == "/v1/tenants/TEN-X/ops/health":
			fmt.Fprint(w, `{"window_hours":24,"generated_at":"2026-12-28T17:13:46Z",
				"jobs":[{"job":"shengbao_workflow","label":"盛包流程","last_status":"ok","last_run_at":"2026-12-28T17:03:51Z",
				"runs_24h":76,"ok_24h":76,"failed_24h":0,"last_error":""}],
				"notes":["只读，不写任何表"]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &cosClient{base: srv.URL, hc: srv.Client()}
	d, err := c.cosSourceDataFor("TEN-X")
	if err != nil {
		t.Fatalf("cosSourceDataFor: %v", err)
	}
	if len(d.Plugins) != 1 || d.Plugins[0].ID != "p1" || d.Plugins[0].Name != "盛包 waylink" {
		t.Fatalf("plugins = %+v", d.Plugins)
	}
	// 插件 config 里的密钥不能被解析/带到界面结构。
	if out := fmt.Sprintf("%+v", d); strings.Contains(out, "SUPER-SECRET-TOKEN") || strings.Contains(out, "SECRET-KEY") {
		t.Fatalf("secret leaked into decoded source data: %s", out[:200])
	}
	ps := d.Per["p1"]
	if ps == nil || ps.Status == nil || ps.Sync == nil || ps.Batches == nil || ps.Err != "" {
		t.Fatalf("plugin state incomplete: %+v", ps)
	}
	if !ps.Status.DataFresh || !ps.Status.CompleteWatermarkFrozen || ps.Status.AutoSync == nil || ps.Status.AutoSync.IntervalSeconds != 300 {
		t.Fatalf("status decode mismatch: %+v", ps.Status)
	}
	if !ps.Status.Auth.Known || ps.Status.Auth.OK == nil || *ps.Status.Auth.OK {
		t.Fatalf("auth decode mismatch: %+v", ps.Status.Auth)
	}
	if len(ps.Sync.Objects) != 2 || ps.Sync.Objects[1].IncompleteReason != "页码中断" {
		t.Fatalf("sync decode mismatch: %+v", ps.Sync.Objects)
	}
	if ps.Batches.Count != 9 || len(ps.Batches.Batches) != 1 || ps.Batches.Batches[0].Report == nil || ps.Batches.Batches[0].Report.CoveragePct != 100 {
		t.Fatalf("batches decode mismatch: %+v", ps.Batches)
	}
	if d.Health == nil || len(d.Health.Jobs) != 1 || d.Health.Jobs[0].Runs24h != 76 || d.Health.WindowHours != 24 {
		t.Fatalf("health decode mismatch: %+v", d.Health)
	}
}

func TestCosSourceDataEmptyAndHealth403DoesNotFailPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/tenants/TEN-Y/app-plugins" {
			fmt.Fprint(w, `{"plugins":[],"count":0}`)
			return
		}
		if r.URL.Path == "/v1/tenants/TEN-Y/ops/health" {
			w.WriteHeader(403)
			fmt.Fprint(w, `{"detail":"这个账号不属于该台账。"}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	d, err := c.cosSourceDataFor("TEN-Y")
	if err != nil {
		t.Fatalf("empty plugins should not fail page: %v", err)
	}
	if len(d.Plugins) != 0 || d.Health != nil || !strings.Contains(d.HealthErr, "这个账号不属于该台账") {
		t.Fatalf("unexpected result: %+v", d)
	}

	// 插件列表本身 403 → 页面错误（保留 HTTP 状态与 detail）。
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(403)
		fmt.Fprint(w, `{"detail":"无权限看插件"}`)
	}))
	defer srv2.Close()
	c2 := &cosClient{base: srv2.URL, hc: srv2.Client()}
	_, err = c2.cosSourceDataFor("TEN-Y")
	var he *cosHTTPError
	if !errors.As(err, &he) || he.Status != 403 || !strings.Contains(he.Msg, "无权限看插件") {
		t.Fatalf("err = %#v", err)
	}
}

func TestCosSourceFormatters(t *testing.T) {
	if got := cosSourceObjectLabel(""); got != "未分类（历史）" {
		t.Errorf("empty object label = %q", got)
	}
	if got := cosSourceObjectLabel("order"); got != "订单" {
		t.Errorf("object label = %q", got)
	}
	if got := cosSourceAutoSyncText(nil); got != "自动同步：未配置" {
		t.Errorf("nil auto sync = %q", got)
	}
	if got := cosSourceAutoSyncText(&cosDataAutoSync{Enabled: false}); got != "自动同步：未开启" {
		t.Errorf("off auto sync = %q", got)
	}
	if got := cosSourceAutoSyncText(&cosDataAutoSync{Enabled: true, IntervalSeconds: 300}); got != "自动同步：开 · 每 300 秒" {
		t.Errorf("on auto sync = %q", got)
	}
	if got := cosSourceAuthText(cosDataSourceAuth{}); got != "认证：未探测" {
		t.Errorf("auth unknown = %q", got)
	}
	ok := true
	if got := cosSourceAuthText(cosDataSourceAuth{Known: true, OK: &ok}); got != "认证：正常" {
		t.Errorf("auth ok = %q", got)
	}
	bad := false
	if got := cosSourceAuthText(cosDataSourceAuth{Known: true, OK: &bad, Detail: "令牌过期"}); !strings.Contains(got, "数据源凭据已失效") {
		t.Errorf("auth fail = %q", got)
	}
	if got := cosSourceAccessLabel("read_only"); got != "只读接入" {
		t.Errorf("access label = %q", got)
	}
	if got := cosSourceBatchStatusLabel("success"); got != "成功" {
		t.Errorf("batch status = %q", got)
	}
	b := cosDataBatch{Status: "success", Report: &cosDataBatchReport{TotalRows: 30, AlignedRows: 29, CoveragePct: 96.7}}
	if got := cosSourceBatchSummary(b); got != "成功 · 29/30 行 · 96.7%" {
		t.Errorf("batch summary = %q", got)
	}
	if got := cosSourceBatchSummary(cosDataBatch{Status: "failed"}); got != "失败" {
		t.Errorf("batch summary fallback = %q", got)
	}
	if got := cosSourceJobStatusLabel(cosDataJob{LastStatus: "ok"}); got != "最近成功" {
		t.Errorf("job ok = %q", got)
	}
	if got := cosSourceJobStatusLabel(cosDataJob{LastStatus: "error", Failed24h: 2}); got != "最近失败" {
		t.Errorf("job fail = %q", got)
	}
}

// ---- 数据同步审计 2026-12-30：连接类错误/徽标三态/调度任务名的中文映射 ----

func TestCosHumanSourceConnDetail(t *testing.T) {
	cases := map[string]string{
		"<urlopen error [SSL: CERTIFICATE_VERIFY_FAILED] certificate verify failed: unable to get local issuer certificate (_ssl.c:1010)>": "证书校验失败",
		"<urlopen error [Errno 61] Connection refused>":        "拒绝连接",
		"<urlopen error timed out>":                            "超时",
		"urllib.error.HTTPError: HTTP Error 404: Not Found":    "不存在（404）",
		"urllib.error.HTTPError: HTTP Error 401: Unauthorized": "认证被拒绝",
		"invalid token or token expired":                       "凭据已失效",
		"令牌过期":                                                 "凭据已失效",
	}
	for in, want := range cases {
		got := cosHumanSourceConnDetail(in)
		if !strings.Contains(got, want) {
			t.Errorf("cosHumanSourceConnDetail(%q) = %q, want contains %q", in, got, want)
		}
	}
	if got := cosHumanSourceConnDetail("站内 WayLink 数据源：登录换 token 成功"); got != "" {
		t.Errorf("Chinese detail should fall through, got %q", got)
	}
	// 连接类错误给下一步中文；不识别时走统一兜底（可读中文原样保留）。
	if got := cosHumanSourceActionErr("认证探测失败", "<urlopen error timed out>"); !strings.Contains(got, "认证探测失败：连接数据源超时") {
		t.Errorf("action err = %q", got)
	}
	if got := cosHumanSourceActionErr("手动同步失败", "这个账号不属于该台账。"); !strings.Contains(got, "这个账号不属于该台账") {
		t.Errorf("action err chinese = %q", got)
	}
}

func TestCosSourceFreshAndReconBadges(t *testing.T) {
	// 从未同步：中性「暂无同步数据」，不吓唬人；不显示对账徽标。
	if l, g, a := cosSourceFreshBadge(&cosDataPluginStatus{DataFresh: false}); l != "暂无同步数据" || g || a {
		t.Errorf("never synced = %q green=%v amber=%v", l, g, a)
	}
	if l, _ := cosSourceReconBadge(&cosDataPluginStatus{DataFresh: false}); l != "" {
		t.Errorf("never synced recon = %q, want none", l)
	}
	// 有同步但过期：琥珀。
	if l, g, a := cosSourceFreshBadge(&cosDataPluginStatus{DataFresh: false, LastSyncAt: "2026-12-29T01:00:00Z"}); l != "数据不新鲜" || g || !a {
		t.Errorf("stale = %q green=%v amber=%v", l, g, a)
	}
	// 新鲜：绿。
	if l, g, a := cosSourceFreshBadge(&cosDataPluginStatus{DataFresh: true, LastSyncAt: "2026-12-29T01:00:00Z"}); l != "数据新鲜" || !g || a {
		t.Errorf("fresh = %q green=%v amber=%v", l, g, a)
	}
	if l, _ := cosSourceReconBadge(&cosDataPluginStatus{Reconciled: true}); l != "已对账" {
		t.Errorf("reconciled = %q", l)
	}
	if l, _ := cosSourceReconBadge(&cosDataPluginStatus{LastSyncAt: "2026-12-29T01:00:00Z"}); l != "未对账" {
		t.Errorf("not reconciled = %q", l)
	}
	if l, _, _ := cosSourceFreshBadge(nil); l != "" {
		t.Errorf("nil fresh = %q", l)
	}
}

func TestCosHumanSourceJobLabel(t *testing.T) {
	if got := cosHumanSourceJobLabel("shengbao_workflow", "shengbao_workflow"); got != "盛包流程任务" {
		t.Errorf("shengbao_workflow = %q", got)
	}
	if got := cosHumanSourceJobLabel("unmanned_sync", ""); got != "无人车流程任务" {
		t.Errorf("unmanned = %q", got)
	}
	if got := cosHumanSourceJobLabel("sync_retry", ""); got != "同步重试" {
		t.Errorf("sync_retry = %q", got)
	}
	if got := cosHumanSourceJobLabel("some_other", "夜间对账"); got != "夜间对账" {
		t.Errorf("chinese label = %q", got)
	}
	if got := cosHumanSourceJobLabel("some_other", "another_english_job"); got != "定时任务" {
		t.Errorf("unknown english = %q", got)
	}
	if got := cosHumanSourceJobLabel("", ""); got != "定时任务" {
		t.Errorf("empty = %q", got)
	}
}
