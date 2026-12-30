# 旧不适用项与源范围复查证据

本文件保留 2026-12-30 实施前的静态复查证据，不代表最终迁移状态或完整测试通过。最终逐 commit 结果以 [复查表](sub2api-recheck-20261230.tsv) 为准；实现过程中行号可能变化。合并提交的独立复查另列。

审查日期：2026-12-30。基准：本地 HEAD `1123a1cf27f048855ff07fc5d18f3b76712eb7b0`；已 fetch 的源 tip `bc026cca91877a4a5d252628797b412952cbc54d`。只读审查，未改源码、台账或 Git 引用，未启动子代理、commit、push、部署。详细报告仅写本文件。

已读 `AGENTS.md`、`.agents/skills/project-doc/SKILL.md`、`docs/index.md`、`docs/operations/development_workflow.md`，并按路由读取项目总览、架构/接口索引和相关协议、目录、用量、插件与错误策略文档。遵循 project-doc 的“当前代码与调用方优先”事实来源规则。

## 核心结论

1. 1,612 行没有遗漏原声明区间内的非合并提交；作者日期从 7 月开始不是范围错误。到新 tip 仅多两条 sponsors 更新。
2. 发现 **2 组明确遗漏的可迁移修复，涉及 4 个源提交**：`b3c101d3ec` 的独立 Select 修复，以及 #8579 的 `ebf0168085` / `88b7090a35` / `a1395eeaf2` 模型级 overload 冷却。
3. `6c140b8976` 不能以“旧 service 层已替换”整条排除：当前仍有完全相同主题的逐项 patch 与无条件 OAuth 全对象解码，至少两项性能行为尚未采用。没有跑基准，不把它报成已测量的性能回退。
4. 发现若干“行为已有、理由陈旧/过宽”的行，包括订阅兑换天数、模型 ID 复制、中性 Codex 指令、服务端 video_read 桥与客户端 video_read 的区别、混合组模型目录、动态 MCP 注册和多主题提交的独立安全依赖更新。
5. **合并提交是单独覆盖盲区**：原台账有意排除 merge。区间有 1,102 个 merge，其中 75 个 `git show --remerge-diff --name-only` 非空。非空只表示需人工复核的冲突解决，不等同于 75 个缺陷；不能据 1,612 行断言“所有源改动逐 commit 已解释”。

## 1. 精确的源范围

`git merge-base HEAD sub2api/main` 返回：

`ab99d56e9626e6cd731592dae8553c9758a0efa2`（2026-09-05，sync VERSION 0.2.1）。

`PIKEWAY.md:47-50` 明确记录原台账集合：

`git rev-list --no-merges ab99d56e9626e6cd731592dae8553c9758a0efa2..9440458c153348ee9e2d71c0092ce9a3903f3fc8`

集合核验结果：

| 项目 | 数量/结果 |
| --- | --- |
| TSV 数据行 | 1612 |
| 唯一 source SHA | 1612，无重复 |
| 全部 SHA 均为 fetched tip 祖先 | 是 |
| 原声明区间非 merge | 1612，与 TSV 集合相等 |
| 共同祖先至新 tip 全部提交 | 2716 |
| 共同祖先至新 tip 非 merge | 1614 |
| 共同祖先至新 tip merge | 1102 |
| TSV 中不属于上述非 merge 集合的项 | 0 |
| 新 tip 相对 TSV 的非 merge 缺项 | 2 |

新增两项均仅修改赞助展示：

- `920c2868da79c98f035e1a8868cab4f971726c4c`，2026-12-29：README 三语与 partner jpg。
- `bc026cca91877a4a5d252628797b412952cbc54d`，2026-12-30：README 三语与 partner svg。

建议两行登记为产品品牌/赞助资产不继承，并把审阅终点推进至 bc026cca91。没有发现该增量内遗漏的应用功能非 merge。

TSV 第一项 `89ba561a6f` 作者/提交日期为 2026-07-25，最后项 `b3c101d3ec` 为 2026-12-28；这只是后来被合入的侧分支日期。正确范围按 ancestry，不应改成 `--since=2026-09-05`，否则会漏掉晚合入的旧日期提交。

## 2. 明确需要补实现的行为

### F1：b3c101d3ec 的 Select 修复被 passthrough 理由遮掉（确认）

- 源：`b3c101d3ec0b6e1d5a95443ab151ae20d7193ac3`，#9764。
- 台账：`docs/pikeway/sub2api-ledger.tsv:1613`，not-needed，理由仅解释“本地 passthrough 仍应用映射”。
- `git show b3c101d3ec -- frontend/src/components/common/Select.vue frontend/src/components/admin/account/AccountTestModal.vue` 显示本提交还独立修复：creatable + auto 搜索在 <=5 项时无输入框；按 string value 搜索；创建行与已有选项 render key 冲突。
- 当前：`frontend/src/components/common/Select.vue:243-246` auto 仍只判断 `options.length > 5`，不考虑 creatable。默认值见同文件 204-205。
- 真实调用方：`frontend/src/views/admin/providers/testing/ProviderTestModal.vue:87-99` 传 `creatable`，未传 `searchable`；`loadAvailableModels:966-980` 清空加载失败的目录并声称仍可手动输入，但零项实际没有搜索框。0、1、5 项均触发，6 项才显示输入框。无需特定上游帐号即可判断。
- 验证：只读 Node VM 直接提取当前 isSearchable 函数体，以 options 长度 0/1/5/6 求值；分别 false/false/false/true；同时检查实际 modal 的 Select 属性，creatable=true，searchable 未设置。未写测试文件、未启动浏览器。
- 已有部分：render key 在 `Select.vue:84` 已区分 created/option，`Select.spec.ts:84-108` 有对应用例。不能重复移植该部分。
- 另一个独立点：`filterPanel.ts:104-111` 的 matchesOptionQuery 只看 label、description、brand、search_terms，Select 当前没有把自定义 valueKey 的 string value 纳入搜索。模型测试选择器 label-key=id 本身不受此子问题影响；有不同 label/value 的通用调用方才受影响。
- 建议：将此源 commit 改为 partly-ported/partial，明确本地映射设计保留、key 冲突已覆盖、搜索缺口待补；修复共享 Select 的 auto+creatable 资格并补短列表/空列表测试，可再给 modal 显式 searchable。按 value 搜索应读取 getOptionValue，不把 valueKey 写死。

### F2：#8579“本地无 model scope”事实已过时，OpenAI overload 仍跳过显式模型冷却（确认）

源提交：

- `ebf01680858d884ea74b77a3cdbeb5ea4164c3ad`：容量不足时显式 scope=model 规则先于默认请求内重试，命中后不再重试该模型；
- `88b7090a35badc3cd3ab616d5ac2dc6783627b3e`：匹配及持久化原因只取错误字段，排除响应 output/metadata；
- `a1395eeaf2`：限定 OpenAI 行为，保持其他平台处理边界。

台账第 937、939、944 行均以“Cooldown rules here have no model scope”排除。

当前已支持模型 scope 的证据：

- `backend/internal/provider/record_temp_unschedulable.go:12-31` 定义 model/provider scope；
- `backend/internal/provider/health_rules.go:236-252` 解析模型级作用域；348-395 在 model 分支写 SetModelRateLimit；
- `frontend/src/components/provider/TempUnschedRulesEditor.vue:63-68,112-135` 管理端已经显示 model/provider 选项；
- 此能力出自本地 `22bd4989a43ba274ed7bb366181b8e7badbaf792`（2026-12-29）。

遗漏调用链：

- `backend/internal/provider/provider/openai_response_health.go:125-130` 对 platform=openai 且 IsOpenAIRequestScopedCapacityShed 的响应直接返回 ErrorPolicyNone，先于 218-226 的临时规则；因此 HTTP 503 overload 即使有显式 model 规则也完全不会到达规则匹配。
- HTTP 到该入口：`gateway/httpapi/exchange/openai_response_errors.go:596`；WS/HTTP bridge：`gateway/ws/httpapi/openai_ws_forwarder_support.go:224,260`、`openai_ws_http_bridge.go:935,1409`。
- SSE `gateway/httpapi/exchange/openai_response_stream_errors.go:400-460` 把一般 503 送 applyStreamTempRules，已有 error-only 提取；其他内置分支仍转通用 Apply。需要统一语义，避免 HTTP/SSE/WS 对同一 overload 处理不同。
- `gateway/provider/health/openai_failure_policy.go:151-157` 默认把 capacity 标成可同号重试；现有 238-241 已能在 health 给 shouldDisable 时停止同号重试，所以主要缺口在 health 的过早返回。

行为影响：管理员明确要求某个上游模型在 overload 后冷却，HTTP/WS 仍继续按容量故障策略重试并允许后续请求再选它。这里不应据此把整个 provider 停掉。

建议：在 OpenAI capacity 的提前返回前，仅评估显式 scope=model 且有实际 canonical model 的规则；命中后返回阻止同号重用的决定，仅写该模型冷却；未命中保持请求级容量恢复。匹配及存储 reason 使用结构化 error 字段，不能拿 output/instructions/metadata 做关键词。保留其他平台边界。覆盖 HTTP、SSE、WS、非 OpenAI、规则禁用、无模型、模型规则不命中及持久化失败不扩大到整号的情况。

这三行应从 not-applicable 改成待迁移/partly-covered，逐条说明当前已覆盖的 error-only SSE 与 retry veto 子部分。本审查未运行 Go 回归，结论是静态调用链确认，不宣称运行测试通过。

## 3. 可迁移的性能子项，不能整 commit 排除

### F3：6c140b8976 的批量 JSON patch / orphan cleanup 预检（实现差异确认，收益未测）

- 源：`6c140b89762d3a985c1ccbe214d653d019589598`，#8518；台账 911 行 not-applicable：“Tunes the old service layer, which was replaced here”。
- 原提交含 request-body budget、解析结果复用、batch patches、orphan outputs 无操作预检等独立内容，不能以旧文件路径消失视为所有行为无效。
- 当前仍有相同抽象：`gateway/requeststate/openai_view.go:237-255` 在 patch 列表上逐次调用 sjson.SetBytes/DeleteBytes；多次编辑一个大请求仍可能多次构造完整输出。
- `gateway/provider/responses/transform.go:128-147` 的 ensureReqBody 解码完整文档；545-559 只要 profile.OAuth 就调用，未先判断 input 是否有需要处理的输出项。普通消息也会走全量解码，含大图/长历史时尤其值得评估。
- 原 source 新增 openaiResponsesInputMayNeedOrphanCleanup，确保仅能证明无操作时跳过；不确定、转义、重复字段等继续原清理，不能使用简单 substring 代替。
- 本地已有解析复用：`gateway/requeststate/body.go:817-832,846-851`，所以该子项不能再次当作缺失；但本地 clone 是复制可变 scalar，源的 immutable parse snapshot 恢复不完全相同。未完成完整调用影响分析，不另报 correctness bug。
- 建议将源行改 partial：解析复用已有；预算设施未采用；批量 patch/无操作预检尚未实现。按本库 wirejson 严格校验和 immutable body 约定重做，不必直接引入源使用的新依赖或 unsafe。需要 4KiB/1MiB/8MiB、多 patch、纯消息/工具结果的分配基准，保护 number precision、未知字段和有序补丁语义。
- `957a83f32e` 的预算归还依赖本地没有的预算设施，其 map fallback 与 attempt ownership 不能仅凭原注释判断，建议和新实现一起评估，不宣称当前已遗漏预算 bug。

## 4. 已覆盖/明确设计差异，但台账理由需要更准确

| 源 commit | 现状证据与建议 |
| --- | --- |
| b9d0728687 #6912 | 页面已有天数输入 `RedeemView.vue:343-355`，1276-1280 校验非零整数且 abs<=36500；后端 `billing/httpapi/admin_redeem_handler.go:124,172` 同范围；本地 `2e20527bcb` 实现正负天数。改 have，并说明本地支持负天数，不用“无输入”理由。 |
| cfd2fc779b #7308 | `gateway/modeldisplay/httpapi/models_codex.go:51-53,96-100,118,141-146` 确实发送 instructions_template，并对非 OpenAI/混合目标使用 NeutralCodingInstructions；测试 `models_codex_test.go:112-117` 覆盖。改为中性跨厂商模板已实现，不能再说“不发模板”。仅核对诚实元数据，不建议身份伪装/来源隐匿改写。 |
| f2386f9b2d #8976 | 不是“表格不同所以无需复制功能”：`ModelMarketplaceView.vue:322` 用 ModelIdLabel；`components/common/ModelIdLabel.vue:13` 复制真实 modelId；`ModelMarketplaceView.spec.ts:627-636` 覆盖。应 have。 |
| 9e72149cbe #9516 | 当前有客户端 execution=client 的 video_read/回放，`provider/modelrules/resolution.go:510-546`、`protocol/codec/responses/testdata/.../astra_replay.json`、属性编辑器测试；源改动针对服务端 MP4 暂存与抽帧桥接，当前文档 `openai_upstream.md:138,147` 明确不支持该桥。not-applicable 可保留，但应精确写“无服务端 bridge/store”，不能泛称无 video_read。 |
| 1888de135d、13fcfc0f3b、7349750c01、aee71b85b9、f52293d3e5 | Composite 路由实体的确没有，但本地混合组、分组映射、Key 别名仍存在。`model_catalog_and_marketplace.md:27-46` 与 RequestableResolver 共用资格；响应模型恢复是公共契约，`gateway/provider/generatecontent/gemini_converted.go:330` 等传 ResponseModel，modeltrace 负责公开身份。建议说明各子行为已由统一路由/响应层覆盖，不把“无 composite”当独立功能不可迁移的充分理由。复杂路径本次未逐矩阵重跑。 |
| 575dd9bc2b #8389 | 本地确有 DCR：`identity/provider/mcp_oauth_clients.go:258-315`，注册仍 PutClient；源码没有源的 pending cap，所以原“全站 1000 cap 修复”不直接适用。但本地并非无状态注册。应准确记“不同 DCR 存储/secret 契约，无该 cap”，不能用 MCP transport.Stateless=true 证明注册无状态。无新增攻击复现；存储生命周期改进需单独产品设计。 |
| ff04296510 #8476 | 除 scoped admin UI，还独立升级 follow-redirects。当前 `frontend/pnpm-workspace.yaml:37` 和 lock 已固定 1.16.2，所以该子修复 have；scope admin 功能才不适用。建议 partial/have 子项记录。 |
| 7ca08d521f #7618 | 不只是生成 catalog：还按能力隐藏模型同步入口。本地 `ModelWhitelistSelector.vue:333-350` 仍以所有平台注册为候选，但有 qoder preview 禁用，后端 `provider/provider/model_catalogue.go:296-330` 分平台构建，Qoder 有单独同步路径。不同 auth 变体（例如 Vertex API key，model_catalogue.go:233-234）明确不能自动 discovery。建议拆开评估 UI 与后端资格一致性；未证明一般用户界面 bug，不作为确认修复。 |
| a92eb29684 #9278 | 源不只 Gemini state store，还修 Responses annotation/text-part event。当前 `protocol/codec/responses` 由统一 IR/encoder 实现而不是源转换状态机。建议把 annotation 子项明确标已覆盖/未核验，不能整行仅用无 state store 解释。此次未跑该协议矩阵，列为复核保留项。 |
| 8da4f8c477 #9755 | 源含 SSE 已提交后错误格式修复，并非只有 zero-image billing 标记。本地 `gateway/httpapi/text_failure.go:25-46`、`openai_response_converted_output.go` 和多条 keepalive 回归已按 committed SSE 写终态，需在台账补说明此子行为；保留零图豁免不适用结论。 |
| a6430bfe20 #6667 | 已被 2.42.0 版本提交覆盖；不重审 refused 任务，只保留当前 superseded 记录。 |

### 明确保持当前契约的项

- `a2007db707`：源把空 image 输出价恢复目录价；本地契约明确手填价卡 image_output 留空/0 都免费（`model_catalog_and_marketplace.md:254-255`），不能机械搬源改变客户价；图片输入的独立目录/文本回退需与各自契约区分。
- `0d7224fe24`、`9484b4a444`、`b8ef759a03`：本地独立 `openai_persistent_enabled` 控制持续推理，固定 effort ceiling 与其分开；文档 `openai_upstream.md:135-146`。不能套上游的 ceiling 耦合策略。last configuration_update 已有本地状态规则。
- `735bcb0573`：本地原生 Gemini data-only SSE，明确不转发 upstream 注释（`gemini_upstream.md:121-123`）；保持本地 SDK 兼容约定。
- `11b2466098`：`provider/postgres/provider_states.go:151-173` SetRateLimited 委托 IfLater，已单调延长；源 Spark 独立分支不存在。
- `be4ab92b2b`：主尝试响应体 `infra/httpclient/upstream_pool.go:789-795` 先 cancel 再等 read/close。注意另一个 header-timeout wrapper 的 Close 在 766-771 是先 close 后 cancel；它不是 attempt 的主顺序证明。应保持台账限定为经 attemptBody 的转发路径。
- `b6c21cd5e7`：`gateway/session/hash.go:249-252` 停于首个 model turn，已有 `hash_test.go:651,724` 多轮稳定用例。本地没有 forced-cache failover 改计费，所以该子项不需搬。
- `480f668ba9`、`aa3b049000`：源限定 Sub2API billing probe / OpenCode Go 自动刷新，本地 OpenCode Go 只有手动查询与浏览器缓存（`opencode_upstream.md:83-87`），没有源定时器。

**但**本地另有 Ollama 用量 Retry-After schedule（`provider/ollama_usage_schedule.go:198-236`），有意允许 Retry-After 超过 24 小时；不可写“本库任何地方都没有退避”，也不能无证据把别的平台策略改成 24 小时。
- `797fde4e95`、`ba9df6f1c3`：go.mod/go.sum 无 gorilla/websocket，当前 coder/websocket；依赖修复不适用。
- `74505a3caa`：search/provider.Executor 无私有客户端 map，`executor.go:38-43,72-73` 使用并清理共享 httpclient 池，原 eviction 修复无对应入口。

## 5. 合并提交遗漏的解释

全量执行本地 `git show --remerge-diff --name-only`，1102 merge 中 75 个非空，完整名单附后。没有遍历每个 merge 的全部最终 diff，因此 **这里是已确认的审计范围缺口，不是确认这些合并后的功能未迁移**。

三个实际例子（均不在 TSV 的 1612 source 行）：

- `dbbc961583111e1b16e5ba1ca1b93d9d1b5034e6`：Merge upstream/main and align MIME whitespace handling。除了取两方版本，还新增 MIME Unicode whitespace 回归，并修改 hasExtendedNameParam 的标准库 whitespace 对齐。应给单独处理决定/当前 multipart 行为证据；

不能只登记原 branch commit 就声称这段已覆盖。本审查仅标记协议一致性复核，没有提供访问控制绕过复现。
- `7b84bbc67a8ed68c8ad6119acc125988e640df3f`：保留准入终检同时把 CN reasoning policy 调用放回正确顺序。需要核验最终树的顺序，单看两个父提交各自实现不能证明最终合并结果。
- `7f07bca99bd5ee14306f325772f2c72aa203d222`：Codex export 默认模型冲突选 GPT-6.1 Sol。本地导出由目录决定，不应抄固定型号，但仍应登记“不继承固定默认”的处置理由。

建议：审阅账本集合继续以原非 merge 范围为准，另增加 merge-resolution 维度；只有 `--remerge-diff` 空的 merge 才能按无额外解决行为批量说明。75 项逐一给 source SHA、冲突文件、当前等价证据，或明确不适用边界。未来升级先记 merge 点和实际 tree，再记普通 commits。

## 6. 审查深度与局限

- 本范围 241 行 = 223 not-applicable + 18 not-needed，归并为 134 个 PR。没有重复评审 skip / ask / refused。
- 241 行均核对 source subject/changed-file stat；对生产 patch 分块查看，对多主题/当前能力演进的项重点追踪调用。#7114 的 56 个被排除提交按同 PR 的 composite/ollama 架构与独立子主题审阅，没有逐行验证其上万行测试和全部合并修复。附录为完整索引和证据路径，**不等于给所有 241 行发行为测试通过证明**。
- 没有运行 Go/前端完整测试、真实上游实验、数据库迁移、联网模型查询、性能基准。Select 仅做只读函数实值验证；其余确认项基于当前完整调用链。
- 工作区在审查期间出现主任务/其他并行工作的大量修改；本审查没有造成这些修改。关键 F1/F2/F3 文件在检查时与 HEAD 无 diff，且通过 git show HEAD 再确认 F1/F2，因此不依赖临时改动。报告引用行号以读取时文件为准。
- `60e6875381` 在 HEAD 没有 bonus quote，当前并行工作区已出现 recharge_offer/rechargeOffer 新文件；这条排除理由将随主任务迁移立刻过期，应由实现者按最终提交更新，不能把在途文件当已验证迁移。
- 禁止身份伪装、隐匿来源、绕过访问控制的内容未提供实现建议。涉及的源提交只核对是否存在本地中性协议/元数据等价点。

## 附录证据键

- **E-CATALOG**：`gateway/modeldisplay/httpapi/models_codex.go:65-146`、`models_gemini.go:32-86`，`routing.RequestableResolver`；本地候选与能力投影，未继承 pinned remote manifest 的解析/缓存/工作流。服务端分页返回完整本地集合，不发 upstream model GET。
- **E-SIMPLE**：`config/ignored_env.go:57` RUN_MODE 被退休；`gateway_policy_controls.md:74-85` 必须选组且只显式 fallback；simple/shared startup、guarded deletion 的专项契约不存在，普通绑定/级联仍需原有事务保证。
- **E-MONITOR**：tracked tree 无 channel_monitor/ChannelStatus 组件；替代为 routing 分组 probe 和 marketplace metrics。`model_catalog_and_marketplace.md:393-404` 定义固定 probe/history 路径；这不能证明原同名 UI bug存在。
- **E-COMPOSITE**：`routing/capability/platforms.go:13-31` 无 composite/ollama_cloud；组无平台，候选按各自 provider/platform/protocol执行；`gateway_policy_controls.md:54-85`、`model_catalog_and_marketplace.md:27-46`。复杂 PR 只能排除特定原实体/门禁，通用子行为需拆开验证。
- **E-OPENCODE**：`upstream/opencode/headers.go` 只从 header 取 session；`opencode_upstream.md:83-87` 手动 usage 且无自动窗口快照；`ProviderUpstreamUsageCell.vue:172-204` 监控快照 computed 与手动结果分离。
- **E-PLUGIN**：`plugin_system.md:32-61,83-106,129-133` 与 `views/admin/plugins/detail/PluginConfigPanel.vue:94-104,124-157`，自主插件 SDK/代次隔离；原 HostService/iframe协议不存在，相近 KV/status 行为本地有独立实现。
- **E-POLICY**：`gateway_policy_controls.md`、`gateway_error_policy.md:19-26`；独立功能开关/本地选号公开诊断与源耦合规则不同。
- **E-ABSENT**：源涉及本地未实现的具体平台/路由/存储/UI，已做 tracked tree + 平台表搜索；仅能证明该 source 专用实现不适用，不声称本地所有相近功能均免检。
- **E-CURRENT**：上述正文的逐项当前证据，附录直接引用源 commit，避免照抄原台账理由。


## 附录 A：241 行、134 PR 的逐组复审索引

只列not-applicable/not-needed；同PR其他状态不重复评审。源subject与文件stat来自git show，当前证据键见正文。

| PR | source commits及主题 | 当前依据与复审说明 |
| --- | --- | --- |
| #6434 | `a10ff1255c` fix(openai-ws): classify canceled client streams | **E-ABSENT** source改动专用平台/路由/worker/UI在tracked tree无对应；平台边界见routing/capability/platforms.go，source-independent子修复例外见正文。此结论不是所有相近功能测试通过。 |
| #6667 | `a6430bfe20` fix(antigravity): refresh default user agent version | **E-CURRENT** 当前直接文件/调用链与差异说明见正文；需要区分已覆盖、理由陈旧、实现缺口与未跑行为级验证，不能统称不适用。 |
| #6643 | `b1ce821c49` fix(frontend): preserve Codex manifest edit state | **E-CATALOG** gateway/modeldisplay/httpapi/models_codex.go:65-146；models_gemini.go:32-86；docs/interfaces/model_catalog_and_marketplace.md:27-97。本地目录/属性资格生成，不读取源pinned manifest或静态文件。 |
| #6668 | `c7343d2aa2` fix(monitors): send explicit user role in Gemini monitor probes | **E-MONITOR** source手写Gemini probe漏role；本地typed GenerateContent encoder提供显式user role，group probe复用标准测试。 |
| #6662 | `cb31033972` feat(openai): reuse pinned accounts for standard model discovery<br>`f3bbb95310` fix(groups): react immediately to Codex manifest edits and unify dialog toggles<br>`f88d62ad28` fix(openai): use live account models in connection tests | **E-CATALOG** gateway/modeldisplay/httpapi/models_codex.go:65-146；models_gemini.go:32-86；docs/interfaces/model_catalog_and_marketplace.md:27-97。本地目录/属性资格生成，不读取源pinned manifest或静态文件。 |
| #5717 | `05ad6b49a1` fix(simple-mode): enforce basic group capabilities<br>`4a4fd35e0c` fix(simple-mode): guard non-empty group deletion<br>`a3675552bd` feat(simple-mode): allow basic account grouping<br>`f46038820b` fix(simple-mode): enforce group capability allowlist<br>`b59f3bf46c` fix(simple-mode): enforce basic group boundaries | **E-SIMPLE** config/ignored_env.go:57；docs/domains/gateway_policy_controls.md:74-85。RUN_MODE退休且普通Key必须选组，不运行simple seed/shared pool/免结算。 |
| #6678 | `8a46947865` Fix stale official Astra input modalities | **E-CATALOG** gateway/modeldisplay/httpapi/models_codex.go:65-146；models_gemini.go:32-86；docs/interfaces/model_catalog_and_marketplace.md:27-97。本地目录/属性资格生成，不读取源pinned manifest或静态文件。 |
| #6759 | `0d3dbae710` feat(channel-monitor-v2): add user ranking toggle and keep missing TTFT neutral | **E-MONITOR** tracked tree无source channel monitor组件/SQL；docs/interfaces/model_catalog_and_marketplace.md:393-404分组probe复用provider测试与URL构造；source模板/详情/评分/倒计时无对应。 |
| #6718 | `2db78bd3d6` fix(codex): preserve Astra Ultra workflow metadata | **E-CATALOG** gateway/modeldisplay/httpapi/models_codex.go:65-146；models_gemini.go:32-86；docs/interfaces/model_catalog_and_marketplace.md:27-97。本地目录/属性资格生成，不读取源pinned manifest或静态文件。 |
| #6754 | `be4ab92b2b` fix: cancel streaming upstream before closing body | **E-CURRENT** attemptBody.Close:789-795先cancel再reader/close；header-timeout wrapper另有close→cancel，结论限转发attempt链。 |
| #6738 | `d03c42d798` fix: size plaza pricing columns to fit cache prices | **E-MONITOR** tracked tree无source channel monitor组件/SQL；docs/interfaces/model_catalog_and_marketplace.md:393-404分组probe复用provider测试与URL构造；source模板/详情/评分/倒计时无对应。 |
| #6791 | `4a7739acdf` fix(db): converge groups.model_allowlist on upgrade | **E-ABSENT** source改动专用平台/路由/worker/UI在tracked tree无对应；平台边界见routing/capability/platforms.go，source-independent子修复例外见正文。此结论不是所有相近功能测试通过。 |
| #6850 | `f180fbb884` fix: anchor channel monitor buckets to UTC | **E-MONITOR** tracked tree无source channel monitor组件/SQL；docs/interfaces/model_catalog_and_marketplace.md:393-404分组probe复用provider测试与URL构造；source模板/详情/评分/倒计时无对应。 |
| #6917 | `21323c31f8` fix(monitor): support upstream base URL paths | **E-MONITOR** tracked tree无source channel monitor组件/SQL；docs/interfaces/model_catalog_and_marketplace.md:393-404分组probe复用provider测试与URL构造；source模板/详情/评分/倒计时无对应。 |
| #6912 | `b9d0728687` fix(redeem): align subscription duration limit with the backend | **E-CURRENT** 改have：RedeemView 343-355输入，1276-1280校验±36500；后端同范围。本地新增正负天数使原理由过时。 |
| #6973 | `8c56eabcdc` fix(payment): allow scrolling through renewal plans | **E-ABSENT** source改动专用平台/路由/worker/UI在tracked tree无对应；平台边界见routing/capability/platforms.go，source-independent子修复例外见正文。此结论不是所有相近功能测试通过。 |
| #6969 | `ab3b398b5f` fix(groups): return bad request for invalid peak-rate settings | **E-POLICY** docs/domains/gateway_policy_controls.md:18-30,54-85,119-144；docs/interfaces/gateway_error_policy.md:19-26与model_catalog_and_marketplace.md。按本地分组/价卡/协议/错误契约重判，不机械恢复源耦合策略。 |
| #7001 | `1035a4daf0` feat(ops): support token request stats across all platforms | **E-ABSENT** source改动专用平台/路由/worker/UI在tracked tree无对应；平台边界见routing/capability/platforms.go，source-independent子修复例外见正文。此结论不是所有相近功能测试通过。 |
| #7057 | `195a331322` fix(codex): preserve maximum context window in model catalogs | **E-CATALOG** gateway/modeldisplay/httpapi/models_codex.go:65-146；models_gemini.go:32-86；docs/interfaces/model_catalog_and_marketplace.md:27-97。本地目录/属性资格生成，不读取源pinned manifest或静态文件。 |
| #6960 | `613722eee4` fix(openai): HTTP 转发的执行作用域改从原始请求计算<br>`e4c369bd56` fix(openai): HTTP 经 WS 池转发按执行作用域取会话状态键 | **E-ABSENT** source改动专用平台/路由/worker/UI在tracked tree无对应；平台边界见routing/capability/platforms.go，source-independent子修复例外见正文。此结论不是所有相近功能测试通过。 |
| #6988 | `6feefb7aec` fix(openai): keep Codex manifest display names in account model lists | **E-CATALOG** gateway/modeldisplay/httpapi/models_codex.go:65-146；models_gemini.go:32-86；docs/interfaces/model_catalog_and_marketplace.md:27-97。本地目录/属性资格生成，不读取源pinned manifest或静态文件。 |
| #7062 | `5968fd0ed9` fix(channel-monitor): add missing minimax to provider allowlists | **E-MONITOR** tracked tree无source channel monitor组件/SQL；docs/interfaces/model_catalog_and_marketplace.md:393-404分组probe复用provider测试与URL构造；source模板/详情/评分/倒计时无对应。 |
| #7064 | `5d5b395d00` docs(ui): 完善 OpenAI WS 模式说明<br>`76b3f3c7cf` docs(ui): 精简 OpenAI WS 模式提示<br>`cf3aca6e3b` fix(ui): 按 OpenAI WS 模式显示链路提示<br>`db15ddf07f` docs(ui): 区分 OpenAI WS 开关与连接模式说明 | **E-ABSENT** source改动专用平台/路由/worker/UI在tracked tree无对应；平台边界见routing/capability/platforms.go，source-independent子修复例外见正文。此结论不是所有相近功能测试通过。 |
| #7112 | `06af9f871c` fix(monitor): honor the selected auto-refresh interval | **E-MONITOR** tracked tree无source channel monitor组件/SQL；docs/interfaces/model_catalog_and_marketplace.md:393-404分组probe复用provider测试与URL构造；source模板/详情/评分/倒计时无对应。 |
| #7090 | `b18e4ce455` fix(scheduler): 为调度倍率补充账号倍率回退 | **E-POLICY** docs/domains/gateway_policy_controls.md:18-30,54-85,119-144；docs/interfaces/gateway_error_policy.md:19-26与model_catalog_and_marketplace.md。按本地分组/价卡/协议/错误契约重判，不机械恢复源耦合策略。 |
| #7153 | `55a95d4c67` feat: filter API key groups by provider | **E-POLICY** docs/domains/gateway_policy_controls.md:18-30,54-85,119-144；docs/interfaces/gateway_error_policy.md:19-26与model_catalog_and_marketplace.md。按本地分组/价卡/协议/错误契约重判，不机械恢复源耦合策略。 |
| #7215 | `2f16e0984e` fix(openai): avoid duplicate manifest parsing<br>`31f3003ff5` fix(openai): preserve manifest key validation | **E-CATALOG** gateway/modeldisplay/httpapi/models_codex.go:65-146；models_gemini.go:32-86；docs/interfaces/model_catalog_and_marketplace.md:27-97。本地目录/属性资格生成，不读取源pinned manifest或静态文件。 |
| #7294 | `a9c7c6e8bf` ui(header): 手机竖屏顶栏保留模型广场图标入口 | **E-ABSENT** source改动专用平台/路由/worker/UI在tracked tree无对应；平台边界见routing/capability/platforms.go，source-independent子修复例外见正文。此结论不是所有相近功能测试通过。 |
| #7308 | `cfd2fc779b` fix(codex-models): 非 GPT 模型的 Codex 提示词模板去掉 GPT 身份声明，避免 Antigravity 429 | **E-CURRENT** 改have/理由：models_codex.go发送instructions_template，非OpenAI走中性指令，测试112-117覆盖；不提供身份/来源伪装实现。 |
| #7322 | `d054ee9af3` fix(ccswitch): trim trailing slashes before Antigravity path | **E-CURRENT** 当前直接文件/调用链与差异说明见正文；需要区分已覆盖、理由陈旧、实现缺口与未跑行为级验证，不能统称不适用。 |
| #7365 | `4d5a4ab0e5` fix(monitor): ignore stale template picker responses | **E-MONITOR** tracked tree无source channel monitor组件/SQL；docs/interfaces/model_catalog_and_marketplace.md:393-404分组probe复用provider测试与URL构造；source模板/详情/评分/倒计时无对应。 |
| #7361 | `68aa26477f` feat(simple): make startup default group creation optional | **E-SIMPLE** config/ignored_env.go:57；docs/domains/gateway_policy_controls.md:74-85。RUN_MODE退休且普通Key必须选组，不运行simple seed/shared pool/免结算。 |
| #7351 | `c63bd14a02` feat(plugin): generic host services + read-only status bridge channel | **E-PLUGIN** docs/architecture/plugin_system.md:32-61,83-106,129-133；PluginConfigPanel.vue:94-104,124-157。本地SDK/回调/KV/status/代次隔离独立，无source HostService/iframe协议。 |
| #7397 | `29eead917f` feat(pluginapi): HostService 账号目录返回结构化只读元数据 | **E-PLUGIN** docs/architecture/plugin_system.md:32-61,83-106,129-133；PluginConfigPanel.vue:94-104,124-157。本地SDK/回调/KV/status/代次隔离独立，无source HostService/iframe协议。 |
| #7419 | `319299519b` fix(monitor): preserve the saved auto-refresh preference | **E-MONITOR** tracked tree无source channel monitor组件/SQL；docs/interfaces/model_catalog_and_marketplace.md:393-404分组probe复用provider测试与URL构造；source模板/详情/评分/倒计时无对应。 |
| #7492 | `9e4010695b` fix(channel-monitor): ignore stale detail requests | **E-MONITOR** tracked tree无source channel monitor组件/SQL；docs/interfaces/model_catalog_and_marketplace.md:393-404分组probe复用provider测试与URL构造；source模板/详情/评分/倒计时无对应。 |
| #7473 | `e35123b8ac` fix(codex): include OpenCode Go in model capability resolution | **E-CATALOG** gateway/modeldisplay/httpapi/models_codex.go:65-146；models_gemini.go:32-86；docs/interfaces/model_catalog_and_marketplace.md:27-97。本地目录/属性资格生成，不读取源pinned manifest或静态文件。 |
| #5616 | `0a43efb9a4` fix(opencode): preserve managed usage state on account updates<br>`0c860e81e1` fix(i18n): merge duplicate opencodeGo locale blocks after upstream rebase<br>`31635849e0` fix(opencode): 用量单元格与 CN 子单元格互斥，避免重复渲染<br>`912e1c414c` fix(opencode): remove stray conflict-marker text from usage cell imports<br>`a2e1618700` fix(opencode): 纠正 CASE 求值顺序注释并补齐 mode 语义护栏<br>`d0731be2f0` fix(opencode): lite 列表 DTO 补 opencode_go_usage，修复列表页显示余额<br>`dc9216512d` fix(opencode): normalize the quota endpoint for the /zen/go base variant<br>`f7f0a56f35` fix(opencode): preserve auto-refresh on usage refresh | **E-OPENCODE** docs/interfaces/opencode_upstream.md:63-87与upstream_usage.md:125-153；本地手动Go用量+浏览器缓存，没有source自动Go snapshot、billing倍率/组名同步，session只取header。不同子主题见正文。 |
| #7378 | `13fcfc0f3b` fix(gateway): resolve composite routes for websocket aliases<br>`453b796df0` fix(gateway): enforce composite model ownership in legacy scheduling<br>`e878ab710f` fix(gateway): constrain account model route ownership | **E-COMPOSITE** 原composite实体无对应，但WS公开别名/准入hook和响应模型身份本地仍有；按统一mapping/modeltrace说明已覆盖范围。 |
| #7524 | `17ce21c038` test(scheduler): pass explicit multiplier pointer to snapshot<br>`b5b5f1f94b` fix(model-plaza): apply independent video billing multipliers | **E-POLICY** docs/domains/gateway_policy_controls.md:18-30,54-85,119-144；docs/interfaces/gateway_error_policy.md:19-26与model_catalog_and_marketplace.md。按本地分组/价卡/协议/错误契约重判，不机械恢复源耦合策略。 |
| #7478 | `3b336b2eca` feat: optionally enforce API-key spending windows in simple mode | **E-SIMPLE** config/ignored_env.go:57；docs/domains/gateway_policy_controls.md:74-85。RUN_MODE退休且普通Key必须选组，不运行simple seed/shared pool/免结算。 |
| #7571 | `9461196864` fix(openai): keep Responses support unknown when the probe model is missing | **E-CATALOG** gateway/modeldisplay/httpapi/models_codex.go:65-146；models_gemini.go:32-86；docs/interfaces/model_catalog_and_marketplace.md:27-97。本地目录/属性资格生成，不读取源pinned manifest或静态文件。 |
| #7573 | `a2007db707` fix(billing): keep catalog image prices when channel pricing leaves them unset | **E-POLICY** docs/domains/gateway_policy_controls.md:18-30,54-85,119-144；docs/interfaces/gateway_error_policy.md:19-26与model_catalog_and_marketplace.md。按本地分组/价卡/协议/错误契约重判，不机械恢复源耦合策略。 |
| #7613 | `3c5ea297ff` fix(billing): keep zero-cost usage log when Free Fast has no pricing | **E-POLICY** docs/domains/gateway_policy_controls.md:18-30,54-85,119-144；docs/interfaces/gateway_error_policy.md:19-26与model_catalog_and_marketplace.md。按本地分组/价卡/协议/错误契约重判，不机械恢复源耦合策略。 |
| #7628 | `f652d0ed38` fix(keys): use ~/ for the Codex model catalog path on Windows | **E-CATALOG** gateway/modeldisplay/httpapi/models_codex.go:65-146；models_gemini.go:32-86；docs/interfaces/model_catalog_and_marketplace.md:27-97。本地目录/属性资格生成，不读取源pinned manifest或静态文件。 |
| #7619 | `fd7af1d462` fix(billing): honor long-context gate in account stats pricing | **E-POLICY** docs/domains/gateway_policy_controls.md:18-30,54-85,119-144；docs/interfaces/gateway_error_policy.md:19-26与model_catalog_and_marketplace.md。按本地分组/价卡/协议/错误契约重判，不机械恢复源耦合策略。 |
| #7680 | `6073704fd7` fix: omit Codex model catalog for OpenAI groups | **E-CATALOG** gateway/modeldisplay/httpapi/models_codex.go:65-146；models_gemini.go:32-86；docs/interfaces/model_catalog_and_marketplace.md:27-97。本地目录/属性资格生成，不读取源pinned manifest或静态文件。 |
| #7765 | `21d90fb5e5` fix(auth): keep cleared compliance state isolated from pending requests | **E-ABSENT** source改动专用平台/路由/worker/UI在tracked tree无对应；平台边界见routing/capability/platforms.go，source-independent子修复例外见正文。此结论不是所有相近功能测试通过。 |
| #7738 | `69d6d106fd` fix(monitor): allow adding missing platforms in v2 settings | **E-MONITOR** tracked tree无source channel monitor组件/SQL；docs/interfaces/model_catalog_and_marketplace.md:393-404分组probe复用provider测试与URL构造；source模板/详情/评分/倒计时无对应。 |
| #7764 | `75420462a6` fix(plugins): ignore obsolete configuration UI sessions | **E-PLUGIN** docs/architecture/plugin_system.md:32-61,83-106,129-133；PluginConfigPanel.vue:94-104,124-157。本地SDK/回调/KV/status/代次隔离独立，无source HostService/iframe协议。 |
| #7793 | `1888de135d` fix(models): list composite exact route aliases | **E-COMPOSITE** source exact composite公开别名进列表；本地RequestableResolver从group/provider mapping收候选并验证，建议写等价已有而非无别名。 |
| #7782 | `71e97d1353` fix(models): enforce account mappings for remote Codex discovery | **E-CATALOG** gateway/modeldisplay/httpapi/models_codex.go:65-146；models_gemini.go:32-86；docs/interfaces/model_catalog_and_marketplace.md:27-97。本地目录/属性资格生成，不读取源pinned manifest或静态文件。 |
| #7813 | `66a9e2e6bb` fix(billing): allow upstream billing probe for TypeSafe API-key accounts | **E-ABSENT** source改动专用平台/路由/worker/UI在tracked tree无对应；平台边界见routing/capability/platforms.go，source-independent子修复例外见正文。此结论不是所有相近功能测试通过。 |
| #7810 | `983cf297da` fix(gateway): retry rejected structured input through chat endpoint<br>`c15d858eca` fix(gateway): preserve Responses semantics in chat fallback<br>`63800c50d4` fix(gateway): guard structured-input fallback against unsafe retries | **E-POLICY** docs/domains/gateway_policy_controls.md:18-30,54-85,119-144；docs/interfaces/gateway_error_policy.md:19-26与model_catalog_and_marketplace.md。按本地分组/价卡/协议/错误契约重判，不机械恢复源耦合策略。 |
| #7811 | `c0e5a4670e` fix(codex): never advertise null service_tiers in models manifest | **E-CATALOG** gateway/modeldisplay/httpapi/models_codex.go:65-146；models_gemini.go:32-86；docs/interfaces/model_catalog_and_marketplace.md:27-97。本地目录/属性资格生成，不读取源pinned manifest或静态文件。 |
| #7840 | `4551fb0d86` fix(monitor): ignore obsolete template manager list responses | **E-MONITOR** tracked tree无source channel monitor组件/SQL；docs/interfaces/model_catalog_and_marketplace.md:393-404分组probe复用provider测试与URL构造；source模板/详情/评分/倒计时无对应。 |
| #7851 | `bbba01dae9` fix: enable API-key discovery for remote Codex catalogs | **E-CATALOG** gateway/modeldisplay/httpapi/models_codex.go:65-146；models_gemini.go:32-86；docs/interfaces/model_catalog_and_marketplace.md:27-97。本地目录/属性资格生成，不读取源pinned manifest或静态文件。 |
| #7877 | `0173861a5a` fix(channel-monitor): build zhipu probe URL from the configured endpoint | **E-MONITOR** tracked tree无source channel monitor组件/SQL；docs/interfaces/model_catalog_and_marketplace.md:393-404分组probe复用provider测试与URL构造；source模板/详情/评分/倒计时无对应。 |
| #7891 | `480f668ba9` fix(opencode): cap Retry-After hint for billing probe schedule<br>`aa3b049000` fix(opencode): cap Retry-After hint at 24h for usage refresh backoff<br>`df89228c2d` fix(opencode): report 403 as neutral forbidden in usage snapshot | **E-OPENCODE** source billing/OpenCode后台定时器无对应；本地Ollama另有Retry-After schedule且允许>24h，不能泛称全库无backoff。 |
| #7911 | `6f6a27f9c6` feat(usage): show per-request output TPS by default | **E-CURRENT** 本地UsageTable有实测TPS；source输出token/总时长口径不同，应说明采用现有实测口径，不能声称两个数恒等。 |
| #7114 | `006ed5af25` fix(composite): handle unavailable sticky accounts without panic<br>`085e7d2ac6` fix(platform): keep typesafe in composite channel platform options<br>`0d22f90e04` feat(platform): wire ollama_cloud into scheduling and routing<br>`0ec37bd26b` fix(ollama): normalize DeepSeek reasoning by upstream endpoint, not platform<br>`1ae1d9658e` fix(composite): adapt upstream inflight estimate to 4-value resolvePlatform<br>`3182f6d1cc` fix(ollama): clamp DeepSeek max_output_tokens on all native Responses paths<br>`340ff7ffad` chore(ollama): close the remaining increment-5 items<br>`361e584bcf` feat(ollama): make responses and max_tokens hooks platform-aware<br>`3b0e4f792c` feat(platform): admit ollama_cloud to scheduling pool and composite routes<br>`4a53d49717` fix(ollama): narrow the gpt-oss pricing exclusion and unblock legacy account updates<br>`625f7b0d23` fix(billing): reject unpriced ollama cloud requests before upstream I/O<br>`6b9eb0a651` fix(ollama): validate the ollama cloud pricing gate on all account write paths<br>`7590ada360` feat(monitor): support ollama_cloud in channel monitors and account diagnostics<br>`7ff8fd3458` feat(composite): serve cross-family pools via per-account protocol dispatch<br>`8782a53bb5` feat(monitor): support ollama_cloud in the channel monitor UI<br>`96223b157f` fix(ollama): stop swallowing protocol marker persist errors<br>`a6f83e9d04` fix(billing): keep gpt-oss names out of the OpenAI pricing fallback chain<br>`ae2e438589` test(contract): refresh settings goldens and fix ollama conversation null handling<br>`b868e94c15` feat(platform): align ollama_cloud platform lists for composite routing and pricing<br>`b9efe90e8c` fix(platform): sync composite ownership scan and scheduler counts with the platform union<br>`d1f65572c1` feat(composite): balance compatible providers with sticky sessions<br>`d2025b091f` refactor(composite): keep upstream explicitModelMappingClaims as exact-match fast path<br>`df0199fbdd` feat(scheduling): suspend exhausted legacy ollama cloud accounts<br>`ee8bb42afa` fix(scheduler): restore account_model ownership veto in shared eligibility gate<br>`f323a68505` fix(ollama): classify ollama_cloud groups in key group provider map<br>`f3a40c7219` feat(account): support ollama_cloud protocol and quota mode in the create form<br>`fb8408029d` fix(ollama): apply DeepSeek reasoning/max_tokens adapter on CC bridge paths<br>`10a5028d7f` fix(composite): generic Responses/CC 委派链流中断时部分用量照常入账<br>`657e45e614` fix(billing): 剥 tag 二级查价只接受确定性命中，generic 路径补 ollama 计费预检<br>`672ea007c8` fix(composite): 修复账号池委派计费、Gemini 凭据外发与归属解析热路径查库<br>`68de872287` fix(composite): generic Messages 池补齐 messages 调度开关、推理强度与配额自动暂停<br>`7a79afd06b` fix(frontend): Ollama Cloud 编辑弹窗支持月度信用额度，非法额度拒绝提交<br>`9b40c4f0cd` fix(composite): 跨族账号池中按模型分流与无 Anthropic 端点的多协议账号委派 OpenAI 网关链<br>`b77335165c` fix(ollama): Responses 转发保留客户端未超限的 max_output_tokens<br>`db7579218a` fix(composite): 修复账号池续链永久断链、跨族池续链错发与推理强度策略失效<br>`fbd50da3f1` fix(composite): 未解析模型仅在文本端点拒绝，恢复 Seedance 等端点放行<br>`fce2d45a36` fix(composite): 恢复 antigravity 混合调度开关并按归属层级执行 account_model 否决<br>`4504b5b7fa` fix(ollama): 金额凭据非有限值按无法解析处理，避免账号列表序列化失败<br>`502f8b827d` fix(composite): 账号配置变更时立即失效 composite 归属缓存<br>`7ea472861b` fix(composite): ollama_cloud 空 mapping 账号按 allowed_models 白名单构成强声明<br>`8d36844f39` fix(composite): 非 APIKey 多协议账号不得进入 generic 账号池<br>`a14044e668` fix(composite): antigravity 平台默认映射不构成 composite 声明，恢复混合调度单目标语义<br>`bc362b7dab` fix(ollama): OpenAI 链定价预检对 /v1/messages 入站返回 Anthropic 错误信封<br>`bcb4460615` fix(channel-monitor): ollama_cloud replace 模式请求体校验按 OpenAI Chat 同构处理<br>`ed8d6fb297` fix(composite): 账号池委派 OpenAI 网关链补齐 cyber 会话封禁与事后记录<br>`06ea8a21dc` fix(composite, billing): 修复账号池在途预留查桶、降级分组上下文残留与渠道模型限制作用域<br>`18f11c391a` fix(composite): 收敛账号池模型门禁、透传残留映射兼容与负载感知自动暂停注入顺序<br>`319ee85330` fix(gateway, composite): 修复跨组降级凭据隔离、input_tokens/compact 池收窄与连接测试中转基址<br>`517f3222e4` fix(composite, ollama): 收口跨组降级校验、池策略错误保留、OAuth 透传门禁与事务 outbox<br>`ad1ead4541` fix(frontend, catalog): 导出多协议默认协议并修复 ollama_cloud 编辑弹窗协议/基址/白名单回填<br>`b54f4f155a` fix(frontend): 新建 ollama_cloud 账号默认预填白名单并收敛 credits 模式表单细节<br>`b89c2c98c7` fix(gateway): 补齐跨族账号池 compact 路由、生图门禁、推理强度策略与流式错误输出<br>`e15d1b5082` fix(frontend): 清理 ollama_cloud 编辑残留 allowed_models 并补齐账号池路由预览与余额解析<br>`e3c23b25e0` fix(ollama, monitor): 补齐默认上游白名单、多协议空基址守卫、credits 监控去窗与流式预检错误帧<br>`e7fcf51343` fix(ollama, billing): 拦截未配价 claude 出站模型并对齐计费配额平台、连接测试与监控余额解析<br>`e9481fb0cb` fix(billing, ollama): 修复组合池公开别名计费回退、通配倍率卡预检绕过与带 tag 模型基名碰撞 | **E-COMPOSITE** routing/capability/platforms.go:13-31无composite/ollama_cloud；docs/domains/gateway_policy_controls.md:54-85与目录27-46统一候选。公开别名/partial usage/凭据隔离等通用子项不能仅凭原实体删除排除；详正文与局限。 |
| #7916 | `7cd3dc85c3` fix(channel-monitor): require request samples before health scoring | **E-MONITOR** tracked tree无source channel monitor组件/SQL；docs/interfaces/model_catalog_and_marketplace.md:393-404分组probe复用provider测试与URL构造；source模板/详情/评分/倒计时无对应。 |
| #7618 | `7ca08d521f` fix(frontend): 按平台能力展示模型同步入口并同步 Zen 规则<br>`9264414612` fix(provider): 修复 Claude 计费与钱包冷却并隔离模型目录缓存 | **E-CURRENT** 7ca包含通用模型同步资格UI值得拆评，本地selector 333-350按全平台且排qoder preview，后端233-234等有auth变体限制；926的Cline钱包/每帐号remote协议目录cache无对应。 |
| #7973 | `8e3d75b57b` fix(monitor): refresh cached availability on automatic reload | **E-MONITOR** tracked tree无source channel monitor组件/SQL；docs/interfaces/model_catalog_and_marketplace.md:393-404分组probe复用provider测试与URL构造；source模板/详情/评分/倒计时无对应。 |
| #8006 | `05d7946af8` fix(gemini): 显式缓存错误透传收窄到上游网关账号，延长沿用创建时计费口径<br>`4426593e9d` fix(gemini): 3.6 Flash 兜底价改为官方优惠价<br>`f0ee427f0a` feat(gemini): 显式缓存存储价内置官方价并按 Pro / Flash 系列兜底<br>`26b31a83e4` fix(gemini): 显式缓存修改串行化、失败回滚，确定金额费用按 Key / 订阅预留<br>`43a3c197cb` fix(gemini): 显式缓存恢复流程区分账号已删除与暂不支持缓存，上游必已过期后作废意图 | **E-ABSENT** source改动专用平台/路由/worker/UI在tracked tree无对应；平台边界见routing/capability/platforms.go，source-independent子修复例外见正文。此结论不是所有相近功能测试通过。 |
| #8033 | `0718581265` fix(codex): raise GPT-6.1 Sol generated context default to 500k | **E-CATALOG** gateway/modeldisplay/httpapi/models_codex.go:65-146；models_gemini.go:32-86；docs/interfaces/model_catalog_and_marketplace.md:27-97。本地目录/属性资格生成，不读取源pinned manifest或静态文件。 |
| #7828 | `2023c290e1` fix(account): 计数、Bedrock 与重试耗尽入口把上游模型交给错误处理 | **E-CURRENT** count/Bedrock实际模型经HealthModel/FromContext传递，source缺模型误伤整号已有等价；未重跑跨入口集成。 |
| #8093 | `9d3cc4507f` fix(antigravity): keep legacy default passthroughs and bill Claude 5.5 tier IDs at base rates | **E-POLICY** docs/domains/gateway_policy_controls.md:18-30,54-85,119-144；docs/interfaces/gateway_error_policy.md:19-26与model_catalog_and_marketplace.md。按本地分组/价卡/协议/错误契约重判，不机械恢复源耦合策略。 |
| #8106 | `d19265ddb2` fix(gateway): 拒绝含 OpenAI 网关 OAuth 的 composite 歧义路由，防止凭据误入 Anthropic 管线 | **E-COMPOSITE** routing/capability/platforms.go:13-31无composite/ollama_cloud；docs/domains/gateway_policy_controls.md:54-85与目录27-46统一候选。公开别名/partial usage/凭据隔离等通用子项不能仅凭原实体删除排除；详正文与局限。 |
| #8167 | `47cb84b8b0` fix(gemini): 分组「允许当前分组生图」开关对 Gemini 系入口生效 | **E-POLICY** docs/domains/gateway_policy_controls.md:18-30,54-85,119-144；docs/interfaces/gateway_error_policy.md:19-26与model_catalog_and_marketplace.md。按本地分组/价卡/协议/错误契约重判，不机械恢复源耦合策略。 |
| #8249 | `d5dbb5c36b` perf(gateway): 单 antigravity 账号分组判定改为按需求值 | **E-ABSENT** source改动专用平台/路由/worker/UI在tracked tree无对应；平台边界见routing/capability/platforms.go，source-independent子修复例外见正文。此结论不是所有相近功能测试通过。 |
| #8287 | `4197fa6202` feat(gemini): 同账号重试次数改为可配置 gateway.max_same_account_retries_gemini | **E-POLICY** docs/domains/gateway_policy_controls.md:18-30,54-85,119-144；docs/interfaces/gateway_error_policy.md:19-26与model_catalog_and_marketplace.md。按本地分组/价卡/协议/错误契约重判，不机械恢复源耦合策略。 |
| #8339 | `21b5b49d0a` fix(grok): 统一目录同步入口并保留模式隔离<br>`7f18239be2` fix(grok): 对齐模型编辑布局与响应式展示<br>`dfc13ce7f9` fix(grok): 修复模型目录审计相关 lint 错误 | **E-CURRENT** source Grok diagnostics布局/catalog隔离不对应本地统一whitelist/saved sync；dfc还涉及旧ModelWhitelistSelector的finally控制流，当前版本用自身identity/version所有权。 |
| #8357 | `390ba9905a` fix(securityaudit): 审计任务入队后立即唤醒本进程 worker | **E-ABSENT** source改动专用平台/路由/worker/UI在tracked tree无对应；平台边界见routing/capability/platforms.go，source-independent子修复例外见正文。此结论不是所有相近功能测试通过。 |
| #8369 | `a207412375` fix(gemini): 绑定显式缓存的请求在池模式上游网关账号上按配置同账号重试 | **E-ABSENT** source改动专用平台/路由/worker/UI在tracked tree无对应；平台边界见routing/capability/platforms.go，source-independent子修复例外见正文。此结论不是所有相近功能测试通过。 |
| #8373 | `b2b1bcf260` fix(models): 模型列表刷新进入 singleflight 后复查缓存，避免并发冷启动重复请求上游 | **E-CATALOG** gateway/modeldisplay/httpapi/models_codex.go:65-146；models_gemini.go:32-86；docs/interfaces/model_catalog_and_marketplace.md:27-97。本地目录/属性资格生成，不读取源pinned manifest或静态文件。 |
| #8366 | `d0afece15f` fix(model-plaza): prefer group model pricing over image fallback tiers | **E-MONITOR** tracked tree无source channel monitor组件/SQL；docs/interfaces/model_catalog_and_marketplace.md:393-404分组probe复用provider测试与URL构造；source模板/详情/评分/倒计时无对应。 |
| #8395 | `31564b2e86` fix(gemini): 刷新 Gemini 默认模型列表，移除已停用的 2.x 模型 | **E-CATALOG** gateway/modeldisplay/httpapi/models_codex.go:65-146；models_gemini.go:32-86；docs/interfaces/model_catalog_and_marketplace.md:27-97。本地目录/属性资格生成，不读取源pinned manifest或静态文件。 |
| #8389 | `575dd9bc2b` fix(backend): make MCP client registration stateless | **E-ABSENT** 本地DCR存在且Register:298仍PutClient；无source1000 pending cap，不能用MCP transport.Stateless证明注册stateless。 |
| #8445 | `c476edbf40` fix(openai): skip responses probe when routing mode is forced | **E-CATALOG** gateway/modeldisplay/httpapi/models_codex.go:65-146；models_gemini.go:32-86；docs/interfaces/model_catalog_and_marketplace.md:27-97。本地目录/属性资格生成，不读取源pinned manifest或静态文件。 |
| #8437 | `fa6f06510b` fix(openai): let error passthrough rules override the built-in body-limit 413 | **E-CURRENT** 当前直接文件/调用链与差异说明见正文；需要区分已覆盖、理由陈旧、实现缺口与未跑行为级验证，不能统称不适用。 |
| #8476 | `194d69e636` 完善管理员密钥权限并新增需确认的全权兼容模式<br>`b0db521ceb` 修复权限国际化编码的 ES2020 类型兼容错误<br>`ff04296510` 补齐管理员密钥中英文权限展示并修复依赖安全扫描 | **E-ABSENT** scoped admin keys无对应；ff042独立follow-redirects安全升级已固定1.16.2，需拆子项记录。 |
| #8518 | `0853d16036` fix(images): give async image tasks their own body memory reservation<br>`6c140b8976` perf(gateway): reduce JSON copies and repeated request parsing<br>`957a83f32e` fix(gateway): settle patch budget per attempt and keep map fallback reachable | **E-CURRENT** F3：6c140的batch patch/orphan预检未采用；body.go已做解析复用；0853/957的预算无对应。应拆partial，不以service层重构整条排除。 |
| #8579 | `88b7090a35` fix(openai): match cooldown rules against actual error fields<br>`a1395eeaf2` fix(openai): preserve other platforms' capacity handling<br>`ebf0168085` fix(openai): honor explicit model cooldown rules for overloads | **E-CURRENT** 确认F2：model scope已存在；OpenAIResponseHealth.Apply:125-130在HTTP/WS overload跳过模型规则。SSE一般503已有error-only规则，需统一并保留平台边界。 |
| #8610 | `03bd718abe` fix(sysutil): confine cgroup limit reads to the mount with os.Root<br>`c004c962a7` fix(gateway): auto-size request body memory budget from the memory limit | **E-ABSENT** source改动专用平台/路由/worker/UI在tracked tree无对应；平台边界见routing/capability/platforms.go，source-independent子修复例外见正文。此结论不是所有相近功能测试通过。 |
| #8693 | `829bf2cdb9` fix(usage): 分组日汇总重建与保留期清理不阻塞 usage_logs 写入 | **E-CURRENT** 无source group daily insert-trigger rollup；后台聚合不证明所有retention/DST子行为等价，复杂SQL未跑PG回归。 |
| #8738 | `849aa593d4` fix(cn-quota): refresh usage cells with account snapshots | **E-CURRENT** ProviderUpstreamUsageCell monitorResult computed读当前extra，手动result由父页所有权管理，没有source mount-only quotaData副本。 |
| #8735 | `203de719c3` perf(openai): avoid repeated request copies in OAuth metadata cleanup | **E-ABSENT** source改动专用平台/路由/worker/UI在tracked tree无对应；平台边界见routing/capability/platforms.go，source-independent子修复例外见正文。此结论不是所有相近功能测试通过。 |
| #8796 | `7349750c01` fix(gateway): limit composite model rewrite to message_start events<br>`aee71b85b9` fix(gateway): restore public model in composite-routed responses | **E-COMPOSITE** routing/capability/platforms.go:13-31无composite/ollama_cloud；docs/domains/gateway_policy_controls.md:54-85与目录27-46统一候选。公开别名/partial usage/凭据隔离等通用子项不能仅凭原实体删除排除；详正文与局限。 |
| #8822 | `b6c21cd5e7` fix(gemini): 原生请求按稳定前缀生成粘性会话哈希，换号按上游实际用量计费 | **E-CURRENT** hash.go:249-252停首model turn，多轮稳定测试已有；与source首user多模态种子并不完全等价，本地无强制cache计费。 |
| #8747 | `bf3951a59e` fix(monitor): don't flip channel monitor to error on OpenAI quota refresh failure | **E-MONITOR** tracked tree无source channel monitor组件/SQL；docs/interfaces/model_catalog_and_marketplace.md:393-404分组probe复用provider测试与URL构造；source模板/详情/评分/倒计时无对应。 |
| #8946 | `735bcb0573` fix(antigravity): preserve upstream Gemini SSE comment frames | **E-CURRENT** 当前直接文件/调用链与差异说明见正文；需要区分已覆盖、理由陈旧、实现缺口与未跑行为级验证，不能统称不适用。 |
| #8976 | `f2386f9b2d` feat(model-plaza): add copy button for model IDs | **E-CURRENT** 改have：ModelMarketplaceView:322的ModelIdLabel复制真实ID，组件:13与页面测试627-636覆盖。 |
| #9008 | `03aa05fd9f` feat(accounts): 按账号自动同步上游分组名称与备注<br>`a95c9e2631` feat(accounts): 支持从上游分组同步账号名称与备注<br>`34423bf1e1` fix(accounts): 上游分组文字先修剪再校验控制字符<br>`38903b6d1d` fix(accounts): 上游分组文字入库前校验，include 支持多值<br>`ba9df6f1c3` fix(deps): 升级 gorilla/websocket 修复 GO-2026-6278 | **E-OPENCODE** docs/interfaces/opencode_upstream.md:63-87与upstream_usage.md:125-153；本地手动Go用量+浏览器缓存，没有source自动Go snapshot、billing倍率/组名同步，session只取header。不同子主题见正文。 |
| #9045 | `797fde4e95` fix(deps): 升级 gorilla/websocket 修复 GO-2026-6278 | **E-CURRENT** go.mod/go.sum无gorilla/websocket，coder/websocket替代，维持不适用。 |
| #9084 | `f90198a5ee` fix(codex): include Command Code image capabilities in model catalogs | **E-ABSENT** source改动专用平台/路由/worker/UI在tracked tree无对应；平台边界见routing/capability/platforms.go，source-independent子修复例外见正文。此结论不是所有相近功能测试通过。 |
| #9105 | `b5e9549c54` fix(antigravity): honor group mcp_xml_inject in Claude transform options | **E-ABSENT** sourcegroup MCP XML桥无当前选项；文档称mcp__默认注入而pipeline搜索未找到，对代码/文档不一致保留复核，不盲目启用source桥。 |
| #8705 | `8950e12524` fix(gateway): keep OpenCode session hints valid JSON | **E-OPENCODE** docs/interfaces/opencode_upstream.md:63-87与upstream_usage.md:125-153；本地手动Go用量+浏览器缓存，没有source自动Go snapshot、billing倍率/组名同步，session只取header。不同子主题见正文。 |
| #9160 | `527c37ac26` fix(channels): include mapped Gemini models in Antigravity pricing sync | **E-ABSENT** source改动专用平台/路由/worker/UI在tracked tree无对应；平台边界见routing/capability/platforms.go，source-independent子修复例外见正文。此结论不是所有相近功能测试通过。 |
| #9162 | `5c69258b3f` fix(scheduler): support opt-in group isolation in simple mode | **E-SIMPLE** config/ignored_env.go:57；docs/domains/gateway_policy_controls.md:74-85。RUN_MODE退休且普通Key必须选组，不运行simple seed/shared pool/免结算。 |
| #9200 | `79f84cb2aa` feat(groups): add switch to keep upstream-hidden Codex automatic modes | **E-CATALOG** gateway/modeldisplay/httpapi/models_codex.go:65-146；models_gemini.go:32-86；docs/interfaces/model_catalog_and_marketplace.md:27-97。本地目录/属性资格生成，不读取源pinned manifest或静态文件。 |
| #9218 | `33472b553a` perf(securityaudit): strip inline image payloads before prompt guard scan<br>`39b0022a6f` style(securityaudit): discard strings.Builder write results for errcheck<br>`6db1e10ef0` fix(securityaudit): pin the header offset regression, document the residual, precheck signatures<br>`800ebceb0f` fix(securityaudit): keep data URI headers visible and require complete image files<br>`da03c58cf2` fix(securityaudit): only strip verified inline images and never truncate audit text | **E-ABSENT** source改动专用平台/路由/worker/UI在tracked tree无对应；平台边界见routing/capability/platforms.go，source-independent子修复例外见正文。此结论不是所有相近功能测试通过。 |
| #9251 | `08fdfa61d8` fix(gemini): forward pageSize and pageToken on /v1beta/models | **E-CATALOG** gateway/modeldisplay/httpapi/models_codex.go:65-146；models_gemini.go:32-86；docs/interfaces/model_catalog_and_marketplace.md:27-97。本地目录/属性资格生成，不读取源pinned manifest或静态文件。 |
| #9278 | `a92eb29684` fix(gemini): harden Responses state persistence, tool replay, and annotation state | **E-CURRENT** state store子项无对应；source还有Responses annotation/text part修复，本地统一IR encoder需要独立等价记录；本次未跑事件矩阵，保留复核。 |
| #9274 | `d0d143afad` fix(composite, billing): 修复跨平台账号池与 Ollama Cloud 合入后的计费、降级及路由回归 | **E-COMPOSITE** routing/capability/platforms.go:13-31无composite/ollama_cloud；docs/domains/gateway_policy_controls.md:54-85与目录27-46统一候选。公开别名/partial usage/凭据隔离等通用子项不能仅凭原实体删除排除；详正文与局限。 |
| #9358 | `7f845e5eb0` fix(openai): intersect Codex service tiers by id in mixed groups | **E-CATALOG** gateway/modeldisplay/httpapi/models_codex.go:65-146；models_gemini.go:32-86；docs/interfaces/model_catalog_and_marketplace.md:27-97。本地目录/属性资格生成，不读取源pinned manifest或静态文件。 |
| #9376 | `0d7224fe24` fix(openai): 统一公开 API 持久推理的分组策略并校正 Astra 输入能力<br>`9484b4a444` fix(openai): harden policy deny response commit, active configuration_update, and composite WS policy<br>`b8ef759a03` fix(openai): enforce GPT-6.3 persistent ceiling across HTTP/passthrough/WS and compat snapshots | **E-POLICY** docs/domains/gateway_policy_controls.md:18-30,54-85,119-144；docs/interfaces/gateway_error_policy.md:19-26与model_catalog_and_marketplace.md。按本地分组/价卡/协议/错误契约重判，不机械恢复源耦合策略。 |
| #9448 | `3804ed8dfd` feat(openai): include OAuth image models and context window in pinned /v1/models | **E-CATALOG** gateway/modeldisplay/httpapi/models_codex.go:65-146；models_gemini.go:32-86；docs/interfaces/model_catalog_and_marketplace.md:27-97。本地目录/属性资格生成，不读取源pinned manifest或静态文件。 |
| #9419 | `cb6bbc2d2d` fix(gemini): use unmapped accounts for upstream model discovery | **E-CATALOG** gateway/modeldisplay/httpapi/models_codex.go:65-146；models_gemini.go:32-86；docs/interfaces/model_catalog_and_marketplace.md:27-97。本地目录/属性资格生成，不读取源pinned manifest或静态文件。 |
| #9465 | `47624d075d` fix(responses): preserve leading configuration updates before the Codex developer prefix | **E-POLICY** docs/domains/gateway_policy_controls.md:18-30,54-85,119-144；docs/interfaces/gateway_error_policy.md:19-26与model_catalog_and_marketplace.md。按本地分组/价卡/协议/错误契约重判，不机械恢复源耦合策略。 |
| #9491 | `b825f226be` fix(frontend): stop key usage ring animations on unmount | **E-ABSENT** source改动专用平台/路由/worker/UI在tracked tree无对应；平台边界见routing/capability/platforms.go，source-independent子修复例外见正文。此结论不是所有相近功能测试通过。 |
| #9473 | `0b162c6e10` fix(gateway): don't force cache billing when the bound account serves the request | **E-POLICY** docs/domains/gateway_policy_controls.md:18-30,54-85,119-144；docs/interfaces/gateway_error_policy.md:19-26与model_catalog_and_marketplace.md。按本地分组/价卡/协议/错误契约重判，不机械恢复源耦合策略。 |
| #9516 | `9e72149cbe` feat(openai): 补齐 video_read 账号/渠道开关 UI、缓存即时刷新与 Redis 调度快照投影修复 | **E-CURRENT** 本地有客户端video_read；source为server-side MP4 staging/抽帧bridge及缓存投影，本地明确拒绝该server-side bridge，应缩窄理由。 |
| #9535 | `1f25693807` feat(gateway): customize Composite account selection errors | **E-POLICY** docs/domains/gateway_policy_controls.md:18-30,54-85,119-144；docs/interfaces/gateway_error_policy.md:19-26与model_catalog_and_marketplace.md。按本地分组/价卡/协议/错误契约重判，不机械恢复源耦合策略。 |
| #9553 | `d8e314958c` fix(account): make model mapping and header override caches race-free | **E-CURRENT** Record无source mutable mapping/header cache，ResolveModelMapping返回caller-owned map，无需source striped mutex。 |
| #9561 | `f52293d3e5` fix(gateway): 对齐 composite 分组模型目录的渠道限制路由改写与平台作用域 | **E-COMPOSITE** routing/capability/platforms.go:13-31无composite/ollama_cloud；docs/domains/gateway_policy_controls.md:54-85与目录27-46统一候选。公开别名/partial usage/凭据隔离等通用子项不能仅凭原实体删除排除；详正文与局限。 |
| #9581 | `74505a3caa` fix(websearch): close idle connections when evicting client cache | **E-CURRENT** search/provider.Executor使用共享httpclient，CloseIdle转共享池，无私有cache eviction要逐client关闭。 |
| #9575 | `a982aba133` feat(systemone): support extra.allowed_models for TypeSafe accounts | **E-POLICY** docs/domains/gateway_policy_controls.md:18-30,54-85,119-144；docs/interfaces/gateway_error_policy.md:19-26与model_catalog_and_marketplace.md。按本地分组/价卡/协议/错误契约重判，不机械恢复源耦合策略。 |
| #9656 | `1343e47eaf` fix(claude): accept default sampling values for Claude 5.6<br>`02d7e55b62` fix(codex): normalize MIME-type input modalities from upstream catalogs<br>`ac208dec96` fix(monitor): classify insufficient account balance as quota_or_balance (#9486) | **E-CURRENT** 三个commit分别Claude默认采样、remote MIME模态、monitor余额taxonomy；本地参数按属性处理、模态不取remote MIME、无source评分taxonomy。 |
| #9590 | `26bdd3b51d` fix(gemini): harden Interactions response_format billing, failure handling, and camelCase usage | **E-ABSENT** source改动专用平台/路由/worker/UI在tracked tree无对应；平台边界见routing/capability/platforms.go，source-independent子修复例外见正文。此结论不是所有相近功能测试通过。 |
| #9598 | `36b4beb300` fix(sidebar): honor channel visibility flags in simple mode | **E-SIMPLE** config/ignored_env.go:57；docs/domains/gateway_policy_controls.md:74-85。RUN_MODE退休且普通Key必须选组，不运行simple seed/shared pool/免结算。 |
| #9597 | `71351964ee` fix(billing): split independent image charges on token-priced generation | **E-POLICY** docs/domains/gateway_policy_controls.md:18-30,54-85,119-144；docs/interfaces/gateway_error_policy.md:19-26与model_catalog_and_marketplace.md。按本地分组/价卡/协议/错误契约重判，不机械恢复源耦合策略。 |
| #9596 | `d18bb7a1f2` fix(anthropic): evaluate beta policy for account connection tests | **E-POLICY** docs/domains/gateway_policy_controls.md:18-30,54-85,119-144；docs/interfaces/gateway_error_policy.md:19-26与model_catalog_and_marketplace.md。按本地分组/价卡/协议/错误契约重判，不机械恢复源耦合策略。 |
| #9661 | `11b2466098` fix(ratelimit): 429 兜底冷却不缩短已有的长冷却 | **E-CURRENT** SetRateLimited委托IfLater，持久写只有更晚reset更新；sourceSpark模型fallback无对应。 |
| #9644 | `6c968b5308` fix(pricing): resolve catalog aliases before fallback and apply target billing policies | **E-CATALOG** gateway/modeldisplay/httpapi/models_codex.go:65-146；models_gemini.go:32-86；docs/interfaces/model_catalog_and_marketplace.md:27-97。本地目录/属性资格生成，不读取源pinned manifest或静态文件。 |
| #9686 | `26a1caa8a8` fix(gateway): align OpenCode model discovery with shared simple-mode scheduling | **E-SIMPLE** config/ignored_env.go:57；docs/domains/gateway_policy_controls.md:74-85。RUN_MODE退休且普通Key必须选组，不运行simple seed/shared pool/免结算。 |
| #9688 | `d95608664c` fix(channel-monitor): 支持 base 以版本段结尾的 OpenAI 兼容端点（如火山方舟 /api/v3） | **E-MONITOR** tracked tree无source channel monitor组件/SQL；docs/interfaces/model_catalog_and_marketplace.md:393-404分组probe复用provider测试与URL构造；source模板/详情/评分/倒计时无对应。 |
| #9680 | `f3e5604c07` fix(gateway): send required session ID to Command Code | **E-ABSENT** source改动专用平台/路由/worker/UI在tracked tree无对应；平台边界见routing/capability/platforms.go，source-independent子修复例外见正文。此结论不是所有相近功能测试通过。 |
| #9675 | `f88c51e480` fix(accounts): release OpenAI force-probe cooldown on failed refresh | **E-CURRENT** 本地force越过普通snapshot throttle，无source独立force cooldown失败归还状态。 |
| #9702 | `23ff086a7a` feat(admin): 受限管理员 Key 支持只读查询 Claude 重置次数 | **E-ABSENT** source改动专用平台/路由/worker/UI在tracked tree无对应；平台边界见routing/capability/platforms.go，source-independent子修复例外见正文。此结论不是所有相近功能测试通过。 |
| #9703 | `8d3fac9b32` fix(usage): write compressed xlsx export in buffer mode to avoid V8 array limit | **E-CURRENT** 本地server CSV export task，不调用XLSX.write，浏览器V8大字符串修复无入口。 |
| #9729 | `60e6875381` fix(frontend): 充值优惠报价半分按四舍五入，与后端一致 | **E-POLICY** HEAD无bonus quote，但并行工作区正新增recharge_offer/rechargeOffer；旧credit已BigInt精确舍入，新增quote应由实现者按最终提交验证。 |
| #9755 | `8da4f8c477` fix: remove unused compat helper and close remaining SSE/image-billing audit gaps | **E-CURRENT** image_count_unmeasured因无zero-image waiver无对应；source SSE committed终态是独立修复，本地已有统一终态输出，需补子项说明。 |
| #9764 | `b3c101d3ec` fix(openai): complete account test model selection and passthrough handling | **E-CURRENT** 确认F1：Select auto只看options>5，ProviderTestModal creatable未searchable；0/1/5项无输入框，Node实值已验证；render key已覆盖，string value搜索尚缺。 |

## 附录 B：非空 remerge-diff 的 75 个合并提交

差异路径需单独审阅，不等同纯新功能。

| Merge source | subject | resolution paths |
| --- | --- | --- |
| `7b84bbc67a8ed68c8ad6119acc125988e640df3f` | fix(composite): reconcile CN reasoning policies with upstream main | backend/internal/handler/openai_gateway_handler.go |
| `9ff443cb3af8d850a14be0d6e314e277cdfbd5bf` | Merge pull request #9389 from r266-tech/feat/openai-request-filtered-failover | backend/internal/service/openai_gateway_forward.go |
| `49f25c4f010b9f7cf7ca62de9949c613fc12d3f6` | Merge pull request #8809 from Anankke/feat/chat-bridge-thinking-replay | backend/internal/pkg/apicompat/responses_to_chatcompletions.go |
| `adcae67237ba3b36877ef163742bff14fa5d4b11` | fix(composite): reconcile CN reasoning policies with upstream main | backend/internal/handler/composite_platform.go<br>backend/internal/handler/openai_chat_completions_reasoning_policy_test.go<br>backend/internal/service/openai_gateway_messages.go<br>backend/internal/service/openai_gateway_messages_anthropic_native_test.go<br>backend/internal/service/openai_reasoning_effort_policy.go<br>backend/internal/service/openai_reasoning_effort_policy_test.go |
| `26862c2ae6cb31c1f36631e722091379197fcb85` | Merge branch 'main' into fix/openai-account-bound-history-retry | backend/internal/service/openai_gateway_forward.go |
| `dbbc961583111e1b16e5ba1ca1b93d9d1b5034e6` | Merge upstream/main and align MIME whitespace handling | backend/internal/pkg/requestmodel/conflict.go<br>backend/internal/pkg/requestmodel/conflict_test.go |
| `5041f25cdf5d1fba74518202c9d958d4a1f8fb63` | Merge branch 'main' into feat/chat-bridge-thinking-replay | backend/internal/pkg/apicompat/chatcompletions_to_responses.go<br>backend/internal/service/gateway_forward_as_chat_completions_reasoning_details_test.go |
| `3caa977e591bbe5be1bdbc4782bf3f4ab73532ac` | fix(composite): reconcile CN reasoning policies with upstream main | backend/internal/handler/composite_platform.go<br>backend/internal/handler/openai_gateway_handler.go<br>backend/internal/service/openai_gateway_responses_chat_fallback.go<br>backend/internal/service/openai_reasoning_effort_policy.go |
| `59a0500f38b3ff65a3583695f8cba30d5b6f83ef` | fix(apicompat): reconcile chat audio input with upstream main | backend/internal/pkg/apicompat/responses_to_anthropic_request.go<br>backend/internal/service/chat_input_audio_test.go<br>backend/internal/service/gateway_forward_as_chat_completions.go<br>backend/internal/service/openai_gateway_chat_completions.go |
| `a6a9252fb509c2fad6a585b82e3c6f50adba50d6` | fix(openai): reconcile zero-image billing with upstream main | backend/internal/service/openai_gateway_usage.go |
| `0b90b613e2563c0cefdd70a392595d9efcfdbc63` | Merge branch 'main' into feat/chat-bridge-thinking-replay | backend/internal/service/gateway_forward_as_chat_completions.go |
| `ef50ba69e450ad42f604d5754c0fc7775ce29438` | Merge branch 'main' into feat/issue-9544-image-task-ttl | backend/internal/service/image_task.go |
| `46ecc6fb184617234bf6c601db1077081cdeab35` | Merge branch 'main' into pr/ws-sticky-session-rebinding | backend/internal/service/openai_gateway_scheduling.go |
| `8d3fcf3cce39c858c7d4fd7bfcda7c4475626eab` | Merge remote-tracking branch 'origin/main' into pr-8527 | backend/internal/service/account_test_service.go |
| `53708d6c13263bb0b62e003a9ebe6fc87604c580` | fix(composite): align reasoning ceilings with current GLM models | backend/internal/service/openai_gateway_messages_anthropic_native_test.go<br>backend/internal/service/openai_reasoning_effort_policy.go |
| `586fb9d83fcb27c8516eb03da921a16f71f9f744` | fix(composite): reconcile native Gemini routing with reasoning policies | backend/internal/handler/composite_pool_cn_reasoning_policy_test.go<br>backend/internal/handler/gateway_handler_responses.go |
| `4c99b20c4a7ba6cf15f43345f6a4058bf66d49f2` | fix(composite): preserve CN reasoning policies across pool attempts | backend/internal/handler/composite_platform.go<br>backend/internal/handler/composite_platform_pool_test.go<br>backend/internal/handler/composite_pool_cn_reasoning_policy_test.go<br>backend/internal/handler/gateway_handler.go<br>backend/internal/handler/gateway_handler_chat_completions.go<br>backend/internal/handler/gateway_handler_responses.go<br>backend/internal/handler/openai_chat_completions.go<br>backend/internal/handler/openai_gateway_handler.go<br>backend/internal/server/routes/gateway_composite_pool_policy_test.go<br>backend/internal/service/gateway_upstream_request.go<br>frontend/package.json<br>frontend/pnpm-lock.yaml |
| `c13b088059a5d347cc258de721326f396576d848` | Merge branch 'main' into feature/composite-ollama-unified | backend/internal/handler/openai_gateway_handler.go<br>backend/internal/service/gateway_scheduling.go<br>backend/internal/service/openai_account_scheduler.go<br>backend/internal/service/openai_composite_pool_scheduling_test.go<br>backend/internal/service/openai_ws_forwarder_support.go<br>frontend/src/components/account/CreateAccountModal.vue |
| `8baebfee07e915ccfd2b6de94f7478296b6f3647` | merge: sync upstream and retain DOMPurify 3.5.1 | frontend/pnpm-lock.yaml |
| `7aceae802524a0be148ba3b2aece48e824eb3918` | Merge upstream main and narrow OpenAI capacity-shed fixes | backend/internal/handler/failover_loop.go<br>backend/internal/handler/failover_loop_test.go<br>backend/internal/handler/openai_gateway_credential_failover_test.go<br>backend/internal/handler/openai_gateway_handler.go<br>backend/internal/service/account_model_mapping_signature_test.go<br>backend/internal/service/allocation_isolation_test.go<br>backend/internal/service/gateway_thinking_filter_precheck_test.go<br>backend/internal/service/gemini_text_delta_test.go<br>backend/internal/service/openai_compact_body_signal_test.go<br>backend/internal/service/openai_ws_v2_passthrough_adapter.go |
| `29f6ae68a61f09edf3b32afbd06f5428ef524594` | Merge origin/main into PR #9162 | backend/internal/service/gateway_model_availability.go<br>backend/internal/service/openai_gateway_model_availability.go |
| `aa25d20690305236354ee5eaddc4b86b91b3e0a5` | Merge origin/main into PR #9191 | backend/internal/service/content_moderation.go |
| `b20c5d0e78e3cf23d4a1a77c79babebbdb1fc196` | Merge remote-tracking branch 'origin/main' into pr9194 | backend/internal/handler/openai_page_context.go |
| `4e3b9b2e5f6b61a6988f6c56473ca7e3a066c1d3` | Merge branch 'main' into feature/composite-ollama-unified | backend/internal/service/openai_gateway_cc_pipeline.go |
| `cd65afc0fde849d7eced7928e4f897587effc8c4` | merge current upstream main into quota precision fix | frontend/src/components/account/__tests__/AccountUsageCell.spec.ts |
| `f9fba232a950403a80bf85f2f6952d0a938f5d7b` | Merge branch 'main' into feature/composite-ollama-unified | frontend/src/composables/__tests__/useModelWhitelist.spec.ts |
| `abe5903a1749c479a4b7eaa120f0719733ee7d26` | Merge main and use the upstream allocation test isolation | backend/internal/service/gateway_thinking_filter_precheck_test.go |
| `c6bf30817b28b5a0bfa3372e9f9b75acb2551c77` | Merge branch 'main' into feature/composite-ollama-unified | backend/internal/service/openai_gateway_cc_pipeline.go<br>backend/internal/service/openai_gateway_chat_completions_raw.go<br>backend/internal/service/openai_gateway_messages_chat_fallback.go<br>backend/internal/service/openai_gateway_ollama_cloud_cc_reasoning.go<br>backend/internal/service/openai_gateway_ollama_cloud_cc_reasoning_test.go<br>backend/internal/service/openai_gateway_ollama_cloud_max_tokens_test.go<br>backend/internal/service/openai_gateway_responses_chat_fallback.go |
| `06e7a2ed4bd045da457a349638f7e6801ac73ad5` | Merge branch 'main' into feat/declare-image-input-models | backend/internal/service/openai_codex_models_service.go |
| `e8e8557a25c9eb76562beb55c10ebefc3ee69bcf` | Merge branch 'main' into feature/composite-ollama-unified | backend/cmd/server/wire_gen.go<br>backend/internal/repository/custom_admin_key_review_test.go<br>backend/internal/server/api_contract_test.go<br>backend/internal/server/routes/custom_admin_key_group_models_test.go<br>backend/internal/server/routes/gateway.go<br>backend/internal/service/admin_service.go<br>backend/internal/service/admin_service_create_user_test.go<br>backend/internal/service/gateway_cache_compatibility_boundary_test.go<br>backend/internal/service/gateway_systemone_test.go |
| `3313acad75f5de4cf9106596e1798939216cae3f` | Merge upstream main and keep K3.1 Pro support | backend/internal/service/openai_oauth_model_support_test.go |
| `53fa92d0a6722f699302d0bb3ac0a8ffb4a7b34f` | Merge remote-tracking branch 'origin/main' into upstream/account-usage-auto-refresh | frontend/src/components/account/AccountUsageCell.vue<br>frontend/src/components/account/__tests__/AccountUsageCell.spec.ts<br>frontend/src/components/account/__tests__/AccountUsageCell.usageRefresh.spec.ts<br>frontend/src/utils/__tests__/accountUsageRefresh.spec.ts<br>frontend/src/utils/accountUsageRefresh.ts<br>frontend/src/views/admin/AccountsView.vue<br>frontend/src/views/admin/__tests__/AccountsView.lite.spec.ts |
| `e7354a91a13032fec45846cc0e1268346b378da6` | Merge remote-tracking branch 'origin/main' into codex/antigravity-local-usage-stats | frontend/src/components/account/__tests__/AccountUsageCell.spec.ts |
| `1cd583d501f3cdf490d04084e49addb98a0ea062` | Merge remote-tracking branch 'origin/main' into codex/antigravity-quota-precision | frontend/src/components/account/__tests__/AccountUsageCell.spec.ts |
| `ceffff8dd1e14895e9ad41ccab81079f2f158529` | Merge main (2af3f1e1) into composite-ollama-unified to track upstream | backend/internal/service/openai_gateway_usage.go |
| `02dea61bdb56c2d9b920f007c59708ce4a4d43b8` | Merge upstream main and retain upstream tool-schema allocation isolation | backend/internal/handler/openai_gateway_credential_failover_test.go<br>backend/internal/service/openai_responses_tool_schema_test.go |
| `fa8c944053159221d0abc61a8d9eb893fd3b7cac` | Merge upstream main and preserve precise quota display | frontend/src/components/account/UsageProgressBar.vue |
| `753e4c1be8b4a821dfe6d767ce330c5caebcdcc3` | Merge main (0.2.22) into composite-ollama-unified to track upstream | backend/internal/handler/gateway_handler.go<br>backend/internal/handler/gateway_handler_chat_completions.go<br>backend/internal/handler/gateway_handler_responses.go<br>backend/internal/handler/openai_gateway_handler.go<br>backend/internal/service/billing_service.go |
| `0aee6555b3d42e993b2d8e31e8cb35f96b62206d` | fix(apicompat): preserve effort-aware audio routing on current main | backend/internal/service/antigravity_compat_model_mapping_boundary_test.go<br>backend/internal/service/antigravity_gateway_compat.go |
| `e5e1162f424b09d037af65160f56f0d2a0afc4d9` | chore(apicompat): merge main into the native tool_search branch | backend/internal/pkg/apicompat/responses_to_chatcompletions.go |
| `7f3fe5bfde146f940aaad88e89f6e8944e1f5ceb` | Merge main into perf/scheduler-snapshot-coalesce | backend/internal/service/scheduler_snapshot_fallback_coalesce_test.go<br>backend/internal/service/scheduler_snapshot_service.go |
| `e6698f1ee09b472540061ae516881d466c3f1a29` | Merge upstream main and retain interleaved tool-result notice fix | backend/internal/pkg/antigravity/request_transformer.go<br>backend/internal/pkg/antigravity/request_transformer_test.go |
| `6532c098b002b445e774beaba6f8066336c0ee0e` | fix(apicompat): reconcile audio conversion with latest main | backend/internal/pkg/apicompat/chat_input_audio_test.go<br>backend/internal/pkg/apicompat/responses_to_anthropic_request.go |
| `6a2c744af36937ca9d89262cc801780da44e9499` | Merge main and reconcile overlapping Claude 5.2 pricing | backend/internal/pkg/claude/effort_catalog.go<br>backend/internal/service/billing_service.go |
| `5e227cb2b1e6d5c577129b2e9360878945442a97` | fix(apicompat): reconcile audio conversion with current gateway contracts | backend/internal/pkg/apicompat/chat_input_audio_test.go<br>backend/internal/pkg/apicompat/chatcompletions_to_responses.go<br>backend/internal/service/chat_input_audio_test.go<br>backend/internal/service/gemini_messages_compat_service.go<br>backend/internal/service/openai_account_scheduler.go |
| `661770bf34c1b8b5470a7ce7d67a192feb0c37f5` | fix(usage): reconcile Anthropic and OpenAI cache TTL accounting | backend/internal/service/billing_service.go<br>backend/internal/service/openai_cache_write_ttl_test.go<br>backend/internal/service/openai_gateway_service.go<br>backend/internal/service/openai_gateway_usage.go |
| `f6ea845c58266af39bcaef3181d9b8f9692d2772` | fix(openai): preserve configured GLM downgrade semantics | backend/internal/pkg/apicompat/anthropic_to_responses.go<br>backend/internal/service/openai_gateway_converted_reasoning_pricing_test.go<br>backend/internal/service/openai_gateway_messages.go<br>backend/internal/service/openai_gateway_messages_chat_fallback.go<br>backend/internal/service/openai_gateway_request_body.go<br>backend/internal/service/openai_messages_effort_policy_test.go<br>backend/internal/service/openai_reasoning_effort_policy.go<br>backend/internal/service/openai_reasoning_effort_policy_test.go |
| `a55ef06db7c7f4cbc1da9e8609c371eaf4704584` | Merge upstream main and retain its orphan allocation test isolation | backend/internal/service/openai_responses_orphan_precheck_test.go |
| `40fda7a7021bb2b8cfb9cc24b12e787d78f460d4` | test: isolate orphan allocation checks and format ws regression | backend/internal/service/openai_responses_orphan_precheck_test.go<br>backend/internal/service/openai_ws_v2_passthrough_lifecycle_test.go |
| `ae9af756db33dbb9db5fd87cab5122334bee564d` | Merge main (0.2.20) into composite-ollama-unified to track upstream | backend/internal/server/routes/gateway.go<br>backend/internal/service/gateway_anthropic_passthrough.go<br>backend/internal/service/gateway_upstream_request.go<br>backend/internal/service/openai_apikey_responses_probe_test.go<br>backend/internal/service/openai_gateway_messages_anthropic_native.go |
| `fdfadb244212f4fe80b6b8e289bf2be9d5e5d790` | Merge upstream main; classify WithBodyReadTimeout failures | backend/internal/config/config.go<br>backend/internal/config/config_test.go<br>backend/internal/handler/gateway_handler.go<br>backend/internal/handler/gateway_handler_chat_completions.go<br>backend/internal/handler/gateway_handler_responses.go<br>backend/internal/handler/gateway_systemone.go<br>backend/internal/handler/gemini_cached_contents_handler.go<br>backend/internal/handler/gemini_v1beta_handler.go<br>backend/internal/handler/grok_audio.go<br>backend/internal/handler/grok_media.go<br>backend/internal/handler/image_task_handler.go<br>backend/internal/handler/openai_alpha_search.go<br>backend/internal/handler/openai_chat_completions.go<br>backend/internal/handler/openai_embeddings.go<br>backend/internal/handler/openai_gateway_count_tokens.go<br>backend/internal/handler/openai_gateway_handler.go<br>backend/internal/handler/openai_images.go<br>backend/internal/handler/request_body_limit.go<br>backend/internal/handler/request_body_limit_test.go<br>backend/internal/handler/request_body_read_log.go<br>backend/internal/handler/request_body_read_log_test.go<br>backend/internal/pkg/httputil/body.go<br>backend/internal/pkg/httputil/body_read_error.go<br>backend/internal/server/http.go<br>backend/internal/server/middleware/group_model_allowlist.go<br>backend/internal/server/middleware/request_body_memory.go<br>backend/internal/server/middleware/request_body_memory_test.go<br>backend/internal/server/middleware/request_body_read_failure.go<br>backend/internal/server/request_body_idle_timeout.go<br>backend/internal/server/request_body_idle_timeout_test.go<br>backend/internal/server/request_body_read_timeout_test.go<br>backend/internal/server/routes/gateway.go<br>deploy/EDGE_SECURITY.md<br>deploy/config.example.yaml |
| `3bf2a375db1d6b2ceb347bb29950ac928aed40b9` | chore: reconcile upstream transcript and security fixes | backend/go.sum |
| `7f07bca99bd5ee14306f325772f2c72aa203d222` | Merge main and resolve Codex export model default | frontend/src/utils/ccswitchImport.ts |
| `5d8acd11d809415f5d7a6d52aa948ef9a9bbeab5` | Merge main (0.2.19+) into composite-ollama-unified to track upstream | backend/internal/handler/gateway_handler.go<br>backend/internal/handler/gateway_handler_chat_completions.go<br>backend/internal/handler/gateway_handler_responses.go<br>backend/internal/handler/openai_chat_completions.go<br>backend/internal/handler/openai_gateway_handler.go<br>backend/internal/repository/scheduler_cache.go<br>backend/internal/service/openai_account_scheduler.go |
| `aefeef9b8e057f32cfdb491ef2986bf493783582` | Merge main (0.2.19) into composite-ollama-unified to refresh PR #7114 | backend/cmd/server/wire_gen.go<br>backend/internal/handler/gateway_handler.go<br>backend/internal/handler/gateway_handler_chat_completions.go<br>backend/internal/handler/gateway_handler_responses.go<br>backend/internal/handler/wire.go<br>backend/internal/repository/custom_admin_key_review_test.go<br>backend/internal/server/routes/composite_platform_test.go<br>backend/internal/server/routes/custom_admin_key_group_models_test.go<br>backend/internal/server/routes/gateway.go<br>backend/internal/service/billing_service.go<br>backend/internal/service/composite_model_route.go<br>backend/internal/service/composite_platform_test.go<br>backend/internal/service/composite_route_resolver.go<br>backend/internal/service/gateway_anthropic_base_url_test.go<br>backend/internal/service/gateway_anthropic_passthrough.go<br>backend/internal/service/gateway_count_tokens.go<br>backend/internal/service/gateway_hotpath_optimization_test.go<br>backend/internal/service/gateway_service.go<br>backend/internal/service/gateway_upstream_request.go<br>backend/internal/service/gateway_usage_billing.go<br>backend/internal/service/openai_account_scheduler.go<br>backend/internal/service/openai_account_scheduler_test.go<br>backend/internal/service/openai_composite_pool_scheduling_test.go<br>backend/internal/service/openai_gateway_deepseek_input_image_test.go<br>backend/internal/service/openai_gateway_responses_chat_fallback_ollama_test.go<br>backend/internal/service/openai_gateway_scheduling.go<br>backend/internal/service/openai_ws_forwarder_support.go<br>frontend/src/components/account/AccountUsageCell.vue<br>frontend/src/components/account/__tests__/CreateAccountModal.spec.ts |
| `f532737de2bf63f3806e592914c2c9675b48ce84` | Merge branch 'main' into codex/management-mcp | backend/go.mod<br>backend/go.sum |
| `a0c827e97bf2fec80727773200e9803a3a02db84` | Merge upstream main and retain Kimi and Terra pricing | backend/resources/model-pricing/model_prices_and_context_window.json |
| `831238856c5f22a19256adf4e3231ba55399c552` | fix(apicompat): reconcile audio input with image generation gates | backend/internal/service/antigravity_gateway_compat.go<br>backend/internal/service/chat_input_audio_test.go |
| `3f4e13aaba9be9c714711ef5b897af335fb0d7ff` | Merge upstream main and resolve pricing comment conflict | backend/internal/service/billing_service.go |
| `a431e53f9e3da9097b1b9defc1f118553bd5b4fa` | Merge remote-tracking branch 'origin/main' into pr-8114 | backend/internal/service/gemini_chat_completions_compat_service.go |
| `8afd2abd979fa4bf657a73cbf0900bcebd95e812` | Merge remote-tracking branch 'origin/main' into contrib/gemini-4-argon-support | backend/internal/service/billing_service.go<br>backend/internal/service/pricing_service.go<br>backend/internal/service/pricing_service_test.go<br>backend/resources/model-pricing/model_prices_and_context_window.json |
| `9d5e63a598c827dde2d8b864ac7719125615bd82` | 合并 main 并解决 PR #7828 的测试文件冲突 | frontend/src/components/account/__tests__/EditAccountModal.spec.ts |
| `25af9b1dd211a6b2afe4db9e2c5fe4cf6da5a3b3` | Merge main (#7618 platform catalog + provider profile) into feature/composite-ollama-unified | backend/ent/schema/user_platform_quota.go<br>backend/internal/domain/constants.go<br>backend/internal/domain/platforms.go<br>backend/internal/domain/platforms_test.go<br>backend/internal/handler/admin/account_handler.go<br>backend/internal/handler/admin/channel_handler.go<br>backend/internal/handler/admin/group_handler.go<br>backend/internal/handler/admin/group_handler_platform_test.go<br>backend/internal/handler/gateway_handler.go<br>backend/internal/handler/openai_gateway_handler.go<br>backend/internal/model/error_passthrough_rule.go<br>backend/internal/model/error_passthrough_rule_test.go<br>backend/internal/server/api_contract_test.go<br>backend/internal/server/routes/gateway.go<br>backend/internal/service/account.go<br>backend/internal/service/account_header_override.go<br>backend/internal/service/account_service.go<br>backend/internal/service/account_test_service.go<br>backend/internal/service/admin_group.go<br>backend/internal/service/anthropic_apikey_auth.go<br>backend/internal/service/channel_service.go<br>backend/internal/service/channel_service_test.go<br>backend/internal/service/composite_platform.go<br>backend/internal/service/composite_platform_test.go<br>backend/internal/service/domain_constants.go<br>backend/internal/service/gateway_service.go<br>backend/internal/service/ollama_cloud_platform_routing_test.go<br>backend/internal/service/ollama_cloud_scheduling_test.go<br>backend/internal/service/openai_apikey_responses_probe.go<br>backend/internal/service/openai_gateway_count_tokens.go<br>backend/internal/service/openai_gateway_messages_anthropic_native.go<br>backend/internal/service/openai_gateway_scheduling.go<br>backend/internal/service/provider_profile.go<br>backend/internal/service/ratelimit_service.go<br>backend/internal/service/scheduler_snapshot_service.go<br>backend/internal/service/upstream_billing_probe.go<br>backend/internal/service/upstream_models.go<br>backend/migrations/242_ollama_cloud_platform.sql<br>backend/migrations/243_ollama_cloud_channel_monitor_provider.sql<br>backend/migrations/ollama_cloud_platform_migration_test.go<br>backend/migrations/ollama_typesafe_migration_compat_test.go<br>frontend/src/api/__tests__/settings.authSourceDefaults.spec.ts<br>frontend/src/api/admin/settings.ts<br>frontend/src/api/admin/users.ts<br>frontend/src/components/account/AccountUsageCell.vue<br>frontend/src/components/account/CreateAccountModal.vue<br>frontend/src/components/account/ModelWhitelistSelector.vue<br>frontend/src/components/account/__tests__/CreateAccountModal.spec.ts<br>frontend/src/components/account/__tests__/credentialsBuilder.platformCatalog.spec.ts<br>frontend/src/components/account/credentialsBuilder.ts<br>frontend/src/components/admin/user/UserPlatformQuotaModal.vue<br>frontend/src/components/admin/user/__tests__/UserPlatformQuotaModal.spec.ts<br>frontend/src/components/keys/UseKeyModal.vue<br>frontend/src/components/user/UserPlatformQuotaCell.vue<br>frontend/src/composables/__tests__/useModelWhitelist.spec.ts<br>frontend/src/constants/__tests__/platforms.spec.ts<br>frontend/src/constants/platformCatalog.builtin.json<br>frontend/src/constants/platforms.ts<br>frontend/src/types/index.ts<br>frontend/src/utils/keyGroupProviders.ts<br>frontend/src/utils/platformColors.ts<br>frontend/src/views/admin/ChannelsView.vue<br>frontend/src/views/admin/SettingsView.vue<br>frontend/src/views/admin/__tests__/channelPlatformOptions.spec.ts |
| `b68684271670b4b301abb9ca61a8fd41750c9448` | fix(gateway): sync main routing without widening responses retry | backend/internal/service/openai_gateway_chat_completions_test.go<br>backend/internal/service/openai_gateway_forward.go |
| `07d51a6aeff41824730aa8276afef150e3d03a03` | chore: sync upstream security updates | backend/cmd/server/VERSION<br>frontend/package.json<br>frontend/pnpm-lock.yaml |
| `5800abf1cb8fd30bea2273b47e2d72b2738cd1a7` | fix(models): preserve composite catalog isolation after base update | backend/internal/handler/gateway_handler.go<br>backend/internal/handler/gateway_models_test.go<br>backend/internal/service/composite_route_resolver.go<br>backend/internal/service/composite_route_resolver_test.go<br>backend/internal/service/gateway_service.go |
| `722553835832abea48163306a9874c194c65a862` | merge: sync Jev support with latest upstream main | frontend/src/api/admin/users.ts<br>frontend/src/components/admin/user/UserPlatformQuotaModal.vue<br>frontend/src/components/admin/user/__tests__/UserPlatformQuotaModal.spec.ts |
| `510b680fcac9badfde4659f924967fd9840414a7` | Merge upstream main and retain upstream scheduler test fix | backend/internal/service/openai_account_scheduler_canonical_quota_test.go |
| `afbe51abf8951a7df851fc897cf6a1b4cc33aa01` | Merge upstream main and retain string const enum intersection | backend/internal/pkg/antigravity/schema_cleaner.go |
| `29a36a10be0eee722c55f753150caff759fe8c66` | Merge upstream/main into feat/antigravity-gemini-3.8-flash | backend/internal/service/pricing_service.go |
| `ef891643e976c4f27a30725ce7dbb33afb5d6040` | merge(main): resolve antigravity toolConfig conflict for #6689 | backend/internal/pkg/antigravity/request_transformer.go |
| `2031c1d5ad91cdc4e381fd535b216e11ff770bb7` | fix(groups): merge main and resolve model allowlist conflicts | backend/internal/handler/gateway_handler.go<br>backend/internal/handler/gateway_models_test.go<br>backend/internal/handler/openai_codex_models_handler_test.go<br>backend/internal/service/group_model_allowlist.go<br>backend/internal/service/group_models_list.go<br>backend/internal/service/openai_codex_models_service.go |
| `d106b3b5a067eec3499ce246635ab3bae02e0ab8` | fix: resolve merge conflict with main and fix #6718 missing group parameter | backend/internal/service/openai_codex_model_metadata_test.go<br>backend/internal/service/openai_codex_models_service_test.go |
| `81ff9384cb6bcba37b070acaa1173b8bb09b582f` | fix(groups): merge main and resolve model allowlist conflicts | backend/internal/handler/admin/group_handler.go<br>backend/internal/handler/admin/group_handler_simple_mode_test.go<br>backend/internal/handler/openai_models_handler_test.go<br>backend/internal/service/group.go<br>backend/internal/service/openai_codex_models_service.go<br>backend/internal/service/openai_models_list.go<br>backend/internal/service/openai_models_list_test.go<br>frontend/src/views/admin/GroupsView.vue<br>frontend/src/views/admin/__tests__/GroupsView.columnSettings.spec.ts |
| `c0c4ce1ce6d04b9c1411a9f9982373a631d26469` | Merge upstream main and retain blank OAuth promo code regression test | frontend/src/components/auth/__tests__/EmailOAuthButtons.spec.ts<br>frontend/src/components/auth/__tests__/OAuthLoginSections.spec.ts |

## 可复核命令

```sh
git merge-base HEAD sub2api/main
git rev-list --no-merges ab99d56e9626e6cd731592dae8553c9758a0efa2..9440458c153348ee9e2d71c0092ce9a3903f3fc8
git show b3c101d3ec -- frontend/src/components/common/Select.vue frontend/src/components/admin/account/AccountTestModal.vue
git show ebf0168085 -- backend/internal/service/openai_account_runtime_block_fastpath.go
git show 88b7090a35 -- backend/internal/service/openai_gateway_passthrough.go
git show 6c140b8976 -- backend/internal/service/openai_gateway_request_body.go backend/internal/service/openai_responses_orphan_precheck.go
git show --remerge-diff dbbc961583
```

未执行实现修复或交付动作。结果供主任务重分台账及新增回归。
