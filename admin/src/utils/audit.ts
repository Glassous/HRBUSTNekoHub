const ACTION_LABELS: Record<string, string> = {
  'auth.login': '密码登录成功',
  'auth.login_failed': '密码登录失败',
  'auth.login_code': '验证码登录成功',
  'auth.register': '注册账号',
  'auth.send_code': '发送验证码',
  'auth.reset_password': '重置密码',
  'auth.change_password': '修改密码',
  'auth.verify_edu': '校园身份认证',
  'auth.betterhrbust': 'BetterHRBUST 快捷登录',
  'admin.material.delete': '删除资料',
  'admin.material.batch_delete': '批量删除资料',
  'admin.material.feature': '设置/取消精选',
  'admin.material.batch_feature': '批量设置精选',
  'admin.material.outdated': '设置/取消过时',
  'admin.material.batch_outdated': '批量设置过时',
  'admin.user.verify': '修改认证状态',
  'admin.user.ban': '禁言/解禁用户',
  'admin.user.featured_author': '设置精选作者',
  'admin.user.contributor': '设置贡献者',
  'admin.bucket.create': '新增存储桶',
  'admin.bucket.update': '调整存储桶',
  'admin.bucket.delete': '删除存储桶',
  'admin.bucket.recalculate': '重算存储桶用量',
  'admin.bucket.check': '检测存储桶可用性',
  'admin.bucket.check_all': '一键检测存储池',
  'admin.report.resolve': '处理举报',
  'admin.report.batch_resolve': '批量处理举报',
  'admin.report.appeal': '处理申诉',
  'admin.comment.approve': '通过自动隐藏评论',
  'admin.moderation.hide': '临时隐藏内容',
  'admin.moderation.restore': '恢复内容',
  'admin.moderation.batch_restore': '批量恢复内容',
  'admin.moderation.delete': '永久删除内容',
  'admin.course.import': '批量导入课程',
  'admin.course.delete': '删除课程',
  'admin.course.sharing': '调整课程共享范围',
  'admin.ai_pricing.update': '更新 AI 计费',
  'user.material.confirm': '确认发布资料',
  'user.material.update': '修改资料信息',
  'user.material.delete': '删除自己的资料',
  'user.report.submit': '提交举报',
  'user.comment.delete': '删除评论',
  'user.dynamic.delete': '删除动态',
}

const CATEGORY_LABELS: Record<string, string> = {
  admin: '管理操作',
  auth: '认证事件',
  user: '用户操作',
  system: '系统事件',
}

export function auditActionLabel(action: string): string {
  return ACTION_LABELS[action] ?? action
}

export function auditCategoryLabel(category: string): string {
  return CATEGORY_LABELS[category] ?? category
}

export function auditResultLabel(result: string): string {
  switch (result) {
    case 'success':
      return '成功'
    case 'denied':
      return '拒绝'
    case 'failure':
      return '失败'
    default:
      return result || '未知'
  }
}

export const auditCategoryOptions = [
  { value: '', label: '全部分类' },
  { value: 'admin', label: '管理操作' },
  { value: 'auth', label: '认证事件' },
  { value: 'user', label: '用户操作' },
]

export const auditResultOptions = [
  { value: '', label: '全部结果' },
  { value: 'success', label: '成功' },
  { value: 'failure', label: '失败' },
  { value: 'denied', label: '拒绝' },
]

export const auditActionOptions = [
  { value: '', label: '全部动作' },
  ...Object.entries(ACTION_LABELS).map(([value, label]) => ({ value, label })),
]
