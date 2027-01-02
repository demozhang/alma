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

// cosHumanAlmaAPIStatusRe api.Client 错误的格式是 "alma api <status>: <message>"
// （api/client.go Error.Error()），没有 "HTTP <status>" 字样，旧正则匹配不到，
// 导致所有 Alma API 错误一律落通用兜底「操作未完成，请稍后重试或联系管理员」
// （创始人 2026-12-29 截图「消息拉取失败：操作未完成…」根因）。
var cosHumanAlmaAPIStatusRe = regexp.MustCompile("(?i)alma\\s*api\\s*(\\d{3})")
var cosHumanAllowedUpperRe = regexp.MustCompile(`\b(?:TOTP|SSO|OIDC|SAML|SCIM|DLP|AI|LLM|API|JSON|CSV|ID|URL|ZIP|PEM|PURGE|YYYY)\b`)
var cosHumanHTTPCodeRe = regexp.MustCompile("(?i)HTTP\\s*\\d{3}\\s+([A-Z][A-Z0-9_]+)")
var cosHumanUpperTokenRe = regexp.MustCompile("[A-Z][A-Z0-9_]{2,}")
var cosHumanSnakeTokenRe = regexp.MustCompile("[a-z][a-z0-9_]{2,}")

// cosHumanCodeDict 常见业务/治理 code 的中文说明（RFC7807 code 与工作账本关单闸 code 共用）。
var cosHumanCodeDict = map[string]string{
	"result_missing":               "还没有提交处理结果",
	"tenant_select_required":       "请先选择要进入的租户工作区",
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
	// 新建数据源向导（2026-12-30 feat/data-align-wizard-20261230）：注册/发现/预览对齐
	// 与「应用↔数据源」冲突的后端 RFC7807 code 中文口径（本发布分支新增，合入 main 时保留）。
	"INVALID_PLUGIN_ID":       "数据源标识只能用小写字母/数字/连字符（2-31 位，首字符不能是连字符）",
	"INVALID_OBJECT_MAPPING":  "字段映射声明有误，请回到「字段映射」步骤检查",
	"INVALID_CAPABILITY":      "数据源能力声明有误，请检查后重试",
	"INVALID_DATA_URL":        "数据地址为空或不是合法的接口地址",
	"DISCOVER_FETCH_FAILED":   "连接数据源失败，请检查地址与凭据后重试",
	"PREVIEW_FETCH_FAILED":    "预览对齐拉取数据失败，请检查地址与凭据后重试",
	"PLUGIN_MAPPING_CONFLICT": "同名数据源已有一套不同的字段映射（数据源页单独配置的），请先到「数据源 / 映射与权限」处理那一处",
	// LLM 网关（2026-12-31）：租户虚拟密钥/钱包与平台上游密钥/模型/路由的错误 code 中文口径。
	"LLM_KEY_NOT_FOUND":      "虚拟密钥不存在或已被删除",
	"TENANT_NOT_FOUND":       "未找到对应租户",
	"LLM_WALLET_NOT_FOUND":   "钱包不存在",
	"LLM_GATEWAY_DISABLED":   "LLM 网关未启用",
	"PLATFORM_ADMIN_ONLY":    "仅平台管理员可操作",
	"MODEL_NOT_FOUND":        "模型不存在",
	"ROUTE_NOT_FOUND":        "路由不存在",
	"UPSTREAM_KEY_NOT_FOUND": "上游密钥不存在",
	"LLM_VALIDATION":         "填写内容有误，请检查后重试",
	"LLM_MODEL_CONFLICT":     "该 provider/model_id 组合已存在",
	"LLM_ROUTE_CONFLICT":     "该路由别名已存在",
	"NOT_AUTHENTICATED":      "登录已过期，请重新登录",
	// LLM 网关一键初始化/默认密钥（2026-12-31，最小输入改造）：
	"API_KEY_REQUIRED":            "请填写 DeepSeek API Key",
	"UPSTREAM_KEY_NOT_CONFIGURED": "主密钥未配置，请先填写并保存上游密钥",
	"LLM_BOOTSTRAP_FAILED":        "自动初始化失败，请检查密钥与网络后重试",
	"LLM_BOOTSTRAP_CONFLICT":      "已存在同名配置，自动初始化已跳过重复项",
	"LLM_DEFAULT_KEY_FAILED":      "生成默认密钥失败，请稍后重试",
	"LLM_DEFAULT_KEY_EXISTS":      "该租户已有默认密钥，请直接使用或吊销后重新生成",
	// LLM 网关平台 billing 开关（2026-12-31 PR #166）：二次确认/必填原因校验。
	"LLM_BILLING_CONFIRM_REQUIRED": "请完成二次确认后再修改租户计费开关",
	"LLM_BILLING_REASON_REQUIRED":  "请填写修改租户计费开关的原因",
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
	"wecom-aibot":   "企业微信",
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
	// 订单监控/学习闭环/决策账/专有智能账（第二批 B2-B1）
	"low_battery":            "电量低",
	"task_delay":             "任务延误",
	"EXCEPTION":              "异常",
	"MANUAL_SIGN_SKIP":       "人工跳过签收",
	"MANUAL_SIGN":            "人工签收",
	"PRESALE":                "预售",
	"IN_PROGRESS":            "进行中",
	"ERROR":                  "错误",
	"low_medium":             "中低",
	"warn":                   "警告",
	"warning":                "警告",
	"error":                  "严重",
	"factory_direct":         "工厂直发",
	"execution_verification": "执行核验",
	"langbot":                "聊天机器人",
	"shengbao_cleanup":       "盛包清理",
	// 数据源/连接器/能力/自动化（第二批 B1）
	"customer":   "客户",
	"vehicle":    "车辆",
	"site":       "站点",
	"task":       "任务",
	"operations": "运营",
	"string":     "文本",
	"number":     "数字",
	"integer":    "整数",
	"boolean":    "布尔值",
	"pass":       "通过",
	"fail":       "失败",
	"uninstall":  "卸载申请",
	"sent":       "已发送",
	"fetch":      "拉取",
	"push":       "推送",
	"pull":       "拉取",
	"workflow":   "流程任务",
	"general":    "通用",
	"finance":    "财务",
	"logistics":  "物流",
	"reconcile":  "对账",
	"read_only":  "只读接入",
	"read_write": "读写接入",
	// 规则/同步/开通向导/可观测（第二批 B2-A）
	"delete_candidate": "待删除候选",
	"investigating":    "排查中",
	"fixed":            "已修复",
	"dismissed":        "已忽略",
	"status_mismatch":  "状态不一致",
	"amount_mismatch":  "金额不一致",
	"time_mismatch":    "时间不一致",
	"field_mismatch":   "字段不一致",
	"observe":          "观察",
	"propose":          "建议",
	"execute":          "执行",
	"autonomous":       "自治",
	"auth":             "认证",
	"sync":             "同步",
	"reconciliation":   "对账",
	"fulfillment":      "履约",
	"supply":           "供应",
	"warehouse":        "仓管",
	"dispatch":         "调度",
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
	"detail":             "说明",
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
	"balance_cents":      "余额",
	"battery_percent":    "电量百分比",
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
	"max_amount_cents":   "金额上限",
	"min_amount_cents":   "金额下限",
	"order_no":           "订单号",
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
	// 数据源/插件工具/应用市场/映射权限/自动化/通知（第二批 B1）
	"icon":                      "图标",
	"data_url":                  "同步数据地址",
	"actions_url":               "动作地址",
	"credential":                "凭据",
	"config":                    "扩展配置",
	"auth_type":                 "凭据类型",
	"key_prefix":                "密钥前缀",
	"configured":                "是否已配置",
	"probed_at":                 "探测时间",
	"last_sync_at":              "最近同步",
	"last_complete_scan_at":     "最近完整扫描",
	"complete_watermark_frozen": "完整水位冻结",
	"data_fresh_window_hours":   "新鲜窗口",
	"complete":                  "是否完整",
	"incomplete_reason":         "不完整原因",
	"total":                     "总数",
	"total_rows":                "总行数",
	"aligned_rows":              "已对齐行数",
	"coverage_pct":              "覆盖率",
	"missing_id_rows":           "缺少编号行数",
	"duplicate_id_rows":         "重复编号行数",
	"unmapped_count":            "未映射数",
	"id_check":                  "主键检查",
	"id_field":                  "主键字段",
	"unique":                    "是否唯一",
	"dup_count":                 "重复行数",
	"suggested_map":             "建议映射",
	"suggested_id_field":        "建议主键字段",
	"suggested_confidence":      "建议置信度",
	"mapping_preview":           "映射预览",
	"sample_rows":               "样例行",
	"alignment_report":          "对齐报告",
	"aligned":                   "已对齐",
	"unmatched":                 "未匹配",
	"rows":                      "行数",
	"object_counts":             "对象计数",
	"pinned":                    "是否置顶",
	"created_by":                "创建人",
	"app_id":                    "应用标识",
	"available_scopes":          "可用权限",
	"action_scopes":             "动作权限",
	"installed":                 "是否已安装",
	"install_approval_required": "安装需审批",
	"require_reason":            "申请需原因",
	"source_type":               "来源类型",
	"source_id":                 "来源标识",
	"task_type":                 "任务类型",
	"role":                      "处理角色",
	"title_template":            "标题模板",
	"goal_template":             "目标模板",
	"reply_template":            "回复模板",
	"approval_required":         "是否需要审批",
	"condition":                 "触发条件",
	"rate_limit":                "频率限制",
	"max_per_hour":              "每小时上限",
	"output":                    "输出配置",
	"skill_id":                  "技能标识",
	"warnings":                  "提示",
	"change_note":               "变更说明",
	"capability_id":             "能力标识",
	"capability":                "能力",
	"implementation":            "实现",
	"domain":                    "领域",
	"risk_level":                "风险等级",
	"objects":                   "数据对象",
	"read_scope":                "可见范围",
	"sensitive_fields":          "敏感字段",
	"field_map":                 "字段映射",
	"tenant_config":             "租户配置",
	"source_url":                "数据地址",
	"driver":                    "接入方式",
	"effects":                   "影响",
	"profile":                   "配置详情",
	"categories":                "分类",
	"events":                    "事件",
	// 订单监控/学习闭环/决策账/专有智能账（第二批 B2-B1）
	"decision_id":       "决策编号",
	"case_id":           "案例编号",
	"source_kind":       "来源类型",
	"agent":             "执行账号",
	"outcome_status":    "结果状态",
	"outcome":           "结果",
	"outcome_data":      "结果回写",
	"quality":           "质量",
	"passed":            "是否通过",
	"score":             "评分",
	"completeness":      "留痕完整度",
	"elements":          "留痕要素",
	"missing":           "缺失项",
	"writeback_count":   "回写次数",
	"duration_seconds":  "完成时长（秒）",
	"evidence_ref":      "证据引用",
	"object_ref":        "关联对象",
	"severity":          "严重程度",
	"current_step":      "当前步骤",
	"stage_name":        "阶段",
	"entity":            "对象类型",
	"entity_id":         "对象编号",
	"op":                "动作",
	"source_system":     "来源系统",
	"storage":           "存储位置",
	"primary_key":       "主键",
	"business_key":      "业务键",
	"decision_link":     "决策关联",
	"available_fields":  "可用字段",
	"missing_fields":    "缺失字段",
	"tenant_count":      "本租户数量",
	"decision_id_rules": "决策编号规则",
	"dedupe_rules":      "去重规则",
	"schema_version":    "结构版本",
	"delivery_date":     "业务日期",
	"sign_status":       "签收状态",
	"rule":              "规则",
	"verdict":           "结论",
	"node":              "节点",
	"label_short":       "简称",
	// 规则字段/工作流/开通向导/可观测总览（第二批 B2-A）
	"fulfillment_status":     "履约状态",
	"row_state":              "行状态",
	"sync_status":            "同步状态",
	"receivable_amount":      "应收金额",
	"warehouse_mode":         "仓库模式",
	"customer_name":          "客户名称",
	"matched_customer_name":  "匹配客户名称",
	"parent_order_no":        "父订单号",
	"data_fresh":             "数据是否新鲜",
	"shipped_at":             "发货时间",
	"signed_at":              "签收时间",
	"submitted_by":           "提交方",
	"rule_id":                "规则编号",
	"status_label":           "状态说明",
	"workflow_version":       "流程版本",
	"current_step_name":      "当前步骤",
	"close_reason_label":     "关闭原因",
	"advance_label":          "推进动作",
	"agent_state_label":      "Agent 状态",
	"shadow_match_rate":      "影子匹配率",
	"approval_rate":          "审批通过率",
	"exception_rate":         "异常率",
	"diff_count":             "差异数",
	"diff_kinds":             "差异分布",
	"gate":                   "闸门条件",
	"actor":                  "操作人",
	"agent_jobs":             "Agent 岗位配置",
	"agent_policies":         "权限策略",
	"skills":                 "技能库",
	"skill_names":            "使用技能",
	"job_key":                "岗位标识",
	"human_owner":            "负责人",
	"agent_id":               "Agent 标识",
	"reports_to":             "汇报对象",
	"scope":                  "职责范围",
	"systems":                "涉及系统",
	"onboarding_stage":       "开通阶段",
	"onboarding_evidence":    "阶段证据",
	"stage_distribution":     "阶段分布",
	"checklist":              "盘点清单",
	"ready":                  "是否就绪",
	"connectors":             "连接器",
	"templates":              "岗位模板",
	"by_error_kind":          "按错误类型",
	"window_days":            "统计窗口（天）",
	"tenant":                 "租户错例",
	"harness":                "评测错例",
	"combined":               "合计",
	"runtime":                "运行遥测",
	"learning":               "系统学习",
	"ai_summary":             "AI 复盘",
	"taxonomy":               "分类口径",
	"cases":                  "错例列表",
	"harness_cases":          "评测错例列表",
	"open_count":             "待处理数",
	"investigating_count":    "排查中数",
	"active_count":           "未结数",
	"fixed_count":            "已修复数",
	"dismissed_count":        "已忽略数",
	"auto_total":             "自动采集数",
	"auto_active_count":      "自动采集未结数",
	"other_total":            "其他分类数",
	"recurring_patterns":     "复发模式数",
	"recurring_active_cases": "复发未结数",
	"trace_linked":           "已关联链路数",
	"run_total":              "运行总数",
	"run_ok":                 "运行成功数",
	"run_failed":             "运行失败数",
	"run_success_rate":       "运行成功率",
	"step_total":             "步骤总数",
	"step_failed":            "失败步骤数",
	"chat_turns":             "对话轮次",
	"chat_tool_calls":        "工具调用数",
	"chat_avg_rounds":        "平均对话轮次",
	"harness_available":      "评测数据可用",
	"harness_total":          "评测错例数",
	"harness_guarded":        "已加回归保护数",
	"success_rate":           "成功率",
	"avg_latency_ms":         "平均延迟（毫秒）",
	"p95_latency_ms":         "P95 延迟（毫秒）",
	"turns":                  "对话轮次",
	"tool_calls":             "工具调用",
	"avg_rounds":             "平均轮次",
	"signal_count":           "学习信号数",
	"patterns":               "复发模式",
	"actions":                "建议动作",
	"headline":               "要点摘要",
	"metrics":                "关键指标",
	"coverage":               "覆盖率",
	"model":                  "模型",
	"text":                   "内容",
}

// cosHumanRuleTokenDict 规则条件里的英文字段名 → 中文（只用于展示，原值留给技术详情）。
var cosHumanRuleTokenDict = map[string]string{
	"fulfillment_status":    "履约状态",
	"business_date":         "业务日期",
	"shipped_at":            "发货时间",
	"signed_at":             "签收时间",
	"created_at":            "创建时间",
	"updated_at":            "更新时间",
	"order_status":          "订单状态",
	"task_type":             "任务类型",
	"order_no":              "订单号",
	"customer":              "客户",
	"status":                "状态",
	"owner":                 "负责人",
	"threshold_days":        "阈值天数",
	"data_quality_only":     "仅数据质量",
	"workflow_id":           "流程编号",
	"row_state":             "行状态",
	"row.status":            "行状态",
	"sync_status":           "同步状态",
	"receivable_amount":     "应收金额",
	"warehouse_mode":        "仓库模式",
	"customer_name":         "客户名称",
	"matched_customer_name": "匹配客户名称",
	"parent_order_no":       "父订单号",
	"last_sync_at":          "最近同步时间",
	"data_fresh":            "数据是否新鲜",
	"external_id":           "外部单号",
	"delivery_date":         "业务日期",
	"sign_status":           "签收状态",
	"danger":                "风险",
	"severity":              "严重程度",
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
	if strings.Contains(low, "context canceled") || strings.Contains(low, "operation was canceled") ||
		strings.Contains(low, "operation canceled") || strings.Contains(low, "use of closed network connection") {
		return cosHumanWithPrefix(raw, "请求已取消，请重试")
	}
	if strings.Contains(low, "connection refused") || strings.Contains(low, "no such host") ||
		strings.Contains(low, "network is unreachable") || strings.Contains(low, "connection reset") ||
		strings.Contains(low, "broken pipe") || strings.Contains(low, "unexpected eof") ||
		strings.Contains(low, "dial tcp") || strings.Contains(low, "tls:") ||
		strings.Contains(low, "connect:") || strings.Contains(low, "network") || strings.HasSuffix(low, "eof") {
		return cosHumanWithPrefix(raw, "无法连接服务，请检查网络后重试")
	}
	if strings.Contains(low, "workflownotexecutable") {
		return cosHumanWithPrefix(raw, cosHumanWorkflowErrorSummary(raw))
	}
	status := 0
	if m := cosHumanHTTPStatusRe.FindStringSubmatch(raw); len(m) > 1 {
		status, _ = strconv.Atoi(m[1])
	}
	if status == 0 {
		// "alma api <status>: …" 形态同样带状态码，解析后走同一条中文映射。
		if m := cosHumanAlmaAPIStatusRe.FindStringSubmatch(raw); len(m) > 1 {
			status, _ = strconv.Atoi(m[1])
		}
	}
	if status > 0 {
		return cosHumanWithPrefix(raw, cosHumanHTTPStatusText(status, raw))
	}
	// 网关/单 worker 过载与连接半途断开的 Go 原始错误（订单进度页 2026-12-29 真机：
	// 「操作未完成」兜底就是这些原文没被识别）。放在 HTTP 状态解析之后：
	// cosErrf 包过的「HTTP 503」等仍走状态映射，不被这里的字面串抢先。
	if strings.Contains(low, "malformed http") || strings.Contains(low, "transport connection broken") ||
		strings.Contains(low, "goaway") || strings.Contains(low, "server busy") ||
		strings.Contains(low, "bad gateway") || strings.Contains(low, "service unavailable") ||
		strings.Contains(low, "stream error") || strings.Contains(low, "server closed idle connection") ||
		strings.Contains(low, "server gave http response to https client") ||
		strings.Contains(low, "connection is shut down") || strings.Contains(low, "connection lost") {
		return cosHumanWithPrefix(raw, "服务暂时繁忙，请稍后重试")
	}
	if strings.Contains(low, "too many requests") || strings.Contains(low, "too many attempts") ||
		strings.Contains(low, "rate limit") || strings.Contains(low, "ratelimit") {
		return cosHumanWithPrefix(raw, "请求太频繁，请稍后重试")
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
	if s := cosHumanPydanticSummary(raw); s != "" {
		return cosHumanWithPrefix(raw, s)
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
		if c := cosHumanKnownCode(code); c != "" {
			return c
		}
		if c := cosHumanKnownCodeInText(raw); c != "" {
			return c
		}
		if d := cosHumanCleanDetail(detail); d != "" {
			return d
		}
		return "未找到请求的内容"
	case status == 409:
		if c := cosHumanKnownCodeInText(raw); c != "" {
			return c
		}
		if d := cosHumanCleanDetail(detail); d != "" {
			return d
		}
		if d := cosHumanCleanSuffix(raw); d != "" {
			return d
		}
		if d := cosHumanTailAfterColon(raw); d != "" {
			return d
		}
		return "请求的内容已更新，请重试"
	case status == 422:
		// Pydantic 数组/类型校验错误：detail 是英文 msg 数组，逐条转中文，不露英文。
		if c := cosHumanKnownCode(code); c != "" {
			return c
		}
		if d := cosHumanCleanDetail(detail); d != "" {
			return d
		}
		if s := cosHumanPydanticSummary(raw); s != "" {
			return s
		}
		return "提交内容不符合要求，请检查后重试"
	case status == 429:
		return "请求太频繁，请稍后重试"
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
	case "ops", "operations":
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

// cosHumanEpochMsText 毫秒级时间戳 → 本地友好时间（仅 2000–2100 范围内才转换，防误判普通数字）。
func cosHumanEpochMsText(n int64) string {
	if n < 946684800000 || n > 4102444800000 {
		return ""
	}
	return time.UnixMilli(n).Local().Format("01-02 15:04")
}

// cosHumanEpochMsValue 任意数值/13 位数字串按毫秒时间戳转友好本地时间；不是时间返回 false。
func cosHumanEpochMsValue(v any) (string, bool) {
	switch x := v.(type) {
	case int:
		if s := cosHumanEpochMsText(int64(x)); s != "" {
			return s, true
		}
	case int64:
		if s := cosHumanEpochMsText(x); s != "" {
			return s, true
		}
	case float64:
		if x == float64(int64(x)) {
			if s := cosHumanEpochMsText(int64(x)); s != "" {
				return s, true
			}
		}
	case json.Number:
		if n, err := x.Int64(); err == nil {
			if s := cosHumanEpochMsText(n); s != "" {
				return s, true
			}
		}
	case string:
		t := strings.TrimSpace(x)
		if len(t) == 13 {
			if n, err := strconv.ParseInt(t, 10, 64); err == nil {
				if s := cosHumanEpochMsText(n); s != "" {
					return s, true
				}
			}
		}
	}
	return "", false
}

// cosHumanTimeKey 常见时间字段名（用于识别毫秒时间戳/ISO 时间并转本地友好时间）。
func cosHumanTimeKey(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	if k == "" {
		return false
	}
	if k == "time" || k == "day" {
		return false
	}
	return strings.HasSuffix(k, "_at") || strings.HasSuffix(k, "_ms") || strings.HasSuffix(k, "_time") ||
		k == "timestamp" || k == "createdat" || k == "updatedat" || k == "created" || k == "updated"
}

// cosHumanKeyValueText 带字段名语境的值展示：金额分转元、时间字段转本地友好时间、其余走安全中文。
func cosHumanKeyValueText(key string, v any) string {
	if strings.HasSuffix(strings.ToLower(strings.TrimSpace(key)), "_cents") {
		if n, ok := cosHumanCentsInt(v); ok {
			return cosMoneyCentsText(n)
		}
	}
	if cosHumanTimeKey(key) {
		if s, ok := cosHumanEpochMsValue(v); ok {
			return s
		}
		if s, ok := v.(string); ok {
			if iso := cosHumanDateTime(s); iso != "" {
				return iso
			}
		}
	}
	return cosHumanDataText(v)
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
		if cosHumanTimeKey(k) {
			if s, ok := cosHumanEpochMsValue(m[k]); ok {
				if label != "" {
					parts = append(parts, label+"："+s)
				} else {
					others = append(others, s)
				}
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

var cosHumanRuleOpRe = regexp.MustCompile(`\s*(∈|∉|==|!=|>=|<=|≥|≤|>|<|=)\s*`)
var cosHumanBoolWordRe = regexp.MustCompile(`\b(true|false)\b`)

// cosHumanRuleText 规则条件白话化：字段名/操作符/枚举值换中文业务语言（原表达式/JSON 留给技术详情）。
func cosHumanRuleText(s string) string {
	t := strings.TrimSpace(s)
	if t == "" {
		return ""
	}
	t = strings.NewReplacer(
		"row.status", "行状态",
		"matched_customer_name", "匹配客户名称",
		"customer_name", "客户名称",
		"receivable_amount", "应收金额",
		"warehouse_mode", "仓库模式",
		"fulfillment_status", "履约状态",
		"business_date", "业务日期",
		"parent_order_no", "父订单号",
		"last_sync_at", "最近同步时间",
		"data_fresh", "数据是否新鲜",
		"delete_candidate", "待删除候选",
		"waylink 源系统", "源系统",
		"waylink 同步任务", "同步任务",
		"waylink", "源系统",
		"有值并", "有值且",
	).Replace(t)
	t = cosHumanSnakeTokenRe.ReplaceAllStringFunc(t, func(tok string) string {
		if v, ok := cosHumanRuleTokenDict[tok]; ok {
			return v
		}
		if v := cosHumanKeyLabel(tok); v != "" {
			return v
		}
		if v := cosHumanTerm(tok); v != "" {
			return v
		}
		if strings.Contains(tok, "_") {
			return "其他字段"
		}
		return tok
	})
	t = cosHumanRuleOpRe.ReplaceAllStringFunc(t, func(m string) string {
		op := strings.TrimSpace(m)
		switch op {
		case "∈":
			return " 属于 "
		case "∉":
			return " 不属于 "
		case "==":
			return " 等于 "
		case "!=":
			return " 不等于 "
		case "=":
			return " 为 "
		case ">=", "≥":
			return " ≥ "
		case "<=", "≤":
			return " ≤ "
		case ">":
			return " 大于 "
		case "<":
			return " 小于 "
		}
		return " " + op + " "
	})
	t = strings.NewReplacer("{", "", "}", "", ", ", "、", ",", "、", "\"", "").Replace(t)
	t = strings.ReplaceAll(t, " 且 ", " 且 ")
	t = cosHumanUpperTokenRe.ReplaceAllStringFunc(t, func(tok string) string {
		if v := cosHumanTerm(tok); v != "" {
			return v
		}
		if len(tok) >= 4 && strings.Contains(tok, "_") {
			return "状态"
		}
		return tok
	})
	t = cosHumanBoolWordRe.ReplaceAllStringFunc(t, func(w string) string {
		if w == "true" {
			return "是"
		}
		return "否"
	})
	t = strings.Join(strings.Fields(t), " ")
	t = strings.ReplaceAll(t, "（ ", "（")
	t = strings.ReplaceAll(t, " ）", "）")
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
var cosHumanSnakePairRe = regexp.MustCompile(`[A-Za-z]+_[A-Za-z]+`)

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
		val := cosHumanKeyValueText(k, v)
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
		val := cosHumanKeyValueText(k, v)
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
		val := cosHumanKeyValueText(k, v)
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

// ---- 第二批 B1：数据源/连接器/能力/插件工具/应用市场/映射权限/自动化/通知映射 ----

// cosHumanObjectTypeLabel 数据对象类型中文；未知不露英文 object_type。
func cosHumanObjectTypeLabel(objectType string) string {
	s := strings.TrimSpace(objectType)
	if s == "" {
		return "未分类（历史）"
	}
	switch strings.ToLower(s) {
	case "order":
		return "订单"
	case "order_item":
		return "订单条目"
	case "customer":
		return "客户"
	case "vehicle":
		return "车辆"
	case "site":
		return "站点"
	case "task":
		return "任务"
	case "sign_receipt":
		return "签收单"
	case "parent_order":
		return "父单"
	case "inventory_balance":
		return "库存余额"
	case "inventory_movement":
		return "库存流水"
	case "picking_order":
		return "拣货单"
	case "picking_item":
		return "拣货明细"
	case "product":
		return "商品"
	case "receivable":
		return "应收单"
	case "goods", "cargo":
		return "货单"
	case "waybill", "shipment":
		return "运单"
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	if cosHumanHasHan(s) {
		return s
	}
	return "其他对象"
}

// cosHumanSourcePluginTypeLabel 数据源插件类型中文。
func cosHumanSourcePluginTypeLabel(t string) string {
	s := strings.TrimSpace(t)
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "custom":
		return "自定义"
	case "builtin", "built-in", "internal", "official":
		return "内置"
	case "external", "third_party", "third-party":
		return "外部"
	case "data", "datasource", "data_source":
		return "数据源"
	case "app":
		return "应用"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if v := cosHumanTerm(s); v != "" {
		return v
	}
	return "其他类型"
}

// cosHumanConnectorCategoryLabel 连接器分类徽标中文。
func cosHumanConnectorCategoryLabel(cat string) string {
	s := strings.TrimSpace(cat)
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "data":
		return "数据类"
	case "channel", "channels", "notify", "notification":
		return "渠道类"
	case "efficiency":
		return "效率类"
	case "ops", "operation", "operations":
		return "运营类"
	case "workflow":
		return "流程类"
	case "auth", "security":
		return "认证类"
	case "system", "infra":
		return "系统类"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if v := cosHumanTerm(s); v != "" {
		return v
	}
	return "其他分类"
}

// cosHumanConnectorSetupItemLabel 连接器配置项列表里常见英文键 → 中文。
func cosHumanConnectorSetupItemLabel(item string) string {
	s := strings.TrimSpace(item)
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "base_url":
		return "接口地址"
	case "env", "environment":
		return "服务端环境变量"
	case "token", "access_token", "secret":
		return "访问凭据"
	case "endpoint", "url":
		return "接口地址"
	case "webhook":
		return "回调地址"
	case "channel", "chat_id":
		return "渠道标识"
	case "host", "port":
		return "服务地址"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if v := cosHumanTerm(s); v != "" {
		return v
	}
	return "其他配置项"
}

// cosHumanConnectorModeLabel 连接器接入方式中文（优先后端中文 mode_label）。
func cosHumanConnectorModeLabel(mode, label string) string {
	if s := strings.TrimSpace(label); s != "" {
		if cosHumanHasHan(s) {
			return s
		}
		if t := cosHumanTerm(s); t != "" {
			return t
		}
	}
	s := strings.ToLower(strings.TrimSpace(mode))
	switch s {
	case "pull":
		return "主动拉取"
	case "push":
		return "被动推送"
	case "long_connection", "long-connection", "websocket":
		return "长连接"
	case "env", "environment":
		return "环境变量配置"
	case "webhook":
		return "回调通知"
	case "":
		return ""
	}
	if cosHumanHasHan(mode) {
		return mode
	}
	return "其他接入方式"
}

// cosHumanConnectorSetupItems 连接器 need/where 列表 → 中文顿号串。
func cosHumanConnectorSetupItems(items []string) string {
	parts := make([]string, 0, len(items))
	for _, it := range items {
		if lbl := cosHumanConnectorSetupItemLabel(it); lbl != "" {
			parts = append(parts, lbl)
		}
	}
	if len(parts) == 0 {
		return "—"
	}
	return strings.Join(parts, "、")
}

// cosHumanAuthTypeLabel 凭据类型中文。
func cosHumanAuthTypeLabel(auth string) string {
	s := strings.TrimSpace(auth)
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "bearer_token", "bearer":
		return "令牌认证"
	case "basic":
		return "用户名密码认证"
	case "none", "anonymous":
		return "匿名访问"
	}
	if cosHumanHasHan(s) {
		return s
	}
	return "其他认证方式"
}

// cosHumanWorkLedgerModeLabel 工作账本模式中文；原值 off/shadow/enforce 只进技术详情。
func cosHumanWorkLedgerModeLabel(mode string) string {
	s := strings.TrimSpace(mode)
	switch strings.ToLower(s) {
	case "off":
		return "关闭"
	case "shadow":
		return "影子运行（只记录，不阻断）"
	case "enforce":
		return "强制拦截"
	case "":
		return "未设置"
	}
	if cosHumanHasHan(s) {
		return s
	}
	return "其他模式"
}

// cosHumanCapabilityStatusLabel 能力版本状态中文；未知英文状态给中性兜底。
func cosHumanCapabilityStatusLabel(status string) string {
	s := strings.TrimSpace(status)
	switch s {
	case "draft":
		return "草稿"
	case "validated":
		return "已验证"
	case "approved":
		return "已批准"
	case "published":
		return "已发布"
	case "deprecated":
		return "已淘汰"
	case "quarantined":
		return "已隔离"
	case "pass":
		return "通过"
	case "fail":
		return "失败"
	case "":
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

// cosHumanDomainLabel 能力领域中文。
func cosHumanDomainLabel(domain string) string {
	s := strings.TrimSpace(domain)
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "general":
		return "通用"
	case "ops", "operation", "operations":
		return "运营"
	case "finance":
		return "财务"
	case "logistics":
		return "物流"
	case "order":
		return "订单"
	case "vehicle":
		return "车辆"
	case "reconcile", "reconciliation":
		return "对账"
	case "workflow":
		return "流程"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "其他领域"
}

// cosHumanRiskLevelLabel 风险等级徽标中文。
func cosHumanRiskLevelLabel(risk string) string {
	s := strings.TrimSpace(risk)
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "l0":
		return "无风险"
	case "l1", "low":
		return "低风险"
	case "l2", "medium":
		return "中风险"
	case "l3", "high":
		return "高风险"
	case "l4", "critical":
		return "极高风险"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "其他风险"
}

// cosHumanTaskTypeLabel 自动化任务类型中文。
func cosHumanTaskTypeLabel(t string) string {
	s := strings.TrimSpace(t)
	if s == "" {
		return "未指定任务类型"
	}
	switch strings.ToLower(s) {
	case "workflow.custom":
		return "自定义流程"
	case "workflow":
		return "流程任务"
	case "order":
		return "订单处理"
	case "reconcile":
		return "对账"
	case "task":
		return "任务"
	}
	if strings.HasPrefix(strings.ToLower(s), "workflow.") {
		return "流程任务"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if v := cosHumanTerm(s); v != "" {
		return v
	}
	return "其他任务类型"
}

// cosHumanAutomationSourceLabel 自动化来源类型中文。
func cosHumanAutomationSourceLabel(source string) string {
	s := strings.TrimSpace(source)
	switch strings.ToLower(s) {
	case "channel":
		return "频道"
	case "app":
		return "应用"
	case "":
		return "未指定来源"
	}
	if cosHumanHasHan(s) {
		return s
	}
	return "其他来源"
}

// cosHumanScopeLabel 应用权限 scope 中文说明；未知英文 scope 不裸露。
func cosHumanScopeLabel(scope string) string {
	s := strings.TrimSpace(scope)
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "workspace:read":
		return "读取工作区"
	case "workspace:write":
		return "管理工作区"
	case "channels:read":
		return "读取频道"
	case "channels:write":
		return "管理频道"
	case "chat:read":
		return "读取消息"
	case "chat:write":
		return "发送消息"
	case "workflow:read":
		return "读取流程"
	case "workflow:write":
		return "管理流程"
	case "repo:read":
		return "读取代码仓库"
	case "repo:write":
		return "管理代码仓库"
	case "issue:write":
		return "写入工单"
	case "data:read":
		return "读取数据"
	case "data:write":
		return "写入数据"
	case "app:operate":
		return "操作应用"
	case "apps:manage":
		return "管理应用"
	case "files:read":
		return "读取文件"
	case "files:write":
		return "写入文件"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "其他权限"
}

// cosHumanScopesText 权限列表 → 中文顿号列表（去重）。
func cosHumanScopesText(scopes []string) string {
	if len(scopes) == 0 {
		return "—"
	}
	parts := make([]string, 0, len(scopes))
	seen := map[string]bool{}
	for _, sc := range scopes {
		lbl := cosHumanScopeLabel(sc)
		if lbl == "" || seen[lbl] {
			continue
		}
		seen[lbl] = true
		parts = append(parts, lbl)
	}
	if len(parts) == 0 {
		return "—"
	}
	return strings.Join(parts, "、")
}

// cosHumanActorLabel 操作人/创建人显示：角色枚举中文，人名/邮箱/ID 保留。
func cosHumanActorLabel(v string) string {
	s := strings.TrimSpace(v)
	if s == "" {
		return "—"
	}
	switch strings.ToLower(s) {
	case "owner":
		return "所有者"
	case "ops", "operations":
		return "运营"
	case "viewer":
		return "只读"
	case "guest":
		return "访客"
	case "admin":
		return "管理员"
	case "platform_admin":
		return "平台管理员"
	case "console":
		return "控制台"
	case "system":
		return "系统"
	}
	if cosHumanHasHan(s) || strings.Contains(s, "@") || cosHumanIDLike(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "成员"
}

// cosHumanChangedFieldsText PATCH 响应的 changed 字段列表 → 中文。
func cosHumanChangedFieldsText(changed []string) string {
	parts := make([]string, 0, len(changed))
	for _, c := range changed {
		key := strings.TrimSpace(c)
		if key == "" {
			continue
		}
		lbl := cosHumanKeyLabel(key)
		if lbl == "" {
			lbl = cosHumanTerm(key)
		}
		if lbl == "" {
			if cosHumanHasHan(key) {
				lbl = key
			} else {
				lbl = "其他配置"
			}
		}
		parts = append(parts, lbl)
	}
	if len(parts) == 0 {
		return "无改动"
	}
	return strings.Join(parts, "、")
}

// cosHumanInferredValue 字段推断值中文（type=string 之类技术值不裸露）。
func cosHumanInferredValue(v string) string {
	s := strings.TrimSpace(v)
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "string":
		return "文本"
	case "number":
		return "数字"
	case "integer":
		return "整数"
	case "boolean", "bool":
		return "布尔值"
	case "date":
		return "日期"
	case "datetime":
		return "日期时间"
	case "array", "list":
		return "列表"
	case "object", "map":
		return "对象"
	case "money", "cents":
		return "金额"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	if cosHumanIDLike(s) {
		return s
	}
	return "其他"
}

// cosHumanDataFieldLabel 映射表里的字段名：已知字段中文，未知保留字段标识。
func cosHumanDataFieldLabel(name string) string {
	s := strings.TrimSpace(name)
	if s == "" {
		return "—"
	}
	if lbl := cosHumanRuleTokenDict[s]; lbl != "" {
		return lbl
	}
	if lbl := cosHumanKeyLabel(s); lbl != "" {
		return lbl
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	if cosHumanHasHan(s) {
		return s
	}
	return s
}

// cosHumanPlainInline 只让安全中文短语通过；含 URL/JSON/键值/英文枚举的原文返回空。
func cosHumanPlainInline(raw string) string {
	t := strings.TrimSpace(raw)
	if t == "" {
		return ""
	}
	if !cosHumanHasHan(t) {
		if term := cosHumanTerm(t); term != "" {
			return term
		}
		return ""
	}
	low := strings.ToLower(t)
	for _, bad := range []string{"http://", "https://", "context deadline", "client.timeout", "timeout",
		"connection refused", "dial tcp", "no such host", "unexpected eof", "eof", "json:", "code\":", "detail\":",
		"get \"", "post \"", "put \"", "{", "}", "[", "]", "\"", "=", "null", "<nil>", "error"} {
		if strings.Contains(low, bad) {
			return ""
		}
	}
	if cosHumanHTTPStatusRe.MatchString(t) {
		return ""
	}
	if cosHumanUpperTokenRe.MatchString(cosHumanAllowedUpperRe.ReplaceAllString(t, "")) {
		return ""
	}
	if cosHumanSnakePairRe.MatchString(t) {
		return ""
	}
	t = cosHumanLabelText(t)
	if !cosHumanHasHan(t) {
		return ""
	}
	return t
}

// cosHumanJSONSummary 把 JSON 对象/数组原文转成中文摘要（second bool 表示确实是 JSON）。
func cosHumanJSONSummary(raw string) (string, bool) {
	t := strings.TrimSpace(raw)
	if t == "" || (t[0] != '{' && t[0] != '[') {
		return "", false
	}
	var v any
	if err := json.Unmarshal([]byte(t), &v); err != nil {
		return "", false
	}
	switch x := v.(type) {
	case map[string]any:
		s := cosHumanMapText(x)
		if s == "" || s == "暂无" {
			s = "已返回结构化内容"
		}
		return s, true
	case []any:
		if len(x) == 0 {
			return "空列表", true
		}
		parts := make([]string, 0, len(x))
		for _, e := range x {
			if s := cosHumanDataText(e); s != "" && s != "暂无" {
				parts = append(parts, s)
			}
		}
		if len(parts) == 0 {
			return fmt.Sprintf("共 %d 项", len(x)), true
		}
		return strings.Join(parts, "、"), true
	}
	return "", false
}

// cosHumanUnitLabel 单位字段中文；未知英文不裸露。
func cosHumanUnitLabel(unit string) string {
	s := strings.TrimSpace(unit)
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "cent", "cents":
		return "分"
	case "yuan":
		return "元"
	case "kg":
		return "公斤"
	case "km":
		return "公里"
	case "percent":
		return "百分比"
	case "minute", "minutes", "min":
		return "分钟"
	case "hour", "hours":
		return "小时"
	}
	if cosHumanHasHan(s) || s == "%" {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "其他单位"
}

// cosHumanSampleInline 样例值 → 安全中文短语；结构化值走中文摘要，不吐 JSON。
func cosHumanSampleInline(v any) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		if iso := cosHumanDateTime(x); iso != "" {
			return iso
		}
		if t := cosHumanTerm(x); t != "" {
			return t
		}
		if s := cosHumanPlainInline(x); s != "" {
			return s
		}
		if cosHumanIDLike(x) {
			return x
		}
		return ""
	case bool:
		return cosHumanBool(x)
	case float64, int, int64:
		return cosHumanDataText(x)
	case []any, map[string]any:
		s := cosHumanMapTextOrSlice(x)
		if s == "—" || s == "暂无" {
			return ""
		}
		return s
	}
	s := strings.TrimSpace(fmt.Sprint(v))
	if cosHumanHasHan(s) {
		return cosHumanPlainInline(s)
	}
	return ""
}

// cosHumanDetailSummary 详情原文 → 主文案中文摘要；fold=true 时原文放默认收起的技术详情。
func cosHumanDetailSummary(raw string) (summary string, fold bool) {
	t := strings.TrimSpace(raw)
	if t == "" {
		return "", false
	}
	if s, ok := cosHumanJSONSummary(t); ok {
		return s, true
	}
	if s := cosHumanPlainInline(t); s != "" {
		return s, s != t
	}
	if term := cosHumanTerm(t); term != "" {
		return term, term != t
	}
	return "详情见技术详情", true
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

// ---- 第二批 B2-A：工作台/工作流混合文案、平台应用名、租户专属降噪、开通向导、运维总览 ----

var cosHumanDottedActionRe = regexp.MustCompile(`\b(?:workflow|slack|platform|shengbao|reconcile)\.[a-z][a-z0-9_.]*`)

// cosHumanWorkflowErrorSummary WorkflowNotExecutable 类后端错误 → 中文概述（原文留给技术详情）。
func cosHumanWorkflowErrorSummary(raw string) string {
	low := strings.ToLower(raw)
	if strings.Contains(low, "data_url") || strings.Contains(raw, "同步数据") ||
		strings.Contains(raw, "对象定义") || strings.Contains(low, "aichat") {
		return "流程暂时无法执行：缺少同步数据配置"
	}
	return "流程暂时无法执行：流程配置有误，请检查后重试"
}

// cosHumanWorkbenchText 工作台/审批卡/工作流列表里夹带的 workflow/action 技术串 → 中文业务语言。
func cosHumanWorkbenchText(raw string) string {
	t := strings.TrimSpace(raw)
	if t == "" {
		return ""
	}
	if strings.Contains(strings.ToLower(t), "workflownotexecutable") {
		return cosHumanWorkflowErrorSummary(t)
	}
	t = strings.NewReplacer(
		"提交方 workflow-validator", "提交方：流程校验器",
		"提交方：workflow-validator", "提交方：流程校验器",
		"Workflow 实例验证", "流程实例验证",
		"Workflow实例验证", "流程实例验证",
		"workflow-validator", "流程校验器",
		"workflow.custom", "自定义工作流",
		"workflow.reconcile", "对账流程",
		"data_url", "同步数据地址",
		"盛包 waylink", "盛包数据源",
		"waylink", "数据源",
		"aichat", "AI 助手",
	).Replace(t)
	t = cosHumanDottedActionRe.ReplaceAllStringFunc(t, func(tok string) string {
		if v, ok := cosApprovalActionLabels[tok]; ok {
			return v
		}
		switch {
		case strings.HasPrefix(tok, "workflow."):
			return "流程任务"
		case strings.HasPrefix(tok, "slack."):
			return "工作流程变更"
		case strings.HasPrefix(tok, "shengbao."):
			return "业务操作"
		case strings.HasPrefix(tok, "platform."):
			return "平台变更"
		case strings.HasPrefix(tok, "reconcile."):
			return "对账处理"
		}
		return "业务操作"
	})
	return strings.TrimSpace(cosHumanLabelText(t))
}

// cosHumanTenantUnavailable 是否「租户未开通该盛包专属功能」类预期内错误（用于降噪为中性提示）。
func cosHumanTenantUnavailable(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	low := strings.ToLower(raw)
	if strings.Contains(raw, "盛包插件专属") || strings.Contains(raw, "盛包专属") {
		return true
	}
	if strings.Contains(low, "plugin_not_found") || strings.Contains(low, "shengbao-waylink") {
		return true
	}
	if strings.Contains(raw, "当前租户没有") && (strings.Contains(raw, "数据源") || strings.Contains(raw, "插件")) {
		return true
	}
	if strings.Contains(raw, "需要启用") && strings.Contains(raw, "插件") {
		return true
	}
	if strings.Contains(low, "feature_not_available") && cosHumanHasHan(raw) {
		return true
	}
	return false
}

// cosHumanTenantUnavailableNotice 租户专属功能未启用的中性提示（不放重试/红字）。
func cosHumanTenantUnavailableNotice(feature string) string {
	f := strings.TrimSpace(feature)
	if f == "" {
		return "盛包专属功能，当前租户未启用"
	}
	return "盛包专属功能，当前租户未启用（" + f + "）"
}

// cosHumanAppNameDict 平台管理内置应用中文业务名（原 app_id 只放技术详情）。
var cosHumanAppNameDict = map[string]string{
	"ai":      "AI 助手",
	"wfadmin": "流程管理",
	"langbot": "LangBot",
	"github":  "GitHub 集成",
	"ops":     "运营应用",
}

// cosHumanAppName 应用中文业务名：内置应用按 app_id 映射；其他应用用中文名，空给中性兜底。
func cosHumanAppName(appID, name string) string {
	id := strings.ToLower(strings.TrimSpace(appID))
	if v, ok := cosHumanAppNameDict[id]; ok {
		return v
	}
	n := strings.TrimSpace(name)
	if n != "" && !strings.EqualFold(n, id) && cosHumanHasHan(n) {
		return n
	}
	if n != "" && !strings.EqualFold(n, id) && !strings.Contains(n, " ") && !cosHumanIDLike(n) {
		return n
	}
	return "其他应用"
}

// ---- 开通向导中文映射 ----

func cosHumanReadyLabel(ready bool) string {
	if ready {
		return "已就绪"
	}
	return "未就绪"
}

var cosHumanChecklistParenRe = regexp.MustCompile(`\s*[（(][A-Za-z][A-Za-z0-9_.-]*[)）]`)

var cosHumanChecklistKeyDict = map[string]string{
	"agent_jobs":      "Agent 岗位配置",
	"agent_job":       "Agent 岗位配置",
	"agentjob":        "Agent 岗位配置",
	"agent_policies":  "权限策略",
	"agent_policy":    "权限策略",
	"agentpolicy":     "权限策略",
	"skills":          "技能库",
	"skill":           "技能库",
	"skill_library":   "技能库",
	"agents":          "Agent",
	"connectors":      "连接器",
	"connector":       "连接器",
	"objects":         "数据对象",
	"object_types":    "数据对象",
	"any_job_execute": "至少一个岗位进入执行阶段",
}

// cosHumanOnboardingChecklistLabel 四件套盘点项：去掉英文括号标识，Agent 编制 → Agent 岗位配置。
func cosHumanOnboardingChecklistLabel(key, label string) string {
	clean := strings.TrimSpace(cosHumanChecklistParenRe.ReplaceAllString(strings.TrimSpace(label), ""))
	clean = strings.NewReplacer(
		"Agent 编制", "Agent 岗位配置",
		"Agent编制", "Agent 岗位配置",
		"至少一个 job 到达 execute", "至少一个岗位进入执行阶段",
		"job", "岗位",
		"execute", "执行",
		"propose", "建议",
		"observe", "观察",
		"autonomous", "自治",
	).Replace(clean)
	clean = strings.TrimSpace(clean)
	if clean != "" && (cosHumanHasHan(clean) || strings.Contains(strings.ToLower(clean), "agent")) {
		return clean
	}
	if v, ok := cosHumanChecklistKeyDict[strings.ToLower(strings.TrimSpace(key))]; ok {
		return v
	}
	if clean != "" && !cosHumanIDLike(clean) && !strings.Contains(clean, "_") {
		return clean
	}
	return "盘点项"
}

// cosHumanOnboardingStageLabel 阶段中文名（不露 observe/propose/execute/autonomous）。
func cosHumanOnboardingStageLabel(stage string) string {
	switch strings.ToLower(strings.TrimSpace(stage)) {
	case "observe":
		return "观察"
	case "propose":
		return "建议"
	case "execute":
		return "执行"
	case "autonomous":
		return "自治"
	case "":
		return "未开始"
	}
	s := strings.TrimSpace(stage)
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "其他阶段"
}

// cosHumanOnboardingGateKeyLabel 证据门槛指标中文名（不露 shadow_match_rate 等键名）。
func cosHumanOnboardingGateKeyLabel(key string) string {
	k := strings.ToLower(strings.TrimSpace(key))
	switch k {
	case "shadow_match_rate":
		return "影子匹配率"
	case "approval_rate":
		return "审批通过率"
	case "exception_rate":
		return "异常率"
	}
	if v, ok := cosHumanKeyDict[k]; ok {
		return v
	}
	if cosHumanHasHan(key) {
		return key
	}
	return "证据指标"
}

func cosHumanGateOpLabel(op string) string {
	switch strings.TrimSpace(op) {
	case ">=", "≥":
		return "≥"
	case "<=", "≤":
		return "≤"
	case ">":
		return ">"
	case "<":
		return "<"
	case "=", "==":
		return "="
	}
	return "需满足"
}

func cosHumanOnboardingRatePct(v float64) string {
	p := v * 100
	if p == float64(int64(p)) {
		return strconv.FormatInt(int64(p), 10) + "%"
	}
	return strconv.FormatFloat(p, 'f', -1, 64) + "%"
}

// cosHumanOnboardingGateText 门槛一句：影子匹配率 ≥ 90% / 异常率 ≤ 5%。
func cosHumanOnboardingGateText(key, op string, threshold float64) string {
	return cosHumanOnboardingGateKeyLabel(key) + " " + cosHumanGateOpLabel(op) + " " + cosHumanOnboardingRatePct(threshold)
}

var cosHumanGateExprRe = regexp.MustCompile(`\b(shadow_match_rate|approval_rate|exception_rate)\b\s*(>=|<=|≥|≤|>|<)\s*([0-9]+(?:\.[0-9]+)?)`)
var cosHumanGateKeyWordRe = regexp.MustCompile(`\b(shadow_match_rate|approval_rate|exception_rate)\b`)

// cosHumanOnboardingGateExprText 闸门表达式串 → 中文（shadow_match_rate >= 0.9 → 影子匹配率 ≥ 90%）。
func cosHumanOnboardingGateExprText(s string) string {
	t := strings.TrimSpace(s)
	if t == "" {
		return ""
	}
	t = cosHumanGateExprRe.ReplaceAllStringFunc(t, func(m string) string {
		sub := cosHumanGateExprRe.FindStringSubmatch(m)
		if len(sub) < 4 {
			return m
		}
		v, err := strconv.ParseFloat(sub[3], 64)
		if err != nil {
			return cosHumanOnboardingGateKeyLabel(sub[1]) + " " + cosHumanGateOpLabel(sub[2]) + " " + sub[3]
		}
		if v <= 1 {
			return cosHumanOnboardingGateKeyLabel(sub[1]) + " " + cosHumanGateOpLabel(sub[2]) + " " + cosHumanOnboardingRatePct(v)
		}
		return cosHumanOnboardingGateKeyLabel(sub[1]) + " " + cosHumanGateOpLabel(sub[2]) + " " + sub[3]
	})
	t = cosHumanGateKeyWordRe.ReplaceAllStringFunc(t, cosHumanOnboardingGateKeyLabel)
	t = strings.NewReplacer(">=", "≥", "<=", "≤", "{", "", "}", "", "\"", "").Replace(t)
	t = cosHumanBoolWordRe.ReplaceAllStringFunc(t, func(w string) string {
		if w == "true" {
			return "是"
		}
		return "否"
	})
	return strings.TrimSpace(cosHumanLabelText(t))
}

func cosHumanGateMetricBase(key string) (base, op string, ok bool) {
	k := strings.ToLower(strings.TrimSpace(key))
	switch {
	case strings.HasPrefix(k, "min_"):
		base, op = strings.TrimPrefix(k, "min_"), ">="
	case strings.HasPrefix(k, "max_"):
		base, op = strings.TrimPrefix(k, "max_"), "<="
	default:
		base = k
	}
	switch base {
	case "shadow_match_rate", "approval_rate":
		if op == "" {
			op = ">="
		}
		return base, op, true
	case "exception_rate":
		if op == "" {
			op = "<="
		}
		return base, op, true
	}
	return "", "", false
}

func cosHumanFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case json.Number:
		if f, err := x.Float64(); err == nil {
			return f, true
		}
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil {
			return f, true
		}
	}
	return 0, false
}

func cosHumanScalarText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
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
	case json.Number:
		return x.String()
	}
	return ""
}

func cosHumanMapOf(v any) map[string]any {
	if m, ok := v.(map[string]any); ok && len(m) > 0 {
		return m
	}
	return nil
}

func cosHumanIsStageKey(k string) bool {
	switch strings.ToLower(strings.TrimSpace(k)) {
	case "observe", "propose", "execute", "autonomous":
		return true
	}
	return false
}

func cosHumanOnboardingGateValueText(key string, v any) string {
	if m := cosHumanMapOf(v); m != nil {
		return cosHumanOnboardingGateMapText(m)
	}
	if f, ok := cosHumanFloat(v); ok {
		if base, op, okm := cosHumanGateMetricBase(key); okm {
			return cosHumanOnboardingGateKeyLabel(base) + " " + cosHumanGateOpLabel(op) + " " + cosHumanOnboardingRatePct(f)
		}
		if f >= 0 && f <= 1 {
			return cosHumanOnboardingRatePct(f)
		}
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	if s, ok := v.(string); ok {
		return cosHumanOnboardingGateExprText(s)
	}
	if s := cosHumanScalarText(v); s != "" {
		return cosHumanOnboardingGateExprText(s)
	}
	return ""
}

func cosHumanOnboardingGateMapText(m map[string]any) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		kl := strings.ToLower(strings.TrimSpace(k))
		if cosHumanIsStageKey(kl) {
			if txt := cosHumanOnboardingGateValueText(kl, m[k]); txt != "" {
				parts = append(parts, cosHumanOnboardingStageLabel(kl)+"："+txt)
			}
			continue
		}
		if base, op, ok := cosHumanGateMetricBase(kl); ok {
			if f, okf := cosHumanFloat(m[k]); okf {
				parts = append(parts, cosHumanOnboardingGateKeyLabel(base)+" "+cosHumanGateOpLabel(op)+" "+cosHumanOnboardingRatePct(f))
				continue
			}
			if txt := cosHumanOnboardingGateValueText(kl, m[k]); txt != "" {
				parts = append(parts, cosHumanOnboardingGateKeyLabel(base)+"："+txt)
			}
			continue
		}
		lbl := cosHumanKeyLabelOrTerm(k)
		if lbl == "" {
			continue
		}
		if txt := cosHumanOnboardingGateValueText(kl, m[k]); txt != "" && txt != "暂无" {
			parts = append(parts, lbl+"："+txt)
		}
	}
	return strings.Join(parts, "；")
}

func cosHumanOnboardingGateLines(g any) []string {
	if m := cosHumanMapOf(g); m != nil {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make([]string, 0, len(keys))
		for _, k := range keys {
			kl := strings.ToLower(strings.TrimSpace(k))
			if cosHumanIsStageKey(kl) {
				if txt := cosHumanOnboardingGateValueText(kl, m[k]); txt != "" {
					out = append(out, "闸门条件（"+cosHumanOnboardingStageLabel(kl)+"）："+txt)
				}
				continue
			}
			if base, op, ok := cosHumanGateMetricBase(kl); ok {
				if f, okf := cosHumanFloat(m[k]); okf {
					out = append(out, "闸门条件："+cosHumanOnboardingGateKeyLabel(base)+" "+cosHumanGateOpLabel(op)+" "+cosHumanOnboardingRatePct(f))
				} else if txt := cosHumanOnboardingGateValueText(kl, m[k]); txt != "" {
					out = append(out, "闸门条件（"+cosHumanOnboardingGateKeyLabel(base)+"）："+txt)
				}
				continue
			}
			lbl := cosHumanKeyLabelOrTerm(k)
			if lbl == "" {
				continue
			}
			if txt := cosHumanOnboardingGateValueText(kl, m[k]); txt != "" && txt != "暂无" {
				out = append(out, "闸门条件（"+lbl+"）："+txt)
			}
		}
		if len(out) > 0 {
			return out
		}
		if s := cosHumanOnboardingGateMapText(m); s != "" {
			return []string{"闸门条件：" + s}
		}
		return nil
	}
	if s, ok := g.(string); ok {
		if t := strings.TrimSpace(s); t != "" {
			return []string{"闸门条件：" + cosHumanOnboardingGateExprText(t)}
		}
		return nil
	}
	if s := cosHumanScalarText(g); s != "" {
		return []string{"闸门条件：" + s}
	}
	return nil
}

var cosHumanDiffKindDict = map[string]string{
	"missing_in_source": "源端缺失",
	"missing_in_os":     "系统缺失",
	"extra_in_source":   "源端多出",
	"extra_in_os":       "系统多出",
	"status_mismatch":   "状态不一致",
	"amount_mismatch":   "金额不一致",
	"time_mismatch":     "时间不一致",
	"field_mismatch":    "字段不一致",
	"content_mismatch":  "内容不一致",
	"missing":           "缺失",
	"mismatch":          "不一致",
	"other":             "其他差异",
}

func cosHumanDiffKindLabel(k string) string {
	key := strings.ToLower(strings.TrimSpace(k))
	if v, ok := cosHumanDiffKindDict[key]; ok {
		return v
	}
	if cosHumanHasHan(k) {
		return k
	}
	if v := cosHumanTerm(key); v != "" {
		return v
	}
	return "其他差异"
}

// cosHumanOnboardingEvidenceLines 阶段证据 map → 结构化中文摘要行（日期/差异数/差异分布/闸门条件等）。
func cosHumanOnboardingEvidenceLines(ev map[string]any) []string {
	if len(ev) == 0 {
		return nil
	}
	lines := make([]string, 0, 8)
	seen := map[string]bool{}
	if v, ok := ev["day"]; ok {
		seen["day"] = true
		if s, ok := cosHumanEpochMsValue(v); ok {
			lines = append(lines, "日期："+s)
		} else if s := cosHumanScalarText(v); s != "" {
			if iso := cosHumanDateTime(s); iso != "" {
				s = iso
			}
			lines = append(lines, "日期："+s)
		}
	}
	if v, ok := ev["diff_count"]; ok {
		seen["diff_count"] = true
		if s := cosHumanScalarText(v); s != "" {
			lines = append(lines, "差异数："+s+" 条")
		}
	}
	if v, ok := ev["diff_kinds"]; ok {
		seen["diff_kinds"] = true
		if m := cosHumanMapOf(v); m != nil {
			keys := make([]string, 0, len(m))
			for k := range m {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			parts := make([]string, 0, len(keys))
			for _, k := range keys {
				if s := cosHumanScalarText(m[k]); s != "" {
					parts = append(parts, cosHumanDiffKindLabel(k)+" "+s+" 条")
				}
			}
			if len(parts) > 0 {
				lines = append(lines, "差异分布："+strings.Join(parts, "、"))
			}
		}
	}
	if v, ok := ev["gate"]; ok {
		seen["gate"] = true
		lines = append(lines, cosHumanOnboardingGateLines(v)...)
	}
	for _, key := range []string{"shadow_match_rate", "approval_rate", "exception_rate"} {
		if v, ok := ev[key]; ok {
			seen[key] = true
			if f, ok := cosHumanFloat(v); ok {
				lines = append(lines, cosHumanOnboardingGateKeyLabel(key)+"："+cosHumanOnboardingRatePct(f))
			} else if s := cosHumanScalarText(v); s != "" {
				lines = append(lines, cosHumanOnboardingGateKeyLabel(key)+"："+cosHumanOnboardingGateExprText(s))
			}
		}
	}
	if v, ok := ev["source"]; ok {
		seen["source"] = true
		if s, ok := v.(string); ok {
			if t := cosHumanDataText(s); t != "" && t != "暂无" {
				lines = append(lines, "来源："+t)
			}
		}
	}
	if v, ok := ev["actor"]; ok {
		seen["actor"] = true
		if s := cosHumanScalarText(v); s != "" {
			lines = append(lines, "操作人："+s)
		}
	}
	if v, ok := ev["note"]; ok {
		seen["note"] = true
		if s := cosHumanScalarText(v); s != "" {
			if t := cosHumanPlainInline(s); t != "" {
				lines = append(lines, "备注："+t)
			}
		}
	}
	keys := make([]string, 0, len(ev))
	for k := range ev {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if seen[strings.ToLower(k)] || seen[k] {
			continue
		}
		lbl := cosHumanKeyLabelOrTerm(k)
		if lbl == "" {
			continue
		}
		val := cosHumanKeyValueText(k, ev[k])
		if val == "" || val == "暂无" {
			continue
		}
		lines = append(lines, lbl+"："+val)
	}
	if len(lines) == 0 {
		return []string{"证据明细见技术详情"}
	}
	return lines
}

// cosHumanOnboardingRoleLabel 开通向导的岗位/Agent 角色中文名（role=operations → 运营）。
func cosHumanOnboardingRoleLabel(role string) string {
	s := strings.TrimSpace(role)
	if s == "" {
		return "未指定角色"
	}
	switch strings.ToLower(s) {
	case "reconciliation", "reconcile":
		return "对账"
	case "fulfillment", "fulfill":
		return "履约"
	case "finance":
		return "财务"
	case "supply", "supply_manager":
		return "供应"
	case "warehouse":
		return "仓管"
	case "dispatch":
		return "调度"
	case "customer_service", "support":
		return "客服"
	case "sales":
		return "销售"
	case "audit":
		return "审计"
	case "owner", "ops", "operations", "viewer", "guest", "admin", "platform_admin":
		return cosHumanRole(s)
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "其他角色"
}

// cosHumanJobKeyLabel 岗位模板 key → 中文岗位名（原 key 只放技术详情）。
func cosHumanJobKeyLabel(key string) string {
	s := strings.TrimSpace(key)
	if s == "" {
		return "岗位"
	}
	switch strings.ToLower(s) {
	case "reconciliation", "reconcile":
		return "对账岗"
	case "fulfillment":
		return "履约岗"
	case "finance":
		return "财务岗"
	case "operations", "ops":
		return "运营岗"
	case "supply", "supply_manager":
		return "供应岗"
	case "warehouse":
		return "仓管岗"
	case "dispatch":
		return "调度岗"
	case "customer_service", "support":
		return "客服岗"
	}
	if cosHumanHasHan(s) {
		return s
	}
	return "值班岗位"
}

// ---- 运维与智能：诊断文字去技术化 ----

var cosHumanOpsModelRe = regexp.MustCompile(`(?i)\b(?:qwen|deepseek|gpt|claude|llama|gemini|glm|kimi|doubao)[a-z0-9_.-]*`)
var cosHumanOpsPathRe = regexp.MustCompile(`(?:[A-Za-z0-9_.-]+/)+[A-Za-z0-9_.-]+\.(?:jsonl|json|log|txt|md)`)
var cosHumanOpsRunWordRe = regexp.MustCompile(`\bRun\b`)
var cosHumanOpsOtherRe = regexp.MustCompile(`\b(other|unknown)\b`)

// cosHumanOpsText 可观测诊断/复盘文案 → 主文案中文（trace_id/模型 ID/路径等留给技术详情）。
func cosHumanOpsText(raw, model string) string {
	t := strings.TrimSpace(raw)
	if t == "" {
		return ""
	}
	if m := strings.TrimSpace(model); m != "" {
		t = strings.ReplaceAll(t, m, "模型")
	}
	t = strings.NewReplacer(
		"trace_id", "链路编号",
		"trace id", "链路编号",
		"evals/harness/failures.jsonl", "评测失败记录",
		"evals/harness", "评测记录",
		"harness", "评测",
		"AgentRun", "智能体运行",
		"AgentStep", "运行步骤",
		"regression_ref", "回归引用",
		"failures.jsonl", "失败记录",
		"jsonl", "记录",
	).Replace(t)
	t = cosHumanOpsPathRe.ReplaceAllString(t, "诊断记录")
	t = cosHumanOpsModelRe.ReplaceAllString(t, "模型")
	t = cosHumanOpsRunWordRe.ReplaceAllString(t, "运行")
	t = cosHumanOpsOtherRe.ReplaceAllStringFunc(t, func(w string) string {
		if strings.EqualFold(w, "unknown") {
			return "未知"
		}
		return "其他"
	})
	t = cosHumanLabelText(t)
	return strings.TrimSpace(t)
}

// ---- 第二批 B2-B1：数据源/连接器/订单监控/学习闭环/决策账/专有智能账 ----

var cosHumanLangBotRe = regexp.MustCompile(`(?i)\blangbot\b`)
var cosHumanWebhookRe = regexp.MustCompile(`(?i)\bwebhook\b`)
var cosHumanShadowRe = regexp.MustCompile(`(?i)\bshadow\b`)
var cosHumanEnforceRe = regexp.MustCompile(`(?i)\benforce\b`)
var cosHumanShadowSwitchRe = regexp.MustCompile(`\s*[，,；;…~\-]*\s*(?:切|切换至|切换为|切成|切到|->|→)\s*强制拦截`)
var cosHumanOrderTagRe = regexp.MustCompile(`\[(?:WLZT|WL)\]`)
var cosHumanSlashCodeRe = regexp.MustCompile(`\b[A-Z][A-Z0-9_]*(?:/[A-Z][A-Z0-9_]*)+\b`)
var cosHumanLowerSeverityRe = regexp.MustCompile(`\b(?:low_medium|warning|warn|high|medium|low|error|critical|info)\b`)
var cosHumanKVAsciiRe = regexp.MustCompile(`\b([A-Za-z_][A-Za-z0-9_]*)=([^\s·,，;；]+)`)
var cosHumanKVHanRe = regexp.MustCompile(`([\p{Han}]+)=([^\s·,，;；]+)`)
var cosHumanDottedWordRe = regexp.MustCompile(`\b[a-z][a-z0-9_]*(?:\.[a-z][a-z0-9_]*)+\b`)
var cosHumanUSRIDRe = regexp.MustCompile(`\bUSR-[A-Za-z0-9]+\b`)

var cosHumanLowerSeverityDict = map[string]string{
	"low_medium": "中低",
	"low":        "低",
	"medium":     "中",
	"high":       "高",
	"warn":       "警告",
	"warning":    "警告",
	"error":      "严重",
	"critical":   "紧急",
	"info":       "提示",
}

// cosHumanSourcePluginName 插件 ID → 中文业务名（原 ID 只放技术详情）。
func cosHumanSourcePluginName(id, name string) string {
	pid := strings.ToLower(strings.TrimSpace(id))
	switch pid {
	case "aichat":
		return "AI 对话插件"
	case "shengbao-waylink":
		return "盛包 WayLink 同步"
	case "langbot":
		return "聊天机器人"
	}
	n := cosHumanSourceMixedText(name)
	if n != "" && cosHumanHasHan(n) {
		return n
	}
	return "其他插件"
}

// cosHumanSourceMixedText 数据源/连接器说明里的中英混排 → 中文白话（原文留给技术详情）。
func cosHumanSourceMixedText(raw string) string {
	t := strings.TrimSpace(raw)
	if t == "" {
		return ""
	}
	t = strings.NewReplacer(
		"shengbao-waylink", "盛包 WayLink 同步",
		"aichat", "AI 对话插件",
		"PACKAGING_BASE_URL", "包装服务接口地址",
		"PACKAGING_TIMEOUT_SECONDS", "包装服务超时秒数",
		"base_url", "接口地址",
		"Work Ledger", "工作账本",
		"work ledger", "工作账本",
		"work-ledger", "工作账本",
	).Replace(t)
	t = cosHumanLangBotRe.ReplaceAllString(t, "聊天机器人")
	t = cosHumanWebhookRe.ReplaceAllString(t, "回调通知")
	t = cosHumanShadowRe.ReplaceAllString(t, "影子运行")
	t = cosHumanEnforceRe.ReplaceAllString(t, "强制拦截")
	t = strings.ReplaceAll(t, "影子运行 对账", "影子对账")
	t = strings.ReplaceAll(t, "影子运行对账", "影子对账")
	t = cosHumanShadowSwitchRe.ReplaceAllString(t, "后切换为强制拦截")
	t = cosHumanLabelText(t)
	return strings.TrimSpace(t)
}

// cosHumanSourceSummary 说明文字的中文主文案摘要；有技术原文/混排时 fold=true（原文放技术详情）。
func cosHumanSourceSummary(raw string) (string, bool) {
	t := strings.TrimSpace(raw)
	if t == "" {
		return "", false
	}
	low := strings.ToLower(t)
	if strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[") {
		return cosHumanDetailSummary(t)
	}
	if strings.Contains(low, "http://") || strings.Contains(low, "https://") {
		return cosHumanDetailSummary(t)
	}
	tr := strings.TrimSpace(cosHumanSourceMixedText(t))
	if tr != "" && tr != t && cosHumanHasHan(tr) {
		return tr, true
	}
	if tr != "" && tr != t && !cosHumanHasHan(tr) {
		return cosHumanDetailSummary(t)
	}
	return cosHumanDetailSummary(t)
}

// cosHumanWorkLedgerReasonText 工作账本灰度原因的人话中文（原值留给技术详情）。
func cosHumanWorkLedgerReasonText(raw string) string {
	t := strings.TrimSpace(cosHumanSourceMixedText(raw))
	if t == "" {
		return ""
	}
	return t
}

// cosHumanConnectorCardName 连接器卡片主标题（中文名；原连接器 ID 放技术详情）。
func cosHumanConnectorCardName(id, name string) string {
	n := strings.TrimSpace(cosHumanSourceMixedText(name))
	if n != "" && cosHumanHasHan(n) {
		return n
	}
	switch strings.ToLower(strings.TrimSpace(id)) {
	case "packaging-source":
		return "包装客户源"
	case "langbot":
		return "聊天机器人"
	}
	return "连接器"
}

// cosHumanOperatorLabel 操作人/执行账号显示：可读成员名，否则把 USR 编号弱化成「操作人编号…」。
func cosHumanOperatorLabel(id string) string {
	s := strings.TrimSpace(id)
	if s == "" {
		return ""
	}
	if it, ok := cosMemberCache.items[s]; ok {
		if n := strings.TrimSpace(it.DisplayName); n != "" {
			return n
		}
		if e := strings.TrimSpace(it.Email); e != "" {
			return e
		}
	}
	switch strings.ToLower(s) {
	case "bot":
		return "自动任务"
	case "system":
		return "系统"
	case "console":
		return "控制台"
	case "owner":
		return "所有者"
	case "ops", "operations":
		return "运营"
	case "viewer":
		return "只读"
	}
	if strings.HasPrefix(strings.ToLower(s), "usr-") {
		return "操作人编号…"
	}
	if strings.Contains(s, "@") && !strings.Contains(s, " ") {
		return s
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	if cosHumanIDLike(s) {
		return s
	}
	return "其他人员"
}

// cosHumanDecisionActionDict 决策账/专有智能账点分动作 → 中文业务名（原值只放技术详情）。
var cosHumanDecisionActionDict = map[string]string{
	"shengbao.purge_objects":                     "清理盛包对象",
	"shengbao.rule_settings":                     "审批规则设置",
	"shengbao.business_action":                   "业务操作",
	"shengbao.business_action.receivable_adjust": "补应收/改账",
	"shengbao.business_action.external_followup": "对外发送/跟进",
	"rule_set.change":                            "规则集变更",
	"reconcile.backfill_missing":                 "补漏补账",
	"decision.outcome.recorded":                  "决策结果回写",
	"decision.outcome":                           "决策结果回写",
	"platform.capability.invoke":                 "能力/工具调用",
	"platform.reconcile.backfill_missing":        "平台补漏补账",
	"platform.group_swap":                        "整组换车",
	"platform.align_day":                         "对账对齐",
	"platform.plan_tune":                         "计划调整",
	"platform.retire_vehicle":                    "车辆退役",
	"platform.change_vehicle":                    "车辆变更",
	"slack.workflows.update":                     "工作流程变更",
	"workflow.custom":                            "自定义流程",
	"workflow.reconcile":                         "对账流程",
}

var cosHumanCapabilityNameDict = map[string]string{
	"shengbao.change_order_decide": "改交期决策能力",
	"shengbao.purge_decide":        "清理判定能力",
	"shengbao.change_order":        "改交期能力",
}

// cosHumanDecisionActionLabel 动作名中文业务名；未知点分动作给中文概述（不露英文 code）。
func cosHumanDecisionActionLabel(action string) string {
	s := strings.TrimSpace(action)
	if s == "" {
		return "业务操作"
	}
	if v, ok := cosHumanDecisionActionDict[s]; ok {
		return v
	}
	low := strings.ToLower(s)
	if v, ok := cosHumanDecisionActionDict[low]; ok {
		return v
	}
	if strings.Contains(low, ".") {
		switch {
		case strings.HasPrefix(low, "shengbao."):
			return "盛包业务操作"
		case strings.HasPrefix(low, "platform."):
			return "平台操作"
		case strings.HasPrefix(low, "reconcile."):
			return "对账处理"
		case strings.HasPrefix(low, "rule_set."), strings.HasPrefix(low, "rules."):
			return "规则变更"
		case strings.HasPrefix(low, "decision."):
			return "决策记录"
		case strings.HasPrefix(low, "workflow."):
			return "流程操作"
		case strings.HasPrefix(low, "slack."):
			return "协作变更"
		}
		return "业务动作"
	}
	if cosHumanHasHan(s) {
		return s
	}
	return "业务操作"
}

// cosHumanCapabilityName 能力标识 → 中文名（版本另显示；原标识放技术详情）。
func cosHumanCapabilityName(name string) string {
	s := strings.TrimSpace(name)
	if s == "" {
		return "决策能力"
	}
	if v, ok := cosHumanCapabilityNameDict[s]; ok {
		return v
	}
	if v, ok := cosHumanCapabilityNameDict[strings.ToLower(s)]; ok {
		return v
	}
	if cosHumanHasHan(s) {
		return s
	}
	return "决策能力"
}

// cosHumanCapabilityStatusText 能力状态：优先用后端中文 status_label，否则中文映射。
func cosHumanCapabilityStatusText(status, label string) string {
	if l := strings.TrimSpace(label); l != "" && cosHumanHasHan(l) {
		return l
	}
	return cosHumanCapabilityStatusLabel(status)
}

// cosHumanDecisionStatusLabel 决策结果状态中文（approved→已通过 等）。
func cosHumanDecisionStatusLabel(status string) string {
	s := strings.TrimSpace(status)
	if s == "" {
		return "无结果状态"
	}
	switch strings.ToLower(s) {
	case "approved", "accepted":
		return "已通过"
	case "rejected":
		return "已驳回"
	case "pending":
		return "待审批"
	case "failed":
		return "失败"
	case "expired":
		return "已过期"
	case "cancelled", "canceled":
		return "已取消"
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	if cosHumanHasHan(s) {
		return s
	}
	return "其他状态"
}

// cosHumanExceptionLabel 异常类别/斜杠 code（EXCEPTION/MANUAL_SIGN_SKIP 等）→ 中文业务名。
func cosHumanExceptionLabel(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	parts := strings.Split(s, "/")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if v, ok := cosHumanExceptionDict[p]; ok {
			out = append(out, v)
			continue
		}
		if v := cosHumanTerm(p); v != "" {
			out = append(out, v)
			continue
		}
		if cosHumanHasHan(p) {
			out = append(out, p)
			continue
		}
		out = append(out, "其他异常")
	}
	if len(out) == 0 {
		return "其他异常"
	}
	return strings.Join(out, " · ")
}

var cosHumanExceptionDict = map[string]string{
	"EXCEPTION":        "异常",
	"MANUAL_SIGN_SKIP": "人工跳过签收",
	"MANUAL_SIGN":      "人工签收",
	"SIGN_SKIP":        "跳过签收",
	"SIGN_TIMEOUT":     "签收超时",
	"OVERDUE":          "超期",
	"LOW_STOCK":        "库存不足",
	"PRESALE":          "预售",
	"DELAY":            "延误",
	"TASK_DELAY":       "任务延误",
	"LOW_BATTERY":      "电量低",
	"WLZT":             "物流状态",
	"WL":               "物流",
}

// cosHumanKVValueText k=v 里的值 → 中文（不露 USR/英文状态、执行核验等内部码）。
func cosHumanKVValueText(key, v string) string {
	s := strings.TrimSpace(v)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "USR-") {
		return cosHumanOperatorLabel(s)
	}
	if strings.Contains(s, ".") && cosHumanDottedWordRe.MatchString(s) {
		if v2, ok := cosHumanDecisionActionDict[s]; ok {
			return v2
		}
		if v2, ok := cosHumanCapabilityNameDict[s]; ok {
			return v2
		}
		if cosHumanHasHan(s) {
			return s
		}
		return cosHumanDecisionActionLabel(s)
	}
	switch strings.ToLower(s) {
	case "approved":
		return "已通过"
	case "rejected":
		return "已驳回"
	case "pending":
		return "待审批"
	case "failed":
		return "失败"
	case "execution_verification":
		return "执行核验"
	case "approval":
		return "审批决策"
	case "auto_dispatch":
		return "非例行自动派车"
	case "true":
		return "是"
	case "false":
		return "否"
	case "null", "<nil>", "nil":
		return "暂无"
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	if cosHumanHasHan(s) {
		return cosHumanLabelText(s)
	}
	if cosHumanIDLike(s) {
		return s
	}
	if strings.Contains(s, "/") {
		return cosHumanExceptionLabel(s)
	}
	if strings.Contains(s, "_") || cosHumanUpperTokenRe.MatchString(s) {
		return "详见技术详情"
	}
	return s
}

// cosHumanKVText 把文案里的 k=v 片段转成「中文标签：中文值」（不吐原始 key）。
func cosHumanKVText(raw string) string {
	t := strings.TrimSpace(raw)
	if t == "" {
		return ""
	}
	conv := func(key, val string) (string, bool) {
		lbl := cosHumanKeyLabel(key)
		if lbl == "" {
			lbl = cosHumanTerm(key)
		}
		v := cosHumanKVValueText(key, val)
		if lbl != "" {
			if v == "" {
				return lbl, true
			}
			return lbl + "：" + v, true
		}
		if v != "" && cosHumanHasHan(v) {
			return v, true
		}
		if v != "" && v != "详见技术详情" && cosHumanIDLike(v) {
			return v, true
		}
		return "详见技术详情", true
	}
	t = cosHumanKVAsciiRe.ReplaceAllStringFunc(t, func(m string) string {
		sub := cosHumanKVAsciiRe.FindStringSubmatch(m)
		if len(sub) < 3 {
			return m
		}
		out, _ := conv(sub[1], sub[2])
		return out
	})
	t = cosHumanKVHanRe.ReplaceAllStringFunc(t, func(m string) string {
		sub := cosHumanKVHanRe.FindStringSubmatch(m)
		if len(sub) < 3 {
			return m
		}
		v := cosHumanKVValueText(sub[1], sub[2])
		if v == "" {
			return sub[1]
		}
		return sub[1] + "：" + v
	})
	return t
}

// cosHumanOrderMonitorText 订单监控页面文案：去内部标记、异常类别/严重级/字段名/枚举全部中文。
func cosHumanOrderMonitorText(raw string) string {
	t := strings.TrimSpace(raw)
	if t == "" {
		return ""
	}
	t = cosHumanOrderTagRe.ReplaceAllString(t, " ")
	t = strings.NewReplacer(
		"delivery_date/sign_status", "业务日期 / 签收状态",
		"delivery_date", "业务日期",
		"sign_status", "签收状态",
		"low_medium", "中低",
	).Replace(t)
	t = cosHumanSlashCodeRe.ReplaceAllStringFunc(t, cosHumanExceptionLabel)
	t = cosHumanKVText(t)
	t = cosHumanLowerSeverityRe.ReplaceAllStringFunc(t, func(w string) string {
		if v, ok := cosHumanLowerSeverityDict[w]; ok {
			return v
		}
		return w
	})
	t = cosHumanUpperTokenRe.ReplaceAllStringFunc(t, func(tok string) string {
		if cosHumanAllowedUpperRe.MatchString(tok) {
			return tok
		}
		if v, ok := cosHumanTermDict[tok]; ok {
			return v
		}
		if v, ok := cosHumanTermDict[strings.ToLower(tok)]; ok {
			return v
		}
		if len(tok) >= 4 && strings.Contains(tok, "_") {
			return "其他状态"
		}
		return tok
	})
	t = cosHumanSnakeTokenRe.ReplaceAllStringFunc(t, func(tok string) string {
		if v := cosHumanTerm(tok); v != "" {
			return v
		}
		if strings.Contains(tok, "_") {
			return "其他状态"
		}
		return tok
	})
	t = cosHumanLabelText(t)
	t = strings.Join(strings.Fields(t), " ")
	return strings.TrimSpace(t)
}

// cosHumanDecisionText 决策账/专有智能账/学习闭环里的技术文案 → 中文业务语言（原值留给技术详情）。
func cosHumanDecisionText(raw string) string {
	t := strings.TrimSpace(raw)
	if t == "" {
		return ""
	}
	t = strings.NewReplacer(
		"shengbao-waylink", "盛包 WayLink 同步",
		"aichat", "AI 对话插件",
	).Replace(t)
	t = cosHumanDottedWordRe.ReplaceAllStringFunc(t, func(tok string) string {
		if v, ok := cosHumanDecisionActionDict[tok]; ok {
			return v
		}
		if v, ok := cosHumanCapabilityNameDict[tok]; ok {
			return v
		}
		return cosHumanDecisionActionLabel(tok)
	})
	t = cosHumanUSRIDRe.ReplaceAllStringFunc(t, cosHumanOperatorLabel)
	t = regexp.MustCompile(`\bbot\b`).ReplaceAllString(t, "自动任务")
	t = cosHumanSnakeTokenRe.ReplaceAllStringFunc(t, func(tok string) string {
		if v := cosHumanTerm(tok); v != "" {
			return v
		}
		if strings.Contains(tok, "_") {
			return "其他事项"
		}
		return tok
	})
	t = cosHumanKVText(t)
	t = cosHumanOrderMonitorText(t)
	return strings.TrimSpace(t)
}

// cosHumanLedgerCompletenessText 留痕完整度：中文标签 + 解释（50% → 留痕完整度 50%（部分留痕））。
func cosHumanLedgerCompletenessText(pct float64) string {
	p := int(pct*100 + 0.5)
	if p < 0 {
		p = 0
	}
	if p > 100 {
		p = 100
	}
	level := "留痕齐全"
	switch {
	case p <= 0:
		level = "未见留痕"
	case p < 50:
		level = "留痕较少"
	case p < 95:
		level = "部分留痕"
	}
	return fmt.Sprintf("留痕完整度 %d%%（%s）", p, level)
}

// cosHumanLedgerMissingLabel 缺失要素 key → 中文名（不露 rationale/alternatives 等英文字段）。
func cosHumanLedgerMissingLabel(key string) string {
	k := strings.ToLower(strings.TrimSpace(key))
	switch k {
	case "context":
		return "当时需求与资源状态"
	case "rationale":
		return "决策理由"
	case "process":
		return "执行过程"
	case "outcome":
		return "实际结果"
	case "feedback":
		return "人工处理与反馈"
	case "alternatives":
		return "替代方案"
	case "cost_cents":
		return "成本"
	case "duration_seconds":
		return "完成时长"
	case "quality":
		return "质量"
	}
	if v := cosHumanKeyLabel(k); v != "" {
		return v
	}
	if cosHumanHasHan(key) {
		return key
	}
	return "其他要素"
}

// cosHumanLedgerMissingText 缺失列表 → 中文顿号串。
func cosHumanLedgerMissingText(missing []string) string {
	parts := make([]string, 0, len(missing))
	seen := map[string]bool{}
	for _, m := range missing {
		lbl := cosHumanLedgerMissingLabel(m)
		if lbl == "" || seen[lbl] {
			continue
		}
		seen[lbl] = true
		parts = append(parts, lbl)
	}
	return strings.Join(parts, "、")
}

// cosHumanLedgerNoteText 决策账口径/说明文案中文化（excluded.expired_approvals 等字段不改写原文）。
func cosHumanLedgerNoteText(raw string) string {
	t := strings.TrimSpace(raw)
	if t == "" {
		return ""
	}
	t = strings.NewReplacer(
		"未回写为 null，不编造。", "未回写项留空，不编造数字。",
		"null 不编造", "留空不编造",
		"excluded.expired_approvals", "已排除的过期审批数",
		"excluded.auto_dispatch_routine_runs", "已排除的例行派车空跑数",
		"element_coverage", "六要素覆盖",
		"outcome_writeback", "结果回写",
		"decision_cases", "决策案例",
		"decision.outcome.recorded", "决策结果回写",
		"by_action", "按动作",
		"by_source", "按来源",
		"coverage_note", "口径说明",
		"completeness", "留痕完整度",
		"outcome_status", "结果状态",
		"writeback_count", "回写次数",
		"cost_cents", "成本",
		"duration_seconds", "完成时长",
		"exists", "存在",
	).Replace(t)
	t = regexp.MustCompile(`\bnull\b`).ReplaceAllString(t, "空值")
	t = cosHumanDecisionText(t)
	return strings.TrimSpace(t)
}

// cosHumanLearningScopeTitle 学习场景标题中文（场景 label 里的插件/动作 ID 不裸英文）。
func cosHumanLearningScopeTitle(label string) string {
	t := cosHumanDecisionText(label)
	if t == "" {
		return "学习场景"
	}
	return t
}

// cosHumanLearningFeatureValueText 学习特征值 → 中文业务值（8d+→8 天以上、factory_direct→工厂直发）。
func cosHumanLearningFeatureValueText(key string, v any) string {
	switch x := v.(type) {
	case bool:
		return cosHumanBool(x)
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return "暂无"
		}
		switch strings.ToLower(key) {
		case "delay_bucket":
			if strings.HasSuffix(s, "d+") {
				return strings.TrimSuffix(s, "d+") + " 天以上"
			}
			if strings.HasSuffix(s, "d") {
				return strings.TrimSuffix(s, "d") + " 天"
			}
		}
		if t := cosHumanTerm(s); t != "" {
			return t
		}
		if v2, ok := cosHumanDecisionActionDict[s]; ok {
			return v2
		}
		if cosHumanHasHan(s) {
			return cosHumanLabelText(s)
		}
		if cosHumanIDLike(s) {
			return s
		}
		return "详见技术详情"
	}
	if s := cosHumanDataText(v); s != "" && s != "暂无" {
		return s
	}
	return "详见技术详情"
}

// cosHumanLearningFeaturesText 学习试算特征 → 中文摘要（不出现 k=v）。
func cosHumanLearningFeaturesText(fs map[string]any) string {
	keys := make([]string, 0, len(fs))
	for k := range fs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		lbl := cosHumanKeyLabel(k)
		if lbl == "" {
			lbl = cosHumanTerm(k)
		}
		if lbl == "" {
			switch strings.ToLower(k) {
			case "rule_id":
				lbl = "规则"
			case "mode_class":
				lbl = "模式分类"
			case "delay_bucket":
				lbl = "延期档位"
			default:
				lbl = "其他特征"
			}
		}
		parts = append(parts, lbl+" "+cosHumanLearningFeatureValueText(k, fs[k]))
	}
	return strings.Join(parts, " · ")
}

// ---- 技术详情折叠区（默认收起；点「查看技术详情」展开） ----

var cosTechOpenSt = map[string]bool{}

func cosHumanTechFold(c *ui.Context, p *theme.Palette, key, raw string) {
	cosHumanTechFoldWithLabel(c, p, key, "查看技术详情", raw)
}

// cosHumanTechFoldWithLabel 技术详情折叠区（默认收起）；label 为空用默认「查看技术详情」。
func cosHumanTechFoldWithLabel(c *ui.Context, p *theme.Palette, key, label, raw string) {
	k := "tech-" + key
	open := cosTechOpenSt[k]
	lbl := label
	if lbl == "" {
		lbl = "查看技术详情"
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

// ---- 应用管理审核（2026-12-30）：Pydantic/后端英文校验错误 → 中文主文案（映射追加区，只增不改） ----

var cosHumanPydanticMinRe = regexp.MustCompile(`(?i)string should have at least (\d+) characters?`)
var cosHumanPydanticMaxRe = regexp.MustCompile(`(?i)string should have at most (\d+) characters?`)
var cosHumanPydanticValueRe = regexp.MustCompile(`(?i)value error,\s*(.*)`)

// cosHumanPydanticSummary 把 Pydantic v2 校验错误与后端常见英文 detail 转成中文主文案；
// 无匹配返回空（调用方走原有兜底）。真值来源：POST /slack/apps、/app-governance/requests、
// /app-plugins/{id}/capabilities 等 422 响应（detail 为 msg 数组），以及
// INVALID_APP_SCOPES / SLACK_APP_NOT_FOUND 等 RFC7807 英文 detail。
func cosHumanPydanticSummary(raw string) string {
	if raw == "" {
		return ""
	}
	low := strings.ToLower(raw)
	if m := cosHumanPydanticValueRe.FindStringSubmatch(raw); len(m) > 1 {
		if rest := strings.TrimSpace(m[1]); rest != "" && cosHumanHasHan(rest) {
			return rest
		}
	}
	if strings.Contains(low, "input should be a valid list") {
		return "某项内容应为列表（可多项），请检查后重试"
	}
	if strings.Contains(low, "input should be a valid dictionary") || strings.Contains(low, "input should be a valid object") {
		return "某项内容应为键值对象，请检查后重试"
	}
	if strings.Contains(low, "input should be a valid string") || strings.Contains(low, "input should be a valid text") {
		return "某项内容应为文本，请检查后重试"
	}
	if strings.Contains(low, "input should be a valid integer") || strings.Contains(low, "input should be a valid number") {
		return "某项内容应为整数，请检查后重试"
	}
	if strings.Contains(low, "input should be a valid boolean") {
		return "某项内容应为是/否开关，请检查后重试"
	}
	if m := cosHumanPydanticMinRe.FindStringSubmatch(raw); len(m) > 1 {
		return "某项内容长度不足（至少 " + m[1] + " 字符），请检查后重试"
	}
	if m := cosHumanPydanticMaxRe.FindStringSubmatch(raw); len(m) > 1 {
		return "某项内容超出长度限制（最多 " + m[1] + " 字符），请检查后重试"
	}
	if strings.Contains(low, "field required") || strings.Contains(low, "missing") {
		return "缺少必填内容，请检查后重试"
	}
	if strings.Contains(low, "scopes must be a non-empty subset") {
		return "授权范围必须是该应用可申请权限的非空子集"
	}
	if strings.Contains(low, "bad scopes") {
		return "授权范围无效，请重新选择"
	}
	if strings.Contains(low, "unknown slack app") {
		return "未找到该应用（可能已被删除）"
	}
	if strings.Contains(low, "not allowed") || strings.Contains(low, "read_only_role") {
		return "只读账号不能执行写操作"
	}
	return ""
}

// ---- 数据同步审计 2026-12-30（追加区：数据源/连接器连接类错误的下一步中文）----

// cosHumanSourceConnDetail 数据源连接类原始错误 → 中文下一步文案。
// 覆盖 Python urllib / 证书 / 超时 / 拒绝连接 / HTTP 404/401/403 / 凭据过期等实测形态
// （本地 8011 实测 aichat 探测与同步返回 <urlopen error [SSL: CERTIFICATE_VERIFY_FAILED]…>）。
// 返回空串表示不识别，调用方回落原逻辑。注意：返回文案必须纯中文（cosHumanReadableChinese
// 会把带 SSL/timeout/http 等英文残留的主文案打回兜底）。
func cosHumanSourceConnDetail(raw string) string {
	low := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.Contains(low, "certificate verify failed") || strings.Contains(low, "[ssl") ||
		strings.Contains(low, "ssl handshake") || strings.Contains(low, "sslerror") ||
		strings.Contains(low, "certificate") && strings.Contains(low, "failed"):
		return "数据地址的证书校验失败（证书不受信任或已过期），请检查数据地址配置"
	case strings.Contains(low, "connection refused") || strings.Contains(low, "errno 61"):
		return "数据源拒绝连接，请检查地址与网络"
	case strings.Contains(low, "timed out") || strings.Contains(low, "timeout") || strings.Contains(low, "deadline"):
		return "连接数据源超时，请稍后重试"
	case strings.Contains(low, "urlopen error") || strings.Contains(low, "<urlopen"):
		return "数据地址打不开，请检查地址配置"
	case strings.Contains(low, "http error 404") || strings.Contains(low, "404 not found"):
		return "数据地址不存在（404），请检查数据地址"
	case strings.Contains(low, "http error 401") || strings.Contains(low, "http error 403"):
		return "数据源认证被拒绝（401/403），请检查凭据"
	case strings.Contains(low, "invalid token") || strings.Contains(low, "token expired") ||
		strings.Contains(low, "令牌过期") || strings.Contains(low, "token 失效") || strings.Contains(low, "凭据过期"):
		return "数据源凭据已失效，请更新凭据后重试"
	}
	return ""
}

// cosHumanTailAfterColon 取「前缀：HTTP <status>：中文详情」这类文案里最后一个冒号后的
// 中文片段（如 409 的「当前租户开启了应用安装审核…」）；无中文/带 URL 返回空。
func cosHumanTailAfterColon(raw string) string {
	idx := -1
	for _, sep := range []string{"：", ": "} {
		if i := strings.LastIndex(raw, sep); i > idx {
			idx = i
		}
	}
	if idx < 0 {
		return ""
	}
	tail := strings.TrimSpace(raw[idx+len("："):])
	return cosHumanCleanDetail(tail)
}

// cosHumanSourceActionErr 数据源动作失败（探测/同步）的中文主文案：
// 连接类错误给下一步中文；其余走统一错误映射（原始英文留在调用方技术详情）。
func cosHumanSourceActionErr(prefix, raw string) string {
	if d := cosHumanSourceConnDetail(raw); d != "" {
		return prefix + "：" + d
	}
	return prefix + "：" + cosHumanErrorText(raw)
}

// cosHumanSourceJobLabel 调度任务名 → 中文（job key 是英文时映射业务名；
// 未知英文一律「定时任务」，原 key 不放主文案）。
func cosHumanSourceJobLabel(job, label string) string {
	switch strings.ToLower(strings.TrimSpace(job)) {
	case "shengbao_workflow":
		return "盛包流程任务"
	case "unmanned_workflow", "unmanned_sync":
		return "无人车流程任务"
	case "sync_retry", "retry_sync":
		return "同步重试"
	}
	if l := strings.TrimSpace(label); l != "" {
		if cosHumanHasHan(l) {
			return l
		}
		if t := cosHumanTerm(l); t != "" {
			return t
		}
	}
	return "定时任务"
}

// cosHumanConnectorChannelText 渠道保存/测试相关后端原文 → 中文主文案（原文留技术详情）。
// 覆盖后端实测：422 未配置（wecom 还没填地址 / 智能机器人还没填 Secret）、
// 测试被拒（被拒：HTTP 4xx errcode=…）、网络发不出去（发不出去：ConnectTimeout…）。
func cosHumanConnectorChannelText(raw string) string {
	t := strings.TrimSpace(raw)
	if t == "" {
		return ""
	}
	low := strings.ToLower(t)
	switch {
	case strings.Contains(low, "还没填地址"):
		return "渠道还没填地址：请先在上方填好地址与密钥并保存，再点「发测试」"
	case strings.Contains(low, "还没填 secret") || strings.Contains(low, "secret not configured"):
		return "智能机器人还没填密钥：请先在上方密钥框填好并保存，再发测试"
	case strings.Contains(low, "被拒"):
		return "消息被渠道拒绝，请检查渠道地址与密钥配置后重试"
	case strings.Contains(low, "发不出去"):
		return "消息发不出去：请检查渠道地址与网络连通后重试"
	case strings.Contains(low, "endpoint must be") || strings.Contains(low, "不是合法的") && strings.Contains(low, "地址"):
		return "地址格式不对：需以 http(s) 开头的完整网址（智能机器人可填长连接标识）"
	}
	return ""
}
