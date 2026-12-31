package app

// 工作台聊天模型选择（2026-12-31）：
//   - 后端 GET /model 返回 available_models（租户默认 + model_routing.json 已配置的
//     对话用途模型；不接受任意模型串）。
//   - 选择器只决定「下一轮」ChatIn.model；本轮实际模型仍取响应 model 展示。
//   - 带图请求由后端只允许默认模型，前端在菜单里如实禁用其他模型；不造假能力。

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosChatModelInfo struct {
	Model           string   `json:"model"`
	AvailableModels []string `json:"available_models"`
}

func (c *cosClient) cosChatModels() (*cosChatModelInfo, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	path := "/v1/tenants/" + url.PathEscape(tenant) + "/model"
	resp, err := c.do(http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, cosErrf(resp.StatusCode, "模型列表读取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosChatModelInfo
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// cosWBEnsureModels 每租户只拉一次可用模型列表；失败保留真实错误（菜单如实显示），
// 不拿假列表凑。切租户时 cosUnifiedWorkbench 会清掉 modelFetchedFor。
func (a *App) cosWBEnsureModels(s *cosPanel, wb *cosWBState) {
	if s == nil || s.client == nil || s.client.hc == nil || wb == nil || wb.modelLoading {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" || wb.modelFetchedFor == cur {
		return
	}
	wb.modelFetchedFor, wb.modelLoading, wb.modelErr = cur, true, ""
	client := s.client
	go func() {
		d, err := client.cosChatModels()
		a.cosMutateState(s, func() {
			if cur2, _ := client.tenantInfo(); cur2 != cur {
				return
			}
			wb.modelLoading = false
			if err != nil {
				wb.modelErr = err.Error()
				return
			}
			if d == nil {
				wb.modelErr = "未读取到模型列表"
				return
			}
			wb.modelOptions = append([]string(nil), d.AvailableModels...)
			if len(wb.modelOptions) == 0 && strings.TrimSpace(d.Model) != "" {
				wb.modelOptions = []string{strings.TrimSpace(d.Model)}
			}
			if wb.modelChoice != "" && !cosContainsString(wb.modelOptions, wb.modelChoice) {
				wb.modelChoice = ""
			}
		})
	}()
}

func cosContainsString(list []string, want string) bool {
	for _, x := range list {
		if x == want {
			return true
		}
	}
	return false
}

// cosWBModelMenu 模型菜单：真实可选模型（默认 + 路由已配对话模型）；加载中/失败如实说明；
// 带图时只允许默认模型（与后端 MODEL_VISION_UNSUPPORTED 一致）。
func (a *App) cosWBModelMenu(s *cosPanel, wb *cosWBState, actualLabel string) func(m *ui.Menu) {
	return func(m *ui.Menu) {
		// 菜单打开时才拉真实模型列表（不在正常渲染里多发一个 /model 请求）。
		a.cosWBEnsureModels(s, wb)
		if actualLabel != "" {
			m.Item("本轮实际模型：" + actualLabel).Disabled(true)
			m.Separator()
		}
		if wb == nil {
			m.Item("模型信息不可用").Disabled(true)
			return
		}
		if wb.modelLoading {
			m.Item("读取可用模型中…").Disabled(true)
			return
		}
		if wb.modelErr != "" {
			m.Item("模型列表读取失败：" + wb.modelErr).Disabled(true)
			return
		}
		if len(wb.modelOptions) == 0 {
			m.Item("没有读取到可用模型").Disabled(true)
			return
		}
		defaultModel := wb.modelOptions[0]
		if len(wb.images) > 0 {
			m.Item("已带图：仅默认模型可用").Disabled(true)
		}
		if m.Item("默认（租户配置）").Chosen() {
			wb.modelChoice = ""
		}
		for _, model := range wb.modelOptions {
			model := strings.TrimSpace(model)
			if model == "" {
				continue
			}
			label := model
			disabled := false
			if model == defaultModel {
				label += "（默认）"
			}
			if len(wb.images) > 0 && model != defaultModel {
				label += "（带图时不可用）"
				disabled = true
			}
			if m.Item(label).Disabled(disabled).Chosen() {
				wb.modelChoice = model
			}
		}
	}
}

// cosWBModelButton 输入区底部模型按钮（真实模型名；点击才出现真实可选列表）。
func (a *App) cosWBModelButton(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState, modelLabel string, actual bool) {
	btn := mgBtn(c.Key(s.key("wb-model-btn")), p, btnOpt{
		V: btnGhost, Sm: true, Label: modelLabel,
	})
	btn.Shrink(0)
	if actual {
		btn.Tooltip("本轮实际模型：" + modelLabel + "；点击选择下一轮模型")
	} else {
		btn.Tooltip("发送后显示本轮实际使用的模型；点击选择下一轮模型")
	}
	btn.PopoverMenuButton(a.cosWBModelMenu(s, wb, modelLabel))
}
