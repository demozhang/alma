# PROBE：COS「决策账」分区数据源真值（P3，2026-12-27 实测）

探针方式：`curl http://127.0.0.1:8010` + `~/.alma-cos-session.json` 的 cookie。
租户：盛包 `TEN-39A1D2B883C44122`，对照演示租户 `TEN-22F63CC834B94DFF`。
方案真源：Pi scratch `01a2b3d0-9c53…/P3-architect-plan.md` 方案 B（Architect 已钉死）。

## 端点

```
GET /v1/tenants/{tenant_id}/proprietary-intelligence/overview?days=30&limit=20
```

- `days` 默认 30（1–365）；`limit` 默认 20（1–100，**只裁 `cases[]`**，`total` 仍是全量）。
- **平台级端点**（不是 `app-plugins`）：非盛包租户实测 **200 + 全零**，
  **不是** 404 `PLUGIN_NOT_FOUND` → 空态口径 = 「本租户还没有决策数据」，
  **没有**「换租户」引导分支（唯一 404 是未知租户 `TENANT_NOT_FOUND`，登录态客户端碰不到）。
- 实测（盛包）：HTTP 200，顶层 8 键：
  `schema_version="proprietary-intelligence.v2", tenant_id, generated_at, window_days,
  definition, inventory[], decision_cases{}, gaps[]`。
- `definition` 是约 5.8 KB 的静态战略文本，**按方案不渲染**（客户端直接不解）。

## inventory：六类，不是五类

每类 `{key, label, moat, rank, summary, examples, assets:[{key,label,count,source,windowed}]}`。
`windowed=true` 的计数受 `days` 窗口限制；**`count=0` ≠ 缺字段**，如实显示 0（灰显不隐藏）。

| rank | key | label | moat | 实测 assets（key:count） |
|---|---|---|---|---|
| 1 | fact | 事实数据 | 较低 | plugin_objects **38365**, vehicles 0, commitments 0, stock_skus 0, fulfillment_cases 0 |
| 2 | process | 过程数据 | 中等 | events **22787**, agent_runs 125, agent_run_steps 625, approvals_requested 13, workflow_instances **11208** |
| 3 | decision | 决策数据 | 高 | approvals_decided **13**, decision_evidence 11, agent_decisions 0, auto_dispatch_runs 0, learning_shadow_decisions 1 |
| 4 | outcome | 结果数据 | 很高 | trip_receipts 0, sync_effects 1, outcome_readbacks **2**, decision_outcomes 0 |
| 5 | feedback | 反馈数据 | 很高 | human_modifications 0, effect_feedback **8**, quality_cases **10**, learning_cases **13**, knowledge_candidates 0 |
| 6 | business | 经营数据 | 最高 | kpi_snapshots **4**, priced_commitments 0, quotes 0, fare_claims 0 |

- `business` 是 v2 新增的第六类 → 派单里「五类资产」的旧口径已被打脸，按六类渲染。
- 演示租户实测：六类都在，除 process.events=1 外全 0（**不隐藏行**）。

## decision_cases：闭环与覆盖

`{window_days, total, by_source{}, by_action[], excluded{}, element_coverage{},
closure{}, outcome_writeback{}, displayed, cases[], coverage_note}`

- 盛包实测：`total=13, displayed=13, by_source={"approval":13},
  excluded={"auto_dispatch_routine_runs":0,"expired_approvals":2}`。
- `by_action[]` 实测 4 组：`shengbao.purge_objects` 6（结果 0 / 反馈 6 / 闭合 0）、
  `shengbao.business_action` 4（结果 1 / 反馈 4 / 闭合 0.25）、
  `poc.alma_demo` 2（结果 0 / 反馈 2 / 闭合 0）、
  `shengbao.rule_settings` 1（结果 1 / 反馈 1 / 闭合 1.0）。
- `closure` 实测：`{with_outcome:2, with_feedback:13, with_both:2,
  outcome_rate:0.1538, feedback_rate:1.0, closed_rate:0.1538}`。
- `element_coverage` 实测（六项，key 顺序不稳 → 客户端按固定字典序渲染）：
  context 6/13 `0.4615`｜rationale 9/13 `0.6923`｜process 7/13 `0.5385`｜
  outcome 2/13 `0.1538`｜feedback 13/13 `1.0`｜alternatives 0/13 `0.0`。
- `outcome_writeback` 实测：`decisions_with_any=0, with_cost_cents=0,
  with_duration_seconds=0, with_quality=0`，`coverage` 四项全 `0.0`，
  `note` 明示「未回写为 null，不编造」→ 客户端文案「结果回写 0/13（未接入，null 不编造）」。
- `coverage_note`（原文，不改写）：覆盖是字段级机械判断（是否留痕），不代表决策质量；
  分母仅计有效决策（已决定审批，不含 pending/expired 未决草稿）与非例行派车运行。

### ⚠ rate 一律是**可空的小数**（不是百分数、也不是 0）

- 有分母时是 0–1 小数：`0.1538` = **15.4%**（展示时 ×100）。
- 没分母时是 **null**（演示租户实测）：`closure.{outcome_rate,feedback_rate,closed_rate}`、
  `element_coverage[].rate`、`outcome_writeback.coverage.*` **全为 null**。
  → 客户端一律 `*float64`，null 显示「无数据 / 无分母」，**绝不写 0%**。
  （盛包 `by_action` 里 `outcome_rate:0.0` 是**真 0**（有分母没命中），与 null 语义不同，别混。）

## cases[]（limit 截断，`displayed` 是实显条数）

`{case_id, decision_id, source, title, action, agent_id, decided_by, at, outcome_status,
elements{六项:{present,evidence}}, missing[], completeness, outcome_data{…}, links{}}`

- 实测 `completeness` 是 0–1 小数（如 `0.6667` → 显示 67%）；`missing[]` 原样
  （如 `["rationale","alternatives"]`），不翻译不合并。
- `outcome_status` 实测有 `approved`，也有 **空串** → 空了显示「无结果状态」，不编。
- `outcome_data`：`cost_cents / duration_seconds / quality / completed_at` 可为 **null ＝ 未回写**
  （实测未回写案例 `has_any=false, missing=["cost_cents","duration_seconds","quality"]`；
  已回写案例 `cost_cents=12500, duration_seconds=3600, quality="passed"`）。
  `derived{decision_latency_seconds, decision_to_readback_seconds, verification_ok}` 是从已有时间戳推的，
  **不等于履约完成时长**（服务端 note 明示）。
- `links{}` 是各种事件 id（decision/approval/evidence/event/effect/learning/outcome），
  本分区不渲染（要跳审批用审批分区）。

## gaps[]：一行一条，原文

盛包实测 6 条：① 决策→真实结果薄弱（2/13，15.4%）② 成本/时长/质量未按 decision_id 回写（0/13）
③ 上下文留痕不足（6 条，46.2%）④ 替代方案留痕不足（0 条，0%）⑤ 按决策类型仍需补数据
⑥ 经营数据未统一。演示租户实测 2 条（近 30 天没有可审计决策 + 经营数据未统一）。
客户端编号原样展示，不改写不合并。

## 实测命令存档

```bash
C=$(python3 -c "import json;print(json.load(open('$HOME/.alma-cos-session.json'))['cookie'])")
SB=TEN-39A1D2B883C44122; DT=TEN-22F63CC834B94DFF
curl -s -H "Cookie: $C" "http://127.0.0.1:8010/v1/tenants/$SB/proprietary-intelligence/overview?days=30&limit=20"
curl -s -H "Cookie: $C" "http://127.0.0.1:8010/v1/tenants/$DT/proprietary-intelligence/overview?days=30&limit=20"  # 200 全零，rate 全 null
curl -s -H "Cookie: $C" "http://127.0.0.1:8010/v1/tenants/TEN-NOPE/proprietary-intelligence/overview"               # 404 TENANT_NOT_FOUND
```