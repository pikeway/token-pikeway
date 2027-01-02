# Pikeway 上游迁移复查

> 上级目录：[工程文档](../index.md)

每个上游一张表：Sub2API 的提交记在 [upstream-ledger.tsv](upstream-ledger.tsv)，CLIProxyAPI 的提交和能力项记在 [cliproxyapi-ledger.tsv](cliproxyapi-ledger.tsv)，TokenRouter 的提交记在 [tokenrouter-ledger.tsv](tokenrouter-ledger.tsv)，Magpie 的能力项记在 [magpie-ledger.tsv](magpie-ledger.tsv)。四张表的列和取值相同，同一提交只记一行。每个来源看到哪个提交，记在共用的[来源表](upstream-sources.tsv)。

- [CLIProxyAPI 同步审查](cliproxyapi_sync.md)：22 项能力状态、逐提交判定、待移植方案和需要决定的事项。读取时机：继续审查 CLIProxyAPI 新提交或移植其能力时读取。
- [Sub2API 实时同步](sub2api_mirror.md)：切换前把线上 Sub2API 数据单向复制到本系统的范围、限制和操作。读取时机：修改同步程序、排查两边数据不一致或准备正式切换时读取。

## 表的列

| 列 | 内容 |
| --- | --- |
| `source`、`commit`、`date`、`subject`、`source_pr` | 来源、源提交前 10 位、日期、标题、源 PR。`cap-01` 这类编号是 CLIProxyAPI 或 Magpie 的能力项，不是提交，两个来源各自编号 |
| `type` | `fix`、`feature`、`perf`、`security`、`misc`、`merge`、`other`，按标题归类 |
| `status` | 见下表 |
| `owner` | 正在做的线程，没人做写 `-` |
| `our_commit`、`pr` | 本库的提交和 PR。直接提交到 `main` 的没有 PR |
| `check` | 验证到哪一步，见下表 |
| `remaining` | 还要做什么 |
| `refusal` | 是否有助手拒绝过、拒绝什么、后来怎样 |
| `note` | 依据或不搬的原因 |

| `status` | 含义 |
| --- | --- |
| `new` | 还没看 |
| `todo` | 要做，`remaining` 写明缺什么。以“先查清”开头的要先核实 |
| `doing` | `owner` 正在做 |
| `ported` | 已写进本库 |
| `have` | 本库已有对应功能 |
| `skip` | 不需要，原因见 `note` |
| `deferred` | 缺外部条件，例如上游账号 |
| `refused` | 助手不做，原因见 `refusal` |

| `check` | 含义 |
| --- | --- |
| `record` | 沿用旧记录，没有重新核对 |
| `static` | 只对照过代码 |
| `pending` | 代码已有，还欠验收，内容见 `remaining` |
| `local` | 本地测试通过，没有用真实上游验证 |
| `live` | 用真实上游验证过 |

拒绝过、后来又合入的提交，`status` 写实际状态，例如 `ported`，经过写在 `refusal`。

## 规则

- 改代码的 PR 同时改对应的行。开始做之前先填 `owner` 并改成 `doing`，避免两个线程做同一项。
- 除这四张表外，不另建复查表。一行写不下的说明放进工程文档，在 `note` 里写路径。
- TokenRouter 与本库有共同历史，用 `git merge` 整体合并，不逐个移植。合并前每行是 `todo`，合并后一起改成 `ported`，`our_commit` 填合并提交，`pr` 填 PR。`base` 是建表时已合并到的提交，更早的提交都已在本库历史中，不用列。
- Magpie 是个人桌面网关，只按能力项借鉴，不逐个提交审查，所以 `base` 与 `reviewed_to` 相同，为整理能力项时读的提交。能力项来自它的全部仓库文档和网关源码的文件说明，动手前要先读对应源码，`note` 先写它的源文件（在 `internal/` 下），再写本库现状。它用 MIT 许可证，复制代码时保留声明。
- 没有额外冲突解决的合并提交不列，它们的内容由父提交负责。
- 审完新提交后更新来源表的 `reviewed_to`。`base` 之后到 `reviewed_to` 的提交每个都要有行。
- `base` 及更早的提交可以列，只列逐个看过的，审过哪些写在来源的工程文档里。
- 是否上线不写进表里，用脚本按线上提交号计算。

## 检查

| 命令 | 作用 |
| --- | --- |
| `make check-docs` | 检查四张表的格式、必填项、重复行、放错表的行、本库提交是否存在、归档是否被改 |
| `python3 tools/check_upstream_ledger.py --source sub2api=<目录>@upstream/main` | 对照源仓库找漏掉的提交，并报告有多少新提交。CLIProxyAPI 用 `cliproxyapi=<目录>@<分支>`，TokenRouter 用 `tokenrouter=.@tokenrouter/main`，Magpie 用 `magpie=<目录>@origin/main` |
| `python3 tools/check_upstream_ledger.py --deployed <提交号>` | 列出已写进本库但线上还没有的提交 |

## 历史归档

`archive/` 是 2026-12-31 之前的复查表和说明，已冻结，只用来查旧证据。旧表之间互相矛盾，当前状态一律以上面四张表为准。逐提交证据按源提交号在 `archive/*.tsv` 中查找。改动归档会使 `make check-docs` 失败。

- [哪些应该做但还没做好](archive/sub2api_required_work_20261231.md)：逐条区分实现欠账、验收、核实、不照搬和助手拒绝，避免把源差异当作必补功能。读取时机：确定剩余工作责任或筛选应该补的条目时读取。
- [2026-12-31 全范围功能完成度审查](archive/sub2api_function_audit_20261231.md)：全部普通提交与 merge 的独立功能字段、具体未完项和证据限制。读取时机：筛选尚未完成功能或复核旧已搬分类漏项时读取。
- [助手协助拒绝清单与字段定义](archive/sub2api_refusal_audit_20261231.md)：仅列任务需要迁移但助手拒绝协助的具体内容，包含原因、功能和位置；历史与工程记录另存。读取时机：筛选当前助手拒绝项或核对拒绝范围与数量时读取。
- [2026-12-31 继续迁移与完整未搬清单](archive/sub2api_recheck_20261231.md)：纠正整类排除、补充实现、最新上游范围与逐提交未完原因。读取时机：检查当前迁移进展或全部未搬条目时读取。
- [2026-12-30 迁移结果](archive/sub2api_recheck_20261230.md)：本轮实现、保留边界、真实未结案项与验收限制。读取时机：交付或复核本轮迁移结果时读取。
- [旧跳过项复查](archive/sub2api_skip_recheck.md)：390 条旧 skip 的实施前源码证据、可迁移候选与未核实边界。读取时机：核对旧跳过理由或追溯本轮补迁移依据时读取。
- [旧不适用项与源范围复查](archive/sub2api_architecture_recheck.md)：241 条旧 not-applicable/not-needed 复查及非合并提交范围、合并冲突盲区。读取时机：检查架构差异理由或源集合完整性时读取。
