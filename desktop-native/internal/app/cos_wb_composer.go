package app

// 统一工作台会话 composer 的 Orca 对齐件（2026-12-30）。
//
// 对照 /tmp/orca-src/src/renderer/src/components/native-chat/composer/：
//   - editor/NativeChatComposerField.tsx：rounded-xl 外框 + p-1.5，编辑器在框内，
//     操作条在底部（左：+ 附件；右：模型选择器 / 语音 / 圆形发送）。
//   - controls/NativeChatComposerActions.tsx：attach 在左组，model/dictation/send 在右组。
//   - controls/NativeChatComposerSendStopButton.tsx：圆形主按钮，ArrowUp 图标。
//   - NativeChatComposerField 外层 mx-auto max-w-(--chat-content-max-width)（46rem=736）。
//
// 只做真实能力：+ 选图片 → ChatIn.images（后端上限 3 张；单张 ≤5MB，超限如实拒绝），
// 发送时带 image_purpose=other（后端 ChatIn 既有字段，避免被当卸货照生成确认卡）。
// 模型名只显示响应真实值（ChatIn 没有 per-request model，不做假下拉）。
// 后端没有语音输入协议，本版不放麦克风假按钮。

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	cosWBMaxImages     = 3
	cosWBMaxImageBytes = 5 << 20
)

// lucide 的 Plus / ArrowUp（与 Orca 按钮同形；lucide_gen.go 是生成的，不直接改它）。
var (
	cosICPlus    = lucide(`<path d="M5 12h14"/><path d="M12 5v14"/>`)
	cosICArrowUp = lucide(`<path d="m5 12 7-7 7 7"/><path d="M12 19V5"/>`)
)

// cosWBPickImages 选图片：mygo.Dialog.Open（web 端走浏览器 <input type=file> + 虚拟 FS，
// 桌面端走系统面板）。只收 png/jpg/jpeg/webp/gif；超 3 张 / 超 5MB 如实提示，不塞半截。
func (a *App) cosWBPickImages(s *cosPanel) {
	wb := cosWBGet()
	if wb.busy {
		return
	}
	if len(wb.images) >= cosWBMaxImages {
		wb.attachErr = fmt.Sprintf("最多 %d 张图片", cosWBMaxImages)
		return
	}
	if a.win == nil {
		wb.attachErr = "文件选择不可用：窗口未就绪"
		return
	}
	win := a.win
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:   win,
			Multiple: true,
			Filters: []mygo.FileFilter{{
				Name:       "图片",
				Extensions: []string{"png", "jpg", "jpeg", "webp", "gif"},
			}},
		})
		if err != nil {
			a.cosMutateState(s, func() { cosWBGet().attachErr = "选图失败：" + err.Error() })
			return
		}
		if len(paths) == 0 {
			return
		}
		a.cosMutateState(s, func() {
			wb := cosWBGet()
			wb.attachErr = ""
			for _, path := range paths {
				if len(wb.images) >= cosWBMaxImages {
					wb.attachErr = fmt.Sprintf("最多 %d 张图片", cosWBMaxImages)
					break
				}
				name := filepath.Base(path)
				b, err := os.ReadFile(path)
				if err != nil {
					wb.attachErr = "读图失败：" + name
					continue
				}
				if len(b) > cosWBMaxImageBytes {
					wb.attachErr = name + " 超过 5MB，请压缩后再试"
					continue
				}
				mt := ""
				switch strings.ToLower(filepath.Ext(name)) {
				case ".png":
					mt = "image/png"
				case ".jpg", ".jpeg":
					mt = "image/jpeg"
				case ".webp":
					mt = "image/webp"
				case ".gif":
					mt = "image/gif"
				default:
					wb.attachErr = name + " 不是支持的图片格式（png / jpg / webp / gif）"
					continue
				}
				wb.images = append(wb.images, "data:"+mt+";base64,"+base64.StdEncoding.EncodeToString(b))
				wb.imageNames = append(wb.imageNames, name)
				var thumb ui.ImageSource
				if img, derr := ui.DecodeImage(b); derr == nil {
					thumb = img
				}
				wb.imageThumbs = append(wb.imageThumbs, thumb)
			}
		})
	}()
}

// cosWBRemoveImage 移除第 i 张待发图片（下标越界忽略）。
func (a *App) cosWBRemoveImage(i int) {
	wb := cosWBGet()
	if i < 0 || i >= len(wb.images) {
		return
	}
	wb.images = append(wb.images[:i], wb.images[i+1:]...)
	if i < len(wb.imageNames) {
		wb.imageNames = append(wb.imageNames[:i], wb.imageNames[i+1:]...)
	}
	if i < len(wb.imageThumbs) {
		wb.imageThumbs = append(wb.imageThumbs[:i], wb.imageThumbs[i+1:]...)
	}
	wb.attachErr = ""
}

// cosWBComposerImages 待发图片预览（Orca：输入框内编辑区上方的附件预览行，可移除）。
func (a *App) cosWBComposerImages(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState) {
	if wb == nil || len(wb.images) == 0 {
		return
	}
	ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Padding(2, 4, 2, 4).AlignItems(ui.Center).Children(func() {
		for i := range wb.images {
			i := i
			tile := ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(2)
			tile.Children(func() {
				var thumb ui.ImageSource
				if i < len(wb.imageThumbs) {
					thumb = wb.imageThumbs[i]
				}
				if thumb != nil {
					ui.Image(c, thumb).Size(44, 44).Fit(ui.Cover).Radius(6)
				} else {
					ui.Box(c).Size(44, 44).Radius(6).Background(p.Muted)
				}
				if (ghostIcon{w: 20, radius: 6, icon: 9, fg: p.MutedForeground,
					hoverBg: p.Muted.Alpha(0.5)}).build(c, p, luX, "移除图片").Clicked() {
					a.cosWBRemoveImage(i)
				}
			})
		}
	})
}
