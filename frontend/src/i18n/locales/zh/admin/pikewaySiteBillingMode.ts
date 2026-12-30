// pikewaySiteBillingMode.ts provides administrator site-mode copy.
export default {
  siteBillingMode: {
    title: '站点类型',
    description: '决定用户端提供哪些购买方式。默认「充值 & 订阅」。',
    label: '购买方式',
    options: {
      recharge_and_subscription: '充值 & 订阅',
      recharge_only: '仅充值',
      subscription_only: '仅订阅',
    },
    hints: {
      recharge_and_subscription: '用户端同时提供余额充值与订阅套餐。',
      recharge_only:
        '用户端隐藏「我的订阅」、购买页订阅套餐、顶栏订阅进度与用量页「计费类型」筛选，直接访问「我的订阅」会跳回仪表盘；管理端侧边栏同时隐藏「订阅管理」入口（页面仍可通过地址访问）。已有订阅的计费与兑换码发放的订阅不受影响。',
      subscription_only:
        '用户端购买页只保留订阅套餐，侧边栏入口显示为「订阅」，余额充值下单会被拒绝；兑换码、返利等余额入账不受影响。',
    },
  },
}
