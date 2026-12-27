package app

// 卸货确认守卫：data URL/base64 归一、图片上限、来料 row 的 links 判定（纯函数）。

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

func TestCosUnloadImageDataURL(t *testing.T) {
	if got := cosUnloadImageDataURL("data:image/png;base64,AAAA"); got != "data:image/png;base64,AAAA" {
		t.Fatalf("已是 data URL 应原样：%q", got)
	}
	if got := cosUnloadImageDataURL("  QUJD  "); got != "data:image/jpeg;base64,QUJD" {
		t.Fatalf("裸 base64 应补data URL：%q", got)
	}
}

func TestBase64Stripped(t *testing.T) {
	b := []byte("hello-image-bytes")
	du := "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b)
	got, err := base64Stripped(du)
	if err != nil || string(got) != string(b) {
		t.Fatalf("data URL 解出=%q err=%v", got, err)
	}
	out, err := base64Stripped(base64.StdEncoding.EncodeToString(b))
	if err != nil || string(out) != string(b) {
		t.Fatalf("裸 base64 解出=%q err=%v", out, err)
	}
}

func TestCosUnloadAddImageLimits(t *testing.T) {
	st := &cosUnloadState{}
	for i := 0; i < cosUnloadMaxImages; i++ {
		st.addImage("a.jpg", "data:image/jpeg;base64,QUJD")
	}
	if len(st.images) != cosUnloadMaxImages || st.err != "" {
		t.Fatalf("上限内应正常加入：n=%d err=%q", len(st.images), st.err)
	}
	st.addImage("dddd.jpg", "data:image/jpeg;base64,QUJD")
	if len(st.images) != cosUnloadMaxImages || st.err == "" {
		t.Fatalf("超 3 张应拒绝并提示：n=%d err=%q", len(st.images), st.err)
	}
	st2 := &cosUnloadState{}
	huge := "data:image/jpeg;base64," + strings.Repeat("A", cosUnloadMaxBytes+16)
	st2.addImage("big.jpg", huge)
	if len(st2.images) != 0 || st2.err == "" {
		t.Fatalf("超 8MB 应拒绝：n=%d err=%q", len(st2.images), st2.err)
	}
}

func TestCosUnloadCanManualHint(t *testing.T) {
	for _, out := range []string{"no_task_for_plate", "plate_unknown"} {
		if !cosUnloadCanManualHint(out) {
			t.Fatalf("%s 应给「改用手牌确认」入口", out)
		}
	}
	for _, out := range []string{"unload_pending_confirmation", "no_plate", "ok", ""} {
		if cosUnloadCanManualHint(out) {
			t.Fatalf("%s 不该给改手牌入口", out)
		}
	}
}

func TestCosIntentErr(t *testing.T) {
	// RFC7807 体：detail + code 原样展示
	err := cosIntentErr(403, []byte(`{"code":"FEATURE_NOT_AVAILABLE","detail":"当前工作区未启用该功能。"}`))
	if err == nil || !strings.Contains(err.Error(), "FEATURE_NOT_AVAILABLE") || !strings.Contains(err.Error(), "当前工作区未启用该功能") {
		t.Fatalf("403 detail 应原样：%v", err)
	}
	var he *cosHTTPError
	if !errors.As(err, &he) || he.Status != 403 {
		t.Fatalf("应类型化 403：%v", err)
	}
	// 409 不可确认
	err = cosIntentErr(409, []byte(`{"code":"INTENT_NOT_ELIGIBLE","detail":"车牌 鲁B40047T 当前没有在跑的卸货任务可标"}`))
	if err == nil || !strings.Contains(err.Error(), "INTENT_NOT_ELIGIBLE") {
		t.Fatalf("409 detail 应原样：%v", err)
	}
	// 非 JSON 体：原文兜底
	err = cosIntentErr(500, []byte("boom"))
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("非 JSON 体应原文兜底：%v", err)
	}
}
