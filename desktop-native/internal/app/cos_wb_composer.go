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
// 回形针选 PDF/Excel → ChatIn.attachments（≤3 个；单文件 ≤8MB，见 cos_wb_attachments.go）；
// 发送图片时带 image_purpose=other（后端 ChatIn 既有字段，避免被当卸货照生成确认卡）。
// 模型名只显示响应真实值（ChatIn 没有 per-request model，不做假下拉）。
// 后端没有语音输入协议，本版不放麦克风假按钮。

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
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
				cosWBAddImageBytes(wb, name, b)
			}
		})
	}()
}

func cosWBImageMimeType(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	}
	return ""
}

// cosWBAddImageBytes 把一张图片字节加入待发（真实 base64 data URL + 缩略图）；
// 与选图同一口径：≤3 张、单张 ≤5MB、仅 png/jpg/webp/gif；不合规只写 attachErr，不塞半截。
func cosWBAddImageBytes(wb *cosWBState, name string, b []byte) bool {
	if wb == nil {
		return false
	}
	if len(wb.images) >= cosWBMaxImages {
		wb.attachErr = fmt.Sprintf("最多 %d 张图片", cosWBMaxImages)
		return false
	}
	if len(b) == 0 {
		wb.attachErr = name + " 是空文件，未添加"
		return false
	}
	if len(b) > cosWBMaxImageBytes {
		wb.attachErr = name + " 超过 5MB，请压缩后再试"
		return false
	}
	mt := cosWBImageMimeType(name)
	if mt == "" {
		wb.attachErr = name + " 不是支持的图片格式（png / jpg / webp / gif）"
		return false
	}
	wb.images = append(wb.images, "data:"+mt+";base64,"+base64.StdEncoding.EncodeToString(b))
	wb.imageNames = append(wb.imageNames, name)
	var thumb ui.ImageSource
	if img, derr := ui.DecodeImage(b); derr == nil {
		thumb = img
	}
	wb.imageThumbs = append(wb.imageThumbs, thumb)
	return true
}

// cosWBAppendImageFiles 读取并添加若干本地图片文件（仅图片）；返回新增条数与警告。
// 拖入/粘贴的文件分流见 cos_wb_attachments.go 的 cosWBAppendFiles（图片 + PDF/Excel）。
func cosWBAppendImageFiles(wb *cosWBState, files []string) (int, string) {
	if wb == nil {
		return 0, "会话未就绪"
	}
	added, warn := 0, ""
	for _, f := range files {
		name := filepath.Base(f)
		if cosWBImageMimeType(name) == "" {
			warn = "只支持图片（png / jpg / webp / gif）；其它文件暂不支持"
			continue
		}
		if len(wb.images) >= cosWBMaxImages {
			warn = fmt.Sprintf("最多 %d 张图片", cosWBMaxImages)
			break
		}
		b, rerr := os.ReadFile(f)
		if rerr != nil {
			warn = "读图失败：" + name
			continue
		}
		if cosWBAddImageBytes(wb, name, b) {
			added++
		} else {
			warn = wb.attachErr
		}
	}
	return added, warn
}

// cosWBOnPaste 工作台输入框粘贴：剪贴板里的文件/图片按扩展名分流到图片或 PDF/Excel 附件；
// 纯文本返回 false 走默认粘贴；不支持的附件类型如实提示。
func (a *App) cosWBOnPaste(c *ui.Context, s *cosPanel) func(string) bool {
	return func(text string) bool {
		if c == nil {
			return false
		}
		wb := cosWBGet()
		if wb == nil {
			return false
		}
		svc := c.Services()
		if files, err := svc.ReadClipboardData(transfer.FileList, transfer.URIList).Files(); err == nil && len(files) > 0 {
			if wb.busy {
				wb.attachErr = "正在回答：图片或附件请等本轮结束后再粘贴"
				return true
			}
			added, warn := cosWBAppendFiles(wb, files)
			if added > 0 {
				wb.attachErr = ""
			}
			if warn != "" {
				wb.attachErr = warn
			}
			return true
		}
		if data, err := svc.ReadClipboardData(transfer.PNG).Read(transfer.PNG); err == nil && len(data) > 0 {
			if wb.busy {
				wb.attachErr = "正在回答：图片请等本轮结束后再粘贴"
				return true
			}
			if cosWBAddImageBytes(wb, "clipboard.png", data) {
				wb.attachErr = ""
			}
			return true
		}
		return false
	}
}

// cosWBDropFiles 工作台输入框拖入文件：图片与 PDF/Excel 按扩展名分流；其它类型如实提示。
func (a *App) cosWBDropFiles(s *cosPanel, paths []string) {
	if s == nil || len(paths) == 0 {
		return
	}
	wb := cosWBGet()
	if wb == nil {
		return
	}
	if wb.busy {
		wb.attachErr = "正在回答：图片或附件请等本轮结束后再拖入"
		return
	}
	a.cosMutateState(s, func() {
		added, warn := cosWBAppendFiles(wb, paths)
		if added > 0 {
			wb.attachErr = ""
		}
		if warn != "" {
			wb.attachErr = warn
		}
	})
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
	if len(wb.images) == 0 {
		wb.imagePurpose = ""
	}
	wb.attachErr = ""
}

// cosWBComposerImages 待发图片预览（Orca：输入框内编辑区上方的附件预览行，可移除）。
func (a *App) cosWBComposerImages(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState) {
	if wb == nil || len(wb.images) == 0 {
		return
	}
	// Orca NativeChatComposerField 的 ComposerAttachmentRow：图片托盘在输入区上方、
	// 56px 预览（size-14）+ 编号（#1…）+ 移除钮；这里保持真实上限 3 张，不自造上传/重排。
	ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(8).Padding(4, 4, 4, 4).AlignItems(ui.End).Children(func() {
		for i := range wb.images {
			i := i
			tile := ui.Column(c).Shrink(0).AlignItems(ui.Center).Gap(2)
			tile.Children(func() {
				var thumb ui.ImageSource
				if i < len(wb.imageThumbs) {
					thumb = wb.imageThumbs[i]
				}
				if thumb != nil {
					ui.Image(c, thumb).Size(56, 56).Fit(ui.Cover).Radius(8)
				} else {
					ui.Box(c).Size(56, 56).Radius(8).Background(p.Muted)
				}
				ui.Row(c).AlignItems(ui.Center).Gap(3).Children(func() {
					ui.Text(c, fmt.Sprintf("图片 #%d", i+1)).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1)
					if (ghostIcon{w: 18, radius: 5, icon: 9, fg: p.MutedForeground,
						hoverBg: p.Muted.Alpha(0.5)}).build(c, p, luX, "移除图片").Clicked() {
						a.cosWBRemoveImage(i)
					}
				})
			})
		}
	})
}
