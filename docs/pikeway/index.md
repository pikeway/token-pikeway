# Pikeway 上游迁移复查

> 上级目录：[工程文档](../index.md)

本目录记录 Pikeway 对 Sub2API 与 CLIProxyAPI 源提交的复查证据与迁移处置。静态审查、工作区实现、测试验收和部署是独立状态，不得互相代替。

- [CLIProxyAPI 同步审查](cliproxyapi_sync.md)：22 项能力状态、逐提交判定、待移植方案和需要决定的事项。读取时机：继续审查 CLIProxyAPI 新提交或移植其能力时读取。
- [助手协助拒绝清单与字段定义](sub2api_refusal_audit_20261231.md)：仅列任务需要迁移但助手拒绝协助的具体内容，包含原因、功能和位置；历史与工程记录另存。读取时机：筛选当前助手拒绝项或核对拒绝范围与数量时读取。
- [2026-12-31 继续迁移与完整未搬清单](sub2api_recheck_20261231.md)：纠正整类排除、补充实现、最新上游范围与逐提交未完原因。读取时机：检查当前迁移进展或全部未搬条目时读取。
- [2026-12-30 迁移结果](sub2api_recheck_20261230.md)：本轮实现、保留边界、真实未结案项与验收限制。读取时机：交付或复核本轮迁移结果时读取。
- [旧跳过项复查](sub2api_skip_recheck.md)：390 条旧 skip 的实施前源码证据、可迁移候选与未核实边界。读取时机：核对旧跳过理由或追溯本轮补迁移依据时读取。
- [旧不适用项与源范围复查](sub2api_architecture_recheck.md)：241 条旧 not-applicable/not-needed 复查及非合并提交范围、合并冲突盲区。读取时机：检查架构差异理由或源集合完整性时读取。

当前完整范围见 [2026-12-31 复查表](sub2api-recheck-20261231.tsv)，所有未完整搬入条目见[逐提交原因表](sub2api-unported-20261231.tsv)，合并解决项另见[未搬合并原因表](sub2api-unported-merges-20261231.tsv)，旧 pending 证据见[追加复核表](sub2api-pending-review-20261231.tsv)。

协助拒绝项的后续落地结果见 [拒绝项实施结果表](sub2api-refusal-outcome-20261231.tsv)。

历史逐提交数据见 [2026-12-30 复查表](sub2api-recheck-20261230.tsv)；75 个含冲突解决的合并提交见 [合并复查表](sub2api-merge-review-20261230.tsv)。历史实施提交关系保留在 [原台账](sub2api-ledger.tsv)，身份与来源改写排除项见 [专项复查](sub2api-refused-review.tsv)。本轮实际检查与限制见 [验收表](sub2api-verification-20261230.tsv)。
