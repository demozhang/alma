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
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecSystem = "system-security"

type cosSysAuditItem struct {
	ID        string `json:"id"`
	CreatedAt string `json:"created_at"`
	Actor     string `json:"actor"`
	Source    string `json:"source"`
	Entity    string `json:"entity"`
	EntityID  string `json:"entity_id"`
	Op        string `json:"op"`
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
		go func() {
			var pr struct {
				Policy map[string]any `json:"policy"`
			}
			e1 := s.client.cosSysGetJSON(cur, "/slack/security/policy", &pr)
			var ar struct {
				Items []cosSysAuditItem `json:"items"`
			}
			e2 := s.client.cosSysGetJSON(cur, "/slack/security/audit-log?limit=50", &ar)
			err := e1
			if err == nil {
				err = e2
			}
			a.cosMutateState(s, func() {
				st.secBusy = false
				st.secLoaded = true
				if err != nil {
					st.secErr = err.Error()
					return
				}
				st.secErr, st.secPolicy, st.secAudit = "", pr.Policy, ar.Items
				if st.ttl == "" {
					st.ttl = orDash(cosSysStr(pr.Policy, "session_ttl_minutes"))
					if st.ttl == "—" {
						st.ttl = "720"
					}
					st.methods = cosSysPolicyMethods(pr.Policy)
					if st.methods == "" {
						st.methods = "password, platform, sso"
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
							parts = append(parts, fmt.Sprintf("%s=%s", k, cosSysStr(ov, k)))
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
							parts = append(parts, fmt.Sprint(v))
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
		st.secErr, st.secNote = "保存失败：session_ttl_minutes 需为 60..525600 整数", ""
		return
	}
	methods := cosSysCSV(st.methods)
	if len(methods) == 0 {
		st.secErr, st.secNote = "保存失败：allowed_login_methods 至少保留一种", ""
		return
	}
	for _, m := range methods {
		if m != "password" && m != "platform" && m != "sso" {
			st.secErr, st.secNote = "保存失败：登录方式只能是 password/platform/sso", ""
			return
		}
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
		st.retErr, st.retNote = "保存失败：mode 只能是 forever/90d/custom", ""
		return
	}
	body := map[string]any{"mode": mode}
	if mode == "custom" {
		d, err := strconv.Atoi(strings.TrimSpace(st.retDays))
		if err != nil || d < 1 || d > 3650 {
			st.retErr, st.retNote = "保存失败：custom 天数需 1..3650", ""
			return
		}
		body["days"] = d
	}
	ov := map[string]any{}
	for _, p := range cosSysCSV(strings.ReplaceAll(st.retOverrides, ";", ",")) {
		parts := strings.SplitN(p, "=", 2)
		if len(parts) != 2 {
			st.retErr, st.retNote = "保存失败：频道覆盖格式 ch=天数", ""
			return
		}
		n, err := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err != nil || n < 1 || n > 3650 {
			st.retErr, st.retNote = "保存失败：频道覆盖天数需 1..3650", ""
			return
		}
		ov[strings.TrimSpace(parts[0])] = n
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
			st.retNote = fmt.Sprintf("到期预览：%v 条（只读，未删除）", out["eligible_count"])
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
			st.retNote = fmt.Sprintf("已清理到期消息 %v 条（EventLog tombstone 保留）", out["deleted"])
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
	patterns := cosSysCSV(st.dlpPatterns)
	for _, p := range patterns {
		if p != "cn_id" && p != "bank_card" && p != "phone" {
			st.dlpErr, st.dlpNote = "保存失败：pattern 只能是 cn_id/bank_card/phone", ""
			return
		}
	}
	keywords := cosSysCSV(st.dlpKeywords)
	if len(keywords) > 50 {
		st.dlpErr, st.dlpNote = "保存失败：keywords 最多 50 个", ""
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
			labels := cosSysStr(out, "labels")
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
			cosEmptyLine(c, p, "系统与安全仅 owner/ops 可用（审计日志/设备/策略写均需 owner/ops）。")
		})
		return
	}
	a.cosSystemLoadTab(s, st.tab)
	ui.Column(c.Key("cos-system")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "系统与安全 · 安全策略/审计 · 设备 · 留存导出 · DLP（owner/ops）").
				FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
		})
		ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Margin(0, 12, 2, 6).Children(func() {
			for _, tb := range []struct{ id, label string }{{"security", "安全与审计"}, {"devices", "设备会话"}, {"retention", "留存与导出"}, {"dlp", "DLP 防泄漏"}} {
				active := st.tab == tb.id
				b := ui.ButtonBase(c.Key(s.key("sys-tab-"+tb.id))).Shrink(0).Radius(999).Padding(3.25, 9.75).AlignItems(ui.Center).Label(tb.label)
				if active {
					b.Background(p.Primary.Alpha(0.12))
				}
				b.Children(func() {
					ink := p.MutedForeground
					if active {
						ink = p.Primary
					}
					ui.Text(c, tb.label).FontSize(textXs).TextColor(ink).MaxLines(1)
				})
				if b.Clicked() {
					st.tab = tb.id
				}
			}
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

func (a *App) cosSystemSecurityTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosSystemState) {
	if st.secErr != "" {
		ui.Text(c, st.secErr).FontSize(textXs).TextColor(p.Destructive).Wrap()
	}
	if st.secNote != "" && st.secErr == "" {
		ui.Text(c, st.secNote).FontSize(textXs).TextColor(cosIndGreen(p)).Wrap()
	}
	ui.Text(c, "安全策略（PATCH /slack/security/policy；保存写审计）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(2, 0, 4, 0)
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		ui.TextInput(c.Key(s.key("sys-ttl")), &st.ttl).Width(120).Placeholder("会话分钟 60..525600")
		ui.TextInput(c.Key(s.key("sys-methods")), &st.methods).Grow(1).MinWidth(0).Placeholder("allowed_login_methods（逗号：password, platform, sso）")
		ui.PopoverMenuButton(c, func() string {
			if st.twoFA {
				return "2FA 强制=true"
			}
			return "2FA 强制=false"
		}(), func(m *ui.Menu) {
			if m.Item("2FA 强制=true").Checked(st.twoFA).Chosen() {
				st.twoFA = true
				st.secConfirm = false
			}
			if m.Item("2FA 强制=false").Checked(!st.twoFA).Chosen() {
				st.twoFA = false
				st.secConfirm = false
			}
		})
		ui.PopoverMenuButton(c, func() string {
			if st.ssoReq {
				return "强制 SSO=true"
			}
			return "强制 SSO=false"
		}(), func(m *ui.Menu) {
			if m.Item("强制 SSO=true").Checked(st.ssoReq).Chosen() {
				st.ssoReq = true
				st.secConfirm = false
			}
			if m.Item("强制 SSO=false").Checked(!st.ssoReq).Chosen() {
				st.ssoReq = false
				st.secConfirm = false
			}
		})
	})
	ui.Text(c, "提示：开启 2FA 强制前请确认自己已绑定；开启强制 SSO/只允许 sso 需先完成 OIDC 配置，否则会被服务端 409/422 拒绝（detail 会展示在下方）。").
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
	for i, it := range st.secAudit {
		if i >= 50 {
			break
		}
		ui.Text(c, fmt.Sprintf("%s · %s · %s · %s/%s · %s", cosalertsTime(it.CreatedAt), it.Op, orDash(it.Actor), orDash(it.Entity), orDash(it.EntityID), orDash(it.Source))).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
}

func (a *App) cosSystemDevicesTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosSystemState) {
	if st.devErr != "" {
		ui.Text(c, st.devErr).FontSize(textXs).TextColor(p.Destructive).Wrap()
	}
	if st.devNote != "" && st.devErr == "" {
		ui.Text(c, st.devNote).FontSize(textXs).TextColor(cosIndGreen(p)).Wrap()
	}
	ui.Text(c, fmt.Sprintf("设备会话（%d 条；owner/ops）", len(st.devices))).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
	for _, d := range st.devices {
		ui.Column(c.Key("sys-dev-"+d.ID)).FillWidth().Padding(8).Margin(0, 0, 5, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, orDash(d.Email)+" · "+orDash(d.Role)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).Wrap()
				g2Badge(c, orDash(d.Status), p.MutedForeground, ui.Color{}, p.Border)
			})
			ui.Text(c, fmt.Sprintf("session=%s · method=%s · ip=%s · created=%s · expires=%s", d.ID, orDash(d.Method), orDash(d.IP), cosalertsTime(d.CreatedAt), orDash(d.ExpiresAt))).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			if d.UserAgent != "" {
				ui.Text(c, d.UserAgent).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(2).Wrap()
			}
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
}

func (a *App) cosSystemRetentionTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosSystemState) {
	if st.retErr != "" {
		ui.Text(c, st.retErr).FontSize(textXs).TextColor(p.Destructive).Wrap()
	}
	if st.retNote != "" && st.retErr == "" {
		ui.Text(c, st.retNote).FontSize(textXs).TextColor(cosIndGreen(p)).Wrap()
	}
	ui.Text(c, "留存策略（PATCH /slack/data/retention；只影响 channel_messages；EventLog 永不删）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(2, 0, 4, 0)
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		ui.PopoverMenuButton(c, "mode："+st.retMode, func(m *ui.Menu) {
			for _, md := range []string{"forever", "90d", "custom"} {
				if m.Item(md).Checked(st.retMode == md).Chosen() {
					st.retMode = md
					st.retConfirm = false
				}
			}
		})
		ui.TextInput(c.Key(s.key("sys-ret-days")), &st.retDays).Width(100).Placeholder("days（custom 1..3650）")
		ui.TextInput(c.Key(s.key("sys-ret-ov")), &st.retOverrides).Grow(1).MinWidth(0).Placeholder("频道覆盖：wecom=10, wechat=30")
		ui.Button(c, "保存策略").Key(s.key("sys-ret-save")).Shrink(0).OnClick(func() { a.cosSystemSaveRetention(s) })
	})
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		if st.retBusy == "ret-preview" {
			ui.Text(c, "预览中…").FontSize(textXs).TextColor(p.MutedForeground)
		} else {
			ui.Button(c, "只读预览到期").Key(s.key("sys-ret-preview")).Shrink(0).OnClick(func() { a.cosSystemRetPreview(s) })
		}
		if st.retPreview != nil {
			ui.Text(c, fmt.Sprintf("预览：eligible=%v · files=%v · by_channel=%s", st.retPreview["eligible_count"], st.retPreview["eligible_files"], cosWLCompact(st.retPreview["by_channel"]))).
				FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
		}
	})
	ui.Text(c, "危险操作：执行到期清理会删除到期 ChannelMessage（含文件链接），EventLog tombstone 保留；需输入 PURGE 二次确认。").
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
			ui.Text(c, "确认清理？不可恢复（仅删到期消息，EventLog 保留）。").FontSize(textXs).TextColor(p.Destructive).Grow(1).Wrap()
			ui.Button(c, "取消").Key(s.key("sys-ret-purge-cancel")).Shrink(0).OnClick(func() { st.retConfirm = false })
			ui.Button(c, "确认清理").Key(s.key("sys-ret-purge-ok")).Shrink(0).OnClick(func() { a.cosSystemRetPurge(s) })
		}
	})
	ui.Text(c, "数据导出（GET/POST /slack/data/exports；zip 下载请在后续原生下载/接口获取）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(12, 0, 4, 0)
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		ui.TextInput(c.Key(s.key("sys-exp-from")), &st.expFrom).Width(110).Placeholder("from YYYY-MM-DD")
		ui.TextInput(c.Key(s.key("sys-exp-to")), &st.expTo).Width(110).Placeholder("to YYYY-MM-DD")
		ui.PopoverMenuButton(c, func() string {
			if st.expFiles {
				return "include_files=true"
			}
			return "include_files=false"
		}(), func(m *ui.Menu) {
			if m.Item("include_files=false").Checked(!st.expFiles).Chosen() {
				st.expFiles = false
			}
			if m.Item("include_files=true").Checked(st.expFiles).Chosen() {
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
		line := fmt.Sprintf("%s · %s ~ %s · %s · %s", ex.ID, ex.FromDate, ex.ToDate, ex.Format, ex.Status)
		if ex.Error != "" {
			line += " · " + ex.Error
		}
		if len(ex.Summary) > 0 {
			line += " · " + cosWLCompact(ex.Summary)
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(2, 0, 0, 0).Children(func() {
			ui.Text(c, "· "+line).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
			if ex.Status == "done" {
				ui.Button(c, "下载 zip").Key(s.key("sys-exp-dl-" + ex.ID)).Shrink(0).OnClick(func() {
					cur, _ := s.client.tenantInfo()
					openExternalWeb(cosExportDownloadURL(cosBaseURL(), cur, ex.ID))
				})
			}
		})
	}
}

func (a *App) cosSystemDlpTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosSystemState) {
	if st.dlpErr != "" {
		ui.Text(c, st.dlpErr).FontSize(textXs).TextColor(p.Destructive).Wrap()
	}
	if st.dlpNote != "" && st.dlpErr == "" {
		ui.Text(c, st.dlpNote).FontSize(textXs).TextColor(cosIndGreen(p)).Wrap()
	}
	ui.Text(c, "DLP 防泄漏（命中规则拒绝发送并写审计，只记命中类型不记原文）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(2, 0, 4, 0)
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		ui.PopoverMenuButton(c, func() string {
			if st.dlpEnabled {
				return "启用=true"
			}
			return "启用=false"
		}(), func(m *ui.Menu) {
			if m.Item("启用=true").Checked(st.dlpEnabled).Chosen() {
				st.dlpEnabled = true
			}
			if m.Item("启用=false").Checked(!st.dlpEnabled).Chosen() {
				st.dlpEnabled = false
			}
		})
		ui.TextInput(c.Key(s.key("sys-dlp-pat")), &st.dlpPatterns).Grow(1).MinWidth(0).Placeholder("patterns（逗号：cn_id, bank_card, phone）")
		ui.TextInput(c.Key(s.key("sys-dlp-kw")), &st.dlpKeywords).Grow(1).MinWidth(0).Placeholder("keywords（逗号分隔，可空）")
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
		ui.Text(c, fmt.Sprintf("· %s · %s · 命中：%s · 发送人 %s", orDash(ev.Channel), cosalertsTime(ev.CreatedAt), strings.Join(ev.Labels, "、"), orDash(ev.Sender))).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
}

// cosExportDownloadURL 拼导出 zip 下载地址（Web 同源可直接带会话 cookie；桌面端由系统浏览器打开）。
func cosExportDownloadURL(base, tenant, exportID string) string {
	return strings.TrimRight(base, "/") + "/v1/tenants/" + tenant + "/slack/data/exports/" + exportID + "/download"
}
