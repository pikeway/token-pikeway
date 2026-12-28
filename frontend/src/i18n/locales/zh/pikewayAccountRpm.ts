// pikewayAccountRpm.ts is a Pikeway addition: texts of the provider RPM limit field.
export default {
  pikewayAccountRpm: {
    label: '单号 RPM 上限',
    hint: '这个供应商账号每分钟最多向上游发出的请求数，失败和重试也算。到上限后自动换同组的下一个账号。',
    placeholder: '留空表示不限制',
  },
}
