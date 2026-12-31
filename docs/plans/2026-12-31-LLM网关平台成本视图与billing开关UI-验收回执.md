# Alma 前端：LLM Gateway 平台管理员成本视图 + billing 开关 UI —— 验收回执（2026-12-31）

> 目标：在 Alma 前端补齐 LLM Gateway 平台管理员专用成本视图与 billing 开关 UI，
> 对接 COS PR #166 新端点，落在最新 `release/cos-20261231-r2` 上。
> **不部署生产、不构建上线包、不改服务器、不改后端。**

## 0. 结论

- 分支：`feat/cos-r2-llm-platform-controls-ui-20261231`
  - worktree：`/Users/zhanglei/alma-wt/cos-r2-llm-controls`
  - 基线：`fork/release/cos-20261231-r2` @ `c2d11c81c`（PR #6 合并 tip，开工前 `git fetch fork` 核对未前进）
  - PR：https://github.com/demozhang/alma/pull/7 （base `release/cos-20261231-r2`）
- 改动全部在 `desktop-native/internal/app/`（仅前端，无后端/无部署/无租户硬分支/无假数据/无密钥）：
  - 新增 `cos_llm_gateway_platform_controls.go`（平台成本视图 + billing 开关客户端/状态/视图）
  - 新增 `cos_llm_gateway_platform_controls_test.go`（10 个 Go 测试）
  - 改 `cos_llm_gateway_platform.go`（平台 tab 非管理员闸、租户概览下钻入口、详情状态、刷新）
  - 改 `cos_llm_gateway.go`（控制台 drill-in 只读：usage/ledger 改走平台专用端点、只读提示、不出现开关）
  - 改 `cos_human_text.go`（`LLM_BILLING_CONFIRM_REQUIRED` / `LLM_BILLING_REASON_REQUIRED` 字典；
    404 分支优先 known code 中文）
- 契约基线：`docs/plans/2026-12-31-LLM网关设置页与账单页-接口契约与页面清单.md` §3.7/§3.8/§4；
  COS 回执 `docs/receipts/2026-12-31-LLM-Gateway平台管理与成本视图.md`。

## 1. 接口对接核对（均仅平台管理员）

| 用途 | 方法 + 路径 | 请求/响应要点 | 前端落点 |
|---|---|---|---|
| 租户成本用量 | `GET /v1/platform/llm/tenants/{tenant_id}/usage?days=7` | 解析 `totals`/`by[]` 的 `provider_cost_cents`、`platform_charge_cents`、`cache_read_tokens`、`cache_write_tokens`、`calls`、`input/output_tokens`、`wallet`；带 Cookie 头 | 平台「系统管理 → LLM 网关 → 租户概览 → 查看成本与账单」；控制台 drill-in 只读「钱包与用量」 |
| 租户成本账本 | `GET /v1/platform/llm/tenants/{tenant_id}/ledger?limit=50`（客户端支持可选 `virtual_key_id`） | 解析 `provider_cost_cents`、`platform_charge_cents`、`cache_read_tokens`、`cache_write_tokens`、`billing_enabled`、`price_version`、`latency_ms`、`ttft_ms`、`trace_id`、`created_at` 等 | 平台租户成本视图「最近账本」；控制台 drill-in 只读「账本」 |
| billing 开关 | `PUT /v1/platform/llm/tenants/{tenant_id}/billing` | body `{enabled: bool, confirm: true, reason: 非空}`（Content-Type application/json、Cookie 头）；响应 `billing_enabled`/`billing_mode`/`changed`/`wallet`/`audit_event_id` | 平台租户成本视图「租户计费开关（仅平台管理员）」 |
| 错误映射 | `422 LLM_BILLING_CONFIRM_REQUIRED` / `422 LLM_BILLING_REASON_REQUIRED` / `404 TENANT_NOT_FOUND` / `403 PLATFORM_ADMIN_ONLY` | 按 code 给中文（`请完成二次确认后再修改租户计费开关` / `请填写修改租户计费开关的原因` / `未找到对应租户` / `仅平台管理员可操作`），其余回落 `cosHumanErrorText` | `cosPlatformLlmBillingErrText` + `cosHumanText` 字典；UI `cosErrLine` |

约束核对：
- 平台成本视图只调平台专用 `usage`/`ledger`/`billing`；测试断言平台管理员下钻时**零调用**
  `/v1/tenants/{tid}/llm/usage|ledger`（也未调租户 `/wallet`）。
- 租户自己的页面（owner/ops/viewer）仍只调 `/v1/tenants/{tid}/llm/*`，不展示 `provider_cost_cents`，
  不出现成本入口 / billing 开关；测试覆盖三种角色。
- 控制台 drill-in 只读上下文（平台控制台 + 目标租户 + `cosSecLlmGateway`）：钱包与用量/账本改走平台
  专用端点显示供应商成本，页面保持只读提示、无写按钮、无 billing 开关、切租户重置旧数据。
- 成本视图与账本不展示任何密钥材料（测试断言无 `llmk_`/`raw_key`/`api_key`/`sk-`）。
- billing 开关仅平台管理员平台页上下文提供；切换必须先点「开启/关闭向租户收费」进入确认态，
  填必填原因后点「确认开启/确认关闭」才发 PUT；「取消」零请求；缺原因零请求且保留确认态；
  成功后回读 usage/ledger、刷新租户列表并显示中文回执（changed true/false 区分，含审计 ID）；
  绝不调用 topup 或余额接口（测试断言无 topup/租户端点请求）。
- 非平台管理员：`cosPlatformAdminContent` 原有无权限提示；`cosPlatformLlmTab` 新增直接入口闸，
  零请求、无开关；403 `PLATFORM_ADMIN_ONLY` 中文提示测试覆盖。

## 2. 测试清单（新增 `cos_llm_gateway_platform_controls_test.go`，10 例）

1. `TestCosPlatformLlmCostUsageAndLedgerClient`：客户端 3 个端点路径/query/方法/头（Cookie/Content-Type）/body 钉死，解析成本字段与 wallet。
2. `TestCosPlatformLlmTenantCostViewDrillIn`：平台管理员下钻看到成本明细（来自 platform 端点），不调租户端点，返回租户概览清状态。
3. `TestCosPlatformLlmTenantCostEmptyAndErrorRetry`：空态 + 失败中文错误（不泄原始 token/HTTP 500）+「重试成本用量」/「重试账本」重拉。
4. `TestCosPlatformLlmBillingToggleConfirmReasonFlow`：二次确认、取消零请求、缺原因零请求+中文提示、成功 PUT+回读+changed=true 回执、同值 changed=false 回执、全程无 topup。
5. `TestCosPlatformLlmBillingErrorCodesChinese`：422 两种 code / 404 / 403 / Pydantic 中文映射 + 回执纯函数。
5b. `TestCosPlatformLlmCostEndpoint403Chinese`：平台成本/账本/billing 403 中文，不露英文 code/HTTP 状态。
6. `TestCosPlatformLlmBillingPutErrorChineseInUI`：UI 层 PUT 返回 422 两种 code / 404 / 403 中文提示且无英文泄漏。
7. `TestCosLlmGatewayTenantPageNoPlatformCostOrBillingToggle`：owner/ops/viewer 三个子用例，租户页无入口/开关/成本、零平台请求。
8. `TestCosPlatformLlmTabNonPlatformDeniedNoRequest`：非平台直接渲染平台 LLM tab → 仅提示无权限、零请求。
9. `TestCosConsoleDrillLlmGatewayReadOnlyUsesPlatformCostEndpoints`：drill-in 只读走平台 usage/ledger（含成本）、平台视图标签/只读提示、无写按钮/无开关、不走租户 usage/ledger/wallet、切租户刷新且不串数据。

## 3. 验证实跑数字（desktop-native/，基于 `c2d11c81c` + 本分支改动）

| 检查 | 命令 | 结果 |
|---|---|---|
| gofmt | `gofmt -l` 5 个改动 go 文件 | 空输出 |
| 编译 | `go build ./...` | exit 0 |
| wasm 构建 | `GOOS=js GOARCH=wasm go build -mod=readonly ./internal/app` | exit 0 |
| 定向新测试 | `go test ./internal/app -run '<10 个新测试名>' -count=1 -v` | **10 PASS / 0 FAIL** |
| 既有 LLM 测试 | `go test ./internal/app -run 'TestCosLlmGateway\|TestCosPlatformLlm' -count=1` | ok（1.512s） |
| 完整验收 | `go test ./internal/app -run 'Cos\|Sidebar\|BdFetchFailure\|BdPickBoard' -count=1` | **exit 1，恰好 2 FAIL**（71.432s） |
| 完整验收跳过既有 2 失败 | 同上加 `-skip 'TestCosWBPlannedEventsUsesFutureRemindAndEscalate\|TestCosWBStatusGroupsShowPlannedAndClosed'` | **1100 pass / 6 skip / 0 fail，exit 0**（-v 69.543s；非 -v 67.481s） |
| 既有失败基线确认 | 干净 r2 基线（改动前同机同 worktree）同一命令 | 同样恰好 2 FAIL：`TestCosWBPlannedEventsUsesFutureRemindAndEscalate` / `TestCosWBStatusGroupsShowPlannedAndClosed` |
| 按钮守卫 | `go test ./internal/app -run 'TestButtonsDrawThroughMgBtn' -count=1` | 失败清单与干净 r2 基线逐行一致（基线 18 = 当前 18，`diff` 空；本分支新增 0；未新增 allow-list 项） |

既有失败仅上述 2 个已知时间相关测试；本分支未改动相关逻辑，与干净 r2 基线一致。

## 4. 残余 / 未做 / 后续

1. **未部署、未做真实 staging/prod 浏览器验收**：需后端 COS 部署包含 PR #166（平台成本端点 + billing 开关 + 迁移 0100）后，用平台管理员账号与租户 owner/ops/viewer 账号做真机验收；本次仅 Go 单测 + httptest 桩 + wasm 构建。
2. `TestButtonsDrawThroughMgBtn` 在干净 r2 基线已有 18 项既有失败（本轮未修、未新增）。
3. 平台租户成本视图的 `days` 固定 7 天（契约默认值），未做天数切换 UI；客户端 `cosPlatformLlmCostLedger` 已支持可选 `virtual_key_id` 但未加筛选控件。
4. 平台管理员控制台 drill-in 的租户 LLM 页中，「虚拟密钥 / 租约」两个既有只读 tab 仍走租户只读端点（本轮只按契约把 usage/ledger/wallet 成本视图切到平台专用端点；未改后端只读闸）。
5. billing 启用时不强制校验模型成本是否已填（沿用后端口径：成本 0 → 计费 0，不猜价；管理员应先在模型目录 PATCH 真实成本）。
6. 若合并后 r2 又有新提交，需按常规合并/rebase 再跑一次上述门禁（本 PR 不 force push、不覆盖他人分支）。
