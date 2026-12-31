package app

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func cosWBTestPNGDataURL(t *testing.T, w, h int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 200, G: 80, B: 40, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

// 发送图片在线程里只落 200px 缩略预览：既不丢附件，也不让 3×5MB 原图撑破线程文件。
func TestCosWBImagePreviewDownscalesAndDecodes(t *testing.T) {
	dataURL := cosWBTestPNGDataURL(t, 600, 400)
	preview := cosWBImagePreview(dataURL)
	if !strings.HasPrefix(preview, "data:image/jpeg;base64,") {
		t.Fatalf("大图预览应为 jpeg data URL，got %.40q", preview)
	}
	raw, _, ok := cosWBDataURLBytes(preview)
	if !ok {
		t.Fatal("预览 data URL 解析失败")
	}
	src, err := ui.DecodeImage(raw)
	if err != nil {
		t.Fatalf("预览图片解码失败：%v", err)
	}
	w, h := ui.ImageSize(src)
	if w != 200 || h < 132 || h > 135 {
		t.Fatalf("预览尺寸 = %vx%v，want 200x133", w, h)
	}
	// 小图保留原 data URL（不重复压缩，保留 PNG 透明）。
	small := cosWBTestPNGDataURL(t, 20, 20)
	if got := cosWBImagePreview(small); got != small {
		t.Fatalf("小图应保留原图预览")
	}
	if got := cosWBImagePreview("not-a-data-url"); got != "" {
		t.Fatalf("非法 data URL 应返回空，got %q", got)
	}
}

// 已发送图片随消息保存/恢复：stored 里有小预览，runtime 重建解码缓存；图片消息可渲染/可落盘。
func TestCosWBChatImagesPersistAndRenderable(t *testing.T) {
	preview := cosWBImagePreview(cosWBTestPNGDataURL(t, 320, 240))
	m := cosWorkChatMsg{
		RoleKey: "运营经理", Role: "user", Text: "看这张", SentAt: time.Now().UnixMilli(),
		Images: []cosWBChatImage{{Name: "货损.png", Preview: preview}},
	}
	if !cosWBMsgRenderable(m) {
		t.Fatal("带图片的消息应可渲染")
	}
	stored, ok := cosWBMsgToStored(m)
	if !ok || len(stored.Images) != 1 || stored.Images[0].Name != "货损.png" || stored.Images[0].Preview != preview {
		t.Fatalf("落盘图片字段不对：ok=%v images=%+v", ok, stored.Images)
	}
	back := cosWBStoredToRuntime([]cosWBStoredMsg{stored})
	if len(back) != 1 || len(back[0].Images) != 1 || back[0].Images[0].Preview != preview {
		t.Fatalf("恢复图片字段不对：%+v", back)
	}
	if len(back[0].imageViews) != 1 || back[0].imageViews[0] == nil {
		t.Fatalf("恢复时应重建图片解码缓存：%+v", back[0].imageViews)
	}
	// 仅图片（无正文）的用户消息也应可落盘；发送端当前仍要求输入文字，后端 ChatIn 才收空题。
	only := cosWorkChatMsg{RoleKey: "运营经理", Role: "user", Images: []cosWBChatImage{{Name: "a.png", Preview: preview}}}
	if sm, ok := cosWBMsgToStored(only); !ok || len(sm.Images) != 1 {
		t.Fatalf("仅图片消息也应可落盘：ok=%v %+v", ok, sm)
	}
}
