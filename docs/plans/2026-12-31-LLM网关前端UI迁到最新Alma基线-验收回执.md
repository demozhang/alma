# LLM 网关前端 UI 迁到 Alma 最新基线 —— 验收回执（2026-12-31）

> 目标：把 LLM Gateway 前端 UI 候选分支（`feat/llm-gateway-ui-defaults-20261231` @ `4a918e32f`，
> 含 UI 首次提交 `09919a2c3`）迁到 Alma 最新 COS batch 基线并完成本地验收；不部署、不 push、
> 不合入生产 batch 之外的分支，不打印密钥。

## 0. 结论

- 候选 2 个提交已 **cherry-pick 干净落到最新基线**（无冲突），位于独立 worktree/分支：
  - worktree：`/Users/zhanglei/alma-wt/llm-gateway-ui-rebase`
  - 分支：`feat/llm-gateway-ui-rebase-20261231`
  - 基线：`fork/feat/cos-batch-20261230` @ `1f7c024b9b0b655c21b4f24f9993beb8521eccd0`
    （`git fetch fork` 后确认，今天最新 batch；未碰另一线程的 `capability-registry-20261231` worktree/分支）
  - `09919a2c3` → `4bfebb995`（平台 LLM 网关 tab + 租户 LLM 网关/用量账单页）
  - `4a918e32f` → `502ec5e11`（最小输入改造：平台一键初始化 + 租户一键默认密钥）
  - 本回执与契约/守卫修复同属本分支后续提交（本分支 HEAD；**未 push、未部署**）。
- 契约核对发现 **1 处前端/后端真实不一致并已最小修复前端**：`409 LLM_DEFAULT_KEY_EXISTS`
  响应是顶层 `key`（`_key_view` 对象，掩码在 `key.key`）+ 顶层 `wallet`，不是 `extra.key` 字符串；
  原前端读 `extra.key` 会拿不到掩码而弹错。修复后按真实形状读取（兼容嵌套/纯字符串），测试桩改为真实形状。
- 本地验收：定向 19/19 通过；完整验收 `999 pass / 2 fail / 6 skip`，2 个失败与干净基线 `1f7c024b9`
  完全一致（既有时间相关测试，未修）；`gofmt -l` 改动文件为空、`go build ./...` 与 wasm 构建绿。
- 结论：**可以合入 batch 分支**（纯前端、不引入租户硬分支、无后端新接口依赖、未改生产配置）；
  **上线前需要 staging 验收**（COS 后端 LLM 网关接口与 `LLM_VAULT_MASTER_KEY`、`llm_gateway_enabled`、
  平台管理员/租户账号角色都需在 staging 实际可用后再验收页面；本回执仅本地 Go 单测 + mock 桩验收）。

## 1. 改动文件（相对基线 `1f7c024b9`）

候选 cherry-pick 原样带入（10 文件，`git diff --stat 1f7c024b9..502ec5e11` = 4041+/10-）：

| 文件 | 说明 |
|---|---|
| `desktop-native/internal/app/cos_llm_gateway.go`（新） | 租户设置 → LLM 网关：虚拟密钥/钱包与用量/账本/租约 + 一键默认密钥 |
| `desktop-native/internal/app/cos_llm_gateway_platform.go`（新） | 平台管理员 系统管理 → LLM 网关 tab：概览/模型目录/路由别名/上游密钥（一键初始化）/租户概览 |
| `desktop-native/internal/app/cos_llm_gateway_ui_test.go`（新） | 守卫测试 19 项（路径/body/权限/只读/二次确认/明文一次/错误中文/切租户清态/成本不下发等） |
| `desktop-native/internal/app/cos_human_text.go` | LLM 网关错误 code 中文映射（LLM_*/MODEL_*/ROUTE_*/UPSTREAM_KEY_*/PLATFORM_ADMIN_ONLY 等） |
| `desktop-native/internal/app/cos_sections.go` | 分区路由/进入/刷新/清理挂 LLM 网关 |
| `desktop-native/internal/app/cos_settings.go` | 设置 → 系统与安全 增加「LLM 网关」项 |
| `desktop-native/internal/app/cos_platform_admin.go` | 平台管理员「系统管理」加 LLM 网关 tab |
| `desktop-native/internal/app/cos_console_drill.go` | 控制台目标租户 drill-in 纳入 `cosSecLlmGateway`（只读） |
| `desktop-native/internal/app/cos_console_drill_test.go` | drill 租户级分区清单测试补 LLM 网关 |
| `desktop-native/internal/app/cos_nav_settings_test.go` | 设置项 18→19、分区 29→30 |

本分支新增修复（1 提交）：

| 文件 | 说明 |
|---|---|
| `desktop-native/internal/app/cos_llm_gateway.go` | 修 `409 LLM_DEFAULT_KEY_EXISTS` 响应解析：顶层 `key` 对象（`key.key` 掩码）/嵌套 `extra.key`/纯字符串都支持 |
| `desktop-native/internal/app/cos_llm_gateway_ui_test.go` | 默认密钥 409 测试桩改为真实后端形状（顶层 `key` 对象 + `wallet`），新增 3 条解析断言；上游新增桩 `key`→`api_key` 对齐真实字段 |
| `desktop-native/internal/app/btn_guard_test.go` | 按钮守卫 allow-list 登记 4 个 LLM 网关自绘 tab 胶囊/高级折叠头（非文本按钮），新文件不再新增守卫违规 |
| `docs/plans/2026-12-31-LLM网关前端UI迁到最新Alma基线-验收回执.md` | 本回执 |

未改动他人分支/worktree；未改 COS 后端；未改生产配置；未打包上线。

## 2. 接口契约核对（真值：commitment-os `origin/main` @ `d7cfd040c`）

后端 LLM 网关文件自 `b94bebd9`（PR #159 合入）以来无改动；`core/app/main.py:334-338` 挂载 5 个 router
（`api` / `api_platform` / `bootstrap platform` / `bootstrap tenant` / `api_external`）。逐端点核对如下：

### 2.1 租户端点（`core/app/services/llm_gateway/api.py` + `bootstrap.py`）

| 前端调用（`cosLlmGateway*`） | 后端 | 字段核对 |
|---|---|---|
| `GET /v1/tenants/{tid}/llm/keys` | ✅ | `{keys:[{id,tenant_id,project_id,name,key(掩码),status,allow_models,rpm_limit,tpm_limit,concurrency_limit,spend_cap_cents,data_residency,billing_mode,created_at,revoked_at}]}` 全对上 |
| `POST .../llm/keys` | ✅ | body `name/allow_models/spend_cap_cents/rpm_limit/tpm_limit/concurrency_limit/project_id` 均为后端 `VirtualKeyIn` 字段；响应 `raw_key/key/...` 对上 |
| `POST .../llm/keys/{id}/revoke` | ✅ | 后端忽略请求体（前端发 `{}` 兼容）；404 `LLM_KEY_NOT_FOUND` 有中文映射 |
| `GET .../llm/wallet` | ✅ | `{wallet: null|{id,tenant_id,kind,balance_cents,credit_cents,credit_limit_cents,reserved_cents,available_cents,billing_enabled,billing_mode}}` 对上 |
| `POST .../llm/wallet/topup` | ✅ | body `{amount_cents,reason}`；响应 `{wallet}` 对上 |
| `GET .../llm/usage?days=7` | ✅ | `{days,totals{calls,input_tokens,output_tokens,provider_cost_cents,platform_charge_cents},by[...],wallet}` 对上 |
| `GET .../llm/ledger?limit=50` | ✅ | `{ledger:[{attempt_id,virtual_key_id,alias,model,provider,status,input_tokens,output_tokens,provider_cost_cents,platform_charge_cents,billing_enabled,latency_ms,created_at}]}` 对上 |
| `GET .../llm/leases?limit=50` | ✅ | `{leases:[{id,attempt_id,alias,model,provider,status,reserved_cost_cents,created_at}]}` 对上 |
| `POST .../llm/keys/default` | ✅（除 409 见下） | body 可空 `{name?}`；响应含 `raw_key`（仅此一次）+`allow_models`+`wallet` 等，前端结构全对上 |
| 409 `LLM_DEFAULT_KEY_EXISTS` | ⚠️→已修 | **真实响应**：`ProblemError.to_dict()` 把 `extra` 顶层展开 → `{"code":"LLM_DEFAULT_KEY_EXISTS","key":{..._key_view...},"wallet":{...}}`，掩码在 `key.key`；**原前端**按 `extra.key` 字符串解析 → 拿不到掩码回退成通用 409 错误块。已修 `cosLlmDefaultKeyExistsMask` 读顶层 `key.key`（兼容 `extra.key`/纯字符串），测试桩改真实形状 |
| `GET .../llm/key-defaults` | 未调用 | 后端存在（只读默认参数预填）；前端未消费（文案里硬编码默认参数），非契约冲突，可选后续 |

### 2.2 平台端点（`api_platform.py` + `bootstrap.py`，全部 `require_platform_admin`）

| 前端调用（`cosPlatformLlm*`） | 后端 | 字段核对 |
|---|---|---|
| `GET /v1/platform/llm/overview` | ✅ | `gateway_enabled/upstream_keys{total,active,disabled}/models{total,active,providers}/routes{total,aliases}/tenants{total,with_wallet,billing_enabled,virtual_keys_total,active_virtual_keys,pending_reconciliation_leases,balance_cents_total,reserved_cents_total}` 全对上 |
| `GET /v1/platform/llm/models` | ✅ | `{models,total,limit,offset}`；模型视图字段（含 4 个 `cost_*_cents_per_1m`/`context_window`/`reasoning`/`capabilities`/`region`/`status`/`revision`/`price_version`/`created_at`）对上 |
| `POST /v1/platform/llm/models` / `PATCH .../models/{id}` | ✅ | body 字段均为 `ModelUpsertIn`/`ModelPatchIn`；PATCH 用 `m.ID`（`LMD-…` 主键）对得上 `session.get(LlmModel, model_id)` |
| `GET /v1/platform/llm/routes` | ✅ | `{routes:[{id,alias,purpose,candidates,weights,failover_max,revision,created_at}]}` 对上 |
| `POST /v1/platform/llm/routes` / `PATCH .../routes/{id}` | ✅ | body `alias/candidates/purpose/failover_max` 均为后端字段；PATCH 用 `r.ID`（`LR-…`） |
| `GET /v1/platform/llm/upstream-keys` | ✅ | `{upstream_keys:[{id,provider,base_url,region,status,configured,updated_at}]}`；无任何密钥文本 |
| `POST /v1/platform/llm/upstream-keys` | ✅ | body `{provider,api_key,base_url?,region?}`；响应只回 `configured` 布尔 |
| `PATCH .../upstream-keys/{id}` | ✅ | body `{status: active\|disabled}`；用 `k.ID`（`LUK-…`） |
| `GET /v1/platform/llm/tenants` | ✅ | `{tenants:[{id,name,status,created_at,wallet,virtual_keys{total,active,revoked},usage_30d{...},pending_reconciliation_leases}]}` 对上 |
| `POST /v1/platform/llm/bootstrap` | ✅ | body 最小 `{api_key,provider:"deepseek"(固定),base_url?}`；响应 `upstream/created.{models,routes}/updated.{models,routes}/skipped_existing.{models,routes}/cost_unset/note` 对上（成本价不自动填） |
| `GET /v1/platform/llm/defaults` | 未调用 | 后端存在（只读默认参数预填）；前端固定默认值/文案，非契约冲突，可选后续 |

### 2.3 错误码与口径

- 后端实际会返回的 code 前端均有中文映射：`NOT_AUTHENTICATED` / `OPS_WRITE_ONLY` / `TENANT_FORBIDDEN` /
  `TENANT_NOT_FOUND` / `LLM_KEY_NOT_FOUND` / `PLATFORM_ADMIN_ONLY` / `MODEL_NOT_FOUND` / `ROUTE_NOT_FOUND` /
  `UPSTREAM_KEY_NOT_FOUND` / `LLM_VALIDATION` / `LLM_MODEL_CONFLICT` / `LLM_ROUTE_CONFLICT` / `LLM_DEFAULT_KEY_EXISTS`；
  Pydantic 422 数组错误走 `cosLlmGatewayDetailText` 中文化。
- 前端多映射了后端当前未产出的 code（`API_KEY_REQUIRED`/`UPSTREAM_KEY_NOT_CONFIGURED`/`LLM_BOOTSTRAP_FAILED`/
  `LLM_BOOTSTRAP_CONFLICT`/`LLM_DEFAULT_KEY_FAILED`/`LLM_WALLET_NOT_FOUND`/`LLM_GATEWAY_DISABLED`）——只是兜底文案，
  不编字段、不影响真实错误展示（空 key 前端本地拦截，后端返回 `LLM_VALIDATION` 中文 detail）。
- 权限：租户 owner/ops 写、viewer 只读；平台管理员 `cosLlmGatewayCanWrite=false` 只读（控制台 drill-in：
  `cosConsoleTenantSection` 已含 LLM 网关，按目标租户只读）；平台页 `s.client.platform` 硬门，非平台零请求。
- 敏感值：上游密钥输入框密码掩码、提交后立即清空、响应只回 `configured`；虚拟密钥 `raw_key` 只在签发响应
  显示一次（关闭后清空、列表仅掩码）。成本价仅平台页展示，租户页不请求平台模型端点（有测试钉死）。

## 3. 验证（均在本分支 worktree 实跑，2026-12-31）

| 命令 | 结果 |
|---|---|
| `gofmt -l <改动 11 个 .go 文件>` | 空（exit 0）；注：全仓 `internal/app` 有 44 个既有未 gofmt 文件，与本次无关 |
| `cd desktop-native && go build ./...` | exit 0 |
| `GOOS=js GOARCH=wasm go build -mod=readonly ./internal/app` | exit 0 |
| `go test ./internal/app -run 'TestCosLlmGateway\|TestCosPlatformLlm' -count=1 -v` | **19 passed, 0 failed**（1.232s）。注：Go 测试名实际为 `TestCosLlmGateway*` / `TestCosPlatformLlm*`（`Llm` 非 `LLM`），任务里写的 `-run 'TestCosLLMGateway'` 大小写匹配不到，故用此 pattern 覆盖全部 19 项新测试名 |
| `go test ./internal/app -run 'Cos\|Sidebar\|BdFetchFailure\|BdPickBoard' -count=1 -v` | **999 passed, 2 failed, 6 skipped**（73.295s）；失败 = `TestCosWBPlannedEventsUsesFutureRemindAndEscalate`（未来 2~4 小时显示「明天 00:36/01:36」）与 `TestCosWBStatusGroupsShowPlannedAndClosed`（缺「升级 · 今天」）。已在干净基线 worktree `/Users/zhanglei/alma-wt/cos-batch-20261230` @ `1f7c024b9` 复跑同样 2 个失败 → 既有时间相关失败，未修 |
| `go test ./internal/app -run TestButtonsDrawThroughMgBtn -count=1`（补充自查） | 基线已有 **18** 项既存失败；候选代码原本新增 4 项（LLM 网关 tab 胶囊/高级折叠头）；已按守卫机制登记 allow-list（4 项为自绘 tab/折叠头，非文本按钮），复跑剩 18 项均为基线既存，LLM 网关新增 0 |
| Playwright mock LLM 网关用例（可选） | 未跑：`test/playwright-acceptance-20261231` worktree 的 mock 套件是静态 HTML + route 拦截（不驱动本仓 Go/WASM UI），且属另一线程 WIP worktree；本分支 UI 由 Go `ui.Tester` 19 项覆盖 |

## 4. 残余问题 / 后续

1. **需 staging 验收**：COS 后端 LLM 网关已在 main（`d7cfd040c`）但需确认 staging/prod 部署含该代码与
   `LLM_VAULT_MASTER_KEY`；前端页面需在 staging 用真实平台管理员账号 + 租户 owner/ops/viewer 账号走查
   （含控制台 drill-in 只读、上游密钥保存、一键初始化、默认密钥 409、模型成本人工填写、钱包/用量真实数据）。
   `llm_gateway_enabled` 默认 false，页面会如实显示「LLM 网关未启用」横幅。
2. **既有失败（未修）**：2 个时间相关测试（见 §3）与按钮守卫 18 项基线失败，属基线 `1f7c024b9` 现状。
3. **后端/口径待定**：租户侧 `provider_cost_cents` 是否对租户展示（COS 合流回执 §3 发现 1 待拍板；前端当前
   按后端响应展示「供应商成本」）。
4. **前端可选增强**（非阻断、未改）：`/v1/platform/llm/defaults` 与 `/v1/tenants/{tid}/llm/key-defaults`
   未消费（默认值直写文案）；平台列表未传 `limit/offset`（后端默认 50 条，>50 需分页）；路由别名下拉固定
   `chat-fast/chat-smart/chat-private`（后端接受任意别名）；前端兜底的 7 个未产出错误 code 映射可待后端
   真正产出时再核对。
5. **部署/合并**：本分支未 push、未合入 `fork/feat/cos-batch-20261230`；按创始人/主线安排决定何时 push 新分支并
   开 PR 合入 batch（不碰另一候选分支 `feat/llm-gateway-ui-20261231` @ `3c8088dd3`，避免双份）。

---

## 5. 追加（2026-12-31）：适配 COS 上线前修复 PR #163（`origin/main` @ `df29faed`）

### 5.1 后端真值变更（commitment-os `origin/main` `df29faedff62ab27e42268f38e8e9950b5a27372`）

- `GET /v1/tenants/{tid}/llm/usage` 的 `totals` / `by[]` **不再返回 `provider_cost_cents`**（租户只看 tokens/calls/`platform_charge_cents`）。
- `GET /v1/tenants/{tid}/llm/ledger` 行**不再返回 `provider_cost_cents`**（保留 `platform_charge_cents`/tokens/status/latency）。
- 平台管理员 `GET /v1/platform/llm/tenants` 的 `usage_30d` **仍保留 `provider_cost_cents`**（平台专属）。
- `POST /v1/tenants/{tid}/llm/wallet/topup` **只加余额 + 写 append-only 流水，不再改 `billing_enabled` / `billing_mode`**。
- `GET /v1/tenants/{tid}/llm/leases` 仍返回 `reserved_cost_cents`（PR #163 契约文档字段表未变，租约「预留成本」保留）。

### 5.2 前端适配（本分支提交「fix(cos): LLM 网关前端适配 PR #163」）

- 租户数据结构去掉 `ProviderCostCents`：`cosLlmUsageTotals` / `cosLlmUsageBy` / `cosLlmLedgerRow`；
  钱包「用量汇总」只显示 调用/tokens/**平台费**；按 key×模型×provider×status 行只显示 调用/**平台费**；
  账本行只显示 tokens/**平台费**；字段缺失正常渲染，旧响应带 `provider_cost_cents` 也解析忽略、不展示。
- 租约 tab「预留成本」保留（后端仍返回 `reserved_cost_cents`）。
- 充值表单文案改为「内部充值（不接真实支付；只增加余额并写钱包流水，不改变计费开关；写操作会写入审计）」；
  充值成功后钱包 `billing_enabled` 保持 false → 页面继续显示「仅记账，不向租户收费」（不会误报已开启收费）。
- 平台租户概览 `usage_30d` 仍显示「近30天调用 N · 成本 ¥…」（平台管理员专属端点保留成本）。
- 测试：3 处租户 usage mock 去掉 `provider_cost_cents`（对齐新契约）；新增 3 项守卫测试共 22 项：
  - `TestCosLlmGatewayTenantHidesProviderCost`：新形状正常渲染；旧形状（带 `provider_cost_cents=9999`）不携带/不展示；账本 tab 无「成本」。
  - `TestCosLlmGatewayTopupKeepsBillingOff`：充值两击确认 → POST → 余额刷新，仍显示「仅记账，不向租户收费」，不含「已开启向租户收费」。
  - `TestCosPlatformLlmTenantCostStillShown`：平台租户概览仍显示「成本 ¥12.34」。

### 5.3 追加验证（本分支实跑，2026-12-31）

| 命令 | 结果 |
|---|---|
| `gofmt -l` 改动 `.go` 文件 | 空 |
| `go build ./...` / `GOOS=js GOARCH=wasm go build -mod=readonly ./internal/app` | exit 0 / exit 0 |
| `go test ./internal/app -run 'TestCosLlmGateway\|TestCosPlatformLlm' -count=1 -v` | **22 passed, 0 failed**（1.441s） |
| `go test ./internal/app -run 'Cos\|Sidebar\|BdFetchFailure\|BdPickBoard' -count=1 -v` | **1002 passed, 2 failed, 6 skipped**（82.183s）；2 个失败仍是基线既有时间相关测试（同 §3，未修） |

### 5.4 口径更新

- §4 残余 3「租户侧 provider_cost_cents 可见性待定」已由 PR #163 定案：租户端点不返回、前端不展示；
  平台管理员看平台控制台 `GET /v1/platform/llm/tenants` 的 `usage_30d` 成本。平台管理员经控制台 drill-in 的租户只读页
  走租户端点，因此同样不显示成本（与 PR #163 默认口径一致；若产品要求 drill-in 显示成本需另开平台管理员专用端点）。
