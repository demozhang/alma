package app

// 系统管理「使用指南」内容数据（结构化，便于与客户 IT 接入指南 / 接入标准同步）。
// 真值基线：commitment-os main @ PR #171（2026-12-31 客户 IT 数据与应用接入指南 + 接入标准 CIT-01..55）、
// 规范③《MCP 应用上架、数据与规则映射规范》、规范①《OS 前端模板规范（Orca 源代码基线）》。
// 只放摘要/清单/路径，不含任何密钥；缺口按客户 IT 接入标准 §9.3 如实标注，不把未闭环写成已可用。

import "sync"

func cosGuideSec(label, sec string, needsTenant bool) cosGuideAction {
	return cosGuideAction{Label: label, Kind: cosGuideActSection, Sec: sec, NeedsTenant: needsTenant}
}

func cosGuideTab(label, tab string) cosGuideAction {
	return cosGuideAction{Label: label, Kind: cosGuideActAdminTab, Tab: tab}
}

func cosGuideWiz(label string) cosGuideAction {
	return cosGuideAction{Label: label, Kind: cosGuideActWizard}
}

// cosAdminGuideChecklistText 接入检查清单（一页版，与客户 IT 一页清单同口径摘要）。
func cosAdminGuideChecklistText() string {
	return `【客户 IT 接入检查清单 · 摘要】
一、开工前
□ 系统负责人 / 业务规则负责人 / 故障联系人（电话+邮箱）已定
□ 环境：测试 / 预发 / 生产；接口 URL 为公网 HTTPS、无 3xx 重定向、非内网/本机/保留地址
□ 返回 JSON 列表（顶层 items/data/rows/results/records，或声明 source_path）
□ 单次响应 ≤4MB、≤15 秒；无 has_more / next_page / next_cursor / total_count>行数
□ 独立只读账号/token（bearer_token 或 basic），可撤销、有到期日与轮换负责人
□ 唯一主键字段稳定非空唯一；删除语义 / 金额单位 / 时间口径 / 枚举 / 空值已确认
□ 敏感字段 sensitive_fields、read_scope（tenant / owner_only）已确认
二、六步向导（数据源 → ＋添加数据源；owner/ops 可写）
□ ① 基础信息：标识（2–31 位小写/数字/连字符）、名称、data_url、认证（凭据只写不读）；留空=只注册不同步
□ ② 连接测试（discover-fields）：行数/字段数/建议映射/未映射/主键唯一
□ ③ 字段映射：对象类型、主键、target 在词典内、数值字段填单位（元/分/%）、无重复 target
□ ④ 保存注册：二次确认 + 写审计；422 看 code 与中文 detail（留 request_id）
□ ⑤ 预览对齐（preview-align，只读不落库）：行数、id_check、coverage_pct、unmapped_fields
□ ⑥ 同步与批次（sync）：complete=true；批次 success；无 incomplete_reason
三、验收（填数字，不填“正常”）
□ 行数：源端行数 = 平台行数（差异逐条有因）
□ 唯一性：missing_id_rows=0、duplicate_id_rows=0
□ 覆盖率：coverage_pct=100% 或未映射字段签字豁免；missing_required={}
□ 金额：抽 20 行，源元×100=平台 *_cents 整数分（ROUND_HALF_UP），无 100 倍偏差
□ 时间/枚举/空值：抽 20 行与源端逐字段一致；空值不推断、不补 0
□ 同步：最近批次 success、complete=true；last_complete_scan_at 有值；complete_watermark_frozen=false
□ 四态：published=true、data_fresh=true（24h 内）、reconciled=true、auth.ok=true
□ 权限：viewer 写 403 READ_ONLY_ROLE；非 owner 敏感字段 ***；owner_only 非 owner 不可见；平台钻取只读
□ 回滚：演练声明回滚并重新同步/验收；不执行 purge（物理清理需审批）
□ 凭据：已配置（只显示前缀）；轮换演练；文档/截图/聊天无明文密钥
四、红线（任一违反即停）
1. 不共享管理员/个人账号；只给独立最小权限只读凭据；可撤销可轮换。
2. 不直连客户数据库；数据插件只读，不写回源端；写回另立动作契约+审批+回读。
3. 不在聊天/邮件/工单/截图/文档/URL/config 里放密钥；凭据只写不读；*** 占位不写回 config。
4. 不填内网/本机/跳转地址；不绕过 SSRF/重定向拦截；不把 HTML 当 JSON 接口。
5. 不把空数据/部分数据当成功；complete=false 不验收；不伪造数字/截图。
6. 不物理删数据（删除只出候选，purge 需审批）；event_log 只追加。
7. 不私改规则/口径/权限；规则阈值走规则设置或提案审批；受保护键不能经 config_patch。
8. Agent/LLM 只读或提案，不持写权、不代批；审批只能人拍板且不能自批。
五、未闭环边界（如实告知）
□ 安装 scope 勾选 UI 未闭环（租户应用市场安装 = 全部 scopes）
□ 映射/权限保存无乐观锁（单人编辑、保存前刷新、保存后回读）
□ 平台应用清单 catalog / 在线发布 / 回滚未实现（内置清单随代码发版）
□ 平台管理员控制台钻取只读，代写权限模型未拍板
□ 向导 source_path 未持久化（嵌套路径需 PATCH config_patch 补写）
□ 通用 HTTP 不自动翻页；增量/push_only 仅声明；auto_sync 仅部分数据源返回`
}

// cosAdminGuideITTemplateText 客户 IT 资料模板 A–E（可复制到对接文档/工单填写；不填明文密钥）。
func cosAdminGuideITTemplateText() string {
	return `【客户 IT 资料模板（复制到对接文档/工单填写；不要填明文密钥）】
A 数据源登记表
- 客户/租户：____  数据源标识(plugin_id)：____  对象类型：____  日期：____
- 系统负责人 / 业务规则负责人 / 故障联系人（电话+邮箱+值班）：____
- 环境：测试□ 预发□ 生产□  接口 URL：____（公网 HTTPS、无 3xx 重定向、非内网/本机/保留地址）
- 认证：bearer_token□ basic□ 匿名□（凭据只在 COS 向导粘贴，不写在这里）；到期日/轮换负责人：____
- 更新频率 / 同步窗口 / 数据量 / 限流：____；删除语义：全量快照□ tombstone□ 无□
B 数据字典（每字段一行；样例脱敏）
- 字段名（区分大小写）｜类型｜业务含义｜单位（元/分/%）｜枚举码表｜空值语义｜是否敏感｜脱敏样例
- ____
C 对象映射
- 对象类型（13 类之一）：____  唯一主键字段 id_field：____（稳定、非空、唯一）
- 源字段 → 平台标准字段 target｜含义｜单位｜转换 transform｜是否 required
- ____（target 必须在对象词典内；数值字段必填单位；同一 target 不能映射两次）
- read_scope：tenant□ owner_only□；sensitive_fields：____；嵌套路径 source_path（如有）：____
D 规则与口径确认
- 规则名/编号：____  阈值/条件：____  负责人/通知对象：____  生效范围：____
- 字段口径（单位/时间/枚举/空值）确认：业务规则负责人签字____ 日期____
E 验收清单（填数字，不填“正常”）
- 行数：源端____ = 平台____；missing_id_rows=__；duplicate_id_rows=__
- coverage_pct=__%；unmapped_fields=__；missing_required=__
- 金额抽 20 行：通过□ / 差异说明____；时间/枚举/空值抽 20 行：通过□
- 最近批次：ID____ 状态____ complete=____；last_complete_scan_at=____；冻结=____
- 四态：published____ data_fresh____ reconciled____ auth.ok____
- 权限验收：viewer 403____ 敏感掩码____ owner_only 隐藏____ 平台钻取只读____
- 凭据轮换演练____；回滚演练（只回声明）____
- 签字：客户 IT____ 业务规则负责人____ 租户 owner/ops____ COS 实施____`
}

// cosAdminGuideErrorsRedlinesText 错误速查 + 红线（可复制）。
func cosAdminGuideErrorsRedlinesText() string {
	return `【客户 IT 常见错误速查】
401 NOT_AUTHENTICATED：会话过期 → 重新登录。
403 READ_ONLY_ROLE / OPS_WRITE_ONLY / OWNER_ONLY / PLATFORM_ADMIN_ONLY：角色不够 → viewer 只读；写用 owner/ops；内置应用/平台策略仅平台管理员；owner 专属动作需 owner。
404 PLUGIN_NOT_FOUND / TENANT_NOT_FOUND：核对租户与插件 ID；插件是否已软删；只对“租户未开通”明确 404 静默空态，不吞 403/5xx。
409 SYNC_IN_PROGRESS：同租户同插件正在同步（租约互斥）→ 等完成再试，不要连点。
409 PLUGIN_MAPPING_CONFLICT / APP_INSTALL_APPROVAL_REQUIRED / APP_REQUEST_EXISTS：映射冲突统一一处维护；安装/扩权先提交治理申请并获批；已有待批申请不重复提。
422 INVALID_OBJECT_MAPPING：target 不在词典 / required 非法 / 重复 target / 数值缺 unit / transform 非白名单 / read_scope 或 sensitive_fields 非法 → 按中文 detail 改。
422 INVALID_DATA_URL：非 HTTPS / 内网/本机/保留地址 / 3xx 重定向 / 非 JSON / 站内路径缺基地址 → 改最终公网 JSON 地址。
422 CREDENTIAL_NOT_CONFIGURED / CREDENTIAL_INVALID：重新保存凭据（覆盖）；basic 格式 用户名:密码；凭据只写不读。
422 ACTION_SCOPE_REQUIRED / INVALID_APP_SCOPES / APP_REQUEST_REASON_REQUIRED：写类应用每个动作必须挂 action_scopes；安装 scope 非空且为清单子集；策略要求时原因必填。
403 PURGE_REQUIRES_APPROVAL：物理清理需审批（删除只出候选，不物理删除）。
502 DISCOVER_FETCH_FAILED / PREVIEW_FETCH_FAILED / PLUGIN_SYNC_FAILED：源端认证/网络/超时/5xx → 看中文 detail 与源端日志，修复后重试。
SSRF / 地址被拒：内网、本机、链路本地、保留、组播、100.64/10 被拒；不跟随 3xx；DNS 失败保存预检可能放过但真实抓取会失败，必须用连接测试/预览验证。
空数据 / 批次 partial / 水位冻结：核对接口查询条件与日期窗口；看 incomplete_reason（分页/超限/重复主键/附加视图失败）；修完重新同步；complete=false 不验收。
网络超时 / 断网：中文提示后重试；写失败保留原状态，不重复提交。

【红线（任一违反即停）】
1. 不共享管理员/个人账号；只给独立最小权限只读凭据；可撤销可轮换。
2. 不直连客户数据库；数据插件只读，不写回源端；写回另立动作契约+审批+回读。
3. 不在聊天/邮件/工单/截图/文档/URL/config 里放密钥；凭据只写不读；*** 占位不写回 config。
4. 不填内网/本机/跳转地址；不绕过 SSRF/重定向拦截；不把 HTML 当 JSON 接口。
5. 不把空数据/部分数据当成功；complete=false 不验收；不伪造数字/截图。
6. 不物理删数据（删除只出候选，purge 需审批）；event_log 只追加。
7. 不私改规则/口径/权限；规则阈值走规则设置或提案审批；受保护键不能经 config_patch。
8. Agent/LLM 只读或提案，不持写权、不代批；审批只能人拍板且不能自批。
9. 不跨租户读写；不把平台管理员控制台钻取只当 second owner。
10. 不把未闭环能力当已可用（scope 勾选 UI、config_patch 乐观锁、应用 catalog/发布、平台代写、向导 source_path 持久化、通用分页/增量、auto_sync 统一键）。`
}

// cosAdminGuideDocsIndexText 标准文档索引（commitment-os 仓库路径，可复制）。
func cosAdminGuideDocsIndexText() string {
	return `【标准文档索引（commitment-os 仓库路径，可直接复制）】
客户 IT 数据与应用接入指南：docs/runbooks/客户IT数据与应用接入指南.md
客户 IT 接入一页清单（可打印/签字）：docs/runbooks/客户IT接入一页清单.md
客户 IT 接入标准（CIT-01..55 + 13 类 242 字段词典）：docs/specs/2026-12-31-客户IT接入标准.md
资料索引（按角色选文）：docs/runbooks/README.md
App Manifest v1 标准（目标契约草案，运行时未实现）：docs/specs/2026-12-31-Orvia应用插件标准-App-Manifest-v1.md
App Manifest v1 JSON Schema：contracts/app-manifest.v1.schema.json
规范③ MCP、应用上架、数据与规则映射规范：docs/specs/2026-12-31-MCP应用上架数据与规则映射规范.md
规范① OS 前端模板规范（Orca 源代码基线）：docs/specs/2026-12-31-OS前端模板规范（Orca源代码基线）.md
新客户实施方法手册：docs/runbooks/新客户实施方法手册.md
应用开发者接入指南：docs/应用开发者接入指南.md
数据口径笔记：docs/数据口径笔记.md
口径单源登记：docs/口径单源登记.md
统一对象注册表：contracts/object-registry.v1.json
Alma 前端本页代码：desktop-native/internal/app/cos_admin_guide.go（渲染/跳转） + cos_admin_guide_content.go（内容数据）`
}

var (
	cosAdminGuideOnce    sync.Once
	cosAdminGuideCache   []cosGuideChapter
	cosAdminGuideContent = cosAdminGuideBuildChapters
)

// cosAdminGuideChapters 返回指南章节（缓存；页面每帧不重复构建大字符串）。测试可读同一份结构。
func cosAdminGuideChapters() []cosGuideChapter {
	cosAdminGuideOnce.Do(func() { cosAdminGuideCache = cosAdminGuideContent() })
	return cosAdminGuideCache
}

func cosAdminGuideBuildChapters() []cosGuideChapter {
	checklist := cosAdminGuideChecklistText()
	template := cosAdminGuideITTemplateText()
	errRed := cosAdminGuideErrorsRedlinesText()
	docsIndex := cosAdminGuideDocsIndexText()

	return []cosGuideChapter{
		// ---- ① 一页总流程 ----
		{
			ID:      "flow",
			No:      "①",
			Title:   "一页总流程",
			Summary: "先看这一章：谁做什么、按什么顺序、产出什么。",
			Intro: []string{
				"一条新数据源/新应用接入按「对接准备 → 应用上架 → 数据对齐六步 → 规则对齐 → 验收/运维」走。系统管理页只给平台管理员；租户页（应用市场/数据源/映射与权限/能力版本/LLM 网关）在平台控制台钻取时只读，写操作由目标租户 owner/ops 完成（平台管理员代写权限模型尚未拍板）。",
			},
			Actions: []cosGuideAction{
				cosGuideTab("去租户管理", "tenants"),
				cosGuideTab("去平台治理（应用）", "governance"),
				cosGuideSec("去应用市场", cosSecApps, true),
				cosGuideSec("去数据源", cosSecSources, true),
				cosGuideSec("去映射与权限", cosSecConfigCenter, true),
				cosGuideSec("去能力版本", cosSecCapabilities, true),
				cosGuideTab("去 LLM 网关", "llm"),
				cosGuideTab("去账号与角色", "users"),
			},
			Copies: []cosGuideCopy{{
				Key:    "flow-checklist",
				Title:  "接入检查清单（一页版，可复制/可打印）",
				Button: "复制接入检查清单",
				Text:   checklist,
			}},
			Tables: []cosGuideTable{{
				Title:   "谁做什么（角色分工）",
				Head:    []string{"角色", "主要做什么", "边界 / 不能做什么"},
				Weights: []float32{1.0, 1.9, 1.9},
				Rows: [][]string{
					{"平台管理员", "管租户、内置应用安装/撤销/审批、应用治理策略、LLM 网关平台配置（模型/路由/上游密钥/租户成本/收费开关）、账号与角色。", "控制台钻取租户页只读；不能替租户 owner/ops 写数据源/映射（代写权限模型未拍板）；不能代批。"},
					{"租户 owner / ops", "数据源六步向导、映射与权限、预览与同步、能力版本、自定义应用与治理申请/审批；owner 另负责能力调用 API Key 发放/撤销。", "不能改平台治理策略/安装内置应用；viewer 写一律 403；不共享账号。"},
					{"租户 viewer（只读）", "查看数据源/同步状态/批次/应用市场/授权数据。", "不显示写按钮；写请求 403 READ_ONLY_ROLE；敏感字段 ***；owner_only 对象对非 owner 不可见。"},
					{"客户 IT", "提供只读接口与独立只读账号/token、数据字典、对象映射、字段口径确认、故障联系人、凭据轮换；配合联调与验收。", "不共享管理员/个人账号；不直连库；不在聊天/邮件/工单/截图/文档/URL/config 里放密钥。"},
					{"业务规则负责人", "确认字段业务含义、单位、枚举、空值语义、阈值与验收数字；规则与口径确认表双签。", "不直接改系统配置；口径变更必须留记录并重新确认。"},
					{"COS 实施 / 交付", "协助走向导、解释字段词典、联调排查、验收支持与培训。", "不编造字段/数字；不写客户源端；不替代客户批准生产写。"},
				},
			}},
			Steps: []cosGuideStep{
				{
					No:    "1",
					Title: "对接准备（客户 IT + 租户 owner/ops）",
					Body:  "定系统负责人/业务规则负责人/故障联系人；准备测试/预发/生产环境与只读账号/token；填模板 A 数据源登记 + B 数据字典；确认地址公网 HTTPS、无 3xx 重定向、返回 JSON、≤15 秒/≤4MB、无未取完分页信号。",
					Where: "模板与要求见第⑤章；数据源页 → ＋添加数据源（租户视图）。",
					Actions: []cosGuideAction{
						cosGuideSec("去数据源", cosSecSources, true),
					},
				},
				{
					No:    "2",
					Title: "应用上架（平台管理员 / 租户 owner/ops）",
					Body:  "新建自定义应用（scopes/action_scopes），按需提交治理申请/审批；安装/撤销应用；应用与同名数据源（app_id == plugin_id）双向关联。内置应用安装/撤销/审批与治理策略仅平台管理员。",
					Where: "租户：设置 → 应用市场；平台管理员：系统管理 → 平台治理（应用）。",
					Actions: []cosGuideAction{
						cosGuideSec("去应用市场", cosSecApps, true),
						cosGuideTab("去平台治理（应用）", "governance"),
					},
				},
				{
					No:    "3",
					Title: "数据对齐六步（租户 owner/ops）",
					Body:  "数据源页 → ＋添加数据源：① 基础信息 → ② 连接测试（discover-fields）→ ③ 字段映射（词典/单位/转换）→ ④ 保存注册 → ⑤ 预览对齐（只读）→ ⑥ 同步与批次。产出：插件 ID + 注册审计 + 预览报告 + 批次 + 四态（已发布/数据新鲜/已核对/认证）。",
					Where: "租户：设置 → 数据源 → ＋添加数据源；映射维护：设置 → 映射与权限。",
					Actions: []cosGuideAction{
						cosGuideSec("去数据源", cosSecSources, true),
						cosGuideSec("去映射与权限", cosSecConfigCenter, true),
					},
				},
				{
					No:    "4",
					Title: "规则对齐与口径（业务规则负责人 + 租户 owner/ops）",
					Body:  "字段 target 在标准对象词典内；数值字段填单位（金额整数分）；确认 required / read_scope / sensitive_fields；规则阈值走规则设置或提案审批（提案→人批→应用→回读），受保护键不能经 config_patch；AI 只读/提案，不持写权、不代批。",
					Where: "设置 → 映射与权限 / 数据源；能力版本（验收/推进）；LLM 网关（模型与用量）。",
					Actions: []cosGuideAction{
						cosGuideSec("去映射与权限", cosSecConfigCenter, true),
						cosGuideSec("去能力版本", cosSecCapabilities, true),
					},
				},
				{
					No:    "5",
					Title: "验收与运维（租户 owner/ops + 客户 IT）",
					Body:  "按验收清单核对数字：行数、唯一性、覆盖率、必填、金额抽 20 行、时间/枚举/空值、批次 complete=true、水位未冻结、四态、权限验收、回滚演练、凭据轮换；上线后按需认证探测/手动同步/看批次/水位/轮换凭据。",
					Where: "数据源页（四态/同步/批次/认证探测/编辑凭据）；验收清单见第⑤章。",
					Actions: []cosGuideAction{
						cosGuideSec("去数据源", cosSecSources, true),
						cosGuideTab("去 LLM 网关", "llm"),
					},
				},
			},
			Gaps: []string{
				"平台管理员在控制台钻取目标租户页面当前只读；平台管理员代写目标租户数据源/映射的权限模型未拍板，不要把「平台管理员可代写」当功能前提。",
				"内置应用安装不生成数据插件（已知行为）；客户数据源仍走自定义应用/数据源向导。",
			},
			Notes: []string{
				"文档真值：" + cosAdminGuideDocPath + "、docs/specs/2026-12-31-客户IT接入标准.md（CIT-01..55 + 13 类 242 字段词典）、docs/runbooks/客户IT接入一页清单.md。",
				"本页只放摘要与可复制清单；如文档更新，以文档为准并回改本页内容数据（cos_admin_guide_content.go）。",
			},
		},

		// ---- ② 应用上架怎么用 ----
		{
			ID:      "apps",
			No:      "②",
			Title:   "应用上架怎么用",
			Summary: "自定义应用、权限范围 scopes、治理申请、安装/撤销、应用↔数据源入口，以及当前未闭环边界。",
			Intro: []string{
				"应用市场分两类：内置应用（5 个，安装/撤销/审批与策略仅平台管理员）与租户自定义应用（owner/ops 管理）。应用与同名数据源（plugin_id = app_id）双向关联：应用卡可去数据源/映射与权限，数据源卡可回应用市场。",
			},
			Actions: []cosGuideAction{
				cosGuideSec("去应用市场", cosSecApps, true),
				cosGuideTab("去平台治理（应用）", "governance"),
				cosGuideSec("去数据源", cosSecSources, true),
				cosGuideSec("去映射与权限", cosSecConfigCenter, true),
				cosGuideSec("去能力版本", cosSecCapabilities, true),
			},
			Steps: []cosGuideStep{
				{
					No:      "1",
					Title:   "新建/编辑自定义应用",
					Body:    "应用市场 →「＋添加应用」：填 app_id（小写字母/数字/连字符 2–40，不能与内置保留 id 重名，否则 409 APP_ID_RESERVED）、名称/图标/描述/url/data_url/scopes/actions/action_scopes/tasks/webhook_url/config。保存若带对象映射会同步生成/更新同名数据插件（plugin_id=app_id）；与数据源侧映射冲突 409 PLUGIN_MAPPING_CONFLICT（同一映射只在一处维护）。config 里不要放密钥（凭据走 credential，只写不读）。",
					Where:   "设置 → 应用市场 →「＋添加应用」/ 应用卡「编辑」/「保存应用」（二次确认+写审计）。",
					Actions: []cosGuideAction{cosGuideSec("去应用市场", cosSecApps, true)},
				},
				{
					No:      "2",
					Title:   "权限范围 scopes 与 action_scopes",
					Body:    "权限词表 10 个：workspace:read、channels:read、chat:write、workflow:read、workflow:write、repo:read、issue:write、data:read、data:write、app:operate（中文标签见应用市场「可选权限」）。写类应用每个 action 必须挂 action_scopes，否则 422 ACTION_SCOPE_REQUIRED；安装 scopes 必须非空且为清单子集，否则 422 INVALID_APP_SCOPES。接口 scopes=None 才是全部权限（空数组不是全量）；应用卡分别显示「可申请权限」与「已授权权限」。",
					Where:   "应用表单 scopes/action_scopes 字段；应用卡权限行与「查看权限标识（技术详情）」。",
					Actions: []cosGuideAction{cosGuideSec("去应用市场", cosSecApps, true)},
				},
				{
					No:    "3",
					Title: "治理申请与审批",
					Body:  "租户 owner/ops 在应用市场提交治理申请（选择应用 + 权限范围 + 原因）；空 scopes 默认=全部权限（界面已警示「空=全部权限」）；同一应用已有待批申请 → 409 APP_REQUEST_EXISTS；策略 require_reason 开启时空原因 422 APP_REQUEST_REASON_REQUIRED。策略「安装需审批」「申请需原因」由平台管理员在系统管理 → 平台治理设置；内置应用安装/撤销/审批与策略仅平台管理员（按目标租户操作）。",
					Where: "租户：设置 → 应用市场 →「提交申请」/ 治理申请卡「批准/驳回」；平台：系统管理 → 平台治理（应用）→ 选租户。",
					Actions: []cosGuideAction{
						cosGuideSec("去应用市场", cosSecApps, true),
						cosGuideTab("去平台治理（应用）", "governance"),
					},
				},
				{
					No:    "4",
					Title: "安装与撤销",
					Body:  "自定义应用：owner/ops 在应用卡「安装 / 撤销安装 / 删除」（均二次确认 + 写审计）。内置应用：平台管理员在平台治理（应用）按目标租户安装/撤销并审批申请。撤销/删除后 App token 按「签发 scopes ∩ 当前已授予 ∩ 清单」收窄、撤销安装/删除应用级联吊销并审计。内置应用安装不生成数据插件。",
					Where: "租户：应用市场应用卡；平台：系统管理 → 平台治理（应用）→ 选择租户 → 应用「安装/撤销」。",
					Actions: []cosGuideAction{
						cosGuideSec("去应用市场", cosSecApps, true),
						cosGuideTab("去平台治理（应用）", "governance"),
					},
				},
				{
					No:    "5",
					Title: "应用↔数据源双向入口",
					Body:  "自定义应用已关联同名数据源时显示「已关联数据源」+「去数据源」「映射与权限」；未关联时 owner/ops 可见「创建/关联数据源」（进入新建数据源向导并带入 app_id/名称/data_url）。数据源卡若来源应用则显示「来源应用」徽标 +「去应用市场」；数据对齐入口统一在数据源页看同步状态、在映射与权限页改映射。",
					Where: "应用卡 → 数据对齐入口；数据源卡 →「映射与权限」「去应用市场」。",
					Actions: []cosGuideAction{
						cosGuideSec("去数据源", cosSecSources, true),
						cosGuideSec("去映射与权限", cosSecConfigCenter, true),
					},
				},
			},
			Lists: []cosGuideList{{
				Title: "内置应用（只读展示，安装/撤销仅平台管理员）",
				Items: []string{
					"ai（主 Agent，默认启用）、wfadmin（工作流程，默认启用）、langbot（外部机器人）、github（外部 GitHub）、ops（无人车管理；业务租户列表隐藏）",
				},
			}},
			Gaps: []string{
				"安装 scope 勾选 UI 未闭环：租户应用市场点「安装」确认框会明示「将授予其全部权限」（发送空 body = 清单全部 scopes）；需要最小权限请等 UI 或走接口传 scopes 子集。",
				"config_patch / 映射保存无乐观锁（无 If-Match/version/412）：并发 last-write-wins；单人编辑、保存前刷新、保存后回读。",
				"平台应用清单 catalog / 应用级发布、退役、回滚、审批未实现：内置应用清单为代码常量（SLACK_APPS），随代码发版，不能在线发布/回滚。",
				"自定义应用四眼审批未强制：同租户 owner 可自提自批；内置应用仍仅平台管理员审批。",
				"App Manifest v1（docs/specs/2026-12-31-Orvia应用插件标准-App-Manifest-v1.md + contracts/app-manifest.v1.schema.json）是目标契约草案，运行时未实现；当前仍按扁平应用表单（SlackAppIn + manifest_json）。",
				"应用动作仅 ops/overview 有真实处理器，其余返回 501 SLACK_APP_ACTION_NOT_IMPLEMENTED；actions 声明不等于已可执行。",
			},
			Notes: []string{
				"应用/治理/安装/撤销/策略写操作都写 event_log 审计；错误中文映射保留 HTTP 状态与 code，技术详情折叠查看。",
				"查看应用清单权限标识可在应用市场「查看权限标识（技术详情）」；不要在应用描述/config 写任何密钥。",
			},
		},

		// ---- ③ 数据对齐六步向导 ----
		{
			ID:      "align",
			No:      "③",
			Title:   "数据对齐六步向导",
			Summary: "基础信息 → 连接测试 → 字段映射 → 保存注册 → 预览对齐 → 同步与批次；每步都对应真实页面与按钮。",
			Intro: []string{
				"入口：数据源页 →「＋添加数据源」（owner/ops；viewer 与平台控制台钻取只读不显示写入口）。从应用卡「创建/关联数据源」进入会带入 app_id/名称/data_url。",
				"六步顺序固定；前后可往返，取消有确认且已填内容不丢。为什么不先预览？preview-align 路径必须带已注册的 plugin_id，所以先保存注册（④）再预览（⑤）；连接测试用 discover-fields（②）不需要插件 id，不跳过注册、不伪造预览。",
			},
			Actions: []cosGuideAction{
				cosGuideSec("去数据源", cosSecSources, true),
				cosGuideWiz("打开新建数据源向导"),
				cosGuideSec("去映射与权限", cosSecConfigCenter, true),
				cosGuideSec("去能力版本", cosSecCapabilities, true),
			},
			Steps: []cosGuideStep{
				{
					No:    "①",
					Title: "基础信息",
					Body:  "填插件标识 plugin_id（2–31 位小写字母/数字/连字符）、名称、图标、描述、data_url、actions_url（可选）、认证方式（bearer_token / basic）与凭据。data_url 必须公网 HTTPS 或 / 开头的站内路径；禁止内网/本机/链路本地/保留地址与 3xx 重定向；留空 = 只注册、不同步。凭据只写不读（保存后不回显，只显示已配置/类型/前缀/更新时间）。点「下一步」本地校验后再走。",
					Where: "数据源页 → 新建数据源向导 → ① 基础信息 →「下一步」",
					Actions: []cosGuideAction{
						cosGuideSec("去数据源", cosSecSources, true),
						cosGuideWiz("打开新建数据源向导"),
					},
				},
				{
					No:      "②",
					Title:   "连接测试（discover-fields）",
					Body:    "点「开始连接测试」→ POST /app-plugins/discover-fields 真拉一次（只读不落库，不需要已注册插件）。显示行数/字段数/建议映射/未映射/主键检查（重复/缺失）。可填 source_path / 对象类型 / 主键 / 访问凭证（临时）；地址为空可跳过本步（只注册、不同步）。失败可重试；输入改动后结果会标记过期，可重测。",
					Where:   "向导 → ② 连接测试 →「开始连接测试」",
					Actions: []cosGuideAction{cosGuideSec("去数据源", cosSecSources, true)},
				},
				{
					No:      "③",
					Title:   "字段映射（词典 / 单位 / 转换）",
					Body:    "机器猜映射、人确认语义：选对象类型（13 类标准对象）、主键字段 id_field；每行 客户字段 → 平台标准字段 target（下拉限该对象类型词典，已用 target 置灰防重复）、含义、单位。数值字段必须填单位（分/%/元）；target 以 _cents 结尾且 unit=元时自动按 Decimal ROUND_HALF_UP 元→分；transform 白名单仅 yuan_to_cents。源字段区分大小写；未映射字段保留在 raw 并列入报告（unmapped_fields）。",
					Where:   "向导 → ③ 字段映射 →「按所选类型重新发现」「＋加一行映射」「▾」→「下一步」",
					Actions: []cosGuideAction{cosGuideSec("去数据源", cosSecSources, true)},
				},
				{
					No:    "④",
					Title: "保存注册",
					Body:  "点「保存注册」→「确认保存」→ POST /app-plugins（二次确认 + 写审计）。同名数据源存在时提示将覆盖基础信息与映射（服务端保护 rule_settings/notices/work_ledger/local_fields/access_mode 不被覆盖）。凭据加密只写不读。422 先看 code 再看中文 detail，保留 request_id。",
					Where: "向导 → ④ 保存注册 →「保存注册」→「确认保存」",
					Actions: []cosGuideAction{
						cosGuideSec("去数据源", cosSecSources, true),
						cosGuideSec("去映射与权限", cosSecConfigCenter, true),
					},
				},
				{
					No:      "⑤",
					Title:   "预览对齐（只读）",
					Body:    "点「运行预览对齐」→ POST /app-plugins/{id}/preview-align 只读真读一次（不写 plugin_objects/批次/水位/事件）。核对行数、样例、主键唯一性、alignment_report（coverage_pct、unmapped_fields、missing_required、duplicate_id_rows）、read_only、will_sync；空地址如实返回 will_sync=false「只注册、不同步」。预览不落库，不等于已同步/已验收。",
					Where:   "向导 → ⑤ 预览对齐 →「运行预览对齐」",
					Actions: []cosGuideAction{cosGuideSec("去数据源", cosSecSources, true)},
				},
				{
					No:      "⑥",
					Title:   "同步与批次",
					Body:    "点「手动同步」→「确认同步」→ POST /app-plugins/{id}/sync（只读源端，不写回；写本地快照/批次/双水位）。看 complete=true、批次 status=success、行数、incomplete_reason；complete=false/partial 不推进完整水位、不做删除候选。完成后点「完成」回数据源页看四态：已发布 / 数据新鲜（24h）/ 已核对 / 认证状态（未知不显示正常）；后续可在数据源页认证探测、映射与权限、重新同步、看批次/水位。",
					Where:   "向导 → ⑥ 同步与批次 →「手动同步」→「确认同步」→「完成」；数据源页",
					Actions: []cosGuideAction{cosGuideSec("去数据源", cosSecSources, true)},
				},
			},
			Gaps: []string{
				"通用 HTTP 数据源只做单次 GET，不自动翻页；响应顶层 has_more=true / next_page / next_cursor 非空 / total_count>行数 → complete=false（partial），不推进完整水位。",
				"incremental / push_only 仅注册期声明校验；运行时不按 updated_at 增量拉取、没有 push 接收口，实际仍全量快照。不要宣称已支持增量。",
				"向导 source_path 未持久化：连接测试/预览传了 source_path，保存注册未写入 objects[].source_path；嵌套路径（如 data.records）需 PATCH config_patch 补写后再同步，或让源端直接返回顶层 items/data/rows/results/records 列表。",
				"/status 的 auto_sync 目前仅部分数据源返回（其它按手动同步）；rest_poll 模板需部署开启调度器（默认 600s，只处理启用该模板的 active 插件）。",
				"同步并发有租约互斥（约 600 秒）：第二个请求 409 SYNC_IN_PROGRESS，等完成再试，不要连点。",
				"删除只出候选（完整扫描且非窗口列表类型），不物理删除；purge 一律 403 PURGE_REQUIRES_APPROVAL（物理清理需审批）。",
				"回滚只恢复声明（config.capabilities），不恢复已落库对象/批次/历史数据；回滚后需重新同步并验收。",
			},
			Notes: []string{
				"预览/发现/验收都不写源端、不落业务表；认证探测 POST /app-plugins/{id}/auth-probe 只更新认证态，不影响数据新鲜/核对。",
				"四态分开报告、不合成一个绿灯；完整水位冻结时必须提示数据不保证新鲜。",
				"能力版本：草稿 → 已验证 → 已批准 → 已发布；验收指纹一致的最新 pass 才放行同步；published 不可变（改映射要登记新版本）。",
			},
		},

		// ---- ④ 规则对齐与口径 ----
		{
			ID:      "rules",
			No:      "④",
			Title:   "规则对齐与口径",
			Summary: "标准对象词典、单位/转换、必填与读权限、口径单源/本体、规则提案审批/审计，以及 AI 只读边界。",
			Intro: []string{
				"数据对齐后，规则读取平台标准字段（如 amount_cents、fulfillment_status）；映射单位/主键/必填错会直接导致规则误报/漏报。口径以单源文档与本体为准，不靠记忆或提示词。",
			},
			Actions: []cosGuideAction{
				cosGuideSec("去映射与权限", cosSecConfigCenter, true),
				cosGuideSec("去数据源", cosSecSources, true),
				cosGuideSec("去能力版本", cosSecCapabilities, true),
				cosGuideTab("去 LLM 网关", "llm"),
			},
			Lists: []cosGuideList{
				{
					Title: "标准对象与字段（STANDARD_OBJECT_FIELDS，13 类）",
					Items: []string{
						"customer 客户 · vehicle 车辆 · site 站点 · task 任务 · order 订单 · sign_receipt 签收单 · parent_order 父单",
						"inventory_balance 库存余额 · inventory_movement 库存流水 · picking_order 拣货单 · picking_item 拣货明细 · product 商品 · receivable 应收",
						"字段含义/单位/敏感单源：ontology/field_semantics.json；新增/修改标准字段必须同步词典 + field_semantics + 口径登记 + 测试。",
					},
				},
				{
					Title: "映射与权限约束（后端 422 INVALID_OBJECT_MAPPING）",
					Items: []string{
						"target 必须属于该对象类型的标准字段词典；required 每项必须属于词典；同一对象内禁止两个源字段映射同一 target。",
						"数值字段（语义 unit ∈ 分/%/元）必须声明 unit；金额一律整数分（*_cents）；源为元时 unit=元 + target 以 _cents 结尾自动按 Decimal ROUND_HALF_UP 元→分；transform 白名单当前仅 yuan_to_cents（cents_to_yuan 已移除，声明与实现一致）。",
						"空值不补 0、不推断枚举；未映射字段保留在 raw 并列入 report（unmapped_fields）；missing_required 如实报告；不允许静默丢弃。",
						"read_scope 仅 tenant / owner_only：owner_only 对非 owner 隐藏整对象；sensitive_fields 必须是该对象标准字段子集，非 owner 掩码 ***；Agent key 按非 owner 最严处理。",
						"local_fields 白名单（如 [\"note\"] 或 {\"customer\":[\"note\"]}）：同步覆盖时保留平台侧现值；同步按 (tenant, plugin, type, external_id) upsert，同值不写、变化 generation+1。",
					},
				},
				{
					Title: "规则、提案审批与审计",
					Items: []string{
						"业务规则结构条件（状态、拆单条件、动作、异常处理）只读，改动走代码评审；可改项仅启停/负责人/负责人账号/天数阈值/关联工作流。",
						"rule_settings 受保护：config_patch / 应用保存不能改（422 CONFIG_PATCH_FORBIDDEN_FIELD）；修改走规则设置接口或提案审批 POST /alerts/rules/proposals。",
						"提案→人批→应用→回读：pending 审批（动作 shengbao.rule_settings，TTL 24h，幂等）；提案后当前值被改过 → 409 RULE_SETTINGS_CHANGED；读回不一致回滚并报 500 RULE_SETTINGS_READBACK_FAILED；全程写审计。",
						"映射/权限写（owner/ops）与规则写都写 event_log（只追加）；写后需回读/重新同步验证，不能只凭保存接口 200 当成功。",
					},
				},
				{
					Title: "AI 边界（只读 / 提案，不持写权）",
					Items: []string{
						"LLM/Agent 只读问诊、查数据、提提案；不能直连业务库/源系统，不能持写权，不能代批（approvals.decide 仅人类，且不能自批）。",
						"无证据不答：回答必须带来源（对象类型/主键/同步时间/口径）；查不到说查不到；不得用模型常识补数字。",
						"写动作必须走中台动作契约 + 权限/审批 + 幂等 + 回读 + 审计；高风险动作 HUMAN_ONLY。",
						"RAG/附件/知识检索只作线索或不可信上下文，不替代业务真值、审批或门禁；真实 embedding 未启用前如实标 semantic=false。",
						"口径/事故/驳回沉淀为知识候选/规则提案/评测用例，经人批后生效；禁止自动改线上规则/映射。",
					},
				},
			},
			Tables: []cosGuideTable{{
				Title:   "口径单源（改口径先改这些，再改代码/测试）",
				Head:    []string{"主题", "真源", "说明"},
				Weights: []float32{1.0, 1.8, 1.8},
				Rows: [][]string{
					{"标准对象字段", "core/app/services/plugin_mapping.py · STANDARD_OBJECT_FIELDS", "13 类标准对象字段词典（target/required 校验基准）"},
					{"字段语义", "ontology/field_semantics.json", "字段含义/单位/敏感（单源，只读）"},
					{"数据口径", "docs/数据口径笔记.md · docs/口径单源登记.md", "金额整数分/时区/状态映射/费率等；事故回写并变测试"},
					{"本体与注册表", "ontology/ · contracts/object-registry.v1.json", "对象/指标/动作/知识/策略；make ontology 闸"},
					{"客户接入标准", "docs/specs/2026-12-31-客户IT接入标准.md", "CIT-01..55 + 附录 A 13 类 242 字段"},
				},
			}},
			Gaps: []string{
				"映射变更不自动重算已落库 plugin_objects：下次同步才按新映射覆盖（local_fields 保护除外），旧字段可能残留/错位。",
				"回滚只恢复 config 声明，不回滚已写对象/批次/历史数据；无版本间 diff/影响评估；无按对象/按能力细粒度写口。",
				"config_patch / 映射保存无乐观锁（无 If-Match/version/412）；数组整体替换，并发可能 last-write-wins（单人编辑、保存前刷新、保存后回读）。",
				"映射/配置事件未完整记录 before/after diff（只记 changed_fields/partial）；规则变更影响评估与评测集待补。",
				"objects.update 未限制只能改 local_fields 声明字段；未声明字段被改后下次同步会被源端覆盖。",
				"非结构化抽取→映射审批流、未决差异队列/质量看板、真实 embedding 启用均为后续路线。",
			},
			Notes: []string{
				"客户 IT 接入标准附录 A 有 13 类 242 字段完整词典；本页只列对象类型与约束要点。",
				"验收以真实数据 dry-run 为证（acceptance 记录指纹一致的最新 pass 才放行同步）；预览/验收不写源端。",
			},
		},

		// ---- ⑤ 客户 IT 要准备什么 ----
		{
			ID:      "it",
			No:      "⑤",
			Title:   "客户 IT 要准备什么",
			Summary: "数据源登记、数据字典、对象映射、规则确认、验收清单摘要与可复制模板；接口硬要求先自检。",
			Intro: []string{
				"客户 IT 先准备资料与只读接口；不在文档/聊天/邮件/工单/截图里填明文密钥（凭据只在 COS 向导输入框粘贴，保存后只显示已配置/类型/前缀/更新时间）。详细模板见 docs/runbooks/客户IT数据与应用接入指南.md §4 与 docs/runbooks/客户IT接入一页清单.md。",
			},
			Actions: []cosGuideAction{
				cosGuideSec("去数据源", cosSecSources, true),
				cosGuideSec("去映射与权限", cosSecConfigCenter, true),
			},
			Copies: []cosGuideCopy{
				{
					Key:    "it-checklist",
					Title:  "接入检查清单（一页版，可复制/可打印）",
					Button: "复制接入检查清单",
					Text:   checklist,
				},
				{
					Key:    "it-template",
					Title:  "客户 IT 资料模板（A 数据源登记 / B 数据字典 / C 对象映射 / D 规则口径 / E 验收）",
					Button: "复制资料模板",
					Text:   template,
				},
			},
			Lists: []cosGuideList{
				{
					Title: "五张表（把模板复制到对接文档或工单填写）",
					Items: []string{
						"A 数据源登记：系统/版本/用途；系统负责人、业务规则负责人、日常接口人、故障联系人（电话+邮箱+值班）；环境（测试/预发/生产）；完整 GET URL；认证方式（bearer_token/basic/匿名）与独立只读账号（可撤销、到期日、轮换负责人）；网络/出口/白名单/代理/WAF/证书；更新频率/同步窗口/数据量/限流/错误码；删除语义（全量快照/tombstone）。",
						"B 数据字典：字段名（区分大小写）/类型/业务含义/单位/枚举码表/空值语义/是否敏感/脱敏样例。",
						"C 对象映射：对象类型（13 类之一）；唯一主键 id_field（稳定、非空、唯一、一个对象一个主键）；源字段→target 逐项在词典内；数值单位（分/%/元）；transform（仅 yuan_to_cents）；required；read_scope（tenant/owner_only）；sensitive_fields；嵌套路径 source_path（若用需登记）。",
						"D 规则与口径确认：规则编号/阈值/负责人/通知对象/生效范围；字段口径（单位/时间/枚举/空值）由业务规则负责人确认并双签；口径变更留记录。",
						"E 验收清单：行数一致；missing_id_rows=0、duplicate_id_rows=0；coverage_pct=100% 或未映射字段签字豁免；missing_required={}；金额抽 20 行元×100=分（ROUND_HALF_UP）；时间/枚举/空值抽 20 行一致；最近批次 success + complete=true + last_complete_scan_at 有值 + complete_watermark_frozen=false；四态 published/data_fresh(24h)/reconciled/auth.ok；权限验收（viewer 403、敏感 ***、owner_only 隐藏、平台钻取只读）；回滚演练（只回声明并重新同步）；凭据轮换演练；文档/截图/聊天无明文。",
					},
				},
				{
					Title: "接口硬要求（客户 IT 先自检，缺一项不开工）",
					Items: []string{
						"协议与地址：公网 HTTPS；无 3xx 重定向；非内网/本机/链路本地/保留/组播/100.64/10；证书公网可信（自签名/过期会失败）。",
						"数据格式：返回 JSON；顶层数组或对象里含 items/data/rows/results/records 之一；嵌套路径（如 data.records）必须声明 source_path（见第③章缺口）。不得把 HTML 首页当数据接口。",
						"大小与超时：单次响应 ≤4MB、≤15 秒；通用 HTTP 不做自动翻页，接口尽量一次取全，响应不要声明 has_more/next_page/next_cursor 或 total_count>行数（否则判 partial）。",
						"主键与删除：每行稳定、非空、唯一业务主键；说明删除语义（全量快照 / tombstone / 无）；不物理删除，删除只出候选。",
						"金额与时间：金额说明单位（元/分）与币种，提供数值类型（不要货币符号/千分位字符串）；时间说明含义（创建/更新/完成/业务日），建议 ISO8601 带时区，业务日 YYYY-MM-DD（Asia/Shanghai）。",
						"枚举与空值：给完整码表（原码 + 中文含义 + 哪些算终态）；说明空串/null/0/未填语义；空值不补 0、不推断枚举。",
						"只读与变更：独立最小权限只读账号/token（不要管理员/个人账号），可撤销可轮换；接口 URL/字段/枚举/auth 变更提前通知并在测试环境联调；限流给出 QPS/并发/配额。",
					},
				},
			},
			Gaps: []string{
				"通用 HTTP 不自动翻页；增量/push_only 仅声明；嵌套路径 source_path 向导未持久化（需 PATCH config_patch 补写，或让源端返回顶层列表）。",
				"安装 scope 勾选 UI 未闭环（安装 = 全部 scopes）；映射保存无乐观锁；平台应用 catalog/发布/回滚未实现；平台管理员控制台钻取只读。",
				"auto_sync 仅部分数据源返回；凭据轮换/到期提醒、webhook DLQ 查看/重放 UI、App 数据 API cursor 分页为后续。",
			},
			Notes: []string{
				"可打印/签字的一页清单：docs/runbooks/客户IT接入一页清单.md；详细操作与模板：docs/runbooks/客户IT数据与应用接入指南.md；条款与词典：docs/specs/2026-12-31-客户IT接入标准.md。",
				"模板里不要填任何明文密钥，只填凭据编号/到期日/保管方式；凭据只在 COS 向导输入框粘贴。",
			},
		},

		// ---- ⑥ 常见错误排查 / 权限矩阵 / 红线 ----
		{
			ID:      "errors",
			No:      "⑥",
			Title:   "常见错误与红线",
			Summary: "先看状态码 + code + 中文 detail；再看权限矩阵与红线（任一违反即停）。",
			Intro: []string{
				"排查顺序：登录/角色 → 地址/凭据 → 数据/映射 → 同步/批次/水位。先看 HTTP 状态 + RFC7807 code + 中文 detail（保留 request_id），不猜、不把空/部分当成功；403/5xx 不能吞成空态（仅「租户未开通」明确 404 才按空态处理）。",
			},
			Actions: []cosGuideAction{
				cosGuideSec("去应用市场", cosSecApps, true),
				cosGuideSec("去数据源", cosSecSources, true),
				cosGuideSec("去映射与权限", cosSecConfigCenter, true),
				cosGuideTab("去平台治理（应用）", "governance"),
				cosGuideTab("去 LLM 网关", "llm"),
				cosGuideTab("去账号与角色", "users"),
			},
			Copies: []cosGuideCopy{{
				Key:    "errors-redlines",
				Title:  "错误速查与红线（可复制到对接文档/值班手册）",
				Button: "复制错误速查与红线",
				Text:   errRed,
			}},
			Tables: []cosGuideTable{
				{
					Title:   "常见错误速查（401 / 403 / 404 / 409 / 422 / 网络 / 空数据）",
					Head:    []string{"状态 / 现象", "先查 / 处理"},
					Weights: []float32{1.05, 2.45},
					Rows: [][]string{
						{"401 NOT_AUTHENTICATED", "登录会话过期：重新登录；不要在脚本/日志打印 cookie 或 token。"},
						{"403 READ_ONLY_ROLE / OPS_WRITE_ONLY / OWNER_ONLY / PLATFORM_ADMIN_ONLY", "角色不够：viewer 只读（写一律 403）；写用 owner/ops；内置应用安装/撤销/审批与治理策略仅平台管理员；owner 专属动作（如能力 API Key 发放/撤销）需 owner。"},
						{"404 PLUGIN_NOT_FOUND / TENANT_NOT_FOUND", "核对租户与插件 ID；插件是否已软删；只对「租户未开通」明确 404 静默空态，不吞 403/5xx。"},
						{"409 SYNC_IN_PROGRESS", "同租户同插件正在同步（同步租约互斥，约 600 秒）：等完成再试，不要连点。"},
						{"409 PLUGIN_MAPPING_CONFLICT / APP_INSTALL_APPROVAL_REQUIRED / APP_REQUEST_EXISTS", "应用与数据源映射冲突统一一处维护；安装/扩权先提交治理申请并获批；已有待批申请不重复提。"},
						{"422 INVALID_OBJECT_MAPPING", "target 不在词典 / required 非法 / 重复 target / 数值缺 unit / transform 非白名单 / read_scope 或 sensitive_fields 非法 → 按中文 detail 改。"},
						{"422 INVALID_DATA_URL", "非 HTTPS / 内网/本机/保留地址 / 3xx 重定向 / 非 JSON / 站内路径缺基地址 → 改最终公网 JSON 地址（不要给会 302 到登录页/内网的地址）。"},
						{"422 CREDENTIAL_NOT_CONFIGURED / CREDENTIAL_INVALID", "重新保存凭据（覆盖写）；basic 格式 用户名:密码；凭据只写不读，页面只显示已配置/类型/前缀/更新时间。"},
						{"422 ACTION_SCOPE_REQUIRED / INVALID_APP_SCOPES / APP_REQUEST_REASON_REQUIRED", "写类应用每个 action 必须挂 action_scopes；安装 scopes 非空且为清单子集；策略要求时原因必填。"},
						{"403 PURGE_REQUIRES_APPROVAL", "物理清理需审批（删除只出候选，不物理删除；event_log 只追加）。"},
						{"502 DISCOVER_FETCH_FAILED / PREVIEW_FETCH_FAILED / PLUGIN_SYNC_FAILED", "源端认证/网络/超时/5xx → 看中文 detail 与源端日志；修复后重试（连接测试/预览/同步）。"},
						{"SSRF / 地址被拒", "内网、本机、链路本地、保留、组播、100.64/10 等地址被拒；不跟随 3xx 重定向；DNS 失败保存预检可能放过但真实抓取会失败，必须用连接测试/预览验证。"},
						{"空数据 / 批次 partial / 水位冻结", "核对接口查询条件与日期窗口；看 incomplete_reason（分页/超限/重复主键/附加视图失败）；修完重新同步；complete=false 不验收、不推进完整水位、不做删除候选。"},
						{"网络超时 / 断网", "中文提示后重试；写失败保留原状态，不重复提交写入；不要用刷新掩盖失败。"},
					},
				},
				{
					Title:   "权限矩阵（角色 × 动作；前端隐藏不是安全边界，服务端仍硬校验）",
					Head:    []string{"动作 / 资源", "viewer（只读）", "owner / ops", "平台管理员", "备注"},
					Weights: []float32{1.45, 0.85, 1.0, 1.0, 1.35},
					Rows: [][]string{
						{"读应用市场 / 数据源 / 映射 / 能力版本 / 批次 / 四态", "允许（受对象权限过滤）", "允许", "控制台钻取只读（需先选目标租户）", "owner_only 对非 owner 不可见；敏感字段 ***"},
						{"自定义应用 CRUD / 安装 / 撤销 / 治理申请审批", "禁止（403）", "允许（二次确认+审计）", "控制台只读；代写未拍板", "安装即全部 scopes（勾选 UI 未闭环）"},
						{"内置应用安装/撤销/审批 / 治理策略", "禁止", "禁止", "允许（平台治理 tab，按租户）", "仅平台管理员；策略写审计"},
						{"数据源注册 / 连接测试 / 映射 / 预览 / 同步 / 凭据写", "禁止", "允许（owner/ops）", "控制台只读；代写未拍板", "源端只读；凭据只写不读；二次确认"},
						{"能力版本验收 / 推进 / 回滚", "禁止", "允许（owner/ops；验收硬闸）", "控制台只读", "published 不可变；回滚只回声明"},
						{"规则设置（启停/负责人/阈值/流程绑定）", "禁止", "提交提案 / 按策略审批，批准后回读", "按接口身份（同权限模型）", "受保护键不能经 config_patch / 应用保存"},
						{"LLM 网关（租户：虚拟密钥/钱包/账本/租约）", "只读", "允许（owner/ops；写二次确认）", "控制台只读（平台成本视图）", "虚拟密钥明文只显示一次；不打印/不落日志"},
						{"LLM 网关平台（模型/路由/上游密钥/租户收费开关）", "禁止", "禁止", "允许（平台管理员；二次确认+原因+审计）", "成本价仅平台可见；上游密钥不回明文"},
						{"租户管理 / 平台治理 / 账号与角色", "禁止", "禁止", "允许（平台管理员）", "新建租户/建号/改角色/重置密码写审计"},
						{"MCP 工具 / 审批", "读允许、写禁止", "读允许；写按工具；审批人类专用", "按平台身份 + 工具硬闸", "Agent key 无控制台角色、不能批；审批不能自批"},
					},
				},
			},
			Lists: []cosGuideList{{
				Title: "红线（任一违反即停）",
				Items: []string{
					"不共享管理员/个人账号；只给独立最小权限只读凭据；可撤销可轮换。",
					"不直连客户数据库；数据插件只读，不写回源端；写回另立动作契约 + 审批 + 预检 + 写后回读。",
					"不在聊天/邮件/工单/截图/文档/URL/config 里放密钥；凭据只写不读；*** 占位不写回 config。",
					"不填内网/本机/跳转地址；不绕过 SSRF/重定向拦截；不把 HTML 当 JSON 接口。",
					"不把空数据/部分数据当成功；complete=false 不验收；不伪造数字/截图。",
					"不物理删数据（删除只出候选，purge 需审批）；event_log 只追加；「屏上不显示」不等于删库。",
					"不私改规则/口径/权限；规则阈值走规则设置或提案审批；受保护键不能经 config_patch。",
					"Agent/LLM 只读或提案，不持写权、不代批；审批只能人拍板且不能自批。",
					"不跨租户读写；不把平台管理员控制台钻取只读当 second owner。",
					"不把未闭环能力当已可用（scope 勾选 UI、config_patch 乐观锁、应用 catalog/发布、平台代写、向导 source_path 持久化、通用分页/增量、auto_sync 统一键）。",
				},
			}},
			Notes: []string{
				"权限矩阵是验收基线：viewer 写请求服务端一律 403 READ_ONLY_ROLE；前端不渲染写入口只是体验，不是安全边界。",
				"平台管理员控制台钻取目标租户页面当前只读；代写权限模型未拍板，不要把代写当功能前提。",
			},
		},

		// ---- ⑦ 标准文档索引 ----
		{
			ID:      "docs",
			No:      "⑦",
			Title:   "标准文档索引",
			Summary: "路径都是 commitment-os 仓库 main 里的真文档（可选中复制/一键复制）；Alma 只放页面摘要。",
			Intro: []string{
				"以下路径在 commitment-os 仓库（主仓 main），Alma 只放页面摘要；页面数据改动以这些文档为准并回改 cos_admin_guide_content.go。路径文本可直接选中复制，也可点复制按钮。",
			},
			Actions: []cosGuideAction{
				cosGuideTab("去租户管理", "tenants"),
				cosGuideSec("去应用市场", cosSecApps, true),
				cosGuideSec("去数据源", cosSecSources, true),
				cosGuideTab("去 LLM 网关", "llm"),
			},
			Copies: []cosGuideCopy{{
				Key:    "docs-index",
				Title:  "标准文档索引（路径清单，可复制）",
				Button: "复制文档索引",
				Text:   docsIndex,
			}},
			Tables: []cosGuideTable{{
				Title:   "文档与路径",
				Head:    []string{"文档", "路径（可复制）", "用途 / 状态"},
				Weights: []float32{1.15, 1.85, 1.4},
				Rows: [][]string{
					{"客户 IT 数据与应用接入指南", "docs/runbooks/客户IT数据与应用接入指南.md", "客户 IT 自助向导（角色/流程/模板/六步/错误/验收/运维）"},
					{"客户 IT 接入一页清单", "docs/runbooks/客户IT接入一页清单.md", "可打印/签字：开工前、六步、验收数字、红线"},
					{"客户 IT 接入标准", "docs/specs/2026-12-31-客户IT接入标准.md", "CIT-01..55 + §9 硬门槛/已修/未闭环 + 13 类 242 字段词典"},
					{"资料索引", "docs/runbooks/README.md", "按角色选文、新旧文档对照、发客户判断规则"},
					{"App Manifest v1 标准", "docs/specs/2026-12-31-Orvia应用插件标准-App-Manifest-v1.md", "目标契约草案（含 schema contracts/app-manifest.v1.schema.json；运行时未实现）"},
					{"规范③ 应用上架/数据/规则映射", "docs/specs/2026-12-31-MCP应用上架数据与规则映射规范.md", "MCP、应用上架授权、数据同步、规则映射规范与缺口"},
					{"规范① OS 前端模板规范", "docs/specs/2026-12-31-OS前端模板规范（Orca源代码基线）.md", "壳层/视觉/A11Y/复制/测试守卫（Orca 基线）"},
					{"新客户实施方法手册", "docs/runbooks/新客户实施方法手册.md", "内部八步实施方法"},
					{"应用开发者接入指南", "docs/应用开发者接入指南.md", "开发者接入、数据 API/MCP 说明"},
					{"数据口径笔记 / 口径单源登记", "docs/数据口径笔记.md · docs/口径单源登记.md", "金额分/时区/状态映射/费率口径与事故沉淀"},
					{"统一对象注册表", "contracts/object-registry.v1.json", "3 systems / 21 objects / 18 metrics / 22 actions / 11 knowledge / 9 policies"},
					{"Alma 本页代码", "desktop-native/internal/app/cos_admin_guide.go · cos_admin_guide_content.go", "页面渲染/跳转 + 结构化内容数据（本仓）"},
				},
			}},
			Notes: []string{
				"客户 IT 指南与接入标准 v1 已合 commitment-os main（PR #171 @ 7324e510）；若文档后续更新，以文档为准并同步本页摘要与版本号。",
				"App Manifest v1 仍是目标契约草案：禁止把 v1 清单/目录/版本发布当已可用；当前操作按第②章应用市场表单。",
				"所有文档与页面都不含密钥；需要凭据时只在 COS 向导/编辑凭据输入框粘贴，凭据只写不读。",
			},
		},
	}
}
