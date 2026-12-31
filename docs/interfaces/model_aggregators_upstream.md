# Ollama Cloud、Command Code 与 Cline 上游

本文记录三个模型聚合平台的模式、地址、协议、限额处理和用量查询。三者只支持 API Key。分组协议准入见[统一协议能力](protocol_capabilities.md)，查询生命周期见[API Key 上游用量查询](upstream_usage.md)。

实现来自 Sub2API 与官方公开资料，尚未用真实账号验证。首次接入时先用一个提供商测试，再放入正式分组。

## 章节导航

- [模式、地址与协议](#模式地址与协议)：`provider_mode`、默认地址和原生协议。
- [限额与冷却](#aggregator_limits)：哪些错误停一个钱包、一个模型或整个提供商。
- [用量与模型列表](#用量与模型列表)：查询接口、自动停调和模型同步。

## 模式、地址与协议

| 平台 | `platform` | `provider_mode` | Chat 与 Responses 地址 | Messages 地址 |
| --- | --- | --- | --- | --- |
| Ollama Cloud | `ollama_cloud` | `coding`（订阅，默认）、`payg`（额度账户） | `https://ollama.com/v1` | `https://ollama.com` |
| Command Code | `command_code` | `coding` | `https://api.commandcode.ai/provider/v1` | `https://api.commandcode.ai/provider` |
| Cline | `cline` | `payg` | `https://api.cline.bot/api/v1`（仅 Chat） | 无 |

- Ollama Cloud 支持 Messages、Responses、Chat 与 SystemOne。所有模型共用已启用的协议。新建提供商时未指定协议则只启用 Chat，管理表单默认全选。
- Command Code 按模型名选协议：`claude-` 开头只走 Messages，`gpt-` 开头走 Responses 或 Chat，其余只走 Chat。判断时忽略大小写和 `anthropic/` 这类厂商前缀。
- Cline 只有 Chat，其他文本入口按分组策略转换后发送。
- Ollama Cloud 与 Command Code 的 Responses 不保存状态，非函数客户端工具会降级为函数再还原。
- 三个平台按自己的服务目录取模型属性和价格，标识为 `ollama-cloud`、`commandcode` 和 `cline-pass`。目录没有价格的模型需要手填单价。
- 已有的 OpenAI 或 Anthropic 兼容提供商指向这些地址时继续可用，不会自动改成新平台。

<a id="aggregator_limits"></a>
## 限额与冷却

### Cline

一个 Key 有两个独立钱包，`cline-pass/` 开头的模型使用 ClinePass 订阅，其他付费模型使用积分，`cline-free/` 开头的模型不使用钱包。限额错误只停对应钱包或单个免费模型，从不停整个提供商。

| 上游错误 | 冷却范围 | 冷却时间 |
| --- | --- | --- |
| 积分不足或 `402` | 积分钱包 | 余额冷却时间 |
| 组织消费上限 | 积分钱包 | 1 小时后重试 |
| ClinePass 窗口用完 | ClinePass 钱包 | 用量快照中的重置时间；未知时 5 小时窗口等 1 小时、周窗口等 6 小时、月窗口等 24 小时 |
| 未订阅 ClinePass | ClinePass 钱包 | 1 小时后重试 |
| 免费模型每日上限 | 该模型 | 错误给出的时间，未知时 1 小时 |

只识别结构化错误码和官方固定文案，不读取可能复述客户端内容的字段。

### Command Code

- 套餐窗口用完：停整个提供商，直到错误或用量快照给出的重置时间。都没有时按普通 `429` 处理。
- 另购额度：周期监控查到可用额度后，解除因窗口用完产生的停调。其他原因的停调不受影响。
- 单个模型的消费上限只停该模型；成员或组织的消费上限停整个提供商，最多 1 小时后重试。
- 额度用完：按余额不足处理。

### Ollama Cloud

`429` 不说明是哪个窗口。最近一次用量记录显示 5 小时或周窗口已满时，停到该窗口重置，否则按普通 `429` 处理。额度账户没有窗口。

## 用量与模型列表

- Command Code 使用固定适配器 `command_code`，读取套餐窗口、额度和当前账期。有另购额度时按余额展示，否则按窗口展示。
- Cline 使用固定适配器 `cline`，读取 ClinePass 窗口和积分。有订阅而积分查询失败时仍展示窗口。结果不会停调提供商。
- Ollama Cloud 没有 API Key 用量接口，用量来自[加密浏览器会话](../operations/provider_maintenance.md#ollama_cloud_usage)。同 Key 的提供商共享会话和记录。
- Ollama Cloud 额度账户可在提供商表单填写月度信用额度，保存为 `credentials.monthly_credit_usd`。列表用它和余额显示已用比例，只作展示，不参与停调。
- Command Code 与 Ollama Cloud 订阅支持平台自动停调阈值，Cline 不支持。三个平台都不支持余额邮件提醒。
- Cline 模型同步在公开列表之外，再从官方地址读取 ClinePass 与免费模型。自定义地址不请求该接口，Key 不会发往其他主机；读取失败时保留公开列表。

参考（核验日期：2027-01-01）：

- [Ollama Cloud](https://docs.ollama.com/cloud)、[Command Code](https://commandcode.ai/docs/provider)、[Cline API](https://docs.cline.bot/api/overview)
