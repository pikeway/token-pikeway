# 其他助手拒绝项续做复盘（2026-12-31）

> 上级目录：[Pikeway 上游迁移复查](index.md)

## 范围与口径

本轮在最长 2 小时的自主目标预算内执行，目标是查清其他 agent 在主分支上记录为拒绝、或拒绝撤回后仍未做完的项目并落地。

`main` 在排查期间发生了台账结构变更：旧复查 TSV 被其他 PR 冻结移入 `docs/pikeway/archive/`（有 SHA256 冻结校验，不回改），唯一生效台账改为 [upstream-ledger.tsv](upstream-ledger.tsv)，规则是不另建 TSV 复查表。因此各项状态以总表对应行为准，本文只留实现说明和测试证据。

排查结论如下：

1. 旧表中 `refusal=拒绝` 的 14 条，代码已全部由前序 PR #10 实现并合入 `main`。当前总表中这 14 行均为 `status=ported`，`refusal` 列写明“曾拒绝…后来由 PR #10 做完并合入”。旧 `archive` 中的 `拒绝` 值是冻结的历史快照。
2. 当前 `upstream-ledger.tsv` 中 `status=refused` 的行数为 0；`refusal` 列非 `-` 的 35 条均为历史“曾拒绝”记录。
3. 对这 35 条和旧 `refused-review` / `decision-history` 74 条逐条核对后，剔除了已完成、已有等价实现和纯工程不采用的条目，筛出仍欠实现或欠本地基准/验收的项目在本轮处理。

## 复盘总表

本轮包含 5 组提交，其中除 Grok 身份头外都是普通待办，不是拒绝项：`190cb6e6`（Grok 身份与 WS 性能）、`c8cc7908`（套餐权限与 toolConfig/隔离回归）、`53ab43fc`（OpenAI 大请求体）、`f5249d19`（Claude 流与 effort 解析）与 `e82312bf`（Claude/Bedrock 请求体 span 化）。

| 源提交 | 此前的处理与搁置原因 | 本轮落地内容与本地契约适配 | 测试与实测证据 | 复盘结果 |
| --- | --- | --- | --- | --- |
| `ad05eda157` | 曾拒绝后标 `skip`，备注称“已被后续 `fdce` 改成无界面”；核实发现备注时间顺序记反：`ad05` 12:17 晚于 `fdce` 12:04 | 迁入源最终 `grok-pager` / `interactive` 身份与 Rust 风格平台 UA，统一 CLI 代理头与最终传输头入口 | 交互式身份一致性、426 版本下限防回退测试、`upstream/grok` 全包通过 | 迁入最终交互式版本，修正总表顺序误述 |
| `fdce5b8d01` | 曾拒绝，拒绝撤回后仍标 `todo`：billing、跨主机 fallback、身份头组合未齐 | 计费头 UA 去掉硬编码 `(macos; aarch64)` 改用统一交互式 UA；回 `api.x.ai` 跨主机回退剥离 CLI 专属头并保留 Bearer；保留本地更严的 1.0.67 版本下限 | 版本场景矩阵、billing 头、回退测试与定向 `-race` 通过 | 已补齐；未照搬源较低的版本放行值 |
| `5370e8d4ce` | 借条件身份排除标 `needs-benchmark` | 每 socket 会话闭包内缓存最后模型的 seed `BridgeIdentity`（换模型失效、错误不覆盖旧值、不全局驻留报文）；`APIKeyID` 无效/Compact 前置跳过；WS 原始字段零拷贝与容器首字节预筛、`null` 快判 | 前缀类型不匹配从约 228ms 降至百 ns 级（0 alloc）；seed 缓存命中约百 ns（0 alloc）；桥 RawField 分配从约 16.8MB 降至约 48B | 已实现，有本站基准与 `-race` 证据 |
| `2d20707f16` | `todo`：GPT-6.2 Sol/Astra Ultrafast 套餐权限判定缺失 | 模型规则链携带账号 `plan_type`，按 `pro`/`promax` 资格给出默认 `ServiceTiers`，目录与出站 HTTP/WS 共用；账号模型目录和管理员覆盖优先，其他型号不受影响 | 目录 picker 9 组与出站 HTTP/WS 9 组测试全过 | 已迁入；无资格回退沿本地既有降级策略 |
| `ef891643e9` | merge 条件限制：标 `todo`“先查清 toolConfig，不照搬未证实的无条件 VALIDATED” | 核实本地编码器部分分支返回 nil 且外壳不补字段，确有漏字段；`WrapConvertedV1InternalRequest` 对网关转换生成的请求补默认 `VALIDATED`，显式配置原样保留；原生 Gemini 请求不补 | 直接外壳单测与真实转换链路 HTTP 出站 body 测试通过 | 已修复转换、恢复和探测路径，待真实上游确认 |
| `aefeef9b8e` | merge 条件限制：只做防御验证，跨平台隔离/别名定价/compact 组合未验收 | 新增跨平台凭据头隔离、受保护头防覆盖、别名价格按当次 attempt 归属、compact 映射隔离、观测快照深拷贝与 token 口径隔离的场景测试 | 3 组场景测试与 `exchange` 包测试通过 | 只补了防御测试；总表仍为 `todo`，OAuth 跨族资格和 Ollama `:tag` 回退价格未做 |
| `7e62731863` | 借条件性身份牵连标 `needs-benchmark` | `httpx` 分块预读减少缓存区几何扩容；Responses item ID 与重放归一采用原始片段单次精确拼接；遇嵌套重复键/非法 UTF-8 回退原解码逻辑 | 32MiB 输入 item 重写分配减半；32MiB 重放改写分配从约 235MB 降至约 33.6MB；随机变异等价测试通过 | 优化与等价证据落地 |
| `2c922cf496` | 借条件性身份牵连标 `needs-benchmark` | 扩展 `BodyValidationMemo` 多字段一次扫描缓存，body 替换自动失效；请求入口与 error 校验重复读取合并 | 13 次顶层查找降为单遍扫描；memo 命中 0B/0 alloc；替换失效测试通过 | 已实现 |
| `1546c0c18e` | 借条件性身份牵连标 `needs-benchmark` | 已转发 Anthropic SSE 事件跳过整事件 map 解码，工具名还原改为 string 版本；passthrough 与直连原生流减少无意义 usage/model 解析 | 1500 delta 端到端约 56.2ms 降至 15.9ms，分配次数由约 4.4 万降至 1.1 万；工具名还原 0B/0 alloc | 已实现，保留本地结构化签名保护路径 |
| `0c571e9e27` | `have` 但 `check=pending`，缺基线单次根遍历证明与基准 | 核实 `ParseGatewayRequest` 已是单遍根遍历并补 1MiB 差分/严格重复键拒绝与 memo 计数测试；将仍 9 次查找的 `ValidateOpenAIReasoningEffort` 改单遍根遍历 | effort 大 body 校验由数 ms 降至约 0.5ms（0B）；严格校验 + memo 重复调用只验证 1 次 | 验收补齐，总表 `check=local` |
| `ade20f4e47` | 借条件性牵连标 `needs-benchmark`：借用视图与转义预筛 | 新增 `wirejson` 普通 ASCII 转义探针；Bedrock 缺失字段存在性确认后跳过复制、块解析借用视图；Anthropic cache_control 预筛复用探针 | Bedrock 请求准备端到端从约 7.8ms/3.1MB/1577 alloc 降至约 0.6ms/84KB/279 alloc；未使用 `unsafe` | 已落地主要热点，OpenAI 侧已有 `ParseView` 快路径保持不动 |
| `0a6e46e98d` | 借条件性牵连标 `needs-benchmark`：数组改写多次全量拷贝 | 新增 `wirejson` span 单次编辑工具；`dateline`、billing 块、Claude OAuth system、cache_control 与 Bedrock 多个数组清理改为单次拼接；Anthropic 源出站 tier 从最终请求体提取 | 2500 随机 body 差分逐字节一致，大整数精度不丢；多组子基准内存占用减半以上 | 核心本地链已覆盖；源其余本地不存在同构函数的文件不强行照搬 |
| `71ef577054` | 借条件性牵连标 `needs-benchmark` | cache_control 字面量预筛（含 `\u` 转义一律走完整路径）、多处 `Array()` 物化改迭代/取首元素、mimic 调试行仅在 scope 错误时构造并缓存 | 典型 4 断点预筛 80µs→27.9µs 且 0B；非 scope 错误调试行开销从约 140µs 降至约 0.18µs | 已落地 |
| `a8481f0dec` | 源只修旧测试文件的 `Write` 返回值忽略，本地旧文件不存在 | 不创建同名文件；本轮新增 benchmark/等价测试里的 `Write` 返回值全部显式处理 | CI 参数 `golangci-lint` 的 `errcheck` 检查 0 issues | 保持 `skip`，备注更新 |
| `6452aeffa1`、`ca08825935` | 代码已移植但 `check=pending`：缺本轮基线应用装配验收 | 在合并后的代码基线上跑客户端版本同步的应用装配与缓存刷新测试（结果见下方验证记录） | 本轮没有单独的验收记录 | 未完成，总表 `check` 保持 `pending` |
| `30fe563b1f`、`b3fdd01f0b` | 曾拒绝，复查后按工程原因标 `skip`（非当前拒绝） | `30fe563b1f` 源全局替换会改用户正文/参数；`b3fdd01f0b` 本地已有显式 UA 与配置覆盖，不引入固定官方身份 | 本地既有契约测试保持通过 | 保持 `skip` 工程决定 |

## 前序 14 项拒绝的状态核对

上一轮 14 项被拒绝条目已在 PR #10 实现并合入 `main`。旧 `docs/pikeway/archive/sub2api-refusal-audit-20261231.tsv` 等归档表仍写有 `refusal=拒绝`，这是因为 `main` 把旧表作为历史快照冻结在 `archive/` 下，归档校验脚本禁止改动。当前生效总表已将它们标为 `ported` 与“后来由 PR #10 做完并合入”，不存在当前未完成的拒绝。

## 验证口径与限制

- 合并后验证包括：受影响后端包的单元测试、关键路径 `-race` 测试、`tools/architecture` 静态依赖与布局门禁、`tools/check_docs.py`、`tools/check_upstream_ledger.py`、CI 参数 `golangci-lint`。
- 所有验证均为本地合成用例或 `httptest` 回环，未对真实 xAI、OpenAI、Anthropic、Google 上游做线上效果验证，因此总表 `check` 写 `local` 而非 `live`。
- 未运行需要 Docker 的 `integration` 标签测试与 T6 `clientlab`；部分子项（如 OpenAI call_output 探测若本地已有 `ParseView` 路径、源 composite 专属文件）按本地契约适配，差异已在对应行说明。
