# CLIProxyAPI 同步审查

> 上级目录：[Pikeway 上游迁移复查](index.md)

本文记录对 [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) 的能力对照和逐提交审查，下次审查从“最后审查”之后继续。

## 审查范围

| 项目 | 值 |
| --- | --- |
| 基线 | `d7cf8b619c3f817540e4b9ec5761bf1eec1cf7b2` |
| 最后审查 | `c4aacbfdb7c41613685b4f5be3c5f8c1686c6708` |
| 审查日期 | 2026-12-31 |
| 提交 | 18 个，其中 2 个合并提交 |

[CLIProxyAPI 表](cliproxyapi-ledger.tsv)的行分两类：`cap-01` 至 `cap-22` 为 22 项审计能力在当前代码中的状态，其余为基线之后的每个提交。基线与最后审查的 SHA 保存在[来源表](upstream-sources.tsv)。

提交判定：已移植 8，已有等效实现 4，不移植 6，待移植 0。判定依据是逐个阅读 diff 和本库对应实现，没有运行 CLIProxyAPI。合并提交 `c4aacbfdb7` 没有额外的冲突解决，内容即 `afbee6fe3a`，表中不单列。

## 本轮移植

| 改动 | 本库原有问题 | 回归测试 |
| --- | --- | --- |
| Gemini 工具配对 | 单侧缺 ID 或并行调用分散在多个条目时，调用与结果的 ID 不一致，转换后的历史会被目标上游拒绝 | `TestDecodeRequestPairsToolWaves`、`TestFillFunctionCallIDsMixed` |
| 断开后的失败反馈 | 客户端读到上游失败事件后断开，提供商健康和安全告警漏记 | `TestOtherFailureAfterClientLeft` |
| Claude 线程缺失 | 可恢复的 404 被改写成通用提示，客户端不重发历史 | `TestThreadNotFoundReachesClient` |
| `/v1/audio/speech`（17） | 只有 Grok 原生 `/v1/tts`，OpenAI SDK 的语音调用得到 404 | `TestOpenAISpeechHTTP`、`TestConvertOpenAISpeech` |
| 转换目标的远程压缩 | Codex 的压缩触发条目被丢弃，模型照常回答，客户端收不到 `compaction` 条目 | `TestProtocolLabCodexCompaction` |
| Antigravity Hub 版本 | 声明的版本下限停在 2.42.0 | `TestBuildUserAgent_VersionFloorAndChangelist` |
| Gemini Interactions（16） | 没有该入口。只接无状态的文本和函数工具请求，其余在本地返回 400 | `TestInteractionsBuffered`、`TestInteractionsRefusals`、`TestInteractionsFailover` |
| 会话接入（1–4） | 统一解析只写调试日志，用量、选号和状态各自识别会话。没有父子亲和，也看不到选择原因 | `TestSessionInfo_RoutingKeepsStoredBindings`、`TestSessionFamily_ChildFollowsParentProvider`、`TestSelectionReason_ExplainsProvider`、`TestMigration9052AddsSessionResolutionWithoutRewrite` |

会话规则见[一次解析与按用途取值](../architecture/gateway_request_lifecycle.md#session_resolution)。默认设置下，已有会话哈希的请求选号不变。

其他规则：

- [转换目标上的远程压缩](../architecture/protocol_conversion.md#converted_compaction)
- [工具配对](../architecture/protocol_conversion.md#gemini_tool_pairing)
- [流式输出与重试窗口](../architecture/gateway_request_lifecycle.md#流式输出与重试窗口)
- [终态错误映射](../interfaces/gateway_error_policy.md#terminal_error_mapping)

语音字段见 [Grok 上游](../interfaces/grok_upstream.md)，声音名对照沿用 CLIProxyAPI，没有用真实 xAI 账号核对。

## 待移植

| 能力 | 方案 |
| --- | --- |
| Gemini Interactions 其余部分（16） | 续接、后台、媒体、服务端工具和 Vertex 需要的证据见[尚未开放的部分](../interfaces/gemini_upstream.md#gemini_interactions_review) |
| 视频文件上传（17） | 需要临时文件归属、容量上限和过期清理，单独设计存储后再接 `/v1/files` |
| 协议扩展插件（18） | 先定义插件可见的请求字段和超时行为，再开放请求规范化。流分片拦截最后做 |
| Decisions（19） | 新增协议标识和分组开关，转发给声明该能力的上游。先确认可用上游与计费单位 |
| 旧 Completions（21） | 新增协议标识，在 HTTP 层与 Chat 互转。数组提示、`suffix`、`echo` 和 `logprobs` 无法等价表达，应返回 400 |

## 需要用户决定

| 事项 | 选项 | 建议 |
| --- | --- | --- |
| `84cdca5a25` 的计费头计数与连续性，`ca3da71e2d` 的指纹取样 | 保持现状；或向上游声明更多客户端计数 | 保持现状。它改变计费归因和客户端身份声明 |
| 转换到非 Anthropic 上游时的 `thread` 续接 | 保持现状；或返回 404 `thread_not_found` | 返回 404。目标上游没有该线程，继续转发会缺少历史，但这会改变现有接口行为 |
| Grok 压缩已完成但结果不可用时的用量 | 保持不计；或按上游用量结算 | 只写入运维日志，暂不向用户收费 |
| 粘性绑定按 API Key 隔离 | 保持按分组共享；或把 API Key 加入键 | 择期切换。目前同组的不同 Key 使用相同会话标识时会绑定到同一提供商，只影响选号，不共享状态。切换会使全部会话重选一次 |
| Roo、Cline、Hermes、Cursor、Gemini CLI 和 Antigravity 按声明的会话选号 | 保持内容哈希；或改用声明的标识 | 择期切换。声明的标识在历史压缩后仍稳定，但切换会使这些客户端的现有会话重选一次，损失一次提示缓存 |
| Muse Code 辅助接口（20） | 不接；或新增 Meta 上游和凭据类型 | 没有 Meta 账号前不接 |
| OpenAI Live 与 `realtime/calls`（17） | 保持移除；或恢复入口与计费 | 保持移除，当前接口文档已声明返回 404 |
