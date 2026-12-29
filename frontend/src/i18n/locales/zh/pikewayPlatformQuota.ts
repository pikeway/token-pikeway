// pikewayPlatformQuota.ts is a Pikeway addition: texts of a user's platform limits.
export default {
  platformQuota: {
    title: '各平台消费上限',
    hint: '限制这个用户在每个平台最多花多少美元。留空不限，填 0 禁用该平台。',
    help: '按服务器时区的自然日、自然周（周一开始）和自然月计算，包含余额和订阅消费，团队成员的消费算在付款人名下。某个平台用完后，分组里的其他平台仍可使用；没有别的平台可用时，请求返回 429。扣费在请求结束后才记录，所以可能略微超出。',
    daily: '每日',
    weekly: '每周',
    monthly: '每月',
    used: '已用 ${amount}',
    loadFailed: '当前上限加载失败，请重新打开表单后再修改。',
    saveFailed: '用户已保存，但平台上限没有保存：{error}',
  },
}
