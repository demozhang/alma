package app

// 系统与安全原生页（P3，批9 核心）：所有租户，owner/ops（审计/设备接口本身 require_card_writer）。
//  tabs:
//   安全与审计 GET/PATCH /slack/security/policy；GET /slack/security/audit-log?limit=50
//   设备会话   GET /slack/security/devices；POST /devices/{session_id}/revoke
//   留存导出   GET/PATCH /slack/data/retention；POST /retention/preview；POST /retention/purge {confirm:"PURGE"}
//              GET/POST /slack/data/exports
//   DLP 防泄漏 GET/PATCH /slack/dlp/policy；GET /slack/dlp/events?limit=20；POST /slack/dlp/scan {text}
// 危险动作（purge）需输入 PURGE 确认；EventLog 永不删（仅 ChannelMessage 到期清理）。

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecSystem = "system-security"

type cosSysAuditItem struct {
	ID        string         `json:"id"`
	CreatedAt string         `json:"created_at"`
	Actor     string         `json:"actor"`
	Source    string         `json:"source"`
	Entity    string         `json:"entity"`
	EntityID  string         `json:"entity_id"`
	Op        string         `json:"op"`
	Detail    map[string]any `json:"detail"`
}

type cosSysDevice struct {
	ID        string `json:"id"`
	UserID    string `json:"user_id"`
	Email     string `json:"email"`
	Role      string `json:"role"`
	UserAgent string `json:"user_agent"`
	IP        string `json:"ip"`
	Method    string `json:"method"`
	CreatedAt string `json:"created_at"`
	ExpiresAt string `json:"expires_at"`
	Status    string `json:"status"`
}

type cosSysExportJob struct {
	ID        string         `json:"id"`
	Status    string         `json:"status"`
	FromDate  string         `json:"from_date"`
	ToDate    string         `json:"to_date"`
	Format    string         `json:"format"`
	Summary   map[string]any `json:"summary"`
	Error     string         `json:"error"`
	CreatedAt string         `json:"created_at"`
}

type cosSysDlpEvent struct {
	Channel   string   `json:"channel"`
	Labels    []string `json:"labels"`
	Sender    string   `json:"sender"`
	CreatedAt string   `json:"created_at"`
}

type cosSystemState struct {
	tenant string
	tab    string // security | devices | retention | dlp
	// security
	secPolicy  map[string]any
	secAudit   []cosSysAuditItem
	secErr     string
	secLoaded  bool
	secBusy    bool
	secConfirm bool
	secNote    string
	ttl        string
	methods    string
	twoFA      bool
	ssoReq     bool
	// 审计筛选（后端真参数 type/actor/from/to/cursor）
	auditType, auditActor, auditFrom, auditTo string
	auditCursor                               string // 加载更多用
	auditMore                                 bool
	auditSig                                  string
	// devices
	devices    []cosSysDevice
	devErr     string
	devLoaded  bool
	devBusy    string
	devConfirm string
	devNote    string
	// retention
	retPolicy    map[string]any
	retMode      string
	retDays      string
	retOverrides string
	retExports   []cosSysExportJob
	retErr       string
	retLoaded    bool
	retBusy      string
	retNote      string
	retPreview   map[string]any
	retConfirm   bool
	purgeInput   string
	expFrom      string
	expTo        string
	expFiles     bool
	// dlp
	dlpPolicy   map[string]any
	dlpEvents   []cosSysDlpEvent
	dlpAllowed  []any
	dlpErr      string
	dlpLoaded   bool
	dlpBusy     bool
	dlpNote     string
	dlpEnabled  bool
	dlpPatterns string
	dlpKeywords string
	dlpScanText string
	dlpScanOut  string
}

var cosSystemSt *cosSystemState

func cosSystemGetState() *cosSystemState {
	if cosSystemSt == nil {
		cosSystemSt = &cosSystemState{tab: "security", expFrom: cosOpsToday(), expTo: cosOpsToday()}
	}
	return cosSystemSt
}

func (c *cosClient) cosSysGetJSON(tenant, path string, out any) error {
	b, err := c.cosTenantGetBytesFor(tenant, path)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}

// cosSysAuditLog 安全审计日志（后端真值：/slack/security/audit-log 支持 type/actor/
// from/to/cursor；cursor=整数偏移，响应回 next_cursor）。
type cosSysAuditLogResp struct {
	Items      []cosSysAuditItem `json:"items"`
	Count      int               `json:"count"`
	NextCursor *string           `json:"next_cursor"`
}

func (c *cosClient) cosSysAuditLogFor(tenant, typeQ, actor, from, to, cursor string) (*cosSysAuditLogResp, error) {
	qm := url.Values{}
	if strings.TrimSpace(typeQ) != "" {
		qm.Set("type", strings.TrimSpace(typeQ))
	}
	if strings.TrimSpace(actor) != "" {
		qm.Set("actor", strings.TrimSpace(actor))
	}
	if strings.TrimSpace(from) != "" {
		qm.Set("from", strings.TrimSpace(from))
	}
	if strings.TrimSpace(to) != "" {
		qm.Set("to", strings.TrimSpace(to))
	}
	if strings.TrimSpace(cursor) != "" {
		qm.Set("cursor", strings.TrimSpace(cursor))
	}
	qm.Set("limit", "50")
	var out cosSysAuditLogResp
	if err := c.cosSysGetJSON(tenant, "/slack/security/audit-log?"+qm.Encode(), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosSysSend(tenant, method, path string, body map[string]any) error {
	var raw []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		raw = b
	}
	return c.cosJSONDoFor(tenant, method, path, raw, nil, 30*time.Second)
}

func cosSysStr(m map[string]any, k string) string {
	if m == nil {
		return ""
	}
	v, ok := m[k]
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return strings.TrimSpace(fmt.Sprint(v))
	}
}

func cosSysCSV(s string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '，' || r == ' ' || r == '\n' }) {
		t := strings.TrimSpace(p)
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

func cosSysPolicyMethods(p map[string]any) string {
	arr, _ := p["allowed_login_methods"].([]any)
	out := []string{}
	for _, v := range arr {
		s := strings.TrimSpace(fmt.Sprint(v))
		if s != "" && s != "<nil>" {
			out = append(out, s)
		}
	}
	return strings.Join(out, ", ")
}

func cosSysLoginMethodsText(raw string) string {
	parts := cosSysCSV(raw)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		out = append(out, cosHumanLoginMethodLabel(p))
	}
	return strings.Join(out, ", ")
}

func cosSysParseLoginMethods(text string) ([]string, bool) {
	parts := cosSysCSV(text)
	if len(parts) == 0 {
		return nil, false
	}
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		code := cosHumanLoginMethodCode(p)
		if code != "password" && code != "platform" && code != "sso" {
			return nil, false
		}
		out = append(out, code)
	}
	return out, true
}

func cosSysDlpPatternsText(raw string) string {
	parts := cosSysCSV(raw)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		out = append(out, cosHumanDlpPatternLabel(p))
	}
	return strings.Join(out, ", ")
}

func cosSysParseDlpPatterns(text string) ([]string, bool) {
	parts := cosSysCSV(text)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		code := cosHumanDlpPatternCode(p)
		if code != "cn_id" && code != "bank_card" && code != "phone" {
			return nil, false
		}
		out = append(out, code)
	}
	return out, true
}

func cosSysCountText(v any) string {
	if cosHumanBlank(v) {
		return "0"
	}
	s := cosHumanDataText(v)
	if s == "" || s == "暂无" {
		return "0"
	}
	return s
}

func cosSysByChannelText(v any) string {
	if cosHumanBlank(v) {
		return "—"
	}
	if m, ok := v.(map[string]any); ok {
		if s := cosHumanMapInline(m); s != "" && s != "暂无" {
			return s
		}
		return "—"
	}
	s := cosHumanDataText(v)
	if s == "" || s == "暂无" {
		return "—"
	}
	return s
}

func cosSysBoolText(v any) string {
	if b, ok := v.(bool); ok {
		return cosHumanBool(b)
	}
	s := strings.ToLower(strings.TrimSpace(cosSysStr(map[string]any{"v": v}, "v")))
	switch s {
	case "true", "1", "yes":
		return "是"
	case "false", "0", "no":
		return "否"
	}
	return "—"
}

func cosSysSessionStatusLabel(st string) string {
	s := strings.TrimSpace(st)
	switch strings.ToLower(s) {
	case "active":
		return "有效"
	case "revoked":
		return "已撤销"
	case "expired":
		return "已过期"
	}
	if s == "" {
		return "未知状态"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "其他状态"
}

func cosSysExportStatusLabel(st string) string {
	s := strings.TrimSpace(st)
	switch strings.ToLower(s) {
	case "done", "completed", "ok":
		return "已完成"
	case "pending", "queued":
		return "排队中"
	case "running", "processing":
		return "处理中"
	case "failed", "error":
		return "失败"
	case "expired":
		return "已过期"
	}
	if s == "" {
		return "未知状态"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "其他状态"
}

func cosSysExportFormatLabel(v string) string {
	s := strings.TrimSpace(v)
	switch strings.ToLower(s) {
	case "zip":
		return "压缩包（ZIP）"
	case "csv":
		return "表格（CSV）"
	case "json":
		return "数据文件（JSON）"
	}
	if s == "" {
		return "—"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "其他格式"
}

func cosSysRetentionModeLabel(mode string) string {
	s := strings.TrimSpace(mode)
	switch s {
	case "forever":
		return "永久保留"
	case "90d":
		return "保留 90 天"
	case "custom":
		return "自定义天数"
	}
	if s == "" {
		return "未设置"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "其他方式"
}

func cosSysAuditOpLabel(op string) string {
	s := strings.TrimSpace(op)
	if s == "" {
		return "系统操作"
	}
	if cosHumanHasHan(s) {
		return s
	}
	parts := strings.Split(s, ".")
	verb := strings.ToLower(parts[len(parts)-1])
	obj := ""
	if len(parts) > 1 {
		obj = strings.ToLower(strings.Join(parts[:len(parts)-1], "."))
	}
	verbLabel := map[string]string{
		"created": "创建", "create": "创建", "updated": "更新", "update": "更新",
		"deleted": "删除", "delete": "删除", "revoked": "撤销", "revoke": "撤销",
		"installed": "安装", "install": "安装", "approved": "批准", "approve": "批准",
		"rejected": "驳回", "reject": "驳回", "purged": "清理", "purge": "清理",
		"exported": "导出", "export": "导出", "updated_policy": "更新策略",
		"saved": "保存", "save": "保存", "login": "登录", "logout": "退出",
	}[verb]
	if verbLabel == "" {
		verbLabel = "操作"
	}
	objLabel := map[string]string{
		"plugin": "插件", "app": "应用", "app_plugin": "应用插件", "app_plugin_tenant": "租户应用插件",
		"security_policy": "安全策略", "slack_security_policy": "安全策略", "slack": "消息",
		"retention": "留存策略", "data_retention": "留存策略", "dlp": "数据防泄漏", "dlp_policy": "数据防泄漏策略",
		"device": "设备会话", "session": "设备会话", "group": "用户组", "sso": "单点登录",
		"tenant": "租户", "work_ledger": "工作账本", "app_governance": "应用治理", "export": "数据导出",
	}[obj]
	if objLabel == "" {
		if cosHumanHasHan(obj) {
			objLabel = obj
		} else if obj != "" {
			objLabel = "业务对象"
		}
	}
	if objLabel == "" {
		return verbLabel
	}
	return objLabel + verbLabel
}

func cosSysAuditEntityLabel(entity string) string {
	s := strings.TrimSpace(entity)
	if s == "" {
		return "业务对象"
	}
	switch strings.ToLower(s) {
	case "app_plugin":
		return "应用插件"
	case "plugin":
		return "插件"
	case "app":
		return "应用"
	case "tenant":
		return "租户"
	case "security_policy":
		return "安全策略"
	case "retention":
		return "留存策略"
	case "dlp":
		return "数据防泄漏"
	case "group":
		return "用户组"
	case "session", "device":
		return "设备会话"
	case "export":
		return "数据导出"
	case "work_ledger":
		return "工作账本"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "业务对象"
}

func cosSysAuditActorLabel(actor string) string {
	s := strings.TrimSpace(actor)
	if s == "" {
		return "—"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if r := cosHumanRole(s); r != "" && r != "成员" {
		return r
	}
	if strings.Contains(s, "@") || cosHumanIDLike(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "成员"
}

func cosSysAuditSourceLabel(src string) string {
	s := strings.TrimSpace(src)
	if s == "" {
		return "—"
	}
	if cosHumanHasHan(s) {
		return s
	}
	switch strings.ToLower(s) {
	case "console", "web":
		return "控制台"
	case "api":
		return "接口"
	case "system", "worker", "cron", "scheduler":
		return "系统自动"
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "其他来源"
}

func cosSysDlpLabelsText(v any) string {
	if arr, ok := v.([]any); ok {
		parts := make([]string, 0, len(arr))
		for _, it := range arr {
			s := strings.TrimSpace(fmt.Sprint(it))
			if s != "" && s != "<nil>" {
				parts = append(parts, cosHumanDlpPatternLabel(s))
			}
		}
		if len(parts) == 0 {
			return "—"
		}
		return strings.Join(parts, "、")
	}
	raw := strings.TrimSpace(fmt.Sprint(v))
	if raw == "" || raw == "<nil>" || raw == "[]" {
		return "—"
	}
	return cosSysDlpPatternsText(raw)
}

func cosSysBool(p map[string]any, k string) bool {
	if v, ok := p[k].(bool); ok {
		return v
	}
	return false
}

func (a *App) cosSystemLoadTab(s *cosPanel, tab string) {
	st := cosSystemGetState()
	cur, _ := s.client.tenantInfo()
	switch tab {
	case "security":
		if st.secLoaded || st.secBusy {
			return
		}
		st.secBusy = true
		sig := cosSysAuditSig(st)
		go func() {
			var pr struct {
				Policy map[string]any `json:"policy"`
			}
			e1 := s.client.cosSysGetJSON(cur, "/slack/security/policy", &pr)
			ar, e2 := s.client.cosSysAuditLogFor(cur, st.auditType, st.auditActor, st.auditFrom, st.auditTo, "")
			err := e1
			if err == nil {
				err = e2
			}
			a.cosMutateState(s, func() {
				st.secBusy = false
				st.secLoaded = true
				st.auditSig = sig
				if err != nil {
					st.secErr = err.Error()
					return
				}
				st.secErr, st.secPolicy, st.secAudit = "", pr.Policy, ar.Items
				st.auditCursor, st.auditMore = "", false
				if ar.NextCursor != nil && *ar.NextCursor != "" {
					st.auditCursor, st.auditMore = *ar.NextCursor, true
				}
				if st.ttl == "" {
					st.ttl = orDash(cosSysStr(pr.Policy, "session_ttl_minutes"))
					if st.ttl == "—" {
						st.ttl = "720"
					}
					st.methods = cosSysLoginMethodsText(cosSysPolicyMethods(pr.Policy))
					if strings.TrimSpace(st.methods) == "" {
						st.methods = cosSysLoginMethodsText("password, platform, sso")
					}
					st.twoFA, st.ssoReq = cosSysBool(pr.Policy, "two_factor_required"), cosSysBool(pr.Policy, "sso_required")
				}
			})
		}()
	case "devices":
		if st.devLoaded || st.devBusy != "" {
			return
		}
		st.devBusy = "load"
		go func() {
			var dr struct {
				Items []cosSysDevice `json:"items"`
			}
			err := s.client.cosSysGetJSON(cur, "/slack/security/devices", &dr)
			a.cosMutateState(s, func() {
				st.devBusy = ""
				st.devLoaded = true
				if err != nil {
					st.devErr = err.Error()
					return
				}
				st.devErr, st.devices = "", dr.Items
			})
		}()
	case "retention":
		if st.retLoaded || st.retBusy != "" {
			return
		}
		st.retBusy = "load"
		go func() {
			var pr struct {
				Policy map[string]any `json:"policy"`
			}
			e1 := s.client.cosSysGetJSON(cur, "/slack/data/retention", &pr)
			var er struct {
				Items []cosSysExportJob `json:"items"`
			}
			e2 := s.client.cosSysGetJSON(cur, "/slack/data/exports", &er)
			err := e1
			if err == nil {
				err = e2
			}
			a.cosMutateState(s, func() {
				st.retBusy = ""
				st.retLoaded = true
				if err != nil {
					st.retErr = err.Error()
					return
				}
				st.retErr, st.retPolicy, st.retExports = "", pr.Policy, er.Items
				if st.retMode == "" {
					st.retMode = cosSysStr(pr.Policy, "mode")
					if st.retMode == "" {
						st.retMode = "forever"
					}
					st.retDays = cosSysStr(pr.Policy, "days")
					if ov, ok := pr.Policy["channel_overrides"].(map[string]any); ok && len(ov) > 0 {
						parts := []string{}
						for k := range ov {
							parts = append(parts, fmt.Sprintf("%s=%s", cosHumanChannelLabel(k), cosSysStr(ov, k)))
						}
						st.retOverrides = strings.Join(parts, ", ")
					}
				}
			})
		}()
	case "dlp":
		if st.dlpLoaded || st.dlpBusy {
			return
		}
		st.dlpBusy = true
		go func() {
			var pr struct {
				Policy  map[string]any `json:"policy"`
				Allowed []any          `json:"allowed_patterns"`
			}
			e1 := s.client.cosSysGetJSON(cur, "/slack/dlp/policy", &pr)
			var er struct {
				Items []cosSysDlpEvent `json:"items"`
			}
			e2 := s.client.cosSysGetJSON(cur, "/slack/dlp/events?limit=20", &er)
			err := e1
			if err == nil {
				err = e2
			}
			a.cosMutateState(s, func() {
				st.dlpBusy = false
				st.dlpLoaded = true
				if err != nil {
					st.dlpErr = err.Error()
					return
				}
				st.dlpErr, st.dlpPolicy, st.dlpEvents, st.dlpAllowed = "", pr.Policy, er.Items, pr.Allowed
				if st.dlpPatterns == "" && st.dlpKeywords == "" {
					st.dlpEnabled = cosSysBool(pr.Policy, "enabled")
					if arr, ok := pr.Policy["patterns"].([]any); ok {
						parts := []string{}
						for _, v := range arr {
							parts = append(parts, cosHumanDlpPatternLabel(fmt.Sprint(v)))
						}
						st.dlpPatterns = strings.Join(parts, ", ")
					}
					if arr, ok := pr.Policy["keywords"].([]any); ok {
						parts := []string{}
						for _, v := range arr {
							parts = append(parts, fmt.Sprint(v))
						}
						st.dlpKeywords = strings.Join(parts, ", ")
					}
				}
			})
		}()
	}
}

func (a *App) cosSystemSaveSecurity(s *cosPanel) {
	st := cosSystemGetState()
	if st.secBusy {
		return
	}
	ttl, err := strconv.Atoi(strings.TrimSpace(st.ttl))
	if err != nil || ttl < 60 || ttl > 525600 {
		st.secErr, st.secNote = "保存失败：会话时长需为 60–525600 分钟之间的整数", ""
		return
	}
	methods, ok := cosSysParseLoginMethods(st.methods)
	if !ok || len(methods) == 0 {
		st.secErr, st.secNote = "保存失败：至少保留一种登录方式，且只能是密码登录、平台账号登录或单点登录", ""
		return
	}
	cur, _ := s.client.tenantInfo()
	st.secBusy, st.secConfirm, st.secErr, st.secNote = true, false, "", ""
	go func() {
		err := s.client.cosSysSend(cur, "PATCH", "/slack/security/policy", map[string]any{
			"session_ttl_minutes": ttl, "two_factor_required": st.twoFA, "sso_required": st.ssoReq, "allowed_login_methods": methods,
		})
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.secBusy = false })
			return
		}
		a.cosMutateState(s, func() {
			st.secBusy = false
			if err != nil {
				st.secErr = "保存安全策略失败：" + err.Error()
				return
			}
			st.secNote = "安全策略已保存（写审计）"
		})
		a.update(func() { st.secLoaded = false; a.cosSystemLoadTab(s, "security") })
	}()
}

func (a *App) cosSystemRevokeDevice(s *cosPanel, id string) {
	st := cosSystemGetState()
	if st.devBusy != "" {
		return
	}
	cur, _ := s.client.tenantInfo()
	st.devBusy, st.devConfirm, st.devNote = "revoke:"+id, "", ""
	go func() {
		err := s.client.cosSysSend(cur, "POST", "/slack/security/devices/"+id+"/revoke", map[string]any{})
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.devBusy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.devBusy = ""
			if err != nil {
				st.devErr = "撤销会话失败：" + err.Error()
				return
			}
			st.devNote = "已撤销会话 " + id
		})
		a.update(func() { st.devLoaded = false; a.cosSystemLoadTab(s, "devices") })
	}()
}

func (a *App) cosSystemSaveRetention(s *cosPanel) {
	st := cosSystemGetState()
	if st.retBusy != "" {
		return
	}
	mode := strings.TrimSpace(st.retMode)
	if mode != "forever" && mode != "90d" && mode != "custom" {
		st.retErr, st.retNote = "保存失败：留存方式只能选择永久保留、90 天或自定义天数", ""
		return
	}
	body := map[string]any{"mode": mode}
	if mode == "custom" {
		d, err := strconv.Atoi(strings.TrimSpace(st.retDays))
		if err != nil || d < 1 || d > 3650 {
			st.retErr, st.retNote = "保存失败：自定义天数需在 1–3650 之间", ""
			return
		}
		body["days"] = d
	}
	ov := map[string]any{}
	for _, p := range cosSysCSV(strings.ReplaceAll(st.retOverrides, ";", ",")) {
		parts := strings.SplitN(p, "=", 2)
		if len(parts) != 2 {
			st.retErr, st.retNote = "保存失败：频道覆盖格式应为「频道=天数」", ""
			return
		}
		n, err := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err != nil || n < 1 || n > 3650 {
			st.retErr, st.retNote = "保存失败：频道覆盖天数需在 1–3650 之间", ""
			return
		}
		ov[cosHumanChannelCode(parts[0])] = n
	}
	body["channel_overrides"] = ov
	cur, _ := s.client.tenantInfo()
	st.retBusy, st.retErr, st.retNote = "ret-save", "", ""
	go func() {
		err := s.client.cosSysSend(cur, "PATCH", "/slack/data/retention", body)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.retBusy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.retBusy = ""
			if err != nil {
				st.retErr = "保存留存策略失败：" + err.Error()
				return
			}
			st.retNote = "留存策略已保存（写审计）"
		})
		a.update(func() { st.retLoaded = false; a.cosSystemLoadTab(s, "retention") })
	}()
}

func (a *App) cosSystemRetPreview(s *cosPanel) {
	st := cosSystemGetState()
	if st.retBusy != "" {
		return
	}
	cur, _ := s.client.tenantInfo()
	st.retBusy, st.retErr, st.retNote = "ret-preview", "", ""
	go func() {
		var out map[string]any
		err := s.client.cosPluginPostJSONFor(cur, "/slack/data/retention/preview", map[string]any{}, &out, 30*time.Second)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.retBusy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.retBusy = ""
			if err != nil {
				st.retErr = "留存预览失败：" + err.Error()
				return
			}
			st.retPreview = out
			st.retNote = fmt.Sprintf("到期预览：%s 条（只读，未删除）", cosSysCountText(out["eligible_count"]))
		})
	}()
}

func (a *App) cosSystemRetPurge(s *cosPanel) {
	st := cosSystemGetState()
	if st.retBusy != "" {
		return
	}
	if strings.TrimSpace(st.purgeInput) != "PURGE" {
		st.retErr, st.retNote = "清理失败：必须输入 PURGE 确认", ""
		return
	}
	cur, _ := s.client.tenantInfo()
	st.retBusy, st.retConfirm, st.retErr, st.retNote = "ret-purge", false, "", ""
	go func() {
		var out map[string]any
		err := s.client.cosPluginPostJSONFor(cur, "/slack/data/retention/purge", map[string]any{"confirm": "PURGE"}, &out, 60*time.Second)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.retBusy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.retBusy = ""
			if err != nil {
				st.retErr = "执行到期清理失败：" + err.Error()
				return
			}
			st.retNote = fmt.Sprintf("已清理到期消息 %s 条（事件日志保留删除标记）", cosSysCountText(out["deleted"]))
			st.purgeInput = ""
		})
		a.update(func() { st.retLoaded = false; a.cosSystemLoadTab(s, "retention") })
	}()
}

func (a *App) cosSystemCreateExport(s *cosPanel) {
	st := cosSystemGetState()
	if st.retBusy != "" {
		return
	}
	if len(strings.TrimSpace(st.expFrom)) != 10 || len(strings.TrimSpace(st.expTo)) != 10 {
		st.retErr, st.retNote = "创建导出失败：起止日期需 YYYY-MM-DD", ""
		return
	}
	cur, _ := s.client.tenantInfo()
	st.retBusy, st.retErr, st.retNote = "exp-create", "", ""
	go func() {
		var out map[string]any
		err := s.client.cosPluginPostJSONFor(cur, "/slack/data/exports", map[string]any{
			"from_date": strings.TrimSpace(st.expFrom), "to_date": strings.TrimSpace(st.expTo), "include_files": st.expFiles, "format": "zip",
		}, &out, 60*time.Second)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.retBusy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.retBusy = ""
			if err != nil {
				st.retErr = "创建导出失败：" + err.Error()
				return
			}
			st.retNote = "已创建导出任务 " + cosSysStr(out, "export")
		})
		a.update(func() { st.retLoaded = false; a.cosSystemLoadTab(s, "retention") })
	}()
}

func (a *App) cosSystemSaveDlp(s *cosPanel) {
	st := cosSystemGetState()
	if st.dlpBusy {
		return
	}
	patterns, ok := cosSysParseDlpPatterns(st.dlpPatterns)
	if !ok {
		st.dlpErr, st.dlpNote = "保存失败：命中规则只能选择身份证号、银行卡号或手机号", ""
		return
	}
	keywords := cosSysCSV(st.dlpKeywords)
	if len(keywords) > 50 {
		st.dlpErr, st.dlpNote = "保存失败：敏感关键词最多 50 个", ""
		return
	}
	cur, _ := s.client.tenantInfo()
	st.dlpBusy, st.dlpErr, st.dlpNote = true, "", ""
	go func() {
		err := s.client.cosSysSend(cur, "PATCH", "/slack/dlp/policy", map[string]any{
			"enabled": st.dlpEnabled, "patterns": patterns, "keywords": keywords,
		})
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.dlpBusy = false })
			return
		}
		a.cosMutateState(s, func() {
			st.dlpBusy = false
			if err != nil {
				st.dlpErr = "保存 DLP 策略失败：" + err.Error()
				return
			}
			st.dlpNote = "DLP 策略已保存（写审计）"
		})
		a.update(func() { st.dlpLoaded = false; a.cosSystemLoadTab(s, "dlp") })
	}()
}

func (a *App) cosSystemDlpScan(s *cosPanel) {
	st := cosSystemGetState()
	if st.dlpBusy {
		return
	}
	cur, _ := s.client.tenantInfo()
	if strings.TrimSpace(st.dlpScanText) == "" {
		st.dlpErr, st.dlpNote = "测试失败：请输入文本", ""
		return
	}
	st.dlpBusy, st.dlpErr, st.dlpScanOut = true, "", ""
	go func() {
		var out map[string]any
		err := s.client.cosPluginPostJSONFor(cur, "/slack/dlp/scan", map[string]any{"text": st.dlpScanText}, &out, 30*time.Second)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.dlpBusy = false })
			return
		}
		a.cosMutateState(s, func() {
			st.dlpBusy = false
			if err != nil {
				st.dlpErr = "测试失败：" + err.Error()
				return
			}
			block := cosSysStr(out, "would_block") == "true"
			enabled := cosSysStr(out, "enabled") == "true"
			labels := cosSysDlpLabelsText(out["labels"])
			if block {
				st.dlpScanOut = "会被拦截 · 命中：" + labels
			} else if enabled {
				st.dlpScanOut = "不会拦截（未命中规则）"
			} else {
				st.dlpScanOut = "当前 DLP 未启用（不会拦截）"
			}
		})
	}()
}

func (a *App) cosSystemContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosSystemGetState()
	cur, _ := s.client.tenantInfo()
	if st.tenant != cur {
		st.tab = "security"
	}
	st.tenant = cur
	if !cosRoleCanManageConsole(s) {
		ui.Column(c).Padding(12).Children(func() {
			cosEmptyLine(c, p, "系统与安全仅所有者/运营可用（查看审计日志、设备会话和修改策略都需要所有者或运营权限）。")
		})
		return
	}
	a.cosSystemLoadTab(s, st.tab)
	ui.Column(c.Key("cos-system")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "系统与安全 · 安全策略/审计 · 设备 · 留存导出 · 数据防泄漏（仅所有者/运营）").
				FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
		})
		ui.Column(c).FillWidth().Shrink(0).Margin(0, 12, 4, 6).Children(func() {
			cosOrcaSegTabs(c, s, p, "sys", []cosIATab{
				{"security", "安全与审计"}, {"devices", "设备会话"}, {"retention", "留存与导出"}, {"dlp", "数据防泄漏"},
			}, st.tab, func(id string) { st.tab = id })
		})
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				switch st.tab {
				case "security":
					a.cosSystemSecurityTab(c, s, p, st)
				case "devices":
					a.cosSystemDevicesTab(c, s, p, st)
				case "retention":
					a.cosSystemRetentionTab(c, s, p, st)
				case "dlp":
					a.cosSystemDlpTab(c, s, p, st)
				}
			})
		})
	})
}

// cosSysAuditSig 审计筛选签名（类型/操作人/起止）；变化→重拉。
func cosSysAuditSig(st *cosSystemState) string {
	return strings.TrimSpace(st.auditType) + "|" + strings.TrimSpace(st.auditActor) +
		"|" + strings.TrimSpace(st.auditFrom) + "|" + strings.TrimSpace(st.auditTo)
}

// cosSystemAuditReload 筛选变化后重拉审计日志（安全策略不重拉）。
func (a *App) cosSystemAuditReload(s *cosPanel) {
	st := cosSystemGetState()
	st.secLoaded, st.secAudit, st.auditCursor, st.auditMore = false, nil, "", false
	a.cosSystemLoadTab(s, "security")
}

// cosSystemAuditMore 加载更多（cursor 续拉追加）。
func (a *App) cosSystemAuditMore(s *cosPanel) {
	st := cosSystemGetState()
	if st.secBusy || !st.auditMore {
		return
	}
	cur, _ := s.client.tenantInfo()
	st.secBusy = true
	go func() {
		ar, err := s.client.cosSysAuditLogFor(cur, st.auditType, st.auditActor, st.auditFrom, st.auditTo, st.auditCursor)
		a.cosMutateState(s, func() {
			st.secBusy = false
			if err != nil {
				st.secErr = err.Error()
				return
			}
			st.secAudit = append(st.secAudit, ar.Items...)
			st.auditCursor, st.auditMore = "", false
			if ar.NextCursor != nil && *ar.NextCursor != "" {
				st.auditCursor, st.auditMore = *ar.NextCursor, true
			}
		})
	}()
}

func (a *App) cosSystemSecurityTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosSystemState) {
	if st.secErr != "" {
		cosHumanErrorBlock(c, p, "sys-sec-err", st.secErr)
	}
	if st.secNote != "" && st.secErr == "" {
		ui.Text(c, st.secNote).FontSize(textXs).TextColor(cosIndGreen(p)).Wrap()
	}
	ui.Text(c, "安全策略（保存后写入审计记录）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(2, 0, 4, 0)
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		ui.TextInput(c.Key(s.key("sys-ttl")), &st.ttl).Width(120).Placeholder("会话时长（分钟 60–525600）")
		ui.TextInput(c.Key(s.key("sys-methods")), &st.methods).Grow(1).MinWidth(0).Placeholder("登录方式（逗号分隔：密码登录、平台账号登录、单点登录）")
		ui.PopoverMenuButton(c, "双重认证强制："+cosHumanBool(st.twoFA), func(m *ui.Menu) {
			if m.Item("是（要求所有成员绑定双重认证）").Checked(st.twoFA).Chosen() {
				st.twoFA = true
				st.secConfirm = false
			}
			if m.Item("否（不强制）").Checked(!st.twoFA).Chosen() {
				st.twoFA = false
				st.secConfirm = false
			}
		})
		ui.PopoverMenuButton(c, "单点登录强制："+cosHumanBool(st.ssoReq), func(m *ui.Menu) {
			if m.Item("是（要求所有成员使用单点登录）").Checked(st.ssoReq).Chosen() {
				st.ssoReq = true
				st.secConfirm = false
			}
			if m.Item("否（不强制）").Checked(!st.ssoReq).Chosen() {
				st.ssoReq = false
				st.secConfirm = false
			}
		})
	})
	ui.Text(c, "提示：开启双重认证强制前请确认自己已绑定；开启单点登录强制或仅允许单点登录前，需先完成 OIDC 配置，否则保存会被拒绝并显示原因。").
		FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		ui.Box(c).Grow(1)
		if st.secBusy {
			ui.Text(c, "保存中…").FontSize(textXs).TextColor(p.MutedForeground)
		} else if st.secConfirm {
			ui.Text(c, "确认保存安全策略？").FontSize(textXs).TextColor(cvIndAmber(p)).Shrink(0)
			ui.Button(c, "取消").Key(s.key("sys-sec-cancel")).Shrink(0).OnClick(func() { st.secConfirm = false })
			ui.Button(c, "确认保存").Key(s.key("sys-sec-ok")).Shrink(0).OnClick(func() { a.cosSystemSaveSecurity(s) })
		} else {
			ui.Button(c, "保存安全策略").Key(s.key("sys-sec-save")).Shrink(0).OnClick(func() { st.secConfirm = true; st.secErr, st.secNote = "", "" })
		}
	})
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(12, 0, 0, 0).Children(func() {
		ui.Text(c, fmt.Sprintf("最近审计日志（%d 条）", len(st.secAudit))).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1)
		ui.Button(c, "刷新").Key(s.key("sys-sec-refresh")).Shrink(0).OnClick(func() { st.secLoaded = false })
	})
	// 审计筛选（后端真参数：类型/操作人/起止时间；点应用重拉）
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(2, 0, 4, 0).Children(func() {
		ui.Box(c).Width(120).Shrink(0).Children(func() {
			ui.TextInput(c.Key(s.key("sys-audit-type")), &st.auditType).Placeholder("类型（如 审批）")
		})
		ui.Box(c).Width(120).Shrink(0).Children(func() {
			ui.TextInput(c.Key(s.key("sys-audit-actor")), &st.auditActor).Placeholder("操作人")
		})
		ui.Box(c).Width(128).Shrink(0).Children(func() {
			ui.TextInput(c.Key(s.key("sys-audit-from")), &st.auditFrom).Placeholder("起 如 2026-12-29")
		})
		ui.Box(c).Width(128).Shrink(0).Children(func() {
			ui.TextInput(c.Key(s.key("sys-audit-to")), &st.auditTo).Placeholder("止 如 2026-12-29")
		})
		ui.Button(c, "应用").Key(s.key("sys-audit-apply")).Shrink(0).OnClick(func() { a.cosSystemAuditReload(s) })
		if cosSysAuditSig(st) != "|||" {
			cb := ui.ButtonBase(c.Key(s.key("sys-audit-clear"))).Shrink(0).Label("清空筛选")
			cb.Children(func() { ui.Text(c, "清空筛选").FontSize(textXs).TextColor(p.Primary).MaxLines(1) })
			if cb.Clicked() {
				st.auditType, st.auditActor, st.auditFrom, st.auditTo = "", "", "", ""
				a.cosSystemAuditReload(s)
			}
		}
	})
	if df, dt := strings.TrimSpace(st.auditFrom), strings.TrimSpace(st.auditTo); df != "" && !cosDateIsValid(df) || dt != "" && !cosDateIsValid(dt) {
		ui.Text(c, "时间样式请照 2026-12-29 填（样式不对不会生效）").FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0)
	}
	for _, it := range st.secAudit {
		parts := []string{cosHumanTimeOrText(it.CreatedAt), cosSysAuditOpLabel(it.Op), "操作人 " + cosSysAuditActorLabel(it.Actor), "对象 " + cosSysAuditEntityLabel(it.Entity)}
		if id := strings.TrimSpace(it.EntityID); id != "" {
			parts = append(parts, "编号 "+id)
		}
		if src := cosSysAuditSourceLabel(it.Source); src != "" && src != "—" {
			parts = append(parts, "来源 "+src)
		}
		ui.Text(c, "· "+strings.Join(parts, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		if len(it.Detail) > 0 {
			raw := cosHumanJSON(it.Detail)
			summary, fold := cosHumanDetailSummary(raw)
			if summary != "" {
				ui.Text(c, "  变更："+summary).FontSize(textXs).TextColor(p.Foreground).Margin(1, 0, 0, 0).Wrap()
			}
			if fold || summary != raw {
				cosHumanTechFold(c, p, "sys-audit-detail-"+cosHumanKeyHash(it.ID+raw), raw)
			}
		}
	}
	// 加载更多（cursor 续拉）
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		if st.secBusy {
			ui.Text(c, "加载中…").FontSize(textXs).TextColor(p.MutedForeground)
		} else if st.auditMore {
			mb := ui.ButtonBase(c.Key(s.key("sys-audit-more"))).Shrink(0).Label("加载更多")
			mb.Children(func() { ui.Text(c, "加载更多").FontSize(textXs).TextColor(p.Primary).MaxLines(1) })
			if mb.Clicked() {
				a.cosSystemAuditMore(s)
			}
		} else if len(st.secAudit) > 0 {
			ui.Text(c, "已加载全部审计记录").FontSize(textXs).TextColor(p.MutedForeground)
		}
	})
	if len(st.secPolicy) > 0 || len(st.secAudit) > 0 {
		tech := map[string]any{"policy": st.secPolicy, "audit": st.secAudit}
		cosHumanTechFold(c, p, "sys-security", cosHumanJSON(tech))
	}
}

func (a *App) cosSystemDevicesTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosSystemState) {
	if st.devErr != "" {
		cosHumanErrorBlock(c, p, "sys-dev-err", st.devErr)
	}
	if st.devNote != "" && st.devErr == "" {
		ui.Text(c, st.devNote).FontSize(textXs).TextColor(cosIndGreen(p)).Wrap()
	}
	ui.Text(c, fmt.Sprintf("设备会话（%d 条；仅所有者/运营）", len(st.devices))).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
	for _, d := range st.devices {
		ui.Column(c.Key("sys-dev-"+d.ID)).FillWidth().Padding(8).Margin(0, 0, 5, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				role := cosHumanRole(d.Role)
				if role == "" {
					role = "成员"
				}
				ui.Text(c, orDash(d.Email)+" · "+role).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).Wrap()
				g2Badge(c, cosSysSessionStatusLabel(d.Status), p.MutedForeground, ui.Color{}, p.Border)
			})
			ui.Text(c, fmt.Sprintf("会话 %s · 登录方式 %s · IP %s · 创建 %s · 到期 %s",
				orDash(d.ID), cosHumanLoginMethodLabel(d.Method), orDash(d.IP), cosHumanTimeOrText(d.CreatedAt), cosHumanTimeOrText(d.ExpiresAt))).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			if d.Status == "active" {
				if st.devConfirm == d.ID {
					ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Text(c, "确认撤销该会话？该设备将立即失效。").FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).Wrap()
						ui.Button(c, "取消").Key(s.key("sys-dev-cancel-" + d.ID)).Shrink(0).OnClick(func() { st.devConfirm = "" })
						ui.Button(c, "确认撤销").Key(s.key("sys-dev-ok-" + d.ID)).Shrink(0).OnClick(func() { a.cosSystemRevokeDevice(s, d.ID) })
					})
				} else {
					ui.Row(c).FillWidth().Margin(4, 0, 0, 0).Children(func() {
						ui.Box(c).Grow(1)
						if st.devBusy == "revoke:"+d.ID {
							ui.Text(c, "撤销中…").FontSize(textXs).TextColor(p.MutedForeground)
						} else {
							ui.Button(c, "撤销会话").Key(s.key("sys-dev-revoke-" + d.ID)).Shrink(0).OnClick(func() { st.devConfirm = d.ID; st.devErr, st.devNote = "", "" })
						}
					})
				}
			}
		})
	}
	if len(st.devices) == 0 && st.devLoaded {
		ui.Text(c, "暂无会话记录。").FontSize(textXs).TextColor(p.MutedForeground)
	}
	if len(st.devices) > 0 {
		cosHumanTechFold(c, p, "sys-devices", cosHumanJSON(st.devices))
	}
}

func (a *App) cosSystemRetentionTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosSystemState) {
	if st.retErr != "" {
		cosHumanErrorBlock(c, p, "sys-ret-err", st.retErr)
	}
	if st.retNote != "" && st.retErr == "" {
		ui.Text(c, st.retNote).FontSize(textXs).TextColor(cosIndGreen(p)).Wrap()
	}
	ui.Text(c, "留存策略（只影响会话消息；事件日志永不删除）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(2, 0, 4, 0)
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		ui.PopoverMenuButton(c, "留存方式："+cosSysRetentionModeLabel(st.retMode), func(m *ui.Menu) {
			for _, md := range []string{"forever", "90d", "custom"} {
				if m.Item(cosSysRetentionModeLabel(md)).Checked(st.retMode == md).Chosen() {
					st.retMode = md
					st.retConfirm = false
				}
			}
		})
		ui.TextInput(c.Key(s.key("sys-ret-days")), &st.retDays).Width(110).Placeholder("保留天数（自定义 1–3650）")
		ui.TextInput(c.Key(s.key("sys-ret-ov")), &st.retOverrides).Grow(1).MinWidth(0).Placeholder("频道覆盖（如：企业微信=10, 微信=30）")
		ui.Button(c, "保存策略").Key(s.key("sys-ret-save")).Shrink(0).OnClick(func() { a.cosSystemSaveRetention(s) })
	})
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		if st.retBusy == "ret-preview" {
			ui.Text(c, "预览中…").FontSize(textXs).TextColor(p.MutedForeground)
		} else {
			ui.Button(c, "只读预览到期").Key(s.key("sys-ret-preview")).Shrink(0).OnClick(func() { a.cosSystemRetPreview(s) })
		}
		if st.retPreview != nil {
			ui.Text(c, fmt.Sprintf("到期预览：消息 %s 条 · 文件 %s 个 · 按渠道：%s",
				cosSysCountText(st.retPreview["eligible_count"]), cosSysCountText(st.retPreview["eligible_files"]), cosSysByChannelText(st.retPreview["by_channel"]))).
				FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
			cosHumanTechFold(c, p, "sys-ret-preview", cosHumanJSON(st.retPreview))
		}
	})
	ui.Text(c, "危险操作：执行到期清理会删除到期的会话消息（含文件链接），事件日志保留删除标记；需输入 PURGE 二次确认。").
		FontSize(textXs).TextColor(cvIndAmber(p)).Margin(8, 0, 4, 0).Wrap()
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		ui.TextInput(c.Key(s.key("sys-ret-purge-input")), &st.purgeInput).Width(120).Placeholder("输入 PURGE")
		if st.retBusy == "ret-purge" {
			ui.Text(c, "清理中…").FontSize(textXs).TextColor(p.MutedForeground)
		} else {
			ui.Button(c, "执行到期清理").Key(s.key("sys-ret-purge")).Shrink(0).OnClick(func() {
				if strings.TrimSpace(st.purgeInput) != "PURGE" {
					st.retErr, st.retNote = "清理失败：必须输入 PURGE 确认", ""
					return
				}
				st.retConfirm = true
				st.retErr, st.retNote = "", ""
			})
		}
		if st.retConfirm {
			ui.Text(c, "确认清理？不可恢复（仅删到期消息，事件日志保留）。").FontSize(textXs).TextColor(p.Destructive).Grow(1).Wrap()
			ui.Button(c, "取消").Key(s.key("sys-ret-purge-cancel")).Shrink(0).OnClick(func() { st.retConfirm = false })
			ui.Button(c, "确认清理").Key(s.key("sys-ret-purge-ok")).Shrink(0).OnClick(func() { a.cosSystemRetPurge(s) })
		}
	})
	ui.Text(c, "数据导出（完成后可下载压缩包）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(12, 0, 4, 0)
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		ui.TextInput(c.Key(s.key("sys-exp-from")), &st.expFrom).Width(120).Placeholder("开始日期 YYYY-MM-DD")
		ui.TextInput(c.Key(s.key("sys-exp-to")), &st.expTo).Width(120).Placeholder("结束日期 YYYY-MM-DD")
		ui.PopoverMenuButton(c, "含文件："+cosHumanBool(st.expFiles), func(m *ui.Menu) {
			if m.Item("不包含文件").Checked(!st.expFiles).Chosen() {
				st.expFiles = false
			}
			if m.Item("包含文件").Checked(st.expFiles).Chosen() {
				st.expFiles = true
			}
		})
		if st.retBusy == "exp-create" {
			ui.Text(c, "创建中…").FontSize(textXs).TextColor(p.MutedForeground)
		} else {
			ui.Button(c, "创建导出任务").Key(s.key("sys-exp-create")).Shrink(0).OnClick(func() { a.cosSystemCreateExport(s) })
		}
	})
	for _, ex := range st.retExports {
		parts := []string{ex.ID, ex.FromDate + " ~ " + ex.ToDate, "格式 " + cosSysExportFormatLabel(ex.Format), "状态 " + cosSysExportStatusLabel(ex.Status)}
		if ex.Error != "" {
			parts = append(parts, "错误："+cosHumanErrorText(ex.Error))
		}
		if len(ex.Summary) > 0 {
			parts = append(parts, "摘要："+cosHumanMapText(ex.Summary))
		}
		line := strings.Join(parts, " · ")
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(2, 0, 0, 0).Children(func() {
			ui.Text(c, "· "+line).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
			if ex.Status == "done" {
				ui.Button(c, "下载压缩包").Key(s.key("sys-exp-dl-" + ex.ID)).Shrink(0).OnClick(func() {
					cur, _ := s.client.tenantInfo()
					openExternalWeb(cosExportDownloadURL(cosBaseURL(), cur, ex.ID))
				})
			}
		})
	}
	if len(st.retExports) > 0 {
		cosHumanTechFold(c, p, "sys-exports", cosHumanJSON(st.retExports))
	}
}

func (a *App) cosSystemDlpTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosSystemState) {
	if st.dlpErr != "" {
		cosHumanErrorBlock(c, p, "sys-dlp-err", st.dlpErr)
	}
	if st.dlpNote != "" && st.dlpErr == "" {
		ui.Text(c, st.dlpNote).FontSize(textXs).TextColor(cosIndGreen(p)).Wrap()
	}
	ui.Text(c, "数据防泄漏（命中规则拒绝发送并写审计，只记命中类型不记原文）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(2, 0, 4, 0)
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		ui.PopoverMenuButton(c, "已启用："+cosHumanBool(st.dlpEnabled), func(m *ui.Menu) {
			if m.Item("是").Checked(st.dlpEnabled).Chosen() {
				st.dlpEnabled = true
			}
			if m.Item("否").Checked(!st.dlpEnabled).Chosen() {
				st.dlpEnabled = false
			}
		})
		ui.TextInput(c.Key(s.key("sys-dlp-pat")), &st.dlpPatterns).Grow(1).MinWidth(0).Placeholder("命中规则（逗号分隔：身份证号、银行卡号、手机号）")
		ui.TextInput(c.Key(s.key("sys-dlp-kw")), &st.dlpKeywords).Grow(1).MinWidth(0).Placeholder("敏感关键词（逗号分隔，可空）")
		if st.dlpBusy {
			ui.Text(c, "处理中…").FontSize(textXs).TextColor(p.MutedForeground)
		} else {
			ui.Button(c, "保存 DLP 策略").Key(s.key("sys-dlp-save")).Shrink(0).OnClick(func() { a.cosSystemSaveDlp(s) })
		}
	})
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		ui.TextInput(c.Key(s.key("sys-dlp-scan-text")), &st.dlpScanText).Grow(1).MinWidth(0).Placeholder("干跑测试文本（不发送、不落库）")
		ui.Button(c, "测试是否拦截").Key(s.key("sys-dlp-scan")).Shrink(0).OnClick(func() { a.cosSystemDlpScan(s) })
	})
	if st.dlpScanOut != "" {
		ui.Text(c, "测试结果："+st.dlpScanOut).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
	}
	ui.Text(c, fmt.Sprintf("最近拦截记录（%d 条）", len(st.dlpEvents))).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(10, 0, 4, 0)
	for _, ev := range st.dlpEvents {
		labels := make([]string, 0, len(ev.Labels))
		for _, l := range ev.Labels {
			labels = append(labels, cosHumanDlpPatternLabel(l))
		}
		labelText := strings.Join(labels, "、")
		if labelText == "" {
			labelText = "—"
		}
		ui.Text(c, fmt.Sprintf("· %s · %s · 命中：%s · 发送人 %s", orDash(cosHumanChannelLabel(ev.Channel)), cosHumanTimeOrText(ev.CreatedAt), labelText, orDash(ev.Sender))).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	if len(st.dlpEvents) > 0 {
		cosHumanTechFold(c, p, "sys-dlp-events", cosHumanJSON(st.dlpEvents))
	}
}

// cosExportDownloadURL 拼导出 zip 下载地址（Web 同源可直接带会话 cookie；桌面端由系统浏览器打开）。
func cosExportDownloadURL(base, tenant, exportID string) string {
	return strings.TrimRight(base, "/") + "/v1/tenants/" + tenant + "/slack/data/exports/" + exportID + "/download"
}
