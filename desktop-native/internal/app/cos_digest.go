package app

// 「深挖今天」协作房间（Alma Agent 融合设计 ③，2026-12-28）：工作台一键把今日
// 运营摘要 + Top 报警塞进 Alma 原生 bot 房间（POST /api/rooms，memberBotIds=[COS 助手]），
// 房间里的结论回到工作台一条卡；「打开房间」进 Alma 原生会话看完整对话。
//
// 真值（读码）：CreateRoom(ctx, {title, memberBotIds}) → *BotRoom{ThreadID}；
// 房间线程的消息发送= 共享 socket 发 generate_response（server handleBotRoomSend
// 拦截房间线程的 generate_response，同 cosAskSend 帧型）；线程读取= c.Thread。
// 复用 Alma 原生 bot rooms，不重造；摘要只拼已加载到内存的数据，零新请求；没数据
// 如实报错不编。

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosDigestState struct {
	tenant  string // 结论属于哪个租户（切租户后不拿旧租户结论当新的）
	running bool
	roomTID string
	reply   string // 今日结论（助手回复首行摘要）
	full    string // 完整回复
	err     string
	gen     int
}

var cosDigestSt *cosDigestState

func cosDigestGet() *cosDigestState {
	if cosDigestSt == nil {
		cosDigestSt = &cosDigestState{}
	}
	return cosDigestSt
}

// cosDigestPrompt 今日摘要 + Top 报警（只拼内存数据）。没任何已加载数据 → ok=false。
func cosDigestPrompt(s *cosPanel) (string, bool) {
	cur := ""
	if s.client != nil {
		cur, _ = s.client.tenantInfo()
	}
	lines := []string{"【深挖今天】请按 R1–R11 规则给我今天最该做的 3 件事和各自负责人；只给建议，不要执行任何操作。"}
	got := false
	// 无人车租户：用今日任务/车辆概况（platform 数据）；不要拿盛包 R1–R11 套它。
	if u := cosUnmannedGet(); u.tasks != nil && u.tenant == cur {
		got = true
		lines[0] = "【深挖今天】请结合无人车今日任务与车辆概况，给我今天最该做的 3 件事和各自负责人；只给建议，不要执行任何操作。"
		t := u.tasks
		lines = append(lines, fmt.Sprintf("今日任务：共 %d 条（计划 %d · 在途 %d · 到达 %d · 已完成 %d · 取消 %d）",
			t.Total, t.Counts["planned"], t.Counts["enroute"], t.Counts["arrived"], t.Counts["completed"], t.Counts["cancelled"]))
		if v := u.veh; v != nil {
			lines = append(lines, fmt.Sprintf("车辆：共 %d 台（在线 %d · 充电 %d · 空闲 %d · 维修 %d · 低电量 %d）",
				v.Total, v.Counts["online"], v.Counts["charging"], v.Counts["idle"], v.Maintenance, v.LowBattery))
		}
	}
	if bf := s.brief; bf != nil {
		got = true
		ex, wf := bf.Execution, bf.Workflow
		lines = append(lines, fmt.Sprintf("今日运营：新单 %d（昨日 %d）· 金额 ¥%.2f · 存量 %d 单 已签收 %.1f%% · 人工待办 %d/%d 条",
			bf.TodayOrders.Count, bf.TodayOrders.PreviousDayCount, bf.TodayOrders.AmountTotal,
			ex.ActiveOrders, ex.SignedRate, wf.ManualPending, wf.Total))
		for i, pr := range bf.Priorities {
			if i >= 3 {
				break
			}
			lines = append(lines, fmt.Sprintf("风险 %d：%s — %s", i+1, pr.Category, pr.Title))
		}
	}
	if ast := cosalertsSt; ast != nil && ast.data != nil && ast.data.Alerts != nil {
		got = true
		rules := cosalertsSortRules(ast.data.Alerts.Alerts)
		if len(rules) > 0 {
			lines = append(lines, "Top 报警：")
			for i, r := range rules {
				if i >= 3 {
					break
				}
				lines = append(lines, fmt.Sprintf("- %s %s：%d 条 · 责任 %s", r.Rule, r.Title, r.Count, orDash(r.Owner)))
			}
		}
	}
	if len(s.approvals) > 0 {
		got = true
		lines = append(lines, fmt.Sprintf("待批审批 %d 张", len(s.approvals)))
	}
	if s.inbox != nil && len(s.inbox.Items) > 0 {
		got = true
		lines = append(lines, fmt.Sprintf("待办/通知 %d 条", len(s.inbox.Items)))
	}
	if !got {
		return "", false
	}
	return strings.Join(lines, "\n"), true
}

// cosDigestStart 开 Alma 原生 bot 房间（成员=COS 助手），把今日摘要塞进去，等结论。
func (a *App) cosDigestStart(s *cosPanel) {
	d := cosDigestGet()
	if d.running {
		return
	}
	cur, curName := s.client.tenantInfo()
	if cosIsEmptyUnmannedDemo(cur, curName) {
		d.err = "当前是旧演示租户（无平台数据）——先切到「无人车运营台账」再深挖"
		return
	}
	prompt, ok := cosDigestPrompt(s)
	if !ok {
		d.err = "今日运营/报警数据还没加载 —— 先点顶栏「刷新」再来深挖"
		return
	}
	c := a.client
	if c == nil {
		d.err = "小诺服务未就绪"
		return
	}
	d.gen++
	gen := d.gen
	d.tenant = cur
	d.running, d.err, d.reply, d.full, d.roomTID = true, "", "", "", ""
	go func() {
		ctx, cancel := context.WithTimeout(a.ctxOrBg(), 20*time.Second)
		// 复用已有「深挖今天」房间（房间列表 newest-first）：重复点只更新同一个房间，
		// 不再每次新建一串“深挖今天 · 时间”房间（2026-12-28 创始人截图）。
		var room *api.BotRoom
		var err error
		if rooms, listErr := c.ListRooms(ctx); listErr == nil {
			for i := range rooms {
				if strings.HasPrefix(strings.TrimSpace(rooms[i].Title), "深挖今天") {
					r := rooms[i]
					room = &r
					break
				}
			}
		}
		if room == nil {
			// 按 slug=cos 动态解析当前租户实例的 COS 助手 bot（不写死全局 id）。
			botID, berr := a.cosAlmaBotIDBySlug("cos")
			if berr != nil {
				cancel()
				a.cosMutateState(s, func() {
					if d.gen == gen {
						d.running = false
						d.err = "当前租户尚未配置 COS 助手（Alma 里没有 slug=cos 的机器人），无法创建深挖房间"
					}
				})
				return
			}
			room, err = c.CreateRoom(ctx, map[string]any{
				"title":        "深挖今天 · " + time.Now().Format("01-02 15:04"),
				"memberBotIds": []string{botID},
			})
		}
		cancel()
		if err != nil || room == nil {
			errMsg := "开房间失败"
			if err != nil {
				errMsg += "：" + err.Error()
			}
			a.cosMutateState(s, func() {
				if d.gen == gen {
					d.running, d.err = false, errMsg
				}
			})
			return
		}
		tid := room.ThreadID
		a.cosMutateState(s, func() {
			if d.gen == gen {
				d.roomTID = tid
			}
		})
		if sock := a.socket; sock != nil {
			_ = sock.Send(a.ctxOrBg(), "generate_response", map[string]any{
				"threadId":    tid,
				"userMessage": map[string]any{"role": "user", "parts": []api.Part{{Type: "text", Text: prompt}}},
			})
		}
		// 等房间结论（≤3 分钟；轮询独立，切分区也不丢）。
		deadline := time.Now().Add(3 * time.Minute)
		for time.Now().Before(deadline) {
			time.Sleep(2 * time.Second)
			ctx2, cancel2 := context.WithTimeout(a.ctxOrBg(), cosAskHTTPTimeout)
			twm, err2 := c.Thread(ctx2, tid)
			cancel2()
			if err2 != nil {
				continue
			}
			if reply, ok := cosDiagFindReply(twm.Messages, prompt); ok {
				a.cosMutateState(s, func() {
					if d.gen == gen {
						d.running, d.reply, d.full = false, firstLine(reply), reply
					}
				})
				return
			}
		}
		a.cosMutateState(s, func() {
			if d.gen == gen {
				d.running = false
				if d.reply == "" {
					d.err = "3 分钟没等到结论 —— 点「打开房间」看完整对话，或重试"
				}
			}
		})
	}()
}

// cosDigestCleanupDuplicateRooms 清理重复的「深挖今天」房间：保留最新（列表第一个），
// 其余只移除房间（DeleteRoom deleteThread=false，对话线程保留可查），不删历史内容。
func (a *App) cosDigestCleanupDuplicateRooms(s *cosPanel) {
	if s == nil || a.client == nil {
		return
	}
	c := a.client
	go func() {
		ctx, cancel := context.WithTimeout(a.ctxOrBg(), 20*time.Second)
		defer cancel()
		rooms, err := c.ListRooms(ctx)
		if err != nil {
			a.cosMutateState(s, func() { s.note = "清理深挖房间失败：" + err.Error() })
			return
		}
		seenKeep := false
		removed := 0
		for i := range rooms {
			if !strings.HasPrefix(strings.TrimSpace(rooms[i].Title), "深挖今天") {
				continue
			}
			if !seenKeep {
				seenKeep = true
				continue
			}
			if err := c.DeleteRoom(ctx, rooms[i].ThreadID, false); err == nil {
				removed++
			}
		}
		a.cosMutateState(s, func() {
			if removed > 0 {
				s.note = fmt.Sprintf("已清理 %d 个重复深挖房间（对话线程保留）", removed)
			} else {
				s.note = "没有需要清理的重复深挖房间"
			}
		})
	}()
}

// cosDigestCleanupBtn 小按钮：清理重复深挖房间。
func (a *App) cosDigestCleanupBtn(c *ui.Context, s *cosPanel, p *theme.Palette, key string) {
	b := ui.ButtonBase(c.Key(key)).Shrink(0).Label("清理旧房间")
	b.Children(func() { ui.Text(c, "清理旧房间").FontSize(textXs).TextColor(p.MutedForeground) })
	if b.Clicked() {
		a.cosDigestCleanupDuplicateRooms(s)
	}
}

// cosDigestEntryBtn 头部次级小钮：深挖今天入口（2026-12-29 降级——原来 idle 态
// 占一整行「入口钮+说明+清理旧房间」，现只留与逐条处理/业务规则同级的小钮；
// 有结论/进行中/报错时不画双入口，由 cosDigestCard 原位展示）。
func (a *App) cosDigestEntryBtn(c *ui.Context, s *cosPanel, p *theme.Palette) {
	d := cosDigestGet()
	if d.running || d.reply != "" || d.err != "" {
		return
	}
	if cur, _ := s.client.tenantInfo(); d.tenant != "" && d.tenant != cur {
		return // 旧租户状态不显示入口（cosDigestCard 同口径）
	}
	b := ui.ButtonBase(c.Key("wb-digest-entry")).Shrink(0).Radius(999).Padding(3.25, 9.75).
		AlignItems(ui.Center)
	b.Children(func() { ui.Text(c, "深挖今天").FontSize(textXs).TextColor(p.MutedForeground) })
	if b.Clicked() {
		a.cosDigestStart(s)
	}
}

// cosDigestCard 工作台「深挖今天」状态行（2026-12-29）：入口已降级为头部次级小钮，
// 这里只画 running=等结论 / done=结论+打开房间 / err=红字+重试；idle 不占行。
func (a *App) cosDigestCard(c *ui.Context, s *cosPanel, p *theme.Palette) {
	d := cosDigestGet()
	if cur, _ := s.client.tenantInfo(); d.tenant != "" && d.tenant != cur {
		return // 旧租户结论不跨租户显示
	}
	if d.running {
		ui.Row(c).FillWidth().Shrink(0).Padding(4, 12, 4, 12).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Spinner(c).FontSize(textXs)
			ui.Text(c, "深挖今天：房间已开，正在等多 bot 调查…（可继续做别的，结论会回到这里）").
				FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
		})
		return
	}
	if d.reply != "" {
		ui.Row(c).FillWidth().Shrink(0).Margin(4, 12, 4, 12).Padding(8).Radius(radiusSm).
			Border(1, p.Border).AlignItems(ui.Center).Gap(6).Children(func() {
			g2Badge(c, "今日结论", cosIndGreen(p), ui.Color{}, p.Border)
			ui.Text(c, "「"+d.reply+"」").FontSize(textXs).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			open := ui.ButtonBase(c.Key("wb-digest-open")).Shrink(0).Label("打开房间")
			open.Children(func() { ui.Text(c, "打开房间").FontSize(textXs).TextColor(p.MutedForeground) })
			if open.Clicked() && d.roomTID != "" {
				a.navigate(d.roomTID)
			}
			again := ui.ButtonBase(c.Key("wb-digest-again")).Shrink(0).Label("重新深挖")
			again.Children(func() { ui.Text(c, "重新深挖").FontSize(textXs).TextColor(p.MutedForeground) })
			if again.Clicked() {
				a.cosDigestStart(s)
			}
			a.cosDigestCleanupBtn(c, s, p, "wb-digest-clean-done")
		})
		return
	}
	if d.err != "" {
		ui.Row(c).FillWidth().Shrink(0).Padding(2, 12, 2, 12).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, d.err).FontSize(textXs).TextColor(p.Destructive).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			retry := ui.ButtonBase(c.Key("wb-digest-retry")).Shrink(0).Label("重试")
			retry.Children(func() { ui.Text(c, "重试").FontSize(textXs).TextColor(p.MutedForeground) })
			if retry.Clicked() {
				a.cosDigestStart(s)
			}
		})
	}
}
