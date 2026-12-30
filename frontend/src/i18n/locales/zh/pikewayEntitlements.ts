// pikewayEntitlements.ts labels confirmed subscription and offline payout operations.
export default {
  pikewayEntitlements: {
    bulk: '批量管理订阅',
    bulkHelp: '所选订阅逐项独立执行，结果持久化用于安全重试；失败项目需发起新的操作才能再执行。',
    action: '操作',
    extend: '增加或扣减天数',
    reset_quota: '重置所选额度窗口',
    revoke: '撤销订阅',
    restore: '恢复已撤销订阅',
    days: '增加的天数（负数缩短有效期）',
    confirmBulk: '我确认对上方列出的全部订阅 ID 执行此操作。',
    retryHelp: '结果尚未确认，请重试原请求并沿用同一幂等键；目标与金额已锁定。',
    withdraw: '登记线下提现',
    withdrawHelp:
      '登记已在站外完成的打款，扣减可用佣金并写入流水；系统不会实际打款，也不增加账户余额。',
    user: '收款用户',
    available: '可用佣金',
    amount: '佣金金额',
    all: '填入全部可用佣金',
    confirmWithdraw: '我确认已在站外完成本笔打款，现扣减对应佣金。',
    storageRequired: '需要允许会话存储，以保留提现请求供安全重试。',
    transfer: '转入余额',
    type: '类型',
  },
}
