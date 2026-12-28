// pikewayAntigravityGate.ts is a Pikeway addition: texts of the Antigravity-only groups.
export default {
  antigravityGate: {
    column: '仅 Antigravity',
    columnHint:
      '只允许官方 Antigravity 客户端（Enterprise Gateway 模式）使用这个分组。「只记录」不拦截，只把不符合的请求写进服务器日志。',
    off: '关闭',
    log: '只记录',
    block: '拦截',
    saved: {
      off: '已关闭客户端限制',
      log: '已改为只记录',
      block: '已开启拦截，其他客户端会收到 403',
    },
  },
}
