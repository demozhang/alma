package app

// COS「卸货确认（照片→审批）」+ 客户群来料只读列表（2026-12-28，创始人原话：
// 「这儿不能操作的话 运营要同时上多个平台 比较麻烦」「这个最好能操作，要不来回跳转」）。
//
// 真值（值班实测 + commitment-os core/app/api/intake.py 读码复核）：
//   POST /v1/tenants/{t}/intake/image-unload
//     body: {channel:"console", images:[dataURL 或 base64]（1..3 张，单张 ≤8MB）}
//     返回 {outcome, missing, links:{approval_id, plate_no, vehicle_code, task_id}, reply_text}
//     outcome="unload_pending_confirmation" = 识别到车牌+匹配到在跑任务 → 已生成
//       trip.unload 待批（links.approval_id）——批准走既有审批口（cosDecide），客户端不新造写口
//     outcome="no_plate"/"plate_unknown"/"no_task_for_plate"/"plate_mismatch"… → 如实展示 reply_text
//   GET /v1/tenants/{t}/intake/messages?limit=N
//     → {"messages":[{id, channel, sender, text, intent, outcome, reply_text, links, missing, created_at}]}
//     （实测 outcome 有 no_task_for_plate/plate_mismatch/not_found 等多种，一律原样显示）
//
// 红线：发起由人点按钮（不是 agent 自动）；批准仍是人走审批线；不新造写口。

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	cosUnloadMaxImages = 3
	cosUnloadMaxBytes  = 8 * 1024 * 1024 // 单张 ≤8MB（端点约定）
)

type cosUnloadLinks struct {
	ApprovalID  string `json:"approval_id"`
	PlateNo     string `json:"plate_no"`
	VehicleCode string `json:"vehicle_code"`
	TaskID      string `json:"task_id"`
}

type cosUnloadResult struct {
	Outcome   string         `json:"outcome"`
	Missing   []string       `json:"missing"`
	Links     cosUnloadLinks `json:"links"`
	ReplyText string         `json:"reply_text"`
	Intent    string         `json:"intent"`
	MessageID string         `json:"message_id"`
	Duplicate bool           `json:"duplicate"`
}

type cosIntakeMsg struct {
	ID        string         `json:"id"`
	Channel   string         `json:"channel"`
	Sender    string         `json:"sender"`
	Text      string         `json:"text"`
	Intent    string         `json:"intent"`
	Outcome   string         `json:"outcome"`
	ReplyText string         `json:"reply_text"`
	Links     cosUnloadLinks `json:"links"`
	Missing   []string       `json:"missing"`
	CreatedAt string         `json:"created_at"`
}

type cosUnloadState struct {
	open    bool
	busy    bool
	err     string
	images  []string // 已选照片 data URL（≤3）
	names   []string // 对应文件名（展示用）
	thumbs  []ui.ImageSource
	pasteIn string // 粘贴框（data URL / base64）
	result  *cosUnloadResult
	// 客户群来料
	msgLoading bool
	msgErr     string
	msgs       []cosIntakeMsg
	msgLoaded  bool
	// ③ 按车牌确认（手动，cos_unload_plate.go）
	plateIn      string
	platePrev    *cosUnloadPreview
	platePrevNo  string // 预览时的车牌（改了车牌=预览失效）
	plateBusy    bool
	plateSubBusy bool
	plateErr     string
	plateResult  *cosUnloadIntentResult
}

var cosUnloadSt *cosUnloadState

func cosUnloadGet() *cosUnloadState {
	if cosUnloadSt == nil {
		cosUnloadSt = &cosUnloadState{}
	}
	return cosUnloadSt
}

// intakeMessages GET /v1/tenants/{t}/intake/messages?limit=（只读）。
func (c *cosClient) intakeMessages(limit int) ([]cosIntakeMsg, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	if limit < 1 || limit > 200 {
		limit = 20
	}
	resp, err := c.do("GET", fmt.Sprintf("/v1/tenants/%s/intake/messages?limit=%d", tenant, limit), nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, cosErrf(resp.StatusCode, "群消息拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out struct {
		Messages []cosIntakeMsg `json:"messages"`
	}
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return out.Messages, nil
}

// intakeImageUnload POST /intake/image-unload：照片 → 识别 → 生成 trip.unload 待批。
// 这是人点按钮触发的既有写口（不是新造），批准仍走审批线（cosDecide）。
func (c *cosClient) intakeImageUnload(images []string) (*cosUnloadResult, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	body, _ := json.Marshal(map[string]any{"channel": "console", "images": images})
	resp, err := c.do("POST", "/v1/tenants/"+tenant+"/intake/image-unload", body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b := make([]byte, 400)
		n, _ := resp.Body.Read(b)
		msg := strings.TrimSpace(string(b[:n]))
		return nil, cosErrf(resp.StatusCode, "发起失败（HTTP %d）：%s", resp.StatusCode, msg)
	}
	var out cosUnloadResult
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// cosUnloadAddImage 追加一张照片（data URL）；超 3 张 / 超 8MB 如实拒绝。
func (st *cosUnloadState) addImage(name, dataURL string) {
	if len(st.images) >= cosUnloadMaxImages {
		st.err = fmt.Sprintf("最多 %d 张照片", cosUnloadMaxImages)
		return
	}
	if len(dataURL) > cosUnloadMaxBytes {
		st.err = fmt.Sprintf("%s 超过 8MB，请压缩后再试", name)
		return
	}
	st.err = ""
	st.images = append(st.images, dataURL)
	st.names = append(st.names, name)
	if b, err := base64Stripped(dataURL); err == nil {
		if img, err := ui.DecodeImage(b); err == nil {
			st.thumbs = append(st.thumbs, img)
		} else {
			st.thumbs = append(st.thumbs, nil)
		}
	} else {
		st.thumbs = append(st.thumbs, nil)
	}
}

// base64Stripped 取 data URL 的字节（无 data URL 前缀按 base64 解）。
func base64Stripped(dataURL string) ([]byte, error) {
	if i := strings.Index(dataURL, ","); i >= 0 && strings.HasPrefix(dataURL, "data:") {
		dataURL = dataURL[i+1:]
	}
	return base64.StdEncoding.DecodeString(strings.TrimSpace(dataURL))
}

// cosUnloadImageDataURL 把粘贴文本变成 data URL（已是 data URL 原样；base64 → jpeg）。
func cosUnloadImageDataURL(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "data:image/") {
		return s
	}
	return "data:image/jpeg;base64," + s
}

// cosUnloadPickFiles 选照片（同一 mygo.Dialog.Open 多选，同「添加文件」路数）。
func (a *App) cosUnloadPickFiles(s *cosPanel) {
	if a.win == nil {
		return
	}
	win := a.win
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Multiple: true})
		if err != nil || len(paths) == 0 {
			return
		}
		a.cosMutateState(s, func() {
			st := cosUnloadGet()
			for _, pth := range paths {
				b, err := os.ReadFile(pth)
				if err != nil {
					st.err = "读文件失败：" + filepath.Base(pth)
					continue
				}
				if strings.HasPrefix(pth, "/") == false {
					continue
				}
				mt := "image/jpeg"
				switch strings.ToLower(filepath.Ext(pth)) {
				case ".png":
					mt = "image/png"
				case ".webp":
					mt = "image/webp"
				case ".gif":
					mt = "image/gif"
				}
				du := "data:" + mt + ";base64," + base64.StdEncoding.EncodeToString(b)
				st.addImage(filepath.Base(pth), du)
			}
		})
	}()
}

// cosUnloadSubmit 「识别并发起」→ POST image-unload → 结果如实落面板。
func (a *App) cosUnloadSubmit(s *cosPanel) {
	st := cosUnloadGet()
	if st.busy || len(st.images) == 0 {
		return
	}
	c := s.client
	if c == nil {
		st.err = "COS 客户端未就绪"
		return
	}
	imgs := append([]string{}, st.images...)
	st.busy, st.err, st.result = true, "", nil
	go func() {
		res, err := c.intakeImageUnload(imgs)
		a.cosMutateState(s, func() {
			st.busy = false
			if err != nil {
				st.err = err.Error()
				return
			}
			st.result = res
			if res.Outcome == "unload_pending_confirmation" && res.Links.ApprovalID != "" {
				// 待批列表刷新（新生成的 trip.unload 待批要能去审批）。
				a.cosRefreshMain(s)
				st.msgLoaded = false // 下次展开来料重拉
			}
		})
	}()
}

// cosUnloadLoadMessages 拉客户群最近来料（只读）。
func (a *App) cosUnloadLoadMessages(s *cosPanel) {
	st := cosUnloadGet()
	if st.msgLoading {
		return
	}
	c := s.client
	if c == nil {
		return
	}
	st.msgLoading, st.msgErr = true, ""
	go func() {
		msgs, err := c.intakeMessages(20)
		a.cosMutateState(s, func() {
			st.msgLoading = false
			if err != nil {
				st.msgErr = err.Error()
				return
			}
			st.msgs, st.msgErr, st.msgLoaded = msgs, "", true
		})
	}()
}

// cosUnloadPanel 卸货确认面板（两段：①照片发起 ②客户群最近来料只读）。
func (a *App) cosUnloadPanel(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosUnloadGet()
	if !st.open {
		return
	}
	if !st.msgLoaded && !st.msgLoading && st.msgErr == "" {
		a.cosUnloadLoadMessages(s)
	}
	ui.Column(c.Key("cos-unload")).FillWidth().Shrink(0).Margin(8, 12, 4, 12).Padding(10).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		// 头：标题 + 收起（卡右上角小文字钮）。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, "卸货确认（照片）").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1)
			cl := ui.ButtonBase(c.Key("unload-close")).Shrink(0).Label("收起")
			cl.Children(func() { ui.Text(c, "收起").FontSize(textXs).TextColor(p.MutedForeground) })
			if cl.Clicked() {
				st.open = false
			}
		})
		ui.Text(c, "① 贴照片发起：选一张车牌照片（≤3 张，≤8MB/张）→ 识别并发起卸货确认审批（生成待批后去审批里批）").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		// 已选照片行（缩略 + 移除）
		if len(st.images) > 0 {
			ui.Row(c).FillWidth().Wrap().Gap(6).Margin(6, 0, 0, 0).AlignItems(ui.Center).Children(func() {
				for i := range st.images {
					i := i
					tile := ui.Column(c).Shrink(0).AlignItems(ui.Center)
					tile.Children(func() {
						if i < len(st.thumbs) && st.thumbs[i] != nil {
							ui.Image(c, st.thumbs[i]).Size(48, 48).Fit(ui.Cover)
						} else {
							ui.Box(c).Size(48, 48).Radius(radiusXs).Background(p.Muted)
						}
						ui.Text(c, cosDiagClip(st.names[i], 12)).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1)
						rm := ui.ButtonBase(c.Key(fmt.Sprintf("unload-rm-%d", i))).Shrink(0).Label("移除")
						rm.Children(func() { ui.Text(c, "移除").FontSize(textXs).TextColor(p.MutedForeground) })
						if rm.Clicked() {
							st.images = append(st.images[:i], st.images[i+1:]...)
							st.names = append(st.names[:i], st.names[i+1:]...)
							if i < len(st.thumbs) {
								st.thumbs = append(st.thumbs[:i], st.thumbs[i+1:]...)
							}
						}
					})
				}
			})
		}
		// 选取 / 粘贴 / 发起 行（行内小钮）
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
			pick := ui.ButtonBase(c.Key("unload-pick")).Shrink(0).Label("选择照片")
			pick.Children(func() { ui.Text(c, "选择照片").FontSize(textXs).TextColor(p.Primary) })
			if pick.Clicked() {
				a.cosUnloadPickFiles(s)
			}
			ui.TextInput(c.Key("unload-paste"), &st.pasteIn).Grow(1).MinWidth(0).
				Placeholder("或粘贴图片 data URL / base64")
			add := ui.ButtonBase(c.Key("unload-paste-add")).Shrink(0).Label("添加")
			add.Children(func() { ui.Text(c, "添加").FontSize(textXs).TextColor(p.MutedForeground) })
			if add.Clicked() && strings.TrimSpace(st.pasteIn) != "" {
				st.addImage("粘贴图片", cosUnloadImageDataURL(st.pasteIn))
				st.pasteIn = ""
			}
			if st.busy {
				ui.Spinner(c).FontSize(textXs)
				ui.Text(c, "识别中…").FontSize(textXs).TextColor(p.MutedForeground)
			} else {
				goBtn := ui.PrimaryButton(c, "识别并发起").Key("unload-go")
				goBtn.Shrink(0)
				if len(st.images) == 0 {
					goBtn.Disabled(true)
				} else if goBtn.Clicked() {
					a.cosUnloadSubmit(s)
				}
			}
		})
		if st.err != "" {
			ui.Text(c, st.err).FontSize(textXs).TextColor(p.Destructive).Margin(4, 0, 0, 0).Wrap()
		}
		// 结果如实展示（reply_text 原样）
		if r := st.result; r != nil {
			row := ui.Column(c).FillWidth().Margin(6, 0, 0, 0).Padding(8).Radius(radiusXs).
				Background(p.Muted.Alpha(0.35))
			row.Children(func() {
				ok := r.Outcome == "unload_pending_confirmation"
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					if ok {
						g2Badge(c, "已生成待批", cosIndGreen(p), ui.Color{}, p.Border)
					} else {
						g2Badge(c, "未生成待批", cvIndAmber(p), ui.Color{}, p.Border)
					}
					ui.Text(c, r.Outcome).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
					if ok && r.Links.ApprovalID != "" {
						goAppr := ui.ButtonBase(c.Key("unload-to-approval")).Shrink(0).Label("去审批")
						goAppr.Children(func() { ui.Text(c, "去审批").FontSize(textXs).TextColor(p.Primary) })
						if goAppr.Clicked() {
							ast := cosapprUI()
							ast.selected = r.Links.ApprovalID
							a.cosEnterSection(s, cosSecApprovals)
						}
					}
				})
				ui.Text(c, orDash(r.ReplyText)).FontSize(textXs).LineHeight(lhXs).TextColor(p.Foreground).
					Margin(4, 0, 0, 0).Wrap()
				if cosUnloadCanManualHint(r.Outcome) {
					// 照片 OCR 任务对不上/未知车牌 → 提示改用手动车牌确认，把 OCR 出的车牌带过去。
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
						hint := "可改用手动车牌确认"
						if pn := strings.TrimSpace(r.Links.PlateNo); pn != "" {
							hint += "（已带入 " + pn + "）"
						}
						mb := ui.ButtonBase(c.Key("unload-to-manual")).Shrink(0).Label(hint + " ▸")
						mb.Children(func() { ui.Text(c, hint+" ▸").FontSize(textXs).TextColor(p.Primary) })
						if mb.Clicked() {
							if pn := strings.TrimSpace(r.Links.PlateNo); pn != "" {
								st.plateIn = pn
							}
							st.platePrev, st.platePrevNo, st.plateErr, st.plateResult = nil, "", "", nil
						}
					})
				}
			})
		}
		// ③ 按车牌确认（手动）：车牌输入 → 只读预览 → 发起卸货确认（生成待批）。
		a.cosUnloadPlateSection(c, s, p)
		// ③ 客户群最近来料（只读）
		ui.Text(c, "③ 客户群最近来料（只读）").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Margin(10, 0, 0, 0)
		if st.msgErr != "" {
			cosErrLine(c, p, st.msgErr)
		}
		if st.msgLoading && len(st.msgs) == 0 {
			cosLoadingLine(c, p)
		} else if len(st.msgs) == 0 && st.msgLoaded {
			cosEmptyLine(c, p, "最近没有群来料")
		}
		for _, m := range st.msgs {
			a.cosUnloadMsgRow(c, s, p, m)
		}
	})
}

// cosUnloadMsgRow 一条群来料：时间 · channel · outcome + reply_text 一行；有 approval_id 给
// 「去审批」，没有的给「重拍照片确认」（打开选照片）。
func (a *App) cosUnloadMsgRow(c *ui.Context, s *cosPanel, p *theme.Palette, m cosIntakeMsg) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		ui.Text(c, cosalertsTime(m.CreatedAt)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(80).MaxLines(1)
		ui.Text(c, orDash(m.Channel)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(52).MaxLines(1)
		hasAppr := m.Links.ApprovalID != ""
		ink := cvIndAmber(p)
		if hasAppr {
			ink = cosIndGreen(p)
		}
		g2Badge(c, orDash(m.Outcome), ink, ui.Color{}, p.Border)
		ui.Text(c, orDash(m.ReplyText)).FontSize(textXs).TextColor(p.MutedForeground).
			Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		if hasAppr {
			b := ui.ButtonBase(c.Key("unload-msg-approval-" + m.ID)).Shrink(0).Label("去审批")
			b.Children(func() { ui.Text(c, "去审批").FontSize(textXs).TextColor(p.Primary) })
			if b.Clicked() {
				ast := cosapprUI()
				ast.selected = m.Links.ApprovalID
				a.cosEnterSection(s, cosSecApprovals)
			}
			return
		}
		b := ui.ButtonBase(c.Key("unload-msg-repick-" + m.ID)).Shrink(0).Label("重拍照片确认")
		b.Children(func() { ui.Text(c, "重拍照片确认").FontSize(textXs).TextColor(p.MutedForeground) })
		if b.Clicked() {
			a.cosUnloadPickFiles(s)
		}
	})
}

// cosUnloadEntryBtn 入口小按钮（工作台头部 + 订单分区头部共用）。
func (a *App) cosUnloadEntryBtn(c *ui.Context, s *cosPanel, p *theme.Palette, key string) ui.Element {
	// 按租户可用性显示（创始人「右边卸货确认是无人车的」）：trip.unload 只在无人车
	// 租户启用——盛包探测到 403 FEATURE_NOT_AVAILABLE → cosAvailHiddenFor 为真 → 不画
	// 入口（工作台头+订单分区头两颗都经此函数）。面板若已开着（旧状态）仍可打开，
	// 提交时 403 如实显示不吞。
	if cur, _ := s.client.tenantInfo(); cosAvailHiddenFor(cur, cosAvailKeyUnload) {
		return ui.Element{}
	}
	b := ui.ButtonBase(c.Key(key)).Shrink(0).Radius(999).Padding(3.25, 9.75).
		AlignItems(ui.Center).Label("卸货确认")
	b.Children(func() { ui.Text(c, "卸货确认").FontSize(textXs).TextColor(p.MutedForeground) })
	if b.Clicked() {
		st := cosUnloadGet()
		st.open = !st.open
		if st.open {
			st.err = ""
			a.cosUnloadLoadMessages(s)
		}
	}
	return b
}
