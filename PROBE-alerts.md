# PROBE：COS「报警通知」分区数据源真值（P2，2026-12-27 实测）

探针方式：`curl http://127.0.0.1:8010` + `~/.alma-cos-session.json` 的 cookie（`-H "Cookie: ..."`）。
控制台真源：`console/slack.html` 的 `paintAlerts()`（sb-alerts 频道「报警与通知」页），它打的就是下面两个端点。
后端已过滤 routine（只留有业务进展或失败的巡检），客户端**不再造过滤**。

## 端点 1：报警（规则命中）

```
GET /v1/tenants/{tenant_id}/app-plugins/shengbao-waylink/alerts?object_type=order
```

- openapi.yaml L14641「Get Shengbao Alerts」：按预警字典 R1–R8 只读重算本租户报警，不写库。
  `object_type` query 默认 `order`，可省，照控制台显式带上。
- 实测（盛包 TEN-39A1D2B883C44122）：HTTP 200，60,683 字节。
- 顶层字段：`alerts[]`、`counts{}`、`generated_at`、`caveats`、`total_orders`、
  `business_rules`、`progress`、`sync`、`workflow_progress`。本分区只用前三个。
- `counts` 实测：`{"error":1921,"warn":3361,"info":4851}` —— 按 severity 的命中条数合计。
- `alerts[]` 实测 7 类（R1–R8 各一条，只列命中 >0 的规则）：

  | 字段 | 类型 | 实测样例 |
  |---|---|---|
  | rule | string | "R1" |
  | severity | string | "error" / "warn" / "info" |
  | title | string | "同步状态异常（源端已无/过期）" |
  | summary | string | "1919 条订单在源端已不存在或过期；物理清理需审批，不自动删。" |
  | count | int | 1919（命中条数；同一条订单可命中多条规则，不可跨规则相加当订单数） |
  | owner | string | "数据运维" |
  | action | string | "propose_cleanup" / "acknowledge" 等 |
  | samples[] | array | {external_id, customer, goods, status, fulfillment_status, sync_status, business_date} |

- 空值含义：`alerts:[]` = 当前没有规则命中（如实显示「当前没有规则命中」，不是错误）。
  `counts` 各项可能缺省 → 当 0。
- 404：租户没装盛包插件 → `{"code":"PLUGIN_NOT_FOUND","detail":"shengbao-waylink"}`（实测无人车租户）。

## 端点 2：流程通知（workflow overview）

```
GET /v1/tenants/{tenant_id}/app-plugins/shengbao-waylink/workflows?limit=1
```

- openapi.yaml L15395「List Shengbao Workflows」。`limit` 只影响 `instances`（最近实例，本分区不用），
  **`notifications` 是完整过滤后的通知列表，与 limit 无关**（实测 limit=1 仍回 6 条通知）。
- 实测（盛包）：HTTP 200，36,688 字节。
- 顶层字段：`agent`、`watch`、`templates`、`notifications[]`、`notifications_hidden_noop`、
  `notifications_hidden_routine`、`notifications_hidden_breakdown{noop,routine}`、`last_run`、
  `notification_rule`、`defaults`、`instances`、`total`、`offset`、`limit`、`counts{}`、`note`。
  本分区用：notifications、两个 hidden 数、last_run、counts、agent.latest_run。
- `notifications[]` 实测 6 条，全部 `has_progress:true`（后端过滤口径写死在
  `notification_rule`："只列有业务进展（回读关单/重开/推进）或失败的巡检"）：

  | 字段 | 类型 | 实测样例 |
  |---|---|---|
  | id / run_id | string | "JOB-43E5F117E61644B0" |
  | kind | string | "runner_run" |
  | title | string | "流程进展 · 履约值班 Agent" |
  | summary | string | "推进 69（本轮未变 10133）" |
  | at | string | "2026-12-26T17:09:52.425597+00:00"（RFC3339 UTC，展示转本地） |
  | status | string | "ok"；**失败巡检时 != "ok"（L2 排前的判据）**，本次实测无失败样例 |
  | trigger | string | "履约值班 Agent" |
  | created/closed/superseded/unchanged/reopened/advanced | int | 关单 408 / 新建 10006 / 替代 598 等，本轮计数 |

- `notifications_hidden_noop:97`、`notifications_hidden_routine:32`：被后端隐藏的例行/空跑条数
  （如实展示一行「已隐藏 N 条」，不逐条列）。
- `last_run`：`{id, at, status("ok"/失败), trigger, created, reopened, advanced, closed,
  superseded, unchanged, error}`。实测 status="ok"，at=2026-12-26T18:35:12Z，unchanged=10133。
  `last_run: null` 语义 = 从没巡检过。
- `counts`（流程实例统计）实测：`{"total":11208,"in_progress":10133,"closed":412,
  "superseded":663,"ops_confirm":0,"await_sign":3242}`。
- `agent.latest_run`：`{id, status:"ok", created_at, finished_at, latency_ms, output{...}}`，
  实测 status="ok"、created_at=2026-12-26T18:34:58Z。`latest_run:null` = Agent 未运行。
- `agent.status` 实测 "ok"（"shengbao-fulfillment" 盛包履约值班 Agent，total_runs=121）。

## 404 / 空态口径

两个端点对没装 shengbao-waylink 插件的租户都回 404 PLUGIN_NOT_FOUND（实测
TEN-AV-0000000000000001 无人车运营）。此时如实空态提示「换租户」，不编数。

## 时间语义

所有 `at`/`created_at` 是 RFC3339 带 +00:00 的 UTC；展示用 `time.Parse(time.RFC3339)` 后转本地时区。