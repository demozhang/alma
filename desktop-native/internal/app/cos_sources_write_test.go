package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCosSourceWriteClients(t *testing.T) {
	var calls []string
	var syncBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/app-plugins/p1/credential-state":
			fmt.Fprint(w, `{"configured":true,"auth_type":"bearer","key_prefix":"wl_abc","updated_at":"2026-12-28T06:00:00Z"}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/app-plugins/p1/auth-probe":
			raw, _ := io.ReadAll(r.Body)
			var b map[string]any
			_ = json.Unmarshal(raw, &b)
			if b["token"] != "" {
				t.Errorf("auth-probe token = %v, want empty", b["token"])
			}
			fmt.Fprint(w, `{"ok":true,"detail":"","probed_at":"2026-12-29T02:00:00Z"}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/app-plugins/p1/sync":
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &syncBody)
			fmt.Fprint(w, `{"ok":true,"id":"p1","total":42,"fields":["order_no"],"complete":false,"incomplete_reason":"缺页"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	cred, err := c.cosPluginCredentialStateFor("TEN-X", "p1")
	if err != nil || !cred.Configured || cred.AuthType != "bearer" || cred.KeyPrefix != "wl_abc" {
		t.Fatalf("credential = %+v err=%v", cred, err)
	}
	probe, err := c.cosPluginAuthProbeFor("TEN-X", "p1")
	if err != nil || !probe.OK || probe.ProbedAt != "2026-12-29T02:00:00Z" {
		t.Fatalf("probe = %+v err=%v", probe, err)
	}
	syncResp, err := c.cosPluginSyncFor("TEN-X", "p1")
	if err != nil || !syncResp.OK || syncResp.Total != 42 || syncResp.Complete || syncResp.IncompleteReason != "缺页" {
		t.Fatalf("sync = %+v err=%v", syncResp, err)
	}
	if syncBody["token"] != "" || strings.TrimSpace(fmt.Sprint(syncBody["source_url"])) == "" {
		t.Fatalf("sync body = %v", syncBody)
	}
	if len(calls) != 3 {
		t.Fatalf("calls = %v", calls)
	}

	// 403 viewer / 422 透传
	srvErr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(403)
		fmt.Fprint(w, `{"detail":"OPS_WRITE_ONLY: 当前角色只读。","code":"OPS_WRITE_ONLY"}`)
	}))
	defer srvErr.Close()
	cErr := &cosClient{base: srvErr.URL, hc: srvErr.Client()}
	_, err = cErr.cosPluginSyncFor("TEN-X", "p1")
	var he *cosHTTPError
	if !errors.As(err, &he) || he.Status != 403 || !strings.Contains(he.Msg, "OPS_WRITE_ONLY") {
		t.Fatalf("403 err = %#v", err)
	}
	_, err = cErr.cosPluginAuthProbeFor("TEN-X", "p1")
	if !errors.As(err, &he) || he.Status != 403 {
		t.Fatalf("probe 403 err = %#v", err)
	}
}

func TestCosSourceWriteFormatters(t *testing.T) {
	if got := cosSourceCredentialText(nil); got != "凭据状态未读取" {
		t.Errorf("nil credential = %q", got)
	}
	if got := cosSourceCredentialText(&cosDataSourceCredential{Configured: false}); !strings.Contains(got, "未配置") {
		t.Errorf("unconfigured = %q", got)
	}
	cred := &cosDataSourceCredential{Configured: true, AuthType: "bearer", KeyPrefix: "wl_abc", UpdatedAt: "2026-12-28T06:00:00Z"}
	got := cosSourceCredentialText(cred)
	if !strings.Contains(got, "已配置") || !strings.Contains(got, "类型 令牌认证") || !strings.Contains(got, "前缀 wl_abc") {
		t.Errorf("configured = %q", got)
	}
	if got := cosSourceProbeSummary(&cosSourceAuthProbeResp{OK: true, ProbedAt: "2026-12-29T02:00:00Z"}); !strings.Contains(got, "认证探测通过") {
		t.Errorf("probe ok = %q", got)
	}
	if got := cosSourceProbeSummary(&cosSourceAuthProbeResp{OK: false, Detail: "401"}); got != "认证探测失败：详情见技术详情" {
		t.Errorf("probe fail = %q", got)
	}
	if got := cosSourceSyncSummary(&cosSourceSyncResp{Total: 10, Complete: true}); got != "同步完成：拉取 10 条 · 完整扫描" {
		t.Errorf("sync complete = %q", got)
	}
	if got := cosSourceSyncSummary(&cosSourceSyncResp{Total: 10, Complete: false, IncompleteReason: "缺页"}); got != "同步完成：拉取 10 条 · 未完整（缺页）" {
		t.Errorf("sync incomplete = %q", got)
	}
}
