/** pikewayLoopGuard.ts labels the switch that stops looping replies and repeated tool calls. */
export default {
  pikewayLoopGuard: {
    title: '停止循环的回复',
    description: '对所有分组的新请求生效。',
    label: '停止循环的回复和重复的工具调用',
    hint: '模型在一次回复里反复输出同样内容时，结束这次回复并告诉客户端原因。同一个工具调用连续 8 次得到相同结果时先提醒模型，再重复就结束这一轮，不发给上游，也不计费。',
    loadError: '无法读取这项设置。',
    saveError: '无法保存这项设置。',
  },
}
