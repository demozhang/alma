# PROBE · 盛包运营 KPI 端点真值（2026-12-27 实测）

服务端：http://127.0.0.1:8010，会话 cookie 读 `~/.alma-cos-session.json` 的 `cookie` 字段。
租户实测：盛包 = `TEN-39A1D2B883C44122`，插件 = `shengbao-waylink`。

## 1. 当前值 `GET /v1/tenants/{t}/app-plugins/shengbao-waylink/operations-kpi?days=30`

days：query，默认 30，范围 7–90（openapi.yaml L14831）。

实测样例（2026-12-27，盛包租户）：

```
schema_version "shengbao.operations-kpi.v1"
generated_at  2026-12-26T18:43:39Z     business_day "2026-12-27"
window        {days:30, since, start_day}
overall       {state:"needs_action", headline:"履约与流程仍需改善…"}
summary       {metric_total:37, measured:25, proxy:2, unavailable:10, targets_status:"suggested"}
dimensions    6 组：delivery(6) workflow(10) inventory(8) quality(7) finance(4) planning(2)
rule_hits     7 条：R1 1919(error,数据运维) R2 2(error,财务) R3 72(warn,仓管)
              R4 3242(warn,运营履约) R5 3346(info) R7 47(warn) R8 1505(info)
counts        {order_status:{...}, workflow_status:{...}, agent_run_status:{ok:121}}
sync          {data_fresh:true, last_sync_at, last_complete_at, ...}
insights      [{severity, category, title, evidence[], action}]
methodology   [字符串数组]
```

### dimension.metrics[] 字段（37 个指标，字段固定）

| 字段 | 类型 | 实测例 | 语义 |
|---|---|---|---|
| key | string | `signed_rate` | 稳定 id |
| label | string | `存量签收率` | 展示名 |
| value | number \| **null** | 53.1 / 9696 / 1 / null | **null=缺源数据（status=unavailable），绝不当 0 用**；bool 型指标（sync_fresh）value=1/0 |
| display | string | `53.1%` / `9,696 单` / `—` | 后端已格式化，直接展示；unavailable 时为 `—` |
| unit | string | `%` `单` `条` `次` `小时` `bool` `` | |
| numerator/denominator | number \| null | 5147/9696 | 比率分子的分子分母 |
| formula | string | | 口径公式 |
| source | string | | 数据来源 |
| status | `measured` \| `proxy` \| `unavailable` | measured | proxy=代理指标（如 human_interventions_per_100 0.02 次/100条） |
| direction | `higher`/`lower`/`none` | higher | 越高越好 / 越低越好 |
| target | string \| null | `≥80%` / `0 单` / `新鲜` / null | **首版建议值，不是考核线**；null=没建议目标，如实不显示 |
| target_status | `suggested` \| null | suggested | |
| caveat | string | | 口径注意事项 |

空值含义钉死：`value=null` ⇔ `status=unavailable` ⇔ `display="—"`；后端明说「不用 0 或代理指标冒充」。
UI 处理：unavailable 标「缺」，不补 0；target=null 标「无建议目标」也不编。

## 2. 历史 `GET .../operations-kpi/history?granularity=daily&limit=12`

granularity：`daily`（默认）| `weekly`；limit：默认 12，范围 2–90。只读快照，
「同一日/周仅保留最新观察，30 分钟节流；历史不足时不给趋势。缺失指标仍为 null」。
snapshot POST 是写操作（owner/ops），**本视图不调**。

实测样例（2026-12-27）：

```
snapshot_count: 3          has_baseline: true
snapshots[]     period_key: 2026-12-25 / 2026-12-26 / 2026-12-27（state: bottleneck / needs_action / needs_action）
latest / previous  最近两期完整快照（metrics 为 key→指标对象，字段同上 + label）
changes[]       27 条 {key,label,unit,direction,current,previous,delta,current_display,previous_display,improved(true/false/null)}
alerts[]        5 条 {severity,key,title,detail,metric_key,current,previous}
note            "快照只存聚合 KPI；…历史不足时不给趋势。"
```

- `has_baseline=false`（只有一期）时 `previous=null`、`changes=[]`，但 alerts 仍可能有——趋势区必须写「至少两期才连线」，不画线。
- weekly 实测只有 1 期（2026-W52），has_baseline=false → 正好验证单期空态。
- snapshots 按 period_key 升序返回。

## 3. 空态：非盛包租户

`GET /v1/tenants/TEN-2304A003CD164EDC/.../operations-kpi`（及 /history）→
HTTP **404** `{"code":"PLUGIN_NOT_FOUND","detail":"shengbao-waylink"}`。
UI：如实空态提示「当前租户没有该数据源（盛包插件专属），换租户可看」，不编数。

## 4. 金额/时间语义

- KPI 里金额只有 R2 相关（已签收但应收为 0 的**单数**，不是金额）；本视图不展示金额。
- 时间：generated_at/captured_at 为 UTC ISO8601；business_day/period_key 为源业务日（date / `2026-W52` 周 key），直接展示后端字符串，不在前端换算时区。