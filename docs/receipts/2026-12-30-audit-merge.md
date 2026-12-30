# 2026-12-30 三条审核分支合入主线（audit-merge-20261230）

## 基线与范围

- 集成基点：fork/feat/cos-release-20261229 @ 3710f4c16（当时领先 fork/main 437 个 commit，为最新共享主线；
  fork/main 相对 release 的独有内容 = #4 引用聊天内容 3acbb9bff；#2 squash 332ed4fec 与 release@9ce4d493d 同树，内容已在 release 线内）。
- 合入内容：
  1. Merge fork/main（#4 引用聊天内容）
  2. 应用管理审核 04d65507e（治理确认/策略失败可见/内置指引/中文错误/控制台面包屑）
  3. 数据同步审核 2bd110617（连接类错误中文化、徽标三态、调度任务中文名、探测确认流、WL 取消回滚）
  4. 映射与权限审核 ab818c3e4（权限保存 read-modify-write、derived 保 view、标准字段候选词典、控制台只读）
  5. 面包屑合并口径修复（见下）

## 冲突与解决

| 文件 | 冲突 | 解决 |
| --- | --- | --- |
| cos_agent.go | #4 引用功能 vs release 34 次演进（cosAskGet 区域） | 以 release 新版为底，git apply --3way 应用 #4 补丁；cosAskReset（release 新增）补 `quotes: map[string][]cosAskQuote{}` 初始化，防 nil map 赋值 panic |
| cos_ia_pages.go / cos_ia_pages_test.go / cos_role_home.go / cos_role_home_test.go / cos_sections.go / cos_workflow_board.go（合入 main 时） | main 侧均为 #2 squash 快照（与 release@9ce4d493d 同树），9ce4d493d 是 release head 祖先 | 全部取 release 更新版（ours），无内容丢失；合并结果相对 release head 仅多 quote 3 文件（+733/-15），与 #4 原始 diff 一致 |
| cos_human_text.go | 三条审核线都追加映射；data-sync 与 app-mgmt 追加区在文件尾重叠 | 按函数完整拼接双方追加块（app-mgmt Pydantic/TailAfterColon + data-sync SourceConnDetail/ActionErr/JobLabel/ConnectorChannelText），gofmt 归一；双方函数全集比对无缺失 |
| cos_config_center.go | app-mgmt 与 mapping 都改 tab 文案 | 双方最终文本完全一致（「字段映射」「权限约束」），git 3-way 判定已应用跳过；合并后文件 == mapping 版，无内容丢失 |
| cos_settings.go 面包屑 | app-mgmt：控制台显示「← 系统管理」留在控制台；mapping：控制台整条不渲染 | 合并口径：控制台模式渲染「← 系统管理 / <页面名>」，不提供「← 设置」跳出路径。双方测试原样通过（mapping 断言控制台无「← 设置」、app-mgmt 断言有「← 系统管理」），无测试放宽 |
| cos_palette.go | data-sync 改「数据源与同步」文案，release 改「COS 助手」文案 | 两处不重叠，均保留 |

## 基线补充（13:05）

集成后 release 又新增 6 commit（客户360 v1、库存中心、负库存核账、Agent改进页、搜索回车等），
已并入（merge 1499e4216，无冲突），全套验证重跑仍全绿，web 补丁按新树重建。

## 验证（本地，2026-12-30）

- gofmt -l 改动 .go 文件：空
- go build ./...：OK
- GOOS=js GOARCH=wasm go build -mod=readonly ./internal/app：OK
- go test ./internal/app -run 'Cos|Sidebar|BdFetchFailure|BdPickBoard' -count=1：ok 119.887s（面包屑修复后）/ 并入 6 commit 后复跑 ok 128.566s
- Desktop-native fences 等价（CI macOS 队列拿不到 runner，本地同命令）：ledger ok 0.167s；
  app -run 'TestMp|TestSentMessageFloatsInOnce|TestArrivedMessageFloatsInOnce|TestEntryMotionIsEarnedNotDrawn|TestSendKey' ok 2.660s

## 产物

- PR：#5（base main）
- web 补丁：/tmp/alma-cloud-deploy/web-patch-51ab620d7a40.tar.gz（wasm alma.51ab620d7a40.wasm）
  sha256 86a1330248e8e45ff52d4645814012da60f855c23f6ac11fa36192c866119e85
  （tar 干净：无 AppleDouble/PAX header；关键串「暂无同步数据」「未填写＝申请全部权限」「仅更新所选能力」
  「← 系统管理」「库存余额」「客户 360」「负库存」等均确认在 wasm 内）
  （更早的 c0be8799ed1d 包已废弃，勿用）
- 未部署任何环境。

## CI 记录

- Ubuntu：Go server pass 1m34s、Android chat fences pass 39s
- macOS Unit tests（vitest TS）：pass 10m42s
- macOS Desktop-native fences / Native-runtime tests：三轮均排队 15m 后被 cancel、steps=0、从未拿到 runner（队列不稳）；本地等价已全绿，按 PR #142 先例 --admin 合入，main CI 恢复后自动重跑

## 遗留

- 云端发布仍由创始人/DSH 协调；web 补丁 tar/sha 已备好，未生成 deploy 脚本（沿用既有 deploy_web_patch_<hash>.sh 模板）。
