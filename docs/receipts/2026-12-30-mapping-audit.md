# 映射与权限（cos_config_center）彻底走查与修复 · 2026-12-30

分支 feat/mapping-audit-20261230，基线 9118fbd29（已含 config-safe 55e0d5072 的 P0 修复，
cos_config_center.go/_test.go 与 55e0d5072 完全一致，对象类型中文映射也在）。

## 一、真实数据核对（本地 8011 只读，TEN-39A1D2B883C44122）

- shengbao-waylink：**10 对象 / 207 字段**，全部 field_map 条目为富声明 dict；
  **12 条 transform=yuan_to_cents**（金额类换算）；全部对象带对象级未知键 `view:"raw"`。
- 全部 207 个 target 都在其对象类型的后端 STANDARD_OBJECT_FIELDS 内（0 个词典外）。
- 顶层受保护键（notices/rule_settings/work_ledger/local_fields/access_mode）前端 patch 不碰 ✓。
- capabilities 不存在 → 权限 tab 走 derived（旧格式包装）路径，真实可用路径。
- 后端 PATCH 写门槛 require_card_writer 只认 owner/ops（role_guard.py:27-38）；
  平台管理员钻取目标租户时写必 403 OPS_WRITE_ONLY（403 中文映射已有）。
- 后端数组整体替换（_merge_config_patch list 分支），dict 递归合并；「***」不写、null 删键。
- 后端 validate_mapping 不校验 target 是否在词典内 → 自由文本错拼会「静默失效」，
  前端候选下拉是对此的兜底（P1）。

## 二、已通过项（走查确认，未改或已修复）

- 对象选择器从当前 config 实际 objects 派生（10 对象可切换、未知类型不丢、标签含原始 type+主键）。
- 类型白名单 13 类与后端 KNOWN_OBJECT_TYPES 完全对齐。
- 编辑对象时 transform/未知键保留（对象级 view/source_url 等保留；条目级 transform 保留）——测试+真实数据双验证。
- 映射保存：保存前重读服务端最新 config 做 read-modify-write + 保存后回读校验（target/meaning/unit），
  确认文案写清「仅替换对象 N，其余原样保留」+ 控制台钻取时带「目标租户」。
- 空态/加载/失败重试：无插件/无行/无能力各有中文空态；加载中提示；错误中文块+重试按钮。
- 错误中文化：422 CONFIG_PATCH_FORBIDDEN_FIELD→「该配置项不允许修改」、403 OPS_WRITE_ONLY→「仅运营人员可操作」、
  PLUGIN_NOT_FOUND、500 兜底等均已覆盖；技术详情进折叠。
- 权限 tab 展示：能力 ID/版本/域/风险等级/对象类型/可见范围徽标/映射字段数/描述摘要齐全，
  可见范围动作化菜单（「改为 …」）避免与当前值按钮文案撞车。

## 三、本次修复清单

1. **权限保存补 read-modify-write + 回读校验（P0 同级别）**：
   此前 cosConfigSavePerm 直接用加载时旧快照整份回发 capabilities——后端数组整体替换，
   并发窗口内别人的能力改动会被旧快照覆盖。现在保存前重读最新 config，按能力 ID 只应用
   UI 编辑过的行（其余以服务端为准、消失的不复活），保存后回读校验本次写入的行，
   不一致走中文错误块；编辑全部未匹配时提示「可能已被并发修改，已按最新数据刷新」。
2. **derived 权限保存丢 view/source_path（P0 数据安全）**：
   旧格式包装能力声明时 implementation 漏搬对象级 view（真实盛包 10 对象全是 view=raw）；
   后端 get_object_mappings 读 impl.view 决定「同一响应取哪份行」（父单聚合），丢失会改变取行行为。
   现在 view/source_path 一并搬入并加守卫测试。
3. **标准字段候选下拉（P1）**：每行「平台标准字段」旁新增 ▾ 候选菜单——按当前对象类型列出
   后端 STANDARD_OBJECT_FIELDS 同源词典（13 类），显示「字段 · 中文含义」，数值字段标
   「（数值·需单位）」，已在其他行使用过的置灰；选中自动填入 target 并在含义为空时预填
   中文含义。自由文本仍允许（词典外字段后端不校验）。
4. **数值字段 unit 预检与后端同源**：前端此前只拦 3 个（balance_cents/amount_cents/
   battery_percent），漏掉 credit_limit_cents 等 10 个 *_cents——前端放行、后端 422 才报。
   现内嵌 field_semantics.json 同源表（93 字段），按 unit∈{分,%,元} 判定共 13 个，
   错误文案带平台单位提示与中文含义。
5. **②/③ 编号残留**：tab「② 保存映射」「③ 权限约束」→「字段映射」「权限约束」。
6. **控制台面包屑跳出**：平台控制台模式不再渲染「← 设置」面包屑（控制台无设置导航，
   点它跳业务设置页=跳出控制台），cosSettingsBreadcrumb 加 cosConsoleMode 守卫。
7. **控制台模式如实只读**：cosRoleCanManageConsole 对 platform 管理员返回可写，但后端
   require_card_writer 只认 owner/ops（平台管理员钻取目标租户写必 403）。config-center
   在控制台模式显示只读并给出中文说明（「用该租户的运营或所有者账号登录修改」），
   不再放一个必 403 的保存按钮。
8. **cosMappingPatchFor 非 map 条目保真**：objects 数组里的非 map 条目（罕见）原样保留，
   编辑下标改为按「第 N 个可编辑对象（map 条目）」定位数组下标。
9. 权限确认文案改为「仅更新所选能力的可见范围与敏感字段（其余能力原样保留）」；
   derived 迁移文案补充「字段映射会并入能力声明，不会丢」。

## 四、守卫测试（本次新增 9 个）

- TestCosPermApplyEditsAndVerify：按 ID 应用/消失不复活/回读校验（一致/不一致/消失）。
- TestCosCapabilitiesDerivedKeepsViewAndSourcePath：派生与迁移 patch 保 view/source_path + objects:null。
- TestCosMappingPatchKeepsNonMapEntries：非 map 条目保真 + 下标定位。
- TestCosNumericStdFieldMatchesBackendSemantics：13 数值字段 + 词典 13 类全覆盖 + credit_limit_cents 拦截。
- TestCosConfigMappingStdFieldPicker：▾ 菜单渲染词典条目（中文含义/数值标记）→ 选中填入 target。
- TestCosConfigTabsNoNumberingAndConsoleReadOnly：无 ②③ 残留；owner 可写；控制台模式无保存按钮+只读提示。
- TestCosSettingsBreadcrumbHiddenInConsoleMode：控制台不显示「← 设置」；租户视图保留。
- TestCosConfigCenterPermSavePreservesOtherCapabilities：并发新增能力不被旧快照覆盖、
  编辑能力生效、未编辑能力（含 unknown 键）原样、回读校验通过。
- TestCosMappingRoundTripLargeOrderObject：真实 34 行规模 round-trip 不丢行/不丢 transform。

## 五、后端缺口 / 待产品口径（如实记录，前端不造假）

1. 后端无按对象/按能力写口、无版本校验（无乐观锁）：前端 read-modify-write 把并发覆盖
   窗口压到 PATCH 本身，但 PATCH 与 PATCH 之间仍是 last-write-wins。如需强一致需后端
   加版本/ETag 或按对象写口。
2. 平台管理员对目标租户写权限：后端 require_card_writer 只认 owner/ops。前端已如实只读；
   若产品希望平台管理员可写，需后端决策（如 drill 时带租户角色委派），不在前端范围。
3. 后端 validate_mapping 不校验 target ∈ STANDARD_OBJECT_FIELDS：错拼静默失效。前端候选
   下拉是兜底；是否在后端加「unknown target 警告」需产品口径（可能合法自定义字段）。
4. 权限 tab 敏感字段建议：field_semantics.json 里 sensitive=True 的字段（金额类等）可做
   「一键带入敏感字段」的 P2 增强，本轮未做。
5. derived 迁移（objects→capabilities）后 objects 键被删除，字段映射全部并入能力声明——
   后端 get_object_mappings 优先读 capabilities，行为一致；但迁移不可逆（无恢复 objects
   的写口），如产品希望保留双写需后端支持。

## 六、验收命令与数字

- gofmt -l 改动 4 文件：空
- go build ./...：通过（rc=0 无输出）
- GOOS=js GOARCH=wasm go build -mod=readonly ./internal/app：通过（rc=0 无输出）
- go test ./internal/app -run 'Cos|Sidebar|BdFetchFailure|BdPickBoard' -count=1：
  **ok 104.799s（622 个测试全绿，重跑两次；首次跑出现过一次 TestCosAskModelMenuLoadRetry
  并发 flaky——与本次改动无关的既有测试，单独跑 5/5 通过，重跑套件全绿）**
