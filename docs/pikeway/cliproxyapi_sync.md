# CLIProxyAPI 同步审查

> 上级目录：[Pikeway 上游迁移复查](index.md)

本文记录对 [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) 的能力对照和逐提交审查，下次审查从“最后审查”之后继续。

## 审查范围

| 项目 | 值 |
| --- | --- |
| 基线 | `d7cf8b619c3f817540e4b9ec5761bf1eec1cf7b2` |
| 最后审查 | `96d7d7bb7bbfbd0501eb384e91cca9237ca26ac6` |
| 审查日期 | 2027-01-01 |
| 提交 | 29 个，其中 3 个合并提交 |

[CLIProxyAPI 表](cliproxyapi-ledger.tsv)的行分两类：`cap-01` 至 `cap-22` 为 22 项审计能力在当前代码中的状态，其余为逐个审查的提交。基线之后的提交全部有行，基线之前只有[下述范围](#pre_baseline_fixes)内的提交有行。基线与最后审查的 SHA 保存在[来源表](upstream-sources.tsv)。

提交判定：已移植 10，已有等效实现 6，不移植 11，待移植 0。判定依据是逐个阅读 diff 和本库对应实现，没有运行 CLIProxyAPI。合并提交 `c4aacbfdb7` 和 `e60c856f33` 没有额外的冲突解决，表中不单列。

## 本轮移植

| 改动 | 本库原有问题 | 回归测试 |
| --- | --- | --- |
| Gemini 工具配对 | 单侧缺 ID 或并行调用分散在多个条目时，调用与结果的 ID 不一致，转换后的历史会被目标上游拒绝 | `TestDecodeRequestPairsToolWaves`、`TestFillFunctionCallIDsMixed` |
| 断开后的失败反馈 | 客户端读到上游失败事件后断开，提供商健康和安全告警漏记 | `TestOtherFailureAfterClientLeft` |
| Claude 线程缺失 | 可恢复的 404 被改写成通用提示，客户端不重发历史 | `TestThreadNotFoundReachesClient` |
| `/v1/audio/speech`（17） | 只有 Grok 原生 `/v1/tts`，OpenAI SDK 的语音调用得到 404 | `TestOpenAISpeechHTTP`、`TestConvertOpenAISpeech` |
| 转换目标的远程压缩 | Codex 的压缩触发条目被丢弃，模型照常回答，客户端收不到 `compaction` 条目 | `TestProtocolLabCodexCompaction` |
| Antigravity 偶发 404 | 上游对正常型号偶尔返回不说明原因的 404，直接传给客户端，一次重试通常就能成功 | `TestProtocolLabAntigravityTransientNotFound` |
| Codex 客户端版本 | 声明的版本停在 0.177.4 | `TestCodexVersionConstants_Consistency` |
| Antigravity Hub 版本 | 声明的版本下限停在 2.42.0 | `TestBuildUserAgent_VersionFloorAndChangelist` |
| Gemini Interactions（16） | 没有该入口。只接无状态的文本、图片和函数工具请求，其余在本地返回 400 | `TestInteractionsBuffered`、`TestInteractionsRefusals`、`TestInteractionsFailover` |
| 会话接入（1–4） | 统一解析只写调试日志，用量、选号和状态各自识别会话。没有父子亲和，也看不到选择原因 | `TestSessionInfo_RoutingKeepsStoredBindings`、`TestSessionFamily_ChildFollowsParentProvider`、`TestSelectionReason_ExplainsProvider`、`TestMigration9052AddsSessionResolutionWithoutRewrite` |
| 旧 Completions（21） | 没有 `/v1/completions`，旧客户端得到 404 | `TestCompletionsMatchesChat`、`TestCompletionsAccess`、`TestCompletionsRejectsUnsupported` |
| 声明会话选号（1–2） | 历史压缩改写首条消息后，Roo、Cline、Hermes、Cursor、Gemini CLI 和 Antigravity 的会话会换提供商 | `TestSessionInfo_DeclaredSessionRoutes`、`TestSessionInfoDeclaredRouting` |
| 转换上游的 `thread` 续接 | 网关忽略续接，只转发最新消息，上游回答时缺少历史 | `TestAnthropicThreadsNeedAnAnthropicUpstream` |

旧 Completions 的参数范围与开放方式见[旧版文本补全](../interfaces/protocol_capabilities.md#legacy_completions)。

会话规则见[一次解析与按用途取值](../architecture/gateway_request_lifecycle.md#session_resolution)。默认设置下，已有会话哈希的请求选号不变，改用声明会话的六种客户端除外。

其他规则：

- [转换目标上的远程压缩](../architecture/protocol_conversion.md#converted_compaction)
- [工具配对](../architecture/protocol_conversion.md#gemini_tool_pairing)
- [流式输出与重试窗口](../architecture/gateway_request_lifecycle.md#流式输出与重试窗口)
- [终态错误映射](../interfaces/gateway_error_policy.md#terminal_error_mapping)

语音字段见 [Grok 上游](../interfaces/grok_upstream.md)，声音名对照沿用 CLIProxyAPI，没有用真实 xAI 账号核对。

<a id="pre_baseline_fixes"></a>
## 基线之前的修复审查

基线之前的提交最初只按 22 项能力整体对照。本轮补查 2026-09-01 至基线（含）的修复、安全与性能提交，按标题和改动路径从新到旧筛选。

| 项目 | 数量 |
| --- | --- |
| 范围内的非合并提交 | 1982 |
| 其中 `fix` 与 `perf` | 1344，1343 个有行，另 1 个只删 README 赞助信息 |
| 标题不是修复、但含行为修复或与修复相关而有行 | 83 |
| 有行的提交 | 1426：不移植 851，已有等效实现 487，拒绝 26，暂缓 1，已移植 61，待移植 0 |
| 读过 diff 摘录（`check` 为 `static` 或 `local`） | 1008 |
| 只按标题和路径判断（`check` 为 `-`） | 418 |

- “diff 摘录”指提交说明和去掉测试后的主要改动，长提交没有逐行读完。结论只对照代码，没有运行 CLIProxyAPI，也没有用真实账号复现。已移植的先用失败测试在本库复现。
- 只按标题和路径判断的，限于本库没有的组件（插件宿主、Home、Devin、Meta、凭据文件、管理接口等）和 Interactions 协议。
- 涉及 Gemini Interactions 的提交没有逐个对照本库，由 `cap-16` 的接入参照最新代码处理。

**没有审查的部分**：2026-09-01 之前的提交；范围内其余 556 个提交，其中 370 个是功能提交，其他是文档、测试、重构和杂项，只看过标题。因此不能据此认为更早的修复或全部功能都已对照。

<a id="pre_baseline_ports"></a>
### 已修复的问题

| 问题 | 现在的行为 | 回归测试 |
| --- | --- | --- |
| Claude 短时限流或超额计费的 429 使账号停用数小时甚至到月底 | 短时限流按 `Retry-After` 冷却，只有真正耗尽的窗口才等到重置 | `TestObserve429_AnthropicCooldownFollowsRejectedQuota` |
| 共享订阅用量耗尽时，WebSocket 返回 400 且不换号 | 各传输方式都按 429 处理，读取重置时间并换号 | `TestSharedSubscriptionLimitReset`、`TestSharedSubscriptionLimitSwitchesProvider` |
| 上下文超长的错误跨协议后无法识别 | 按客户端协议给出 Claude Code 与 Codex 能识别的错误 | `TestProtocolLabGatewayContextOverflow`、`TestContextOverflowErrorIsRecognizable` |
| 429 的恢复时间没有读全 | 读取“Resets in”文字、通用上游的 `Retry-After` 和错误对象内嵌的响应头，最长 8 天 | `TestParseGeminiRateLimitResetTime`、`TestObserve429_FollowsRetryAfter`、`TestEventRetryAfterReachesFailover` |
| 带 `$ref` 的工具结果使 Gemini 会话每一轮都返回 400 | 整个结果作为文本发送 | `TestFunctionResponseWrapsJSONReferences` |
| 工具 schema 中的合法写法被上游拒绝 | 改为上游接受的等价或更宽写法 | `TestSanitizeToolSchemasUnsupportedBounds`、`TestStandardizeGeminiSchema` |
| 会思考的图片型号返回草稿图时，转换后的响应失败 | 跳过草稿图 | `TestDraftMediaIsNotPartOfTheAnswer` |
| Chat 上游的正文是含思考部件的数组时，解码失败 | 思考部件作为推理 | `TestThinkingContentPartsBecomeReasoning` |
| Gemini 请求的 `role: function` 返回 400 | 按用户轮读取 | `TestDecodeRequestTurnRoles` |
| Codex 私有事件发给其他 Responses 客户端 | HTTP 流与 WebSocket 都只发给 Codex | `TestPrivateEventsReachOnlyCodex`、`TestWSPrivateEventsReachOnlyCodex` |
| 视频输入静默丢失 | 目标支持时转换，否则返回 400 | `TestVideoPartRoundTrip` |
| HTTP 代理的 CONNECT 没有超时 | 30 秒超时，随请求取消 | `TestHTTPProxyDialerSilentProxy` |
| Grok 拒绝 `web_search` 的部分选项与强制选择形式 | 删除或改写，没有用真实账号确认 | `TestSanitizeGrokResponsesToolsAdaptsWebSearch` |
| 对话中途新增的工具在转换时丢失 | 并入顶层工具 | `TestToolChangesReachUpstream` |
| Codex 的过程文字与最终回答连在一起，转往 GPT 时历史也不带阶段 | 消息之间分隔，[阶段](../architecture/protocol_conversion.md#message_phase)按历史补全 | `TestPhasedAnswer`、`TestPhaseHistory` |
| 新型号拒绝强制工具、结构化输出或以助手轮结尾的转换请求 | 改写为[型号接受的写法](../architecture/protocol_conversion.md#model_request_limits) | `TestForcedToolsBecomeOptional`、`TestConversationEndsWithUserTurn`、`TestTrailingReasoningIsRemoved` |
| 非 OpenAI 型号给 Codex 的整数参数返回小数 | 声明改为整数 | `TestCodexNumbersBecomeIntegers` |
| Responses 客户端等待首个事件时，中间代理断开空闲的 WebSocket | 空闲时发 Ping | `TestOpenAIResponsesWebSocketPingsIdleClient` |
| Claude 的拒答说明在转换后丢失 | Responses 与 Chat 客户端都能看到 | `TestRefusalExplanationReachesClient` |
| 重新授权时登录另一个账号，原账号的凭据被替换 | 拒绝并提示新建提供商，见[重新授权](../operations/provider_maintenance.md#reauthorization_identity) | `TestReauthorizeKeepsUpstreamAccount` |

其余低影响问题见表中对应行。规则见[协议转换](../architecture/protocol_conversion.md)、[Claude 429 冷却](../interfaces/anthropic_upstream.md)、[OpenAI 上游](../interfaces/openai_upstream.md)和[错误响应策略](../interfaces/gateway_error_policy.md)。

<a id="pre_baseline_gaps"></a>
### 仍存在的问题

待移植的修复已全部处理。没有移植的两项：

| 提交 | 结论 | 缺少的证据 |
| --- | --- | --- |
| `4f105a70ea` | 暂缓。转往 Claude 时，中途新增的工具并入顶层列表，结果正确，只多一次提示缓存写入。测试版头可能使现在正常的兼容中转返回 400 | 真实 Anthropic 账号和兼容中转对该测试版头的反应 |
| `eca828559c` | 不移植。Google 公布的 Vertex AI 接口定义中，函数调用与结果都有可选的 `id` | 真实 Vertex 账号因该字段报错的记录 |

<a id="client_identity_commits"></a>
### 客户端身份相关的提交

78 个与客户端身份有关的提交已逐个读过 diff，按实际作用归类：

| 结论 | 数量 | 内容 |
| --- | --- | --- |
| 拒绝 | 26 | 让网关在上游看来像官方客户端：TLS 指纹、仿造的请求头和会话编号、伪装用的提示词、计费标识。助手不移植，每行的 `refusal` 写明作用 |
| 已有等效实现 | 24 | 客户端版本号 8 个，其余是会话识别、授权参数和保留客户端自带的请求头 |
| 不移植 | 24 | 属于 CPA 自己的配置、虚拟 MCP 服务器或伪装步骤的内部修复，本库没有对应问题 |
| 已移植 | 4 | `26e5efbbdf`、`958eeca719`、`f7c738dad3`、`6c779d14ad`，见下面几条 |

- 客户端版本号跟随上游，不需要用户决定。Claude Code 的版本在运行时同步，Grok 与 Antigravity 的版本都比这些提交新。
- 带 `thread` 的 Claude 请求原来可能有 4 个缓存断点，上游续接时会拒绝。现在最多 3 个，测试为 `TestThreadReservesCacheBreakpoint`。
- OAuth 提供商改写工具名时，对话中途增删工具的块原来仍用旧名，上游找不到工具。现在使用同一名称，测试为 `TestToolChangesUseMappedNames`。
- 客户端要求返回思考摘要时，新的 Claude 型号原来返回空的思考内容。现在转换时带上显示要求，见[思考意图归一](../architecture/protocol_conversion.md#thinking_intent)，测试为 `TestRequestedThinkingTextReachesClaude`。
- Gemini 请求用 `system_instruction` 写系统提示时，会话哈希原来漏掉它。现在两种写法相同，测试为 `TestParseGatewayRequest_GeminiSnakeCaseSystemInstruction`。

一个提交常同时包含伪装和普通修复。`refusal` 只针对伪装部分，`note` 写明普通部分是否移植及原因。`f7c738dad3` 是已移植的行里唯一还带 `refusal` 的。

## 待移植

| 能力 | 方案 |
| --- | --- |
| Gemini Interactions 其余部分（16） | 续接、后台、媒体、服务端工具和 Vertex 需要的证据见[尚未开放的部分](../interfaces/gemini_upstream.md#gemini_interactions_review) |
| 视频文件上传（17） | 不只是临时存储，还要把用户视频存进上游账号。见[方案](#codex_video_proposal)，等用户决定 |
| 协议扩展插件（18） | 先定义插件可见的请求字段和超时行为，再开放请求规范化。流分片拦截最后做 |
| Decisions（19） | 新增协议标识和分组开关，转发给声明该能力的上游。先确认可用上游与计费单位 |

<a id="codex_video_proposal"></a>
## Codex 视频上传方案

**结论**：暂不实现，需要用户先决定。CPA 的 `/v1/files` 只是入口，整个功能还会把用户的视频交给新的外部服务，并长期留在上游账号里。

CPA 默认关闭它，标为实验功能，并提醒不要在共享实例上直接开启。一次请求的过程是：

1. 客户端用 `POST /v1/files` 上传 MP4，CPA 只放在内存里，15 分钟过期。
2. 客户端发送带 `video_read` 工具和 `file_id` 的 Responses 请求。
3. CPA 把视频传到所选 ChatGPT 账号的文件服务，实际字节写入 Azure Blob 或 `oaiusercontent.com`。
4. CPA 以 Codex 客户端的身份连接 `chatgpt.com/backend-api/ps/mcp`，调用内部工具截帧，再多次请求模型，最多读取 4 次。

### 为什么不能直接移植

| 问题 | 说明 |
| --- | --- |
| 数据留存 | 删除本地文件不会删除上游的副本，CPA 没有上游删除接口。用户的视频会留在站点所有者的 ChatGPT 账号里，留存时间未知 |
| 外部服务 | 新增文件服务、Azure Blob 和 Codex 应用的 MCP 服务。它们没有公开文档，是否可用取决于账号 |
| 客户端身份 | 需要声明 `codex-mcp-client` 身份和产品标识 |
| 计费 | 一次请求包含多次推理。截帧工具是否占用账号额度没有依据 |
| 验证 | 没有带视频权限的真实账号，无法确认上传和截帧成功 |

目前可用的替代：客户端自行截帧的[视频理解](../interfaces/openai_upstream.md#responses_native_features)（`execution="client"`），以及转往 Chat 和 Gemini 的[视频输入](../architecture/protocol_conversion.md#video_input)。两者都不在网关保存文件。

### 同意后的实现

| 方面 | 做法 |
| --- | --- |
| 开关 | 全局设置，默认关闭。关闭时 `POST` 和 `DELETE /v1/files` 返回 404。分组另设开关，只允许专用的 OpenAI OAuth 分组 |
| 归属 | 与[历史引用归属](../architecture/gateway_request_lifecycle.md#history_reference_ownership)相同，绑定分组、用户和 API Key。别人的文件一律返回 404，查不到归属时拒绝 |
| 容量 | 单个 32 MiB，每用户 64 MiB，每实例 128 MiB。上传中的字节也计入，超出时返回 429 或 503 |
| 存留 | 只放内存，15 分钟过期。请求日志和审计不记录文件内容 |
| 格式 | 只收 MP4，校验文件结构和视频轨道。每个请求一个视频 |
| 换号 | 上传开始前可以换号，开始后失败直接返回错误，不把视频发给第二个账号 |
| 计费 | 每次推理的用量相加后结算一次，费用保护按最多 5 次推理估算 |
| 多实例 | 文件编号只在接收它的实例上有效 |

需要用户回答三个问题：

- 是否接受用户视频长期留在上游账号中，并在服务条款里说明。
- 是否接受声明 Codex MCP 客户端身份。
- 能否提供一个带视频权限的 ChatGPT 账号用于验收。

## 需要用户决定

| 事项 | 选项 | 建议 |
| --- | --- | --- |
| `84cdca5a25` 的计费头计数与连续性，`ca3da71e2d` 的指纹取样 | 保持现状；或向上游声明更多客户端计数 | 保持现状。它改变计费归因和客户端身份声明 |
| Grok 压缩已完成但结果不可用时的用量 | 保持不计；或按上游用量结算 | 只写入运维日志，暂不向用户收费 |
| 粘性绑定按 API Key 隔离 | 保持按分组共享；或把 API Key 加入键 | 择期切换。目前同组的不同 Key 使用相同会话标识时会绑定到同一提供商，只影响选号，不共享状态。切换会使全部会话重选一次 |
| Muse Code 辅助接口（20） | 不接；或新增 Meta 上游和凭据类型 | 没有 Meta 账号前不接 |
| Codex 视频上传（17） | 不接；或按[方案](#codex_video_proposal)实现，默认关闭 | 不接。视频会留在上游账号且无法删除，客户端截帧已经可用 |
| OpenAI Live 与 `realtime/calls`（17） | 保持移除；或恢复入口与计费 | 保持移除，当前接口文档已声明返回 404 |
