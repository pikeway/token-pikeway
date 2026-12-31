/** pikewayClientVersion.ts labels administrator client release controls. */
export default {
  pikewayClientVersion: {
    title: 'Claude 客户端版本',
    description: '管理出站版本默认值。保存后对新请求生效。',
    auto: '自动同步稳定版本',
    autoHint: '每小时检查官方发布；同步失败保留上次版本，不降级。',
    manual: '固定版本',
    manualHint: '填写三段版本号；留空使用同步版本，再回退部署默认值。',
    synced: '最近同步版本',
    effective: '当前生效版本',
    loadError: '无法读取客户端版本设置。',
    saveError: '无法保存客户端版本设置。',
  },
}
