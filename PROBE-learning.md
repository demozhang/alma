# PROBE：COS「学习闭环」分区数据源真值（P3，2026-12-27 实测）

探针方式：`curl http://127.0.0.1:8010` + `~/.alma-cos-session.json` 的 cookie。
租户：盛包 `TEN-39A1D2B883C44122`，对照演示租户 `TEN-22F63CC834B94DFF`。
方案真源：Pi scratch `01a2b3d0-9c53…/P3-architect-plan.md` 方案 A（Architect 已钉死）。
代码真源：`~/commitment-os/core/app/services/learning_loop.py`。

## 端点 1：overview

```
GET /v1/tenants/{tenant_id}/learning-loop/overview[?scope=<≤140 字符>]
```

- **平台级端点**（openapi tag 不是 `app-plugins`）：非盛包租户实测 **200 + 空数据**，
  **不是** 404 `PLUGIN_NOT_FOUND`（那是 `/v1/tenants/{t}/app-plugins/shengbao-waylink/*` 的口径，
  P2 报警的写法在这里不适用）。唯一的 404 是未知租户 `TENANT_NOT_FOUND`，登录态客户端碰不到。
  → 客户端**没有**「换租户看数据」引导分支；空态口径 = 「本租户还没有学习案例」。
- 实测（盛包）：HTTP 200，顶层 16 键：
  `generated_at, scope, scope_label, capability_name, case_status_labels,
  capability_status_labels, decision_labels, thresholds, summary, effect,
  scopes[], cases[], eval_cases[], capabilities[], decisions[], caveats[]`。
- `thresholds` 实测 `{"min_history_cases":1,"min_coverage_pct":50.0}`。
- 状态字典实测：case `{captured:待确认, confirmed:已转测试案例, excluded:已忽略}`；
  decision `{approve:批准, reject:驳回, manual:转人工}`；
  capability 七态 `{draft:草稿, eval_failed:回放未过门禁, eval_passed:回放通过·待上线,
  active:已受控上线, rejected:已驳回, superseded:已被新版本替代, retired:已下线}`。

### scopes[]（scope 列表卡数据源，盛包实测 4 条）

`{key, label, cases_total, cases_captured, cases_confirmed, cases_excluded,
eval_cases_total, capabilities_total, active_capability|null, latest_candidate|null,
shadow_decisions_total}`

| key | 案例 | 捕获 | 测试集 | active 能力 | 影子判断 |
|---|---|---|---|---|---|
| `shengbao-waylink:delivery_change` | 4 | 2 | 2 | 有（1.1.0 active） | 1 |
| `shengbao-waylink:shengbao.purge_objects:shengbao_cleanup` | 6 | 6 | 0 | 无（候选 1.0.0 draft） | 0 |
| `platform:poc.alma_demo` | 2 | — | 0 | 无 | 0 |
| `shengbao-waylink:shengbao.rule_settings:shengbao_rule_settings` | 1 | 1 | 0 | 无 | 0 |

### effect（hero 数据源）

`{capability|null, shadow_total, shadow_decided, agree, false_accept, over_restrict,
pending_excluded, agreement_rate|null, note}`

- 盛包实测：capability=`shengbao.change_order_decide@1.1.0`（已受控上线），
  `shadow_total=1, shadow_decided=1, agree=1, false_accept=0`，`agreement_rate=1.0`。
- **`agreement_rate` 无生效能力时为 null**（演示租户实测），不是 0 —— 客户端不编 0%。
- `note` 是一整段口径说明（只计当前生效能力、只计已决定审批…），客户端原样小字展示。

### capabilities[].replay（「最近分数」来源）

- `replay` 可为 **null**（草稿态 = 没回放过，如 `LCP-830BF748E19B4C1A@1.0.0`）→ 显示「未回放」，不写 0%。
- `replay.history = {total, auto_decided, matched, mismatched, manual_routed,
  false_accept, false_reject, auto_coverage_pct, accuracy_pct, details[]}`。
- 盛包实测（`LCP-D4666284F4D74C01@1.1.0`）：`total=3, auto_decided=2, matched=2,
  mismatched=0, manual_routed=1, auto_coverage_pct=66.7, accuracy_pct=100.0`。
- `capabilities[]` 每条另有 `rules[]`（`signature/signature_label/when/then/then_label/support/
  case_ids/eval_case_ids`）、`fallback`、`auto_handle`、`activated_at`。

### eval_cases[]（试算输入唯一来源）

实测 1 条：`BEV-F04913753AD3462F`，`scope=shengbao-waylink:delivery_change`，
`signature=R7|factory_direct|delay:8d+`，`features={"rule_id":"R7","mode_class":"factory_direct",
"delay_bucket":"8d+"}`（**值全是字符串，但接口允许 str/num/bool** → 客户端用 `map[string]any`
原样传，不拍成字符串，否则签名可能变、试算就不是那次案例），
`expected=reject`，`human_reason` 是人工当时写的理由。

### caveats

盛包实测 5 条（捕获范围/规则归纳口径/回放门禁/影子不改审批/append-only 隔离），
客户端原样编号展示，不改写。

### 空壳租户实测（演示租户）

`scopes=[]`、`cases/eval_cases/capabilities/decisions` 全空、`summary` 全 0、
`effect.capability=null`、`agreement_rate=null`、`caveats` 仍有 5 条、
`scope_label` 仍回默认主场景文案（**不代表有数据**，只看 `scopes` 判空）。

## 端点 2：evaluate（只读试算）

```
POST /v1/tenants/{tenant_id}/learning-loop/evaluate
{"scope": "<1-120 位字母数字 _.:->", "features": {"<特征名>": "<str|num|bool>", ...}}
```

- 校验：`scope` 非法 → **422 `LEARNING_SCOPE_INVALID`**
  （detail：`scope 只能是 1–120 位字母/数字/下划线/点/冒号/短横线。`）；
  `features` 空 → **422 `LEARNING_FEATURES_INVALID`**
  （detail：`features 必须是非空对象：键为特征名、值为字符串/数字/布尔（嵌套对象请先拍平）。`）。
  响应体是 RFC7807 形状：`{type,title,status,code,detail,request_id}` → 客户端把 `code`+`detail` 原样拼进 error。
- 命中实测（R7 特征）：`decision=reject, decision_label=驳回`，
  `matched_rule={signature,signature_label,when,then,then_label,support:1,case_ids[],eval_case_ids[]}`，
  `capability=LCP-D4666284F4D74C01@1.1.0`，`shadow=true, auto_handled=false`，
  `reason="命中 shengbao.change_order_decide@1.1.0 规则：{...} → 驳回"`。
- 未覆盖实测（`{"rule_id":"R9","mode_class":"unknown","delay_bucket":"999d"}`）：
  `decision=manual, decision_label=转人工`，**`matched_rule=null`**，`capability` 仍在（生效能力），
  `reason="当前能力 1.1.0 未覆盖该情形，转人工"` → 客户端显示「未命中任何规则 → 转人工」，不编规则。
- **只读结论**（Architect 已证 + 本次复核）：`evaluate_scope` 只读 active capability → 匹配 →
  拼 dict 返回；不 append EventLog、不动审批、不写源端。连打两次 evaluate（命中+未覆盖）后
  overview 的 `summary.cases_total=4`、`effect.shadow_total=1`、`len(decisions)=1` **逐项不变**。
  POST 只是传输语义，符合分区只读红线。
- 写操作全部不碰：`cases/record`、`cases/{id}/review`、`capabilities/generate`、
  `capabilities/{id}/replay`、`capabilities/{id}/rollout`、`cases/sync`。
  `GET .../change-orders/evaluate` 是盛包 R7 专用 v1 兼容端点，本分区不用。

## 实测命令存档

```bash
C=$(python3 -c "import json;print(json.load(open('$HOME/.alma-cos-session.json'))['cookie'])")
SB=TEN-39A1D2B883C44122; DT=TEN-22F63CC834B94DFF
curl -s -H "Cookie: $C" http://127.0.0.1:8010/v1/tenants/$SB/learning-loop/overview
curl -s -H "Cookie: $C" http://127.0.0.1:8010/v1/tenants/$DT/learning-loop/overview   # 200 空壳
curl -s -H "Cookie: $C" -H 'Content-Type: application/json' \
  -d '{"scope":"shengbao-waylink:delivery_change","features":{"rule_id":"R7","mode_class":"factory_direct","delay_bucket":"8d+"}}' \
  http://127.0.0.1:8010/v1/tenants/$SB/learning-loop/evaluate                          # 200 命中
curl -s -o - -w '\n%{http_code}\n' -H "Cookie: $C" -H 'Content-Type: application/json' \
  -d '{"scope":"shengbao-waylink:delivery_change","features":{}}' \
  http://127.0.0.1:8010/v1/tenants/$SB/learning-loop/evaluate                          # 422 FEATURES_INVALID
```