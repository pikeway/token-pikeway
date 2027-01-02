// pikewayCodexAutoReset.ts is a Pikeway addition: texts of the automatic Codex limit reset.
export default {
  codexAutoReset: {
    enabled: '自动使用重置机会',
    hint: 'ChatGPT 额度用完时，自动用掉一次重置机会。用掉后无法退回。',
    help: '每分钟检查一次。使用前会先向 OpenAI 确认额度确实已用完，并优先使用最早过期的一次。一次用完后，至少隔一小时才会用下一次。暂停的账号不会自动使用。如果账号还设了额度自动暂停，触发值不能高于暂停值，否则账号会先停下，不会重置。',
    use7d: '每周额度',
    use5h: '5 小时额度',
    percent7d: '每周额度用到多少时触发（%）',
    percent5h: '5 小时额度用到多少时触发（%）',
    beforeExpiry: '快过期时自动使用',
    beforeExpiryHint: '过期前约 30 分钟用掉，避免浪费。额度完全没用过时不使用。',
    invalid: '至少选择一项，数值在 1 到 100 之间。',
    last: '上次检查 {time}：{status}，剩余 {count} 次',
    status: {
      available: '未触发',
      resetting: '正在重置',
      success: '已重置',
      no_credit: '没有可用的重置机会',
      failed: '没有重置',
    },
  },
}
