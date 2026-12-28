// pikewayProfitControl.ts is a Pikeway addition: texts of the group margin rule.
export default {
  profitControl: {
    enabled: '利润控制',
    enabledHint: '只使用能留出下面利润的提供商。只有管理员能看到这项设置。',
    help: '提供商的成本倍率不超过「客户倍率 ×（1 − 最低利润率 − 安全缓冲）」时才会被使用。客户倍率包含用户在本分组的专属倍率和高峰倍率，在请求开始时确定。没有提供商符合条件时，请求返回 503。',
    margin: '最低利润率（%）',
    marginHint: '客户价格中要留下的部分。',
    buffer: '安全缓冲（%）',
    bufferHint: '为汇率、手续费和舍入额外预留。',
    limit: '按本分组倍率，提供商的成本倍率最高为：{limit}',
    invalid: '利润率与缓冲相加必须小于 100%。',
    loadFailed: '当前设置加载失败，请重新打开表单后再修改。',
    saveFailed: '分组已保存，但利润控制没有保存：{error}',
  },
}
