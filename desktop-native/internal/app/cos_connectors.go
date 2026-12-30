package app

// 连接器与渠道（2026-12-29 统一原生页，P0-④ 连接器写）：
//   GET  /v1/tenants/{t}/connectors
//   GET  /v1/tenants/{t}/connectors/channels
//   PUT  /v1/tenants/{t}/connectors/channels/{channel}  body {endpoint, secret, enabled}
//   POST /v1/tenants/{t}/connectors/channels/{channel}/test
// 渠道地址/密钥由 owner/ops 在原生页配置（secret 空串=不改已存密钥），测试为真实探活/发一条测试。
// 后台服务环境变量类连接器（如包装源）只展示状态与配置指引，不在本页写入。

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecConnectors = "connectors"

type cosConnectorSetup struct {
	Mode      string   `json:"mode"`
	ModeLabel string   `json:"mode_label"`
	Need      []string `json:"need"`
	Where     []string `json:"where"`
	Verify    string   `json:"verify"`
	Owner     string   `json:"owner"`
}

type cosConnectorCard struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Category string            `json:"category"`
	Desc     string            `json:"desc"`
	Hint     string            `json:"hint"`
	Status   string            `json:"status"`
	Detail   string            `json:"detail"`
	Setup    cosConnectorSetup `json:"setup"`
}

type cosConnectorsResp struct {
	Connectors []cosConnectorCard `json:"connectors"`
	Connected  int                `json:"connected"`
	Available  int                `json:"available"`
}

type cosConnectorChannel struct {
	Channel      string `json:"channel"`
	Label        string `json:"label"`
	What         string `json:"what"`
	Configured   bool   `json:"configured"`
	Enabled      bool   `json:"enabled"`
	Endpoint     string `json:"endpoint"`
	SecretMasked string `json:"secret_masked"`
	LastStatus   string `json:"last_status"`
	LastDetail   string `json:"last_detail"`
	LastTestAt   string `json:"last_test_at"`
}

type cosConnectorChannelsResp struct {
	Channels []cosConnectorChannel `json:"channels"`
}

type cosConnectorsData struct {
	Cards    *cosConnectorsResp
	Channels *cosConnectorChannelsResp
}

type cosConnectorTestResp struct {
	OK      bool                 `json:"ok"`
	Status  string               `json:"status"`
	Detail  string               `json:"detail"`
	Channel *cosConnectorChannel `json:"channel"`
}

func (c *cosClient) cosConnectorCallFor(tenant, method, path string, body any, out any) error {
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return fmt.Errorf("未登录")
	}
	var raw []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		raw = b
	}
	resp, err := c.do(method, "/v1/tenants/"+url.PathEscape(tenant)+path, raw)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return cosRuleProposalError(resp.StatusCode, data)
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

// cosConnectorSaveErrText 保存渠道失败的中文主文案（纯函数，测试靶）：
// 422 且原文不是 http(s) 开头=后端「地址必须是 http(s) 网址」校验（detail 回显用户输入）；
// 其余连接/配置类走统一映射，原始英文留给技术详情。
func cosConnectorSaveErrText(err error) string {
	var he *cosHTTPError
	if errors.As(err, &he) && he.Status == 422 {
		msg := strings.TrimSpace(he.Msg)
		low := strings.ToLower(msg)
		if !strings.HasPrefix(low, "http") {
			return "保存渠道失败：地址格式不对：需以 http(s) 开头的完整网址（智能机器人可填长连接标识）"
		}
	}
	if t := cosHumanConnectorChannelText(err.Error()); t != "" {
		return "保存渠道失败：" + t
	}
	return "保存渠道失败：" + cosHumanErrorText(err.Error())
}

// cosConnectorTestErrText 发测试失败的中文主文案（纯函数，测试靶）：
// 未配置/被拒/发不出去给下一步中文；其余走统一映射。
func cosConnectorTestErrText(detail string) string {
	if t := cosHumanConnectorChannelText(detail); t != "" {
		return "测试失败：" + t
	}
	if d := strings.TrimSpace(detail); d != "" {
		return "测试失败：" + cosHumanErrorText(d)
	}
	return "测试失败"
}

func (c *cosClient) cosConnectorsFor(tenant string) (*cosConnectorsData, error) {
	var cards cosConnectorsResp
	if err := c.cosConnectorCallFor(tenant, "GET", "/connectors", nil, &cards); err != nil {
		return nil, err
	}
	var chans cosConnectorChannelsResp
	if err := c.cosConnectorCallFor(tenant, "GET", "/connectors/channels", nil, &chans); err != nil {
		return nil, err
	}
	return &cosConnectorsData{Cards: &cards, Channels: &chans}, nil
}

func (c *cosClient) cosSaveConnectorChannelFor(tenant, channel, endpoint, secret string, enabled bool) (*cosConnectorChannel, error) {
	var out cosConnectorChannel
	err := c.cosConnectorCallFor(tenant, "PUT", "/connectors/channels/"+url.PathEscape(channel), map[string]any{
		"endpoint": strings.TrimSpace(endpoint),
		"secret":   secret,
		"enabled":  enabled,
	}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosTestConnectorChannelFor(tenant, channel string) (*cosConnectorTestResp, error) {
	var out cosConnectorTestResp
	if err := c.cosConnectorCallFor(tenant, "POST", "/connectors/channels/"+url.PathEscape(channel)+"/test", map[string]any{}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- 纯函数（测试靶）----

func cosConnectorStatusLabel(status string) (label string, green bool) {
	s := strings.TrimSpace(status)
	switch strings.ToLower(s) {
	case "connected":
		return "已连接", true
	case "available":
		return "可接入", false
	case "error", "failed":
		return "异常", false
	case "disconnected":
		return "未连接", false
	case "pending":
		return "待配置", false
	case "":
		return "未知状态", false
	}
	if cosHumanHasHan(s) {
		return s, false
	}
	if t := cosHumanTerm(s); t != "" {
		return t, false
	}
	return "其他状态", false
}

func cosConnectorTestStatusLabel(status string) (label string, inkDestructive bool, inkGreen bool) {
	s := strings.TrimSpace(status)
	switch strings.ToLower(s) {
	case "sent", "ok", "success":
		return "测试成功", false, true
	case "failed", "error":
		return "测试失败", true, false
	case "untested", "":
		return "未测试", false, false
	}
	if cosHumanHasHan(s) {
		return s, false, false
	}
	return "状态未知", false, false
}

func cosConnectorChannelTitle(ch cosConnectorChannel) string {
	channelLabel := cosHumanChannelLabel(ch.Channel)
	if channelLabel == "" {
		channelLabel = "渠道"
	}
	if l := strings.TrimSpace(cosHumanSourceMixedText(ch.Label)); l != "" {
		return l + " · " + channelLabel
	}
	return channelLabel
}

// cosConnectorSecretPlaceholder 已配置时提示留空不改；未配置提示填写密钥。
func cosConnectorSecretPlaceholder(ch cosConnectorChannel) string {
	if ch.Configured || strings.TrimSpace(ch.SecretMasked) != "" {
		if m := strings.TrimSpace(ch.SecretMasked); m != "" {
			return "已配置（" + m + "）；留空=不改密钥"
		}
		return "已配置；留空=不改密钥"
	}
	return "密钥（可空；保存后加密存储）"
}

// ---- 状态与动作 ----

type cosconnectorsState struct {
	tenant      string
	fetching    bool
	loading     bool
	err         string
	data        *cosConnectorsData
	endpoints   map[string]*string
	secrets     map[string]*string
	enabled     map[string]*bool
	busy        string
	confirmTest string
	note        map[string]string
	errs        map[string]string
}

var cosconnectorsSt *cosconnectorsState

func cosconnectorsGetState() *cosconnectorsState {
	if cosconnectorsSt == nil {
		cosconnectorsSt = &cosconnectorsState{
			endpoints: map[string]*string{}, secrets: map[string]*string{}, enabled: map[string]*bool{},
			note: map[string]string{}, errs: map[string]string{},
		}
	}
	return cosconnectorsSt
}

func (a *App) cosconnectorsEnsure(s *cosPanel) {
	st := cosconnectorsGetState()
	cur, _ := s.client.tenantInfo()
	if st.fetching || st.loading {
		return
	}
	if st.data != nil && st.err == "" && st.tenant == cur {
		return
	}
	a.cosconnectorsFetch(s)
}

func (a *App) cosconnectorsFetch(s *cosPanel) {
	st := cosconnectorsGetState()
	if st.fetching {
		return
	}
	cur, _ := s.client.tenantInfo()
	if strings.TrimSpace(cur) == "" {
		st.err = "未登录或没有可用租户"
		return
	}
	st.fetching, st.loading, st.err = true, true, ""
	go func() {
		data, err := cosFetchRetry2(func() (*cosConnectorsData, error) { return s.client.cosConnectorsFor(cur) })
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.fetching, st.loading = false, false })
			return
		}
		a.cosMutateState(s, func() {
			st.fetching, st.loading = false, false
			if err != nil {
				st.tenant, st.err, st.data = cur, err.Error(), nil
				return
			}
			changed := st.tenant != cur
			st.tenant, st.data, st.err = cur, data, ""
			if changed || st.endpoints == nil {
				st.endpoints, st.secrets, st.enabled = map[string]*string{}, map[string]*string{}, map[string]*bool{}
				if data.Channels != nil {
					for _, ch := range data.Channels.Channels {
						ep, sec, en := ch.Endpoint, "", ch.Enabled
						st.endpoints[ch.Channel] = &ep
						st.secrets[ch.Channel] = &sec
						st.enabled[ch.Channel] = &en
					}
				}
			}
			if changed {
				st.note, st.errs, st.confirmTest, st.busy = map[string]string{}, map[string]string{}, "", ""
			}
		})
	}()
}

func (a *App) cosConnectorSave(s *cosPanel, ch cosConnectorChannel) {
	st := cosconnectorsGetState()
	if st.busy != "" {
		return
	}
	cur, _ := s.client.tenantInfo()
	ep, secret, enabled := "", "", false
	if p := st.endpoints[ch.Channel]; p != nil {
		ep = *p
	}
	if p := st.secrets[ch.Channel]; p != nil {
		secret = *p
	}
	if p := st.enabled[ch.Channel]; p != nil {
		enabled = *p
	}
	st.busy, st.errs[ch.Channel], st.note[ch.Channel] = ch.Channel, "", ""
	go func() {
		saved, err := s.client.cosSaveConnectorChannelFor(cur, ch.Channel, ep, secret, enabled)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = ""
			if st.tenant != cur {
				return
			}
			if err != nil {
				st.errs[ch.Channel] = cosConnectorSaveErrText(err)
				return
			}
			if st.secrets[ch.Channel] != nil {
				*st.secrets[ch.Channel] = ""
			}
			if saved != nil {
				if st.endpoints[ch.Channel] == nil {
					v := ""
					st.endpoints[ch.Channel] = &v
				}
				*st.endpoints[ch.Channel] = saved.Endpoint
				if st.enabled[ch.Channel] == nil {
					v := false
					st.enabled[ch.Channel] = &v
				}
				*st.enabled[ch.Channel] = saved.Enabled
				if st.data != nil && st.data.Channels != nil {
					for i := range st.data.Channels.Channels {
						if st.data.Channels.Channels[i].Channel == ch.Channel {
							st.data.Channels.Channels[i] = *saved
							break
						}
					}
				}
			}
			st.note[ch.Channel] = "已保存渠道配置（密钥留空=未改）；建议点「发测试」确认连通。"
		})
	}()
}

func (a *App) cosConnectorTest(s *cosPanel, ch cosConnectorChannel) {
	st := cosconnectorsGetState()
	if st.busy != "" {
		return
	}
	cur, _ := s.client.tenantInfo()
	st.busy, st.confirmTest, st.errs[ch.Channel], st.note[ch.Channel] = ch.Channel, "", "", ""
	go func() {
		resp, err := s.client.cosTestConnectorChannelFor(cur, ch.Channel)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = ""
			if st.tenant != cur {
				return
			}
			if err != nil {
				st.errs[ch.Channel] = "发测试失败：" + cosHumanErrorText(err.Error())
				return
			}
			if resp != nil && st.data != nil && st.data.Channels != nil {
				for i := range st.data.Channels.Channels {
					if st.data.Channels.Channels[i].Channel == ch.Channel {
						if resp.Channel != nil {
							st.data.Channels.Channels[i] = *resp.Channel
						} else {
							st.data.Channels.Channels[i].LastStatus = resp.Status
							st.data.Channels.Channels[i].LastDetail = resp.Detail
						}
						break
					}
				}
			}
			if resp != nil && resp.OK {
				if d := strings.TrimSpace(resp.Detail); d != "" {
					s, _ := cosHumanDetailSummary(d)
					if s != "" && s != "详情见技术详情" && !strings.HasPrefix(s, "发送成功") {
						st.note[ch.Channel] = "测试成功：" + s
					} else {
						st.note[ch.Channel] = "测试成功"
					}
				} else {
					st.note[ch.Channel] = "测试成功"
				}
			} else if resp != nil {
				st.errs[ch.Channel] = cosConnectorTestErrText(resp.Detail)
			}
		})
	}()
}

// ---- 视图 ----

func (a *App) cosconnectorsContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosconnectorsGetState()
	cur, _ := s.client.tenantInfo()
	if !st.fetching && (st.tenant != cur || (st.data == nil && st.err == "")) {
		a.cosconnectorsFetch(s)
	}
	if st.tenant == cur && st.err != "" {
		ui.Column(c).Children(func() {
			cosErrLine(c, p, st.err)
			ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
				ui.Button(c, "重试").Key(s.key("connectors-retry")).Shrink(0).OnClick(func() { a.cosconnectorsFetch(s) })
			})
		})
		return
	}
	if st.data == nil || st.tenant != cur || st.data.Cards == nil || st.data.Channels == nil {
		cosLoadingLine(c, p)
		return
	}
	cards, chans := st.data.Cards, st.data.Channels
	canWrite := cosRoleCanManageConsole(s)
	ui.Column(c.Key("cos-connectors")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 12).AlignItems(ui.Center).Children(func() {
			head := fmt.Sprintf("连接器与渠道 · 连接器 %d 个（已连 %d / 可接入 %d）· 渠道 %d 个",
				len(cards.Connectors), cards.Connected, cards.Available, len(chans.Channels))
			ui.Text(c, head).FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
		})
		ui.Text(c, "连接器卡片为只读指引；渠道的地址与密钥在此配置，保存后点「发测试」做真实检查。由服务端环境变量配置的连接器（如包装源）只展示状态与指引。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 6).Wrap()
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				ui.Text(c, fmt.Sprintf("连接器状态 · %d 个", len(cards.Connectors))).FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 0)
				if len(cards.Connectors) == 0 {
					ui.Text(c, "当前租户没有连接器卡片。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
				}
				for _, card := range cards.Connectors {
					a.cosConnectorCard(c, p, card)
				}
				ui.Text(c, fmt.Sprintf("渠道配置与测试 · %d 个", len(chans.Channels))).FontSize(textXs).TextColor(p.MutedForeground).Margin(10, 0, 4, 0)
				if len(chans.Channels) == 0 {
					ui.Text(c, "当前租户没有可配渠道。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
				}
				for _, ch := range chans.Channels {
					a.cosConnectorChannelCard(c, s, p, ch, canWrite)
				}
			})
		})
	})
}

func (a *App) cosConnectorCard(c *ui.Context, p *theme.Palette, card cosConnectorCard) {
	label, green := cosConnectorStatusLabel(card.Status)
	ui.Column(c.Key("cos-connector-"+card.ID)).FillWidth().Padding(9).Margin(0, 0, 6, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, cosHumanConnectorCardName(card.ID, card.Name)).FontSize(textXs).FontWeight(600).
				TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if cat := strings.TrimSpace(card.Category); cat != "" {
				g2Badge(c, cosHumanConnectorCategoryLabel(cat), p.MutedForeground, ui.Color{}, p.Border)
			}
			if green {
				g2Badge(c, label, cosIndGreen(p), ui.Color{}, p.Border)
			} else {
				g2Badge(c, label, p.MutedForeground, ui.Color{}, p.Border)
			}
		})
		if d := strings.TrimSpace(card.Desc); d != "" {
			s, fold := cosHumanSourceSummary(d)
			ui.Text(c, s).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
			if fold {
				cosHumanTechFoldWithLabel(c, p, "conn-desc-"+card.ID, "查看技术详情", d)
			}
		}
		if d := strings.TrimSpace(card.Detail); d != "" {
			s, fold := cosHumanSourceSummary(d)
			ui.Text(c, "状态："+s).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
			if fold {
				cosHumanTechFoldWithLabel(c, p, "conn-detail-"+card.ID, "查看技术详情", d)
			}
		}
		if h := strings.TrimSpace(card.Hint); h != "" {
			s, fold := cosHumanSourceSummary(h)
			ui.Text(c, "提示："+s).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			if fold {
				cosHumanTechFoldWithLabel(c, p, "conn-hint-"+card.ID, "查看技术详情", h)
			}
		}
		if ml := cosHumanConnectorModeLabel(card.Setup.Mode, card.Setup.ModeLabel); ml != "" {
			ui.Text(c, "接入方式："+ml).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		if len(card.Setup.Need) > 0 {
			ui.Text(c, "需要："+cosHumanConnectorSetupItems(card.Setup.Need)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		if len(card.Setup.Where) > 0 {
			ui.Text(c, "配置位置："+cosHumanConnectorSetupItems(card.Setup.Where)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		if v := strings.TrimSpace(card.Setup.Verify); v != "" {
			s, fold := cosHumanSourceSummary(v)
			ui.Text(c, "验证："+s).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			if fold {
				cosHumanTechFoldWithLabel(c, p, "conn-verify-"+card.ID, "查看技术详情", v)
			}
		}
		if o := strings.TrimSpace(card.Setup.Owner); o != "" {
			ui.Text(c, "负责人/责任方："+cosHumanOperatorLabel(o)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		cosHumanTechFoldWithLabel(c, p, "conn-card-raw-"+card.ID, "查看技术详情", cosHumanJSON(card))
	})
}

func (a *App) cosConnectorChannelCard(c *ui.Context, s *cosPanel, p *theme.Palette, ch cosConnectorChannel, canWrite bool) {
	st := cosconnectorsGetState()
	label, destructive, green := cosConnectorTestStatusLabel(ch.LastStatus)
	ink := p.MutedForeground
	if destructive {
		ink = p.Destructive
	} else if green {
		ink = cosIndGreen(p)
	}
	ui.Column(c.Key("cos-connector-channel-"+ch.Channel)).FillWidth().Padding(9).Margin(0, 0, 6, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, cosConnectorChannelTitle(ch)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if ch.Configured {
				g2Badge(c, "已配置", p.MutedForeground, ui.Color{}, p.Border)
			} else {
				g2Badge(c, "未配置", p.MutedForeground, ui.Color{}, p.Border)
			}
			if ch.Enabled {
				g2Badge(c, "启用", cosIndGreen(p), ui.Color{}, p.Border)
			} else {
				g2Badge(c, "停用", p.MutedForeground, ui.Color{}, p.Border)
			}
			g2Badge(c, label, ink, ui.Color{}, p.Border)
		})
		if w := strings.TrimSpace(ch.What); w != "" {
			s, fold := cosHumanSourceSummary(w)
			ui.Text(c, s).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
			if fold {
				cosHumanTechFoldWithLabel(c, p, "conn-what-"+ch.Channel, "查看技术详情", w)
			}
		}
		meta := make([]string, 0, 3)
		if ep := strings.TrimSpace(ch.Endpoint); ep != "" {
			if low := strings.ToLower(ep); strings.Contains(low, "http://") || strings.Contains(low, "https://") {
				meta = append(meta, "地址 已配置（详见技术详情）")
			} else {
				meta = append(meta, "地址 "+ep)
			}
		}
		if ch.SecretMasked != "" {
			meta = append(meta, "密钥 "+ch.SecretMasked)
		}
		if ts := strings.TrimSpace(ch.LastTestAt); ts != "" {
			meta = append(meta, "上次测试 "+cosalertsTime(ts))
		}
		if len(meta) > 0 {
			ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		if d := strings.TrimSpace(ch.LastDetail); d != "" {
			if mapped := cosHumanConnectorChannelText(d); mapped != "" {
				ui.Text(c, "测试详情："+mapped).FontSize(textXs).TextColor(ink).Margin(2, 0, 0, 0).Wrap()
			} else {
				s, fold := cosHumanDetailSummary(d)
				ui.Text(c, "测试详情："+s).FontSize(textXs).TextColor(ink).Margin(2, 0, 0, 0).Wrap()
				if fold {
					cosHumanTechFoldWithLabel(c, p, "conn-test-detail-"+ch.Channel, "查看技术详情", d)
				}
			}
		}
		cosHumanTechFoldWithLabel(c, p, "conn-channel-raw-"+ch.Channel, "查看技术详情", cosHumanJSON(ch))
		if !canWrite {
			ui.Text(c, "当前角色只读：渠道地址、密钥和测试需所有者或运营操作。").FontSize(textXs).
				TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
			return
		}
		epPtr := st.endpoints[ch.Channel]
		secPtr := st.secrets[ch.Channel]
		enPtr := st.enabled[ch.Channel]
		if epPtr == nil {
			v := ch.Endpoint
			epPtr = &v
			st.endpoints[ch.Channel] = epPtr
		}
		if secPtr == nil {
			v := ""
			secPtr = &v
			st.secrets[ch.Channel] = secPtr
		}
		if enPtr == nil {
			v := ch.Enabled
			enPtr = &v
			st.enabled[ch.Channel] = enPtr
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
			ui.Text(c, "地址/标识").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(64)
			ui.TextInput(c.Key(s.key("conn-ep-"+ch.Channel)), epPtr).Grow(1).MinWidth(0).Placeholder("网络地址；智能机器人可填长连接标识")
		})
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.Text(c, "密钥").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(64)
			ui.TextInput(c.Key(s.key("conn-secret-"+ch.Channel)), secPtr).Grow(1).MinWidth(0).Placeholder(cosConnectorSecretPlaceholder(ch))
		})
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(5, 0, 0, 0).Children(func() {
			if sCheckbox(c.Key(s.key("conn-enabled-"+ch.Channel)), p, "启用该渠道", *enPtr, false) {
				*enPtr = !*enPtr
			}
			if st.busy == ch.Channel {
				ui.Text(c, "处理中…").FontSize(textXs).TextColor(p.MutedForeground).Grow(1)
			} else if st.confirmTest == ch.Channel {
				ui.Text(c, "确认发测试？会真实探活/发一条测试消息。").FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).Wrap()
				ui.Button(c, "取消").Key(s.key("conn-test-cancel-" + ch.Channel)).Shrink(0).OnClick(func() {
					st.confirmTest = ""
				})
				ui.Button(c, "确认发测试").Key(s.key("conn-test-confirm-" + ch.Channel)).Shrink(0).OnClick(func() {
					a.cosConnectorTest(s, ch)
				})
			} else {
				ui.Box(c).Grow(1)
				ui.Button(c, "保存渠道").Key(s.key("conn-save-" + ch.Channel)).Shrink(0).OnClick(func() {
					a.cosConnectorSave(s, ch)
				})
				ui.Button(c, "发测试").Key(s.key("conn-test-" + ch.Channel)).Shrink(0).OnClick(func() {
					st.confirmTest = ch.Channel
				})
			}
		})
		if e := st.errs[ch.Channel]; e != "" {
			cosHumanErrorBlock(c, p, "conn-err-"+ch.Channel, e)
		}
		if n := st.note[ch.Channel]; n != "" {
			ui.Text(c, n).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(3, 0, 0, 0).Wrap()
		}
	})
}
