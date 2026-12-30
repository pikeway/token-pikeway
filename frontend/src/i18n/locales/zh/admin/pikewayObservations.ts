// pikewayObservations.ts labels retained failure attempts and raw output-speed percentiles.
export default {
  failures: '上游失败尝试',
  failuresHint:
    '已记录的上游失败尝试，包含最终重试成功之前的失败。不含最终请求失败、旧汇总行或 token 探针。保留期限及丢弃记录可能影响覆盖；— 表示未知，不是零。',
  history: '每日上游失败尝试',
  date: '日期',
  total: '所选期间',
  today: '今日',
  unknown: '无法获取',
  observed: '已记录观测',
  output: '单请求输出速度（tok/s）',
  outputHint:
    '正常完成、用量完整且输出 token 为正的流式用户尝试，其速度按输出 token ÷（最后有效输出时刻 − 上游开始时刻）计算。对所选全区间原始 timings 取精确 P5/P10/P50，不平均小时分位。— 表示无有效样本或查询不可用。',
  samples: '有效样本',
}
