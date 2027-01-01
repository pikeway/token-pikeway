# Anthropic 上游

本文记录 Anthropic 平台的提供商类型、认证凭据、协议转换、模型与缓存策略、Bedrock 区域路由、请求指纹、配额调度和错误处理。

完整平台支持矩阵见[上游提供商能力矩阵](upstream_provider_matrix.md)，动态模型清单由[统一模型目录](model_catalog_and_marketplace.md#model_catalog_resolution)解析。

## 章节导航

- [提供商与认证](#anthropic_account_and_transport)：OAuth、Setup Token、API Key、Bedrock 与 Vertex 凭据及授权端点。
- [协议分派与流解析](#协议分派与流解析)：原生与 OpenAI 兼容转换、SSE 帧限制、用量归一化与内容过滤。
- [模型与请求策略](#模型与请求策略)：模型链、推理档位与通用请求策略。
- [Claude 提示词缓存策略](#claude_cache_ttl_policy)：分组级缓存断点策略、写入模式、TTL 覆写优先级与计费归属。
- [Bedrock 模型与来源区域](#bedrock_region_routing)：区域推理 ID 解析、强制全局、GovCloud 与诊断边界。
- [Claude 请求指纹](#claude_billing_fingerprint)：CLI UA 校验、Auto mode 分类与 `cc_version` 同步。
- [OAuth 伪装出站线契约](#claude_oauth_cloak_wire)：默认伪装边界、调用方 system 位置、会话日期固定、会话与 prompt 标识、官方 beta/请求头及推理 TLS 指纹。
- [配额、调度与错误处理](#配额调度与错误处理)：筛选、粘性、等待队列、错误分类与排查线索。
- [平台执行边界](#anthropic_native_execution)：直通恢复边界、缓存键兼容、缓冲复用与模块归属。

<a id="anthropic_account_and_transport"></a>
## 提供商与认证

Anthropic 管理端正式支持五类提供商：

| 类型 | 上游认证方式 | 关键约束 |
| --- | --- | --- |
| `oauth` | access token + refresh token | 后台刷新服务与请求路径均自动刷新快过期凭据 |
| `setup-token` | 推理范围 setup token | 按保存的 access token 转发，不支持自动刷新 |
| `apikey` | Anthropic API Key 或 Bearer 方案 | 支持自定义 base URL 与 Header override |
| `bedrock` | `sigv4`（AWS 凭据与区域签名）或 `apikey` | 支持全局端点开关与独立模型映射 |
| `service_account` | Google Service Account 换取 Vertex token | 携带 project 与 location；仅支持 SA JSON，拒绝 `auth_mode=apikey` |

凭据与端点规则：

- 凭据解析顺序：Messages 及其协议转换入口按固定分支顺序解析 Claude/Vertex 令牌、普通 API Key、存量 Grok 凭据与 Bedrock 签名；OAuth 与 `setup-token` 的刷新资格分开判断。
- Claude 浏览器 OAuth 端点（三域名职责独立、不可互换）：
  - 授权：`https://claude.com/cai/oauth/authorize`
  - 令牌交换：`https://platform.claude.com/v1/oauth/token`
  - 回调地址：`https://platform.claude.com/oauth/code/callback`
- 未支持类型：`upstream` 及其他历史类型即使可由通用导入器保存，Anthropic 平台也没有为其实现正式 token provider，分类见[上游提供商能力矩阵](upstream_provider_matrix.md)。
- 传输安全：所有 base URL、代理和自定义 Header 均受[上游传输安全](../operations/upstream_transport_security.md)约束。

## 协议分派与流解析

### 入口与协议转换

- 原生入口：`POST /v1/messages` 与 `POST /v1/messages/count_tokens`。
- 兼容入口：OpenAI Chat Completions（含带顶层 `input` 的 Cursor 请求）、Responses 与 Gemini GenerateContent（含非 Bedrock `:countTokens`）选定提供商后，单步编码为 Anthropic Messages 并由合并读取器将缓冲或 SSE 响应转回原协议。
- 协议门禁：四个文本入口的开放状态由分组 `allowed_protocols` 控制（见[统一协议能力](protocol_capabilities.md)）。协议关闭时，在读取正文和调度之前返回对应客户端格式的 `403`，不产生上游 attempt 或结算。
- 模型日期规则：OAuth 和 `setup-token` 不自动补全 Claude 日期，提供商测试与正式转发均使用映射后的型号；Vertex 仅把调用方指定的日期转为 `@日期` 格式；Bedrock 保留同一型号的区域资源编码。
- 传输通道差异（beta、模型名、错误结构和 usage 差异在转换后保留）：
  - API Key、OAuth 与 `setup-token`：走标准 Anthropic HTTP。
  - Bedrock：走独立签名与二进制 EventStream 转 SSE 桥，出站前剥离顶层 `speed`。
  - Service Account：走 Vertex Claude，出站前剥离顶层 `speed`。
- 流式换号窗口：转换流在首个语义帧或不可重试终态前暂存非语义前导帧以保留切号窗口；每次 attempt 从原请求重建转换状态。
- 原生签名 `400` 重试：非直通原生 `/v1/messages` 与 `/v1/messages/count_tokens`（非 Bedrock）遇签名 `400` 时，按报错指明的首个失效 `messages.<M>` 索引保留前序消息与缓存前缀（该范围无思考块时回退至首条消息），通过 `jsontext` 无损剥离历史思考块。
- 顶层 `thinking` 降级与负缓存：末尾预填、未闭合工具循环失去前导思考块或无历史思考块可删时一并移除顶层 `thinking`；重试成功后按 `(provider_id, api_key_id, model)` 写入进程内 2 小时 TTL 缓存，供后续轮次首跳前预剥离被拒签名摘要。
- 跨协议签名 `400` 重试：Responses、Chat 和 Gemini 转 Messages 时，官方与兼容端点均以已读到的完整合法 JSON 对象为准。即使读体末尾报错，只要匹配签名错误且能无损剥离历史签名，就在原提供商重试一次。截断、重名键或无关错误不触发签名重试。签名修复额度按请求和提供商共享。同号普通重试从原始输入重新编码并重放已确认的修复，换号不继承剥离结果。

### SSE 帧解析与用量归一化

Messages 上游转 Responses、Chat Completions 或 Gemini GenerateContent 时，流式和非流式客户端共用同一套 SSE 帧解析：

- 帧边界：按空行划分事件并合并多行 `data:`，支持省略 `event:`、冒号后无空格与帧内注释。事件类型优先读 JSON `type`，缺失时读 `event:`；末尾缺少空行时，正常 EOF 仍交付最后一帧。
- 帧大小上限：单帧累计字节受部署配置 `MaxLineSize` 限制，默认 500 MiB。缓冲每行前累计 `data`、`event`、注释与换行符字节，空行后重置；超限时释放缓冲并返回错误，同时保留已观测用量。
- 连接中断处理：异常断开时，完整 JSON 仍用于提取 usage 与停止原因，截断 JSON 丢弃，读取错误随结果返回。未收到停止原因且读取失败时，流式响应发出协议错误事件，非流式返回 `502`。
- 交付状态：HTTP 输出层在完整 JSON 或流式终态写出成功后标记已交付，外层据此跳过补发错误；读取错误继续返回给日志与用量处理，可用 `errors.Is` 检查原始错误。
- 用量与缓存归一：先归一化兼容缓存别名和 `cache_creation` 的 5m/1h 分档，再交给客户端转换和计费。仅含缓存读写而普通输入/输出为零的观测同样有效；缺失正数写入总量时由已报告分档补齐，已有聚合数不与分档重复相加。
- OpenAI 兼容总输入：包含普通输入、缓存读取与缓存写入，详见[客户端用量与缓存](protocol_capabilities.md#client_usage_cache)。

### 跨协议转 Messages 与原生重放规则

Responses、Chat 或 Gemini GenerateContent 转换为 Anthropic Messages 以及原生 Messages 重放遵循统一连续性与合法化规则（详见[推理连续性](../architecture/protocol_conversion.md#reasoning_continuity)）：

- 推理信封还原：同方案 `trc1:anthropic` 信封解封还原 `thinking` 文本与签名（或 `redacted_thinking.data`）；`passback` 模型在工具轮输出无签名明文思考。
- 异源信封与原生重放：异源信封、跨协议裸令牌与标准 Claude 明文推理在编码时丢弃；原生 `/v1/messages` 与 `count_tokens` 出站前解封同源信封并清理残留信封。
- 专属块与空文本清理：异源协议专属条目（如 `compaction`、`web_search_call`）与空字符串文本块在编码时丢弃，紧邻同角色消息合并并保持非空内容块与合法图片。
- 工具降级与配对：`custom`、`namespace`、`tool_search` 客户端工具降级为标准 `tool` 并在响应侧还原；函数调用与结果按调用 ID 配对为 `tool_use` 与紧邻 `user` 消息首部的 `tool_result`，孤儿项自动裁剪。

## 模型与请求策略

模型名依次经过 Key 重定向、分组映射和提供商映射，可请求列表取分组策略与当前提供商能力的交集。Bedrock 和 Vertex 的供应商模型标识可与客户端 Anthropic 名称不同，计费模型可由价格配置单独指定。

模型名称与通用候选来自[统一模型目录](model_catalog_and_marketplace.md#model_catalog_resolution)。提供商白名单为空时允许任意型号（格式、认证与协议仍各自检查），默认测试型号用于探测请求。

通用请求策略（开关来自全局运行设置、分组或提供商 extra，分层分工见[网关策略控制](../domains/gateway_policy_controls.md)）：

| 分组策略字段 | 可选值与默认值 | 控制目标 | 处置语义与优先级 |
| --- | --- | --- | --- |
| `anthropic_fast_policy` | `filter`（默认）、`follow_request`、`force_fast`、`block` | Fast Mode（`fast-mode-2026-02-01` beta 头与 `speed: "fast"`） | 覆盖常规、直通、Bedrock、Vertex 与兼容平台 `anthropic_messages`：`block` 返回本地 `400`，`filter` 与 Key `force_off` 全通道移除 beta 头与 `speed`（含提供商覆写）；`force_fast` 与 Key `force_on` 仅在支持该能力的官方 API Key 通道注入 |
| `anthropic_context_1m_policy` | `pass`（默认）、`filter`、`block` | 1M 上下文（`context-1m-2025-08-07` beta 头） | 覆盖常规、直通、Bedrock、Vertex 与兼容平台 `anthropic_messages`：`pass` 放行，`filter` 全通道移除对应 beta 头（含提供商覆写），`block` 返回本地 `400` 拒绝 |

- 推理与内容：保持 thinking、tool use、图片和长上下文在协议转换中的完整性。四个文本入口均对客户端推理档位执行分组映射、上限或拒绝；`xhigh` 与 `max` 转换后保持独立，原始档位和实际转发档位分别记入用量，计价规则见[路由与结算](../domains/routing_and_billing.md)。
- 缓存与附加策略：支持分组级 prompt caching 断点管理、写入模式切换与 TTL 覆写（见 [Claude 提示词缓存策略](#claude_cache_ttl_policy)），以及可选 web search 模拟、Claude Code 客户端约束、metadata/header 策略和长上下文计价。

<a id="claude_cache_ttl_policy"></a>
### Claude 提示词缓存策略

网关统一管理 Claude 提示词缓存断点与生命周期，覆盖原生 Messages、直通、Bedrock、Vertex、跨协议转 Anthropic、兼容平台托管 Claude（OpenCode、Command Code、OpenAI 兼容）及 `/v1/messages/count_tokens` 与 `:countTokens`。

| 配置项 | 可选值与默认值 | 作用与优先级 |
| --- | --- | --- |
| 分组 `anthropic_cache_breakpoint_policy` | `passthrough`（默认）、`converted_only`、`inject_if_missing`、`rewrite` | 控制断点管理范围：`converted_only` 仅对跨协议转换请求（Responses/Chat/Gemini 转 Anthropic）补全缓存断点；`inject_if_missing` 仅在客户端原本未携带 `cache_control` 时补充；`rewrite` 重写消息或全部断点 |
| 分组 `anthropic_cache_breakpoint_mode` | `explicit`（默认）、`top_level` | 断点写入方式（`passthrough` 时不生效）：`explicit` 在 `tools`、`system` 与 `messages` 上写入块级断点（兼容性最好，支持 Bedrock 及兼容中继）；`top_level` 写入顶层自动缓存 `cache_control` 并占用 4 个断点配额中的 1 槽 |
| 分组 `anthropic_cache_ttl_policy` | `follow_request`（默认）、`5m`、`1h` | 控制已有及新写入 `ephemeral` 断点的生命周期。设为 `5m` 或 `1h` 时优先于 API Key 级 `force_claude_1h_cache`；设为 `follow_request` 时沿用 API Key `force_claude_1h_cache` |
| API Key `force_claude_1h_cache` | `false`（默认）、`true` | 仅当分组 `anthropic_cache_ttl_policy = follow_request` 时生效，将请求中已有的 `ephemeral` 断点改写为 `"ttl": "1h"`，不额外合成断点 |

执行顺序与边界规则：

- 断点线格式：新写入的断点默认使用省略 `ttl` 的 `{"type":"ephemeral"}`。有效 TTL 动作为 `5m` 时删除 `ephemeral` 断点上的 `ttl` 字段（匹配 Anthropic、Vertex、各版本 Bedrock 与兼容中继的通用 5m 默认值）；有效动作为 `1h` 时写入 `"ttl": "1h"`。
- Chat 客户端写在内容块和工具上的 `cache_control` 会带到 Claude。类型或 TTL 不合法时忽略，不拒绝请求；发往 Chat 上游时原样保留。
- 显式断点布局：`explicit` 模式依次在 `tools`、`system` 与末尾可缓存 `messages` 块放置断点，跳过 `thinking`、`redacted_thinking` 与空白文本块，遵守 4 断点上限与混合 1h/5m 前缀排序规则。
- 顶层自动断点：`top_level` 模式在根对象写入 `cache_control`，同样计入 4 槽断点上限。
- 线程续接：请求带非空 `thread` 时上限减为 3 个，Anthropic 要用剩下的一个续接线程。
- OAuth 伪装协同：Anthropic OAuth 伪装在策略执行前注入系统与工具断点；策略层按伪装前客户端是否自带 `cache_control` 判定 `inject_if_missing` 与 `rewrite`。
- 断点约束：OAuth 伪装保留客户端写在 `system` 上的断点；出站前先把断点数压到 4 个以内，再把位于 `1h` 断点之前的 `ephemeral` 断点提升为 `1h`（上游按 `tools`、`system`、`messages` 顺序处理，拒绝 `5m` 之后出现 `1h`）。
- 压缩请求例外：强制 `1h` 时，Claude Code 的对话压缩请求改按 `5m` 写入，因为摘要会替换原对话，新增缓存不会再被读取。
- 模型与平台资格：按最终映射后的上游模型与原厂归属（含 `reference_model` 继承的签名规则与家族身份）判断资格；配置了 Claude `reference_model` 的自定义中继别名同样命中分组缓存断点与 TTL 策略。
- 非 Claude 家族与旧型号兼容：GLM、Kimi、DeepSeek、MiniMax、Qwen Thinking 等原样回传家族及 Kimi、Zhipu、DeepSeek 等非 Claude 平台保留原 `cache_control`；Bedrock 与分组兼容预处理在策略之后按型号能力剥离旧型号不支持的 `ttl` 字段。
- 认证快照下发：分组缓存策略与 Key 级 `force_claude_1h_cache` 随认证快照下发（见[提供商调度与缓存一致性](../architecture/provider_scheduling_and_cache.md#认证快照)）。
- 分档计费：严格按上游实际返回的 `5m` / `1h` 写入用量分档结算，不改写响应或内部计费桶；`1h` 按 `5m` 费率计费需在共享价格配置中设单价（见[缓存写入分档](../domains/routing_and_billing.md#cache_write_pricing)）。
- 历史兼容字段：`usage_logs.cache_ttl_overridden` 列仅作历史只读展示，新请求固定为 `false`。

<a id="bedrock_region_routing"></a>
### Bedrock 模型与来源区域

Bedrock 先执行提供商模型映射，再解析区域。已登记的 Claude 基础模型或完整推理 ID 按精确推理 ID、来源区域与 `aws_force_global` 解析目标：

| 规则 / 场景 | 区域与模型 ID 解析行为 |
| --- | --- |
| 禁止推断前缀 | 不可按 `ap-`、`us-` 拼接或由相邻型号推断。支持日本/澳大利亚地域推理的型号在大阪、墨尔本分别使用 `jp.`、`au.`；旧型号可能仍用带独立区域限制的 `apac.` |
| 未开启 `aws_force_global` | 默认别名与地域预设仅使用当前来源区域已核实的地域推理；在已核实支持单区域调用的来源区域保留手动裸基础 ID；无有效目标时不自动回退至全球或其他地域 |
| 开启 `aws_force_global` | 仅选择支持当前来源区域的 `global.` ID；HTTP 端点与 SigV4 签名始终使用提供商 `aws_region`（空值默认 `us-east-1`），推理范围与签名区域互不混淆 |
| GovCloud 隔离 | GovCloud 的精确 ID 与来源区域单独核对，商业区域规则与全局推理均不适用 |
| 未收录与自定义 ARN | 未知完整供应商 ID、其他平台模型与自定义 ARN 按手动值透传上游验证；不迁移旧数据，不兼容历史错误的 `-v1` 写法，合法版本与日期后缀保持原样 |

诊断与运行时执行边界：

- 核验表与三类诊断：规则表维护于 `backend/internal/upstream/bedrock/model_routing.go`（附来源 URL 与核对日期），严格区分「已确认不支持」「来源区域未收录」「文档未给出精确地域 ID」，不将未核实信息报成官方不支持，也不自动合成 ID。
- 共享解析结果：调度、可请求模型列表、正式 Bedrock 转发与管理端提供商测试共用同一解析结果；无有效路由的提供商在模型筛选阶段排除，不影响同组其他有效提供商。
- 测试与二次校验：管理员测试展示具体模型与来源区域诊断，仅在该区域已支持全局时提示开启强制全局；请求路径二次校验失败时不调上游、不标凭据失效、不重试，返回脱敏标准错误（静态校验不替代 AWS IAM、SCP 与模型权限检查）。

思考强度：InvokeModel 只接收 `output_config` 中的 `effort`，其他字段在出站前移除。自适应思考型号保留 `low`、`medium`、`high`、`max`，Claude 4.6 不支持 `xhigh`，其余自适应型号可用。预算型思考型号和 Opus 4.5 不发送 `effort`，后者需要网关未发送的 beta 标记。

<a id="pikeway_apikey_chat_metadata"></a>
### API Key Chat 会话 metadata

Chat 转 Anthropic 的 API Key 路线可从显式会话 Header 派生按本地 Key 隔离的 `metadata.user_id`；已有 metadata 和 `X-Claude-Code-Session-Id` 优先保留，原会话文本不外传。仅 Claude 模型与该转换路线适用，不修改 OAuth 身份，不以每请求关联 ID 作为会话。

<a id="claude_billing_fingerprint"></a>
### Claude 请求指纹

网关联合 `User-Agent`、`x-anthropic-billing-header`（`cc_entrypoint`）、必需头、`metadata.user_id` 与系统提示词识别 Claude Code 请求（准入见[网关策略控制](../domains/gateway_policy_controls.md#认证与隐私)）：

| 形态值 | `User-Agent` 特征 | `cc_entrypoint` 特征 |
| --- | --- | --- |
| `cli` | `(external, cli)`、`(external, ssh-remote)`、`(external, local_projects)` 或裸 `claude-cli/<major>.<minor>.<patch>` | `cli`、`ssh-remote`、`local_projects` |
| `desktop` | `(external, claude-desktop*)`、`(external, local-agent*)`、`(external, claude-coworker*)` | `claude-desktop`、`claude-desktop-3p*`、`local-agent*`、`local_agent`、`claude-coworker`、`claude-coworker-terminal` |
| `vscode` | `(external, claude-vscode)`、`(external, vscode)`、`(external, *jetbrains)` | `claude-vscode`、`vscode`、`jetbrains`、`claude-jetbrains` |
| `sdk` | `(external, sdk-cli)`、`(external, sdk-ts)`、`(external, sdk-py)` 或含 `agent-sdk/<ver>` | `sdk-cli`、`sdk-ts`、`sdk-py`、`sdk` |
| `other` | 其他符合 `[a-z][a-z0-9_-]{0,47}` 的官方外部或内部入口标记 | `claude-code-github-action`、`mcp`、`bench`、`claude-security`、`remote*`、`claude-in-slack`、`claude-in-teams` 及其他合法入口标识 |

校验与出站指纹同步规则：

- 基线版本与跨信号一致性：生产默认 CLI 版本与手动覆盖最低兼容版本独立维护。OAuth 用量查询优先使用提供商指纹并净化 `claude-*-3p` 标记 UA（不写回缓存），缺失时跟随运行时 CLI 版本。`User-Agent` 子形态与 `cc_entrypoint` 明确类别不一致时判为伪造；`cc_entrypoint=unknown` 时由 UA 决定形态。
- 缓存指纹准入：OAuth 提供商缓存指纹只接受 `claude-cli/<major>.<minor>.<patch>` 形态、无 `claude-*-3p` 标记且主版本不超过当前 `CLIVersion()` 主版本 +2 的 UA；拒绝本地构建后缀、超长值、控制字节及其他产品。调用方 `X-Stainless-Lang` 非空且非 `js` 时按其他客户端处理。
- 缓存指纹修复与版本下限：创建、健康缓存读取与自愈路径都把低于 `CLIVersion()` 的 `claude-cli` 版本抬到该下限并写回，只替换版本号段，不改动合并后的 `X-Stainless-*`。其他产品、非 `js` SDK 语言、`claude-*-3p` 或畸形缓存 UA 在独立副本上修复并保留 `ClientID`；其他客户端整项重置为默认指纹，写失败不修改缓存持有对象。
- OAuth 第三方标记净化：OAuth 出站请求头与已有计费块的 `cc_entrypoint` 不转发 `claude-desktop-3p` 等 `claude-*-3p` 标记（含最终 Header 覆盖后同步）。合法且未超窗口的版本保留版本号并改写为 `(external, cli)`，畸形版本回退运行时默认 UA；非计费块提示词不改，`claude-vscode` 等第一方入口保留，API Key 请求保留客户端来源标记。
- 无计费块系统提示词：客户端设 `CLAUDE_CODE_ATTRIBUTION_HEADER=0` 省略计费归因块时，校验器除匹配官方短提示词模板外，还识别多段官方系统提示词的固定首段前缀。
- Auto mode 安全监视器：兼容旧版 `## HARD BLOCK` 标题布局与带 `<category>` 标签的 `**HARD BLOCK**` 布局，扫描全部文本 `system` 块校验固定前缀、最小长度与全套结构标记，允许前后附带独立会话上下文块。
- `cc_version` 与后缀同步：Messages 和 CountTokens 的 OAuth 出站归因字段须与最终 UA 一致。提供商 Header 覆盖完成后再次对齐已有归因字段，捕获正文、HTTP reader、ContentLength 和 GetBody 重放共用最终字节，不改用户消息。
- 指纹后缀重算：同步版本时由版本与首条用户消息幂等重算 3 位十六进制后缀；按 JavaScript UTF-16 码元偏移 4/7/20 采样后连接并编码为 UTF-8，缺位补 ASCII `0`，孤立代理项替为 U+FFFD。构造最终出站正文前完成且不改动用户消息。

<a id="claude_oauth_cloak_wire"></a>
### OAuth 伪装出站线契约

OAuth `mimic`（`mimicClaudeCode=true`）对非确认 Claude Code 客户端默认启用（含直连 Messages OAuth）；确认的原生 Claude Code 与实测 helper profile 不伪装、不注入日期提醒、不改写会话。实测 helper 识别包含 2.1.280 标题请求体形状与精确 beta/传输配对，`count_tokens` 不匹配实测 helper profile。

| 阶段 | 出站规则与顺序约束 |
| --- | --- |
| 调用方 system 迁移 | 在官方身份块替换顶层 `system` 之前执行 `RelocateOAuthCallerSystem`；过滤 billing 归因与固定 CLI 开场白，advisor 历史保留顶层 `system`，legacy 型号转为首 user 内 `<system-reminder>`，其余型号在首个 user 连续段后插入 `role:system` 消息。Messages 与 count_tokens 共用该步骤；显式关闭 system 注入时保留原顶层 `system` 不迁移 |
| 会话与 prompt 标识 | 按稳定凭据 scope（provider ID 与账户 UUID，不含临时 token）派生 UUIDv4 `session_id`，同步写入 `metadata.user_id` 与 `X-Claude-Code-Session-Id`；`cc_prompt_id` 与 `x-claude-code-prompt-id` 由同一确定性派生值写入并保持一致 |
| 日期 pin | 进程级共享有界 store（4096 条、7 天滑动保留）只在 OAuth cloak 路径注入 `currentDate`；key 在剥日期前按调用方 scope、会话 UUID 与 OpenCode 子会话派生。计费指纹提取跳过 `currentDate`/context reminder 块 |
| 计费与顶层字段 | `WriteTurnFields` 写 `cc_turn_origin` 与确定性 `cc_prompt_id`；一方主请求的非 subagent/helper 另写有界内存 store 追踪的 `cc_prompt_index`/`cc_turn_index`（4096 条、30 分钟滑动 TTL、key 为凭据 scope 与会话 UUID 的 SHA-256），count_tokens/非一方/subagent/helper 省略且不推进，不伪造 `cch`。最终 UA 对齐 `cc_version`；顶层 key 官方排序，`sdk-cli` 空 `tools` 在 `system` 后 |
| beta 与请求头 | 最终 beta 经 `NormalizeClaudeCloakBetaOrder` 重排；OAuth cloak 在基础 beta 后合入 `ComputeClaudeCloakExtraBetas`，再执行 provider `BetaOverride`、group 过滤/阻断复核与按最终 `anthropic-beta` 的 body 清洗。本地 sanitizer 同时认可 `server-side-fallback` 的 `2026-07-01` 与 `2026-06-01` token |
| 官方头与请求 ID | `ApplyClaudeCloakOfficialHeaders` 在 `ApplyOverrides` 前应用（`ApplyWireCasing: false`、`PreserveCallerTransport: true`），保留本地较新 Stainless SDK/Node 默认值与传输层 `Accept-Encoding`；group beta drop 在 override 后再次过滤。`ApplyClaudeHelperRequestID` 仅对 helper 或 OAuth cloak 路径生效，非一方 helper 不保留管道合成的假 UUID |
| 线大小写与顺序 | 标准库 HTTP/2 在 wire 上将字段名转小写且不保留自定义 HPACK 顺序，因此不强改 map 键为小写以免破坏 `Header.Get` 与覆写读取；beta 字符串槽位顺序直接生效 |
| 推理 TLS 指纹 | Anthropic OAuth 提供商开启 TLS 指纹且未绑定自定义/随机 profile（`DirectProfileID == 0`）时默认使用 Claude Code 2.1.351 inference ClientHello（含 X25519MLKEM768 与 ML-DSA 签名算法、ALPN 仅 `http/1.1`）。显式关闭指纹或绑定 profile 时保持原选择；池按 `SupportsHTTP2=false` 走 HTTP/1.1 |

<a id="pikeway_fingerprint_cache"></a>
### 指纹缓存可靠性

指纹仍按本地 provider ID 保存，不等于真实设备资料。进程内按账号协调初始化，Redis 适配器使用 SET NX 发布首个结果，竞争者重新读取已保存结果；跨进程不会使用未获确认的候选 ClientID。

- 仅明确缺失允许初始化。Redis 网络故障、取消、解析错误和无有效 ClientID 的现存数据返回分类错误，不生成替代身份，也不把错误数据当作空缓存覆盖。
- 刷新以 Lua 原子检查现存 ClientID，相同才更新环境字段及续期。键已过期、损坏或身份已变化时返回错误，不让旧请求复活或替换另一条身份。
- 兼容旧缓存接口时采用进程内协调，写入报错不返回未经确认的候选身份；跨进程保证仅由原子适配器提供。请求构造沿现有错误分支继续，不使用失败创建的身份改写 metadata。
- TTL 仍为七天，活跃二十四小时惰性续期；过期或人工删除后仍可能重新初始化。此改动没有新增永久安装身份存储，没有更改准入、模板选择或会话遮罩策略。

## 配额、调度与错误处理

### 资格筛选与配额

- 候选筛选：提供商依次通过状态、分组、模型、endpoint、凭据、限流与并发检查。粘性会话优先复用原提供商，在提供商失效、模型限流或策略变化时丢弃旧绑定并重选。等待队列只等待可恢复的并发或限流条件，永久性凭据错误直接返回。
- 配额与倍率：API Key 与 Bedrock 支持本地提供商配额和亲和策略；上游用量/配额、优先级与近期错误可参与资格或调度，但与用户余额、订阅无关。Anthropic 不采集上游站点倍率，本地 `rate_multiplier` 仅用于结算。
- 跨平台同组：Antigravity 提供商可与 Anthropic 提供商在同一分组参与调度，无需额外开关，见[上游提供商能力矩阵](upstream_provider_matrix.md#跨层约束)。

### 错误分类与诊断

| 错误 / 阶段 | 分类、冷却与换号行为 |
| --- | --- |
| 凭据快过期或刷新失败 | 请求前优先刷新快过期凭据；刷新失败更新提供商错误状态并同步调度快照 |
| `401` / `403` | 区分令牌失效、权限不足与 beta/模型拒绝 |
| `429` | 区分提供商级、模型级与共享容量限流并分别记录冷却窗口 |
| 可重试 `5xx` 与网络错误 | 仅在响应未向客户端输出前切换其他提供商 |

整号 429 的冷却时间按以下顺序选择，最长 8 天：

1. 5 小时或 7 天窗口确已耗尽（状态为 `rejected`、超过阈值或用量满）时，冷却到该窗口重置。窗口自己的时间不可用时取汇总重置时间。
2. 只有超额用量或 Fable 窗口被拒，而两个共用窗口仍有余量时，不采用任何重置时间。
3. 其他情况视为请求频率限制，采用 `Retry-After`。
4. 没有 `Retry-After` 且窗口状态未知时，取汇总或较早的窗口重置时间。
5. 以上都不可用时使用管理员配置的默认冷却（默认 5 秒），格式错误的响应头也走这一步。

- 错误脱敏与策略：最终错误先经平台分类，再应用[网关错误响应策略](gateway_error_policy.md)。上游错误正文、凭据、内部 project/region 与上游标识默认不返回客户端。
- 排查入口：按 request ID 关联 requested/upstream model、提供商 attempt、令牌刷新、代理/TLS 路由、限流恢复时间与结算记录。

<a id="anthropic_native_execution"></a>
## 平台执行边界

- 协议与转换归属：Anthropic 报文、Beta 常量与 thinking/tool 字节修复归 `protocol/anthropic`；跨协议转换与原生信封解封归 `protocol/convert` 与 `protocol/codec/*`；客户端 UA 解析归 `gateway/clientmeta`。
- 平台与凭据归属：`provider.anthropic.claude_cli_version`（进程初始化解析一次）、默认 Header、指纹常量、Beta 白名单与请求构造归 `upstream/anthropic`；Claude 令牌读写与刷新协调归 `provider`。启动覆盖更新默认 Header 与默认指纹 UA；指纹版本下限取请求时的 `CLIVersion()`，不低于下限的合法 `claude-cli` 版本保持原值。
- 在线版本默认值：管理员 `GET/PUT /api/v1/admin/client-version/claude` 配置固定版本和自动同步，复用 `claude_code_client_version`、`claude_code_client_version_synced`、`claude_code_version_auto_sync_enabled` 三键；同步值只读。固定值优先，其次不低于部署默认的同步值，再回退启动值。
- 自动同步：启动后与每小时读取官方稳定发布，latest 失败或不适用时检查最近 30 条；过滤草稿、预发布和非法版本，只向前推进。存储读失败不写入，远端查询后在设置更新锁内重检开关/版本，写成功才发布不可变快照。启动临时读失败记录告警并保留部署默认值，不阻止应用启动；取消启动仍返回取消。关停取消并等待任务。
- 运行期隔离：版本更新不修改共享 Header map；默认 Header、探针和新建/修复默认指纹读取快照，Messages/count_tokens 最终 Header 与正文同步。版本同步任务本身只发布快照而不扫描改写缓存，低于当前 `CLIVersion()` 的缓存版本在请求读取时抬升。
- Bedrock 隔离：签名、区域与 AWS EventStream 隔离在 `upstream/bedrock`，与 `upstream/anthropic` 互不引用。
- 直通与标准恢复分离：API Key 直通路径与标准路径的恢复策略独立，API Key 直通不做 400 请求体降级，也不触发上游接受回调。
- 指纹存储兼容：Redis 的 `fingerprint:` 与 `masked_session:` 键格式、TTL、UA 升级与遮罩规则保持向后兼容。指纹初始化采用进程内按账号协调及 Redis 原子发布；缓存故障不当作缺失，刷新只更新同一 ClientID 的现存记录，详见[缓存可靠性](#pikeway_fingerprint_cache)。
- 流缓冲与重试窗口：流处理池化复用 64 KiB Scanner 缓冲，提取 usage 前归一化兼容 `cached_tokens` 别名；输出层分别记录 HTTP 提交与正文交付，仅发心跳时保留重试窗口（见[SSE 保活](../architecture/gateway_request_lifecycle.md#sse_keepalive)）。
- 关停排空：进程停止时等待在途同步尝试释放响应体，超时时不报告已排空。
- Thinking 协议族分类：模型按路由解析结果（含 `reference_model` 继承的编码规则与目标家族）分为官方严格校验（预过滤时 `thinking` 校验非空 `signature`、`redacted_thinking` 校验非空 `data`）、第三方原样回传与未知模型保守处理三支。
- OAuth 工具名还原：响应与 SSE 侧仅还原映射内的 `tool_use.name` 与结构化 `tool_reference.tool_name`。Chat/Responses 的流式和缓冲转换均在解码前执行；普通文本、分片工具参数、`thinking` 与 `signature` 保持原值，不做全局别名替换。
- Vertex 与执行回报：Vertex 交换使用 `upstream/vertex` 与 `upstream/internal/googleauth`，缓存协调见[Vertex 服务账号与对象流](gemini_upstream.md#vertex_service_account_execution)。
- 执行结果语义：单次执行独立上报已观测用量（含明确零值）、语义输出、终态与旧版 TTFT，结算资格由完成器按入口规则判断。

相关文档：[网关请求生命周期](../architecture/gateway_request_lifecycle.md)、[提供商调度与缓存一致性](../architecture/provider_scheduling_and_cache.md)、[提供商维护](../operations/provider_maintenance.md)。
