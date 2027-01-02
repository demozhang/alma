# Alma r2 整合：能力注册表一期 + LLM Gateway 前端 UI —— 验收回执（2026-12-31）

> 目标：把能力注册表前端分支与 LLM Gateway 前端分支统一整合到最新
> `release/cos-20261231-r2`，解重叠冲突、独立评审、跑完整验收与 wasm 构建，
> 形成可做 staging 验收的单一分支。**不部署生产、不构建上线包、不改服务器。**

## 0. 结论

- 新整合分支：`feat/cos-r2-capability-llm-ui-20261231`
  - worktree：`/Users/zhanglei/.pi-projects/alma-poc/feat-cos-r2-capability-llm-ui-20261231`
  - 基线：`release/cos-20261231-r2` @ `f6bef5df1`（整合期间 r2 从 `edb95ae95` 前进 1 个测试提交
    `test(cos): 合发整合守卫——⌘K 会话切换沿用草稿隔离与划词重置`；已 rebase 到 `f6bef5df1` 后重跑全部验收）。
- 合入顺序（rebase 后线性历史，`f6bef5df1..HEAD` 共 7 个提交）：
  1. `93023e1ca` feat(cos): 租户能力注册表前端门控与回退（能力注册表一期）
  2. `72cd57975` fix(cos): 能力门控 rebase 到最新 batch 后保持 UVD/盛包外观一致
  3. `ca5270637` feat(cos): 平台管理员 LLM 网关 tab + 租户 LLM 网关/用量账单页（前端）
  4. `a1ab7b798` feat(cos): LLM 网关最小输入改造——平台一键初始化 + 租户一键默认密钥
  5. `f157a486f` fix(cos): LLM 网关前端迁到最新基线——409 默认密钥读真实顶层 key、按钮守卫登记与验收回执
  6. `f3576f8e9` fix(cos): LLM 网关前端适配 PR #163（租户隐藏成本、topup 不改变计费开关）
  7. `3b1b8bd85` fix(cos): r2 整合收尾——LLM 网关设置项图标、19 项设置计数与 7 个租户级控制台页
- 结论：**可进入 staging 验收**（前端侧门禁全绿；2 个既有时间相关失败与按钮守卫 18 项既有失败
  均在干净 r2 基线复现一致）。本次未部署；本分支仅前端改动，无租户硬分支新增、无密钥/假数据。

## 1. 冲突与解决摘要

两条源分支：能力注册表 `65601e9a8`（2 提交，基线 `edb95ae95`）；LLM UI `ec62b0461`（4 提交链
`4bfebb995/502ec5e11/9b8626dc0/ec62b0461`，基于旧 `1f7c024b9`）。按「先能力注册表、后 LLM UI」顺序
合入时 **文本层无冲突**（LLM 侧新增文件为主，原重叠文件均为独立行自动合并）。完整测试暴露的
**语义重叠** 3 处，已最小修复：

| 位置 | 现象 | 解决 |
|---|---|---|
| `cos_search_test.go`、`cos_uvd_settings_test.go` | r2 新增的 18 项设置搜索/UVD 设置测试仍断言 18 项、系统与安全组 4 项；LLM UI 合法新增「LLM 网关」设置项后为 19 项、该组 5 项 | 更新期望为 19 项 / 5 项（不是放宽断言；`cos_nav_settings_test.go` 已由 LLM 分支同步为 19 项/30 分区） |
| `cos_alma_fusion.go` `cosSectionIcon` | UVD 设置成员图标守卫要求每个设置项不能落到默认盾牌，新「LLM 网关」无映射 | 新增 `case cosSecLlmGateway: return bpIKeyRound`（钥匙图标） |
| `cos_console_drill.go`（及测试注释） | B 把 LLM 网关纳入控制台租户级分区后，文案仍写「这 6 个租户级页面」 | 文案/注释改为 7 个租户级页面（含 LLM 网关） |

保留双方全部功能与测试：r2 @ `f6bef5df1` 的 `cos_r2_release_integration_test.go` 随 rebase 保留并通过；
能力注册表 2 提交、LLM 网关 4 提交及两侧验收回执文档原样保留。

## 2. 独立评审结论（需求第 2 项）

| 评审点 | 结论 | 证据 |
|---|---|---|
| 能力门控默认/off 回退 | 通过 | `COS_CAPABILITY_GATE` 默认开；`off/0/false/no/legacy/disabled` 完全走旧判定且不发请求；404/403/500/网络失败标记 ok=false 回退旧展示名、2 分钟重试；缺 key 不隐藏；`cosTenantCapEnsure` 缓存 6h + 按租户/账号/角色隔离；退出/401 清内存 |
| UVD/盛包 parity 不变 | 通过 | `TestCosTenantCapabilityParityWithLegacyForUVDAndShengbao`（UVD、盛包两子用例）比较门控 off 与 on 的侧栏、⌘K、右栏、无人车判定完全一致；设置页仍由既有 `cosAvail` 过滤，未改外观 |
| LLM UI：租户不显示 provider_cost_cents | 通过 | 租户 `cosLlmUsageTotals/By/LedgerRow` 结构不含该字段（旧响应带该字段反序列化也丢弃）；钱包/账本只显示 tokens/调用/平台费；测试 `TestCosLlmGatewayTenantHidesProviderCost` |
| LLM UI：topup 不改 billing | 通过 | 表单文案「只增加余额并写钱包流水，不改变计费开关」；充值后钱包仍 `billing_enabled=false` 显示「仅记账，不向租户收费」；测试 `TestCosLlmGatewayTopupKeepsBillingOff` |
| LLM UI：平台 manager 成本显示 | 通过 | 平台 `cosPlatformLlmTenantUsage.ProviderCostCents` 保留，租户概览显示「成本 ¥…」；测试 `TestCosPlatformLlmTenantCostStillShown`；平台写操作 `s.client.platform` 闸 + 二次确认 + 审计提示 |
| LLM UI：409 顶层 key 解析 | 通过 | `cosLlmDefaultKeyExistsMask` 读顶层 `key`（`_key_view` 对象，掩码 `key.key`），兼容旧 `extra.key` 与纯字符串；测试用真实后端形状 |
| 无租户硬编码新增 | 通过 | `TestCosTenantCapabilityGuard` 扫描非测试 `.go`（去注释）禁止 `TEN-…` 硬编码与新增租户名分支；LLM 两个新文件无租户名/ID；同时移除了 `cosSwitchToUnmannedLedgerBtn` 原先写死的 `TEN-2304A003CD164EDC` |
| 按钮守卫 allow-list | 通过 | `btn_guard_test.go` 新增 4 项均为 LLM 自绘 tab 胶囊/高级折叠头（非文本按钮）；`TestButtonsDrawThroughMgBtn` 失败清单与干净 r2 基线 18 项逐行一致（diff 为空），LLM 新增 0 |
| 无密钥/假数据 | 通过 | 非测试代码无明文密钥/租户 ID；上游 key 输入 `Password()` 且提交后立刻清空；虚拟 key 明文只展示一次、关闭/换租户清空；测试中 `sk-test`/`sk-x` 仅为占位桩 |

## 3. 验证实跑数字（`desktop-native/`，当前 HEAD `3b1b8bd85`）

| 检查 | 命令 | 结果 |
|---|---|---|
| gofmt | `gofmt -l $(git diff --name-only f6bef5df1 -- '*.go')`（26 个改动 go 文件） | 空输出，exit 0 |
| 编译 | `go build ./...` | exit 0 |
| wasm 构建 | `GOOS=js GOARCH=wasm go build -mod=readonly ./internal/app` | exit 0 |
| wasm 根包（可选） | `GOOS=js GOARCH=wasm go build -mod=readonly -o /tmp/alma-r2-integ-optional.wasm .` | exit 0 |
| 定向测试 | `go test ./internal/app -run 'TestCosTenantCapability\|TestCosLlmGateway\|TestCosPlatformLlm' -count=1` | **31 pass / 0 fail**（ok 2.852s） |
| 完整验收 | `go test ./internal/app -run 'Cos\|Sidebar\|BdFetchFailure\|BdPickBoard' -count=1` | **1090 pass / 6 skip / 2 fail**（65.0s，exit 1） |
| 完整验收（跳过 2 个既有时间相关） | 同上加 `-skip 'TestCosWBPlannedEventsUsesFutureRemindAndEscalate\|TestCosWBStatusGroupsShowPlannedAndClosed'` | **1090 pass / 6 skip / 0 fail，exit 0**（65.7s） |
| 既有失败基线复现 | 干净 r2 worktree `f6bef5df1` 只跑 `TestCosWBPlannedEventsUsesFutureRemindAndEscalate\|TestCosWBStatusGroupsShowPlannedAndClosed` | 两测试同样 FAIL（exit 1） |
| 按钮守卫 | `go test ./internal/app -run 'TestButtonsDrawThroughMgBtn' -count=1` | FAIL（基线既有 18 项，失败清单与干净 r2 基线 `diff` 为空；LLM 新增 0） |

## 4. staging 验收前仍需准备（LLM Gateway 相关）

后端（COS `origin/main` 已含 PR #159/#163/#164/#166，对应 `b94bebd9`/`df29faed` 等）需部署到位：
- 租户端点：`/v1/tenants/{tid}/llm/keys`、`/keys/{id}/revoke`、`/keys/default`、`/wallet`、`/wallet/topup`、`/usage`、`/ledger`、`/leases`；
- 平台端点：`/v1/platform/llm/overview`、`/models`、`/routes`、`/upstream-keys`、`/tenants`、`/bootstrap`（全部平台管理员闸）；
- 能力注册表：`GET /v1/tenants/{tid}/capability-registry`（PR #164 已合）；
- 环境：`LLM_VAULT_MASTER_KEY`、`llm_gateway_enabled`（默认 false，决定平台概览「未启用」横幅及能力表 `llm_gateway` 值）。

前端尚未接线、若 staging 验收范围包含则需后续补：
- COS 后端 PR #166（`fd166823`）新增的平台租户 billing 开关 `PUT /v1/platform/llm/tenants/{tid}/billing`
  与平台单租户成本明细 `GET /v1/platform/llm/tenants/{tid}/usage`、`/ledger`：本前端平台 tab 目前只有
  租户概览摘要（成本/调用/钱包），**无 billing 开关与单租户下钻明细 UI**；
- 能力表 `llm_gateway` key（scope=setting）前端暂未用于隐藏设置里的 LLM 网关项（能力一期计划 §3.2
  明确未改设置页外观；当前显示由页面本身决定，网关未启用时平台概览会提示）；
- staging 账号：平台管理员账号 + 租户 owner/ops/viewer 各一，用于验证写按钮/只读/二次确认/控制台 drill-in 只读；
- 真实浏览器验收（本次仅 Go 单测 + mock 桩 + wasm 构建，未起真实 staging 后端）。
