// pikewayRedeemDays.ts is a Pikeway addition: texts of redeem codes with their own day count.
export default {
  redeemDays: {
    label: '天数',
    placeholder: '留空则按套餐时长',
    hint: '填负数会缩短用户现有的同套餐订阅，例如 -7 减 7 天。减到没有剩余时间时，订阅立即结束。不会自动退款。',
    invalid: '天数必须是 -36500 到 36500 之间的整数，且不能为 0。',
    days: '{count} 天',
    shortened: '订阅已缩短',
    nothingToShorten: '你没有正在使用的该套餐订阅，兑换码未被使用。',
  },
}
