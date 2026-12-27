package app

// 卸货确认守卫：data URL/base64 归一、图片上限、来料 row 的 links 判定（纯函数）。

import (
	"encoding/base64"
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
