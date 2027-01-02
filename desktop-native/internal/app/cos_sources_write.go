package app

// 数据源原生写/动作（2026-12-29 P0-④ 第一批）：
//   GET  /v1/tenants/{t}/app-plugins/{id}/credential-state → 凭据状态（只回配没配/类型/前缀）
//   POST /v1/tenants/{t}/app-plugins/{id}/auth-probe      → 认证探测（只验认证，不写业务数据）
//   POST /v1/tenants/{t}/app-plugins/{id}/sync            → 手动同步一次（写本地快照/批次；不写源端）
// 均 require_card_writer（owner/ops；viewer 403），服务端令牌/凭据不出现在前端。

import (
	"bytes"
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

type cosDataSourceCredential struct {
	Configured bool   `json:"configured"`
	AuthType   string `json:"auth_type"`
	KeyPrefix  string `json:"key_prefix"`
	UpdatedAt  string `json:"updated_at"`
}

type cosSourceAuthProbeResp struct {
	OK       bool   `json:"ok"`
	Detail   string `json:"detail"`
	ProbedAt string `json:"probed_at"`
}

type cosSourceSyncResp struct {
	OK               bool   `json:"ok"`
	ID               string `json:"id"`
	Total            int    `json:"total"`
	Complete         bool   `json:"complete"`
	IncompleteReason string `json:"incomplete_reason"`
}

func (c *cosClient) cosPluginWorkLedgerModeFor(tenant, pluginID string) (*cosWorkLedgerModeResp, error) {
	var out cosWorkLedgerModeResp
	path := "/app-plugins/" + url.PathEscape(pluginID) + "/work-ledger-mode"
	if err := c.cosPluginGetJSONFor(tenant, path, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosSetPluginWorkLedgerModeFor(tenant, pluginID, mode, reason string) (*cosWorkLedgerModeResp, error) {
	var out cosWorkLedgerModeResp
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	raw, err := json.Marshal(map[string]any{"mode": strings.TrimSpace(mode), "reason": strings.TrimSpace(reason)})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest("PUT", strings.TrimRight(c.base, "/")+"/v1/tenants/"+url.PathEscape(tenant)+"/app-plugins/"+url.PathEscape(pluginID)+"/work-ledger-mode", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	ck := c.cookie
	c.mu.Unlock()
	if ck != "" {
		req.Header.Set("Cookie", ck)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return nil, cosRuleProposalError(resp.StatusCode, data)
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosPluginGetJSONFor(tenant, path string, out any) error {
	b, err := c.cosTenantGetBytesFor(tenant, path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

func (c *cosClient) cosPluginCredentialStateFor(tenant, pluginID string) (*cosDataSourceCredential, error) {
	var out cosDataSourceCredential
	path := "/app-plugins/" + url.PathEscape(pluginID) + "/credential-state"
	if err := c.cosPluginGetJSONFor(tenant, path, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosPluginPostJSONFor(tenant, path string, body any, out any, timeout time.Duration) error {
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
	req, err := http.NewRequest("POST", strings.TrimRight(c.base, "/")+"/v1/tenants/"+url.PathEscape(tenant)+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	c.mu.Lock()
	ck := c.cookie
	c.mu.Unlock()
	if ck != "" {
		req.Header.Set("Cookie", ck)
	}
	req.Header.Set("Content-Type", "application/json")
	hc := c.hc
	if timeout > 0 {
		hc = &http.Client{Timeout: timeout}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode >= 400 {
		return cosRuleProposalError(resp.StatusCode, data)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return err
		}
	}
	return nil
}

func (c *cosClient) cosPluginAuthProbeFor(tenant, pluginID string) (*cosSourceAuthProbeResp, error) {
	var out cosSourceAuthProbeResp
	path := "/app-plugins/" + url.PathEscape(pluginID) + "/auth-probe"
	if err := c.cosPluginPostJSONFor(tenant, path, map[string]any{"token": ""}, &out, 0); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosPluginSyncFor(tenant, pluginID string) (*cosSourceSyncResp, error) {
	var out cosSourceSyncResp
	path := "/app-plugins/" + url.PathEscape(pluginID) + "/sync"
	// 同步可能拉取多类对象耗时较长：单独给 180s 超时；source_url 用当前同源地址让站内相对
	// data_url 也按后端既有逻辑识别（后端 waylink-fetch 会走站内直调，不产生回环 HTTP）。
	body := map[string]any{"token": "", "source_url": cosDefaultBaseURL()}
	if err := c.cosPluginPostJSONFor(tenant, path, body, &out, 180*time.Second); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- 纯函数文案（测试靶）----

func cosSourceCredentialText(c *cosDataSourceCredential) string {
	if c == nil {
		return "凭据状态未读取"
	}
	if !c.Configured {
		return "凭据：未配置（同步与认证探测将使用匿名访问）"
	}
	parts := []string{"凭据：已配置"}
	if t := strings.TrimSpace(c.AuthType); t != "" {
		parts = append(parts, "类型 "+cosHumanAuthTypeLabel(t))
	}
	if p := strings.TrimSpace(c.KeyPrefix); p != "" {
		parts = append(parts, "前缀 "+p)
	}
	if ts := strings.TrimSpace(c.UpdatedAt); ts != "" {
		parts = append(parts, "更新 "+cosalertsTime(ts))
	}
	return strings.Join(parts, " · ")
}

func cosSourceProbeSummary(r *cosSourceAuthProbeResp) string {
	if r == nil {
		return "认证探测无结果"
	}
	if r.OK {
		return "认证探测通过 · " + orDash(cosalertsTime(strings.TrimSpace(r.ProbedAt)))
	}
	d := strings.TrimSpace(r.Detail)
	if d == "" {
		return "认证探测失败，请检查凭据或稍后重试"
	}
	s, _ := cosHumanDetailSummary(d)
	return "认证探测失败：" + s
}

func cosSourceSyncSummary(r *cosSourceSyncResp) string {
	if r == nil {
		return "同步无结果"
	}
	out := fmt.Sprintf("同步完成：拉取 %d 条", r.Total)
	if r.Complete {
		out += " · 完整扫描"
	} else {
		out += " · 未完整"
		if why := strings.TrimSpace(r.IncompleteReason); why != "" {
			s, _ := cosHumanDetailSummary(why)
			out += "（" + s + "）"
		}
	}
	return out
}

// ---- 动作 ----

func (a *App) cosSourceProbe(s *cosPanel, pluginID string) {
	st := cossourceGetState()
	if st.busyPlugin != "" {
		return
	}
	cur, _ := cosConsoleDrillTenant(s)
	if st.pluginErr == nil {
		st.pluginErr = map[string]string{}
	}
	if st.pluginNote == nil {
		st.pluginNote = map[string]string{}
	}
	st.busyPlugin, st.confirmProbe, st.pluginErr[pluginID], st.pluginNote[pluginID] = pluginID, "", "", ""
	go func() {
		resp, err := s.client.cosPluginAuthProbeFor(cur, pluginID)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busyPlugin = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busyPlugin = ""
			if st.tenant != cur {
				return
			}
			if err != nil {
				st.pluginErr[pluginID] = "认证探测失败：" + err.Error()
				return
			}
			if ps := st.data.Per[pluginID]; ps != nil && ps.Status != nil && resp != nil {
				ok := resp.OK
				ps.Status.Auth.Known = true
				ps.Status.Auth.OK = &ok
				ps.Status.Auth.Detail = resp.Detail
				ps.Status.Auth.ProbedAt = resp.ProbedAt
			}
			if resp != nil && !resp.OK && strings.TrimSpace(resp.Detail) != "" {
				// 失败详情走统一错误块：连接类错误给下一步中文，原始英文留在认证技术详情。
				st.pluginErr[pluginID] = cosHumanSourceActionErr("认证探测失败", resp.Detail)
			} else {
				st.pluginNote[pluginID] = cosSourceProbeSummary(resp)
			}
		})
	}()
}

func (a *App) cosSourceSync(s *cosPanel, pluginID string) {
	st := cossourceGetState()
	if st.busyPlugin != "" {
		return
	}
	cur, _ := cosConsoleDrillTenant(s)
	if st.pluginErr == nil {
		st.pluginErr = map[string]string{}
	}
	if st.pluginNote == nil {
		st.pluginNote = map[string]string{}
	}
	st.busyPlugin, st.confirmSync, st.confirmProbe, st.pluginErr[pluginID], st.pluginNote[pluginID] = pluginID, "", "", "", ""
	go func() {
		resp, err := s.client.cosPluginSyncFor(cur, pluginID)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busyPlugin = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busyPlugin = ""
			if st.tenant != cur {
				return
			}
			if err != nil {
				st.pluginErr[pluginID] = cosHumanSourceActionErr("手动同步失败", err.Error())
				return
			}
			st.pluginNote[pluginID] = cosSourceSyncSummary(resp)
		})
		if err == nil {
			// 同步成功：重新拉一轮状态/批次（通过主线程排队，避免后台直接改渲染状态）。
			a.update(func() { a.cossourcesFetch(s) })
		}
	}()
}

func (a *App) cosSourceActions(c *ui.Context, s *cosPanel, p *theme.Palette, pl cosDataPlugin, ps *cosDataPluginState) {
	st := cossourceGetState()
	if st.pluginErr == nil {
		st.pluginErr = map[string]string{}
	}
	if st.pluginNote == nil {
		st.pluginNote = map[string]string{}
	}
	canWrite := cosRoleCanManageConsole(s) && !cosConsoleMode(s)
	if canWrite {
		ui.Row(c).FillWidth().Margin(7, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			if st.busyPlugin == pl.ID {
				ui.Text(c, "处理中…（同步可能持续数十秒）").FontSize(textXs).TextColor(p.MutedForeground).Grow(1)
			} else if st.confirmSync == pl.ID {
				ui.Text(c, "确认手动同步？会拉取源端并更新本地快照/批次（不写源端）。"+cosConsoleDrillConfirmTag(s)).FontSize(textXs).
					TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
				ui.Button(c, "取消").Key(s.key("source-sync-cancel-" + pl.ID)).Shrink(0).OnClick(func() {
					st.confirmSync = ""
				})
				ui.Button(c, "确认同步").Key(s.key("source-sync-confirm-" + pl.ID)).Shrink(0).OnClick(func() {
					a.cosSourceSync(s, pl.ID)
				})
			} else if st.confirmProbe == pl.ID {
				ui.Text(c, "确认认证探测？只验证凭据能不能连通数据源，不写业务数据。"+cosConsoleDrillConfirmTag(s)).FontSize(textXs).
					TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
				ui.Button(c, "取消").Key(s.key("source-probe-cancel-" + pl.ID)).Shrink(0).OnClick(func() {
					st.confirmProbe = ""
				})
				ui.Button(c, "确认探测").Key(s.key("source-probe-confirm-" + pl.ID)).Shrink(0).OnClick(func() {
					a.cosSourceProbe(s, pl.ID)
				})
			} else {
				ui.Text(c, "原生操作：认证探测只验凭据；手动同步只更新本地快照/批次（不写源端）。").FontSize(textXs).
					TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(2).Wrap()
				ui.Button(c, "认证探测").Key(s.key("source-probe-" + pl.ID)).Shrink(0).OnClick(func() {
					st.confirmProbe = pl.ID
				})
				ui.Button(c, "手动同步").Key(s.key("source-sync-" + pl.ID)).Shrink(0).OnClick(func() {
					st.confirmSync = pl.ID
				})
			}
		})
	}
	if e := st.pluginErr[pl.ID]; e != "" {
		cosHumanErrorBlock(c, p, "source-act-err-"+pl.ID, e)
	}
	if n := st.pluginNote[pl.ID]; n != "" {
		ui.Text(c, n).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(2, 0, 0, 0).Wrap()
	}
	if ps != nil && ps.Credential != nil {
		ui.Text(c, cosSourceCredentialText(ps.Credential)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	} else if ps != nil && ps.CredentialErr != "" {
		cosHumanErrorBlock(c, p, "source-cred-err-"+pl.ID, "凭据状态读取失败："+ps.CredentialErr)
	}
}
