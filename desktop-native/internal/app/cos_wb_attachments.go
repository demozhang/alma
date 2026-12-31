package app

// 工作台 PDF / Excel 附件（2026-12-31）：
//   - 待发附件只在本机内存保存 base64，随本轮 ChatIn.attachments 发送；线程仅存元数据，不落盘原文件/正文。
//   - 仅支持 .pdf / .xlsx / .xlsm；最多 3 个、单文件 ≤8MB（后端同样校验）。解析在后端真实完成，前端不猜测内容。
//   - 选择/拖入/粘贴统一口径；超限/格式不支持只写 attachErr，不塞半截。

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
	cosWBMaxAttachments     = 3
	cosWBMaxAttachmentBytes = 8 << 20
)

// cosWBPendingAttachment 待发附件（base64 原文只在发送前内存中存在；不序列化进线程）。
type cosWBPendingAttachment struct {
	Name   string
	Bytes  int
	Base64 string
}

// cosWBChatAttachment 后端返回/线程持久化的附件元数据（不含正文与 base64）。
type cosWBChatAttachment struct {
	Filename       string `json:"filename"`
	Type           string `json:"type,omitempty"`
	Extension      string `json:"extension,omitempty"`
	Bytes          int    `json:"bytes,omitempty"`
	Chars          int    `json:"chars,omitempty"`
	ExtractedChars int    `json:"extracted_chars,omitempty"`
	Truncated      bool   `json:"truncated,omitempty"`
	PageCount      int    `json:"page_count,omitempty"`
	PagesRead      int    `json:"pages_read,omitempty"`
	SheetCount     int    `json:"sheet_count,omitempty"`
	SheetsRead     int    `json:"sheets_read,omitempty"`
	RowsPerSheet   int    `json:"rows_per_sheet,omitempty"`
}

// cosWBAttachmentExt 返回小写扩展名（仅 PDF/Excel 可作对话附件）。
func cosWBAttachmentExt(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".pdf", ".xlsx", ".xlsm":
		return ext
	}
	return ""
}

func cosWBFormatBytes(n int) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1<<20 {
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

func cosWBAttachmentLabel(at cosWBChatAttachment) string {
	ext := strings.ToUpper(strings.TrimPrefix(at.Extension, "."))
	if ext == "" {
		ext = strings.ToUpper(strings.TrimPrefix(filepath.Ext(at.Filename), "."))
	}
	parts := make([]string, 0, 3)
	if ext != "" {
		parts = append(parts, ext)
	}
	if at.Bytes > 0 {
		parts = append(parts, cosWBFormatBytes(at.Bytes))
	}
	if at.Truncated {
		parts = append(parts, "已截断")
	}
	return strings.Join(parts, " · ")
}

// cosWBPickFiles 选择 PDF / Excel：mygo.Dialog.Open（web 端走浏览器文件选择器）。
func (a *App) cosWBPickFiles(s *cosPanel) {
	wb := cosWBGet()
	if wb == nil || wb.busy {
		return
	}
	if len(wb.attachments) >= cosWBMaxAttachments {
		wb.attachErr = fmt.Sprintf("最多 %d 个附件", cosWBMaxAttachments)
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
				Name:       "PDF / Excel",
				Extensions: []string{"pdf", "xlsx", "xlsm"},
			}},
		})
		if err != nil {
			a.cosMutateState(s, func() { cosWBGet().attachErr = "选择文件失败：" + err.Error() })
			return
		}
		if len(paths) == 0 {
			return
		}
		a.cosMutateState(s, func() {
			wb := cosWBGet()
			wb.attachErr = ""
			for _, path := range paths {
				if len(wb.attachments) >= cosWBMaxAttachments {
					wb.attachErr = fmt.Sprintf("最多 %d 个附件", cosWBMaxAttachments)
					break
				}
				name := filepath.Base(path)
				b, rerr := os.ReadFile(path)
				if rerr != nil {
					wb.attachErr = "读取文件失败：" + name
					continue
				}
				cosWBAddAttachmentBytes(wb, name, b)
			}
		})
	}()
}

// cosWBAddAttachmentBytes 把一个真实文件的字节加入待发：≤3 个、单文件 ≤8MB、仅 PDF/xlsx/xlsm。
func cosWBAddAttachmentBytes(wb *cosWBState, name string, b []byte) bool {
	if wb == nil {
		return false
	}
	if len(wb.attachments) >= cosWBMaxAttachments {
		wb.attachErr = fmt.Sprintf("最多 %d 个附件", cosWBMaxAttachments)
		return false
	}
	if len(b) == 0 {
		wb.attachErr = name + " 是空文件，未添加"
		return false
	}
	if len(b) > cosWBMaxAttachmentBytes {
		wb.attachErr = name + " 超过 8MB，请压缩或拆分后再试"
		return false
	}
	if cosWBAttachmentExt(name) == "" {
		wb.attachErr = name + " 不是支持的文件格式（PDF / xlsx / xlsm）"
		return false
	}
	wb.attachments = append(wb.attachments, cosWBPendingAttachment{
		Name:   filepath.Base(name),
		Bytes:  len(b),
		Base64: base64.StdEncoding.EncodeToString(b),
	})
	return true
}

// cosWBAppendFiles 读取并添加若干本地文件（拖入/粘贴共用）：图片与 PDF/Excel 分流，
// 其它类型如实提示；各类各自遵守上限，不因一种文件不可加而丢掉另一种。
func cosWBAppendFiles(wb *cosWBState, files []string) (int, string) {
	if wb == nil {
		return 0, "会话未就绪"
	}
	added, warn := 0, ""
	for _, f := range files {
		name := filepath.Base(f)
		switch {
		case cosWBImageMimeType(name) != "":
			if len(wb.images) >= cosWBMaxImages {
				warn = fmt.Sprintf("最多 %d 张图片", cosWBMaxImages)
				continue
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
		case cosWBAttachmentExt(name) != "":
			if len(wb.attachments) >= cosWBMaxAttachments {
				warn = fmt.Sprintf("最多 %d 个附件", cosWBMaxAttachments)
				continue
			}
			b, rerr := os.ReadFile(f)
			if rerr != nil {
				warn = "读取文件失败：" + name
				continue
			}
			if cosWBAddAttachmentBytes(wb, name, b) {
				added++
			} else {
				warn = wb.attachErr
			}
		default:
			warn = "只支持图片（png / jpg / webp / gif）和 PDF / Excel 文件（.pdf / .xlsx / .xlsm）；其它文件暂不支持"
		}
	}
	return added, warn
}

// cosWBRemoveAttachment 移除第 i 个待发附件（越界忽略）。
func (a *App) cosWBRemoveAttachment(i int) {
	wb := cosWBGet()
	if wb == nil || i < 0 || i >= len(wb.attachments) {
		return
	}
	wb.attachments = append(wb.attachments[:i], wb.attachments[i+1:]...)
	wb.attachErr = ""
}

// cosWBComposerAttachments 待发附件 chip（输入框内编辑区上方，可移除）。
func (a *App) cosWBComposerAttachments(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState) {
	if wb == nil || len(wb.attachments) == 0 {
		return
	}
	ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Padding(2, 4, 2, 4).AlignItems(ui.Center).Children(func() {
		for i := range wb.attachments {
			i := i
			at := wb.attachments[i]
			ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(4).Padding(4, 6).
				Radius(8).Border(1, p.Border).Background(p.Card).Children(func() {
				ui.Icon(c, luFileDiff).Size(13, 13).TextColor(p.MutedForeground).Shrink(0)
				ui.Text(c, cosChatStreamClip(at.Name, 28)).FontSize(textXs).TextColor(p.Foreground).
					MaxLines(1).Ellipsis("…")
				ui.Text(c, cosWBFormatBytes(at.Bytes)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				if (ghostIcon{w: 20, radius: 6, icon: 9, fg: p.MutedForeground,
					hoverBg: p.Muted.Alpha(0.5)}).build(c, p, luX, "移除附件").Clicked() {
					a.cosWBRemoveAttachment(i)
				}
			})
		}
	})
}

// cosWBUserAttachments 用户气泡里的已发送附件元数据（文件名/类型/大小/是否截断），不含正文。
func (a *App) cosWBUserAttachments(c *ui.Context, p *theme.Palette, m cosWorkChatMsg) {
	if len(m.Attachments) == 0 {
		return
	}
	ui.Row(c).Wrap().Gap(6).Margin(0, 0, 4, 0).Children(func() {
		for _, at := range m.Attachments {
			label := cosChatStreamClip(at.Filename, 40)
			if meta := cosWBAttachmentLabel(at); meta != "" {
				label += " · " + meta
			}
			ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(4).Padding(3, 6).
				Radius(7).Background(p.ChatUserBg).Border(1, p.Border).Children(func() {
				ui.Icon(c, luFileDiff).Size(12, 12).TextColor(p.ChatUserFg.Alpha(0.75)).Shrink(0)
				ui.Text(c, label).FontSize(textXs).TextColor(p.ChatUserFg).MaxLines(1).Ellipsis("…")
			})
		}
	})
}
