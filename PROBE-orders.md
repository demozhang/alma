# PROBE · 订单监控分区真值（2026-12-27 实测，别猜）

## 端点

`GET /v1/tenants/{tenant_id}/app-plugins/shengbao-waylink/order-lifecycle`

- 参数：`day`（query，可空，`YYYY-MM-DD` ≤10 字符；空=今天/业务日）、`limit`（1–50，默认 12，只影响 tasks[].samples 条数）。
- 权限：订单对象 read_scope（owner_only 拒绝非 owner）。
- 实测（cookie 来自 ~/.alma-cos-session.json，admin@cos.local）：
  - 盛包租户 `TEN-39A1D2B883C44122` → 200。
  - 无人车租户 `TEN-AV-0000000000000001` → **404** `{"code":"PLUGIN_NOT_FOUND","detail":"shengbao-waylink"}` → UI 如实空态「当前租户没有该数据源（盛包插件专属）」。
  - `?day=2026-12-26&limit=3` → 200，business_day=2026-12-26，samples 恰好 3 条（limit 生效）。

## 返回结构（schema_version: `shengbao.order-lifecycle.v1`，2026-12-27 18:42 UTC 实测样例）

顶层：`schema_version, generated_at, business_day, tenant_id, plugin_id, today, today_done, stock, tasks, durations, workflow_map, workflow, caveats`

### today（今日新单）
- `order_count`=102、`previous_day`="2026-12-26"、`previous_day_count`=71、
  `amount_total_cents`=1696905（**分**，=¥16969.05）、`amount_covered`=102、
  `stages[]`：{key,label,count} × 7（pick_pending 68 / picking 26 / to_ship 8 / shipped 0 / partial_signed 0 / signed 0 / cancelled 0）。

### today_done（今日已完成）
- `picked_orders`=0、`receipts_uploaded`=0、`receipts_review_pending`=0、`receipts_writeback_done`=0、`workflows_closed`=0。
- 全 0 是当日真实值（演示租户当天没干这些活），不是缺字段。

### stock（存量）
- `total`=9696；`stages[]` 同 today（待备货 177/备货中 30/已备货待发货 112/已发货待验收 4025/部分验收 36/已验收 5164/已取消转单 152）。
- `acceptance`：{shipped_waiting, partial_signed, signed, signed_with_receipt, signed_without_receipt, receipts_total}。

### tasks（今日任务，固定四张：prepare 备货 / ship 发货 / accept 验收 / close 关单）
每张：{key, label, action_hint, count, overdue, due_today, unscheduled, rule_counts{R3:72,...}, samples[]}
- 实测：备货 207（超期 78，今日到期 42）；发货 112（超期 91，今日到期 19）；验收 4061（超期 3242，未排期 819）；关单 2474（超期 0）。
- `rule_counts` 可为空对象 `{}`（发货卡实测就是空）。
- samples[]：{order_no, customer(可空串), goods, status, status_label, stage, stage_label, business_date, order_time, age_days, pick_completed, receipt_present, planned_date, due_state("overdue"等), overdue_days, rule_ids[]}。
- **到期/超期口径**（caveat 原文）：备货/发货按 planned_picking_date / planned_ship_date；发货后待验收**没有源端到期日**，超期沿用 R4 的 business_date 近似口径，不是真实阶段停留时长。

### durations（备货/验收时长，可空）
- `window_days`=7；`pick.*`：sample=0，`avg_hours`/`median_hours` 为 **null**（近 7 天没完成过拣货 → null，不是 0）；
  `receipt.order_to_receipt`：sample=179，avg 42.4h，median 33.9h。
- null 语义：缺失时间不计入均值，「不用 0 冒充」（caveat 原文）。Go 侧用 `*float64`。

### workflow_map（R1–R8 ↔ 阶段映射）
- [{rule, rule_title, stage, stage_label, description, open_instances, manual_pending, has_workflow_instances}] × 8。
- 实测 R4 open 3242 / R5 3346 / R1 1919 / R8 1505…；R6 是全局事件不入订单流程。

### workflow
- {total_open: 10133, manual_pending: 6891}。

### caveats（数据边界，实测 6 条）
1. 今日新单按 business_date=今天（北京时间）active 统计，与今日运营同口径。
2. 订单状态是同步快照非流水；源端无真实发货/签收时刻（delivery_date 全空），不提供「今日发货 N 单」与真实发货/在途时长。
3. 备货时长=拣货单 create/start/complete − order_time（近 7 天）；验收时长=回单 upload_time − 父单最早 order_time；缺失不计入。
4. 「已验收」=SIGNED/CLOSED_MIXED；「关单」任务=已签收但仍有进行中 R1–R8 流程实例，源端无独立关单字段。
5. 到期按 planned_picking_date / planned_ship_date；验收超期是 R4 近似口径。
6. 规则↔阶段映射：R1/R5/R6 数据健康，R2 验收/财务，R3 备货，R4/R8 验收，R7 发货；多规则可同单命中。

## UI 落点

hero 两行（今日新单+金额 / 今日已完成五项）+ 存量阶段分布列表 + 今日任务四卡（count/超期/今日到期/未排期/规则）+ 时长一行 + caveats 条数与原文（小字）。金额一律 `cents/100`。