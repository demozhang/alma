package app

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// 面向客户的界面只讲业务上发生了什么、下一步做什么。
// 这里的词表只用于“展示层”：后端字段、事件编号、技术详情仍保留原值，
// 也绝不写死某一个租户，所有客户应用共用。
var cosPlainTermReplacer = strings.NewReplacer(
	"人工回读核销", "核对平台后确认完成",
	"回读核销", "核对完成",
	"履约值班 Agent", "履约值班助手",
	"人工验收确认", "本人确认",
	"人工验收", "本人确认",
	"Agent 自动改进", "系统整理的问题",
	"Agent 改进", "问题整理",
	"Agent 跟进中", "跟进中",
	"已回读闭单", "已核对完成",
	"回读闭单", "核对后完成",
	"待回读", "等平台核对",
	"智能体团队", "处理团队",
	"订单巡检 Bot", "订单巡检助手",
	"查看研判", "查看建议",
	"AI 研判", "系统分析",
	"研判", "分析",
	"根因", "原因",
	"未闭环自动委托", "未完成的自动委托",
	"未闭环", "未完成",
	"已闭环", "已完成",
	"由 Agent 回读自动闭单", "由助手核对后自动结束",
	"Agent 自动处理", "系统自动处理",
	"AI 按证据给出原因、下一步和负责人", "系统按证据给出原因、下一步和负责人",
	"AI 按证据给出根因、下一步与负责人", "系统按证据给出原因、下一步和负责人",
	"源端 WayLink", "WayLink 平台",
	"已在平台记录；待源端回写（WayLink 写口开放后）", "已在承诺 OS 登记，待同步到 WayLink（支持写入后）",
	"待源端回写", "待同步到 WayLink",
	"已在平台记录", "已在承诺 OS 登记",
	"源端回读", "平台数据核对",
	"源端补名", "在平台补客户名",
	"源端", "平台",
	"订单已签收回读", "订单已签收",
	"仓库已发货回读", "仓库已发货",
	"工厂回读已解决", "工厂问题已解决",
	"来源回读", "平台核对",
	"回读关单", "平台核对后结束",
	"回读闭单", "核对后完成",
	"WayLink 补名写口开放后", "WayLink 支持写入后",
	"WayLink 写口开放后", "WayLink 支持写入后",
	"写口开放后", "支持写入后",
	"写口", "写入功能",
	"回读", "核对",
	"仍命中该规则", "仍需继续跟进",
	"仍命中", "仍需继续跟进",
	"不命中", "不再需要跟进",
	"投递凭证", "交付记录",
	"交付凭证", "交付记录",
	"核销", "完成",
	"关单闸", "完成条件",
	"交付契约", "交付要求",
	"修订契约", "调整要求",
	"未履行责任", "未完成要求",
	"豁免责任", "免除剩余要求",
	"期望产出物", "需要提交的材料",
	"验收标准", "需要满足的条件",
	"投递目标", "交给谁",
	"投递渠道", "在哪里交付",
	"投递", "交付",
	"等待条件", "等待事项",
	"契约", "要求",
	"阻塞", "待解决",
	"缺少有效确认", "还没有有效的确认记录",
	"独立验收", "他人确认",
	"验收", "确认",
	"闭单", "结束",
	"销项", "结束",
	"断点", "卡点",
	"关单", "结束",
	"写审计", "记录操作",
	"写入审计", "记录操作",
	"owner / ops", "所有者或运营",
	"owner/ops", "所有者或运营",
	"owner 或 ops", "所有者或运营",
	"L2 动作卡", "需要你批准的事项",
	"Agent 草稿", "智能助手草稿",
	"值班 Agent ", "值班助手",
	"巡检 Agent ", "巡检助手",
	"巡检 Agent", "巡检助手",
	"值班 Agent", "值班助手",
	"按 SOP 问助手", "按建议问助手",
	"小诺 Skill", "处理建议",
	"SOP", "处理建议",
	"Skill", "处理建议",
	"Workflow Builder 工作流程定义", "工作流程设置",
	"Workflow Builder", "工作流程设置",
	"改订单计划发货日期 planned_ship_date", "改订单的计划发货日期",
	"Agent", "智能助手",
)

// cosPlainText 把后端或历史遗留文案中的内部说法换成日常业务语言。
// 只做展示，不改状态、数字、金额、权限或实际操作。
func cosPlainText(s string) string {
	if strings.TrimSpace(s) == "" {
		return s
	}
	return cosPlainTermReplacer.Replace(s)
}

// cosPlainBannedTerms 是客户界面主文案里不应出现的内部黑话与实现词。
// 检查用于测试与验收；规则与租户无关，无人车、盛包和后续客户应用共用。
var cosPlainBannedTerms = []string{
	"回读核销", "人工回读核销", "回读", "人工验收", "源端", "源端回写", "关单闸", "交付契约", "未履行责任",
	"投递", "期望产出物", "验收标准", "等待条件", "阻塞", "验收", "契约",
	"L2 动作卡", "Agent 草稿", "Agent", "SOP", "Skill", "not_wired", "actions 为空", "owner / ops", "owner/ops",
	"写口", "写审计", "已隐藏", "样例行", "关单", "闭单", "智能体", "根因", "未闭环", "规则口径",
}

// cosPlainBannedIn 返回文本里命中的待清理说法（空表示通过）。
func cosPlainBannedIn(s string) []string {
	var out []string
	for _, w := range cosPlainBannedTerms {
		if strings.Contains(s, w) {
			out = append(out, w)
		}
	}
	return out
}

// cosPlainFieldLabels 待确认事项里常见的参数名，给客户看时用业务语言代替下划线字段名。
// 新客户的新字段即使不在表里也只显示“其他信息”，原始字段放到技术详情里。
var cosPlainFieldLabels = map[string]string{
	"planned_ship_date":     "计划发货日期",
	"new_planned_ship_date": "新的计划发货日期",
	"new_date":              "新的日期",
	"date":                  "日期",
	"qty":                   "数量",
	"quantity":              "数量",
	"cancelled_qty":         "取消数量",
	"customer_name":         "客户名称",
	"order_no":              "订单号",
	"warehouse_mode":        "发货方式",
	"reason":                "原因",
	"note":                  "备注",
}

func cosPlainParamValue(v any) string {
	switch x := v.(type) {
	case nil:
		return "未填写"
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return "未填写"
		}
		return cosPlainText(s)
	case bool:
		if x {
			return "是"
		}
		return "否"
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case map[string]any, []any:
		// 嵌套结构不硬塞进主文案，完整内容在“查看技术详情”里。
		return "见技术详情"
	default:
		return strings.TrimSpace(fmt.Sprintf("%v", x))
	}
}

// cosPlainParamsText 把确认事项参数转成“计划发货日期 2026-12-30”这种短句；
// 未登记字段只显示值，不把英文字段名和 JSON 直接摊给用户。只用于展示，不改参数。
func cosPlainParamsText(params map[string]any) string {
	if len(params) == 0 {
		return "无"
	}
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	others := make([]string, 0, len(keys))
	for _, k := range keys {
		val := cosPlainParamValue(params[k])
		if lbl, ok := cosPlainFieldLabels[k]; ok {
			parts = append(parts, lbl+" "+val)
		} else if cosHumanHasHan(k) {
			parts = append(parts, k+" "+val)
		} else {
			others = append(others, val)
		}
	}
	if len(others) > 0 {
		parts = append(parts, "其他信息 "+strings.Join(others, "、"))
	}
	if len(parts) == 0 {
		return "无"
	}
	return strings.Join(parts, "；")
}
