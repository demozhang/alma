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

func TestCosConnectorsClients(t *testing.T) {
	var putBody map[string]any
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/connectors":
			fmt.Fprint(w, `{"connectors":[{"id":"packaging-source","name":"包装 / 客户源","category":"data","desc":"客户/应收","hint":"接上后能查欠款","status":"connected","detail":"已连 http://127.0.0.1:8765","setup":{"mode":"pull","mode_label":"我们去拉它","need":["base_url"],"where":["env"],"verify":"curl /health","owner":"运维"}}],"connected":1,"available":2}`)
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/connectors/channels":
			fmt.Fprint(w, `{"channels":[{"channel":"wecom","label":"企微群","what":"群里接单","configured":false,"enabled":false,"endpoint":"","secret_masked":"","last_status":"untested","last_detail":"","last_test_at":null},{"channel":"wecom-aibot","label":"智能机器人","what":"长连接","configured":true,"enabled":true,"endpoint":"bot-id","secret_masked":"abc***","last_status":"sent","last_detail":"ok","last_test_at":"2026-12-29T01:00:00Z"}]}`)
		case r.Method == "PUT" && r.URL.Path == "/v1/tenants/TEN-X/connectors/channels/wecom":
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &putBody)
			fmt.Fprint(w, `{"channel":"wecom","label":"企微群","what":"群里接单","configured":true,"enabled":true,"endpoint":"https://qyapi.example/hook","secret_masked":"sec***","last_status":"untested","last_detail":"","last_test_at":null}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/connectors/channels/wecom/test":
			fmt.Fprint(w, `{"ok":true,"status":"sent","detail":"发送成功","channel":{"channel":"wecom","label":"企微群","what":"群里接单","configured":true,"enabled":true,"endpoint":"https://qyapi.example/hook","secret_masked":"sec***","last_status":"sent","last_detail":"发送成功","last_test_at":"2026-12-29T02:00:00Z"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	d, err := c.cosConnectorsFor("TEN-X")
	if err != nil {
		t.Fatalf("connectors: %v", err)
	}
	if d.Cards == nil || len(d.Cards.Connectors) != 1 || d.Cards.Connected != 1 || len(d.Channels.Channels) != 2 {
		t.Fatalf("decode = %+v", d)
	}
	card := d.Cards.Connectors[0]
	if card.ID != "packaging-source" || card.Setup.ModeLabel != "我们去拉它" || len(card.Setup.Need) != 1 {
		t.Fatalf("card decode = %+v", card)
	}
	saved, err := c.cosSaveConnectorChannelFor("TEN-X", "wecom", " https://qyapi.example/hook ", "", true)
	if err != nil || !saved.Configured || saved.Endpoint != "https://qyapi.example/hook" || !saved.Enabled {
		t.Fatalf("save = %+v err=%v", saved, err)
	}
	if putBody["endpoint"] != "https://qyapi.example/hook" || putBody["secret"] != "" || putBody["enabled"] != true {
		t.Fatalf("put body = %v", putBody)
	}
	testResp, err := c.cosTestConnectorChannelFor("TEN-X", "wecom")
	if err != nil || !testResp.OK || testResp.Status != "sent" || testResp.Channel == nil || testResp.Channel.LastStatus != "sent" {
		t.Fatalf("test = %+v err=%v", testResp, err)
	}
	if len(calls) != 4 {
		t.Fatalf("calls = %v", calls)
	}

	// 未配置渠道测试 422 原样透传
	srvErr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(422)
		fmt.Fprint(w, `{"detail":"CHANNEL_NOT_CONFIGURED: feishu 还没填地址","code":"CHANNEL_NOT_CONFIGURED"}`)
	}))
	defer srvErr.Close()
	cErr := &cosClient{base: srvErr.URL, hc: srvErr.Client()}
	_, err = cErr.cosTestConnectorChannelFor("TEN-X", "feishu")
	var he *cosHTTPError
	if !errors.As(err, &he) || he.Status != 422 || !strings.Contains(he.Msg, "CHANNEL_NOT_CONFIGURED") {
		t.Fatalf("422 err = %#v", err)
	}
}

func TestCosConnectorFormatters(t *testing.T) {
	if l, g := cosConnectorStatusLabel("connected"); l != "已连接" || !g {
		t.Errorf("connected = %q/%v", l, g)
	}
	if l, g := cosConnectorStatusLabel("available"); l != "可接入" || g {
		t.Errorf("available = %q/%v", l, g)
	}
	if l, d, g := cosConnectorTestStatusLabel("sent"); l != "测试成功" || d || !g {
		t.Errorf("sent = %q/%v/%v", l, d, g)
	}
	if l, d, g := cosConnectorTestStatusLabel("failed"); l != "测试失败" || !d || g {
		t.Errorf("failed = %q/%v/%v", l, d, g)
	}
	if l, d, g := cosConnectorTestStatusLabel("untested"); l != "未测试" || d || g {
		t.Errorf("untested = %q/%v/%v", l, d, g)
	}
	if got := cosConnectorChannelTitle(cosConnectorChannel{Channel: "wecom", Label: "企微群"}); got != "企微群 · 企业微信" {
		t.Errorf("title = %q", got)
	}
	if got := cosConnectorChannelTitle(cosConnectorChannel{Channel: "wecom"}); got != "企业微信" {
		t.Errorf("title fallback = %q", got)
	}
	if got := cosConnectorSecretPlaceholder(cosConnectorChannel{Configured: true, SecretMasked: "abc***"}); !strings.Contains(got, "留空=不改密钥") || !strings.Contains(got, "abc***") {
		t.Errorf("secret placeholder configured = %q", got)
	}
	if got := cosConnectorSecretPlaceholder(cosConnectorChannel{}); !strings.Contains(got, "密钥（可空") {
		t.Errorf("secret placeholder empty = %q", got)
	}
}

// ---- 数据同步审计 2026-12-30：渠道保存/测试失败的中文下一步文案 ----

func TestCosConnectorChannelErrTexts(t *testing.T) {
	cases := map[string]string{
		"wecom 还没填地址，先在「配置」里填":                          "渠道还没填地址：请先在上方填好地址与密钥并保存",
		"企业微信智能机器人还没填 Secret":                           "智能机器人还没填密钥",
		"被拒：HTTP 400 errcode=93000 invalid webhook url": "消息被渠道拒绝",
		"发不出去：ConnectTimeout timed out":                 "消息发不出去",
		"Endpoint must be an http(s) URL":               "地址格式不对",
	}
	for in, want := range cases {
		if got := cosHumanConnectorChannelText(in); !strings.Contains(got, want) {
			t.Errorf("cosHumanConnectorChannelText(%q) = %q, want contains %q", in, got, want)
		}
	}
	// 保存 422 且原文不是 http(s) 开头（后端回显用户输入）= 地址格式错误。
	if got := cosConnectorSaveErrText(cosErrf(422, "notaurl")); !strings.Contains(got, "地址格式不对") {
		t.Errorf("save 422 = %q", got)
	}
	if got := cosConnectorSaveErrText(cosErrf(422, "https://qyapi.example/hook")); !strings.Contains(got, "保存渠道失败") || strings.Contains(got, "地址格式不对") {
		t.Errorf("save 422 http = %q", got)
	}
	if got := cosConnectorSaveErrText(cosErrf(500, "boom")); !strings.Contains(got, "保存渠道失败") {
		t.Errorf("save 500 = %q", got)
	}
	if got := cosConnectorTestErrText(""); got != "测试失败" {
		t.Errorf("test empty = %q", got)
	}
	if got := cosConnectorTestErrText("被拒：HTTP 400 errcode=93000"); !strings.Contains(got, "测试失败：消息被渠道拒绝") {
		t.Errorf("test rejected = %q", got)
	}
	if got := cosConnectorTestErrText("wecom 还没填地址"); !strings.Contains(got, "还没填地址") {
		t.Errorf("test unconfigured = %q", got)
	}
}
