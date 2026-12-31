package app

// 聊天图片附件的线程内预览（2026-12-31）：
//   - 发送给模型的原图仍走 ChatIn.images（≤3 张、单张 ≤5MB）；线程文件只保存
//     200px JPEG 缩略预览，避免 3×5MB data URL 撑破 1MiB 线程文件/浏览器存储。
//   - 预览解码失败时该条不落盘（渲染失败不崩，原图仍已随请求发出）。
//   - 不伪造图片；只处理真实选中的本地图片。

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"strings"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	_ "image/gif"
	_ "image/png"

	"github.com/egoist/mygo/ui"
)

const (
	cosWBChatPreviewSide  = 200
	cosWBChatPreviewQual  = 70
	cosWBChatPreviewSmall = 48 << 10 // 已很小且尺寸不大时保留原图（png/gif 透明仍正常）
)

func cosWBDataURLBytes(dataURL string) ([]byte, string, bool) {
	comma := strings.IndexByte(dataURL, ',')
	if comma <= 0 || !strings.HasPrefix(dataURL, "data:image/") {
		return nil, "", false
	}
	meta := dataURL[:comma]
	if !strings.Contains(meta, ";base64") {
		return nil, "", false
	}
	b, err := base64.StdEncoding.DecodeString(dataURL[comma+1:])
	if err != nil {
		return nil, "", false
	}
	return b, meta, true
}

// cosWBImagePreview 生成可落盘、可渲染的小预览 data URL；解码失败返回空串。
func cosWBImagePreview(dataURL string) string {
	raw, _, ok := cosWBDataURLBytes(dataURL)
	if !ok {
		return ""
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil || img == nil {
		return ""
	}
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return ""
	}
	// 小图且原文件很小：保留原图（PNG/GIF 透明不丢），不重复压缩。
	if len(raw) <= cosWBChatPreviewSmall && b.Dx() <= cosWBChatPreviewSide*2 && b.Dy() <= cosWBChatPreviewSide*2 {
		return dataURL
	}
	scale := float64(cosWBChatPreviewSide) / float64(max(b.Dx(), b.Dy()))
	if scale > 1 {
		scale = 1
	}
	w := max(1, int(float64(b.Dx())*scale+0.5))
	h := max(1, int(float64(b.Dy())*scale+0.5))
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	// JPEG 无 alpha：透明区域先铺白底，避免黑块。
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dst.SetRGBA(x, y, color.RGBA{255, 255, 255, 255})
		}
	}
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), img, b, xdraw.Over, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: cosWBChatPreviewQual}); err != nil {
		return ""
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

// cosWBChatImageViews 把已保存的预览解码成 ui.ImageSource；长度与 Images 对齐，
// 解码失败的位为 nil（调用方跳过），渲染时不重复解码。
func cosWBChatImageViews(images []cosWBChatImage) []ui.ImageSource {
	if len(images) == 0 {
		return nil
	}
	out := make([]ui.ImageSource, len(images))
	for i := range images {
		raw, _, ok := cosWBDataURLBytes(images[i].Preview)
		if !ok {
			continue
		}
		if src, err := ui.DecodeImage(raw); err == nil {
			out[i] = src
		}
	}
	return out
}

// cosWBUserImages 用户气泡里的已发送图片缩略图（真实选图预览；不进助手正文）。
// 保留图片文件名工具提示；解码失败的位直接跳过，不画占位假图。
func (a *App) cosWBUserImages(c *ui.Context, m cosWorkChatMsg) {
	if len(m.Images) == 0 {
		return
	}
	views := m.imageViews
	if len(views) == 0 {
		views = cosWBChatImageViews(m.Images)
	}
	ui.Row(c).FillWidth().Wrap().Gap(6).Margin(0, 0, 4, 0).Children(func() {
		for i := range m.Images {
			if i >= len(views) || views[i] == nil {
				continue
			}
			img := ui.Image(c, views[i]).Size(64, 64).Fit(ui.Cover).Radius(6)
			if name := strings.TrimSpace(m.Images[i].Name); name != "" {
				img.Tooltip(name)
			}
		}
	})
}
