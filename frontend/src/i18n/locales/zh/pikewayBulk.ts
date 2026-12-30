// pikewayBulk.ts provides Chinese labels for confirmed bulk credential and user operations.
export default {
  pikewayBulk: {
    keysTitle: '批量编辑 API 密钥',
    editKeys: '编辑所选（{count}）',
    selectKey: '选择密钥 {name}',
    clear: '清空选择',
    keyHint:
      '已选择 {count} 个密钥。仅修改勾选字段。修改路由会替换所选密钥的普通分组或复合映射，现有订阅和团队限制仍然适用。',
    limitHint: '0 表示移除此密钥的限制。金额单位与单个密钥编辑器一致。',
    ipHint: '每行一个 IP 或 CIDR；留空将清除此项限制。',
    confirmKeys: '确认向这 {count} 个密钥应用已勾选字段，每个密钥独立保存。',
    result: '成功 {success} 项，失败 {failed} 项。失败项仍保持选择，可重试。',
    optionsFailed: '无法加载分组或订阅选项。',
    invalidLimit: '请输入有限的非负限额；请求限制必须为不超过 2147483647 的整数。',
    chooseFields: '请至少勾选一个要修改的字段。',
    managed: '系统托管的密钥不支持批量编辑。',
    deleteUsers: '删除所选（{count}）',
    deleteTitle: '删除所选用户',
    deleteHint:
      '将删除这 {count} 个所选用户，包含其他分页的选择。账号删除无法撤销，每项请求仍受现有管理员及归属校验约束。',
    confirmDelete: '我确认删除上面列出的用户。',
  },
}
