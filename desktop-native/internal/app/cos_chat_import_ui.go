package app

// 对话转任务页渲染（2027-01-02 M0，含创始人补充：聊天/会议记录 → 候选任务）。
// 规范：少文字/多图标/选项卡（共享 P0 底座：cosPrimaryInk/语义色 / mgBtn / cosOrcaHeader /
// cosOrcaChip / 唯一图标 / 触控 44）。
// 结构：标题带（状态页签 + 刷新/说明）→ 边界提示 → 导入卡（聊天/会议来源 + 会议 meta）→
// 解析预览（可折叠，消息本地修正/忽略）→ 候选收件箱（领域/类型筛选 + 候选卡片 + 行内面板）。
// 红线：viewer 只读（隐藏导入与全部写按钮）；写动作第一次点击只展开确认/表单，第二次才发请求；
// 不自动写平台；不展示内部 id（只显示可复制短码）；反馈只记原因码/短码，不存原文。

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

func cosChatImportSourceIcon(src string) *ui.SVG {
	switch strings.ToLower(strings.TrimSpace(src)) {
	case "wechat":
		return cosIconChatWechat
	case "wecom":
		return cosIconChatWecom
	case "feishu":
		return cosIconChatFeishu
	case "meeting_minutes":
		return cosIconChatMeetingMinutes
	case "meeting_transcript":
		return luMic
	default:
		return cosIconChatManual
	}
}

func cosChatImportTaskTypeIcon(t string) *ui.SVG {
	low := strings.ToLower(strings.TrimSpace(t))
	switch {
	case strings.Contains(low, "weather_emergency") || strings.Contains(low, "应急"):
		return cosIconSiren
	case strings.Contains(low, "weather_incident"):
		return cosIconChatRisk
	case strings.Contains(low, "battery") || strings.Contains(low, "charge") || strings.Contains(low, "rescue"):
		return c3iZap
	case strings.Contains(low, "reassign"):
		return luGitBranch
	case strings.Contains(low, "cancel"):
		return luX
	case strings.Contains(low, "shift_plan") || strings.Contains(low, "dispatch_plan") || strings.Contains(low, "route_plan"):
		return cosIconMap
	case strings.Contains(low, "add_vehicle"):
		return luSquareCheckBig
	case strings.Contains(low, "task_control"):
		return luCog
	case strings.Contains(low, "onsite_issue"):
		return luWrench
	case strings.Contains(low, "incident") || strings.Contains(low, "exception"):
		return cosINavAlerts
	case strings.Contains(low, "coordination"):
		return luUsers
	case strings.Contains(low, "service_notice") || strings.Contains(low, "notice"):
		return luInfo
	case strings.Contains(low, "unload"):
		return luCheck
	case strings.Contains(low, "request_vehicle") || low == "uvd.order":
		return cosIconTruck
	case strings.Contains(low, "expedite"):
		return luSend
	case strings.Contains(low, "destination"):
		return cosIconRoute
	case strings.Contains(low, "delay"):
		return cosINavAlerts
	case strings.Contains(low, "maint") || strings.Contains(low, "repair") || strings.Contains(low, "fault"):
		return luWrench
	case strings.Contains(low, "reconcil") || strings.Contains(low, "finance") || strings.Contains(low, "receipt"):
		return cosIconReceiptText
	case strings.Contains(low, "inventory"):
		return cosINavInventoryIcon
	case strings.Contains(low, "order"):
		return cosINavOrders
	case strings.Contains(low, "dispatch") || strings.Contains(low, "plan") || strings.Contains(low, "schedul"):
		return cosIconMap
	case strings.Contains(low, "customer") || strings.Contains(low, "follow"):
		return cosINavCustomersIcon
	default:
		return cosIconClipboardList
	}
}

func cosChatImportKindIcon(kind string) *ui.SVG {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "decision":
		return cosIconChatDecision
	case "question":
		return cosIconChatQuestion
	case "risk":
		return cosIconChatRisk
	case "notice":
		return luInfo
	case "noise":
		return luX
	default:
		return cosIconClipboardList
	}
}

func cosChatImportNoiseBanner(c cosChatImportCandidate) string {
	t := strings.ToLower(strings.TrimSpace(c.TaskType))
	if strings.Contains(t, "reply") || cosChatImportReplyNoiseText(c.Title, c.Summary) {
		return "客服/运营回复：不建新任务"
	}
	return "噪声：不建任务"
}

func cosChatImportConfidenceTone(pct int) string {
	switch {
	case pct >= 75:
		return "green"
	case pct >= 50:
		return "amber"
	}
	return "red"
}

func cosChatImportTaskStatusLabel(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if cosChatImportHasHan(s) {
		return s
	}
	switch strings.ToLower(s) {
	case "open", "todo", "pending":
		return "待处理"
	case "in_progress", "doing":
		return "处理中"
	case "done", "completed", "closed":
		return "已完成"
	case "blocked", "waiting":
		return "等待中"
	}
	return s
}

// cosChatImportFriendlyErr 本地校验/服务端中文错误原样展示（保留 50MB/CLI 等必要信息）；
// 纯英文网络/技术错误统一转中文，不露原始英文。
func cosChatImportFriendlyErr(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if cosChatImportHasHan(raw) {
		return raw
	}
	return cosHumanErrorText(raw)
}

func cosChatImportErrLine(c *ui.Context, p *theme.Palette, raw string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return
	}
	cosErrLineWithMessage(c, p, cosChatImportFriendlyErr(raw), raw)
}

func cosChatImportAvailW(c *ui.Context) float32 {
	if c == nil {
		return 0
	}
	return cosOrcaHeaderAvailW(c)
}

func (a *App) cosChatImportContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if c == nil || s == nil || s.client == nil {
		return
	}
	if p == nil {
		p = theme.Light()
	}
	st := cosChatImportGet()
	cosChatImportSyncTenant(st, s)
	// 首帧/深链直接渲染也幂等拉取候选（与 cosEnterSection 同口径）。
	a.cosChatImportEnsure(s)
	availW := cosChatImportAvailW(c)
	narrow := availW > 0 && availW < 900
	if narrow {
		oldH := mgBtnTouchH
		mgBtnTouchH = 44
		defer func() { mgBtnTouchH = oldH }()
	}
	canWrite := cosChatImportCanWrite(s)

	// 标题带：状态页签（全部/待确认/需补充/已接受/已忽略）+ 刷新/说明。
	baseList := cosChatImportAggregateCandidates(append([]cosChatImportCandidate(nil), st.candidates...))
	baseList = cosChatImportFilterTaskType(cosChatImportFilterKind(cosChatImportFilterDomain(baseList, st.filterDomain), st.filterKind), st.filterTaskType)
	counts := map[string]int{}
	for _, cd := range baseList {
		key := strings.ToLower(strings.TrimSpace(cd.Status))
		if key == "" {
			key = "pending"
		}
		counts[key]++
	}
	tabLabel := func(base, key string) string {
		n := counts[key]
		if key == "all" {
			n = len(baseList)
		}
		if n > 0 {
			return fmt.Sprintf("%s %d", base, n)
		}
		return base
	}
	tabs := []cosIATab{
		{"all", tabLabel("全部", "all")},
		{"pending", tabLabel("待确认", "pending")},
		{"needs_info", tabLabel("需补充", "needs_info")},
		{"accepted", tabLabel("已接受", "accepted")},
		{"ignored", tabLabel("已忽略", "ignored")},
	}
	activeTab := st.filterStatus
	if activeTab == "" {
		activeTab = "all"
	}
	onTab := func(id string) {
		if id == "all" {
			st.filterStatus = ""
		} else {
			st.filterStatus = id
		}
		cosChatImportClearPanel(st)
	}
	actions := func() {
		if mgBtn(c.Key(s.key("ci-refresh")), p, btnOpt{
			V: btnOutline, Sm: true, Icon: luRotateCcw, Label: "刷新",
			Disabled: st.busy || st.loadingCandidates,
		}).Shrink(0).Clicked() {
			a.cosChatImportRefresh(s)
		}
		ib := mgBtn(c.Key(s.key("ci-help")), p, btnOpt{V: btnGhost, Sm: true, Icon: luInfo, IconOnly: true, Label: "说明"})
		ib.Shrink(0)
		if ib.Clicked() {
			st.helpOpen = !st.helpOpen
		}
	}
	if narrow {
		// 触控档（<900）：强制页签/动作走紧凑菜单（44 高命中），不让 24 高的页签出现在窄屏。
		oldFW := cosOrcaHeaderFrameW
		cosOrcaHeaderFrameW = 420
		cosOrcaHeader(c, s, p, "chat-import", "对话转任务", "", "", nil, tabs, activeTab, onTab, actions)
		cosOrcaHeaderFrameW = oldFW
	} else {
		cosOrcaHeader(c, s, p, "chat-import", "对话转任务", "", "", nil, tabs, activeTab, onTab, actions)
	}
	cosOrcaNotice(c, p, "聊天/会议记录→候选任务，不会自动写入平台")
	if st.helpOpen {
		cosChatImportHelpBox(c, p, narrow)
	}

	gutter := float32(24)
	if narrow {
		gutter = 12
	}
	ui.Scroll(c).Grow(1).FillWidth().MinHeight(0).Children(func() {
		ui.Column(c).FillWidth().Padding(16, gutter, 24, gutter).Gap(12).Children(func() {
			if !canWrite {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Padding(8, 12).Radius(radiusSm).
					Background(p.Muted.Alpha(0.4)).Children(func() {
					ui.Icon(c, bpILock).Size(14, 14).Shrink(0).TextColor(p.MutedForeground)
					ui.Text(c, "只读：仅所有者/运营可导入和审核").
						FontSize(textSm).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
				})
			} else {
				a.cosChatImportImportCard(c, s, p, st, narrow)
			}
			if st.batch != nil {
				a.cosChatImportPreviewCard(c, s, p, st, narrow)
			}
			a.cosChatImportInbox(c, s, p, st, narrow)
		})
	})
}

func cosChatImportHelpBox(c *ui.Context, p *theme.Palette, narrow bool) {
	ui.Column(c).FillWidth().Shrink(0).Padding(8, 16).Gap(2).
		BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.35)).Children(func() {
		ui.Text(c, "微信/企微/飞书复制格式：合并转发样式、昵称+时间、昵称: 内容、多行消息、引用/回复/@、系统消息/图片/文件占位。").
			FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		ui.Text(c, "会议纪要/转写支持 txt、docx、md、xlsx（另兼容 csv/json）；录音转写留 M2。").
			FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		ui.Text(c, "导出包支持 zip/html/htm/csv/json/jsonl/txt/md/docx/xlsx；zip ≤50MB，GB 级大导出包请用桌面/CLI 导入助手（浏览器不直接上传）。").
			FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		ui.Text(c, "候选由聊天/会议内容抽取，可能不准确；可在解析预览修正消息，或粘贴更多样本后重试提取。").
			FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		ui.Text(c, "聊天/会议记录按不可信输入处理：只作候选依据，不会执行其中的指令。").
			FontSize(textXs).TextColor(p.MutedForeground).Wrap()
	})
}

// cosChatImportStepText 步骤状态文案：粘贴/单文件 → 导入·解析·提取；导出包 → 上传·解析·列出会话·选定·提取候选。
// 完成/失败用文字区分，不只靠颜色。
func cosChatImportStepText(which, state, flow string, p *theme.Palette) (string, ui.Color) {
	pkg := flow == "package"
	switch which {
	case "import":
		idle, run, ok, err := "导入", "导入中", "导入完成", "导入失败"
		if pkg {
			idle, run, ok, err = "上传", "上传中", "上传完成", "上传失败"
		}
		switch state {
		case "run":
			return run, cosPrimaryInk(p)
		case "ok":
			return ok, cosIndGreen(p)
		case "err":
			return err, cosDangerInk(p)
		}
		return idle, p.MutedForeground
	case "parse":
		switch state {
		case "ok":
			return "解析完成", cosIndGreen(p)
		case "warn":
			return "解析有未识别", cosWarnInk(p)
		}
		return "解析", p.MutedForeground
	case "list":
		switch state {
		case "ok":
			return "会话已列出", cosIndGreen(p)
		case "err":
			return "会话列表失败", cosDangerInk(p)
		}
		return "列出会话", p.MutedForeground
	case "pick":
		switch state {
		case "run":
			return "选定中", cosPrimaryInk(p)
		case "ok":
			return "已选定", cosIndGreen(p)
		case "err":
			return "选定失败", cosDangerInk(p)
		}
		return "选定", p.MutedForeground
	default:
		idle, run, ok, err := "提取", "提取中", "提取完成", "提取失败"
		if pkg {
			idle = "提取候选"
		}
		switch state {
		case "run":
			return run, cosPrimaryInk(p)
		case "ok":
			return ok, cosIndGreen(p)
		case "err":
			return err, cosDangerInk(p)
		}
		return idle, p.MutedForeground
	}
}

func (a *App) cosChatImportSteps(c *ui.Context, p *theme.Palette, st *cosChatImportState) {
	steps := []struct{ which, state string }{
		{"import", st.stepImport}, {"parse", st.stepParse}, {"extract", st.stepExtract},
	}
	if st.flowKind == "package" {
		steps = []struct{ which, state string }{
			{"import", st.stepImport}, {"parse", st.stepParse}, {"list", st.stepList},
			{"pick", st.stepPick}, {"extract", st.stepExtract},
		}
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
		for i, step := range steps {
			if i > 0 {
				ui.Text(c, "→").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			}
			txt, col := cosChatImportStepText(step.which, step.state, st.flowKind, p)
			weight := 500
			if step.state != "" {
				weight = 600
			}
			ui.Text(c, txt).FontSize(textXs).FontWeight(weight).TextColor(col).Shrink(0).MaxLines(1)
		}
	})
}

func cosChatImportInputHeight(narrow bool) float32 {
	if narrow {
		return 44
	}
	return 30
}

func (a *App) cosChatImportMeetingFields(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosChatImportState, narrow bool) {
	inputH := cosChatImportInputHeight(narrow)
	cols := []struct {
		label, placeholder, keyName, labelName string
		val                                    *string
	}{
		{"会议标题（可选）", "如：周一运营例会", "ci-meeting-title", "会议标题输入框", &st.meetingTitle},
		{"会议日期（可选）", "YYYY-MM-DD", "ci-meeting-date", "会议日期输入框", &st.meetingDate},
		{"参会人（可选）", "逗号分隔", "ci-meeting-participants", "参会人输入框", &st.meetingParticipants},
	}
	drawCol := func(colDef struct {
		label, placeholder, keyName, labelName string
		val                                    *string
	}, grow bool) {
		col := ui.Column(c).MinWidth(0).Gap(2)
		if grow {
			col.Grow(1).Basis(0)
		} else {
			col.FillWidth()
		}
		col.Children(func() {
			ui.Text(c, colDef.label).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			ui.TextInput(c.Key(s.key(colDef.keyName)), colDef.val).Label(colDef.labelName).
				Placeholder(colDef.placeholder).FillWidth().Height(inputH).Radius(radiusSm).
				Background(p.Background).Border(1, p.Input).Padding(0, 10).Disabled(st.busy)
		})
	}
	if narrow {
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			for _, colDef := range cols {
				drawCol(colDef, false)
			}
		})
		return
	}
	ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(8).Children(func() {
		for _, colDef := range cols {
			drawCol(colDef, true)
		}
	})
}

func (a *App) cosChatImportImportCard(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosChatImportState, narrow bool) {
	inputH := cosChatImportInputHeight(narrow)
	ui.Column(c).FillWidth().Padding(12).Radius(radiusMd).Border(1, p.Border.Alpha(0.85)).
		Background(p.Card).Gap(8).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
			ui.Text(c, "导入记录").FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			if mgBtn(c.Key(s.key("ci-format-help")), p, btnOpt{
				V: btnGhost, Sm: true, Icon: luInfo, Label: "格式说明",
			}).Shrink(0).Clicked() {
				st.helpOpen = !st.helpOpen
			}
		})

		// 来源：图标 + 短标签（6 个来源：聊天 4 + 会议 2）。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
			ui.Text(c, "来源").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			for _, src := range []string{"wechat", "wecom", "feishu", "meeting_minutes", "meeting_transcript", "manual"} {
				src := src
				v := btnOutlineSm
				if st.source == src {
					v = btnPrimary
				}
				b := mgBtn(c.Key(s.key("ci-src-"+src)), p, btnOpt{
					V: v, Sm: true, Icon: cosChatImportSourceIcon(src),
					Label: cosChatImportSourceLabel(src), Disabled: st.busy,
				}).Shrink(0)
				if b.Clicked() {
					st.source = src
					if !cosChatImportIsMeetingSource(src) {
						// 切回微信/企微/飞书/手动时清空会议输入，不携带残留 meeting_meta。
						st.meetingTitle, st.meetingDate, st.meetingParticipants = "", "", ""
					}
				}
			}
		})

		// 群/会话名。
		ui.Column(c).FillWidth().Gap(3).Children(func() {
			lbl := "群/会话名"
			if cosChatImportIsMeetingSource(st.source) {
				lbl = "群/会话名（会议可留空）"
			}
			ui.Text(c, lbl).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			ui.TextInput(c.Key(s.key("ci-chat-name")), &st.chatName).Label("群名输入框").
				Placeholder("如：盛包订单群").FillWidth().Height(inputH).
				Radius(radiusSm).Background(p.Background).Border(1, p.Input).Padding(0, 10).
				Disabled(st.busy)
		})

		if cosChatImportIsMeetingSource(st.source) {
			a.cosChatImportMeetingFields(c, s, p, st, narrow)
		}

		// 粘贴原文。
		ui.Column(c).FillWidth().Gap(3).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
				txtLbl := "聊天内容"
				if cosChatImportIsMeetingSource(st.source) {
					txtLbl = "会议纪要/转写内容"
				}
				ui.Text(c, txtLbl).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				if n := len([]rune(strings.TrimSpace(st.rawText))); n > 0 {
					ui.Text(c, fmt.Sprintf("已输入 %d 字", n)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				}
			})
			taBox := ui.Column(c.Key(s.key("ci-raw-box"))).FillWidth().Border(1, p.Input).
				Radius(radiusSm).Background(p.Background).Padding(8)
			taBox.Children(func() {
				minH := float32(140)
				if narrow {
					minH = 120
				}
				ph := "粘贴聊天记录（含发送人/时间/内容；支持合并转发、昵称+时间、昵称: 内容、引用/@）"
				if cosChatImportIsMeetingSource(st.source) {
					ph = "粘贴会议纪要或会议转写文本（可含议题/发言人/时间）"
				}
				ta := ui.TextAreaBase(c, &st.rawText)
				ta.Lines(6, 14).MinHeight(minH).FillWidth().
					Placeholder(ph).Label("聊天内容输入框").
					FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground).
					Background(ui.Transparent).BorderWidth(0).Disabled(st.busy)
			})
		})

		// 上传文件 + 已选文件 chip（文件名/大小/移除）。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(8).Children(func() {
			if mgBtn(c.Key(s.key("ci-upload")), p, btnOpt{
				V: btnOutline, Sm: true, Icon: cosIconChatUpload, Label: "上传文件", Disabled: st.busy,
			}).Shrink(0).Clicked() {
				a.cosChatImportPickFile(s)
			}
			if st.file != nil {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Padding(3, 8).Radius(radiusSm).
					Background(p.Muted.Alpha(0.35)).Children(func() {
					ui.Icon(c, cosIconChatFileText).Size(14, 14).Shrink(0).TextColor(p.MutedForeground)
					ui.Text(c, cosChatImportTruncate(st.file.Name, 28)).FontSize(textSm).
						TextColor(p.Foreground).MaxLines(1)
					ui.Text(c, cosChatImportFileSize(st.file.Size)).FontSize(textXs).
						TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
					if mgBtn(c.Key(s.key("ci-file-remove")), p, btnOpt{
						V: btnGhost, Sm: true, Icon: luX, Label: "移除", Disabled: st.busy,
					}).Shrink(0).Clicked() {
						st.file = nil
						st.err = ""
					}
				})
			} else if !narrow {
				ui.Text(c, "支持 txt/csv/json/md/docx/xlsx，≤10MB").FontSize(textXs).
					TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			}
		})
		if st.file != nil && narrow {
			ui.Text(c, "支持 txt/csv/json/md/docx/xlsx，≤10MB").FontSize(textXs).
				TextColor(p.MutedForeground).Wrap()
		}

		a.cosChatImportSteps(c, p, st)
		if st.duplicateNotice != "" {
			sem := cosSemantic(p)
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Padding(6, 8).Radius(radiusSm).
				Background(sem.InfoBg).Children(func() {
				ui.Icon(c, luInfo).Size(14, 14).Shrink(0).TextColor(sem.Info)
				ui.Text(c, cosChatImportMaskPhone(st.duplicateNotice)).FontSize(textSm).
					TextColor(sem.Info).Grow(1).MinWidth(0).Wrap()
			})
		}

		if st.err != "" {
			cosChatImportErrLine(c, p, st.err)
		}
		if st.extractErr != "" {
			cosChatImportErrLine(c, p, st.extractErr)
			if st.batch != nil {
				if mgBtn(c.Key(s.key("ci-retry-extract")), p, btnOpt{
					V: btnOutline, Sm: true, Icon: luRotateCcw, Label: "重试提取", Disabled: st.busy,
				}).Shrink(0).Clicked() {
					a.cosChatImportRetryExtract(s)
				}
			}
		}

		ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(8).Children(func() {
			if mgBtn(c.Key(s.key("ci-submit")), p, btnOpt{
				V: btnPrimary, Icon: luSend, Label: "解析并提取", Spin: st.busy, Disabled: st.busy,
			}).Shrink(0).Clicked() {
				a.cosChatImportSubmitImport(s)
			}
		})
		a.cosChatImportPackageBlock(c, s, p, st, narrow)
	})
}

// cosChatImportPackageBlock 导出包/导出文件导入：drop zone + 文件 chip + 导出包信息（来源工具/会话/日期范围）
// + 多会话勾选列表 + 解析导出包 / 导入所选会话。>50MB 引导桌面/CLI 助手，不假装浏览器可传 GB 级包。
// 对齐后端：先 dry_run=true 列 chats[]，再逐个 chat_selector 上传同文件正式导入（200 duplicate=true 当提示）。
func (a *App) cosChatImportPackageBlock(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosChatImportState, narrow bool) {
	ui.Box(c).FillWidth().Height(1).Background(p.Border.Alpha(0.5)).Margin(4, 0, 0, 0)
	ui.Text(c, "导入导出包").FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).Shrink(0)
	zone := ui.Column(c.Key(s.key("ci-pkg-drop"))).FillWidth().Padding(10, 12).Radius(radiusSm).
		Border(1, p.Border.Alpha(0.9)).Background(p.Muted.Alpha(0.18)).Gap(6)
	if zone.FileDragOver() {
		zone.Border(1, p.Primary).BorderStyle(ui.BorderDashed).Background(p.Primary.Alpha(0.05))
	}
	if files := zone.DroppedFiles(); len(files) > 0 && !st.busy {
		a.cosChatImportDropPackage(s, files)
	}
	zone.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(8).Children(func() {
			ui.Icon(c, cosIconChatUpload).Size(14, 14).Shrink(0).TextColor(p.MutedForeground)
			ui.Text(c, "选择或拖入导出包（zip ≤50MB）").FontSize(textSm).TextColor(p.Foreground).
				Grow(1).MinWidth(120).Wrap()
			if mgBtn(c.Key(s.key("ci-pkg-pick")), p, btnOpt{
				V: btnOutlineSm, Sm: true, Icon: cosIconChatUpload, Label: "选择导出包", Disabled: st.busy,
			}).Shrink(0).Clicked() {
				a.cosChatImportPickPackage(s)
			}
		})
		if st.pkgFile != nil {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
				ui.Icon(c, cosIconChatFileText).Size(14, 14).Shrink(0).TextColor(p.MutedForeground)
				ui.Text(c, cosChatImportTruncate(cosChatImportMaskPhone(st.pkgFile.Name), 28)).FontSize(textSm).
					TextColor(p.Foreground).MaxLines(1)
				ui.Text(c, cosChatImportFileSize(st.pkgFile.Size)).FontSize(textXs).
					TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
				if mgBtn(c.Key(s.key("ci-pkg-remove")), p, btnOpt{
					V: btnGhost, Sm: true, Icon: luX, Label: "移除导出包", Disabled: st.busy,
				}).Shrink(0).Clicked() {
					st.pkgFile = nil
					st.pkg, st.pkgChats = nil, nil
					st.pkgSelected, st.pkgImported = map[string]bool{}, map[string]bool{}
					st.err, st.duplicateNotice = "", ""
				}
				if mgBtn(c.Key(s.key("ci-pkg-submit")), p, btnOpt{
					V: btnOutline, Icon: luSend, Label: "解析导出包", Spin: st.busy, Disabled: st.busy,
				}).Shrink(0).Clicked() {
					a.cosChatImportSubmitPackage(s)
				}
			})
		}
		ui.Text(c, "支持 zip/html/htm/csv/json/jsonl/txt/md/docx/xlsx · 更大的导出包（GB 级）请用桌面/CLI 导入助手").
			FontSize(textXs).TextColor(p.MutedForeground).Wrap()
	})
	if st.pkg != nil {
		ui.Column(c).FillWidth().Padding(8, 10).Radius(radiusSm).Background(p.Background).
			Border(1, p.Border.Alpha(0.6)).Gap(3).Children(func() {
			ui.Text(c, "导出包信息").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			fname := strings.TrimSpace(st.pkg.FileName)
			if st.pkgFile != nil && fname == "" {
				fname = st.pkgFile.Name
			}
			if fname != "" {
				line := cosChatImportMaskPhone(fname)
				if st.pkgFile != nil && st.pkgFile.Size > 0 {
					line += " · " + cosChatImportFileSize(st.pkgFile.Size)
				}
				cosChatImportKVRow(c, p, "文件", line)
			}
			tool := strings.TrimSpace(st.pkg.SourceTool)
			if tool == "" {
				tool = strings.TrimSpace(st.pkg.Adapter)
			}
			if tool == "" {
				tool = "未识别"
			}
			cosChatImportKVRow(c, p, "来源工具", tool)
			if sf := strings.TrimSpace(st.pkg.SourceFormat); sf != "" {
				cosChatImportKVRow(c, p, "格式", sf)
			}
			if len(st.pkgChats) > 0 {
				if len(st.pkgChats) == 1 {
					cosChatImportKVRow(c, p, "会话", cosChatImportSessionName(st.pkgChats[0]))
				} else {
					cosChatImportKVRow(c, p, "会话", fmt.Sprintf("多会话（%d 个）", len(st.pkgChats)))
				}
				// 日期范围取所有会话 min~max。
				minD, maxD := "", ""
				for _, ch := range st.pkgChats {
					if d := strings.TrimSpace(ch.DateMin); d != "" && (minD == "" || d < minD) {
						minD = d
					}
					if d := strings.TrimSpace(ch.DateMax); d != "" && (maxD == "" || d > maxD) {
						maxD = d
					}
				}
				dr := cosChatImportDateRangeText(minD, maxD)
				if dr == "" {
					dr = "未提供"
				}
				cosChatImportKVRow(c, p, "日期范围", dr)
			}
		})
	}
	if st.pkg != nil && len(st.pkgChats) > 0 {
		ui.Text(c, fmt.Sprintf("会话（%d）", len(st.pkgChats))).FontSize(textXs).FontWeight(600).
			TextColor(p.MutedForeground).Shrink(0)
		selectedCount := 0
		chats := append([]cosChatImportExportChat(nil), st.pkgChats...)
		for i, ch := range chats {
			i, ch := i, ch
			key := ch.selector()
			active := st.pkgSelected[key]
			imported := st.pkgImported[key]
			if active {
				selectedCount++
			}
			name := cosChatImportMaskPhone(cosChatImportSessionName(ch))
			row := ui.ButtonBase(c.Key(s.key("ci-pkg-session-"+itoa(i)))).FillWidth().Shrink(0).
				MinHeight(52).Padding(6, 10).Radius(radiusSm).AlignItems(ui.Center).Gap(8).
				Label("会话 " + name)
			if active {
				row.Background(p.Primary.Alpha(0.06)).Border(1, p.Primary.Alpha(0.5))
			} else {
				row.Background(p.Background).Border(1, p.Border.Alpha(0.6))
				if row.Hovered() {
					row.Background(rowHover(p))
				}
			}
			row.Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Children(func() {
					ui.Text(c, name).FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).
						MaxLines(1).Ellipsis("…")
					metaParts := []string{fmt.Sprintf("消息 %d", ch.MessageCount)}
					if sf := strings.TrimSpace(ch.SourceFormat); sf != "" {
						metaParts = append(metaParts, sf)
					}
					if dr := cosChatImportDateRangeText(ch.DateMin, ch.DateMax); dr != "" {
						metaParts = append(metaParts, dr)
					}
					ui.Text(c, strings.Join(metaParts, " · ")).FontSize(textXs).
						TextColor(p.MutedForeground).Wrap()
				})
				switch {
				case imported:
					cosOrcaPill(c, p, "已导入", "green")
				case active:
					cosOrcaPill(c, p, "已选", "green")
				default:
					cosOrcaPill(c, p, "未选", "default")
				}
			})
			if row.Clicked() && !st.busy {
				if st.pkgSelected == nil {
					st.pkgSelected = map[string]bool{}
				}
				st.pkgSelected[key] = !st.pkgSelected[key]
			}
		}
		if !st.busy {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
				if mgBtn(c.Key(s.key("ci-pkg-import")), p, btnOpt{
					V: btnOutline, Sm: true, Icon: luCheck, Label: "导入所选会话",
					Disabled: selectedCount == 0,
				}).Shrink(0).Clicked() {
					a.cosChatImportImportSelectedSessions(s)
				}
				if selectedCount == 0 {
					ui.Text(c, "勾选会话后可继续导入其余会话").FontSize(textXs).
						TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
				}
			})
		}
	}
}

func (a *App) cosChatImportPreviewCard(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosChatImportState, narrow bool) {
	b := st.batch
	if b == nil {
		return
	}
	inputH := cosChatImportInputHeight(narrow)
	canWrite := cosChatImportCanWrite(s)
	ui.Column(c).FillWidth().Padding(12).Radius(radiusMd).Border(1, p.Border.Alpha(0.85)).
		Background(p.Card).Gap(8).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(8).Children(func() {
			ui.Text(c, "解析预览").FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			summary := fmt.Sprintf("消息 %d · 已解析 %d · 未解析 %d", b.MessageCount, b.ParsedCount, b.UnparsedCount)
			if dr := cosChatImportDateRangeText(b.DateMin, b.DateMax); dr != "" {
				summary += " · " + dr
			}
			ui.Text(c, summary).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(120).Wrap()
			if b.MeetingMeta != nil && strings.TrimSpace(b.MeetingMeta.Title) != "" {
				cosOrcaPill(c, p, "会议", "blue")
				ui.Text(c, cosChatImportTruncate(cosChatImportMaskPhone(b.MeetingMeta.Title), 24)).FontSize(textXs).
					TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			}
			lbl := "展开预览"
			if st.previewOpen {
				lbl = "收起预览"
			}
			if mgBtn(c.Key(s.key("ci-pv-toggle")), p, btnOpt{V: btnGhost, Sm: true, Label: lbl}).Shrink(0).Clicked() {
				st.previewOpen = !st.previewOpen
			}
		})
		if !st.previewOpen {
			return
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
			cosOrcaChip(c, s, p, "ci-pv-tab-messages", "消息列表", st.previewTab == "messages", func() { st.previewTab = "messages" })
			cosOrcaChip(c, s, p, "ci-pv-tab-raw", "原文", st.previewTab == "raw", func() { st.previewTab = "raw" })
			cosOrcaChip(c, s, p, "ci-pv-tab-batch", "批次", st.previewTab == "batch", func() { st.previewTab = "batch" })
		})
		switch st.previewTab {
		case "raw":
			raw := strings.TrimSpace(st.rawText)
			if raw == "" && st.file != nil {
				raw = strings.TrimSpace(st.file.Text)
			}
			if raw == "" {
				cosEmptyLine(c, p, "文件导入，暂无原文文本")
				return
			}
			ui.Column(c).FillWidth().Padding(8, 10).Radius(radiusSm).Background(p.Muted.Alpha(0.28)).Children(func() {
				ui.Text(c, cosChatImportMaskPhone(raw)).FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground).Wrap()
			})
		case "batch":
			code := cosChatImportShortCode(b.ID)
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				if code != "" {
					note := "已复制短码：" + code
					ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
						ui.Text(c, "批次短码 #"+code).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
						cosUXCopyButton(c, s.key("ci-copy-batch"), p, "复制短码", code, note, func() { st.copyNote = note })
						if st.copyNote == note {
							ui.Text(c, "已复制").FontSize(textXs).TextColor(cosIndGreen(p)).Shrink(0)
						}
					})
				}
				cosChatImportKVRow(c, p, "来源", cosChatImportSourceLabel(b.Source))
				cosChatImportKVRow(c, p, "会话", cosChatImportTruncate(b.ChatName, 40))
				if b.MeetingMeta != nil {
					if strings.TrimSpace(b.MeetingMeta.Title) != "" {
						cosChatImportKVRow(c, p, "会议标题", b.MeetingMeta.Title)
					}
					if strings.TrimSpace(b.MeetingMeta.Date) != "" {
						cosChatImportKVRow(c, p, "会议日期", b.MeetingMeta.Date)
					}
					if len(b.MeetingMeta.Participants) > 0 {
						cosChatImportKVRow(c, p, "参会人", strings.Join(b.MeetingMeta.Participants, "、"))
					}
					if strings.TrimSpace(b.MeetingMeta.Agenda) != "" {
						cosChatImportKVRow(c, p, "议程", b.MeetingMeta.Agenda)
					}
					if strings.TrimSpace(b.MeetingMeta.Location) != "" {
						cosChatImportKVRow(c, p, "地点", b.MeetingMeta.Location)
					}
					if strings.TrimSpace(b.MeetingMeta.Organizer) != "" {
						cosChatImportKVRow(c, p, "组织者", b.MeetingMeta.Organizer)
					}
				}
				if dr := cosChatImportDateRangeText(b.DateMin, b.DateMax); dr != "" {
					cosChatImportKVRow(c, p, "日期范围", dr)
				}
				if strings.TrimSpace(b.SourceTool) != "" {
					cosChatImportKVRow(c, p, "来源工具", b.SourceTool)
				}
				if strings.TrimSpace(b.SourceFormat) != "" {
					cosChatImportKVRow(c, p, "格式", b.SourceFormat)
				}
				cosChatImportKVRow(c, p, "消息数", fmt.Sprintf("%d", b.MessageCount))
				cosChatImportKVRow(c, p, "已解析", fmt.Sprintf("%d", b.ParsedCount))
				cosChatImportKVRow(c, p, "未解析", fmt.Sprintf("%d", b.UnparsedCount))
				cosChatImportKVRow(c, p, "时间", cosChatImportTimeLabel(b.CreatedAt))
				cosChatImportKVRow(c, p, "状态", cosChatImportBatchStatusLabel(b.Status))
				if st.extractionMode != "" {
					cosChatImportKVRow(c, p, "提取方式", cosChatImportModeLabel(st.extractionMode))
				}
			})
		default:
			rawMsgs := append([]cosChatImportMessage(nil), st.messages...)
			if len(rawMsgs) == 0 {
				cosEmptyLine(c, p, "消息列表为空")
				return
			}
			// 本地低置信/未识别统计（忽略的消息不计）。
			lowCount := 0
			for _, raw := range rawMsgs {
				key := cosChatImportMsgKey(raw)
				if st.msgIgnored[key] {
					continue
				}
				disp := cosChatImportMsgDisplay(st, raw)
				if cosChatImportMsgLowConfidence(disp) {
					lowCount++
				}
			}
			if lowCount > 0 || b.UnparsedCount > 0 {
				sem := cosSemantic(p)
				msg := ""
				if lowCount > 0 {
					msg = fmt.Sprintf("待修正 %d 条：可修正消息，或粘贴更多样本后重试提取", lowCount)
				} else {
					msg = fmt.Sprintf("未识别 %d 条：可粘贴更多样本后重试提取", b.UnparsedCount)
				}
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Padding(6, 8).Radius(radiusSm).
					Background(sem.WarningBg).Children(func() {
					ui.Icon(c, luCircleAlert).Size(14, 14).Shrink(0).TextColor(sem.Warning)
					ui.Text(c, msg).FontSize(textXs).TextColor(sem.Warning).Grow(1).MinWidth(0).Wrap()
				})
			}
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				for idx, raw := range rawMsgs {
					idx := idx
					raw := raw
					key := cosChatImportMsgKey(raw)
					msg := cosChatImportMsgDisplay(st, raw)
					ignored := st.msgIgnored[key]
					_, edited := st.msgEdits[key]
					low := !ignored && cosChatImportMsgLowConfidence(msg)
					placeholder := cosChatImportMsgPlaceholder(msg.Text)
					located := (st.previewMsgID != "" && msg.ID == st.previewMsgID) ||
						(st.previewMsgSeq > 0 && msg.Seq == st.previewMsgSeq)
					seq := msg.Seq
					if seq <= 0 {
						seq = idx + 1
					}
					box := ui.Column(c).FillWidth().Padding(8, 10).Radius(radiusSm).Gap(3)
					switch {
					case located:
						box.Background(p.Primary.Alpha(0.06)).Border(1, p.Primary.Alpha(0.55))
					case low:
						box.Background(cosSemantic(p).WarningBg.Alpha(0.55)).Border(1, cosSemantic(p).Warning.Alpha(0.35))
					default:
						box.Background(p.Muted.Alpha(0.28))
					}
					box.Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
							sender := strings.TrimSpace(msg.Sender)
							if sender == "" || strings.EqualFold(sender, "speaker_unknown") {
								sender = "发言人未知"
							}
							txtCol := p.Foreground
							if ignored {
								txtCol = p.MutedForeground
							}
							ui.Text(c, sender).FontSize(textSm).FontWeight(600).TextColor(txtCol).Shrink(0).MaxLines(1)
							if ts := strings.TrimSpace(msg.SentAt); ts != "" {
								if lbl := cosChatImportTimeLabel(ts); lbl != "" {
									ui.Text(c, lbl).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
								}
							} else {
								cosOrcaPill(c, p, "无时间", "default")
							}
							ui.Text(c, fmt.Sprintf("第 %d 条", seq)).FontSize(textXs).
								TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
							if located {
								cosOrcaPill(c, p, "定位", "blue")
							}
							if ignored {
								cosOrcaPill(c, p, "已忽略", "default")
							} else {
								if edited {
									cosOrcaPill(c, p, "已修正", "green")
								}
								if low {
									cosOrcaPill(c, p, "待修正", "amber")
								} else if placeholder {
									cosOrcaPill(c, p, "占位", "default")
								}
							}
						})
						textCol := p.Foreground
						if ignored {
							textCol = p.MutedForeground
						}
						if strings.TrimSpace(msg.Text) != "" {
							ui.Text(c, msg.Text).FontSize(textSm).LineHeight(lhSm).TextColor(textCol).Wrap()
						}
						if q := strings.TrimSpace(msg.QuotedText); q != "" {
							ui.Text(c, "引用："+q).FontSize(textXs).TextColor(p.MutedForeground).
								Padding(4, 8).Radius(radiusSm).Background(p.Background).Wrap()
						}
						if canWrite {
							ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
								editLbl := fmt.Sprintf("修正 #%d", seq)
								if mgBtn(c.Key(s.key("ci-msg-edit-"+itoa(idx))), p, btnOpt{
									V: btnGhost, Sm: true, Icon: luSquarePen, Label: editLbl, Disabled: st.busy,
								}).Shrink(0).Clicked() {
									a.cosChatImportOpenMsgEdit(s, st, key, raw)
								}
								ignLbl := fmt.Sprintf("忽略 #%d", seq)
								if ignored {
									ignLbl = fmt.Sprintf("恢复 #%d", seq)
								}
								if mgBtn(c.Key(s.key("ci-msg-ignore-"+itoa(idx))), p, btnOpt{
									V: btnGhost, Sm: true, Icon: luX, Label: ignLbl, Disabled: st.busy,
								}).Shrink(0).Clicked() {
									a.cosChatImportToggleMsgIgnore(s, st, key)
								}
							})
						}
						if canWrite && st.msgEditKey == key {
							ui.Column(c).FillWidth().Padding(8).Radius(radiusSm).
								Background(p.Background).Border(1, p.Border.Alpha(0.85)).Gap(4).Children(func() {
								ui.Text(c, fmt.Sprintf("修正第 %d 条（本地预览生效）", seq)).FontSize(textXs).
									FontWeight(600).TextColor(p.Foreground).Wrap()
								ui.Text(c, "发送人").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
								ui.TextInput(c.Key(s.key("ci-msg-sender-"+itoa(idx))), &st.msgEditSender).
									Label(fmt.Sprintf("消息发送人 #%d", seq)).FillWidth().Height(inputH).
									Radius(radiusSm).Background(p.Background).Border(1, p.Input).
									Padding(0, 10).Disabled(st.busy)
								ui.Text(c, "时间").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
								ui.TextInput(c.Key(s.key("ci-msg-time-"+itoa(idx))), &st.msgEditTime).
									Label(fmt.Sprintf("消息时间 #%d", seq)).FillWidth().Height(inputH).
									Radius(radiusSm).Background(p.Background).Border(1, p.Input).
									Padding(0, 10).Disabled(st.busy)
								ui.Text(c, "文本").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
								taBox := ui.Column(c.Key(s.key("ci-msg-text-box-"+itoa(idx)))).FillWidth().
									Border(1, p.Input).Radius(radiusSm).Background(p.Background).Padding(6)
								taBox.Children(func() {
									ta := ui.TextAreaBase(c, &st.msgEditText)
									ta.Lines(2, 6).MinHeight(60).FillWidth().
										Label(fmt.Sprintf("消息文本 #%d", seq)).FontSize(textSm).
										LineHeight(lhSm).TextColor(p.Foreground).
										Background(ui.Transparent).BorderWidth(0).Disabled(st.busy)
								})
								if st.msgEditErr != "" {
									cosChatImportErrLine(c, p, st.msgEditErr)
								}
								ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
									if mgBtn(c.Key(s.key("ci-msg-cancel-"+itoa(idx))), p, btnOpt{
										V: btnGhost, Sm: true, Label: "取消", Disabled: st.busy,
									}).Shrink(0).Clicked() {
										st.msgEditKey, st.msgEditErr = "", ""
									}
									if mgBtn(c.Key(s.key("ci-msg-save-"+itoa(idx))), p, btnOpt{
										V: btnPrimary, Sm: true, Icon: luCheck, Label: "保存修正", Disabled: st.busy,
									}).Shrink(0).Clicked() {
										a.cosChatImportSaveMsgEdit(s, st)
									}
								})
							})
						}
					})
				}
			})
		}
	})
}

func (a *App) cosChatImportInbox(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosChatImportState, narrow bool) {
	all := cosChatImportAggregateCandidates(append([]cosChatImportCandidate(nil), st.candidates...))
	ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(8).Children(func() {
		ui.Text(c, "候选收件箱").FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).Shrink(0)
		if st.loaded && len(all) > 0 {
			ui.Text(c, fmt.Sprintf("共 %d 条", len(all))).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		}
		if st.feedbackCount > 0 {
			ui.Text(c, fmt.Sprintf("已记录纠正 %d 条", st.feedbackCount)).FontSize(textXs).
				TextColor(p.MutedForeground).Shrink(0)
		}
	})
	// 领域筛选 + 候选类型筛选（candidate_kind）。
	ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
		ui.Text(c, "领域").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		for _, d := range []struct{ id, label string }{
			{"", "全部领域"}, {"uvd", "无人车"}, {"shengbao", "盛包"},
		} {
			d := d
			cosOrcaChip(c, s, p, "ci-domain-"+d.id, d.label, st.filterDomain == d.id, func() {
				st.filterDomain = d.id
				cosChatImportClearPanel(st)
			})
		}
		ui.Text(c, "类型").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		for _, k := range []struct{ id, label string }{
			{"", "全部类型"}, {"task", "任务"}, {"decision", "决策"}, {"question", "问题"}, {"risk", "风险"},
		} {
			k := k
			cosOrcaChip(c, s, p, "ci-kind-"+k.id, k.label, st.filterKind == k.id, func() {
				st.filterKind = k.id
				cosChatImportClearPanel(st)
			})
		}
		ui.Text(c, "任务类型").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		opts := cosChatImportTaskTypeFilterOptions(st)
		curLbl := "全部"
		if strings.TrimSpace(st.filterTaskType) != "" {
			curLbl = cosChatImportTaskTypeLabelFor(st, st.filterTaskType)
		}
		a.cosChatImportSelectButton(c, s.key("ci-filter-tasktype"), "任务类型："+curLbl, p, cosChatImportInputHeight(narrow), st.busy, func(m *ui.Menu) {
			if m.Item("任务类型：全部").Radio(strings.TrimSpace(st.filterTaskType) == "").Chosen() {
				st.filterTaskType = ""
				cosChatImportClearPanel(st)
			}
			for _, opt := range opts {
				opt := opt
				if m.Item("任务类型：" + opt.Label).Radio(strings.TrimSpace(st.filterTaskType) == opt.Code).Chosen() {
					st.filterTaskType = opt.Code
					cosChatImportClearPanel(st)
				}
			}
		})
	})

	if st.loadingCandidates && len(all) == 0 {
		cosLoadingLine(c, p)
		ui.Text(c, "读取候选…").FontSize(textXs).TextColor(p.MutedForeground).Padding(0, 14, 8, 14)
		return
	}
	if st.notFound && len(all) == 0 {
		cosEmptyState(c, p, "暂未开通", "当前租户未开通对话转任务", "", nil)
		return
	}
	if st.candidatesErr != "" {
		if len(all) > 0 {
			// 部分失败：保留上次结果 + 中文提示 + 手动重试（不假成功）。
			ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(8).Padding(8, 10).
				Radius(radiusSm).Background(cosSemantic(p).WarningBg).Children(func() {
				ui.Icon(c, luCircleAlert).Size(14, 14).Shrink(0).TextColor(cosWarnInk(p))
				ui.Text(c, "候选刷新失败："+cosChatImportFriendlyErr(st.candidatesErr)+"（已显示上次结果）").
					FontSize(textSm).TextColor(cosWarnInk(p)).Grow(1).MinWidth(120).Wrap()
				if !st.candidatesForbidden {
					if mgBtn(c.Key(s.key("ci-refresh-retry")), p, btnOpt{
						V: btnOutlineSm, Sm: true, Label: "重试", Disabled: st.loadingCandidates || st.busy,
					}).Shrink(0).Clicked() {
						a.cosChatImportRefresh(s)
					}
				}
			})
		} else if st.candidatesForbidden {
			cosChatImportErrLine(c, p, st.candidatesErr)
			return
		} else {
			cosChatImportErrLine(c, p, st.candidatesErr)
			if mgBtn(c.Key(s.key("ci-load-retry")), p, btnOpt{
				V: btnOutline, Sm: true, Icon: luRotateCcw, Label: "重试", Disabled: st.loadingCandidates || st.busy,
			}).Shrink(0).Clicked() {
				a.cosChatImportRefresh(s)
			}
			return
		}
	}
	if len(all) == 0 {
		title := "暂无候选"
		detail := "导入聊天/会议记录并提取后，候选会显示在这里"
		if !cosChatImportCanWrite(s) {
			detail = "暂无可查看的候选"
		}
		cosEmptyState(c, p, title, detail, "刷新", func() { a.cosChatImportRefresh(s) })
		return
	}

	filtered := cosChatImportFilterCandidates(all, st.filterStatus, st.filterDomain, st.filterKind, st.filterTaskType)
	if len(filtered) == 0 {
		cosEmptyState(c, p, "没有符合条件的候选", "", "清空筛选", func() {
			st.filterStatus, st.filterDomain, st.filterKind, st.filterTaskType = "", "", "", ""
			cosChatImportClearPanel(st)
		})
		return
	}
	for _, cand := range filtered {
		cand := cand
		a.cosChatImportCandidateCard(c, s, p, st, cand, narrow)
	}
}

func cosChatImportKVRow(c *ui.Context, p *theme.Palette, label, value string) {
	ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(8).Children(func() {
		ui.Text(c, label).FontSize(textXs).TextColor(p.MutedForeground).Width(84).Shrink(0)
		ui.Text(c, cosChatImportMaskPhone(value)).FontSize(textSm).TextColor(p.Foreground).
			Grow(1).MinWidth(0).Wrap()
	})
}

func cosChatImportKVGrid(c *ui.Context, p *theme.Palette, fields map[string]any, narrow bool) {
	keys := cosChatImportSortedKeys(fields)
	if len(keys) == 0 {
		ui.Text(c, "关键字段：未提取").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		return
	}
	renderKV := func(ks []string) {
		for _, k := range ks {
			label := cosChatImportMaskPhone(cosChatImportFieldLabel(k))
			val := cosChatImportFieldValueString(fields[k])
			if k == "owner_user_id" {
				// 内部账号 ID 不原样展示：显示稳定短码（或空）。
				val = ""
				if v := strings.TrimSpace(cosChatImportFieldValueString(fields[k])); v != "" {
					val = "#" + cosChatImportShortCode(v)
				}
			}
			if strings.Contains(k, "due_at") || strings.Contains(k, "deadline") || k == "scheduled_at" || k == "depart_time" {
				if t := cosChatImportTimeLabel(val); t != "" {
					val = t
				}
			}
			val = cosChatImportMaskPhone(val)
			if strings.TrimSpace(val) == "" {
				val = "—"
			}
			ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Children(func() {
				ui.Text(c, label).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(88)
				ui.Text(c, val).FontSize(textSm).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
			})
		}
	}
	if narrow || len(keys) == 1 {
		ui.Column(c).FillWidth().Gap(4).Children(func() { renderKV(keys) })
		return
	}
	half := (len(keys) + 1) / 2
	ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(16).Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() { renderKV(keys[:half]) })
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() { renderKV(keys[half:]) })
	})
}

func (a *App) cosChatImportCandidateCard(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosChatImportState, cand cosChatImportCandidate, narrow bool) {
	canWrite := cosChatImportCanWrite(s)
	busy := st.busy || st.actBusy[cand.ID]
	kind := cosChatImportDisplayKind(cand)
	statusKey := strings.ToLower(strings.TrimSpace(cand.Status))
	if statusKey == "" {
		statusKey = "pending"
	}
	gen := st.genState[cand.ID]
	linked := cosChatImportLinkedWorkItemID(cand)
	if linked != "" {
		// 刷新后候选带 linked_work_item_id 即已生成任务（优先于本地旧的 pending）。
		gen = "generated"
	}
	title := cosChatImportMaskPhone(cand.Title)
	summary := cosChatImportMaskPhone(cand.Summary)
	ui.Column(c).FillWidth().Padding(12).Radius(radiusMd).Border(1, p.Border.Alpha(0.85)).
		Background(p.Card).Gap(8).Margin(0, 0, 10, 0).Children(func() {
		// 顶行：candidate_kind icon + 标签、领域/状态 chip、生成状态、聚合计数、短码。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
			ui.Icon(c, cosChatImportKindIcon(kind)).Size(14, 14).Shrink(0).TextColor(cosPrimaryInk(p))
			cosOrcaPill(c, p, cosChatImportKindLabel(kind), cosChatImportKindTone(kind))
			cosOrcaPill(c, p, cosChatImportDomainLabel(cand.Domain), cosChatImportDomainTone(cand.Domain))
			cosOrcaPill(c, p, cosChatImportStatusLabel(cand.Status), cosChatImportStatusTone(cand.Status))
			switch gen {
			case "generated":
				cosOrcaPill(c, p, "已生成任务", "green")
			case "pending":
				cosOrcaPill(c, p, "待生成", "amber")
			}
			if cand.Occurrences > 1 {
				cosOrcaPill(c, p, fmt.Sprintf("聚合 %d 条", cand.Occurrences), "blue")
			}
			if cosChatImportIsEmergency(cand) {
				cosOrcaPill(c, p, "高优应急", "red")
			}
			if code := cosChatImportShortCode(cand.ID); code != "" {
				note := "已复制短码：" + code
				ui.Text(c, "短码 #"+code).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
				cosUXCopyButton(c, s.key("ci-copy-cand-"+code), p, "复制短码", code, note, func() { st.copyNote = note })
				if st.copyNote == note {
					ui.Text(c, "已复制").FontSize(textXs).TextColor(cosIndGreen(p)).Shrink(0)
				}
			}
		})

		// 意图（task_type，字典优先；未知 code 原样+中文兜底）。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
			ui.Icon(c, cosChatImportTaskTypeIcon(cand.TaskType)).Size(13, 13).Shrink(0).TextColor(p.MutedForeground)
			ui.Text(c, "意图："+cosChatImportTaskTypeLabelFor(st, cand.TaskType)).FontSize(textSm).
				TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
		})

		// 标题 + 摘要（脱敏展示）。
		ui.Text(c, title).FontSize(14).FontWeight(600).TextColor(p.Foreground).Wrap()
		if summary != "" {
			ui.Text(c, summary).FontSize(textSm).TextColor(p.MutedForeground).Wrap()
		}

		// 元信息 pills：置信度 / 风险 / 优先级 / 实体匹配(entity_matches[]) / 负责人状态 / 议题。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
			pct := cosChatImportConfidencePct(cosChatImportConfidenceValue(cand))
			cosOrcaPill(c, p, fmt.Sprintf("置信 %d%%", pct), cosChatImportConfidenceTone(pct))
			cosOrcaPill(c, p, "风险 · "+cosChatImportRiskLabel(cand.RiskLevel), cosChatImportRiskTone(cand.RiskLevel))
			cosOrcaPill(c, p, "优先级 "+cosChatImportPriorityLabel(cand.Priority), cosChatImportPriorityTone(cand.Priority))
			for _, ep := range cosChatImportEntityPills(cand) {
				cosOrcaPill(c, p, ep.Label, ep.Tone)
			}
			if ol, ot := cosChatImportOwnerStatusPill(cand); ol != "" {
				cosOrcaPill(c, p, ol, ot)
			}
			if seg := strings.TrimSpace(cand.Segment); seg != "" {
				cosOrcaPill(c, p, "议题："+cosChatImportTruncate(cosChatImportMaskPhone(seg), 16), "default")
			} else if tp := strings.TrimSpace(cand.Topic); tp != "" {
				cosOrcaPill(c, p, "议题："+cosChatImportTruncate(cosChatImportMaskPhone(tp), 16), "default")
			}
		})

		// 关键字段 KV（合并顶层 owner_name/owner_user_id/due_at；显示层脱敏）。
		cosChatImportKVGrid(c, p, cosChatImportCandidateDisplayFields(cand), narrow)

		// 缺失字段警告。
		if len(cand.MissingFields) > 0 {
			labels := make([]string, 0, len(cand.MissingFields))
			for _, m := range cand.MissingFields {
				if l := cosChatImportFieldLabel(m); l != "" {
					labels = append(labels, l)
				}
			}
			sem := cosSemantic(p)
			ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Padding(6, 8).Radius(radiusSm).
				Background(sem.WarningBg).Children(func() {
				ui.Icon(c, luCircleAlert).Size(14, 14).Shrink(0).TextColor(sem.Warning)
				ui.Text(c, "缺失字段："+strings.Join(labels, "、")).FontSize(textSm).
					TextColor(sem.Warning).Grow(1).MinWidth(0).Wrap()
			})
		}
		sem := cosSemantic(p)
		// 需要澄清：status=needs_info 或后端 needs_clarification/缺字段/other/unknown/低任务类型置信。
		if statusKey == "needs_info" || cosChatImportNeedsClarification(cand) {
			ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Padding(6, 8).Radius(radiusSm).
				Background(sem.WarningBg).Children(func() {
				ui.Icon(c, luCircleAlert).Size(14, 14).Shrink(0).TextColor(sem.Warning)
				ui.Text(c, "需要澄清：请补充缺失字段或备注").FontSize(textSm).
					TextColor(sem.Warning).Grow(1).MinWidth(0).Wrap()
			})
		}
		// 应急高优：只生成候选/待办，不自动写平台（不显示平台写主按钮）。
		if cosChatImportIsEmergency(cand) {
			ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Padding(6, 8).Radius(radiusSm).
				Background(sem.DangerBg).Children(func() {
				ui.Icon(c, cosIconSiren).Size(14, 14).Shrink(0).TextColor(sem.Danger)
				ui.Text(c, "应急高优：仅生成候选/待办，需人工确认；不会自动写平台").FontSize(textSm).
					TextColor(sem.Danger).Grow(1).MinWidth(0).Wrap()
			})
		}
		// candidate_kind / 公告 / 噪声 / 客服运营回复提示。
		switch kind {
		case "decision":
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Padding(6, 8).Radius(radiusSm).
				Background(sem.InfoBg).Children(func() {
				ui.Icon(c, luInfo).Size(14, 14).Shrink(0).TextColor(sem.Info)
				ui.Text(c, "决策类：只记录，不生成待办").FontSize(textSm).
					TextColor(sem.Info).Grow(1).MinWidth(0).Wrap()
			})
		case "question":
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Padding(6, 8).Radius(radiusSm).
				Background(sem.WarningBg).Children(func() {
				ui.Icon(c, luCircleAlert).Size(14, 14).Shrink(0).TextColor(sem.Warning)
				ui.Text(c, "待澄清：请补充信息或负责人").FontSize(textSm).
					TextColor(sem.Warning).Grow(1).MinWidth(0).Wrap()
			})
		case "risk":
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Padding(6, 8).Radius(radiusSm).
				Background(sem.WarningBg).Children(func() {
				ui.Icon(c, cosIconChatRisk).Size(14, 14).Shrink(0).TextColor(sem.Warning)
				ui.Text(c, "风险提示：建议人工复核，不自动处理").FontSize(textSm).
					TextColor(sem.Warning).Grow(1).MinWidth(0).Wrap()
			})
		case "notice":
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Padding(6, 8).Radius(radiusSm).
				Background(sem.InfoBg).Children(func() {
				ui.Icon(c, luInfo).Size(14, 14).Shrink(0).TextColor(sem.Info)
				ui.Text(c, "客服公告：只归档，不生成待办").FontSize(textSm).
					TextColor(sem.Info).Grow(1).MinWidth(0).Wrap()
			})
		case "noise":
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Padding(6, 8).Radius(radiusSm).
				Background(p.Muted.Alpha(0.4)).Children(func() {
				ui.Icon(c, luX).Size(14, 14).Shrink(0).TextColor(p.MutedForeground)
				ui.Text(c, cosChatImportNoiseBanner(cand)).FontSize(textSm).
					TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
			})
		}

		// 建议动作（只读提示，不执行）。
		ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Children(func() {
			ui.Icon(c, luInfo).Size(13, 13).Shrink(0).TextColor(p.MutedForeground)
			ui.Text(c, "建议："+cosChatImportMaskPhone(cosChatImportActionLabel(cand))+"（仅提示，不执行）").
				FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
		})
		if strings.EqualFold(strings.TrimSpace(cand.Status), "merged") && strings.TrimSpace(cand.MergedInto) != "" {
			ui.Text(c, "已合并到 #"+cosChatImportShortCode(cand.MergedInto)).FontSize(textXs).
				TextColor(p.MutedForeground).Wrap()
		}

		// 证据展开。
		if len(cand.Evidence) > 0 {
			evLabel := fmt.Sprintf("证据 %d", len(cand.Evidence))
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				if mgBtn(c.Key(s.key("ci-ev-"+cosChatImportShortCode(cand.ID))), p, btnOpt{
					V: btnGhost, Sm: true, Icon: luEye, Label: evLabel,
				}).Shrink(0).Clicked() {
					st.expanded[cand.ID] = !st.expanded[cand.ID]
				}
			})
			if st.expanded[cand.ID] {
				evs := append([]cosChatImportEvidence(nil), cand.Evidence...)
				ui.Column(c).FillWidth().Gap(6).Padding(8, 10).Radius(radiusSm).
					Background(p.Muted.Alpha(0.28)).Children(func() {
					for i, ev := range evs {
						ev := ev
						ui.Column(c).FillWidth().Gap(3).Children(func() {
							ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
								ui.Text(c, fmt.Sprintf("证据 %d", i+1)).FontSize(textXs).FontWeight(600).
									TextColor(p.Foreground).Shrink(0).MaxLines(1)
								snd := strings.TrimSpace(cosChatImportMaskPhone(ev.Sender))
								if snd == "" || strings.EqualFold(snd, "speaker_unknown") {
									snd = "发言人未知"
								}
								ui.Text(c, snd).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
								if ts := strings.TrimSpace(ev.SentAt); ts != "" {
									if lbl := cosChatImportTimeLabel(ts); lbl != "" {
										ui.Text(c, lbl).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
									}
								} else {
									cosOrcaPill(c, p, "无时间", "default")
								}
								if ev.Seq > 0 {
									ui.Text(c, fmt.Sprintf("第 %d 条", ev.Seq)).FontSize(textXs).
										TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
								}
							})
							ui.Text(c, cosChatImportMaskPhone(ev.Quote)).FontSize(textSm).TextColor(p.Foreground).Wrap()
							locLabel := "查看原消息"
							if ev.Seq > 0 {
								locLabel = fmt.Sprintf("查看原消息 #%d", ev.Seq)
							}
							if mgBtn(c.Key(s.key("ci-ev-open-"+cosChatImportShortCode(cand.ID)+"-"+itoa(i))), p, btnOpt{
								V: btnOutlineSm, Sm: true, Icon: luEye, Label: locLabel,
							}).Shrink(0).Clicked() {
								st.previewOpen = true
								st.previewTab = "messages"
								st.previewMsgID = ev.MessageID
								st.previewMsgSeq = ev.Seq
							}
						})
					}
				})
			}
		}

		// 接受后的真实任务卡（已生成任务）；无 work_item 对象时只显示编号短码，不编造负责人/状态。
		if gen == "generated" {
			a.cosChatImportTaskCard(c, s, p, st, cand, linked)
		}

		// 写回执（脱敏展示）。
		if rc := st.receipts[cand.ID]; rc != "" {
			if st.receiptTones[cand.ID] == "err" {
				cosChatImportErrLine(c, p, rc)
			} else {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Icon(c, luCheck).Size(13, 13).Shrink(0).TextColor(cosIndGreen(p))
					ui.Text(c, cosChatImportMaskPhone(rc)).FontSize(textSm).FontWeight(600).TextColor(cosIndGreen(p)).
						Grow(1).MinWidth(0).Wrap()
				})
				if note := st.receiptNotes[cand.ID]; strings.TrimSpace(note) != "" {
					ui.Text(c, cosChatImportMaskPhone(note)).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
				}
			}
		}

		// 操作按钮：仅 owner/ops，pending/needs_info，且仅 task 类显示「确认并生成待办」。
		if canWrite && (statusKey == "pending" || statusKey == "needs_info") {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
				if kind == "task" {
					if mgBtn(c.Key(s.key("ci-accept-"+cosChatImportShortCode(cand.ID))), p, btnOpt{
						V: btnPrimary, Icon: luCheck, Label: "确认并生成待办", Disabled: busy,
					}).Shrink(0).Clicked() {
						a.cosChatImportOpenPanel(s, cand, "accept")
					}
				}
				if mgBtn(c.Key(s.key("ci-edit-"+cosChatImportShortCode(cand.ID))), p, btnOpt{
					V: btnOutlineSm, Sm: true, Icon: luSquarePen, Label: "补充/编辑", Disabled: busy,
				}).Shrink(0).Clicked() {
					a.cosChatImportOpenPanel(s, cand, "edit")
				}
				if mgBtn(c.Key(s.key("ci-merge-"+cosChatImportShortCode(cand.ID))), p, btnOpt{
					V: btnOutlineSm, Sm: true, Icon: luGitBranch, Label: "合并", Disabled: busy,
				}).Shrink(0).Clicked() {
					a.cosChatImportOpenPanel(s, cand, "merge")
				}
				if mgBtn(c.Key(s.key("ci-ignore-"+cosChatImportShortCode(cand.ID))), p, btnOpt{
					V: btnGhost, Sm: true, Icon: luX, Label: "忽略", Disabled: busy,
				}).Shrink(0).Clicked() {
					a.cosChatImportOpenPanel(s, cand, "ignore")
				}
			})
		}

		if st.panelID == cand.ID {
			a.cosChatImportPanel(c, s, p, st, cand, narrow)
		}
	})
}

// cosChatImportTaskCard 真实任务卡：有 work_item_id 即展示已生成任务 + 编号短码；
// 后端若附带 work_item 对象（兼容读取）则展示标题/负责人/状态/UI 路由（API 路径 /v1/... 不导航）。
func (a *App) cosChatImportTaskCard(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosChatImportState, cand cosChatImportCandidate, linkedID string) {
	wi := st.workItems[cand.ID]
	if strings.TrimSpace(wi.ID) == "" {
		wi.ID = strings.TrimSpace(linkedID)
	}
	if strings.TrimSpace(wi.ID) == "" {
		wi.ID = cosChatImportLinkedWorkItemID(cand)
	}
	if strings.TrimSpace(wi.Number) == "" && strings.TrimSpace(wi.ID) != "" {
		wi.Number = "#" + cosChatImportShortCode(wi.ID)
	}
	sem := cosSemantic(p)
	ui.Column(c).FillWidth().Padding(8, 10).Radius(radiusSm).
		Background(sem.SuccessBg).Border(1, sem.Success.Alpha(0.35)).Gap(4).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
			ui.Icon(c, luCheck).Size(14, 14).Shrink(0).TextColor(sem.Success)
			ui.Text(c, "已生成任务").FontSize(textSm).FontWeight(600).TextColor(sem.Success).Shrink(0)
			if stl := cosChatImportTaskStatusLabel(wi.StatusLabel); stl != "" {
				cosOrcaPill(c, p, stl, "green")
			} else if stl := cosChatImportTaskStatusLabel(wi.Status); stl != "" {
				cosOrcaPill(c, p, stl, "green")
			}
		})
		num := strings.TrimSpace(wi.Number)
		if num == "" && strings.TrimSpace(wi.ID) != "" {
			num = "#" + cosChatImportShortCode(wi.ID)
		}
		if num != "" {
			cosChatImportKVRow(c, p, "编号", num)
		}
		if t := strings.TrimSpace(wi.Title); t != "" {
			cosChatImportKVRow(c, p, "标题", t)
		}
		owner := strings.TrimSpace(wi.OwnerName)
		if owner == "" {
			owner = strings.TrimSpace(wi.Owner)
		}
		if owner != "" {
			cosChatImportKVRow(c, p, "负责人", owner)
		}
		if stl := cosChatImportTaskStatusLabel(wi.StatusLabel); stl != "" {
			cosChatImportKVRow(c, p, "状态", stl)
		} else if stl := cosChatImportTaskStatusLabel(wi.Status); stl != "" {
			cosChatImportKVRow(c, p, "状态", stl)
		}
		route := strings.TrimSpace(wi.Route)
		if route == "" {
			route = strings.TrimSpace(wi.URL)
		}
		// 后端的 work_item_url 可能是 API 路径（/v1/...），不是 UI 路由，不喂给导航。
		if route != "" && !strings.HasPrefix(route, "/v1/") && !strings.HasPrefix(route, "/api/") {
			if mgBtn(c.Key(s.key("ci-task-open-"+cosChatImportShortCode(cand.ID))), p, btnOpt{
				V: btnOutlineSm, Sm: true, Icon: luLink2, Label: "打开任务",
			}).Shrink(0).Clicked() {
				a.cosHandleLinkClick(route)
			}
		}
	})
}

func (a *App) cosChatImportSelectButton(c *ui.Context, key, label string, p *theme.Palette, h float32, disabled bool, build func(m *ui.Menu)) {
	b := ui.PopoverMenuButton(c.Key(key), label, build).Shrink(0).Height(h).Radius(radiusSm).
		Padding(0, 10).Border(1, p.Input).Background(p.Background)
	b.Label(label)
	b.Disabled(disabled)
}

func (a *App) cosChatImportPanel(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosChatImportState, cand cosChatImportCandidate, narrow bool) {
	busy := st.busy || st.actBusy[cand.ID]
	inputH := cosChatImportInputHeight(narrow)
	title := cosChatImportMaskPhone(cand.Title)
	ui.Column(c).FillWidth().Padding(10).Radius(radiusSm).Background(p.Muted.Alpha(0.4)).
		Gap(6).Children(func() {
		if st.panelErr != "" {
			cosChatImportErrLine(c, p, st.panelErr)
		}
		switch st.panelKind {
		case "accept":
			ui.Text(c, "确认接受「"+cosChatImportTruncate(title, 18)+"」并生成待办？").
				FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Wrap()
			ui.Text(c, "仅写 COS 待办，不写平台").FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
				if mgBtn(c.Key(s.key("ci-panel-cancel")), p, btnOpt{V: btnGhost, Sm: true, Label: "取消", Disabled: busy}).Shrink(0).Clicked() {
					cosChatImportClearPanel(st)
				}
				if mgBtn(c.Key(s.key("ci-accept-confirm")), p, btnOpt{
					V: btnPrimary, Sm: true, Icon: luCheck, Label: "确认接受", Disabled: busy,
				}).Shrink(0).Clicked() {
					a.cosChatImportSendAccept(s, cand)
				}
			})
		case "edit":
			ui.Text(c, "纠正候选（改类型/意图/字段）").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Wrap()
			// candidate_kind 下拉（后端只接受 task/decision/question/risk）。
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				ui.Text(c, "候选类型").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
				curKind := st.editKind
				if curKind == "" {
					curKind = cosChatImportCandidateKind(cand)
				}
				a.cosChatImportSelectButton(c, s.key("ci-edit-kind"), "类型："+cosChatImportKindLabel(curKind), p, inputH, busy, func(m *ui.Menu) {
					for _, opt := range cosChatImportKindOptions() {
						opt := opt
						if m.Item("类型：" + opt.Label).Radio(curKind == opt.Code).Chosen() {
							st.editKind = opt.Code
						}
					}
				})
			})
			// task_type 下拉（租户字典 GET /dictionary 动态；未知 code 原样+兜底）。
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				ui.Text(c, "意图（任务类型）").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
				curType := strings.TrimSpace(st.editTaskType)
				if curType == "" {
					curType = strings.TrimSpace(cand.TaskType)
				}
				opts := cosChatImportTaskTypeDictForState(st, cand.Domain)
				found := false
				for _, opt := range opts {
					if opt.Code == curType {
						found = true
						break
					}
				}
				if !found && curType != "" {
					opts = append([]cosChatImportTaskTypeOption{{Code: curType, Label: cosChatImportTaskTypeLabelFor(st, curType)}}, opts...)
				}
				if curType == "" && len(opts) > 0 {
					curType = opts[0].Code
				}
				a.cosChatImportSelectButton(c, s.key("ci-edit-tasktype"), "意图类型："+cosChatImportTaskTypeLabelFor(st, curType), p, inputH, busy, func(m *ui.Menu) {
					for _, opt := range opts {
						opt := opt
						if m.Item("意图类型：" + opt.Label).Radio(curType == opt.Code).Chosen() {
							st.editTaskType = opt.Code
						}
					}
				})
				// missing_fields 含 task_type 时不当普通字段输入（用下拉改）。
				hasTaskTypeMissing := false
				for _, mf := range cand.MissingFields {
					if strings.TrimSpace(mf) == "task_type" {
						hasTaskTypeMissing = true
						break
					}
				}
				if hasTaskTypeMissing {
					ui.Text(c, "任务类型待确认：请用上方意图下拉选择").
						FontSize(textXs).TextColor(cosWarnInk(p)).Wrap()
				}
			})
			fields := st.editFields
			for i := range fields {
				i := i
				label := fields[i].Label
				if strings.TrimSpace(label) == "" {
					label = cosChatImportFieldLabel(fields[i].Key)
				}
				ui.Column(c).FillWidth().Gap(2).Children(func() {
					ui.Text(c, label).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
					ui.TextInput(c.Key(s.key("ci-edit-in-"+cosChatImportShortCode(cand.ID)+"-"+itoa(i))), &st.editFields[i].Value).
						Label("编辑字段 "+label).Placeholder(label).
						FillWidth().Height(inputH).Radius(radiusSm).Background(p.Background).
						Border(1, p.Input).Padding(0, 10).Disabled(busy)
				})
			}
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				ui.Text(c, "备注").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
				ui.TextInput(c.Key(s.key("ci-edit-note")), &st.editNote).Label("编辑备注").
					Placeholder("备注（可选）").FillWidth().Height(inputH).Radius(radiusSm).
					Background(p.Background).Border(1, p.Input).Padding(0, 10).Disabled(busy)
			})
			// 纠正原因（多选；不选则按改动自动推断）。
			ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
				ui.Text(c, "纠正原因").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				for _, opt := range cosChatImportEditReasonOptions() {
					opt := opt
					on := st.editReasons != nil && st.editReasons[opt.Code]
					cosOrcaChip(c, s, p, "ci-edit-reason-"+opt.Code, opt.Label, on, func() {
						if st.editReasons == nil {
							st.editReasons = map[string]bool{}
						}
						st.editReasons[opt.Code] = !st.editReasons[opt.Code]
					})
				}
			})
			// collect 只回传变更字段；amount_cents 保持整数分、priority 校验枚举、task_type/owner_user_id 不走 fields。
			displayFields := cosChatImportCandidateDisplayFields(cand)
			collect := func() (map[string]any, string, string) {
				patch := map[string]any{}
				for _, f := range st.editFields {
					k := f.Key
					if k == "task_type" || k == "owner_user_id" {
						continue
					}
					cur := strings.TrimSpace(f.Value)
					orig := ""
					v0, hadOrig := displayFields[k]
					if hadOrig {
						orig = strings.TrimSpace(cosChatImportMaskPhone(cosChatImportFieldValueString(v0)))
					}
					if cur == orig {
						continue
					}
					if cur == "" {
						if hadOrig {
							patch[k] = nil
						}
						continue
					}
					switch k {
					case "amount_cents":
						n, err := strconv.ParseInt(cur, 10, 64)
						if err != nil || n < 0 {
							return nil, "", "金额（分）必须是整数"
						}
						patch[k] = n
					case "priority":
						v := strings.ToLower(cur)
						if v != "low" && v != "normal" && v != "high" && v != "urgent" {
							return nil, "", "优先级需为 low/normal/high/urgent"
						}
						patch[k] = v
					default:
						patch[k] = cosChatImportMaskPhone(cur)
					}
				}
				return patch, cosChatImportMaskPhone(strings.TrimSpace(st.editNote)), ""
			}
			changedTaskType := func() (string, bool) {
				nt := strings.TrimSpace(st.editTaskType)
				if nt == "" {
					return "", false
				}
				return nt, nt != strings.TrimSpace(cand.TaskType)
			}
			changedKind := func() (string, bool) {
				nk := strings.TrimSpace(st.editKind)
				if nk == "" {
					return cosChatImportCandidateKind(cand), false
				}
				return nk, nk != cosChatImportCandidateKind(cand)
			}
			selectedReasons := func() []string {
				out := []string{}
				for code, on := range st.editReasons {
					if on {
						out = append(out, code)
					}
				}
				return out
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
				if mgBtn(c.Key(s.key("ci-edit-cancel")), p, btnOpt{V: btnGhost, Sm: true, Label: "取消", Disabled: busy}).Shrink(0).Clicked() {
					cosChatImportClearPanel(st)
				}
				if mgBtn(c.Key(s.key("ci-edit-save")), p, btnOpt{V: btnPrimary, Sm: true, Icon: luCheck, Label: "纠正并保存", Disabled: busy}).Shrink(0).Clicked() {
					fm, note, cerr := collect()
					if cerr != "" {
						st.panelErr = cerr
						return
					}
					newKind, kindChanged := changedKind()
					newType, taskChanged := changedTaskType()
					fieldsChanged := len(fm) > 0
					selected := selectedReasons()
					if !kindChanged && !taskChanged && !fieldsChanged && note == "" && len(selected) == 0 {
						st.panelErr = "请先修改内容或选择纠正原因"
						return
					}
					body := map[string]any{}
					if len(fm) > 0 {
						body["fields"] = fm
					}
					if kindChanged {
						body["candidate_kind"] = newKind
					}
					if taskChanged {
						body["task_type"] = newType
					}
					if note != "" {
						body["note"] = note
					}
					reasons := append([]string{}, selected...)
					if taskChanged {
						reasons = append(reasons, "intent_wrong")
					}
					if fieldsChanged {
						reasons = append(reasons, "fields_wrong")
					}
					for _, mf := range cand.MissingFields {
						if mf == "task_type" || mf == "" {
							continue
						}
						for k := range fm {
							if k == mf {
								reasons = append(reasons, "missing_fields")
								break
							}
						}
					}
					if len(reasons) == 0 {
						reasons = []string{"other"}
					}
					receipt := "已记录纠正，用于后续优化"
					if strings.EqualFold(strings.TrimSpace(cand.Status), "needs_info") {
						receipt += " · 已刷新字段/状态，请核对"
					}
					a.cosChatImportPatchDo(s, cand.ID, "edit", body, receipt, reasons)
				}
				if mgBtn(c.Key(s.key("ci-edit-needs-info")), p, btnOpt{
					V: btnOutlineSm, Sm: true, Label: "标记需补充", Disabled: busy,
				}).Shrink(0).Clicked() {
					fm, note, cerr := collect()
					if cerr != "" {
						st.panelErr = cerr
						return
					}
					body := map[string]any{"status": "needs_info"}
					if len(fm) > 0 {
						body["fields"] = fm
					}
					if newKind, changed := changedKind(); changed {
						body["candidate_kind"] = newKind
					}
					if newType, changed := changedTaskType(); changed {
						body["task_type"] = newType
					}
					if note != "" {
						body["note"] = note
					}
					reasons := selectedReasons()
					if len(reasons) == 0 {
						reasons = []string{"missing_fields"}
					}
					a.cosChatImportPatchDo(s, cand.ID, "needs_info", body, "已标记需补充", reasons)
				}
			})
		case "merge":
			ui.Text(c, "合并到已有事项").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Wrap()
			others := make([]cosChatImportCandidate, 0, len(st.candidates))
			for _, oc := range st.candidates {
				if oc.ID == cand.ID || strings.EqualFold(strings.TrimSpace(oc.Status), "merged") {
					continue
				}
				if strings.TrimSpace(cand.BatchID) != "" && strings.TrimSpace(oc.BatchID) != "" && oc.BatchID != cand.BatchID {
					continue // 后端 merged_into 必须同批次候选
				}
				others = append(others, oc)
			}
			if len(others) > 0 {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
					for _, oc := range others {
						oc := oc
						code := cosChatImportShortCode(oc.ID)
						v := btnOutlineSm
						if st.mergeInto == oc.ID {
							v = btnPrimary
						}
						b := mgBtn(c.Key(s.key("ci-merge-pick-"+code)), p, btnOpt{
							V: v, Sm: true, Label: "#" + code, Disabled: busy,
						}).Shrink(0)
						b.Tooltip(cosChatImportTruncate(cosChatImportMaskPhone(oc.Title), 30))
						if b.Clicked() {
							st.mergeInto = oc.ID
							st.mergeManual = code
						}
					}
				})
			}
			ui.TextInput(c.Key(s.key("ci-merge-target")), &st.mergeManual).Label("合并目标短码").
				Placeholder("同批次候选短码（如 #A1B2C3D4）").FillWidth().Height(inputH).Radius(radiusSm).
				Background(p.Background).Border(1, p.Input).Padding(0, 10).Disabled(busy)
			ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
				if mgBtn(c.Key(s.key("ci-merge-cancel")), p, btnOpt{V: btnGhost, Sm: true, Label: "取消", Disabled: busy}).Shrink(0).Clicked() {
					cosChatImportClearPanel(st)
				}
				if mgBtn(c.Key(s.key("ci-merge-confirm")), p, btnOpt{V: btnPrimary, Sm: true, Icon: luCheck, Label: "确认合并", Disabled: busy}).Shrink(0).Clicked() {
					raw := strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(st.mergeManual), "#"))
					if raw == "" {
						st.panelErr = "请选择或输入合并目标短码"
						return
					}
					targetID := ""
					for _, oc := range others {
						if cosChatImportShortCode(oc.ID) == raw {
							targetID = oc.ID
							break
						}
					}
					if targetID == "" {
						st.panelErr = "未找到该短码对应的同批次候选，请从列表选择"
						return
					}
					a.cosChatImportPatchDo(s, cand.ID, "merge", map[string]any{"status": "merged", "merged_into": targetID}, "", []string{"duplicate"})
				}
			})
		case "ignore":
			ui.Text(c, "忽略候选").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Wrap()
			ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
				ui.Text(c, "原因").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				for _, opt := range cosChatImportIgnoreReasonOptions() {
					opt := opt
					on := st.ignoreReason == opt.Code
					cosOrcaChip(c, s, p, "ci-ignore-reason-"+opt.Code, opt.Label, on, func() {
						if on {
							st.ignoreReason = ""
						} else {
							st.ignoreReason = opt.Code
						}
					})
				}
			})
			ui.TextInput(c.Key(s.key("ci-ignore-note")), &st.ignoreNote).Label("忽略原因输入框").
				Placeholder("补充说明（可选）").FillWidth().Height(inputH).Radius(radiusSm).
				Background(p.Background).Border(1, p.Input).Padding(0, 10).Disabled(busy)
			ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
				if mgBtn(c.Key(s.key("ci-ignore-cancel")), p, btnOpt{V: btnGhost, Sm: true, Label: "取消", Disabled: busy}).Shrink(0).Clicked() {
					cosChatImportClearPanel(st)
				}
				if mgBtn(c.Key(s.key("ci-ignore-confirm")), p, btnOpt{V: btnDanger, Sm: true, Icon: luX, Label: "确认忽略", Disabled: busy}).Shrink(0).Clicked() {
					body := map[string]any{"status": "ignored"}
					if note := strings.TrimSpace(st.ignoreNote); note != "" {
						body["note"] = cosChatImportMaskPhone(note)
					}
					var reasons []string
					if st.ignoreReason != "" {
						reasons = []string{st.ignoreReason}
					}
					a.cosChatImportPatchDo(s, cand.ID, "ignore", body, "已忽略", reasons)
				}
			})
		}
	})
}

func (a *App) cosChatImportWorkbenchToolRows(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if !cosChatImportNavVisible(s) {
		return
	}
	active := s.section == cosSecChatImport
	ui.Row(c).FillWidth().AlignItems(ui.Center).Padding(10, 6, 4, 6).Children(func() {
		ui.Text(c, "工具").FontSize(cosTextMeta).TextColor(p.MutedForeground).Grow(1)
	})
	row := ui.ButtonBase(c.Key(s.key("ci-sidebar-row"))).FillWidth().Shrink(0).Height(52).Radius(8).
		Padding(4, 8).AlignItems(ui.Center).Gap(8).Margin(0, 0, 2, 0).Label("对话转任务")
	if active {
		row.Background(p.SidebarAccent).Border(1, cosNavActiveBorder(p))
	} else {
		row.Border(1, p.Border.Alpha(0))
		if row.Hovered() {
			row.Background(rowHover(p))
		}
	}
	row.Children(func() {
		cosNavIconTile(c, p, cosSectionIcon(cosSecChatImport), active)
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			ink, weight := cosNavTitleStyle(p, active)
			ui.Text(c, "对话转任务").FontSize(cosTextRow).FontWeight(weight).TextColor(ink).MaxLines(1)
			ui.Text(c, "聊天/会议记录转候选待办").FontSize(cosTextMeta).TextColor(p.MutedForeground).
				MaxLines(1).Ellipsis("…")
		})
	})
	if row.Clicked() {
		a.cosEnterSection(s, cosSecChatImport)
	}
}
