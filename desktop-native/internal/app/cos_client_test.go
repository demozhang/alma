package app

// cosClient httptest 表驱动测试（阶段三：补强——此前只有分区视图/解码测试）。
// 覆盖：正常解码、错误分类（cosHTTPError 带状态码）、403/401 口径、
// cosFetchRetry2 的重试/不重试分支（退避注入 0 提速）。

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// newTestClient 起一个只读 mock 服务并把 cosClient 指过去。
func newTestClient(t *testing.T, h http.HandlerFunc) (*cosClient, func()) {
	t.Helper()
	srv := httptest.NewServer(h)
	c := &cosClient{base: srv.URL, hc: srv.Client(), cookie: "cos_platform_token=test"}
	c.tenant = "TEN-TEST"
	return c, srv.Close
}

func TestCosClientApprovalsByStatus(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		wantN      int
		wantStatus int // 期望的 cosHTTPError 状态码；0=不该有类型化错误
		wantMsgHas string
	}{
		{"正常一页", 200, `[{"id":"APV-1","action":"platform.group_swap","status":"pending"},{"id":"APV-2","action":"x","status":"pending"}]`, 2, 0, ""},
		{"空列表", 200, `[]`, 0, 0, ""},
		{"500 类型化", 500, `boom`, 0, 500, "HTTP 500"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, done := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("status") == "" {
					t.Errorf("请求丢了 status 参数")
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			})
			defer done()
			got, err := c.approvalsByStatus("pending")
			if tc.wantStatus != 0 {
				var he *cosHTTPError
				if !errors.As(err, &he) || he.Status != tc.wantStatus {
					t.Fatalf("err=%v 应为类型化 %d", err, tc.wantStatus)
				}
				return
			}
			if err != nil {
				t.Fatalf("err=%v", err)
			}
			if len(got) != tc.wantN {
				t.Fatalf("got %d want %d", len(got), tc.wantN)
			}
		})
	}
}

func TestCosClientMentions403(t *testing.T) {
	c, done := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		_, _ = w.Write([]byte(`{"code":"TENANT_FORBIDDEN","detail":"当前账号不属于该工作区。"}`))
	})
	defer done()
	_, err := c.mentions(100)
	var he *cosHTTPError
	if !errors.As(err, &he) || he.Status != 403 {
		t.Fatalf("err=%v 应为类型化 403", err)
	}
	if got := err.Error(); got != "当前账号不是该租户成员，「提及我」仅对租户成员可见" {
		t.Fatalf("403 口径文案不符：%q", got) // 钉死：不当网络错误、不露原始 detail
	}
}

func TestCosClientInbox401Typed(t *testing.T) {
	c, done := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
	})
	defer done()
	_, err := c.inbox()
	var he *cosHTTPError
	if !errors.As(err, &he) || he.Status != 401 {
		t.Fatalf("err=%v 应为类型化 401（cosAuthGone 的判定依据）", err)
	}
}

func TestCosClientNoTenant(t *testing.T) {
	c := &cosClient{} // 无租户
	if _, err := c.pending(); err == nil || err.Error() != "未登录" {
		t.Fatalf("无租户应报「未登录」，got %v", err)
	}
}

func TestCosFetchRetry2(t *testing.T) {
	old := cosFetchRetryDelays
	cosFetchRetryDelays = [2]time.Duration{0, 0} // 提速：测的是分支不是睡眠
	defer func() { cosFetchRetryDelays = old }()

	t.Run("网络错重试 2 次后成功", func(t *testing.T) {
		n := 0
		v, err := cosFetchRetry2(func() (int, error) {
			n++
			if n < 3 {
				return 0, errors.New("dial tcp: connection refused")
			}
			return 42, nil
		})
		if err != nil || v != 42 || n != 3 {
			t.Fatalf("v=%d err=%v n=%d", v, err, n)
		}
	})

	t.Run("4xx 不重试快失败", func(t *testing.T) {
		n := 0
		_, err := cosFetchRetry2(func() (int, error) {
			n++
			return 0, cosErrf(404, "当前租户没有该数据源")
		})
		if n != 1 || err == nil {
			t.Fatalf("404 应只调 1 次，n=%d err=%v", n, err)
		}
	})

	t.Run("5xx 重试满 3 次后如实失败", func(t *testing.T) {
		n := 0
		_, err := cosFetchRetry2(func() (int, error) {
			n++
			return 0, cosErrf(503, "拉取失败（HTTP 503）")
		})
		if n != 3 || err == nil {
			t.Fatalf("5xx 应调 3 次（1+2 重试），n=%d err=%v", n, err)
		}
	})
}

// 换租户取数必须按显式 tenant 发请求，不能读异步切换前/后的 c.tenant（2026-12-28 真机事故：
// 管理员切到盛包后工作台仍挂无人车对账补漏审批）。
func TestCosClientPendingInboxForExplicitTenant(t *testing.T) {
	var paths []string
	c, done := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		switch {
		case strings.Contains(r.URL.Path, "/approvals"):
			_, _ = w.Write([]byte(`[{"id":"APV-NEW","action":"x","status":"pending"}]`))
		case strings.Contains(r.URL.Path, "/inbox"):
			_, _ = w.Write([]byte(`{"total":1,"levels":{"L2":1},"items":[{"bucket":"approval","ref_id":"R1","title":"new-tenant"}]}`))
		default:
			w.WriteHeader(404)
		}
	})
	defer done()
	c.tenant = "TEN-OLD"
	got, err := c.pendingFor("TEN-NEW")
	if err != nil || len(got) != 1 || got[0].ID != "APV-NEW" {
		t.Fatalf("pendingFor 应按显式租户返回：got=%v err=%v", got, err)
	}
	in, err := c.inboxFor("TEN-NEW")
	if err != nil || in == nil || len(in.Items) != 1 || in.Items[0].Title != "new-tenant" {
		t.Fatalf("inboxFor 应按显式租户返回：in=%v err=%v", in, err)
	}
	if len(paths) != 2 {
		t.Fatalf("应发 2 个请求，得 %v", paths)
	}
	for _, p := range paths {
		if !strings.Contains(p, "/tenants/TEN-NEW/") {
			t.Fatalf("请求必须用显式租户 TEN-NEW，实际 %s", p)
		}
	}
}
