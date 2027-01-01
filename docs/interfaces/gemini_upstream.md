# Gemini 上游

本文记录 Gemini 平台的提供商类型、认证凭据、v1beta 原生与兼容协议转换、会话状态、SSE 生命周期、配额错误处理及 Vertex 规则。

动态模型清单见[统一模型目录](model_catalog_and_marketplace.md#model_catalog_resolution)，同协议族的 Antigravity 见[Antigravity 上游](antigravity_upstream.md)。

## 章节导航

- [提供商与认证](#提供商与认证)：OAuth 变体、官方与第三方 API Key、Vertex 凭据及限流差异。
- [协议分派](#gemini_protocol_dispatch)：v1beta 原生路由、跨协议转换、thinking 策略与创作台图片限制。
- [显式上下文缓存](#pikeway_explicit_cache)：`cachedContents` 接口、提供商绑定、存储费与失败处理。
- [Google Search 与函数混用](#gemini_mixed_tools)：配置各提供商的混合工具支持并排查工具互斥错误。
- [模型、会话与生图计费](#模型会话与生图计费)：模型链、schema 清理、工具签名缓存与图片计费。
- [配额、调度与错误处理](#配额调度与错误处理)：Tier、429 冷却、Antigravity 同组调度与错误脱敏。
- [SSE 生命周期](#gemini_stream_lifecycle)：帧规范化、多候选终态、保活与超时、用量尾帧及流内错误。
- [原生执行与提供商授权](#gemini_native_execution)：执行回报、授权生命周期与创作台复用边界。
- [Vertex 凭据与执行](#vertex_service_account_execution)：API Key/Express、JWT 交换、Redis 令牌缓存与协议复用。
- [Interactions 无状态子集](#gemini_interactions_review)：接受与拒绝的字段、存储与缓存决定、用量对应关系和未开放部分。

## 提供商与认证

Gemini 正式支持三类提供商（其余通用导入类型无正式转发实现，见[上游提供商能力矩阵](upstream_provider_matrix.md)）：

| 类型 | 认证与变体 | 关键约束 |
| --- | --- | --- |
| `oauth` | `code_assist`、`ai_studio` | `code_assist` 使用内置 Gemini CLI 客户端（`IDE_UNSPECIFIED`、`GeminiCLI` User-Agent）且须绑定有效 GCP project（拒绝纯数字 Project Number）；`ai_studio` 需管理员配置自定义 OAuth client，project 可选并按所选 tier 运行。个人与 Google One（AI Pro / AI Ultra）账号通过 [Antigravity](antigravity_upstream.md) 接入 |
| `apikey` | Base URL + API Key | `credentials.provider_type=third_party` 为兼容第三方（须用非 Google 官方域名）；缺失或 `official` 为 Google AI Studio 官方接入 |
| `service_account` | SA JSON 换取 Vertex token，或 `auth_mode=apikey` 的 Vertex API Key | API Key 不填 project 时使用 Express 全局端点；填写后走项目区域端点 |

协议与凭据规则：

- 原生协议集合：三类提供商均支持 `gemini_generate_content`，`apikey` 另支持 [`gemini_interactions`](#gemini_interactions_review)（见[统一协议能力](protocol_capabilities.md)）。
- 凭据与 project 解析：手动 project 优先级、历史凭据字段与按模型选择 location 在调用时从提供商记录解析；服务账号 JSON 校验与 project 提取只在 `upstream/vertex` 执行。提供商测试与在线转发共用该按需解析逻辑。
- Code Assist 项目发现顺序：
  - 优先调用 `loadCodeAssist`（携带可选 `cloudaicompanionProject` 与 `metadata.duetProject`）。
  - 未命中时调用 `onboardUser`（默认兜底 `legacy-tier`，长任务经 `GET /v1internal/{name}` 轮询），仍缺失时回退查询 Cloud Resource Manager ACTIVE 项目。
- 免重登补填：遇缺 `project_id`、`SERVICE_DISABLED` 或 `VALIDATION_REQUIRED` 时，按 `session_id + state + sha256(code)` 在会话 TTL 内缓存令牌供补填或验证后重试。
- 致命拒绝：`UNSUPPORTED_CLIENT` 与 `TOS_VIOLATION` 立即销毁会话并返回诊断。
- 第三方 API Key 配额边界：无 Google 等级、不写 `tier_id`，不参与按洛杉矶日界计算的本地 RPD/RPM 预检与用量窗口；收到 `429` 时按 `Retry-After` 冷却，没有时走通用冷却，不按 Google 日配额重置解析。
- 官方和第三方凭据均由外层网关管理普通重试与换号。Vertex 换令牌等准备失败遵循[网关错误响应策略](gateway_error_policy.md#处理位置)，原生和转换入口都不会向客户端写入内部错误。一次交换只允许已确认的签名修复重放。GCP 项目配置错误的换号仅适用官方账号。
- 非 Google 账户差异：OpenCode 等非 Google 提供商仅复用 Gemini 报文处理，不走 Google 项目换号、`countTokens` 估算兜底与本地重试；健康状态用共享错误策略与 Retry-After，同提供商重试最多等 8 秒（普通重试受外层预算限制，签名修复单独有界执行）。
- OAuth 刷新：刷新支持重试并兼容历史 client 元数据；token provider 在过期前提前刷新，并通过并发锁避免同一提供商重复刷新。

<a id="gemini_protocol_dispatch"></a>
## 协议分派

<a id="pikeway_explicit_cache"></a>
### 显式上下文缓存

`/v1beta/cachedContents` 支持创建、列举、查询、改有效期和删除，请求格式与 Google 一致。分组须允许 Gemini GenerateContent 协议；组合 Key 返回 `400 COMPOSITE_KEY_ENDPOINT_UNSUPPORTED`。

| 事项 | 规则 |
| --- | --- |
| 可用提供商 | 官方地址的 AI Studio API Key 和 Vertex 服务账号。OAuth、Vertex API Key 和第三方中继不参与，中继可能把后续请求发到没有该缓存的账号 |
| 名称 | 客户端只看到网关生成的名称，看不到 Google 的名称和提供商 |
| 归属 | 只有创建它的 Key 在同一分组里能使用。其他名称一律返回 `403`，包括直接在 Google 创建的缓存 |
| 内容中的资源 | 文件地址和文件检索库按[上游资源归属](../architecture/gateway_request_lifecycle.md#upstream_resource_ownership)核对，不可用时返回 `400` |
| 有效期 | 不填为 1 小时，最长 24 小时。修改时从当前时间起算，`updateMask` 只接受 `ttl` 和 `expireTime` |
| 使用 | 生成和计数请求的 `cachedContent` 会换成 Google 的名称，只发往持有缓存的提供商。该提供商失败时不换号；模型与缓存不一致返回 `400` |

计费：

- 创建时收输入费和整个有效期的存储费。存储单价按上游型号取：Pro 每百万 token 每小时 4.5 美元，Flash 和 Flash-Lite 为 1 美元，其他型号拒绝创建。存储费计入缓存写入费用，同样乘分组和用户倍率。
- Google 写入后才返回 token 数，所以先创建再核对金额。余额、订阅、Key 额度或单次上限不够时，网关立即删除缓存，只收已发生的输入费。这项核对不受请求费用预估开关影响。
- 延长只收增加的时长，按次计价的型号也不多收一次。提前删除和缩短不退费。

创建遇到 `401`、`403`、`429` 或 5xx 时换提供商，最多试三个。连接中断时结果不明，不换号。同一缓存的修改依次进行，冲突返回 `409`；修改结果不明时，两分钟内不接受新的修改，也不收费。

提供商停用或移出分组后，缓存无法使用，修改返回 `503`，删除只清除本地记录。实现见 `gateway/contextcache`，绑定保存在 `gemini_context_caches` 表。

<a id="pikeway_imported_chat_history"></a>
### AI Studio Chat 导入历史

官方 HTTPS `generativelanguage.googleapis.com` 的 `/openai/chat/completions` 请求，assistant function call 缺少 `extra_content.google.thought_signature` 时补 Google 文档提供的导入历史占位符；它处理上下文连续性，不代替 API Key，也不改变认证或重试策略。

已有签名（包括显式空值）与调用 ID 原样保留，不从其他后端的调用 ID 提取签名；其他主机、端口、协议或原生 Gemini 路径不改写。应优先保存完整原始签名；[官方文档](https://docs.cloud.google.cn/gemini/platform/models/capabilities/thinking/thought-signatures?hl=en)指出兼容占位符可能降低效果。

### 路由与转换入口

- 原生路由与目录：Gemini SDK/CLI 使用 `/v1beta/models`、`/v1beta/models/{model}` 与 `{model}:{action}`，按 Google 规范处理。前两个 GET 资源由分组可请求目录过滤生成（仅保留 Gemini 协议模型并补本地元数据），不向上游拉取目录。
- 原生入口协议门禁：POST 动作（`generateContent`、`streamGenerateContent`、`countTokens`）受分组 `gemini_generate_content` 控制，GET 目录不受影响（见[统一协议能力](protocol_capabilities.md#group_protocol_routes)）。
- 权限与原生重放：强制平台路径与复合 Key 分别校验分组权限和模型范围；候选走原生 `gemini_generate_content` 时出站前解封或剥离历史 `trc1:` 信封。
- 出站跨协议转换：目标为 Responses、Chat、Messages 或 Qoder 时从 URL 注入客户端模型与流式模式并走合并转换通道，未提交错误返回 Google JSON，已提交流返回 data-only Google SSE 错误。
- 跨协议 `:countTokens`：若请求体含 `generateContentRequest` 或 `generate_content_request` 外壳则先解包并剔除内嵌 `model`，统一返回 `{"totalTokens": N}` 且不产生计费结算记录：

| 目标上游 | `:countTokens` 处理方式 |
| --- | --- |
| Anthropic（非 Bedrock）、官方 OpenAI 地址 | 调用对应上游计数接口（OpenAI OAuth 缺少计数权限时回退本地估算） |
| 自定义 `base_url` OpenAI 中转、OpenCode、Grok、Kimi、Zhipu、DeepSeek、MiniMax、Ollama Cloud、Command Code、Cline | 执行本地估算 |
| Bedrock、Qoder | 返回 Google `404 NOT_FOUND` |

- 入站兼容转换：Messages、Responses 与 Chat（含带顶层 `input` 的 Cursor 请求）统一经 `protocol/convert` 单跳编码为 Gemini 请求并由合并读取器转回原协议；`/v1/messages/count_tokens` 清空重放方案与占位签名后包装为 `countTokens` 请求。
- 跨协议 billing 首行清理：转直连 Gemini 时 `stripClientMarkers` 去除系统与前导 developer 文本块首的 `x-anthropic-billing-header: ` 首行（仅行首且冒号后带空格），保留后续任务正文与原坐标并记 `client_marker_dropped`；用户正文、工具描述、前导空白、无空格冒号及非首行引用保持原样，直连 Gemini 不做 Claude/Codex 身份改写。
- Responses 转换细节：支持非流式与 SSE，保留模型、reasoning、工具调用、usage、结束原因与首 Token 指标；仅发心跳失败可换号，产出非心跳协议数据后按 SSE 协议报错结束，不换号也不追加普通 JSON。
- 传输与重试边界：API Key、OAuth 与 Vertex Service Account 在认证头、base URL、project/location 与错误结构上的差异在转换后保持保留。每次 failover 重选提供商并重建载荷；真实协议输出关闭重试窗口，排队与空闲心跳不关闭。
- Antigravity 隔离：`/antigravity/v1beta/*` 强制选择 Antigravity 提供商，见[Antigravity 上游](antigravity_upstream.md)。
- 协议模块归属：通用报文归 `protocol/gemini`，Google 错误归 `protocol/google`，跨协议转换归 `protocol/convert` 与 `protocol/codec/generatecontent`（按方言区分标准透传、Gemini 与 Antigravity 的 schema、工具配对、签名与预算规则）。
- 平台模块归属：Code Assist 激活诊断归 `upstream/gemini/codeassist`，HTTP 交换与重试归 `upstream/gemini`，上游错误适配归 `gateway/httpapi/exchange`，共享 JSON 和 SSE 交付归 `gateway/httpapi`。

<a id="gemini_mixed_tools"></a>
### Google Search 与函数混用

Gemini 提供商的「允许 Google Search 与其他工具混用」保存在 `extra.gemini_mixed_tools_enabled`。适用于 API Key、OAuth 和 Vertex 服务账号。省略时默认开启，仅接受布尔值，其他平台不能写入。

- 管理端创建、编辑和全选 Gemini 的批量编辑均可设置。编辑省略该键时保留锁内最新值，重新开启需显式写入 `true`。配置随提供商复制、导出导入及调度快照传递，无需迁移。
- 关闭时，跨协议转换优先保留函数，单独声明的 Google Search 仍可用。第三方端点提示搜索必须独占时，关闭对应提供商的开关。开启时第三方按设置执行，不根据别名推断模型能力。
- 官方账号在开关开启时仍按映射后的上游型号判断。Gemini 2.5 及更早的已知系列限制为单独搜索，Gemini 3、4 与未知型号遵循开关。模型识别兼容 `models/` 和 Vertex 资源路径。
- 每次换号独立解析，签名恢复和计数复用同一约束。该开关不修改 Gemini 原生请求、Antigravity 或 OpenCode。选择器、缓存搜索和损失规则见[搜索工具转换](../architecture/protocol_conversion.md#google_search_adaptation)。

### Thinking 与采样控制

- 预算与档位互斥：Messages、Chat、Responses 转换先按最终服务与模型解析能力再发 thinking 控制；Gemini 2.5 预算型用 `thinkingBudget`，档位型用 `thinkingLevel`，两者互斥。
- 客户端意图保留：关闭、effort 与预算取自转换前请求，显式零预算予以保留。原生 GenerateContent 对 `generationConfig`/`generation_config` 和 `topP`/`top_p` 执行同一采样规则。
- 能力判定：`reasoning=true` 与可调选项分开判断；选项缺失时继续转发客户端控制，空集合表示无可配置控制。参数与管理员覆盖见[统一模型属性](model_catalog_and_marketplace.md#model_attributes)。

### 创作台图片请求

- 创作台 Gemini 图片统一使用 `generateContent` 的 `inlineData`，不使用 File API。
- 自定义 base URL 校验失败时直接失败，不回退到 Google 官方地址。
- 本地按 base64 编码后的 JSON 总大小估算，上限 20 MiB，超出在提交前返回输入过大错误。

## 模型、会话与生图计费

- 原生 Gemini 与 Antigravity 按入口识别的[生图意图](protocol_capabilities.md#group_protocol_routes)复核目标型号，计数动作跳过生图资格判定。计费尺寸读取兼容 `imageSize` 和 `image_size`，不展开对话中的图片数据。

- 模型链与目录：可请求模型由分组与实际可调度提供商能力决定（不含默认常量或无提供商支持的目标）。模型名依次经 Key 重定向、分组映射与提供商映射，Vertex 或 AI Studio 上游标识可与计费模型不同。
- 通用目录与白名单：通用候选来自[统一模型目录](model_catalog_and_marketplace.md#model_catalog_resolution)；白名单为空允许任意型号（格式、认证与协议仍各自检查），默认测试型号用于探测。
- Schema 清理：兼容层维护 thinking、工具 schema、图片、usage、终态与 thought signature。工具 schema 只保留 Gemini 文档列出的字段，`const` 转为单值 `enum`，元组转为单一 `items`，其他约束写入描述；INTEGER `exclusiveMinimum` 转为加 1 的 `minimum`（保留更严下界），无法等价转换的独占下界直接删除。
- 会话连续性：跨轮次依赖 signature、session 或缓存连续性时优先粘性复用原提供商；换号时重评续接，不把另一提供商内部状态当作通用上下文。
- 推理连续性信封：带签名思考部件（含带签名文本尾随空思考块）封装为 `trc1:gemini`，无签名摘要封装为 `trc1:plain`，Chat 输出 `reasoning_content`（见[推理连续性](../architecture/protocol_conversion.md#reasoning_continuity)）。
- 信封回传解封：历史回传时解封同方案（含 Antigravity `gemini-*`）签名，省略异源信封、裸令牌与无签名思考。
- 调用关联缓存：按「API Key + 提供商 + 映射后上游模型」隔离作用域缓存客户端调用 ID 与原始 Gemini ID、方案及调用签名（1 小时 TTL、`16384` 条与 `32 MiB` 上限，已观测无签名调用记空令牌）。
- 调用重放与签名重试：同方案命中非空上游 ID 时共用原 ID 并回填签名（无上游 ID 则省略客户端自造 ID 并按序提交结果）；每步首调用在已知无签名或未命中时补占位签名，后续已知无签名并行调用保持无签名。遇签名 `400` 时清空方案并跳过关联缓存在同号重试一次，重新封装新令牌。
- 生图计费：原生和 Claude 兼容生图按上游实际返回的 `inlineData`/`inline_data` 与 `fileData`/`file_data` 图片 part 数计费（自定义别名同效）。流式取单个 payload 观测到的最大张数，避免累积 SSE 重复计费；仅在未观测到图片时回退按请求或映射后模型名判断是否生图模型。
- 搜索计费：Gemini 3 及以上型号的原生响应按去重后的 `webSearchQueries` 计数。只有分组设置了大于零的 `search_price_per_1k` 才收费，不使用目录默认价。
- 用量字段：同时接受 `usageMetadata` 和部分中转返回的 `usage_metadata` 下划线写法，两者同时存在时以前者为准。

<a id="gemini_interactions_review"></a>
## Interactions 无状态子集

`POST /v1beta/interactions` 只接受无状态的文本、图片和函数工具请求，支持普通 JSON 与 SSE。分组协议 `gemini_interactions` 默认不开放；提供商须为 Gemini `apikey` 类型，并在原生协议中勾选该项。

没有保存原生协议集合的旧提供商视为支持全部原生项，包含此项；保存过明确集合的不会自动加上。该协议不与其他协议互转：步骤和签名在其他协议中没有完整对应物，没有可用提供商时返回错误，不改走 GenerateContent。

### 存储

官方默认保存请求和响应。网关对每个请求都发送 `store:false`：客户端省略、传 `null` 或 `false` 时按不存储处理，明确传 `true` 时返回 400。

省略时强制关闭而不是拒绝，因为官方示例通常不写 `store`。响应内容不变，客户端应自行保存并回传 `steps`，包括 `thought` 签名和函数调用。

### 接受与拒绝

| 字段 | 接受 |
| --- | --- |
| `input` | 字符串、内容块、内容块数组，或由 `user_input`、`system_input`、`model_output`、`thought`、`function_call`、`function_result` 组成的步骤。内容块为文本，或在 `data` 中内嵌的图片；图片只能放在用户输入、模型输出和思考摘要中 |
| `system_instruction`、`tools` | 文本指令；`type=function` 的工具 |
| `generation_config` | `temperature`、`top_p`、`seed`、`stop_sequences`、`max_output_tokens`、`tool_choice`、`thinking_level`、`thinking_summaries`、`stream_function_call_arguments`；`image_config` 的 `task`（`svg_layering`、`upscale`）、`aspect_ratio`、`image_size` |
| `response_format` | 一个 `text` 格式、一个 `image` 格式，或两者各一个的数组。`text` 的 MIME 为 `text/plain` 或 `application/json`，可带 schema；`image` 为 PNG 或 JPEG，可带 `aspect_ratio`、`image_size`、`background` |
| 其他 | `model`、`stream`、`prompt_cache_key`、`safety_settings`；`store:false`、`background:false`、`cache_control` 关闭、`service_tier:standard` |

其余字段一律返回 400 并指明字段，未知字段也不会被忽略。检查在审核、选号和计费之前完成，不请求上游，不换号，也不影响提供商健康。

| 拒绝内容 | 原因 |
| --- | --- |
| `store:true`、`background:true`、`previous_interaction_id` | 需要持久化的资源归属和后台结算 |
| 智能体、Webhook、环境等有状态字段 | 同上 |
| 搜索、地图、代码执行、URL、文件搜索、MCP、计算机操作等服务端工具 | 按次另行收费，或产生无法对应现有价格的 `total_tool_use_tokens` |
| 图片 `uri` | 可能指向其他客户上传的文件，网关无法确认归属 |
| 音频、视频、文档内容，以及音视频输出 | 分模态价格没有贯通 |
| `response_format` 与 `image_config` 的 `image_size` 不一致 | 尺寸决定价格 |
| `flex`、`priority` 服务档位 | 官方价格与标准档不同 |
| 开启显式缓存 | 见下文缓存写入 |

`GET`、`DELETE /v1beta/interactions/{id}` 与 `POST /v1beta/interactions/{id}/cancel` 返回 404，因为网关不保存任何交互。

候选模型只限文本和图片输出。目录给出输出模态时按目录判断，未知时拒绝名称含 `tts`、`audio`、`live`、`omni` 等媒体标识的模型。明确要求图片时，模型须声明支持图片输出，并占用图片并发名额。Code Assist、AI Studio OAuth 和 Vertex 提供商不参与该协议。

### 计费

使用已有的 token 价格和按张价格，没有新增计费规则。`total_input_tokens` 包含缓存部分，`total_output_tokens` 不含思考。

| 上游用量 | 计费项 |
| --- | --- |
| `total_input_tokens` 减 `total_cached_tokens` | 输入 |
| `total_cached_tokens` | 缓存读取 |
| `total_output_tokens` 加 `total_thought_tokens` | 输出；思考部分另记为推理 token |
| `output_tokens_by_modality` 中的 `image` | 图片输出 |

- 流式用量是累计值，以最后一次为准。流在 `interaction.completed` 之前中断时，按已收到的用量结算，并向客户端发送错误事件。
- 图片张数只在按张计价时影响金额。同一步骤中的 SVG 和位图分别计数，取较大值，因此 SVG 与它的预览算一张，分层按位图层数算。思考中的草稿图不计。GenerateContent 入口按候选使用相同规则。
- 官方没有给出 SVG 与预览的关联字段。同一步骤中互不相关的 SVG 和位图会少计，不会多收。
- 负数用量视为无效响应，不会变成较小的账单。
- 缓存写入：Gemini 4 自 2027-01-12 起按输入价的 1.25 倍收取缓存写入费，但用量中没有写入 token。网关因此固定发送 `cache_control:{"mode":"off"}`，避免无法计入的费用。
- GenerateContent 入口不关闭缓存写入，写入费按[估算规则](../domains/routing_and_billing.md#gemini_cache_write)计入。

### 流程与错误

- 审核、提示词替换、推理档位策略、会话识别、复合 Key、选号、换号与用量记录和其他文本入口共用同一套流程。入站和上游端点都记为 `/v1beta/interactions`。
- 错误格式为 `{"error":{"code":"invalid_request","message":"…"}}`，`code` 是字符串，与其他 `/v1beta` 路由的 Google RPC 格式不同。流开始后以 `event: error` 结束。
- 含图片的步骤和流式增量原样交给客户端，保持与文本的先后顺序。客户端须把它们随历史一起带回。
- 首个可见内容之前的失败可以换号，之后不再换号。未知的响应步骤原样交给客户端，但客户端下次带回时会被拒绝。

### 依据

以下为 2026-12-31 与 2027-01-01 查阅的官方文档。没有使用真实付费账号验证，本地测试只使用模拟上游。

- [总览](https://aistudio.google.com/docs/interactions-overview)、[创建接口](https://aistudio.google.com/api-reference/interactions-api/create-interaction)与[流式事件](https://aistudio.google.com/docs/streaming)：字段、事件顺序和用量结构。
- [迁移说明](https://aistudio.google.com/docs/migrate-to-interactions)与[文本生成](https://aistudio.google.com/docs/text-generation#stateless-conversations)：默认存储，以及 `store=false` 下回传步骤的方式。
- [图片生成](https://aistudio.google.com/docs/image-generation)：图片格式、分层、预览，以及思考草稿图不收费。
- [错误](https://aistudio.google.com/docs/api-errors)、[函数调用](https://aistudio.google.com/docs/function-calling)与[思考签名](https://aistudio.google.com/docs/thought-signatures)。
- [定价](https://aistudio.google.com/docs/pricing)与[缓存](https://aistudio.google.com/docs/caching#gemini-4-caching-pricing-changes)：思考按输出计价，SVG 与图片使用相同的图片输出单价，以及缓存写入费的生效日期。

### 尚未开放的部分

| 部分 | 开放前需要的证据 |
| --- | --- |
| 服务端工具与媒体 | 工具提示 token、搜索与地图次数、分模态和服务档位的价格，须贯通预占、结算、日志和去重 |
| 有状态资源 | 把上游 ID 绑定到付款人、团队、Key、分组和上游凭据，覆盖凭据轮换、删除和恢复 |
| 后台执行 | 任务状态机、读取与取消入口，以及幂等的完成结算 |
| Vertex | 当前资料指向 `/v1beta1/projects/{project}/locations/{location}/interactions`，见 [Cloud 说明](https://docs.cloud.google.com/gemini/platform/models/capabilities/interactions?hl=en)，须单独核对契约 |

## 配额、调度与错误处理

- 配额与限流：Gemini tier、上游配额与按模型 reset 信息作为资格与容量信号。普通提供商遇 `429` 更新提供商或模型 `rate_limited_until`，恢复前被调度排除；公共池提供商的 `429` 走请求级同提供商重试或换号，不写默认本地限流（管理员自定义错误策略优先）。实时配额查询失败时剩余额度显示为未知。
- 跨平台同组：Antigravity 可与 Gemini 提供商同组调度，遵循相同的分组、模型、endpoint、额度、并发和凭据约束；普通 Gemini 请求按 Gemini 协议处理且计费归属不变，Antigravity 专用路由只选 Antigravity。
- 错误分类：OAuth 刷新、Service Account 换令牌、project/tier 发现与上游请求错误分别记录。`401`/`403` 区分凭据、project/region、API 未启用与策略拒绝；`429` 解析 `RetryInfo` 与正文中的等待时间并更新限流；网络与 `5xx` 仅在响应输出前换号。
- Vertex 限流：共享容量不足的 `429` 不冷却提供商，只在请求内退避重试或换号；没有重置时间的自身限流冷却 1 分钟，不等到 AI Studio 的日配额重置。引用不存在的 `cachedContents` 返回的 `403` 属于请求错误，不影响提供商。
- 错误状态：跨协议错误使用[终态错误映射](gateway_error_policy.md#terminal_error_mapping)，同时适用于 Messages 计数与生图。
- 响应格式与脱敏：v1beta 入口（含原生与出站跨协议转换）返回 Google 格式错误，Anthropic/OpenAI 入口返回对应客户端格式，并可应用[网关错误响应策略](gateway_error_policy.md)；project、service account JSON、token、API key 与上游内部响应默认不透传。原生错误只返回 `code`、`status` 和遮盖了项目、邮箱与链接的 `message`，不含 `details`。
- 排查入口：依次核对 OAuth 变体、project/location/tier、最终模型、thought/session 状态、配额 reset 时间与 attempt 链。

<a id="gemini_stream_lifecycle"></a>
## SSE 生命周期

Gemini REST、OAuth、Vertex 与 Antigravity 的原生 Gemini 输出，以及 Messages、Chat、Responses 的流式转换和非流式 SSE 汇总共用统一 SSE 读取器；普通 JSON 上游不经过此读取器。

### 帧读取与保活

- 帧规范化：按完整事件处理 LF、CRLF 与多行 `data:`，允许末尾缺少空行但 JSON 完整的最后一帧。`MaxLineSize` 限制完整帧字节（含忽略的注释与元数据）。无效 JSON、超限帧、空流和缺失终态的 EOF 均返回失败。
- 原生输出净化：原生输出只发单行 `data: <JSON>\n\n`，解包后保留未知 JSON 字段；不向 Google SDK 转发 `event`、`id`、`retry` 或上游心跳。
- 空事件与心跳：中央及排队保活发送 `\n\n`，计入心跳字节但不建立业务输出、TTFT 或重试提交。第三方上游仅含空 `candidates` 的占位帧也按空事件消费，不建立首事件时间；带其他实际元数据的帧保留。

### 候选终态与超时

- 多候选终态：按最终请求 `candidateCount`（默认 1）跟踪各候选索引，单个候选完成不提前结束其他候选；全部预期候选完成或出现明确 `promptFeedback.blockReason` 时建立终态。
- 完成信号与空流判定：有效内容之后的 `[DONE]` 视为兼容完成信号但不下发；仅含用量、心跳或 DONE 判为空流。工具调用、安全阻止与 `MAX_TOKENS` 保留原语义。转换入口在没有可见输出时，把 `MALFORMED_FUNCTION_CALL` 等无效调用终态按空流处理，可以重试或换号；`promptFeedback.blockReason` 转为目标协议的安全终态。
- 空闲超时：等待响应头由传输层超时控制；收到响应头后，`stream_data_interval_timeout` 限制相邻上游字节间隔（默认 180 秒，`0` 禁用），上游心跳刷新该时钟，本地下游心跳不刷新。
- 用量尾帧与收尾：有效终态后停止下游心跳，继续收用量尾帧至 EOF、DONE 或固定 5 秒上限。尾部中断或超时记 `gemini.stream_tail_incomplete` 并保留已完成结果与已有用量，明确上游业务错误仍返回失败。结束时关闭响应体并等待读协程退出。

### 流内错误、汇总与用量

- 流内错误：HTTP 200 内的 Google error 在转换前识别，不吞错也不补成成功。本地读超时、截断与格式故障按 `502` 进既有策略；明确上游错误保留状态与安全消息。
- 错误交付格式：未提交 HTTP 时发 JSON 错误；已提交原生 SSE 时发 data-only Google error（含 `code`、`message`、`status`）；转换入口发各自流式错误且只发一次。读取失败保留已观测部分结果，结算资格按原入口规则判定。
- 非流式 SSE 汇总：各候选独立累积内容与终态，互不覆盖；相邻文本仅在其他元数据完全一致时合并，以保留不同 thought signature。稀疏用量尾帧只更新出现且非 `null` 字段，保留显式零值，不抹除已有输入或缓存计数。
- 工具调用分片与补签：流式转换按 Gemini 调用 ID 区分工具调用，已结束调用收到补发签名时更新原记录；缺少 ID 时同帧逐个输出，并在上游整批重发时跳过重复前缀。流式与非流式共用参数拼接规则（非流式按 ID 合并）。回传历史时，每步首个无签名调用补兼容标记，后续已知无签名并行调用保持原样。
- 缓存用量口径：流式与非流式均返回上游缓存读取数；Messages 普通输入扣除缓存，OpenAI 协议总输入包含缓存；客户端用量与后台记录共享同一快照（见[客户端用量与缓存](protocol_capabilities.md#client_usage_cache)）。

<a id="gemini_native_execution"></a>
## 原生执行与提供商授权

- 执行边界：单次交换、协议输出与关闭响应体归 `upstream/gemini`。原生转发与跨协议合并入口（Code Assist 非流式经缓冲读取器折叠 SSE）分开处理输入净化，不修改提供商持久化数据；转换流仅暂存非语义前导帧，各入口保持独立断开处理。
- 结果上报：单次执行分别返回已观测 usage（含明确零值）、语义输出、旧版 TTFT、内联图片张数与失败分类；`countTokens` 本地估算单独携带，不计入实际 usage 与资金记录；图片回退判断与结算条件由调用方处理。
- 授权编排：`code_assist` 与 `ai_studio` 两类 OAuth 编排、project/tier 发现、同会话免重登令牌缓存、token 回填与刷新资格归 `provider`；协议交换、长任务轮询与 Resource Manager 查询归 `upstream/gemini/codeassist`。
- 动态配置与排空：动态 OAuth 配置在调用时读取，缓存键与刷新 CAS 兼容；关停超时且有限重试未结束时不报告已排空。
- 创作台复用：创作台与 Images 转 Gemini 调用共用[图片 IR](../architecture/protocol_conversion.md#image_conversion)、GenerateContent 编码与原生请求认证，任务状态机、清理与资金由 `creative` 用例负责。Gemini 不依赖 Vertex 包，原生执行通过传入 URL 与认证参数复用同一协议输出。

<a id="vertex_service_account_execution"></a>
## Vertex 凭据与执行

- Gemini Vertex 在 `service_account` 类型内使用 `credentials.auth_mode=apikey` 和非空 `api_key`。缺省或 `service_account` 模式仍要求 SA JSON；Anthropic Vertex 仅允许 SA。创建、编辑及锁内合并均拒绝空 Key 和非法模式。
- API Key 无 `project_id` 时走 `https://aiplatform.googleapis.com/v1/publishers/google/models/{model}:{action}`，忽略区域且不回退读取历史 SA JSON；有 project 时沿用项目/区域端点与模型区域覆盖。
- API Key 经 `x-goog-api-key` 发送，不附 Bearer、不换 token、不访问令牌缓存。原生、Messages/Chat/Responses 转换、同步图片与连接测试共用该规则；流式添加 `alt=sse`，计数保留 `countTokens`。
- 管理响应仅返回 `has_api_key`，编辑页不回填 Key；留空省略字段并保留锁内最新 Key，显式空 Key 拒绝。API Key 模型同步未开放，需手动配置模型；不增加显式缓存或批量生图接口。
- 多区域端点：`us` 和 `eu` 使用 `aiplatform.<区域>.rep.googleapis.com`。多区域未提供的 Gemini 型号自动使用 `global`，按模型设置的 location 优先。Google 对多区域加价 10%，因此默认目录价乘以 1.1，管理员设置的价格不变。
- 模型同步与失效：模型同步按配置区域列出 Google 发布的 Gemini 型号。换令牌时 Google 返回服务账号不存在，提供商标记为错误并停止调度。Vertex 上的 Claude 不支持 `count_tokens`，返回 `404`。
- 职责边界：`upstream/vertex` 负责 project/location 端点、Claude 日期与 body 变体以及 Beta 过滤；历史凭据字段、手动 project 与按模型 location 覆盖归 `provider`。
- 签名隔离：`upstream/internal/googleauth` 仅接收整理好的密钥与代理执行 RSA JWT 签名，不读提供商、缓存或完整配置，私钥不出现在执行结果中。
- 令牌缓存与并发：访问令牌按 `vertex:service_account:` 身份摘要缓存于 Redis（带并发锁、TTL 与 5 分钟提前刷新），由 Claude 与 Gemini 共用。锁竞争者等待 200ms 后重读缓存；等待期间被取消立即返回取消错误，不回读也不发起交换；Redis 故障时降级处理。
- 协议复用：Claude 和 Gemini 单次执行通过调用方传入的 Vertex 参数复用各自协议输出链，平台间无交叉依赖，也不引入嵌套换号循环。

相关文档：[网关请求生命周期](../architecture/gateway_request_lifecycle.md)、[提供商调度与缓存一致性](../architecture/provider_scheduling_and_cache.md)、[提供商维护](../operations/provider_maintenance.md)。
