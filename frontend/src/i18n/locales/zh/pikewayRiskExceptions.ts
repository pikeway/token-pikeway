/** pikewayRiskExceptions.ts explains administrator-owned local policy exceptions. */
export default {
  title: '本站风控用户例外',
  hint: '填写用户 ID，以逗号或空白分隔（最多 16,384 字节）。空名单保持原策略。按已认证的实际行为用户匹配，团队请求按成员匹配；保留风险证据，但不执行本站审核拦截、会话封禁、自动处罚或通知。移出名单后也不追溯计罚例外期间的记录。供应商鉴权和上游内容拒绝仍然生效，名单不会触发被拒请求重试。',
}
