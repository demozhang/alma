package app

// 全界面用户文案中文化（2026-12-29 第一批）：集中把技术错误、RFC7807 code、
// 英文枚举/字段名与裸 JSON 翻译成用户看得懂的中文；原始错误/JSON 只进默认收起的
// 「技术详情」折叠区或保留在状态里，不再直接铺在主文案上。

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosHumanFallback = "操作未完成，请稍后重试或联系管理员"

var cosHumanHTTPStatusRe = regexp.MustCompile("(?i)HTTP\\s*(\\d{3})")
var cosHumanAllowedUpperRe = regexp.MustCompile(`\b(?:TOTP|SSO|OIDC|SAML|SCIM|DLP|AI|LLM|API|JSON|CSV|ID|URL|ZIP|PEM|PURGE|YYYY)\b`)
var cosHumanHTTPCodeRe = regexp.MustCompile("(?i)HTTP\\s*\\d{3}\\s+([A-Z][A-Z0-9_]+)")
var cosHumanUpperTokenRe = regexp.MustCompile("[A-Z][A-Z0-9_]{2,}")
var cosHumanSnakeTokenRe = regexp.MustCompile("[a-z][a-z0-9_]{2,}")

// cosHumanCodeDict 常见业务/治理 code 的中文说明（RFC7807 code 与工作账本关单闸 code 共用）。
var cosHumanCodeDict = map[string]string{
	"result_missing":               "还没有提交处理结果",
	"acceptance_not_accepted":      "还没有通过独立验收",
	"open_wait_conditions":         "还有等待条件未满足",
	"TENANT_ADMIN_ONLY":            "仅租户管理员可操作",
	"TENANT_FORBIDDEN":             "无权访问该租户",
	"OPS_WRITE_ONLY":               "仅运营人员可操作",
	"OWNER_ONLY":                   "仅所有者可操作",
	"UNAUTHENTICATED":              "登录已过期，请重新登录",
	"FORBIDDEN":                    "没有权限执行此操作",
	"NOT_FOUND":                    "未找到请求的内容",
	"CONFLICT":                     "数据已被修改，请刷新后重试",
	"VALIDATION_ERROR":             "填写内容有误，请检查后重试",
	"BAD_TRANSITION":               "当前状态不允许该操作",
	"INTENT_NOT_ELIGIBLE":          "当前条件不满足，无法执行",
	"FEATURE_NOT_AVAILABLE":        "当前租户未开通该功能",
	"CHANNEL_NOT_CONFIGURED":       "尚未配置通知渠道",
	"PLUGIN_NOT_FOUND":             "未找到对应插件",
	"EMAIL_TAKEN":                  "邮箱已被使用",
	"SLACK_APP_EXISTS":             "应用已存在",
	"MODEL_NOT_CONFIGURED":         "尚未配置模型",
	"PLATFORM_REJECTED":            "平台已拒绝该操作",
	"CONFIG_PATCH_FORBIDDEN_FIELD": "该配置项不允许修改",
	"LEARNING_FEATURES_INVALID":    "学习功能配置无效",
	"LEARNING_SCOPE_INVALID":       "学习范围设置无效",
	"RULE_PROPOSAL_NO_CHANGES":     "规则没有变化，无需提交审批",
	"INVALID_RULE_PROPOSAL":        "规则提案内容不完整，请检查后再提交",
	"APPROVAL_REQUIRED":            "该操作需要审批",
	"RATE_LIMITED":                 "操作过于频繁，请稍后重试",
}

// cosHumanTermDict 界面上的英文枚举/术语 → 中性中文（按语境通用；未知返回空由调用方兜底）。
var cosHumanTermDict = map[string]string{
	// 订单/履约状态
	"SIGNED":       "已签收",
	"PART_SIGNED":  "部分签收",
	"PENDING":      "待处理",
	"PENDING_PICK": "待拣货",
	"PICKING":      "拣货中",
	"PICKED":       "已拣货",
	"SHIPPED":      "已发货",
	"DELIVERING":   "配送中",
	"DELIVERED":    "已送达",
	"CANCELLED":    "已取消",
	"TRANSFERRED":  "已转后续履约",
	"REASSIGNED":   "已转派",
	"CLOSED_MIXED": "混合闭环",
	// 角色
	"owner":          "所有者",
	"ops":            "运营",
	"viewer":         "只读",
	"guest":          "访客",
	"admin":          "管理员",
	"platform_admin": "平台管理员",
	// 通用状态
	"active":    "启用",
	"enabled":   "启用",
	"disabled":  "停用",
	"inactive":  "停用",
	"waiting":   "等待中",
	"required":  "必需",
	"optional":  "可选",
	"true":      "是",
	"false":     "否",
	"conflict":  "冲突",
	"eligible":  "符合条件",
	"skipped":   "已跳过",
	"submitted": "已提交",
	"accepted":  "已通过",
	"rejected":  "已驳回",
	"failed":    "失败",
	"ok":        "正常",
	"pending":   "待处理",
	// 契约/条件/对象
	"source_readback": "来源回读",
	"order_status_in": "订单状态属于",
	"order_item":      "订单条目",
	"order":           "订单",
	"object_state":    "对象状态",
	"order_status":    "订单状态",
	// 风险/车辆/来源/渠道
	"low":           "低",
	"medium":        "中",
	"high":          "高",
	"online":        "在线",
	"offline":       "离线",
	"charging":      "充电中",
	"late":          "延误",
	"ops-autopilot": "运营自动巡检",
	"manual":        "人工",
	"human":         "人工",
	"console":       "控制台",
	"system":        "系统",
	"daily":         "每日",
	"hourly":        "每小时",
	"weekly":        "每周",
	"cron":          "定时",
	"event":         "事件",
	"wecom":         "企业微信",
	"wechat":        "微信",
	"sms":           "短信",
	"email":         "邮件",
	"feishu":        "飞书",
	"dingtalk":      "钉钉",
	"phone":         "电话",
	// 工作账本/对账/系统/SSO/运维等业务枚举（第二批）
	"workbench_todo":          "工作台待办",
	"orders_channel":          "订单履约渠道",
	"open":                    "未关闭",
	"closed":                  "已关闭",
	"fulfilled":               "已履约",
	"archived":                "已归档",
	"suspended":               "已暂停",
	"critical":                "紧急",
	"partial":                 "部分充分",
	"sufficient":              "充分",
	"insufficient":            "不足",
	"collect_evidence":        "补充证据",
	"escalate":                "升级处理",
	"monitor":                 "继续观察",
	"new":                     "待处理",
	"triaged":                 "已判别",
	"reviewer_not_configured": "未配置独立复核模型",
	"other":                   "其他",
	"missing_in_os":           "系统账缺单",
	"unmanned_missing_in_os":  "无人车系统账缺单",
	"missing_in_source":       "来源账缺单",
	"supplement":              "认可补单（待补录）",
	"waive":                   "放弃（无需补录）",
	"needs_info":              "待核实（暂缓）",
	"reopen":                  "已恢复待核",
	"rebilled":                "已补价",
	"manual_priced":           "人工定价",
	"written_no_charge":       "核销不计费",
	"install":                 "安装申请",
	"revoke":                  "撤销申请",
	"internal":                "内置",
	"external":                "外部",
	"custom":                  "自定义",
	"forever":                 "永久保留",
	"90d":                     "保留 90 天",
	"done":                    "已完成",
	"zip":                     "压缩包",
	"password":                "密码登录",
	"platform":                "平台",
	"sso":                     "单点登录",
	"carrier":                 "承运方",
	"carrier_unmetered":       "承运方未计费",
	"recent":                  "近期",
	"stale":                   "超期",
	"aging":                   "长期未结",
	"running":                 "进行中",
	"processing":              "处理中",
	"expired":                 "已过期",
	"revoked":                 "已撤销",
	"deleted":                 "已删除",
	"approved":                "已批准",
	"manual_edit":             "人工修改",
}

// cosHumanKeyDict 常见技术字段名 → 中文标签；未知字段不原样吐英文 key。
var cosHumanKeyDict = map[string]string{
	// 工作账本契约
	"c01_expected_artifacts":  "期望产出物",
	"c02_acceptance_criteria": "验收标准",
	"c03_delivery_targets":    "投递目标",
	"c04_delivery_channels":   "投递渠道",
	"policy":                  "证据来源",
	"approved_by":             "确认人",
	"required":                "是否必需",
	"label":                   "名称",
	"kind":                    "类型",
	"params":                  "条件",
	"condition_type":          "条件类型",
	"values":                  "取值",
	"key":                     "标识",
	"order_signed":            "订单签收",
	"sign_readback":           "签收回读",
	// 审批/payload 摘要
	"old_vehicle_plate":  "原车牌",
	"new_vehicle_plate":  "新车牌",
	"old_vehicle_code":   "原车辆编号",
	"new_vehicle_code":   "新车辆编号",
	"new_vehicle_status": "新车状态",
	"old_vehicle":        "原车辆",
	"new_vehicle":        "新车辆",
	"battery_pct":        "电量",
	"task_count":         "任务数",
	"conflict_count":     "冲突数",
	"conflict_task_nos":  "冲突任务",
	"billing_warn":       "计费提醒",
	"risk":               "风险",
	"level":              "等级",
	"reasons":            "原因",
	"allow_conflict":     "允许冲突",
	"source":             "来源",
	"day":                "业务日",
	"assign_gate":        "派车检查",
	"note":               "备注",
	"message":            "说明",
	"status":             "状态",
	"count":              "数量",
	"title":              "标题",
	"summary":            "摘要",
	"reason":             "原因",
	"external_ids":       "关联单号",
	"plugin_id":          "数据源",
	"requested_by":       "申请人",
	"idempotency_key":    "幂等标识",
	"total_cents":        "总金额",
	"eligible_count":     "符合条数",
	"changed":            "变更条数",
	"amount_changed":     "金额变更条数",
	"time_changed":       "时间变更条数",
	"status_changed":     "状态变更条数",
	"evidence_changed":   "证据变更条数",
	"task_nos":           "任务编号列表",
	"candidates":         "候选明细",
	"tasks":              "任务",
	"preview":            "预览",
	"description":        "描述",
	"trigger":            "触发方式",
	"trigger_type":       "触发类型",
	"enabled":            "是否启用",
	"validation":         "校验结果",
	"valid":              "是否有效",
	"nodes":              "节点",
	"steps":              "步骤",
	"id":                 "编号",
	"name":               "名称",
	"plate_no":           "车牌",
	"task_no":            "任务编号",
	"amount_cents":       "金额",
	"vehicle_status":     "车辆状态",
	"distance_km":        "距离（公里）",
	"origin_site_name":   "起点",
	"dest_site_name":     "终点",
	"completed_at":       "完成时间",
	"decided_at":         "处理时间",
	"decided_by":         "处理人",
	"requested_at":       "提出时间",
	"expires_at":         "过期时间",
	"object_type":        "对象类型",
	"object_id":          "对象编号",
	"module":             "模块",
	"owner":              "负责人",
	"action":             "动作",
	"exception":          "异常处理",
	"basis":              "依据",
	"fields":             "触发字段",
	"workflow_id":        "流程编号",
	"workflow_name":      "流程名称",
	"hit_count":          "命中次数",
	"hit_severity":       "严重程度",
	"hit_summary":        "命中摘要",
	"change_reason":      "修订原因",
	"ok":                 "是否通过",
	// 对账/系统/SSO/运维/平台管理（第二批）
	"created_at":          "创建时间",
	"updated_at":          "更新时间",
	"updated_by":          "更新人",
	"open_total":          "待催办数",
	"open_stale_count":    "超期未回执数",
	"open_by_duty_aging":  "按责任与账龄",
	"total_delta_cents":   "差额合计",
	"delta_cents":         "差额",
	"order_id":            "订单编号",
	"customer_id":         "客户编号",
	"external_task_no":    "外部任务号",
	"due_at":              "到期时间",
	"month":               "月份",
	"page":                "页码",
	"page_size":           "每页条数",
	"total_count":         "总条数",
	"excluded_test_count": "排除测试数",
	"excluded_zero_count": "排除零元数",
	"reviewer":            "审核人",
	"disposition":         "处置结果",
	"resolved":            "是否已处理",
	"skipped":             "跳过条数",
	"display_name":        "显示名称",
	"issuer":              "签发地址",
	"client_id":           "客户端 ID",
	"client_secret_env":   "客户端密钥环境变量",
	"redirect_uri":        "回调地址",
	"token_auth_method":   "令牌认证方式",
	"scopes":              "授权范围",
	"email_domains":       "邮箱域名",
	"idp_entity_id":       "IdP 实体标识",
	"idp_sso_url":         "IdP 登录地址",
	"idp_x509_cert":       "IdP 签名证书",
	"sp_entity_id":        "SP 实体标识",
	"email_attribute":     "邮箱属性",
	"secret_configured":   "密钥已配置",
	"jwks_keys":           "JWKS 密钥数",
	"latency_ms":          "延迟（毫秒）",
	"region":              "区域",
	"storage_declaration": "存储声明",
	"prefix":              "前缀",
	"time":                "执行时间",
	"timezone":            "时区",
	"channel":             "渠道",
	"next_run_text":       "下次执行",
	"last_run_status":     "上次状态",
	"last_run_error":      "上次错误",
	"is_default":          "是否默认",
	"provider":            "提供方",
	"max_tokens":          "最大输出长度",
	"capabilities":        "支持能力",
	"regions":             "可选区域",
	"open_cases":          "未结错例",
	"by_status":           "按状态",
	"by_severity":         "按严重程度",
	"by_category":         "按分类",
	"new":                 "待处理",
	"triaged":             "已判别",
	"closed":              "已关闭",
	"total_tokens":        "总 Token 数",
	"prompt_tokens":       "输入 Token 数",
	"completion_tokens":   "输出 Token 数",
	"days":                "统计天数",
	"today":               "今日",
	"cost_cents":          "费用",
	"window_hours":        "统计窗口（小时）",
	"generated_at":        "生成时间",
	"jobs":                "任务",
	"notes":               "说明",
	"job":                 "任务标识",
	"last_status":         "上次状态",
	"last_run_at":         "上次运行",
	"runs_24h":            "24 小时运行次数",
	"ok_24h":              "24 小时成功数",
	"failed_24h":          "24 小时失败数",
	"last_error":          "上次错误",
	"version":             "版本",
	"run":                 "运行记录",
	"plan":                "规划",
	"login_flow":          "登录流程",
	"logout_flow":         "退出流程",
	"scim":                "用户同步",
	"messages":            "消息数",
	"files":               "文件数",
}

// cosHumanRuleTokenDict 规则条件里的英文字段名 → 中文（只用于展示，原值留给技术详情）。
var cosHumanRuleTokenDict = map[string]string{
	"fulfillment_status": "履约状态",
	"business_date":      "业务日期",
	"shipped_at":         "发货时间",
	"signed_at":          "签收时间",
	"created_at":         "创建时间",
	"updated_at":         "更新时间",
	"order_status":       "订单状态",
	"task_type":          "任务类型",
	"order_no":           "订单号",
	"customer":           "客户",
	"status":             "状态",
	"owner":              "负责人",
	"threshold_days":     "阈值天数",
	"data_quality_only":  "仅数据质量",
	"workflow_id":        "流程编号",
}

var cosHumanFlowDict = map[string]string{
	"r4_sign_chase": "签收催办流程",
	"r4_backup":     "备用签收流程",
	"r4_sign":       "签收流程",
}

// ---- 错误出口 ----

// cosHumanError 把任意 error 转成主文案中文；原始 error 由调用方留在状态/日志/技术详情。
func cosHumanError(err error) string {
	if err == nil {
		return ""
	}
	var he *cosHTTPError
	if errors.As(err, &he) {
		return cosHumanWithPrefix(he.Msg, cosHumanHTTPStatusText(he.Status, he.Msg))
	}
	return cosHumanErrorText(err.Error())
}

// cosHumanErrorText 把错误文案转成用户可读中文：超时/断网/401/403/404/5xx/未知兜底，
// 不把 URL、Go error、英文 code 留在主文案里。
func cosHumanErrorText(msg string) string {
	raw := strings.TrimSpace(msg)
	if raw == "" {
		return cosHumanFallback
	}
	low := strings.ToLower(raw)
	if strings.Contains(low, "context deadline exceeded") || strings.Contains(low, "client.timeout") ||
		strings.Contains(low, "timeout") || strings.Contains(low, "timed out") || strings.Contains(low, "deadline exceeded") {
		return cosHumanWithPrefix(raw, "加载超时，请稍后重试")
	}
	if strings.Contains(low, "connection refused") || strings.Contains(low, "no such host") ||
		strings.Contains(low, "network is unreachable") || strings.Contains(low, "connection reset") ||
		strings.Contains(low, "broken pipe") || strings.Contains(low, "unexpected eof") ||
		strings.Contains(low, "dial tcp") || strings.Contains(low, "tls:") ||
		strings.Contains(low, "connect:") || strings.Contains(low, "network") || strings.HasSuffix(low, "eof") {
		return cosHumanWithPrefix(raw, "无法连接服务，请检查网络后重试")
	}
	status := 0
	if m := cosHumanHTTPStatusRe.FindStringSubmatch(raw); len(m) > 1 {
		status, _ = strconv.Atoi(m[1])
	}
	if status > 0 {
		return cosHumanWithPrefix(raw, cosHumanHTTPStatusText(status, raw))
	}
	code, detail := cosHumanParseRFC7807(raw)
	if code != "" || detail != "" {
		if c := cosHumanKnownCode(code); c != "" {
			return cosHumanWithPrefix(raw, c)
		}
		if d := cosHumanCleanDetail(detail); d != "" {
			return cosHumanWithPrefix(raw, d)
		}
		return cosHumanWithPrefix(raw, cosHumanFallback)
	}
	if c := cosHumanKnownCodeInText(raw); c != "" {
		return cosHumanWithPrefix(raw, c)
	}
	if cosHumanReadableChinese(raw) {
		return raw
	}
	return cosHumanWithPrefix(raw, cosHumanFallback)
}

func cosHumanHTTPStatusText(status int, raw string) string {
	code, detail := cosHumanParseRFC7807(raw)
	switch {
	case status == 401:
		if d := cosHumanCleanDetail(detail); d != "" && (strings.Contains(d, "密码") || strings.Contains(d, "账号") || strings.Contains(d, "邮箱")) {
			return d
		}
		return "登录已过期，请重新登录"
	case status == 403:
		if c := cosHumanKnownCode(code); c != "" {
			return c
		}
		if c := cosHumanKnownCodeInText(raw); c != "" {
			return c
		}
		if d := cosHumanCleanDetail(detail); d != "" {
			return d
		}
		if d := cosHumanCleanSuffix(raw); d != "" {
			return d
		}
		if cosHumanReadableChinese(raw) {
			return raw
		}
		return "没有权限执行此操作"
	case status == 404:
		return "未找到请求的内容"
	case status >= 500:
		return "服务暂时不可用，请稍后重试"
	}
	if c := cosHumanKnownCode(code); c != "" {
		return c
	}
	if c := cosHumanKnownCodeInText(raw); c != "" {
		return c
	}
	if d := cosHumanCleanDetail(detail); d != "" {
		return d
	}
	if d := cosHumanCleanSuffix(raw); d != "" {
		return d
	}
	if cosHumanReadableChinese(raw) {
		return raw
	}
	return cosHumanFallback
}

// cosHumanCode 业务/治理 code 的中文说明；未知 code 统一兜底。
func cosHumanCode(code string) string {
	if s := cosHumanKnownCode(code); s != "" {
		return s
	}
	return cosHumanFallback
}

func cosHumanKnownCode(code string) string {
	c := strings.TrimSpace(code)
	if c == "" {
		return ""
	}
	if v, ok := cosHumanCodeDict[c]; ok {
		return v
	}
	if v, ok := cosHumanCodeDict[strings.ToUpper(c)]; ok {
		return v
	}
	return ""
}

func cosHumanKnownCodeInText(raw string) string {
	if m := cosHumanHTTPCodeRe.FindStringSubmatch(raw); len(m) > 1 {
		if v := cosHumanKnownCode(m[1]); v != "" {
			return v
		}
	}
	keys := make([]string, 0, len(cosHumanCodeDict))
	for k := range cosHumanCodeDict {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	for _, k := range keys {
		if strings.Contains(raw, k) {
			return cosHumanCodeDict[k]
		}
	}
	return ""
}

func cosHumanParseRFC7807(raw string) (code, detail string) {
	if i, j := strings.Index(raw, "{"), strings.LastIndex(raw, "}"); i >= 0 && j > i {
		var m map[string]any
		if err := json.Unmarshal([]byte(raw[i:j+1]), &m); err == nil {
			if s, ok := m["code"].(string); ok {
				code = strings.TrimSpace(s)
			}
			if s, ok := m["detail"].(string); ok {
				detail = strings.TrimSpace(s)
			} else if arr, ok := m["detail"].([]any); ok {
				parts := make([]string, 0, len(arr))
				for _, it := range arr {
					if s, ok := it.(string); ok && strings.TrimSpace(s) != "" {
						parts = append(parts, strings.TrimSpace(s))
					}
				}
				detail = strings.Join(parts, "；")
			} else if s, ok := m["title"].(string); ok && detail == "" {
				detail = strings.TrimSpace(s)
			}
		}
	}
	if code == "" {
		if m := cosHumanHTTPCodeRe.FindStringSubmatch(raw); len(m) > 1 {
			code = m[1]
		}
	}
	return code, detail
}

// cosHumanCleanDetail 只让「人话中文」detail 通过；英文技术 detail 丢掉。
func cosHumanCleanDetail(detail string) string {
	d := strings.TrimSpace(detail)
	if d == "" {
		return ""
	}
	d = strings.Trim(d, "\"'")
	d = strings.NewReplacer("Result", "处理结果", "Acceptance", "验收", "accepted", "通过").Replace(d)
	d = cosHumanLabelText(d)
	d = cosHumanNormalizeWaitDetail(d)
	if strings.Contains(d, "http://") || strings.Contains(d, "https://") ||
		strings.Contains(strings.ToLower(d), "internal server error") ||
		strings.EqualFold(d, "forbidden") || strings.EqualFold(d, "not found") {
		return ""
	}
	if !cosHumanHasHan(d) {
		return ""
	}
	return d
}

func cosHumanCleanSuffix(raw string) string {
	for _, sep := range []string{"）：", "):"} {
		if i := strings.LastIndex(raw, sep); i >= 0 {
			tail := strings.TrimSpace(raw[i+len(sep):])
			if d := cosHumanCleanDetail(tail); d != "" {
				return d
			}
		}
	}
	return ""
}

var cosHumanStillWaitRe = regexp.MustCompile("仍有\\s*(\\d+)\\s*个等待条件未满足")

func cosHumanNormalizeWaitDetail(s string) string {
	s = cosHumanStillWaitRe.ReplaceAllString(s, "还有 $1 个等待条件未满足")
	s = strings.ReplaceAll(s, "仍有等待条件未满足", "还有等待条件未满足")
	return s
}

func cosHumanWithPrefix(raw, result string) string {
	if result == "" {
		return ""
	}
	for _, sep := range []string{"：", ":"} {
		if i := strings.Index(raw, sep); i > 0 {
			prefix := strings.TrimSpace(raw[:i])
			if cosHumanChinesePrefix(prefix) && !strings.Contains(result, prefix) {
				return prefix + "：" + result
			}
			break
		}
	}
	return result
}

func cosHumanChinesePrefix(s string) bool {
	if s == "" || len([]rune(s)) > 24 {
		return false
	}
	hasHan := false
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			hasHan = true
			continue
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return false
		}
	}
	return hasHan
}

func cosHumanReadableChinese(s string) bool {
	if !cosHumanHasHan(s) {
		return false
	}
	low := strings.ToLower(s)
	for _, bad := range []string{"http://", "https://", "context deadline", "client.timeout", "timeout",
		"connection refused", "dial tcp", "no such host", "unexpected eof", "invalid character",
		"json:", "get \"", "post \"", "{{\"", "code\":", "detail\":"} {
		if strings.Contains(low, bad) {
			return false
		}
	}
	if cosHumanHTTPStatusRe.MatchString(s) {
		return false
	}
	if cosHumanUpperTokenRe.MatchString(cosHumanAllowedUpperRe.ReplaceAllString(s, "")) {
		return false
	}
	return true
}

// ---- 枚举/术语/空值 ----

// cosHumanTerm 通用英文枚举 → 中文；未知返回空串（调用方给中性兜底）。
func cosHumanTerm(v string) string {
	s := strings.TrimSpace(v)
	if s == "" {
		return ""
	}
	if t, ok := cosHumanTermDict[s]; ok {
		return t
	}
	if t, ok := cosHumanTermDict[strings.ToLower(s)]; ok {
		return t
	}
	if t, ok := cosHumanTermDict[strings.ToUpper(s)]; ok {
		return t
	}
	return ""
}

// cosHumanStatus 订单/履约或通用状态的中文；未知给中性中文不露英文 code。
func cosHumanStatus(st string) string {
	s := strings.TrimSpace(st)
	if s == "" {
		return "未知状态"
	}
	if s == "waiting" {
		return "等待中"
	}
	if s == "active" || s == "enabled" {
		return "启用"
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	if cosHumanHasHan(s) {
		return s
	}
	return "未知状态"
}

// cosHumanActive active/disabled/enabled 状态中文。
func cosHumanActive(st string) string {
	switch strings.ToLower(strings.TrimSpace(st)) {
	case "active", "enabled", "true", "ok":
		return "启用"
	case "disabled", "inactive", "false":
		return "停用"
	case "waiting":
		return "等待中"
	case "":
		return "未设置"
	}
	if cosHumanHasHan(st) {
		return st
	}
	return "未设置"
}

// cosHumanRole owner/ops/viewer/guest 等角色中文；中文角色名原样保留。
func cosHumanRole(role string) string {
	s := strings.TrimSpace(role)
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "owner":
		return "所有者"
	case "ops":
		return "运营"
	case "viewer":
		return "只读"
	case "guest":
		return "访客"
	case "admin":
		return "管理员"
	case "platform_admin":
		return "平台管理员"
	}
	if cosHumanHasHan(s) {
		return s
	}
	return "成员"
}

// cosHumanBool 布尔值 → 是/否。
func cosHumanBool(b bool) string {
	if b {
		return "是"
	}
	return "否"
}

// cosHumanBlank 空字符串/null/nil/[]/{}/undefined 一律视为「空」。
func cosHumanBlank(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		return s == "" || s == "null" || s == "nil" || s == "<nil>" || s == "[]" || s == "{}" || s == "undefined"
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

// cosHumanValue 任意 payload 值的人类可读中文（空值显示「暂无」，不露 {} [] null <nil>）。
func cosHumanValue(v any) string {
	if cosHumanBlank(v) {
		return "暂无"
	}
	switch x := v.(type) {
	case string:
		s := strings.TrimSpace(x)
		if iso := cosHumanDateTime(s); iso != "" {
			return iso
		}
		if t := cosHumanTerm(s); t != "" {
			return t
		}
		if src := cosHumanInternalSource(s); src != "" {
			return src
		}
		if t := cosHumanLabelText(s); t != "" {
			if cosHumanHasHan(t) || cosHumanIDLike(t) {
				return t
			}
		}
		if cosHumanIDLike(s) {
			return s
		}
		return "暂无"
	case bool:
		return cosHumanBool(x)
	case float64:
		if x == float64(int64(x)) && x < 1e15 && x > -1e15 {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case []any:
		parts := make([]string, 0, len(x))
		for _, e := range x {
			parts = append(parts, cosHumanValue(e))
		}
		return strings.Join(parts, "、")
	case map[string]any:
		return cosHumanMapValue(x)
	default:
		s := strings.TrimSpace(fmt.Sprint(x))
		if cosHumanBlank(s) {
			return "暂无"
		}
		return s
	}
}

func cosHumanMapValue(m map[string]any) string {
	if len(m) == 0 {
		return "暂无"
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	others := make([]string, 0, len(keys))
	for _, k := range keys {
		label := cosHumanKeyLabel(k)
		if label == "" {
			label = cosHumanTerm(k)
		}
		if label != "" && strings.HasSuffix(k, "_cents") {
			if n, ok := cosHumanCentsInt(m[k]); ok {
				parts = append(parts, label+"："+cosMoneyCentsText(n))
				continue
			}
		}
		v := cosHumanValue(m[k])
		if label != "" {
			parts = append(parts, label+"："+v)
		} else if v != "暂无" && (cosHumanHasHan(v) || cosHumanIDLike(v)) {
			others = append(others, v)
		}
	}
	if len(others) > 0 {
		parts = append(parts, "其他信息："+strings.Join(others, "、"))
	}
	if len(parts) == 0 {
		return "暂无"
	}
	return strings.Join(parts, " · ")
}

// cosHumanKeyLabel 常见字段中文标签；未知返回空（调用方用「其他信息」兜底，不吐英文 key）。
func cosHumanKeyLabel(key string) string {
	k := strings.TrimSpace(key)
	if k == "" {
		return ""
	}
	if v, ok := cosHumanKeyDict[k]; ok {
		return v
	}
	if v, ok := cosHumanKeyDict[strings.ToLower(k)]; ok {
		return v
	}
	return ""
}

// cosHumanLabelText 把用户文案里夹带的英文枚举/标识翻成中文（如「订单 SIGNED 回读」→「订单 已签收 回读」）。
func cosHumanLabelText(s string) string {
	t := strings.TrimSpace(s)
	if t == "" {
		return ""
	}
	t = strings.NewReplacer("{", "", "}", "", "\"", "", "[", "", "]", "").Replace(t)
	t = cosHumanUpperTokenRe.ReplaceAllStringFunc(t, func(tok string) string {
		if v := cosHumanTerm(tok); v != "" {
			return v
		}
		if len(tok) >= 4 && strings.Contains(tok, "_") {
			return "状态"
		}
		return tok
	})
	t = strings.NewReplacer(
		" order ", " 订单 ", " Order ", " 订单 ",
		" result ", " 处理结果 ", " Result ", " 处理结果 ",
		" acceptance ", " 验收 ", " Acceptance ", " 验收 ",
		" accepted ", " 通过 ", " Accepted ", " 通过 ",
	).Replace(" " + t + " ")
	t = strings.Join(strings.Fields(t), " ")
	for {
		next := cosHumanHanSpaceRe.ReplaceAllString(t, "$1$2")
		if next == t {
			break
		}
		t = next
	}
	return t
}

var cosHumanHanSpaceRe = regexp.MustCompile("([\\p{Han}])\\s+([\\p{Han}])")

// cosHumanRuleText 规则条件白话化（英文 snake 字段名与比较符换中文；原值留给技术详情）。
func cosHumanRuleText(s string) string {
	t := strings.TrimSpace(s)
	if t == "" {
		return ""
	}
	t = cosHumanSnakeTokenRe.ReplaceAllStringFunc(t, func(tok string) string {
		if v, ok := cosHumanRuleTokenDict[tok]; ok {
			return v
		}
		if v := cosHumanTerm(tok); v != "" {
			return v
		}
		return tok
	})
	t = strings.NewReplacer(
		" >= ", "不小于 ", " <= ", "不大于 ", " > ", "大于 ", " < ", "小于 ", " = ", "为 ", " != ", "不等于 ",
	).Replace(t)
	t = cosHumanLabelText(t)
	t = strings.ReplaceAll(t, "  ", " ")
	return strings.TrimSpace(t)
}

// cosHumanFlowLabel 流程编号 → 中文流程名（保留编号在括号里）；未知流程不裸露英文。
func cosHumanFlowLabel(id string) string {
	s := strings.TrimSpace(id)
	if s == "" {
		return ""
	}
	if name, ok := cosHumanFlowDict[s]; ok {
		return name + "（" + s + "）"
	}
	low := strings.ToLower(s)
	switch {
	case strings.Contains(low, "sign") && strings.Contains(low, "chase"):
		return "签收催办流程（" + s + "）"
	case strings.Contains(low, "backup"):
		return "备用流程（" + s + "）"
	}
	return "自定义流程"
}

// cosHumanObjectLabel 对象类型 + 编号 → 「订单 3602」「订单条目 3602」（类型未知时不露英文）。
func cosHumanObjectLabel(objectType, objectID string) string {
	ot := strings.TrimSpace(objectType)
	label := cosHumanTerm(ot)
	if label == "" {
		if cosHumanHasHan(ot) {
			label = ot
		} else if ot != "" {
			label = "业务对象"
		}
	}
	id := strings.TrimSpace(objectID)
	if label == "" {
		return id
	}
	if id == "" {
		return label
	}
	return label + " " + id
}

// cosHumanJSON 技术详情用原始 JSON（格式化）；主文案默认不展示。
func cosHumanJSON(v any) string {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(raw)
}

func cosHumanHasHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

// ---- 第二批共用：登录方式/DLP 规则/渠道名 双向映射（展示中文，提交仍用后端 code） ----

func cosHumanLoginMethodLabel(v string) string {
	s := strings.TrimSpace(v)
	switch strings.ToLower(s) {
	case "password":
		return "密码登录"
	case "platform":
		return "平台账号登录"
	case "sso":
		return "单点登录"
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	if cosHumanHasHan(s) {
		return s
	}
	return "其他登录方式"
}

func cosHumanLoginMethodCode(label string) string {
	s := strings.TrimSpace(label)
	switch strings.ToLower(s) {
	case "password", "platform", "sso":
		return strings.ToLower(s)
	}
	switch s {
	case "密码登录", "密码":
		return "password"
	case "平台账号登录", "平台账号", "平台":
		return "platform"
	case "单点登录":
		return "sso"
	}
	return strings.ToLower(s)
}

func cosHumanDlpPatternLabel(v string) string {
	s := strings.TrimSpace(v)
	switch strings.ToLower(s) {
	case "cn_id":
		return "身份证号"
	case "bank_card":
		return "银行卡号"
	case "phone":
		return "手机号"
	}
	if t := cosHumanTerm(s); t != "" && t != "电话" {
		return t
	}
	if cosHumanHasHan(s) {
		return s
	}
	return "其他规则"
}

func cosHumanDlpPatternCode(label string) string {
	s := strings.TrimSpace(label)
	switch strings.ToLower(s) {
	case "cn_id", "bank_card", "phone":
		return strings.ToLower(s)
	}
	switch s {
	case "身份证号", "身份证":
		return "cn_id"
	case "银行卡号", "银行卡":
		return "bank_card"
	case "手机号", "手机", "电话":
		return "phone"
	}
	return strings.ToLower(s)
}

func cosHumanChannelLabel(v string) string {
	s := strings.TrimSpace(v)
	if s == "" {
		return ""
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	if cosHumanHasHan(s) {
		return s
	}
	return "其他渠道"
}

func cosHumanChannelCode(label string) string {
	s := strings.TrimSpace(label)
	low := strings.ToLower(s)
	for _, code := range []string{"wecom", "wechat", "sms", "email", "feishu", "dingtalk", "phone"} {
		if low == code {
			return code
		}
	}
	for code, zh := range cosHumanTermDict {
		if zh == s && (code == "wecom" || code == "wechat" || code == "sms" || code == "email" || code == "feishu" || code == "dingtalk") {
			return code
		}
	}
	return s
}

// ---- 第二批共用：时间/内部来源/安全值渲染/中文行摘要 ----

// cosHumanDateTime 把 ISO/RFC3339 时间串转成本地友好时间（「01-02 15:04」）；不是时间返回空。
func cosHumanDateTime(s string) string {
	t := strings.TrimSpace(s)
	if t == "" {
		return ""
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05"} {
		if ts, err := time.Parse(layout, t); err == nil {
			return ts.Local().Format("01-02 15:04")
		}
	}
	return ""
}

var cosHumanSourceDict = map[string]string{
	"work-ledger-backfill": "工作账本补录",
	"work-ledger":          "工作账本",
	"reconcile":            "对账",
	"reconcile-fix":        "对账补漏",
	"backfill":             "补录",
	"manual":               "人工录入",
	"system":               "系统自动",
	"api":                  "接口写入",
	"worker":               "云端任务",
}

// cosHumanInternalSource 内部 system:xxx 串 → 中文说明（原值留给技术详情）。
func cosHumanInternalSource(s string) string {
	t := strings.TrimSpace(s)
	if t == "" {
		return ""
	}
	if parts := strings.SplitN(t, ":", 2); len(parts) == 2 {
		head := strings.ToLower(strings.TrimSpace(parts[0]))
		tail := strings.TrimSpace(parts[1])
		if v, ok := cosHumanSourceDict[strings.ToLower(tail)]; ok {
			return v
		}
		if v, ok := cosHumanSourceDict[head]; ok {
			if tail == "" {
				return v
			}
			if cosHumanHasHan(tail) {
				return v + "：" + tail
			}
			return v
		}
		if cosHumanHasHan(tail) && len([]rune(tail)) <= 40 {
			return tail
		}
		return ""
	}
	if v, ok := cosHumanSourceDict[strings.ToLower(t)]; ok {
		return v
	}
	return ""
}

var cosHumanIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]*$`)

// cosHumanIDLike 是否像业务标识/数字/日期（含数字、无空格、不是英文单词枚举）。
func cosHumanIDLike(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" || !cosHumanIDRe.MatchString(t) {
		return false
	}
	return strings.ContainsAny(t, "0123456789")
}

// cosHumanDataText 任意 API 数值/字符串的安全中文展示：未知英文枚举返回空（不裸露到主文案）。
func cosHumanDataText(v any) string {
	if cosHumanBlank(v) {
		return "暂无"
	}
	switch x := v.(type) {
	case string:
		s := strings.TrimSpace(x)
		if iso := cosHumanDateTime(s); iso != "" {
			return iso
		}
		if t := cosHumanTerm(s); t != "" {
			return t
		}
		if src := cosHumanInternalSource(s); src != "" {
			return src
		}
		if lt := cosHumanLabelText(s); cosHumanHasHan(lt) {
			return lt
		}
		if cosHumanIDLike(s) {
			return s
		}
		return ""
	case bool:
		return cosHumanBool(x)
	case float64:
		if x == float64(int64(x)) && x < 1e15 && x > -1e15 {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case []any:
		parts := make([]string, 0, len(x))
		for _, e := range x {
			if s := cosHumanDataText(e); s != "" && s != "暂无" {
				parts = append(parts, s)
			}
		}
		if len(parts) == 0 {
			return "暂无"
		}
		return strings.Join(parts, "、")
	case map[string]any:
		return cosHumanMapInline(x)
	default:
		s := strings.TrimSpace(fmt.Sprint(x))
		if cosHumanHasHan(s) {
			return cosHumanLabelText(s)
		}
		if cosHumanIDLike(s) {
			return s
		}
		return ""
	}
}

func cosHumanKeyLabelOrTerm(k string) string {
	if l := cosHumanKeyLabel(k); l != "" {
		return l
	}
	if l := cosHumanTerm(k); l != "" {
		return l
	}
	if cosHumanHasHan(k) {
		return k
	}
	return ""
}

func cosHumanCentsInt(v any) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case int64:
		return int(x), true
	case float64:
		if x == float64(int64(x)) {
			return int(x), true
		}
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return int(n), true
		}
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
			return n, true
		}
	}
	return 0, false
}

func cosHumanCentsValueText(v any) string {
	if n, ok := cosHumanCentsInt(v); ok {
		return cosMoneyCentsText(n)
	}
	return cosHumanDataText(v)
}

// cosHumanMapInline 嵌套 map → 「键 值、键 值」中文短语（不含 JSON/英文键）。
func cosHumanMapInline(m map[string]any) string {
	if len(m) == 0 {
		return "暂无"
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		v := m[k]
		lbl := cosHumanKeyLabelOrTerm(k)
		val := cosHumanDataText(v)
		if strings.HasSuffix(k, "_cents") {
			val = cosHumanCentsValueText(v)
		}
		if val == "" || val == "暂无" {
			continue
		}
		if lbl == "" {
			if cosHumanHasHan(val) || cosHumanIDLike(val) {
				parts = append(parts, val)
			}
			continue
		}
		parts = append(parts, lbl+" "+val)
	}
	if len(parts) == 0 {
		return "暂无"
	}
	return strings.Join(parts, "、")
}

// cosHumanMapText map → 单行中文摘要（不吐 JSON/英文 key）。
func cosHumanMapText(m map[string]any) string {
	if len(m) == 0 {
		return "暂无"
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		v := m[k]
		lbl := cosHumanKeyLabelOrTerm(k)
		val := cosHumanDataText(v)
		if strings.HasSuffix(k, "_cents") {
			val = cosHumanCentsValueText(v)
		}
		if val == "" || val == "暂无" {
			continue
		}
		if lbl == "" {
			if cosHumanHasHan(val) || cosHumanIDLike(val) {
				parts = append(parts, "其他信息："+val)
			}
			continue
		}
		parts = append(parts, lbl+"："+val)
	}
	if len(parts) == 0 {
		return "暂无"
	}
	return strings.Join(parts, " · ")
}

// cosHumanMapLines map → 多行中文摘要（最多 max 行；嵌套值也走中文短语，不露 JSON）。
func cosHumanMapLines(m map[string]any, max int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		if max > 0 && len(out) >= max {
			break
		}
		v := m[k]
		lbl := cosHumanKeyLabelOrTerm(k)
		val := cosHumanDataText(v)
		if strings.HasSuffix(k, "_cents") {
			val = cosHumanCentsValueText(v)
		}
		if val == "" || val == "暂无" {
			continue
		}
		if lbl == "" {
			lbl = "其他信息"
		}
		out = append(out, lbl+"："+val)
	}
	return out
}

// cosHumanTimeOrText ISO 时间友好化，否则原值（空给「—」）。
func cosHumanTimeOrText(s string) string {
	t := strings.TrimSpace(s)
	if t == "" {
		return "—"
	}
	if iso := cosHumanDateTime(t); iso != "" {
		return iso
	}
	return t
}

// cosHumanMapTextOrSlice map/数组 → 单行中文摘要（供能力列表等 JSON 主文案替换）。
func cosHumanMapTextOrSlice(v any) string {
	if cosHumanBlank(v) {
		return "—"
	}
	if m, ok := v.(map[string]any); ok {
		if s := cosHumanMapText(m); s != "" && s != "暂无" {
			return s
		}
		return "—"
	}
	if s := cosHumanDataText(v); s != "" && s != "暂无" {
		return s
	}
	return "—"
}

// cosHumanKeyHash 技术详情折叠 key 的稳定短哈希。
func cosHumanKeyHash(s string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(s))
	return fmt.Sprintf("%x", h.Sum32())
}

// cosHumanErrorBlock 内联错误行：主文案中文；原始错误与主文案不同时放默认收起的技术详情。
func cosHumanErrorBlock(c *ui.Context, p *theme.Palette, key, raw string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return
	}
	msg := cosHumanErrorText(raw)
	ui.Text(c, msg).FontSize(textXs).TextColor(p.Destructive).Margin(3, 0, 0, 0).Wrap()
	if msg != raw {
		cosHumanTechFoldWithLabel(c, p, key, "查看技术详情", raw)
	}
}

// ---- 技术详情折叠区（默认收起；点「查看技术详情（JSON）」展开） ----

var cosTechOpenSt = map[string]bool{}

func cosHumanTechFold(c *ui.Context, p *theme.Palette, key, raw string) {
	cosHumanTechFoldWithLabel(c, p, key, "查看技术详情（JSON）", raw)
}

// cosHumanTechFoldWithLabel 技术详情折叠区（默认收起）；label 为空用默认 JSON 文案。
func cosHumanTechFoldWithLabel(c *ui.Context, p *theme.Palette, key, label, raw string) {
	k := "tech-" + key
	open := cosTechOpenSt[k]
	lbl := label
	if lbl == "" {
		lbl = "查看技术详情（JSON）"
	}
	if open {
		lbl = "收起技术详情"
	}
	btn := ui.ButtonBase(c.Key(k)).Shrink(0).Margin(6, 0, 0, 0).Label(lbl)
	btn.Children(func() {
		ui.Text(c, lbl).FontSize(textXs).TextColor(p.MutedForeground)
	})
	if btn.Clicked() {
		cosTechOpenSt[k] = !open
		open = !open
	}
	if open {
		ui.Text(c, raw).FontSize(textXs).TextColor(p.MutedForeground).
			Margin(4, 0, 0, 0).Padding(8).Radius(radiusXs).
			Background(p.Muted.Alpha(0.35)).Wrap()
	}
}
