package app

// 「小诺 AI 助手中心」（2026-12-28）：
// 把平台后端 /v1/tenants/{id}/assistants 的业务岗位助手目录接入 Orvia：
// - 按租户看到可用助手（盛包 6 个业务助手；无人车 = Ops/Finance/制度/流程/台账）；
// - 查看职责/能力/边界/工具白名单（只读边界展示给用户）；
// - 直接在本页对话：POST /v1/tenants/{id}/chat（agent_id + history + 界面上下文），
//   展示回答、模型/trace、工具轨迹（模型真的调了哪些只读工具）与下一问建议；
// - 添加/移除「我的助手」写 assistant_installs（owner/ops 才显示，写 event_log）。
// 只读查询；所有写操作仍走审批/人点，AI 不代批。

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecAI = "ai"

type cosAIAssistant struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Icon         string   `json:"icon"`
	Role         string   `json:"role"`
	Domain       string   `json:"domain"`
	Category     string   `json:"category"`
	Tagline      string   `json:"tagline"`
	Description  string   `json:"description"`
	Examples     []string `json:"examples"`
	Duties       []string `json:"duties"`
	Capabilities []string `json:"capabilities"`
	Boundaries   []string `json:"boundaries"`
	Tools        []string `json:"tools"`
	Installed    bool     `json:"installed"`
	Builtin      bool     `json:"builtin"`
}

type cosAICatalog struct {
	Assistants     []cosAIAssistant `json:"assistants"`
	Count          int              `json:"count"`
	InstalledCount int              `json:"installed_count"`
	Mode           string           `json:"mode"`
	ScopeLabel     string           `json:"scope_label"`
	ScopeNote      string           `json:"scope_note"`
	CanManage      bool             `json:"can_manage"`
}

type cosAIToolTrace struct {
	Tool        string `json:"tool"`
	ResultChars int    `json:"result_chars"`
	Turn        int    `json:"turn"`
	Result      string `json:"result,omitempty"` // 后端 SSE/chat 带回的真实工具返回（截断 8000 字）
}

type cosAIChatResp struct {
	Answer           string                `json:"answer"`
	Model            string                `json:"model"`
	TraceID          string                `json:"trace_id"`
	ToolTrace        []cosAIToolTrace      `json:"tool_trace"`
	Suggestions      []string              `json:"suggestions"`
	Choices          []cosAIChoice         `json:"choices"`
	Usage            *cosAIUsage           `json:"usage"`
	Deep             bool                  `json:"deep"`
	PendingApprovals []cosAIApproval       `json:"pending_approvals"`
	Mentions         *cosChatMentions      `json:"mentions"`
	Attachments      []cosWBChatAttachment `json:"attachments"`
	// 贴图卸货闭环：后端识别到车牌并生成 trip.unload 确认卡时带回（id/plate_no 等真实字段）。
	// 工作台只在用户明确选「1 卸货确认」时据此定位今日到站待卸任务并调真实 confirm-unload。
	UnloadRequest *cosAIUnloadRequest `json:"unload_request,omitempty"`
	Domain        string              `json:"domain"`
	ErrorMessage  string              `json:"-"`
}

type cosAIMsg struct {
	Role        string
	Content     string
	Model       string
	TraceID     string
	Tools       []cosAIToolTrace
	Suggestions []string
	Err         bool
}

type cosAIState struct {
	tenant  string
	roleSig string
	loading bool
	err     string
	catalog *cosAICatalog

	activeID string
	msgs     map[string][]cosAIMsg
	input    string
	busy     bool
	chatErr  string
}

var cosAISt *cosAIState

// cosAIReset 退出/换租户清空小诺 AI 助手对话（避免上一租户的 msgs 被带入新租户 history）。
func cosAIReset() {
	if cosAISt == nil {
		return
	}
	cosAISt = &cosAIState{msgs: map[string][]cosAIMsg{}}
}

func cosAIGet() *cosAIState {
	if cosAISt == nil {
		cosAISt = &cosAIState{msgs: map[string][]cosAIMsg{}}
	}
	if cosAISt.msgs == nil {
		cosAISt.msgs = map[string][]cosAIMsg{}
	}
	return cosAISt
}

func (st *cosAIState) activeAssistant() *cosAIAssistant {
	if st.catalog == nil || st.activeID == "" {
		return nil
	}
	for i := range st.catalog.Assistants {
		if st.catalog.Assistants[i].ID == st.activeID {
			return &st.catalog.Assistants[i]
		}
	}
	return nil
}

func (c *cosClient) aiAssistantsCatalog() (*cosAICatalog, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	resp, err := c.do(http.MethodGet, fmt.Sprintf("/v1/tenants/%s/assistants", tenant), nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		if resp.StatusCode == 404 {
			return nil, cosErrf(404, "当前租户没有助手目录")
		}
		return nil, cosErrf(resp.StatusCode, "助手目录读取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosAICatalog
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) aiAssistantInstall(id string, install bool) error {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return fmt.Errorf("未登录")
	}
	method := http.MethodPost
	if !install {
		method = http.MethodDelete
	}
	path := fmt.Sprintf("/v1/tenants/%s/assistants/%s/install", tenant, url.PathEscape(id))
	resp, err := c.do(method, path, []byte(`{}`))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 400 {
		return cosErrf(resp.StatusCode, "操作失败（HTTP %d）：%s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

func cosAIHistory(msgs []cosAIMsg) []map[string]string {
	// 仅带最近 6 条非空对话（user/assistant），不把错误提示/工具轨迹塞回模型
	out := make([]map[string]string, 0, 6)
	for i := len(msgs) - 1; i >= 0 && len(out) < 6; i-- {
		m := msgs[i]
		if m.Err || strings.TrimSpace(m.Content) == "" {
			continue
		}
		role := m.Role
		if role != "assistant" {
			role = "user"
		}
		out = append([]map[string]string{{"role": role, "content": m.Content}}, out...)
	}
	return out
}

func (c *cosClient) aiChat(agentID, domain, question string, history []map[string]string) (*cosAIChatResp, error) {
	return c.aiChatContext(agentID, domain, question, history, map[string]any{
		"screen": "ai_assistant", "screen_name": "小诺 AI 助手", "agent_id": agentID,
	})
}

// aiChatContext 同 aiChat，但允许调用方带上当前界面上下文（底部 COS 助手会传当前分区名）。
func (c *cosClient) aiChatContext(agentID, domain, question string, history []map[string]string, context map[string]any) (*cosAIChatResp, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	if domain == "" {
		domain = "通用"
	}
	if context == nil {
		context = map[string]any{"screen": "ai_assistant", "screen_name": "小诺 AI 助手", "agent_id": agentID}
	}
	body := map[string]any{
		"question": question,
		"agent_id": agentID,
		"mode":     "ledger",
		"domain":   domain,
		"history":  history,
		"context":  context,
	}
	raw, _ := json.Marshal(body)
	resp, err := c.doLong(http.MethodPost, fmt.Sprintf("/v1/tenants/%s/chat", tenant), raw, 180*time.Second)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 6<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		detail := ""
		if d, ok := m["detail"]; ok {
			switch v := d.(type) {
			case string:
				detail = v
			case map[string]any:
				if x, ok := v["detail"]; ok {
					detail = fmt.Sprintf("%v", x)
				} else if x, ok := v["title"]; ok {
					detail = fmt.Sprintf("%v", x)
				}
			}
		}
		if detail == "" {
			if t, ok := m["title"]; ok {
				detail = fmt.Sprintf("%v", t)
			}
		}
		if detail == "" {
			detail = strings.TrimSpace(string(b))
		}
		if resp.StatusCode == 409 && strings.Contains(string(b), "MODEL_NOT_CONFIGURED") {
			return nil, cosErrf(resp.StatusCode, "本租户还没配置模型 key（MODEL_NOT_CONFIGURED），暂时不能问 AI。")
		}
		if resp.StatusCode == 429 {
			return nil, cosErrf(resp.StatusCode, "模型预算/额度已用完（HTTP 429）：%s", detail)
		}
		return nil, cosErrf(resp.StatusCode, "AI 回答失败（HTTP %d）：%s", resp.StatusCode, detail)
	}
	var out cosAIChatResp
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (a *App) cosAIEnsure(s *cosPanel) {
	st := cosAIGet()
	cur, _ := s.client.tenantInfo()
	uid, _, role, _, _ := s.client.myIdentity()
	sig := cur + "|" + uid + "|" + role
	if cur == "" || st.loading {
		return
	}
	if st.catalog != nil && st.tenant == cur && st.roleSig == sig {
		return
	}
	st.loading, st.err, st.tenant, st.roleSig = true, "", cur, sig
	go func() {
		d, err := s.client.aiAssistantsCatalog()
		a.cosMutateState(s, func() {
			if c2, _ := s.client.tenantInfo(); c2 != cur {
				st.loading = false // 租户已变：别让旧状态的 loading 永远卡住
				return
			}
			st.loading = false
			if err != nil {
				st.err, st.catalog = err.Error(), nil
				return
			}
			st.catalog, st.err = d, ""
			if st.activeID != "" {
				found := false
				for _, x := range d.Assistants {
					if x.ID == st.activeID {
						found = true
						break
					}
				}
				if !found {
					st.activeID = ""
				}
			}
		})
	}()
}

func (a *App) cosAIToggleInstall(s *cosPanel, id string, install bool) {
	st := cosAIGet()
	if st.loading {
		return
	}
	cur, _ := s.client.tenantInfo()
	go func() {
		err := s.client.aiAssistantInstall(id, install)
		a.cosMutateState(s, func() {
			if c2, _ := s.client.tenantInfo(); c2 != cur {
				return
			}
			if err != nil {
				st.err = err.Error()
				return
			}
			s.note = "已更新我的助手"
			st.tenant = ""
			st.catalog = nil
			a.cosAIEnsure(s)
		})
	}()
}

func (a *App) cosAISend(s *cosPanel, text string) {
	st := cosAIGet()
	text = strings.TrimSpace(text)
	if text == "" || st.busy {
		return
	}
	asst := st.activeAssistant()
	if asst == nil {
		return
	}
	st.input = ""
	st.chatErr = ""
	st.busy = true
	agentID, domain := asst.ID, asst.Domain
	cur, _ := s.client.tenantInfo()
	history := cosAIHistory(st.msgs[agentID])
	st.msgs[agentID] = append(st.msgs[agentID], cosAIMsg{Role: "user", Content: text})
	if len(st.msgs[agentID]) > 24 {
		st.msgs[agentID] = st.msgs[agentID][len(st.msgs[agentID])-24:]
	}
	go func() {
		resp, err := s.client.aiChat(agentID, domain, text, history)
		a.cosMutateState(s, func() {
			if c2, _ := s.client.tenantInfo(); c2 != cur {
				st.busy = false // 租户已变：别让旧状态的 busy 永远卡住
				return
			}
			st.busy = false
			if err != nil {
				st.chatErr = err.Error()
				return
			}
			m := cosAIMsg{Role: "assistant", Content: resp.Answer, Model: resp.Model, TraceID: resp.TraceID,
				Tools: resp.ToolTrace, Suggestions: resp.Suggestions}
			if strings.TrimSpace(m.Content) == "" {
				m.Content = "（模型没有返回正文）"
			}
			st.msgs[agentID] = append(st.msgs[agentID], m)
			if len(st.msgs[agentID]) > 24 {
				st.msgs[agentID] = st.msgs[agentID][len(st.msgs[agentID])-24:]
			}
		})
	}()
}

func (a *App) cosAIContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosAIEnsure(s)
	st := cosAIGet()
	ui.Column(c.Key("cos-ai")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 12).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "小诺 AI 助手").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
			if st.catalog != nil && st.catalog.Count > 0 {
				ui.Text(c, fmt.Sprintf("%d 个助手 · 已添加 %d", st.catalog.Count, st.catalog.InstalledCount)).
					FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			}
			ui.Button(c.Key(s.key("ai-refresh")), "刷新").Shrink(0).OnClick(func() {
				st.tenant = ""
				st.catalog = nil
				a.cosAIEnsure(s)
			})
		})
		if st.err != "" {
			ui.Column(c).Padding(12).Children(func() {
				cosErrLine(c, p, st.err)
				if st.catalog == nil {
					ui.Button(c.Key(s.key("ai-retry")), "重试").Shrink(0).OnClick(func() {
						st.err = ""
						st.tenant = ""
						st.catalog = nil
						a.cosAIEnsure(s)
					})
				}
			})
		}
		if st.catalog == nil {
			if st.loading {
				cosLoadingLine(c, p)
			}
			return
		}
		asst := st.activeAssistant()
		if asst == nil {
			a.cosAIList(c, s, p, st)
			return
		}
		a.cosAIChat(c, s, p, st, asst)
	})
}

func (a *App) cosAIList(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosAIState) {
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(8, 12, 12, 12).Children(func() {
			ui.Text(c, st.catalog.ScopeNote).FontSize(textXs).TextColor(p.MutedForeground).Wrap().Margin(0, 0, 4, 0)
			ui.Text(c, "只读查询：助手按岗位工具白名单查真值；写操作（审批/改期/发送）仍由人点，AI 不代批。不改源端/不外发。").
				FontSize(textXs).TextColor(p.MutedForeground).Wrap().Margin(0, 0, 8, 0)
			if len(st.catalog.Assistants) == 0 {
				cosEmptyLine(c, p, "当前租户没有可用助手（需先安装应用/同步业务账）。")
				return
			}
			for i := range st.catalog.Assistants {
				asst := st.catalog.Assistants[i]
				ui.Column(c).FillWidth().Padding(10).Radius(radiusSm).Border(1, p.Border).Margin(0, 0, 8, 0).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
						icon := asst.Icon
						if icon == "" {
							icon = "✦"
						}
						ui.Text(c, icon+" "+asst.Name).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
						if asst.Installed {
							g2Badge(c, "已添加", p.Primary, ui.Color{}, p.Border)
						} else if asst.Builtin {
							g2Badge(c, "内置", p.MutedForeground, ui.Color{}, p.Border)
						}
					})
					if asst.Tagline != "" {
						ui.Text(c, asst.Tagline).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
					}
					meta := []string{}
					if asst.Role != "" {
						meta = append(meta, "岗位 "+asst.Role)
					}
					if asst.Category != "" {
						meta = append(meta, asst.Category)
					}
					if asst.Domain != "" {
						meta = append(meta, "域 "+asst.Domain)
					}
					if len(meta) > 0 {
						ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).MaxLines(1).Ellipsis("…")
					}
					if asst.Description != "" {
						ui.Text(c, asst.Description).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
					}
					if len(asst.Examples) > 0 {
						ui.Row(c).FillWidth().Wrap().Gap(5).Margin(5, 0, 0, 0).Children(func() {
							for j, ex := range asst.Examples {
								if j >= 3 {
									break
								}
								ex := ex
								b := ui.ButtonBase(c.Key(s.key("ai-ex-"+asst.ID+"-"+itoa(j)))).Shrink(0).Radius(999).
									Padding(2.5, 8).AlignItems(ui.Center).Label("问：" + ex)
								if b.Hovered() {
									b.Background(p.Muted.Alpha(0.6))
								}
								b.Children(func() {
									ui.Text(c, "问："+ex).FontSize(textXs).TextColor(p.Primary).MaxLines(1).Ellipsis("…")
								})
								if b.Clicked() {
									st.activeID = asst.ID
									a.cosAISend(s, ex)
								}
							}
						})
					}
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
						ob := ui.ButtonBase(c.Key(s.key("ai-open-" + asst.ID))).Shrink(0).Label("对话")
						ob.Children(func() { ui.Text(c, "对话").FontSize(textXs).TextColor(p.Primary) })
						if ob.Clicked() {
							st.activeID = asst.ID
							st.chatErr = ""
						}
						if st.catalog.CanManage && !asst.Builtin {
							label := "＋添加到我的助手"
							if asst.Installed {
								label = "已添加 · 移除"
							}
							ib := ui.ButtonBase(c.Key(s.key("ai-install-" + asst.ID))).Shrink(0).Label(label)
							ib.Children(func() {
								ink := p.MutedForeground
								if asst.Installed {
									ink = p.Primary
								}
								ui.Text(c, label).FontSize(textXs).TextColor(ink)
							})
							if ib.Clicked() {
								a.cosAIToggleInstall(s, asst.ID, !asst.Installed)
							}
						}
						if len(asst.Tools) > 0 {
							ui.Text(c, fmt.Sprintf("工具 %d 个", len(asst.Tools))).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
						}
					})
				})
			}
		})
	})
}

func (a *App) cosAIChat(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosAIState, asst *cosAIAssistant) {
	// 顶部：当前助手 + 切换返回
	ui.Row(c).FillWidth().Shrink(0).Padding(0, 12, 4, 12).AlignItems(ui.Center).Gap(6).Children(func() {
		icon := asst.Icon
		if icon == "" {
			icon = "✦"
		}
		ui.Text(c, icon+" "+asst.Name).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		if asst.Installed {
			g2Badge(c, "已添加", p.Primary, ui.Color{}, p.Border)
		}
		bb := ui.ButtonBase(c.Key(s.key("ai-back"))).Shrink(0).Label("全部助手")
		bb.Children(func() { ui.Text(c, "全部助手").FontSize(textXs).TextColor(p.MutedForeground) })
		if bb.Clicked() {
			st.activeID = ""
			st.chatErr = ""
		}
	})
	// 职责/边界折叠说明（始终可见边界，避免用户以为 AI 能直接写）
	ui.Column(c).FillWidth().Shrink(0).Padding(8, 12, 8, 12).Children(func() {
		ui.Column(c).FillWidth().Padding(8).Radius(radiusSm).Border(1, p.Border).Background(p.Muted.Alpha(0.25)).Children(func() {
			if asst.Tagline != "" {
				ui.Text(c, asst.Tagline).FontSize(textXs).TextColor(p.Foreground).Wrap()
			}
			if len(asst.Duties) > 0 {
				ui.Text(c, "职责："+strings.Join(asst.Duties, "；")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
			if len(asst.Boundaries) > 0 {
				ui.Text(c, "边界："+strings.Join(asst.Boundaries, "；")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
			if len(asst.Tools) > 0 {
				ui.Text(c, "工具白名单："+strings.Join(asst.Tools, "、")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(2).Ellipsis("…")
			}
		})
	})
	// 对话流
	msgs := st.msgs[asst.ID]
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(8, 12, 8, 12).Children(func() {
			if len(msgs) == 0 {
				ui.Text(c, "直接问，或点下方示例。助手会按工具白名单查平台真值；查不到会如实说，不编数。").
					FontSize(textXs).TextColor(p.MutedForeground).Wrap().Margin(0, 0, 6, 0)
				if len(asst.Examples) > 0 {
					ui.Row(c).FillWidth().Wrap().Gap(5).Margin(0, 0, 6, 0).Children(func() {
						for j, ex := range asst.Examples {
							ex := ex
							eb := ui.ButtonBase(c.Key(s.key("ai-empty-ex-"+itoa(j)))).Shrink(0).Radius(999).
								Padding(3, 9).AlignItems(ui.Center).Label(ex)
							if eb.Hovered() {
								eb.Background(p.Muted.Alpha(0.6))
							}
							eb.Border(1, p.Border)
							eb.Children(func() {
								ui.Text(c, ex).FontSize(textXs).TextColor(p.Primary).MaxLines(1).Ellipsis("…")
							})
							if eb.Clicked() {
								a.cosAISend(s, ex)
							}
						}
					})
				}
			}
			for i := range msgs {
				m := msgs[i]
				if m.Role == "user" {
					ui.Column(c).FillWidth().AlignItems(ui.End).Margin(0, 0, 8, 0).Children(func() {
						ui.Column(c).MaxWidth(520).Padding(8, 10).Radius(radiusSm).Background(p.Primary.Alpha(0.12)).Children(func() {
							ui.Text(c, m.Content).FontSize(textSm).TextColor(p.Foreground).Wrap()
						})
					})
					continue
				}
				ui.Column(c).FillWidth().Padding(9, 10).Radius(radiusSm).Border(1, p.Border).Margin(0, 0, 8, 0).Children(func() {
					ui.Text(c, m.Content).FontSize(textSm).TextColor(p.Foreground).Wrap()
					meta := []string{}
					if m.Model != "" {
						meta = append(meta, m.Model)
					}
					if m.TraceID != "" {
						meta = append(meta, "trace "+m.TraceID)
					}
					if len(meta) > 0 {
						ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).MaxLines(1).Ellipsis("…")
					}
					if len(m.Tools) > 0 {
						names := make([]string, 0, len(m.Tools))
						for _, tr := range m.Tools {
							if tr.Tool != "" {
								names = append(names, tr.Tool)
							}
						}
						if len(names) > 0 {
							ui.Text(c, "已查工具："+strings.Join(names, "、")).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
						}
					}
					if len(m.Suggestions) > 0 {
						ui.Row(c).FillWidth().Wrap().Gap(5).Margin(6, 0, 0, 0).Children(func() {
							for j, sug := range m.Suggestions {
								if j >= 4 {
									break
								}
								sug := sug
								sb := ui.ButtonBase(c.Key(s.key(fmt.Sprintf("ai-sug-%d-%d", i, j)))).Shrink(0).Radius(999).
									Padding(2.5, 8).AlignItems(ui.Center).Label(sug)
								sb.Border(1, p.Border)
								if sb.Hovered() {
									sb.Background(p.Muted.Alpha(0.6))
								}
								sb.Children(func() {
									ui.Text(c, sug).FontSize(textXs).TextColor(p.Primary).MaxLines(1).Ellipsis("…")
								})
								if sb.Clicked() {
									a.cosAISend(s, sug)
								}
							}
						})
					}
				})
			}
			if st.busy {
				ui.Text(c, "小诺正在查真值…（工具调用可能要几秒）").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 6, 0)
			}
			if st.chatErr != "" {
				cosErrLine(c, p, st.chatErr)
			}
		})
	})
	// 底部输入条
	ui.Row(c).FillWidth().Shrink(0).Padding(8, 12, 12, 12).AlignItems(ui.Center).Gap(6).Children(func() {
		submitKey := "Enter"
		if sk, _ := a.settingAt("keybindings.sendMessage").(string); sk != "" {
			submitKey = sk
		}
		in := ui.TextInput(c.Key(s.key("ai-input-"+asst.ID)), &st.input).Grow(1).MinWidth(0).
			Placeholder("问「" + asst.Name + "」…（只读查真值）")
		in.OnTextKey(func(k ui.TextKey) bool {
			if k.Composing() {
				return false
			}
			if kbSFormat(k.Mods, k.Key) != submitKey {
				return false
			}
			if text := strings.TrimSpace(k.Text()); text != "" && !st.busy {
				a.cosAISend(s, text)
				k.SetText("")
				st.input = ""
			}
			return true
		})
		sb := ui.PrimaryButton(c, "发送").Key(s.key("ai-send-" + asst.ID))
		sb.Shrink(0).OnClick(func() {
			a.cosAISend(s, st.input)
		})
	})
}
