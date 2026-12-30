// pikewayResponseModelMessages.ts supplies local bilingual copy for response-model
// disclosure controls and usage display without changing upstream message catalogs.

// pikewayResponseModelMessages keeps local component keys identical in both supported languages.
export const pikewayResponseModelMessages = {
  en: {
    exposeResponseModel: 'Show actual response model',
    exposeResponseModelHint:
      'Show the final response model alongside the requested model in user usage records. Intermediate mappings and provider costs remain visible only to administrators. Disabled by default.',
    responseModel: 'Actual response model',
  },
  'zh-Hans': {
    exposeResponseModel: '向用户展示实际响应模型',
    exposeResponseModelHint:
      '在用户使用记录中展示请求模型与最终响应模型。中间映射链和提供商成本仍仅管理员可见，默认关闭。',
    responseModel: '实际响应模型',
  },
}
