# 旧 skip 提交复查证据

本文件保留 2026-12-30 实施前的静态复查证据，不代表最终迁移状态或完整测试通过。最终逐 commit 结果以 [复查表](sub2api-recheck-20261230.tsv) 为准；实现过程中行号可能变化。

审查日期：2026-12-30。审查范围严格为 `docs/pikeway/sub2api-ledger.tsv` 的 `result=skip` 390 条，按 PR 合并考察。未实施、未提交、未推送、未部署，未启动子代理。已读 AGENTS.md、project-doc SKILL、docs/index.md、development_workflow.md 及涉及的领域/接口文档。

原始审查基线 HEAD：`1123a1cf27f048855ff07fc5d18f3b76712eb7b0`；本地上游 main：`bc026cca91877a4a5d252628797b412952cbc54d`。所有 390 个源提交均可 git show；已对全部源提交扫描文件和补丁，逐项深读主要行为候选。**这不等于 390 条都完成了当前代码的语义等价证明。** 报告明确保留尚未核实部分。

审查中共享工作区出现大量其他执行者修改，本文证据来自读取时工作区；没有覆盖这些修改。没有运行测试、浏览器或真实上游实验。

旧台账中的“小众/客户少/没人需要/流量小”不是技术阻碍。下面把实际缺口与需要另行验证的项目分开。候选通常应移植行为到本项目模块，不能直接 cherry-pick 旧 service/repository 架构。

## A. 已核实存在实现缺口，可独立补迁移

| 源 commit（同 PR 可合并） | 行为及当前证据 | 预计修改边界与必要约束 |
| --- | --- | --- |
| `3f2f66f328` | 保存用户名期间的新输入会被迟到响应覆盖。`frontend/src/components/user/profile/ProfileEditForm.vue:65` 持有草稿，`:68` 无条件 watch 覆盖，`:85` 请求中输入未禁用。源补丁确实区分提交值、已保存值、后续草稿。 | 该组件及现有测试；保留当前 trim 与非空检查，覆盖保存期间继续编辑、恢复原名、外部干净更新。应优先修。 |
| `7320e7b70b` | 明确 `usage_limit_reached`、无 reset、无耗尽头时仍进入瞬时同号重试。`backend/internal/provider/provider/openai_429_observation.go:51` 只看窗口与 ParseUsageLimitResetTime；后者 `backend/internal/upstream/openai/usage_limit_error.go:44` 无 reset 返回 nil；CanRetryOpenAI429 接着开启 RetryWindowActive。 | provider disposition/parser、HTTP/SSE/WS failover 适配与定向回归。只依据结构化 type/code；无 reset 走现有有限冷却，不任意延长，提交输出后不重放。旧理由“Codex 未使用”失效且不能作跳过依据。 |
| `58f461b087` | 用户 Key 批量编辑缺失；`frontend/src/api/keys.ts:83` 只有单条 update，`:123` 无 bulk；`views/user/KeysView.vue` 无选择批改流程。源实现通过有界并发调用既有单 Key API，非放宽权限。 | KeysView、keys API、批改模态与 en/zh；必须适配个人/团队/复合 Key、订阅绑定、模型映射及请求上限，未勾选字段不写、部分失败保留失败选择。可仅前端新增，不必新造后端授权通道。 |
| `567ea21dc8` | 管理员多选用户删除缺失；UsersView 已有 selectedIds 和批量限额，删除仅单条。源提交有确认、逐个现有 DELETE、成功/失败计数。 | `views/admin/UsersView.vue`、既有 selection composable、词条和用例；保留单条删除自删/管理员/租户检查和明确确认。实现 UI 不等于执行删除，审查阶段无需实际删除账号。 |
| `3d6c207723` | 已有 bulk-assign，但无对既有订阅的批量 extend/reset_quota/revoke/restore。`backend/internal/billing/httpapi/admin_subscription_handler.go:232` 为批量发放，`:314` 与 `:356` 仍单条 reset/restore；SubscriptionsView 无多选批操作。 | billing 核心/HTTP/routes/MCP 操作目录、前端 API/表单/词条。每项事务、整批幂等、部分结果与重放一致；延期/缩短适配本项目当前订阅有效期与排队规则，不照搬旧 group subscription。PG 回滚/并发/重复请求测试必要。 |
| `57b7dbdc85` + `c19204289d` | 线下佣金提现登记缺失。`backend/internal/promotion/httpapi/affiliate_handler.go` 仅改邀请码/比例与查询；`promotion/affiliate.go`、`promotion/postgres/affiliate.go` 无离线提现，现有 transfers 页仅转余额记录。 | promotion 核心/PG/HTTP/MCP、affiliate transfers 页与新前向迁移。登记扣可用佣金并写提现流水，不给钱包加款；行锁、操作 ID 唯一/幂等须一起迁，不应漏掉 c192。真实 PG 验证余额不足和重复提交。 |
| `f6eeed3d5a` | 启停用户后整表重载仍存在：`frontend/src/views/admin/UsersView.vue:1823` 成功 `loadUsers()`；源修复只回写 status/updated_at，避免丢附属统计与滚动位置。 | UsersView 与测试；保留新字段，只更新状态字段；并发列表加载时重新验证，避免旧列表回填。不是纯视觉变更。 |
| `6be2403d7a` | 当前 `frontend/src/components/user/PlatformUsageBreakdown.vue:8` 是无可聚焦/点击语义的 Icon，`:24` 的提示框依赖 hover 并固定 left-full；手机与键盘无法可靠查看。 | 优先独立迁移该组件的按钮、aria-expanded、触摸展开和窄屏布局，使用当前统一金额与 Tooltip/UI token。DataTable 及 UsersView 的其余尺寸改动须逐处适配，不能整块替换。 |
| `f168dfea4b` | 实际是 iOS 主屏幕模式站内导航修复，不只是“安装外观”。`frontend/index.html:7` 没有 manifest，public 仅 robots/logo。 | index.html、品牌中性的 manifest；app 路径和嵌入交付核对。源码缺口已确认；iOS 实机效果未验证，交付时须浏览器/设备验证。 |
| `76efc52fb6` | 内嵌页打开按钮遮挡且不能移动。当前 `frontend/src/views/user/CustomPageView.vue:88` 固定 a；`:612` 固定右上角。源补丁使用 pointer capture、拖动阈值、边界钳制防误打开。 | CustomPageView 及测试，保留键盘打开、pointercancel、resize 清理、点击与拖动区分；当前 Markdown 模式不受影响。 |
| `1d4e0436e4` | 自定义页面无法关闭 open-in-new-tab 按钮，现有 CustomMenuItem 和 CustomPageView 无 hide 配置。 | `frontend/src/api/settings.types.ts`、site/content 菜单类型及 DTO、导航设置、CustomPageView、词条；仅页面显示偏好，不改变 iframe 权限与 URL 校验。 |
| `bf292550a6` | Exa 搜索适配缺失。`backend/internal/search/contract/types.go:15` 只有 Brave/Tavily；`search/config.go:51` 仅接受二者；`search/provider/executor.go:89` 仅两种分派。 | search/contract、provider/exa、配置校验、前端 `settings/WebSearchSettings.vue` 与类型；复用当前代理 fail-close、月额度原子预占/退额、取消和热替换，不复制上游 manager。 |
| `95b30750ba` | SearchApi 同样缺失，证据同上；源为正常凭据调用的独立搜索供应商。 | 同上新增 SearchApi 适配与 fixture；确保密钥不进日志，供应商响应大小有界。 |
| `783a0a9830` + `1bfe0d3728` | 独立 TypeSafe 审核引擎缺失。当前 `backend/internal/moderation/provider/audit.go` 只有通用 Bearer JSON executor，moderation/config/service 没有 engine profile；当前 Jev 推理平台不等于审核引擎。 | moderation 核心引擎契约、provider 适配、engine 独立配置/凭据池/阈值、PG 新迁移、HTTP/MCP、风险页；不得引入核心到具体 HTTP 的反向依赖。迁 1bfe 的草稿 Key 状态与默认阈值修复，不能宣称不同引擎分数天然等价；保留 NoMediaRetention、团队实际行为人和代理隔离。 |
| `1817a8428a` + `18182f1127` | 运维缺单请求输出 TPS 的 P5/P10/P50，现有 `ops_repo_dashboard.go` 只有 QPS/TPS 吞吐与时延分位；`ops_repo_token_stats.go:173` 仅按模型均值。平均速度不能替代尾部慢请求分布。 | Ops model、PG query、HTTP DTO、frontend ops API/header/词条。**不得照抄源 `output_tokens/duration_ms`**：按 docs/domains/routing_and_billing.md:431 的 `usage_logs.timings` 单次完成流式 TPS 取分位，原始请求分位不能平均小时分位；原始查询预算超时返回空。PG 数据集验证。 |
| `8decae9779` | 提供商今日统计与趋势缺错误计数。`provider/oauth_usage_values.go:21` WindowStats 无错误字段，`views/admin/providers/table/ProviderTodayStatsCell.vue` 只显示请求/token/费用，`usage/provider_stats.go` 同样缺失。 | provider 本地统计、ops 只读查询接口/PG（不能 usage 存储擅自跨越模块表边界）、装配、DTO、ProviderStatsModal/TodayStatsCell。明确“最终失败请求数”或“上游尝试数”，本项目有 ops attempts；不能把两者混算。监控未记录/查询失败用 null，不能假零；补错误独占日期。 |
| `ca39c9c097` | 当前选商失败仍将所有模型冷却折叠为 `model_rate_limited`，`gateway/provider/selection/generic.go:752` 仅 remaining，无 reason；日志行 `:630` 无显式 request_id。源 patch 有有界原因枚举与 request 关联，是诊断能力而非无意义日志。 | provider 模型冷却只读诊断契约、generic/compatible 选择诊断与日志测试；保持旧总计 token，按真实存储原因分组，未知为 other，不改变选号。 |
| `2106081510` | Cloudflare REST Messages 特定 URL 被无条件补 `?beta=true`。`gateway/provider/messages/requests.go:178,381,392` 及 `provider/provider/anthropic_test_execution.go:123` 仍这样拼接。源补丁实际处理被该 REST 端点拒绝的参数。 | 共享 URL 构造纯函数、生产/探针调用方，保留现有 URL allowlist/DNS/代理策略与其他 endpoint；仅精确端点适配，不扩大 host 资格。不涉及身份伪装。 |
| `489cfd5f4f` | 无关闭 OpenAI transport cooldown 的配置：`provider/provider/transport_health.go:64` 始终写进程块与持久停调；当前 config 无源开关。 | v4 config/defaults/validate、装配、TransportHealth 可选策略；默认行为保持，显式关闭仅该类网络停调，仍报告失败且不关闭 auth/quota/代理安全门禁。不能直接搬旧 config ENV 字段。 |
| `fe40612b80` | 不能明确关闭等待 SSE ping；`backend/internal/config/gateway.go:1215` 只许 5–30 秒。 | streaming 配置、队列等待所有 ticker 调用点、样例/升级键和 tests；明确 0=关闭，并确保 `NewTicker(0)` 不发生，保留现有默认值。 |
| `2a8cb088af` | Responses 跨协议最小 output floor 固定 128，`protocol/convert/dialect.go:31` 常量。源支持配置 0 不强抬。 | config → 装配 → conversion options/dialect 显式值，纯 protocol 不读 config/全局状态；保持 same-protocol Q2 和 loss 记账，分别覆盖 0、默认与自定义。 |
| `876f137d8f` | Antigravity Gemini 思考摘要无法交还上游默认：`protocol/codec/generatecontent/request_encode.go:1039` 在已知上游 schema 强发 includeThoughts；源增 opt-in omit 开关。 | Antigravity 配置/装配/目标 codec 选项，作用范围只限该目标；不能粗删所有 Gemini 字段或误改客户端显式参数。 |
| `ed3317d02b` | 为受信任自托管 Chat router 提供可选会话亲和头缺失；当前 `gateway/httpapi/exchange/openai_request_session_headers.go` 不具该 API-key Chat 显式开关。源功能以本地 API Key 隔离会话，不是冒充官方客户端。 | provider extra policy、gateway Chat 构包；默认关闭，仅管理员明确可信目的地、隔离真实会话信息，保留认证与受控 header 过滤。与身份伪装不混迁。 |
| `e8b19ae85b` | 多前端域密码重置缺失。`identity/httpapi/session_handler.go:650` 固定 GetFrontendURL，不按批准列表选择；`config/server.go` 单 FrontendURL。源按严格 Origin 匹配管理员 allowlist，未知 origin 回固定默认，非任意重定向。 | site/auth 配置契约、settings composite/DTO、identity HTTP 窄接口、前端设置及新增校验；必须精确允许 origin、不回显任意 Origin、保留带路径 base URL 与恶意输入回退测试。单实例不意味着只能一个前端域。 |
| `1afe5ffe35` | Codex 导出未设 live web_search。`frontend/src/utils/clientConfig.ts:276` TOML 没该项；ccswitchImport 复用 buildClientConfig，可统一。 | clientConfig 及 export 测试、说明；仅导出配置，不绕过模型工具能力或搜索额度门禁。无需迁入同 PR 的特殊 actor header。 |
| `fd880839f6` | 成本详情精度仍 6 位，`components/admin/usage/UsageTable.vue:1719` formatter 与图片分支 toFixed(6)。源提升为 8 位，减少低价小账单显示零。 | UsageTable 及 formatter 测试；保留本项目积分/USD 区分，必要时统一详细金额辅助函数而非逐项硬改。只是精度显示不应称“不能迁”。 |
| `1859519573` | 仓库**确实包含 Apple Container 官方脚本**，不能用“生产 Linux”证明不可迁。`deploy/apple-container.sh:261` 创建 network 时无可选 subnet，已有环境样例亦无字段。 | Apple 脚本/样例/指南/既有脚本替身测试；保留本 fork 新旧 stack ownership 检查和互斥。不需要运行生产容器。 |
| `8ea6cd527f` | 可独立加固更新器必须校验归档。当前 `ops/provider/binary.go:182` 缺 checksums.txt 直接提取；`.goreleaser.yaml:68` 本项目发布已有 checksum。上游 `9494105c7e` 回滚事实并不能证明本项目应接受未校验更新。 | ops/provider/binary.go、现有测试、维护错误文案/升级契约。先核对需要兼容的旧发行资产，若规定强制校验则缺失 fail-closed；不要迁纯回滚 `9494105c7e`。这里是防御完整性检查，不涉及密码分析。 |

## B. Grok #8339 应拆开重新迁移，不能统称“大面板”

已核实两个现存缺口：

1. `backend/internal/provider/grok_observed_models.go:96` 抓取结束在 `:144` 按 ID UpdateExtra；`:103` 未来 fetched_at 也视为新鲜，失败/空返回没有新的尝试状态。

装配 `provider/provider/grok_quota_factory.go:47` 的 `models.UpdateExtra = store.UpdateExtra`，存储 `provider/postgres/provider_patches.go:44` 无该观测的期望版本参数。迟到结果可能覆盖新观测，换账号/地址后旧结果还会写回。
2. 未提供 stale/source_changed/unknown、映射 listed/not_listed/unverifiable 诊断和可保留编辑草稿的 UI。当前 `provider/httpapi/management_model_sync.go` 的保存凭据同步与未保存预览已是较严格授权契约，不应照抄源允许的草稿覆盖。

建议将该 PR 的 skip 提交分三层：

- **已核实可独立补的观测正确性**：`6202da0f53`、`87266a7b18`、`41a6ff8ac1`。迁结构化观测、来源 scope、时间顺序合并及条件写；复用现有 CredentialVersion/UsageObservationVersion 等窄契约，SQL CAS 与调度 outbox 同事务。旧数据兼容、未来时间、空结果、失败不伪造新鲜、同账号 token 轮换与换身份分别验证。

注意源 872 的 expected snapshot CAS 本身不是完整 credential CAS，不能单独复制就声称身份保护闭环。
- **已核实缺失、可作为独立管理功能**：`d4136cea5e`、`bb11e83c44`、`60931bce31`、`ae5705da1d`、`0d374b2549`、`32c00d6e72`、`9534f1c089`、`c68d312372`，测试伴随 `635b835350`、`b1cb2eb1f3`。

边界：provider 只读诊断/HTTP/MCP + providers 编辑页，不据目录缺失自动拒绝请求，不让同步丢草稿，不把可见映射或管理员私有地址发给普通用户。
- **仅已核实源码与当前部分覆盖，尚未完成等价判定**：`7131b997ca`、`d01f2eb42c`。它们是 buffered SSE 跨事件模型冲突审计；

本项目 `upstream/openai/response_converted.go:148` 已有 nonTerminalConflict/terminal tracker，`protocol/response_model.go` 则使用 first/terminal，不完全同语义。必须逐条用源 fixture 对照 Grok native/converted/buffered 三路，不能直接说都缺、也不能直接说已覆盖。不得改变实际结算模型。

## C. 可迁移，但还没有完成独立性/等价/外部协议核验的项目

这些条目不能继续以“小众”结案；主执行者应继续核实。下列结论不是已验证实现方案。

| 源提交 | 已读到的实际行为、当前证据 | 尚缺的核验与修改边界 |
| --- | --- | --- |
| `874871a25a` + `6becd15b92` | Cline API-key Chat 聚合接入、ClinePass/credits/free 分钱包冷却与上游模型同步。当前平台矩阵无 Cline，可用通用 OpenAI API-key 做基本推理，但不等于余额/Pass 完整支持。 | 可正规增加 upstream/cline 及 usage adapter，需补 capability/provider validation/UI/catalog 与协议矩阵。官方端点/额度/许可/测试 fixture 尚未全部验证；不能只因原“not wanted”放弃，也不能把 #7618 平台表重构全搬。 |
| `e2939cd8fa` | Command Code 按模型分别使用 Messages/Responses/Chat，含 credits/组织/周期额度查询；源使用正常 API Key。当前矩阵无该类型。 | 大型跨模块平台适配，先验证官方 model/protocol 目录、组织钱包口径；遵守当前统一 modelrules 和未知价格规则。 |
| `aba34524f1` + `d099c06945` | Seedance Ark 正规 Bearer 视频任务创建/查询/删除接口，不是普通 Grok 视频修补。当前文档公开新视频任务仅 Grok。 | 要新增平台或独立能力、任务归属/账务/额度/URL 安全和目录声明；不能将 Ark 扮成 Grok。是否能由当前 video executor 复用尚未核实。 |
| `a1d5968b24` | Ollama 429 触发有界异步用量查询，确认耗尽窗口后精确恢复；当前已有 `provider/ollama_usage_service.go`、runtime、共享同 Key group，但没有 429 probe 接线。 | 可以适配到现有 usage 服务，是否可以完全用既有合法 API/已授权会话完成、如何避免新抓取压垮上游，需要核实；只有新鲜已验证窗口才触发 cooldown，不猜 reset。 |
| `110958f77a 23995d1dbe 471de8c39f 551797e24f 6995a6226d c6125d8d01 c6c2c0733f cde26d43f4 e5f75b7b02 04b0ac54d0 76981e526b` | #7114 大组含平台骨架、窗口/credit UI、快照投影、价格门禁与复合组特有代码；`8fd9b771c5` 实际仅 migration 测试 errcheck。当前 Ollama 是通用 provider+专用 usage，`usageview/ollama.go` 有窗口与余额文本，无 monthly_credit mode。 | 能独立考虑 c6c2 的月度 credit 展示与已有 usage projection，**不必增加整个平台**。复合组、数据库平台 CHECK 与强制无价保存门禁不能直搬；要逐 patch 分割。`16612cd6a7 db19b5616b 7e20400a82 fc9512ab6e` 为该组测试/注释，没有独立功能。 |
| `ae2735cdb6` | OpenCode 同 API Key 多 provider 共享、活动防抖/过期强刷，非仅 singleflight。当前 `provider/upstream_queries.go:186` flight key 含 providerID，因此不同 provider 仍不共用；通用 usage_monitor 有周期刷新但非该组活动调度。 | 旧台账“已 coalesced”不能证明等价。应比较 current monitor 的身份/代理隔离，再决定能否共享可公开 usage；不得拿掉 provider identity 导致跨账号/代理泄露。 |
| `e452e41e40` + `6b565e45a6` | OpenAI 生图按账号 1K/2K/4K 能力筛选，auto 分层/排队溢出及保持原 sticky。当前 images runner 已按统一 media attributes 校验目标尺寸，无该 provider extra。 | 先判断现有 model attribute 的 provider 适用规则能否表达账号档位（不是模型全局能力），再增加最小 provider policy；跨 HTTP/Responses/创作台必须一致。不能照搬独立四轮选号破坏本项目槽位/调度边界。 |
| `67dca9687e` | 按已启用周期选择小 SQL，库内 WHERE 复核防配置变更漏计，源有 PG 等价证据。当前 `billing/postgres/provider_quota_expressions.go` 仍单条大 SQL，并且已增加 monthly，源只日/周。 | 可以正规适配为三周期最多 8 类，必须验证交易顺序、monthly/DST/reset 与 stale hint fallback；没有本项目 PG 基准和全维度等价证据，不能仅据源 TPS 宣称收益或直接搬两布尔。 |
| `c15bfc71cf` | 跳过 Redis 中内容未变的 provider/meta 重写。当前 `scheduler/rediscache/snapshot.go:1111` encode 后 `:1124` 无条件 SET。 | 存在可复用优化空间，但要保留独立 last_used、bucket epoch/tombstone、源版本、两个 payload 原子关系；本轮未验证源 Lua 在本项目失序写场景安全性。 |
| `53002f677c` + `38b72d734e`、`9c32800986` | 进程缓存解码对象/写时复制、bucket 级合并加载/回源。当前 snapshot.go 每次 Decode，选择器设计每选择独立记录版本与可变执行副本。 | 不是“几号没收益”的结案项，但共享含凭据可变 Record 会违反独立性，需 immutable snapshot 或克隆边界重设计与 race/基准；尚无安全的直接迁法。 |
| `7e62731863 61e1afdd49 1546c0c18e 0c571e9e27 ade20f4e47 833cfcc2fb 5370e8d4ce 2c922cf496 0a6e46e98d` | 大 JSON/namespace/SSE 扫描与复制优化，部分源布局已经消失；本项目有 `gateway/requeststate/body.go` 验证 memo、`protocol/convert/exchange.go` reqOnce 与 IR 单管线。 | 需要在当前 benchmark 和 escape/memory profile 上找对应热点，不能用源“微秒”直接评价当前收益；其中含身份改写关联代码，仅普通解析/缓存/序列化部分可继续评估，不迁身份伪装/来源隐藏。 |
| `71ef577054` + `a8481f0dec` | 混合了普通 JSON/cache_control 优化与身份改写路径。 | 仅普通优化可独立重新测，涉及身份伪装的部分排除，不给实现建议。 |
| `d6e18dc29f b13f7fa3ce df6e20ce60 df9b9b2101` | 按 host opt-in 对大 JSON 请求 gzip，限制并发/体积/压缩收益，签名体跳过。当前 infra/httpclient 只有 Responses zstd，非等价通用 gzip。 | 需让 gzip 和现有共享压缩预算/重放/受控 Content-Encoding 一致，不能多造独立池或压缩 AWS 签名；未做上游兼容实验。df9 仅日志等级，无独立功能。 |
| `105c955c88` | Responses→Anthropic 默认映射的空白模型兜底。当前 API key/group/provider map 都有 trim 处理，但 codec RequestInfo 仍保留原始值。 | 本轮只核实当前入口与 mapping helper，未完整跑同 source fixture；不可继续用“Tiny edge case”结案，需转换路由回归确认是否已覆盖。伴随 `387ee20ed1` 是测试。 |
| `3abd646582` | Google 格式本地错误不带 type，补 Ops 分类并避免请求内容错误被旧上游上下文归到 provider。当前 `gateway/httpapi/ops_capture.go:826` 直接 NormalizeErrorType，未发现同名 local type 标记。 | 是可观测正确性，不能说仅标签无价值；需比当前 typed terminal/error contract 与 Gemini cachedContents 路径，验证后补最小分类来源，避免污染 SLA。 |
| `2d20707f16` | Pro/ProMax 具体 GPT-6.2 Ultrafast 资格与元数据，不只是 picker 文案。当前目录/加速从 modelrules/统一 metadata 推导，Codex 远程清单并不发布相同字段。 | 当前账号资格是否已在另一路完整实现尚未核实；不能按套餐名猜资格，须现有官方 grant 来源；不提供伪造 entitlement 的实现。 |
| `26798773cb` | Apple Container 在线更新可重启并持久化运行二进制，当前 Apple 脚本直接 exec、无 supervisor，而 restarter 仅退出等待外部 supervisor。 | 确有部署差距；源方案将二进制复制到 volume，和本项目 docs 的镜像/容器可写层更新规则不同，不能原样迁。需统一镜像 entrypoint/supervisor 与发布契约，故非小补丁。 |
| `8d88b66668`、`9f8b77a34e` | 基础选号标签/实际 retry budget 诊断。当前有 basic/advanced decision，但 basic 分支部分返回空 decision；确切缺字段未逐路核验。 | 应沿 selection result 与 attempt recovery receipts 补齐，不能整搬旧 handler 日志；尚未确认为当前缺陷。 |
| `3a1a37b7b9` | formatBytes 对 0.5 会计算负单位索引，纯函数缺陷仍在 `utils/format.ts:94`。当前调用只有容量/文件长度，无已证实 <1 的生产输入。 | 可独立修纯 formatter，但本轮未复现现有界面坏输出；不应以“不可能需要”取代函数有效域定义。若迁，仅 clamp 单位索引与边界测试。 |
| `188e3a9f90` | proxies API 的 array shape 校验缺失，当前 `api/admin/proxies.ts` 三个 getter 直接 return data。 | 正常后端保证数组；未复现不一致响应来源。可独立加返回值验证形成清楚错误，但不是已证实线上 bug。 |
| `266ac9c11b` | Ops error 详情时间/响应优先显示是信息检索体验，不是新业务逻辑。 | 可以按当前表列机制迁移，但未核实当前滚动/窄屏列与上游的等效性；不应强搬 style/class。 |
| `017cc62e41` | 注册确认密码确实缺失，当前 RegisterView 只有单密码与显示切换。 | 可前端独立实现；这是是否增加用户输入负担的产品选择，没有技术阻碍。若“全部迁”包括 UX，照需求迁即可，不得原理由继续假称不可迁。 |

## D. 已核实不应原样迁移／已有等效处理

- `1ee929e4b9`：只新增跨进程 channel cache pubsub；本项目单进程分组/价卡缓存与失效/outbox 契约不同，无该 ChannelService。不是待补业务能力。证据 docs/architecture/system_architecture.md 与 provider_scheduling_and_cache.md。
- `6d339ec93b`：源将 DB/snapshot 缺 cooldown 视作清除本地块，明确 fail-open。本项目 `provider/provider/transport_health.go:59` 保证存储失败仍本地停调，`runtime_block.go` 用 generation/fence 显式恢复。原样迁会推翻已定义故障语义；不是简单多实例补丁。
- `81fd853005 9dc4c40bff f5e4da5e72`：新增 LongStream profile 的调用链不属于当前 transport 架构；普通与指纹 HTTP2 已有 PING，`infra/httpclient/upstream_pool.go:567` 与 `:637`。源还改 10s/5s，本项目文档是 15s/15s；不应无证据变更参数。
- `b3ad9b67cf`：当前 `frontend/src/i18n/__tests__/userTranslationKeys.spec.ts:242` 校验用户字面 key，`:265` 全量 en/zh keys+placeholder parity，CI 跑全套测试。上游补丁的路径已重构且错误 key 不在当前。可考虑 build 单独门禁，但不是缺少 locale 全量一致性功能。
- `335fcdc1d6 b42157a725`：本项目插件为 tar.gz，`plugin/provider/package_files.go:126` 读取包存 stage 外、重命名 extracted 子目录；源 ZIP 被移目录中的读取句柄形态不存在。不能仅以生产 Linux 为由，但当前包结构确实不同。
- `b13200d7a1`：源强制给未 include_usage 的 Chat SSE 输出 usage，当前 `protocol/codec/chat/stream_encode.go:50` 明确遵守请求契约。账务并不依赖给客户端写 usage；原样迁会改公开协议。
- `a41163afde`：当前 `protocol/wirejson/request_validation.go` 递归拒重复 JSON key，关键协议字段拒大小写歧义；gateway/requeststate/body.go 的共享入口执行该校验，比仅 input_audio 才拒重复更强。保留现有强校验，不重复造上游 scanner。
- `451e720f91`：仅删除上游未使用的 wrapper，当前 IR convert 无该 wrapper。
- `552d1ab4bb`：源修 Messages→Responses 把外部 reasoning envelope 误当密文。当前 `protocol/convert/carriers.go:233` 裸未知标为 SchemeUnknown，`:513` 跨协议不保留；已经普遍丢弃无归属跨协议 token，毋须再加第三方前缀特判。未复验 same-protocol 第三方 envelope（源非此路线）。
- `8a34f1ecf3 b3eb7194c2 3b6095912c`：已核实源不只 cosmetic，但本项目用户侧无 `/settings/mcp`，只有独立 `/admin/mcp`，MCP OAuth 由 frontend_url 自动启用，未使用上游 MCP_PUBLIC_URL/mcp_enabled 开关。权限选择已用公共组件；不能原样套隐藏开关。

MCP 图标/长 ID 与审计筛选若要补，应以当前 admin 流程独立做 UX 检查；本轮没有证明同一坏行为仍存在。
- `97705d147e 24d77b3306 346a7dac02 7e75ee4b65`：拒 wildcard 与本项目 `provider/model_policy.go:145` 文档/执行能力冲突，原样迁会移除受支持功能。
- `9d5fb150b9 121a4cca17 3b95559788`：本项目所有账号已执行白名单，不提供 source 的 passthrough 默认绕过滤器；开关为多余兼容状态。证据 `provider/model_policy.go:54`。
- `43c1ca0148 796455c1c9`：源 Go fallback 添加中继 SiliconFlow 报价；当前只用统一目录、原厂过滤与管理员价卡，文档明确不按家族名借价。原样迁会破坏缺价拒绝及来源隔离，不能靠“没用硅基”作为唯一理由。
- `43768680d3 64e6c260cc`：源取消特定订阅型号长上下文附加费；当前按可配置价卡与统一目录，已有独立开关和时间快照，不应用上游单站售价政策。
- `8d57f461ca`：源恢复粘性换号强制缓存计费；当前所有协议按实测 cache token 口径、IR 一次归一化，不应再补强制缓存覆盖。
- `e2148a1813`：源改按耗时加权均值；当前 docs/domains/routing_and_billing.md:431 定义单次尝试 TPS，`ops_repo_token_stats.go:173` AVG 行级 TPS，与分组性能聚合的另一统计有意区分。改变口径需另命名指标，不能称等价 bugfix。
- `afa162bea9 1d71592084 386c4d9172`：源为自定义中继增加忽略 default 档位降级的计费选项。当前 `gateway/completion/normalize.go:139` 仅 OAuth 例外，明确普通 API-key 上游 lower tier 降价（领域文档 :105）。原样迁会允许对明确回报 standard 的请求按更贵档位扣用户款，不属于保持当前计费规则的独立迁移。
- `a9ff663387 8f8358cc67`：应用内月度备份归档与保留策略与本站外部备份职责不同；生产应用不新增每日全量备份。应在外部备份器评估独立归档和保留规则。
- `d2c2b46c9e 5ecfaa4837 325213ae66 8bc375b592 ab71e12ec4 8a07418c45 539a9c6ce7`：修改的是上游独立 batch-image/async-image-task/image-storage 服务；当前网关同步 Images + 本项目 creative worker 是不同生命周期。未发现上游同名任务存储；尤其 325 是 5ec 的回滚。

不能把这些修复直接塞入 creative 就宣称等价；若未来接该服务才有具体迁移对象。
- `18c42a29d2`：轻量 scheduler snapshot 已去 hydrated group graph，`scheduler/rediscache/codec/snapshot.go:121`，不应重复改兼容的完整快照 JSON。是否进一步压缩完整 payload 需独立版本评估。
- `89654873ff`：上游 map pointer+signature invalidation cache 已非当前模型策略结构；当前 model_policy/modelmap 以传入 snapshot 解析、没有该 modelMappingSignature。不要引入自定义非加密 hash 副本。
- `f7f1112cda daa7915749 7b879c56a6 82069ca8bc d85cebecc4`：版本已更新或依赖移除：Vue 3.5.42、source-map-js >=1.2.2、follow-redirects 1.16.2、parse5 8.1.1，前端不再依赖 xlsx；x/tools 0.53.0 高于源 0.50.0。不降级当前锁文件。
- `6a69dd051a`：修改本站管理员配置的审核与会话封禁豁免，不是绕过上游鉴权。此前按“禁止边界”排除的理由不成立；2026-12-31 已补实现管理员名单、actor 隔离与持久留证，核心/HTTP/SQL mock 和真实 PostgreSQL 回归通过。
- `0d2459d986`：涉及 Codex 自定义提供商的图片配置与 CCSwitch 导出。官方 Codex 实现和测试确认支持该能力标记；已补显式 API Key 图片扩展及 HTTP/WS 的完整 CCSwitch 导出，定向前端回归通过。
- `efda6f6fb0`：涉及 AI Studio 的工具历史签名兼容。Google 文档确认导入历史兼容占位符的用途；已补精确官方 HTTPS Chat 端点的缺失签名兼容，保留已有字段和调用 ID，其他目的地不变，定向后端回归通过。

## E. 范围边界与剩余核验

- `28d4425071 acc1a5502a 6e253aa163 8a64a77ef0 d7117ec5c3 f031a2691d 28ea73e229 b7d59d5dbe 6a6a9d2ee5`：虽然 result=skip，但都是 ask 基础 `73c3168ec3` 的 video_read 后续。依赖尚未实现的服务端录像托管、资源租约及媒体保留生命周期；本轮仍是工程缺口，不存在用户要求忽略 ask/deferred 的限制，也不能算作已核实不迁。

当前项目已有原生 video_read 功能不等于上游本地抽帧桥，后续需由主线程在基础裁决后核验。
- `8c4336eb58` 依赖 ask 基础 `a1c7be6e90` 的 DTO Localized，严格不处理基础裁决。
- `7de15113c7` 是搜索模拟排除 OAuth guard；当前 ProviderMode 只让 API-key 改模式，但 ResolveSearcher 本身不校验 provider 类型。还要核对调用方是否已把 OAuth 排除，**尚未核实完整等价**，不可照旧一句“基础功能 skipped”结案。
- 标注 superseded 的条目：本轮已读 source patch，但没有逐一对 replacement 与当前执行路径全部跑 fixture，分组清单会明确标为“替代关系待执行核验”。上游后续替代不是自动证明本项目 have。
- 纯测试/fixture/style/doc/metadata 类已核实文件范围或生产改动不改变控制流；这只证明无独立运行时功能可迁，不证明测试场景已在本项目覆盖。相关基础功能迁移时仍应翻译其断言。

## G. 汇总前追加核实（以下状态优先于前文的初筛状态）

这部分记录最后一轮对“只是文案/已有普通并发限制”的重新核查，避免初筛备注把真实行为遗漏。

### 新增已核实可独立补迁移

- **`2e3c2cf592`**：`frontend/src/i18n/locales/en/admin/providers.ts:1226` 仍显示“Other errors will return 500”，`components/provider/form/CustomErrorCodesFields.vue` 使用该文案。

源补丁解释 custom error codes 仅过滤常规账号错误处理，重试/换号和最终响应另由规则决定；当前 `gateway/httpapi/exchange/openai_response_stream_errors.go:205` 也分别做健康与 failover。可仅修 en/zh 这项误导说明，不要复制旧平台路径或改错误处理逻辑。
- **`65be27787c`**：不只是静态 warning text；源加同 provider 一分钟内重复手动刷新的非阻断提醒。当前 `views/admin/providers/ProvidersView.vue:2242` handleRefresh 无节流提示记录，`table/ProviderActionMenu.vue` 无对应提示。

可加 UI 提醒与测试，保留后台 OAuth coordinator 的单次轮换/幂等，不能用提示替代服务端并发保护；文案不要武断声称本项目已确认存在 token race。
- **`46a50202f1`**：当前 `gateway/inference/httpapi/handler.go:99` AlphaSearch 在 `:123` 直接 acquireUser，确实没有**专门在共享用户槽/资金前排队**的每用户搜索上限。源上限可防高并发用户的搜索突发占满其常规调用资源，已有普通槽不能替代。

边界：inference HTTP 请求协调、scheduler 资源原语、config/defaults/validate/装配、tests；认证 userID 作键，有界排队、取消/超时与释放清理，不能引入未登记新信号量库或把搜索会话 ID 当用户。默认值需按本项目约定明确，不要无意影响 DeepSeek 独立工具入口。
- **`7de15113c7`**：已继续追完当前调用链。`gateway/httpapi/exchange/unified_text_executor.go:160` 把 OpenAI Responses 目标判为 compatible，Messages 源在 `:165` 先调用 EmulateSearch；

`messages_executor.go:71` 与 `gateway/provider/messages/search.go:27` 无 OpenAI 非 API-key 排除；

ProviderMode 对 OAuth 返回 default，`searchtools/emulator.go:200` 仍可按 group flag 放行，而 `routing/group_routing_policy.go:256` 仅查该 platform bool。故 guard 是当前实质缺口，可独立补，**不必裁决旧 ask 基础提交**。

边界为上述执行/搜索资格层与回归，确保 OAuth native search 保留、API-key 显式模拟不受损。前文 E 的“尚未核实”已被本条取代。

### 其余剩余生产提交的明确分类

- `32bf3d0f33`：源纠正 Grok 自动跨品牌模型改写默认值说明；当前 `settings/httpapi/composite_update.go:207` 明确该设置已移除，要求显式 model_mapping。没有可套用的旧提示，不恢复自动改写。
- `58e6e6b325`：源“Processed→Async processed”可仅作为文案改进；当前 `moderation/queue.go:290` 定义 worker 计数，风险页显示“Processed”。没有运行时功能缺口；若要求全部文案也迁，可改 en/zh，但不影响统计值。
- `155b83badb`：源只在 Ultra Fast 文案补 service_tier=ultrafast，当前已有独立档位规则/翻译结构，不能将含旧固定日期倍率/套餐声明整段搬入。无独立运行时行为。
- `64331a9792`：源改 Google 产品展示名及 i18n。当前 provider 表单/词条仍称 Vertex；可按产品需求单独更新品牌文案，不能当修复或直接采用源建议“分独立组”覆盖本项目混合组能力。官方更名是否仍有效未外网核验。
- `3b89cc08dd 3f8eea0807 c063a4016e 8ac2936a3d c556aee8fd`：源是平台表/profile/端点/分派架构收敛。当前 `routing/capability/platforms.go` 有核心平台清单，`provider/modelrules`、统一协议路由与严格架构依赖取代旧网关族；不能引入旧 domain/service profile 作为第二套来源。

没有从这些 diff 中确认必须新增的独立业务行为；随新平台支持取能力契约而不是搬旧重构。
- `7ffa38a8ae`：含有实用的生成式平台表单，但其修复的“平台限额只列 5 个平台”已经由当前 Pikeway 后端枚举平台+前端返回清单实现；MiniMax 默认地址当前 `components/provider/form/providerEndpoints.ts:346,363`、EditProviderModal/defaultBaseUrl 与 hydration 走同一默认函数。

源生成 catalog 的余下行为是不同架构的扩展方式，不能直接合入放宽 ProviderPlatform 为任意 string。已确认特定旧 bug 有等效处理，通用平台表单扩展仍可作为未来架构工作，不算本轮缺失 bug。
- `eefa7dd9dc`：源删除 user_platform_quotas/composite_model_routes 的 CHECK 并改应用校验。当前无那两张旧业务表/Ent schema，Pikeway 用户平台限额 `pikeway/platform_quota.go:193` 按 capability.ProviderPlatforms 校验；不引入无对象的 DROP 迁移。
- `5f93bb3b3f`：上游 lint/CI Go 1.27.2 支持；当前独立 go1.27.5 与架构门禁，不同 workflow，非缺失产品行为。
- `b669dc6daf e95e9eb748`：只把特定上游用例接到 FRONTEND_CRITICAL_VITEST；当前 CI 跑完整 Vitest，没有该上游 critical 列表，无需复制路径。
- `ffd26af507`：仅测试、gitignore 和上游图片操作手册；已有图片执行矩阵/工具链，不独立迁其工程门禁。
- `aae31c7438`：源把工具媒体改嵌 functionResponse.parts。当前 `protocol/codec/generatecontent/legalize.go:27` 明确重排 functionResponse 后把媒体放 sibling user parts 并记 LossMediaRelocated。源行为不符合本项目当前转换契约，不直接迁；如要更强同源往返，需要另做协议演进与语料证据，不能说现在完全丢媒体。
- `2101f4f940`：已读是整套 per-user lane+ApplyBatch 结算，不是小 SQL。当前 PG settlement 涉及 payer/actor/team、多订阅分配、任务预占/补扣与 fingerprint，源锁序/批内结果不覆盖这些合同。可研究本项目 combiner，但尚未证明批处理与逐条等价，归 C，不接受“流量小”作为永久拒绝理由。

### 对已覆盖结论的收紧

`a41163afde`：前文 D 认为共享 wirejson 完全更强，这个说法过强。已确认**完全相同键名重复**会拒绝，标准协议字段也有 case 校验；

但 `wirejson/request_validation.go:473` 对 content 下 input_audio.data/format 落 exact-only，scopeMessageContentBlock 未注册 input_audio/file 等全部源识别字段。

当前 codec/jsonv2 的 casing/unknown 保存与旧 encoding/json 不同，尚不能证明所有大小写变体等价，**改列 C，须用源 audio fixture 核对纯 Chat、Responses 转换与 native passthrough 后再结案**。这不影响 A 中其他已经定位的候选。

## F. 逐 commit 分组清单

以下覆盖本次范围全部 390 条；已纳入 G 的追加核实。A/B 是建议实施候选，C 与替代关系组仍须继续核验，不能将“不能直搬”写成“无需迁移”。F 不含独立生产功能，不等于测试覆盖已经等价。

分组数量：

- A 已核实补迁移候选：35 条
- B Grok 观测/诊断可迁（须按当前架构适配）：13 条
- C 已识别行为但尚需当前等价/独立性核验：55 条
- D 已核实已有等效处理/原样迁移冲突：50 条
- D 原排除理由不足，待契约核实：3 条
- E 依赖 ask 基础功能，本分支不裁决：10 条
- E 源替代/回滚关系已见，当前最终行为仍需核验：22 条
- F 无改动的 CI retrigger：3 条
- F 版本/赞助/文档/CI 资产，不对应应用功能：73 条
- F 纯测试/fixture，无独立生产行为（场景覆盖尚未逐条证明）：92 条
- F 风格/注释/构建接线/旧架构整理，无已确认的独立功能：34 条

### A 已核实补迁移候选

| commit | PR | 源提交主题 |
| --- | --- | --- |
| `1859519573` | #6513 | feat(deploy): support optional Apple network subnet |
| `58f461b087` | #6691 | feat(keys): add bulk editing to API key management |
| `76efc52fb6` | #6706 | feat(custom-page): make the open-link button draggable |
| `1d4e0436e4` | #6847 | feat(settings): allow hiding the custom page open button |
| `fd880839f6` | #6843 | fix(usage): show eight decimal places in cost details |
| `567ea21dc8` | #6913 | feat(admin): support deleting selected users |
| `3d6c207723` | #7091 | feat: 支持订阅管理批量操作 |
| `57b7dbdc85` | #7282 | feat(affiliate): 提取记录支持登记线下提现 |
| `1bfe0d3728` | #7387 | fix: sync draft audit key status and threshold defaults |
| `783a0a9830` | #7387 | feat(content-audit): add independent TypeSafe engine profiles |
| `f6eeed3d5a` | #7369 | ui(users): 禁用/启用用户后原地更新该行 |
| `c19204289d` | #7282 | fix(affiliate): 线下提现登记按 Idempotency-Key 幂等 |
| `1817a8428a` | #7911 | feat(ops): show per-request output TPS percentiles |
| `18182f1127` | #7911 | style(ops): align output TPS tooltip indentation |
| `3f2f66f328` | #7903 | fix(profile): preserve username edits made during save |
| `2a8cb088af` | #8094 | feat(apicompat): configure minimum output token floor |
| `1afe5ffe35` | #8380 | fix(frontend): enable live web search in Codex exports |
| `2106081510` | #8420 | fix(anthropic): omit beta query for Cloudflare REST messages |
| `489cfd5f4f` | #8543 | feat(openai): allow disabling transport error cooldown |
| `fe40612b80` | #8678 | fix: allow disabling concurrency wait pings |
| `bf292550a6` | #8801 | feat(websearch): add Exa as a web search emulation provider |
| `8ea6cd527f` | #7672 | fix(update): require checksum verification before installing update |
| `8decae9779` | #9064 | feat(accounts): show upstream error counts in today stats and usage trend |
| `876f137d8f` | #9076 | feat(antigravity): let upstream choose Gemini stream summaries |
| `ed3317d02b` | #9190 | feat(openai): let API-key accounts send an isolated session ID on Chat Completions |
| `ca39c9c097` | #9231 | fix(observability): attribute selection model cooldown failures by reason |
| `6be2403d7a` | #9254 | fix: prevent overflow in mobile user management |
| `f168dfea4b` | #9430 | fix(web): 修复 iOS 主屏幕网页应用站内跳转打开二级页面的问题。 |
| `95b30750ba` | #9543 | feat(websearch): add SearchApi as a web search emulation provider |
| `7320e7b70b` | #9661 | fix(openai): 额度耗尽但无重置时间时直接换号 |
| `e8b19ae85b` | #9722 | feat(auth): support frontend URL allowlist for multi-domain password reset links |
| `7de15113c7` | #8080 | fix(openai): exclude OAuth accounts from web search emulation |
| `2e3c2cf592` | #7773 | fix(i18n): correct the custom error codes warning text |
| `65be27787c` | #8902 | feat(frontend): warn on frequent manual token refreshes |
| `46a50202f1` | #9662 | fix(openai): bound per-user alpha search concurrency before shared admission |

### B Grok 观测/诊断可迁（须按当前架构适配）

| commit | PR | 源提交主题 |
| --- | --- | --- |
| `0d374b2549` | #8339 | fix(grok): 精简目录诊断并按需展开详情 |
| `32c00d6e72` | #8339 | fix(grok): 诊断文案不再读取继承属性 |
| `41a6ff8ac1` | #8339 | fix(grok): 对齐手动同步与后台目录观察 |
| `60931bce31` | #8339 | fix(grok): 展示模型目录诊断并保留编辑草稿 |
| `6202da0f53` | #8339 | fix(grok): 统一模型目录解析与观测状态 |
| `635b835350` | #8339 | fix(grok): 让旧后台观察测试走 CAS 持久化 |
| `87266a7b18` | #8339 | fix(grok): 原子保存模型目录观测快照 |
| `9534f1c089` | #8339 | fix(grok): 提高删除图标对比度并补齐同步按钮 Label in Name |
| `ae5705da1d` | #8339 | fix(grok): 同账号刷新不再卡住目录同步 |
| `b1cb2eb1f3` | #8339 | fix(grok): 补齐取消与调用方事务的回归断言 |
| `bb11e83c44` | #8339 | fix(grok): 裸别名无法核验且自定义 ID 保留大小写 |
| `c68d312372` | #8339 | fix(grok): 未知目录详情改为历史标题 |
| `d4136cea5e` | #8339 | fix(grok): 提供账号模型目录差异诊断 |

### C 已识别行为但尚需当前等价/独立性核验

| commit | PR | 源提交主题 |
| --- | --- | --- |
| `017cc62e41` | #6654 | feat(auth): require password confirmation during registration |
| `188e3a9f90` | #6836 | fix(proxies): reject malformed list responses |
| `266ac9c11b` | #6845 | fix(ops): prioritize time and response in error details |
| `7e62731863` | #6783 | perf: reduce allocations for large Responses image payloads |
| `26798773cb` | #6902 | fix(deploy): support web updates with Apple container |
| `a1d5968b24` | #6769 | feat(ollama): async rate-limit reset for Ollama Cloud usage windows |
| `aba34524f1` | #7247 | feat: support native Seedance Ark video task API |
| `d099c06945` | #7247 | fix: resolve Seedance lint and gRPC security checks |
| `8d88b66668` | #7427 | fix(openai): 补齐非高级调度选号决策标签 |
| `ae2735cdb6` | #5616 | feat(opencode): 用量窗口支持同 Key 组共享、活动防抖与超窗强刷 |
| `3a1a37b7b9` | #7721 | fix(ops): retain byte units for sub-byte throughput |
| `110958f77a` | #7114 | feat(platform): add ollama_cloud platform skeleton |
| `23995d1dbe` | #7114 | fix(composite): restore merge-authored ollama_cloud admission lost in linearization |
| `471de8c39f` | #7114 | fix(migrations): 合并 ollama_cloud 平台约束迁移为 242 |
| `551797e24f` | #7114 | feat(ollama): platform-ize ollama_cloud usage service |
| `61e1afdd49` | #7910 | perf(openai): lazily rebuild input when stripping namespaces |
| `6995a6226d` | #7114 | feat(billing): gate unpriced ollama cloud models at save and request time |
| `c6125d8d01` | #7114 | feat(models): give ollama cloud a default model list |
| `c6c2c0733f` | #7114 | feat(usage): expose ollama cloud quota mode and monthly credit |
| `cde26d43f4` | #7114 | fix(migrations): 912 恢复 ollama_cloud 平台 CHECK |
| `e5f75b7b02` | #7114 | fix(ollama): enforce the ollama cloud model whitelist at runtime |
| `105c955c88` | #7618 | fix(gateway): /v1/responses 转 Anthropic 时统一以去空白的请求模型兜底映射 |
| `387ee20ed1` | #7618 | test(platform): 补录制路由基准与平台约束迁移防护 |
| `874871a25a` | #7618 | feat(platform): 接入 Cline 平台 |
| `e2939cd8fa` | #7618 | feat(platform): 接入 Command Code 平台 |
| `3abd646582` | #8006 | fix(ops): Gemini 原生路由的网关本地错误按错误类型归类 |
| `38b72d734e` | #8251 | fix(ratelimit): 模型限流快照写入改为写时复制 |
| `53002f677c` | #8251 | perf(scheduler): 调度快照解码结果常驻进程内存 |
| `67dca9687e` | #8269 | perf(billing): 账号配额累加按已设置的周期维度选择语句 |
| `7131b997ca` | #8339 | fix(grok): 补齐聚合路径跨事件模型冲突 |
| `d01f2eb42c` | #8339 | fix(grok): 固定聚合前序模型审计并跳过非 Grok |
| `6b565e45a6` | #8462 | fix(openai): 生图尺寸溢出选号后按首轮前的绑定处理会话粘性 |
| `e452e41e40` | #8462 | feat(openai): 生图账号按 1K/2K/4K 尺寸档位分流 |
| `1546c0c18e` | #8653 | perf(gateway): skip JSON decode for forwarded Anthropic stream events |
| `71ef577054` | #8667 | perf(gateway): trim per-request JSON work on the Anthropic request path |
| `a8481f0dec` | #8667 | test(gateway): satisfy errcheck in request JSON tests |
| `9c32800986` | #8833 | perf(scheduler): 调度快照加载与数据库回源按 bucket 合并，减少大分组选号的整组复制 |
| `ade20f4e47` | #8816 | perf(gateway): 请求体热点路径改用零拷贝读取，减少整段解码与复制 |
| `0c571e9e27` | #8868 | perf(service): parse the gateway request body with a single root walk |
| `833cfcc2fb` | #8862 | perf(gateway): skip the cache_control TTL walk when no 1h breakpoint exists |
| `2d20707f16` | #8906 | fix(openai): honor GPT-6.2 Ultrafast entitlements by Pro plan |
| `c15bfc71cf` | #9195 | perf(scheduler): skip rewriting unchanged accounts in scheduler cache |
| `2c922cf496` | #9241 | perf(openai): 合并大请求体入口与转发链路的重复扫描和校验 |
| `04b0ac54d0` | #7114 | fix(scheduler): 补齐 ollama_cloud 快照投影字段与用量更新后的调度缓存同步 |
| `76981e526b` | #7114 | fix(repository): 对齐 ErrTxStarted 分支调度快照同步（兼容 testEntTx 夹具） |
| `b13f7fa3ce` | #9261 | fix(config): register default for upstream_gzip_request_hosts |
| `d6e18dc29f` | #9261 | feat(gateway): add opt-in gzip compression for upstream JSON request bodies |
| `df6e20ce60` | #9261 | test: check Close errors in gzip request tests |
| `df9b9b2101` | #9261 | log: report successful upstream gzip compression at info level |
| `9f8b77a34e` | #9287 | fix(observability): report the effective same-account retry budget |
| `6becd15b92` | #9474 | fix(cline): include ClinePass models when syncing upstream models |
| `0a6e46e98d` | #9558 | perf(gateway): reduce repeated body copies in JSON array rewrites and align outbound tier extraction |
| `5370e8d4ce` | #9555 | perf(openai): avoid repeated parsing on large WS requests |
| `a41163afde` | #7861 | fix(apicompat): reject ambiguous audio input without losing text compatibility |
| `2101f4f940` | #8816 | perf(billing): 同一用户的扣费按用户通道合并结算，消除余额热点行排队 |

### D 已核实已有等效处理/原样迁移冲突

| commit | PR | 源提交主题 |
| --- | --- | --- |
| `1ee929e4b9` | #6235 | fix: broadcast channel cache invalidations |
| `6d339ec93b` | #6320 | fix: honor persisted cooldown when dropping in-process account blocks |
| `81fd853005` | #6281 | feat(upstream): add HTTP/2 PING keepalive for long LLM generation streams |
| `9dc4c40bff` | #6281 | test(upstream): align HTTP/2 keepalive tests with long-stream profile API |
| `f5e4da5e72` | #6281 | style(upstream): gofmt http_upstream_profile.go |
| `b3ad9b67cf` | #6684 | fix(i18n): fail builds on missing locale keys |
| `335fcdc1d6` | #6775 | fix(plugin): 提交插件包前先关闭 ZIP 读取器 |
| `b42157a725` | #6775 | test(service): 修正 Windows 下两例环境相关用例 |
| `d2c2b46c9e` | #7073 | fix(batch-image): 修正批量生图账号优先级排序方向 |
| `5ecfaa4837` | #7110 | fix(batch-image): scope access cache to the current user |
| `325213ae66` | #7148 | Revert "fix(batch-image): scope access cache to the current user" |
| `a9ff663387` | #7288 | feat(backup): 支持月度归档与独立保留策略 |
| `b13200d7a1` | #7380 | fix(gateway): forward received chat stream usage |
| `8f8358cc67` | #7288 | fix(backup): 关闭月度归档后不再改写旧归档的保留份数 |
| `8bc375b592` | #7723 | fix(batch-image): allow access lookup retries after request failures |
| `f7f1112cda` | #7810 | fix(deps): update Vue and source map security patches |
| `daa7915749` | #7810 | fix(deps): update SheetJS past expired security exceptions |
| `d85cebecc4` | #7618 | fix(ci): 升级 schema 导入器支持 Go 1.27.2 导出格式 |
| `43768680d3` | #8036 | fix(billing): 取消 GPT-6.1 Sol 订阅长上下文附加费 |
| `451e720f91` | #7861 | fix(apicompat): remove unused conversion wrapper |
| `ab71e12ec4` | #8223 | fix(images): 异步生图转存的图片下载与同步回填策略对齐 |
| `89654873ff` | #8250 | perf(account): 模型映射签名改为与遍历顺序无关、零分配 |
| `64e6c260cc` | #8365 | fix(billing): exempt GPT-6.1 Terra subscriptions from long-context surcharge |
| `552d1ab4bb` | #8386 | fix(apicompat): skip foreign CC Switch reasoning envelopes |
| `8a34f1ecf3` | #8389 | fix(frontend): use the MCP logo and hide MCP when disabled |
| `b3eb7194c2` | #8389 | fix(frontend): truncate long MCP client IDs |
| `7b879c56a6` | #8174 | chore(deps): update follow-redirects security patch |
| `43c1ca0148` | #7540 | fix(billing): 为硅基流动 Qwen3-Embedding 系列补兜底定价 |
| `796455c1c9` | #7540 | fix(billing): 为硅基流动 Qwen3-Reranker 系列补兜底定价 |
| `24d77b3306` | #8736 | Add English whitelist validation hint |
| `346a7dac02` | #8736 | Add Chinese whitelist validation hint |
| `7e75ee4b65` | #8736 | Cover wildcard rejection and corrected model input |
| `97705d147e` | #8736 | fix(accounts): reject wildcard model whitelist entries |
| `9d5fb150b9` | #8748 | feat(openai): optionally filter passthrough accounts by model |
| `121a4cca17` | #8748 | fix(scheduler): keep openai_passthrough_model_filter in the scheduler snapshot |
| `8d57f461ca` | #8822 | fix(gemini): keep forced cache billing on sticky-session failover |
| `18c42a29d2` | #8845 | perf(scheduler): omit expanded groups from account cache |
| `3b95559788` | #8899 | fix(accounts): opt in to bulk passthrough model filter changes |
| `e2148a1813` | #8937 | fix(ops): weight average token rate by request duration |
| `3b6095912c` | #9027 | fix(frontend): theme the MCP consent dropdowns with the common Select |
| `afa162bea9` | #9367 | feat(openai): 支持 API Key 账号配置忽略上游 default 档位计费降级 |
| `1d71592084` | #9367 | fix(openai): 仅对自定义中转地址启用忽略 default 档位降级的计费选项 |
| `386c4d9172` | #9367 | fix(openai): 按生效地址校验中转计费设置并在地址变更时清理旧选择 |
| `8a07418c45` | #9547 | feat(images): configure async task result TTL |
| `539a9c6ce7` | #9554 | fix(images): make async image task terminal state idempotent |
| `82069ca8bc` | #9624 | fix(deps): override parse5 to >=8.1.1 for GHSA-wp8c-jm64-5g84 |
| `32bf3d0f33` | #6665 | fix(settings): describe Grok cross-client mapping default as enabled |
| `7ffa38a8ae` | #7618 | feat(frontend): 平台列表与多协议账号表单改由平台清单驱动 |
| `eefa7dd9dc` | #7618 | refactor(platform): 平台白名单由数据库约束改为应用层校验 |
| `aae31c7438` | #8430 | fix(gemini): preserve tool media in native function responses |

### D 原排除理由不足，待契约核实

| commit | PR | 源提交主题 |
| --- | --- | --- |
| `6a69dd051a` | #7679 | 本站审核与封禁的管理员豁免策略，未实现 |
| `0d2459d986` | #8380 | Codex 图片配置与 CCSwitch 导出，待客户端契约核实 |
| `efda6f6fb0` | #9132 | AI Studio 工具历史签名兼容，待供应商契约核实 |

### E 依赖 ask 基础功能，本分支不裁决

| commit | PR | 源提交主题 |
| --- | --- | --- |
| `8c4336eb58` | #9099 | fix(usage): chain Localized on user usage DTO mapping line |
| `28d4425071` | #9496 | fix(openai): 收紧 video_read 抽帧内存预算、空闲超时、用户聚合配额与按轮档位计费 |
| `acc1a5502a` | #9496 | fix(openai): 修复 video_read 内存暂存、桥接调度、安全审核与按轮计费问题 |
| `6e253aa163` | #9496 | fix(openai): 收敛 video_read 片尾零帧容错、分时预留对齐、协议错误归类与全链路高风险防御 |
| `8a64a77ef0` | #9496 | fix(openai): 收口 video_read 并发与全链路内存租约、部分 SSE 用量结算及可见输出校验 |
| `d7117ec5c3` | #9496 | fix(openai): 闭环 video_read 轮次计费层级隔离、多轮预留阶梯与执行槽位准入后置 |
| `f031a2691d` | #9496 | fix(openai): 补齐 video_read 多轮在途预留、断连计费排空、终态校验与阶段超时 |
| `28ea73e229` | #9529 | feat(openai): 支持 OpenAI API Key 账号显式开启 video_read 中继与管理开关 |
| `b7d59d5dbe` | #9529 | fix(openai): resolve errcheck lint issues in video_read relay |
| `6a6a9d2ee5` | #9564 | fix(openai): 动态预检 video_read MCP 工具能力并实现混合号池无损切号与清晰错误提示 |

### E 源替代/回滚关系已见，当前最终行为仍需核验

| commit | PR | 源提交主题 |
| --- | --- | --- |
| `ab9bd9e877` | #6974 | fix(billing): 适配 DeepSeek V4.1-Flash 新价与 pro→Flash 切换 |
| `981279c996` | #6747 | fix(opencode): rewrite mapped model onto all three upstream protocols |
| `f744375a4c` | #7038 | fix(openai): preserve GPT-5.5 requests carrying Responses Lite markers |
| `881ab1b0c6` | #7246 | fix(deepseek): lift Responses tool output images |
| `7e530c9d4e` | #7354 | fix(openai): alias DeepSeek Responses input_image with url |
| `679a7186fb` | #7853 | feat(accounts): compact account search and filters |
| `c2cca510f2` | #8120 | revert(accounts): restore inline account filters (#7853) |
| `e068c3d02f` | #8139 | fix(openai): preserve overload retries after queued and metadata events |
| `ccac47e187` | #8355 | fix(kimi): expose K3.1 options and preserve explicit disabled reasoning |
| `d408be9436` | #8527 | fix: use standard Anthropic API-key connection probes |
| `c8f4264f8f` | #8669 | fix(grok): preserve upstream media error messages and codes |
| `af187f9a50` | #8772 | fix(openai): 保留 patternProperties 删除后的 additionalProperties schema 兼容性 |
| `dd6329b983` | #8772 | fix(openai): 清洗 Python re 不支持的工具 Schema 正则 |
| `e0cf4984f0` | #8772 | fix(openai): 删除 patternProperties 时放宽封闭对象 |
| `9494105c7e` | - | Revert "Merge pull request #7672 from william-drakemond/fix/updater-require-checksum" |
| `a622eca4f9` | #9147 | fix(openai): strip safety review details from client-visible failed events |
| `df3c428142` | #9149 | fix(openai): fail over standalone alpha search on API-key upstream 400 |
| `5746b50e8b` | #9208 | fix(openai-ws): re-evaluate continuation affinity per selection and forward API-key continuations |
| `cad3805f16` | #9284 | fix(openai): recover panics in the SSE reader goroutine |
| `c4b72d454b` | #9465 | fix(responses): keep GPT-6.2/6.3 synthesized Codex defaults in the developer prefix |
| `4fd88284d7` | #9562 | feat(risk-control): 补齐 cyber_policy 与普通 OAI 安全审计 Prompt 留证及 Claude Safeguard 同口径治理 |
| `ffdfdcc80e` | #9562 | fix(risk-control): 隔离普通 OpenAI 安全拒绝与 Claude Safeguard 并补齐会话屏蔽和计费去重 |

### F 无改动的 CI retrigger

| commit | PR | 源提交主题 |
| --- | --- | --- |
| `140e172951` | #6689 | chore: retrigger CI after test fix |
| `c01b2cb817` | #7979 | ci: retrigger CI (previous run hit Docker Hub rate limit) |
| `d0c232401f` | #8858 | ci: rerun checks after allocation guard failure |

### F 版本/赞助/文档/CI 资产，不对应应用功能

| commit | PR | 源提交主题 |
| --- | --- | --- |
| `b7dba62678` | - | chore: sync VERSION to 0.2.2 [skip ci] |
| `270eac6973` | - | chore: update sponsors |
| `570106ac17` | - | chore: update sponsors |
| `772a0382f0` | - | chore: sync VERSION to 0.2.3 [skip ci] |
| `98d86915be` | - | chore: sync VERSION to 0.2.4 [skip ci] |
| `32682a4f84` | - | chore: update sponsors |
| `4f6f206458` | #7160 | docs: add rolling log retention settings screenshot |
| `881f320269` | - | chore: sync VERSION to 0.2.5 [skip ci] |
| `1a9d49e16f` | - | chore: sync VERSION to 0.2.7 [skip ci] |
| `0892ef3a9a` | #7413 | ci: build release targets on independent matrix runners |
| `7c700729c2` | - | chore: update gitignore |
| `95134201b2` | - | docs: 删除误合入的 Codex 积分文档和截图 |
| `d1556a7a96` | #7413 | ci: point release helper tests at their final directory |
| `d2416a9b68` | #7413 | ci: keep release tooling and cache keys stable across jobs |
| `e509937382` | #7401 | docs: add Codex referral UI validation screenshots |
| `60a64568bf` | #7361 | ci: run simple mode compose environment test |
| `033047b7d4` | - | chore(docs): 移除已删除文档的忽略例外 |
| `5b5f315b87` | #7509 | chore: remove model selector review screenshot |
| `a3eb7ef302` | - | chore: sync VERSION to 0.2.8 [skip ci] |
| `9a62841fd1` | - | chore: sync VERSION to 0.2.9 [skip ci] |
| `a60a29549f` | - | chore: sync VERSION to 0.2.10 [skip ci] |
| `42bc7f6cff` | - | chore: sync VERSION to 0.2.11 [skip ci] |
| `458b92abd4` | - | chore: sync VERSION to 0.2.12 [skip ci] |
| `99efaa477f` | #7814 | docs(security): add dev@sub2api.org as fallback reporting email |
| `b8dece9000` | - | chore: sync VERSION to 0.2.13 [skip ci] |
| `d9d4333795` | #7814 | docs: add security policy with private vulnerability reporting |
| `f385bba928` | #7837 | docs: keep connectivity test fix out of README |
| `38dd23f834` | #7911 | chore: remove PR screenshots |
| `3f1a2ea0a7` | - | chore: sync VERSION to 0.2.14 [skip ci] |
| `3a6fd1c9db` | - | chore: sync VERSION to 0.2.15 [skip ci] |
| `4d9ac3e482` | - | chore: sync VERSION to 0.2.16 [skip ci] |
| `9c2cca9e62` | - | chore: update sponsors |
| `92c9433d40` | - | chore: update sponsors |
| `b0a02a3304` | - | chore: sync VERSION to 0.2.17 [skip ci] |
| `4c940c3cb7` | #8267 | fix(ci): synchronize Go patch version checks |
| `7da09cab4e` | - | chore: update sponsors |
| `5c185c5c5d` | - | chore: sync VERSION to 0.2.18 [skip ci] |
| `ac1b8f1271` | - | chore: update sponsors |
| `3f1c8f36ce` | - | chore: update Sponsors |
| `a9240d5016` | - | chore: sync VERSION to 0.2.19 [skip ci] |
| `2510944363` | - | chore: update sponsors |
| `876b96d204` | - | chore: update sponsors |
| `e353c83226` | - | chore: update sponsors |
| `25608d216b` | - | chore: update sponsors |
| `6b4b37db43` | - | chore: sync VERSION to 0.2.20 [skip ci] |
| `e6c19082f2` | - | chore: update sponsors |
| `5184ff55f6` | #8607 | docs(images): explain upstream output format mismatches |
| `9935268573` | #8607 | docs(images): align model scope across translations |
| `530c5e3a4f` | - | chore: update sponsors |
| `6dd5a045b6` | - | chore: sync VERSION to 0.2.21 [skip ci] |
| `9cd1a1eb21` | - | chore: update sponsors |
| `15871f9040` | - | chore: sync VERSION to 0.2.22 [skip ci] |
| `2af3f1e15c` | - | chore: sync VERSION to 0.2.23 [skip ci] |
| `328db26f45` | - | chore: sync VERSION to 0.2.24 [skip ci] |
| `0f66714571` | - | chore: sync VERSION to 0.2.25 [skip ci] |
| `f53641e53c` | - | chore: sync VERSION to 0.2.26 [skip ci] |
| `4f41f253f4` | - | chore: release v0.2.27 |
| `ce7940a900` | - | chore: update sponsors |
| `ec0e489ab7` | #9211 | fix(release): require the tagged commit to carry the release VERSION |
| `9e7d776df8` | - | ci: filter cla-check issue comments at job level |
| `aa5d53fe81` | - | chore: release v0.2.28 |
| `fa5fcab5f0` | - | chore: update sponsors |
| `87d122ded6` | - | chore: update sponsors |
| `b0d9717614` | - | chore: release v0.2.29 |
| `bbdd6de938` | - | chore: release v0.2.30 |
| `4728c4f8a8` | - | chore: update sponsors |
| `e1f344e182` | - | chore: update sponsors |
| `eb78a33700` | - | chore: release v0.2.31 |
| `998890b2d8` | - | chore: release v0.2.32 |
| `488613f97b` | - | chore: update sponsors |
| `22ec8bd09c` | - | chore: update sponsors |
| `7851aa9f7d` | - | chore: update sponsors |
| `efc24fdc0b` | - | chore: release v0.2.33 |

### F 纯测试/fixture，无独立生产行为（场景覆盖尚未逐条证明）

| commit | PR | 源提交主题 |
| --- | --- | --- |
| `55c5eed9fc` | #6658 | test(repository): persist model allowlists in group fixtures |
| `1d4b9ead45` | #6689 | test(antigravity): align buildTools expectations with mixed-tool drop |
| `ad4b2f30f5` | #6718 | test(codex): assert alias workflow effort before dereferencing |
| `b491c3271b` | #6743 | fix: rename redeemMaxErrorsPerHour to redeemMaxFailedAttempts in tests |
| `f6d580200a` | #6743 | fix: update #6688 test assertions for #6678 image modality and #6718 ultra level |
| `7137fae2a6` | #6815 | test(proxies): preserve incoming references when editing backups |
| `ac770d98fb` | #6844 | test(groups): initialize Pinia in Codex manifest regression |
| `95a04c8dff` | #6964 | test(apicompat): additional_tools 走 chat 桥的回归用例 |
| `b112805ffa` | #6971 | test(ops): align query matcher formatting with gofmt |
| `d3bd614ba7` | #6969 | test(groups): initialize a valid rate multiplier in peak validation case |
| `04c45e9dc2` | #6890 | test: remove incompatible upstream image model assertions |
| `23eef9ecc3` | #6890 | test(openai): restore image model regression coverage |
| `5af7e7438a` | #7006 | fix(ci): check deferred sql.DB.Close errors in setup tests |
| `66a10d4939` | #7001 | fix(setup): handle mock database cleanup errors in tests |
| `8e23e13158` | #7060 | test(images): reproduce compatible Gemini image rejection |
| `baa39f39e8` | #7060 | test(images): assert the recorded requested model field |
| `c24da29f6b` | #7060 | test(images): require explicit incompatible-account rejection |
| `e5272c130c` | #7085 | test(openai): check input type before metadata assertion |
| `13c1d4cde2` | #7126 | test(openai): 覆盖 Lite 命名空间工具回传 |
| `1e231ee2ae` | #7077 | fix(antigravity): resolve golangci-lint errors in schema cleaner tests |
| `6477143533` | #7351 | test(plugin): check type assertions to satisfy errcheck lint |
| `8f6bbb59c7` | #7401 | test: stabilize Gemini keepalive test |
| `d2e319b2a1` | - | test: 修复 WebSocket 同线程抢占测试的关闭时序竞态 |
| `f867e3e2ec` | #7393 | test(antigravity): check schema properties type assertion |
| `5e244e7382` | - | fix(test): 修复调度倍率参数变更后的 CI 编译失败 |
| `c060aa0031` | #7509 | fix(models): repair tests after rebasing onto upstream main |
| `630639f747` | #7597 | test: preserve Opus 5.5 thinking for OpenRouter alias |
| `475c0839c6` | #7681 | style: gofmt |
| `27f4a1780f` | #7775 | test(grok): cover empty response.completed failover for PlatformGrok |
| `8b9788eeb4` | #7813 | test(billing): drop added comments |
| `fa49647c6d` | #7425 | test(model): 错误透传平台列表守卫纳入 typesafe |
| `a46249aac5` | #7828 | test(account): 补充临时不可调度作用范围单元测试 |
| `16612cd6a7` | #7114 | test(composite): align empty-mapping deepseek fixtures with official model whitelist |
| `8fd9b771c5` | #7114 | fix(migrations): 显式忽略 WriteString 返回值以通过 errcheck |
| `7e20400a82` | #7114 | test(composite): 新增 handler 测试补 unit 构建标签（依赖 unit 夹具） |
| `db19b5616b` | #7114 | test(platform): provider profile 谓词等价基准补入 ollama_cloud |
| `29b2d721f4` | #7982 | test(web): use shipped SVG asset in embedded frontend tests |
| `492c630599` | #8038 | fix(gemini): satisfy test lint |
| `71e6b6a971` | #8140 | test(responses): 模型改写转发测试夹具补齐上游 created_at |
| `f2e5b55f3e` | - | test(responses): 模型改写转发测试夹具补齐上游 created_at |
| `cb2959245f` | #8323 | test(api): include image_count_billing in available groups contract |
| `9c7380732d` | #8358 | test(openai-ws): explicitly discard deferred close errors |
| `1352e899ec` | #8390 | test(channels): use checked type assertions in web search merge tests |
| `1c83bb825a` | #8518 | test(repository): assert the auth projection carries require_privacy_set |
| `4656364337` | #8174 | test(usage): assert incomplete cache streams and isolate allocation guard |
| `217925ca0b` | #8295 | test(gateway): isolate signed-history allocation measurement |
| `38605c1fe8` | #8295 | test(openai): keep invalid Terra effort out of capability failover |
| `71fa80873d` | #8295 | test(openai): assert failover through selector calls and account state |
| `a4a9c3404b` | #8295 | test(openai): use input-item additional tools fixture |
| `c62ccd5ee0` | #8295 | test(openai): cover Terra compatibility failover |
| `2273a5d63f` | #8603 | test(openai): isolate orphan precheck allocation test |
| `8a1315e8cc` | #8598 | test(billing): reuse rate resolver and isolate heap checks |
| `b74ed3cda4` | #8596 | test(grok): synchronize free-quota refresh tests |
| `c85fd1c873` | #8560 | test: isolate service allocation assertions from background workers |
| `1bd88e4552` | #7861 | test(refresh): wait for cancellation in late-success regression |
| `ea6b3de808` | #8639 | test: keep Claude Code version fixtures above the built-in floor |
| `636981b28b` | #8729 | test(scheduler): reproduce cooldown expiry absent from snapshots |
| `90f1151324` | #8745 | test(gateway): add observation regression cases |
| `c487b215fa` | #8745 | test(gateway): cover Anthropic compatibility observations |
| `fc8af440ed` | #8743 | test(billing): fix peak-rate usage test clock |
| `4f8e9ae2f1` | #8735 | test(openai): handle metadata fixture builder return values |
| `d3716a1730` | #8826 | test(antigravity): a committed empty compat stream should release the session's sticky account |
| `b46b3cbabc` | #8816 | test(handler): follow normalizeCodexUntrustedContext rename from #8769 |
| `c4ff9b90a9` | #8747 | test(openai): check quota snapshot timestamp type |
| `09840b8027` | #8868 | test(gateway): stop ignoring strings.Builder errors in the scan benchmark |
| `596696356e` | #8870 | style(openai): gofmt the namespace strip equivalence test |
| `926d3cd86d` | #8812 | test(billing): 将 Ultrafast 门控与计费一致性用例移入 unit 标签文件 |
| `eb4d34c5e1` | #8839 | test(antigravity): stabilize repeated pre-content keepalives |
| `fb9ba3f7dd` | #8756 | test(openai): synchronize WebSocket TTFT fixtures |
| `27f044d45e` | #8596 | test(grok): skip setup resets for private quota caches |
| `82395b0b5a` | #8174 | test(usage): distinguish EOF before and after client output |
| `e281ae3e88` | #8843 | test(oauth): make late refresh deadline deterministic |
| `747d228a21` | #8973 | test(antigravity): a bare 429 on several accounts is request-scoped |
| `e7a556ff53` | #8973 | test(antigravity): a bare 429 after the retry loop cools no second account |
| `08970a804b` | #8987 | test: reproduce stale Antigravity cooldown after final retry |
| `20a6b86a4a` | #9005 | test(gateway): measure signed-history allocations in a child process |
| `2eb3170504` | #9078 | fix: use checked type assertion to pass errcheck lint |
| `7e563855f0` | #9173 | test(openai): check type assertions in WS string input tests |
| `a64db2860b` | #9147 | test: pass the replay collector argument added by #9203（audit follow-up for #9147） |
| `05dac58962` | #9275 | test(openai): pin the SSE bridge content type and cover both handlers |
| `ec29d716b0` | #9442 | test(middleware): wait for Redis readiness before connecting |
| `068165ae8b` | #9445 | test(codex): cover Ultra metadata in mapped Astra group manifests |
| `15063f4628` | #9480 | test(frontend): settle the debounced account reload before teardown |
| `566769346c` | #9483 | test(integration): wait for Redis readiness in repository and auth routes |
| `13e7b79e4c` | #9583 | test(oauth): document retry backoff regression coverage |
| `6fb36b2b41` | #9580 | test(openai): assert input-token reads stay bounded |
| `72f0d0a8f5` | #9582 | test(oauth): cover PKCE generation and session store lifecycle |
| `b847482360` | #9582 | test(oauth): pin external OAuth contract values |
| `fb91fb6780` | #9583 | test(oauth): assert normal retry backoff is preserved |
| `6cee9380a8` | #9593 | test: isolate model catalog and cooldown fixtures on coarse clocks |
| `75b237a99a` | #9601 | test(openai): check writes while rebuilding the SSE fixture |
| `fc486d08d9` | #9613 | test(codex): switch on the MiniMax forwarding protocol |

### F 风格/注释/构建接线/旧架构整理，无已确认的独立功能

| commit | PR | 源提交主题 |
| --- | --- | --- |
| `6f9fde093f` | #6473 | style(openai): apply De Morgan's law to satisfy staticcheck QF1001 |
| `6f2295bfc7` | #6758 | test(minimax): 按平台注册表推导调度器 snapshot 期望数量 |
| `10940ecf39` | #6758 | fix(minimax): gofmt MiniMax allowlist comments |
| `22dffa1bb9` | #6747 | fix(opencode): apply De Morgan for staticcheck QF1001 |
| `e5e04de137` | #6890 | fix: sync upstream config and model tests |
| `eacff0a629` | #6890 | fix: retain upstream config and image pricing updates |
| `d68a68fd0d` | - | chore(docs): 清理 PR 误入的文档和截图 |
| `2cc459e24f` | #7683 | style: satisfy Sonnet 5.5 lint checks |
| `18380398d5` | #7811 | chore(codex): drop added comments |
| `432a6a461f` | #7816 | chore(billing): simplify comment |
| `dd7ee21703` | #7811 | style(codex): use tagged switch for capability conflict fallback |
| `fc9512ab6e` | #7114 | docs(ollama): correct the operational preflight SQL in the usage gate comment |
| `85e3110953` | #7939 | fix(lint): check type assertions in web_search history helper and test |
| `a436766de3` | 5c2982a81 | fix(gateway): satisfy errcheck in duplicate-field scanner |
| `6ba762f3bf` | #9255 | fix(grok): restore strconv import after merging main |
| `79e158c48d` | #9278 | style(gemini): fix golangci-lint errcheck and QF1003 |
| `a53c95d402` | #9286 | docs(deploy): document the request-body timeout ordering |
| `47f4f412d9` | #9411 | test(apicompat): verify refusal event sequence and wire fields |
| `29e4274c0a` | #9606 | test(billing): 同步 Ollama 的 Kimi K2.7 兜底价格断言 |
| `73289c4bb3` | #9616 | fix(accounts): clarify EOF handling and acknowledge infallible builder writes |
| `879d260240` | #9672 | fix(openai): clean up tryStickySessionHit wrapper and reason switch |
| `9aa2c726cf` | #9691 | docs(openai): narrow the native-path comparison in the Chat read failover comment |
| `58e6e6b325` | #6915 | fix(risk-control): clarify the async processed counter label |
| `3b89cc08dd` | #7618 | refactor(platform): 后端平台列表改由平台清单派生 |
| `3f8eea0807` | #7618 | refactor(provider): profile 端点改为按协议登记，Responses 路径约定并入 profile |
| `5f93bb3b3f` | #7618 | fix(ci): 升级 lint 支持 Go 1.27.2 并保留 HTTP2 兼容检查 |
| `8ac2936a3d` | #7618 | refactor(gateway): 三个入站入口的上游协议分流收敛为 resolveUpstreamProtocol |
| `c063a4016e` | #7618 | refactor(provider): 以 provider profile 收敛多协议供应商默认端点表 |
| `c556aee8fd` | #7618 | refactor(platform): 多协议供应商的转发与探测判断改查 profile |
| `64331a9792` | #8006 | ui(gemini): Vertex 显示名改为 Agent Platform (Vertex) |
| `b669dc6daf` | #7957 | test(frontend): 将模型白名单回归用例纳入 CI |
| `ffd26af507` | #8379 | test(openai): cover native image routes and proxy deadlines |
| `e95e9eb748` | #8738 | test(cn-quota): include snapshot regressions in critical CI |
| `155b83badb` | #8858 | fix(i18n): clarify Ultra Fast service tier hints |
