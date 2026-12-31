# 应用管理三块审核与修复回执（2026-12-30）

分支：`feat/app-mgmt-audit-20261230`（基于 9118fbd29，未 push）。范围：应用市场 /
平台治理·应用与权限 / 能力版本 三块前端（desktop-native/internal/app），未改后端/权限/教练。

## 只读实测真值（本地 8011/8010 + staging agent.ccme.cc，只读）

- 本地租户 TEN-39A1D2B883C44122 与 staging TEN-557C888A7D55476B 均为 4 个内置/外部应用
  （ai/wfadmin 内置，langbot/github 外部），全部 `installed=false`；无自定义应用、无治理申请。
  → 「未安装无指引」是当前真实主路径。
- 治理策略两环境均为 `install_approval_required=false, require_reason=false`。
- 能力版本：两插件（aichat/shengbao-waylink）均 `count=0` → 空态与登记表单是真实主路径。
- 权限边界实测：viewer 三读 200、写 403 `READ_ONLY_ROLE`（中文 RFC7807）；
  后端 install/revoke 内置应用要求平台管理员（slack_apps.py require_platform_admin）。
- 后端 create_app_request：scopes=None → 默认申请清单全部 scopes（「空=全部权限」属实）；
  require_reason 策略下空原因 422 `APP_REQUEST_REASON_REQUIRED`（中文 detail）。
- 422 Pydantic 数组错误真值：`{"detail":[{"type":"list_type","msg":"Input should be a valid list",...}]}`；
  404 英文 detail：`Unknown Slack app 'nonexistent'.`、`VERSION_NOT_FOUND detail=版本ID`。

## 修复项（含旧 P2 六项核实）

1. 内置/外部应用未安装无指引（旧 P2）：卡片现在区分已安装/未安装，
   未安装给两条安装路径指引（平台管理员「系统管理 · 平台治理」直接装 / 本租户提交治理申请）。
2. 治理申请无确认（旧 P2）：提交改两步确认——点击「提交申请」先客户端校验
   （应用已选/原因≤300/scope 不超出该应用可申请权限/策略要求原因时必填），
   确认行列出应用与权限；权限范围为空时黄色警示「未填写＝申请全部权限：<全部清单>」，
   确认后才 POST，只发一次（守卫测试断言确认步骤不发请求）。
3. 策略读取失败静默（旧 P2）：cosAppsGovernanceFor 单独返回 polErr，
   失败显示「治理策略读取失败」块 + 重试按钮（技术详情折叠保留原文，主文案中文）。
4. 控制台面包屑（旧 P2）：控制台模式下 6 个租户级页面面包屑从「← 设置」改「← 系统管理」，
   回 cosSecPlatformAdmin，不再跳出控制台；普通租户视图不变。
5. ②/③ 编号（旧 P2）：映射与权限页 tab「② 保存映射 / ③ 权限约束」→「字段映射 / 权限约束」
   （去编号同时避免 tab 与保存按钮同名点击歧义）。
6. 422/英文错误（旧 P2）：cosAppRawErr/cosCapabilityRawError 保留 HTTP 状态标记；
   cosHumanHTTPStatusText 新增 422 专箱 + 404/409 中文 detail 优先；
   新增 cosHumanPydanticSummary（文件末尾追加）把 Pydantic msg（list/string/int/length/
   field required/Value error 等）与 INVALID_APP_SCOPES/SLACK_APP_NOT_FOUND 等英文 detail
   转中文；cosRuleProposalError 兜底文案改中性「操作失败（HTTP n）」。
7. 治理申请卡 kind 标签 bug：原来用应用类型映射渲染请求 kind（install/reauthorize →
   「其他类型」），改 cosPlatformRequestKindLabel 并补「reauthorize → 重新授权申请」。
8. 审计提示补齐：安装/撤销/批准申请确认文案补「（写审计）」；批准确认列出将授予的权限。
9. 共享映射追加区纪律：cos_human_text.go 新映射函数全部在文件末尾追加；
   仅 cosHumanErrorText/cosHumanHTTPStatusText 各加一个挂钩分支（已在 commit message 注明）。

## 通过项（未改）

- 卡片信息可懂：图标+名称+kind 徽章+「可申请权限/已授权权限」分列中文；scope 词表 10 项
  全部有中文（cosHumanScopeLabel）；技术详情折叠不占主文案。
- 自定义应用表单：客户端校验完整中文报错；保存两步确认+写审计提示；secret 只写不读。
- 删除/安装/撤销：两步确认 + 成功后自动刷新回读（cosAppAction → cosAppsFetch）。
- 能力版本：状态标签齐全（草稿/已验证/已批准/已发布/已淘汰/已隔离）、逐级推进按钮带目标
  状态二次确认、回滚二次确认、验收按钮（非草稿显示）、登记表单客户端必填校验、写后重拉。
- 平台治理：内置应用安装/撤销确认列出授权+写审计、策略保存确认、待审批批准/驳回确认+
  写审计、govErr 可见+可刷新、内置应用审批只读提示（后端平台管理员闸一致）。
- 入口可达：控制台 9 个导航项（三页系统管理 + 6 个租户级深链）+ 目标租户 drill 选择器；
  未选租户中性空态、不发请求（既有守卫测试全绿）。

## 后端缺口 / 待产品口径（如实列出，未编造）

- 应用市场安装不支持按 scope 勾选：install 总是授予全部 available_scopes（确认文案已明示）；
  若要逐项勾选需前端复选框 + 后端已支持 scopes 参数，属产品增强（P2，未做）。
- 应用市场撤销/安装后 note 无「写审计」字样（后端 install/revoke 写 event_log 审计，
  前端仅治理类写操作提示审计）——本次已在确认文案补提示，note 口径可后续统一。
- 能力版本「验收」按钮在无版本数据的环境永不出现（两环境 count=0），验收流程
  （acceptance POST + gate_required 提示）以既有代码与测试覆盖为准，缺真实数据实测。
- 无人车租户的 ops 内置应用本地不可见（后端 has_plugin_order_objects 过滤），
  平台治理页用 cosBuiltinAppIDs 过滤展示，两者口径已对齐，无需改。

## 验收证据

- gofmt -l 改动文件：空（10 个文件全部干净）。
- go build ./...：通过。
- GOOS=js GOARCH=wasm go build -mod=readonly ./internal/app：通过。
- go test ./internal/app -run 'Cos|Sidebar|BdFetchFailure|BdPickBoard' -count=1：
  616 passed / 0 failed（64s）；其中本次新增 10 个守卫测试全绿
  （gov 校验/kind 标签/Pydantic 中文/策略失败可见重试/内置指引/两步确认流/策略必填拦截/
  批准列权限/控制台面包屑/能力版本错误中文）。
