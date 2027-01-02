package app

// 应用市场原生页（2026-12-29 P1，批11）：
//   GET    /slack/apps
//   POST   /slack/apps（owner/ops 创建自定义应用）
//   PATCH  /slack/apps/{app_id}（body.app_id 必须等于路径）
//   DELETE /slack/apps/{app_id}
//   POST   /slack/apps/{app_id}/install|revoke（仅自定义应用；内置需平台管理员，只读展示）
//   GET    /slack/app-governance/policy（只读展示；PATCH 需平台管理员）
//   GET    /slack/app-governance/requests
//   POST   /slack/app-governance/requests（owner/ops；内置/自定义均可提交）
//   POST   /slack/app-governance/requests/{id}/approve|reject（仅自定义可由 owner/ops 审批）
// 不做 action 执行/令牌/Webhook 管理（旧 console 也无动作执行 UI）。

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecApps = "apps"

var cosAppScopeCatalog = []string{"workspace:read", "channels:read", "chat:write", "workflow:read", "workflow:write", "repo:read", "issue:write", "data:read", "data:write", "app:operate"}
var cosBuiltinAppIDs = map[string]bool{"ai": true, "wfadmin": true, "langbot": true, "github": true, "ops": true}

type cosAppItem struct {
	AppID           string            `json:"app_id"`
	Name            string            `json:"name"`
	Icon            string            `json:"icon"`
	Kind            string            `json:"kind"`
	Description     string            `json:"description"`
	URL             string            `json:"url"`
	DataURL         string            `json:"data_url"`
	WebhookURL      string            `json:"webhook_url"`
	Scopes          []string          `json:"scopes"`
	AvailableScopes []string          `json:"available_scopes"`
	Actions         []string          `json:"actions"`
	ActionScopes    map[string]string `json:"action_scopes"`
	Tasks           []string          `json:"tasks"`
	Config          map[string]any    `json:"config"`
	Installed       bool              `json:"installed"`
	InstalledAt     string            `json:"installed_at"`
	InstalledBy     string            `json:"installed_by"`
	DefaultEnabled  bool              `json:"default_enabled"`
	PluginOwned     string            `json:"plugin_owned"`
}

type cosAppsResp struct {
	Items        []cosAppItem `json:"items"`
	Count        int          `json:"count"`
	WorkspaceURL string       `json:"workspace_url"`
}

type cosAppRequest struct {
	ID             string   `json:"id"`
	AppID          string   `json:"app_id"`
	Kind           string   `json:"kind"`
	Scopes         []string `json:"scopes"`
	Reason         string   `json:"reason"`
	Status         string   `json:"status"`
	DecisionReason string   `json:"decision_reason"`
	CreatedBy      string   `json:"created_by"`
	CreatedAt      string   `json:"created_at"`
}

type cosAppPolicy struct {
	InstallApprovalRequired bool `json:"install_approval_required"`
	RequireReason           bool `json:"require_reason"`
}

type cosAppForm struct {
	editing          string
	AppID            string
	Name             string
	Icon             string
	Description      string
	URL              string
	DataURL          string
	WebhookURL       string
	Scopes           string
	Actions          string
	ActionScopesJSON string
	Tasks            string
	ConfigJSON       string
	AuthType         string
	Secret           string
}

type cosAppsState struct {
	tenant   string
	fetching bool
	loading  bool
	err      string
	apps     *cosAppsResp
	policy   *cosAppPolicy
	polErr   string
	requests []cosAppRequest
	reqErr   string
	// 同名数据插件 id 集合（应用↔数据源双向入口用；拉取失败不阻断页面）。
	pluginIDs  map[string]bool
	pluginsErr string
	formOpen   bool
	form       cosAppForm
	busy       string
	confirm    string
	note       string
	actErr     string
	govApp     string
	govScopes  string
	govReason  string
}

var cosAppsSt *cosAppsState

func cosAppsGetState() *cosAppsState {
	if cosAppsSt == nil {
		cosAppsSt = &cosAppsState{}
	}
	return cosAppsSt
}

func (c *cosClient) cosAppsFor(tenant string) (*cosAppsResp, error) {
	b, err := c.cosTenantGetBytesFor(tenant, "/slack/apps")
	if err != nil {
		return nil, err
	}
	r, err := cosDecodeSource[cosAppsResp](b)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// cosAppsGovernanceFor 拉治理策略与申请列表；策略失败单独返回 polErr（不吞错、不阻断申请列表）。
func (c *cosClient) cosAppsGovernanceFor(tenant string) (*cosAppPolicy, []cosAppRequest, error, error) {
	var pol *cosAppPolicy
	var polErr error
	if b, err := c.cosTenantGetBytesFor(tenant, "/slack/app-governance/policy"); err != nil {
		polErr = err
	} else if r, derr := cosDecodeSource[struct {
		Policy cosAppPolicy `json:"policy"`
	}](b); derr != nil {
		polErr = derr
	} else {
		p := r.Policy
		pol = &p
	}
	b, err := c.cosTenantGetBytesFor(tenant, "/slack/app-governance/requests")
	if err != nil {
		return pol, nil, polErr, err
	}
	rr, err := cosDecodeSource[struct {
		Items []cosAppRequest `json:"items"`
		Count int             `json:"count"`
	}](b)
	if err != nil {
		return pol, nil, polErr, err
	}
	return pol, rr.Items, polErr, nil
}

func (c *cosClient) cosAppJSONFor(tenant, method, path string, body map[string]any) error {
	var raw []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		raw = b
	}
	return c.cosJSONDoFor(tenant, method, path, raw, nil, 60*time.Second)
}

// ---- 纯函数 ----

func cosAppCSV(s string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '，' || r == '\n' || r == '\t' }) {
		t := strings.TrimSpace(p)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

func cosAppValidateForm(f cosAppForm, creating bool) (cosAppForm, map[string]any, error) {
	f.AppID = strings.TrimSpace(f.AppID)
	f.Name = strings.TrimSpace(f.Name)
	f.Icon = strings.TrimSpace(f.Icon)
	if f.Icon == "" {
		f.Icon = "🧩"
	}
	f.Description = strings.TrimSpace(f.Description)
	f.URL = strings.TrimSpace(f.URL)
	f.DataURL = strings.TrimSpace(f.DataURL)
	f.WebhookURL = strings.TrimSpace(f.WebhookURL)
	f.AuthType = strings.TrimSpace(f.AuthType)
	if f.AuthType == "" {
		f.AuthType = "bearer_token"
	}
	f.Secret = strings.TrimSpace(f.Secret)
	if f.AppID == "" && !creating {
		f.AppID = f.editing
	}
	if len(f.AppID) < 2 || len(f.AppID) > 40 || strings.ContainsAny(f.AppID, "ABCDEFGHIJKLMNOPQRSTUVWXYZ_ ") || strings.HasPrefix(f.AppID, "-") {
		return f, nil, fmt.Errorf("应用标识需小写字母/数字/连字符（2-40 位，首字符不能是连字符）")
	}
	if creating && cosBuiltinAppIDs[f.AppID] {
		return f, nil, fmt.Errorf("应用标识与内置应用冲突：%s", f.AppID)
	}
	if f.Name == "" || len([]rune(f.Name)) > 80 {
		return f, nil, fmt.Errorf("名称必填且不超过 80 字")
	}
	if len([]rune(f.Icon)) > 16 {
		return f, nil, fmt.Errorf("图标不超过 16 字符")
	}
	if len([]rune(f.Description)) > 300 {
		return f, nil, fmt.Errorf("描述不超过 300 字")
	}
	if len([]rune(f.URL)) > 1000 || len([]rune(f.DataURL)) > 1000 || len([]rune(f.WebhookURL)) > 1000 {
		return f, nil, fmt.Errorf("操作界面地址、数据地址、回调地址均不超过 1000 字")
	}
	scopes := cosAppCSV(f.Scopes)
	if len(scopes) == 0 {
		return f, nil, fmt.Errorf("授权范围至少填写 1 项")
	}
	if len(scopes) > 30 {
		return f, nil, fmt.Errorf("授权范围最多 30 个")
	}
	for _, sc := range scopes {
		ok := false
		for _, c := range cosAppScopeCatalog {
			if c == sc {
				ok = true
			}
		}
		if !ok {
			return f, nil, fmt.Errorf("授权范围不在允许的词表内：%s", sc)
		}
	}
	actions := cosAppCSV(f.Actions)
	if len(actions) > 30 {
		return f, nil, fmt.Errorf("可用动作最多 30 个")
	}
	tasks := cosAppCSV(f.Tasks)
	if len(tasks) > 30 {
		return f, nil, fmt.Errorf("可执行任务最多 30 个")
	}
	actionScopes := map[string]string{}
	if strings.TrimSpace(f.ActionScopesJSON) != "" {
		var m map[string]string
		if err := json.Unmarshal([]byte(f.ActionScopesJSON), &m); err != nil {
			return f, nil, fmt.Errorf("动作授权范围不是合法的键值对象")
		}
		for k, v := range m {
			actionScopes[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	for k, v := range actionScopes {
		okA := false
		for _, a := range actions {
			if a == k {
				okA = true
			}
		}
		okS := false
		for _, s := range scopes {
			if s == v {
				okS = true
			}
		}
		if !okA || !okS {
			return f, nil, fmt.Errorf("动作授权范围有误：%s 需在可用动作中，且 %s 需在授权范围中", k, v)
		}
	}
	if f.WebhookURL != "" && !strings.HasPrefix(f.WebhookURL, "http://") && !strings.HasPrefix(f.WebhookURL, "https://") {
		return f, nil, fmt.Errorf("回调地址必须是 http 或 https 链接")
	}
	config := map[string]any{}
	if strings.TrimSpace(f.ConfigJSON) != "" {
		if err := json.Unmarshal([]byte(f.ConfigJSON), &config); err != nil {
			return f, nil, fmt.Errorf("扩展配置不是合法的键值对象")
		}
	}
	if config == nil {
		config = map[string]any{}
	}
	if len([]rune(f.Secret)) > 500 {
		return f, nil, fmt.Errorf("凭据密钥不超过 500 字")
	}
	if f.Secret != "" && f.AuthType != "bearer_token" && f.AuthType != "basic" {
		return f, nil, fmt.Errorf("凭据类型只能选择令牌认证或用户名密码认证")
	}
	body := map[string]any{
		"app_id": f.AppID, "name": f.Name, "icon": f.Icon, "description": f.Description,
		"url": f.URL, "data_url": f.DataURL, "scopes": scopes, "actions": actions,
		"action_scopes": actionScopes, "tasks": tasks, "webhook_url": f.WebhookURL, "config": config,
	}
	if f.Secret != "" {
		body["credential"] = map[string]any{"auth_type": f.AuthType, "secret": f.Secret}
	}
	return f, body, nil
}

func cosAppFormFromItem(it cosAppItem) cosAppForm {
	scopes := it.AvailableScopes
	if len(scopes) == 0 {
		scopes = it.Scopes
	}
	enc := func(v any) string {
		raw, err := json.Marshal(v)
		if err != nil {
			return ""
		}
		return string(raw)
	}
	as := "{}"
	if len(it.ActionScopes) > 0 {
		as = enc(it.ActionScopes)
	}
	cfg := "{}"
	if len(it.Config) > 0 {
		cfg = enc(it.Config)
	}
	return cosAppForm{
		editing: it.AppID, AppID: it.AppID, Name: it.Name, Icon: it.Icon, Description: it.Description,
		URL: it.URL, DataURL: it.DataURL, WebhookURL: it.WebhookURL,
		Scopes: strings.Join(scopes, ", "), Actions: strings.Join(it.Actions, ", "),
		ActionScopesJSON: as, Tasks: strings.Join(it.Tasks, ", "), ConfigJSON: cfg, AuthType: "bearer_token",
	}
}

func cosAppRequestStatusLabel(st string) string {
	s := strings.TrimSpace(st)
	switch s {
	case "pending":
		return "待审核"
	case "approved":
		return "已批准"
	case "rejected":
		return "已驳回"
	case "cancelled", "canceled":
		return "已取消"
	case "revoked":
		return "已撤销"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	if s == "" {
		return "未知状态"
	}
	return "其他状态"
}

func cosAppKindLabel(kind string) string {
	s := strings.TrimSpace(kind)
	switch s {
	case "internal":
		return "内置"
	case "external":
		return "外部"
	case "custom":
		return "自定义"
	}
	if s == "" {
		return "其他类型"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "其他类型"
}

// ---- 状态/动作 ----

func (a *App) cosAppsEnsure(s *cosPanel) {
	st := cosAppsGetState()
	cur, _ := cosConsoleDrillTenant(s)
	if st.fetching || st.loading {
		return
	}
	if st.apps != nil && st.tenant == cur && st.err == "" {
		return
	}
	a.cosAppsFetch(s)
}

func (a *App) cosAppsFetch(s *cosPanel) {
	st := cosAppsGetState()
	if st.fetching {
		return
	}
	cur, _ := cosConsoleDrillTenant(s)
	if strings.TrimSpace(cur) == "" {
		st.err = "未登录或没有可用租户"
		return
	}
	st.fetching, st.loading, st.err, st.reqErr, st.polErr = true, true, "", "", ""
	go func() {
		apps, err := cosFetchRetry2(func() (*cosAppsResp, error) { return s.client.cosAppsFor(cur) })
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.fetching, st.loading = false, false })
			return
		}
		pol, reqs, perr, rerr := s.client.cosAppsGovernanceFor(cur)
		// 同名数据插件清单（只取 id 集合；失败不阻断页面，只影响「已关联数据源」状态）。
		pluginIDs := map[string]bool{}
		var pluginsErr string
		if b, berr := s.client.cosTenantGetBytesFor(cur, "/app-plugins"); berr != nil {
			pluginsErr = berr.Error()
		} else if v, derr := cosDecodeSource[struct {
			Plugins []struct {
				ID string `json:"id"`
			} `json:"plugins"`
		}](b); derr != nil {
			pluginsErr = derr.Error()
		} else {
			for _, p := range v.Plugins {
				pluginIDs[p.ID] = true
			}
		}
		a.cosMutateState(s, func() {
			st.fetching, st.loading = false, false
			if st.tenant != cur {
				st.formOpen, st.form, st.busy, st.confirm, st.note, st.actErr = false, cosAppForm{}, "", "", "", ""
				st.govApp, st.govScopes, st.govReason = "", "", ""
			}
			if err != nil {
				st.tenant, st.err, st.apps = cur, err.Error(), nil
				return
			}
			st.tenant, st.apps, st.err = cur, apps, ""
			st.pluginIDs, st.pluginsErr = pluginIDs, pluginsErr
			if rerr != nil {
				st.reqErr = rerr.Error()
				st.requests = nil
			} else {
				st.reqErr = ""
				st.requests = reqs
			}
			st.policy = pol
			if perr != nil {
				st.polErr = perr.Error()
			} else {
				st.polErr = ""
			}
		})
	}()
}

func (a *App) cosAppAction(s *cosPanel, busyKey, action, path string, body map[string]any, note string) {
	st := cosAppsGetState()
	if st.busy != "" {
		return
	}
	cur, _ := cosConsoleDrillTenant(s)
	st.busy, st.confirm, st.actErr, st.note = busyKey, "", "", ""
	go func() {
		err := s.client.cosAppJSONFor(cur, action, path, body)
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
				st.actErr = cosAppRawErr(busyKey, err)
				return
			}
			st.note = note
			if busyKey == "save" || strings.HasPrefix(busyKey, "delete:") {
				st.formOpen = false
			}
			if strings.HasPrefix(busyKey, "save") || strings.HasPrefix(busyKey, "delete:") || busyKey == "req" || busyKey == "req-approve" || busyKey == "req-reject" {
				st.govReason = ""
			}
		})
		a.update(func() { a.cosAppsFetch(s) })
	}()
}

func cosAppErrPrefix(key string) string {
	switch {
	case key == "save":
		return "保存应用失败："
	case strings.HasPrefix(key, "delete:"):
		return "删除应用失败："
	case strings.HasPrefix(key, "install:"):
		return "安装应用失败："
	case strings.HasPrefix(key, "revoke:"):
		return "撤销安装失败："
	case key == "req":
		return "提交治理申请失败："
	case key == "req-approve":
		return "批准申请失败："
	case key == "req-reject":
		return "驳回申请失败："
	}
	return "操作失败："
}

func cosAppErrText(key string, err error) string {
	if err == nil {
		return ""
	}
	return cosAppErrPrefix(key) + cosHumanError(err)
}

// cosAppRawErr 保留原始错误供技术详情折叠；cosHTTPError 保留 HTTP 状态标记，展示时
// 经 cosHumanErrorBlock 走状态/中文映射（422 Pydantic 数组错误不再露英文）。
func cosAppRawErr(key string, err error) string {
	if err == nil {
		return ""
	}
	var he *cosHTTPError
	if errors.As(err, &he) {
		return cosAppErrPrefix(key) + fmt.Sprintf("HTTP %d：%s", he.Status, he.Msg)
	}
	return cosAppErrPrefix(key) + err.Error()
}

func (a *App) cosAppSave(s *cosPanel) {
	st := cosAppsGetState()
	if st.busy != "" {
		return
	}
	creating := st.form.editing == ""
	f, body, err := cosAppValidateForm(st.form, creating)
	if err != nil {
		st.actErr, st.note = "保存应用失败："+err.Error(), ""
		return
	}
	st.form = f
	if creating {
		a.cosAppAction(s, "save", "POST", "/slack/apps", body, "已创建自定义应用 "+f.AppID+"（写审计）")
	} else {
		body["app_id"] = f.editing
		a.cosAppAction(s, "save", "PATCH", "/slack/apps/"+f.editing, body, "已更新自定义应用 "+f.editing+"（写审计）")
	}
}

// cosAppGovValidate 治理申请提交前校验（纯函数，测试靶）：应用已选、原因长度、
// scope 不超出该应用可申请权限、策略要求原因时不得为空。
func cosAppGovValidate(st *cosAppsState) error {
	if st == nil {
		return fmt.Errorf("请选择应用")
	}
	appID := strings.TrimSpace(st.govApp)
	if appID == "" {
		return fmt.Errorf("请选择应用")
	}
	reason := strings.TrimSpace(st.govReason)
	if len([]rune(reason)) > 300 {
		return fmt.Errorf("原因不超过 300 字")
	}
	scopes := cosAppCSV(st.govScopes)
	if len(scopes) > 0 && st.apps != nil {
		for _, it := range st.apps.Items {
			if it.AppID != appID {
				continue
			}
			allowed := map[string]bool{}
			for _, a := range it.AvailableScopes {
				allowed[a] = true
			}
			for _, sc := range scopes {
				if !allowed[sc] {
					return fmt.Errorf("授权范围超出该应用可申请权限：%s", sc)
				}
			}
			break
		}
	}
	if st.policy != nil && st.policy.RequireReason && reason == "" {
		return fmt.Errorf("当前治理策略要求填写申请原因")
	}
	return nil
}

func (a *App) cosAppGovSubmit(s *cosPanel) {
	st := cosAppsGetState()
	if st.busy != "" {
		return
	}
	appID := strings.TrimSpace(st.govApp)
	if appID == "" {
		st.actErr, st.note = "提交治理申请失败：请选择应用", ""
		return
	}
	body := map[string]any{"app_id": appID, "reason": strings.TrimSpace(st.govReason)}
	if len([]rune(fmt.Sprint(body["reason"]))) > 300 {
		st.actErr, st.note = "提交治理申请失败：原因不超过 300 字", ""
		return
	}
	scopes := cosAppCSV(st.govScopes)
	if len(scopes) > 0 {
		body["scopes"] = scopes
	}
	a.cosAppAction(s, "req", "POST", "/slack/app-governance/requests", body, "已提交应用治理申请（待审核）")
}

// cosAppGovConfirmRow 治理申请二次确认行：列出目标应用/将申请的权限；
// 权限范围为空时黄色警示「＝申请全部权限」（后端 scopes 缺省=清单全部 scopes）。
func (a *App) cosAppGovConfirmRow(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosAppsState) {
	appName := st.govApp
	var target *cosAppItem
	if st.apps != nil {
		for i := range st.apps.Items {
			if st.apps.Items[i].AppID == st.govApp {
				target = &st.apps.Items[i]
				if strings.TrimSpace(st.apps.Items[i].Name) != "" {
					appName = strings.TrimSpace(st.apps.Items[i].Name)
				}
				break
			}
		}
	}
	scopes := cosAppCSV(st.govScopes)
	reason := strings.TrimSpace(st.govReason)
	ui.Column(c.Key("cos-apps-gov-confirm")).FillWidth().Padding(8).Margin(0, 0, 6, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Text(c, "确认提交安装申请？申请通过并安装后，将向该应用授予所申请权限（写审计）。").
			FontSize(textXs).TextColor(cvIndAmber(p)).Wrap()
		ui.Text(c, "应用："+st.govApp+" · "+appName).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
		if len(scopes) == 0 {
			ui.Text(c, "权限范围：未填写＝申请全部权限："+cosHumanScopesText(func() []string {
				if target != nil {
					return target.AvailableScopes
				}
				return nil
			}())).FontSize(textXs).TextColor(cvIndAmber(p)).Margin(2, 0, 0, 0).Wrap()
		} else {
			ui.Text(c, "权限范围："+cosHumanScopesText(scopes)).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
		}
		if reason != "" {
			ui.Text(c, "原因："+reason).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		ui.Row(c).FillWidth().Margin(5, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Box(c).Grow(1)
			ui.Button(c, "取消").Key(s.key("apps-gov-confirm-cancel")).Shrink(0).OnClick(func() { st.confirm = "" })
			ui.Button(c, "确认提交").Key(s.key("apps-gov-confirm-ok")).Shrink(0).OnClick(func() { a.cosAppGovSubmit(s) })
		})
	})
}

func (a *App) cosAppsContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosAppsGetState()
	cur, _ := cosConsoleDrillTenant(s)
	if cosConsoleDrillNoTenant(s) {
		// 未选目标租户：不发请求、不报错，中性提示 + 顶部选择器。
		if st.tenant != "" || st.err != "" {
			st.tenant, st.err = "", ""
		}
		cosConsoleDrillEmptyView(c, p)
		return
	}
	if !st.fetching && (st.tenant != cur || (st.apps == nil && st.err == "")) {
		a.cosAppsFetch(s)
	}
	if st.tenant == cur && st.err != "" {
		ui.Column(c).Children(func() {
			cosErrLine(c, p, st.err)
			ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
				ui.Button(c, "重试").Key(s.key("apps-retry")).Shrink(0).OnClick(func() { a.cosAppsFetch(s) })
			})
		})
		return
	}
	if st.apps == nil || st.tenant != cur {
		cosLoadingLine(c, p)
		return
	}
	canWrite := cosRoleCanManageConsole(s) && !cosConsoleMode(s)
	ui.Column(c.Key("cos-apps")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 6).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, fmt.Sprintf("应用市场 · %d 个（内置应用只读展示；自定义应用所有者或运营可管理）", st.apps.Count)).
				FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
			a.cosAdminGuideLinkButton(c, s, p, "apps-guide")
			ui.Button(c, "刷新").Key(s.key("apps-refresh")).Shrink(0).OnClick(func() { a.cosAppsFetch(s) })
			if canWrite {
				ui.Button(c, "＋添加应用").Key(s.key("apps-new")).Shrink(0).OnClick(func() {
					st.form = cosAppForm{Icon: "🧩", Scopes: "workspace:read,data:read", ActionScopesJSON: "{}", Tasks: "", ConfigJSON: "{}", AuthType: "bearer_token"}
					st.formOpen, st.confirm, st.actErr, st.note = true, "", "", ""
				})
			}
		})
		if st.actErr != "" {
			cosHumanErrorBlock(c, p, "apps-act-err", st.actErr)
		}
		if st.note != "" && st.actErr == "" {
			ui.Text(c, st.note).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(0, 12, 0, 0).Wrap()
		}
		if canWrite && st.formOpen {
			a.cosAppFormView(c, s, p, st)
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				if len(st.apps.Items) == 0 {
					if s.client.platform {
						cosEmptyLine(c, p, "应用市场暂无应用。可点右上角「查看使用指南」了解应用上架与权限范围。")
					} else {
						cosEmptyLine(c, p, "应用市场暂无应用。")
					}
				}
				if st.apps.WorkspaceURL != "" {
					ui.Text(c, "工作区入口："+st.apps.WorkspaceURL).FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 4).Wrap()
				}
				for _, it := range st.apps.Items {
					a.cosAppCard(c, s, p, st, it, canWrite)
				}
				// 治理
				ui.Text(c, "应用治理").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Margin(12, 0, 6, 0)
				if st.policy != nil {
					policyLine := fmt.Sprintf("治理策略：安装需审批：%s · 申请需原因：%s（策略修改仅平台管理员）",
						cosHumanBool(st.policy.InstallApprovalRequired), cosHumanBool(st.policy.RequireReason))
					ui.Text(c, policyLine).FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 6, 0).Wrap()
				}
				if st.polErr != "" {
					ui.Column(c.Key("cos-apps-policy-err")).FillWidth().Padding(8).Margin(0, 0, 6, 0).
						Radius(radiusSm).Border(1, p.Destructive.Alpha(0.45)).Children(func() {
						ui.Text(c, "治理策略读取失败：策略可能已调整，页面按当前输入提示校验；申请提交仍以后端校验为准。").
							FontSize(textXs).TextColor(p.Destructive).Wrap()
						cosHumanTechFoldWithLabel(c, p, "apps-policy-err-raw", "查看技术详情", st.polErr)
						ui.Row(c).FillWidth().Margin(4, 0, 0, 0).Children(func() {
							ui.Button(c, "重试").Key(s.key("apps-policy-retry")).Shrink(0).OnClick(func() { a.cosAppsFetch(s) })
						})
					})
				}
				ui.Text(c, "可选权限："+cosHumanScopesText(cosAppScopeCatalog)).FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 6, 0).Wrap()
				cosHumanTechFoldWithLabel(c, p, "apps-scope-catalog", "查看权限标识（技术详情）", strings.Join(cosAppScopeCatalog, ", "))
				if canWrite {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(0, 0, 6, 0).Children(func() {
						ui.PopoverMenuButton(c, func() string {
							if st.govApp == "" {
								return "选择应用（提交治理申请）"
							}
							return st.govApp
						}(), func(m *ui.Menu) {
							for _, it := range st.apps.Items {
								if m.Item(it.AppID + " · " + it.Name).Checked(st.govApp == it.AppID).Chosen() {
									st.govApp = it.AppID
								}
							}
						})
						ui.TextInput(c.Key(s.key("apps-gov-scopes")), &st.govScopes).Grow(1).MinWidth(0).Placeholder("权限范围（逗号分隔，可空=全部权限）")
						ui.TextInput(c.Key(s.key("apps-gov-reason")), &st.govReason).Grow(1).MinWidth(0).Placeholder("申请原因（≤300）")
						ui.Button(c, "提交申请").Key(s.key("apps-gov-submit")).Shrink(0).OnClick(func() {
							if st.busy != "" {
								return
							}
							st.actErr, st.note = "", ""
							if err := cosAppGovValidate(st); err != nil {
								st.actErr = "提交治理申请失败：" + err.Error()
								return
							}
							st.confirm = "req"
						})
					})
				}
				if st.confirm == "req" {
					a.cosAppGovConfirmRow(c, s, p, st)
				}
				if st.reqErr != "" {
					cosErrLine(c, p, "治理申请读取失败："+st.reqErr)
				}
				if len(st.requests) == 0 {
					ui.Text(c, "暂无治理申请。").FontSize(textXs).TextColor(p.MutedForeground)
				}
				for _, rq := range st.requests {
					a.cosAppRequestCard(c, s, p, st, rq, canWrite)
				}
			})
		})
	})
}

func (a *App) cosAppCard(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosAppsState, it cosAppItem, canWrite bool) {
	ui.Column(c.Key("cos-app-"+it.AppID)).FillWidth().Padding(9).Margin(0, 0, 6, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, it.Icon+" "+it.Name).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			g2Badge(c, cosAppKindLabel(it.Kind), p.MutedForeground, ui.Color{}, p.Border)
			if it.Installed {
				g2Badge(c, "已安装", cosIndGreen(p), ui.Color{}, p.Border)
			} else {
				g2Badge(c, "未安装", p.MutedForeground, ui.Color{}, p.Border)
			}
		})
		ui.Text(c, it.AppID+" · "+(it.Description)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		scopes := it.Scopes
		if it.Installed && len(scopes) == 0 {
			scopes = nil
		}
		line := "可申请权限：" + cosHumanScopesText(it.AvailableScopes)
		if it.Installed {
			line += " · 已授权权限：" + cosHumanScopesText(scopes)
		}
		ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		if len(it.Actions) > 0 {
			ui.Text(c, fmt.Sprintf("可用动作：%d 个", len(it.Actions))).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		cosHumanTechFoldWithLabel(c, p, "apps-raw-"+it.AppID, "查看技术详情", cosHumanJSON(it))
		if it.Kind == "custom" {
			// 应用↔数据源双向入口（2026-12-30 P0 G2）：同名数据插件/认领标记=已关联。
			linked := strings.TrimSpace(it.PluginOwned) != "" || st.pluginIDs[it.AppID]
			if linked {
				ui.Text(c, "已关联数据源 "+it.AppID+"：应用与同名数据源已打通，可在数据源页看同步状态、在映射与权限页改映射。").
					FontSize(textXs).TextColor(cosIndGreen(p)).Margin(4, 0, 0, 0).Wrap()
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
					ui.Text(c, "数据对齐入口：").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
					ui.Button(c, "去数据源").Key(s.key("app-ds-" + it.AppID)).Shrink(0).OnClick(func() {
						a.cosEnterSection(s, cosSecSources)
					})
					ui.Button(c, "映射与权限").Key(s.key("app-cfg-" + it.AppID)).Shrink(0).OnClick(func() {
						a.cosConfigCenterOpenPlugin(s, it.AppID)
					})
				})
			} else {
				ui.Text(c, "尚未关联数据源：该应用还没有同名数据插件（保存应用时若带对象映射会一并生成；也可直接创建）。").
					FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
				if canWrite && !cosConsoleMode(s) {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
						ui.Text(c, "数据对齐入口：").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
						ui.Button(c, "创建/关联数据源").Key(s.key("app-newds-" + it.AppID)).Shrink(0).OnClick(func() {
							a.cosWizardOpenForApp(s, it.AppID, it.Name, it.DataURL)
							a.cosEnterSection(s, cosSecSources)
						})
					})
				}
			}
		}
		if it.Kind != "custom" {
			if it.Installed {
				ui.Text(c, "内置或外部应用：安装、撤销与治理策略需平台管理员操作，此处只读展示。").FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
			} else {
				ui.Text(c, "该应用尚未安装。安装方式：平台管理员在「系统管理 · 平台治理」直接安装；或由本租户运营在下方「应用治理」提交安装申请，经平台管理员审批。").FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
			}
			return
		}
		if !canWrite {
			return
		}
		if st.confirm == "delete:"+it.AppID {
			ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "确认删除自定义应用「"+it.Name+"」？删除后不可用（写审计）。"+cosConsoleDrillConfirmTag(s)).FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
				ui.Button(c, "取消").Key(s.key("app-del-cancel-" + it.AppID)).Shrink(0).OnClick(func() { st.confirm = "" })
				ui.Button(c, "确认删除").Key(s.key("app-del-ok-" + it.AppID)).Shrink(0).OnClick(func() {
					a.cosAppAction(s, "delete:"+it.AppID, "DELETE", "/slack/apps/"+it.AppID, nil, "已删除自定义应用 "+it.AppID+"（写审计）")
				})
			})
		} else if st.confirm == "install:"+it.AppID {
			ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "确认安装「"+it.Name+"」？将授予其全部权限："+cosHumanScopesText(it.AvailableScopes)+"（写审计）"+cosConsoleDrillConfirmTag(s)).FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
				ui.Button(c, "取消").Key(s.key("app-inst-cancel-" + it.AppID)).Shrink(0).OnClick(func() { st.confirm = "" })
				ui.Button(c, "确认安装").Key(s.key("app-inst-ok-" + it.AppID)).Shrink(0).OnClick(func() {
					a.cosAppAction(s, "install:"+it.AppID, "POST", "/slack/apps/"+it.AppID+"/install", map[string]any{}, "已安装自定义应用 "+it.AppID)
				})
			})
		} else if st.confirm == "revoke:"+it.AppID {
			ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "确认撤销「"+it.Name+"」安装？其已授权权限将被收回（写审计）。"+cosConsoleDrillConfirmTag(s)).FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
				ui.Button(c, "取消").Key(s.key("app-rev-cancel-" + it.AppID)).Shrink(0).OnClick(func() { st.confirm = "" })
				ui.Button(c, "确认撤销").Key(s.key("app-rev-ok-" + it.AppID)).Shrink(0).OnClick(func() {
					a.cosAppAction(s, "revoke:"+it.AppID, "POST", "/slack/apps/"+it.AppID+"/revoke", map[string]any{}, "已撤销自定义应用 "+it.AppID+" 安装")
				})
			})
		} else {
			ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Box(c).Grow(1)
				if st.busy == "install:"+it.AppID || st.busy == "revoke:"+it.AppID || st.busy == "delete:"+it.AppID {
					ui.Text(c, "处理中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				} else {
					ui.Button(c, "编辑").Key(s.key("app-edit-" + it.AppID)).Shrink(0).OnClick(func() {
						st.form = cosAppFormFromItem(it)
						st.formOpen, st.confirm, st.actErr, st.note = true, "", "", ""
					})
					if !it.Installed {
						ui.Button(c, "安装").Key(s.key("app-inst-" + it.AppID)).Shrink(0).OnClick(func() { st.confirm = "install:" + it.AppID })
					} else {
						ui.Button(c, "撤销安装").Key(s.key("app-rev-" + it.AppID)).Shrink(0).OnClick(func() { st.confirm = "revoke:" + it.AppID })
					}
					ui.Button(c, "删除").Key(s.key("app-del-" + it.AppID)).Shrink(0).OnClick(func() { st.confirm = "delete:" + it.AppID })
				}
			})
		}
	})
}

func (a *App) cosAppRequestCard(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosAppsState, rq cosAppRequest, canWrite bool) {
	isBuiltin := cosBuiltinAppIDs[rq.AppID]
	ui.Column(c.Key("cos-app-req-"+rq.ID)).FillWidth().Padding(8).Margin(0, 0, 5, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, rq.ID+" · "+rq.AppID+" · "+cosPlatformRequestKindLabel(rq.Kind)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(2).Wrap()
			g2Badge(c, cosAppRequestStatusLabel(rq.Status), p.MutedForeground, ui.Color{}, p.Border)
		})
		line := "权限范围：" + cosHumanScopesText(rq.Scopes)
		if rq.Reason != "" {
			line += " · 原因：" + rq.Reason
		}
		if rq.CreatedBy != "" {
			line += " · 申请人 " + cosHumanActorLabel(rq.CreatedBy)
		}
		ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		if rq.Status == "pending" {
			if isBuiltin {
				ui.Text(c, "内置应用审批需平台管理员操作，此处只读展示。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				return
			}
			if !canWrite {
				return
			}
			if st.confirm == "req-approve:"+rq.ID {
				ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, "确认批准该自定义应用安装申请？将安装并授予权限："+cosHumanScopesText(rq.Scopes)+"（写审计）"+cosConsoleDrillConfirmTag(s)).FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).Wrap()
					ui.Button(c, "取消").Key(s.key("app-req-acancel-" + rq.ID)).Shrink(0).OnClick(func() { st.confirm = "" })
					ui.Button(c, "确认批准").Key(s.key("app-req-aok-" + rq.ID)).Shrink(0).OnClick(func() {
						a.cosAppAction(s, "req-approve", "POST", "/slack/app-governance/requests/"+rq.ID+"/approve", map[string]any{}, "已批准治理申请 "+rq.ID)
					})
				})
			} else if st.confirm == "req-reject:"+rq.ID {
				ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, "确认驳回该自定义应用申请？"+cosConsoleDrillConfirmTag(s)).FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).Wrap()
					ui.Button(c, "取消").Key(s.key("app-req-rcancel-" + rq.ID)).Shrink(0).OnClick(func() { st.confirm = "" })
					ui.Button(c, "确认驳回").Key(s.key("app-req-rok-" + rq.ID)).Shrink(0).OnClick(func() {
						a.cosAppAction(s, "req-reject", "POST", "/slack/app-governance/requests/"+rq.ID+"/reject", map[string]any{}, "已驳回治理申请 "+rq.ID)
					})
				})
			} else {
				ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Box(c).Grow(1)
					ui.Button(c, "批准").Key(s.key("app-req-approve-" + rq.ID)).Shrink(0).OnClick(func() { st.confirm = "req-approve:" + rq.ID })
					ui.Button(c, "驳回").Key(s.key("app-req-reject-" + rq.ID)).Shrink(0).OnClick(func() { st.confirm = "req-reject:" + rq.ID })
				})
			}
		}
	})
}

func (a *App) cosAppFormView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosAppsState) {
	f := &st.form
	title := "添加自定义应用"
	if f.editing != "" {
		title = "编辑自定义应用 " + f.editing
	}
	ui.Column(c.Key("cos-app-form")).FillWidth().Padding(9).Margin(0, 12, 8, 12).Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MaxLines(1)
			ui.Button(c, "收起").Key(s.key("app-form-close")).Shrink(0).OnClick(func() { st.formOpen = false; st.confirm, st.actErr = "", "" })
		})
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("app-f-id")), &f.AppID).Width(140).Placeholder("应用标识（小写字母/数字/连字符）")
			ui.TextInput(c.Key(s.key("app-f-name")), &f.Name).Grow(1).MinWidth(0).Placeholder("名称（必填，≤80 字）")
			ui.TextInput(c.Key(s.key("app-f-icon")), &f.Icon).Width(50).Placeholder("图标")
		})
		ui.TextInput(c.Key(s.key("app-f-desc")), &f.Description).FillWidth().Margin(4, 0, 0, 0).Placeholder("描述（≤300 字）")
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("app-f-url")), &f.URL).Grow(1).MinWidth(0).Placeholder("操作界面地址（≤1000 字）")
			ui.TextInput(c.Key(s.key("app-f-dataurl")), &f.DataURL).Grow(1).MinWidth(0).Placeholder("数据接口地址（留空=不同步）")
			ui.TextInput(c.Key(s.key("app-f-webhook")), &f.WebhookURL).Grow(1).MinWidth(0).Placeholder("回调地址（可空，需为完整链接）")
		})
		ui.TextInput(c.Key(s.key("app-f-scopes")), &f.Scopes).FillWidth().Margin(4, 0, 0, 0).Placeholder("授权范围（逗号分隔，必填至少 1 项，须在可选权限内）")
		ui.Text(c, "可选权限："+cosHumanScopesText(cosAppScopeCatalog)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		cosHumanTechFoldWithLabel(c, p, "apps-form-scope-catalog", "查看权限标识（技术详情）", strings.Join(cosAppScopeCatalog, ", "))
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("app-f-actions")), &f.Actions).Grow(1).MinWidth(0).Placeholder("可用动作（逗号分隔，可空）")
			ui.TextInput(c.Key(s.key("app-f-tasks")), &f.Tasks).Grow(1).MinWidth(0).Placeholder("可执行任务（逗号分隔，可空）")
		})
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("app-f-ascopes")), &f.ActionScopesJSON).Grow(1).MinWidth(0).Placeholder("动作授权范围（键值对象，可空）")
			ui.TextInput(c.Key(s.key("app-f-config")), &f.ConfigJSON).Grow(1).MinWidth(0).Placeholder("扩展配置（对象映射，默认空）")
		})
		authLabel := func(v string) string {
			if v == "basic" {
				return "用户名密码认证"
			}
			return "令牌认证"
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.PopoverMenuButton(c, authLabel(f.AuthType), func(m *ui.Menu) {
				for _, at := range []string{"bearer_token", "basic"} {
					if m.Item(authLabel(at)).Checked(f.AuthType == at).Chosen() {
						f.AuthType = at
					}
				}
			})
			ui.TextInput(c.Key(s.key("app-f-secret")), &f.Secret).Password().Grow(1).MinWidth(0).Placeholder("凭据密钥（可选，只写不读；留空=不改）")
		})
		ui.Row(c).FillWidth().Margin(5, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			if st.busy == "save" {
				ui.Text(c, "保存中…").FontSize(textXs).TextColor(p.MutedForeground).Grow(1)
			} else if st.confirm == "save" {
				ui.Text(c, "确认保存自定义应用并写审计？"+func() string {
					if f.Secret != "" {
						return "将覆盖写入凭据（只写不读）。"
					}
					return "凭据不变。"
				}()+cosConsoleDrillConfirmTag(s)).
					FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
				ui.Button(c, "取消").Key(s.key("app-f-cancel")).Shrink(0).OnClick(func() { st.confirm = "" })
				ui.Button(c, "确认保存").Key(s.key("app-f-save-ok")).Shrink(0).OnClick(func() { a.cosAppSave(s) })
			} else {
				ui.Box(c).Grow(1)
				ui.Button(c, "保存应用").Key(s.key("app-f-save")).Shrink(0).OnClick(func() {
					f2, _, err := cosAppValidateForm(*f, f.editing == "")
					if err != nil {
						st.actErr, st.note = "保存应用失败："+err.Error(), ""
						return
					}
					*f = f2
					st.actErr, st.note, st.confirm = "", "", "save"
				})
			}
		})
	})
}
