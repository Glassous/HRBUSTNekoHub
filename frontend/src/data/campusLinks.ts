import type { IconName } from '../m3/icons'

export type CampusLinkCategory = 'all' | 'tool' | 'tutorial' | 'resource'

export interface CampusLinkItem {
  id: string
  title: string
  url: string
  description: string
  category: Exclude<CampusLinkCategory, 'all'>
  tags: string[]
  /** 网页标签页图标路径（如 /links/xxx.png），优先于默认 SVG 图标展示 */
  favicon?: string
  /** 回退用的 M3 图标名（需存在于 frontend/src/m3/icons.ts） */
  icon: IconName
  /** 可选：卡片顶部简短角标 */
  badge?: string
  /** 可选：作者或来源标注 */
  source?: string
}

export const CAMPUS_LINK_CATEGORIES: Array<{ value: CampusLinkCategory; label: string }> = [
  { value: 'all', label: '全部' },
  { value: 'tool', label: '校园工具' },
  { value: 'tutorial', label: '教程指南' },
  { value: 'resource', label: '实用资源' },
]

export const CAMPUS_LINKS: CampusLinkItem[] = [
  {
    id: 'betterhrbust',
    title: 'BetterHRBUST',
    url: 'https://betterhrbust.kamisato.top',
    description:
      '哈尔滨理工大学第三方教务系统客户端与网页端，支持课表查询、成绩与五分制 GPA 统计、考试安排、培养方案学分进度及离线缓存。',
    category: 'tool',
    tags: ['教务系统', '课表成绩', '跨平台'],
    favicon: '/links/betterhrbust.png',
    icon: 'school',
    badge: '校园工具',
    source: 'betterhrbust.kamisato.top',
  },
  {
    id: 'dsh-word-report-tutorial',
    title: '一句话，让 AI 帮你完成实验报告',
    url: 'https://blog.alisa22580.com/posts/dsh-word-report-tutorial/',
    description:
      '由 alisa22580 撰写的实用教程，介绍如何结合 AI 与定制 Word 模板 / Skill，实现用一句话高效生成格式规范的实验报告。',
    category: 'tutorial',
    tags: ['AI', 'Word', '实验报告'],
    favicon: '/links/alisa22580.svg',
    icon: 'smart_toy',
    badge: '效率教程',
    source: 'alisa22580',
  },
  {
    id: 'fufubian-review-handbook',
    title: '复变函数与积分变换 · 复习手册',
    url: 'https://fuckyoufubian.vodyanitsa.top/',
    description:
      '《复变函数与积分变换》复习手册，覆盖 17 个核心知识点，含系统讲解、典型例题与完整详解。',
    category: 'resource',
    tags: ['复变函数', '积分变换', '复习手册'],
    favicon: '/links/fufubian.png',
    icon: 'menu_book',
    badge: '复习手册',
    source: 'fuckyoufubian.vodyanitsa.top',
  },
  {
    id: 'fufualgorithm-final-review',
    title: '算法设计与分析 · 期末复习手册',
    url: 'https://fuckyoualgorithm.vodyanitsa.top/',
    description:
      '《算法设计与分析》期末复习手册，包含考点精讲、真题演练与公式速查。',
    category: 'resource',
    tags: ['算法设计与分析', '期末复习', '复习手册'],
    favicon: '/links/fufualgorithm.svg',
    icon: 'menu_book',
    badge: '复习手册',
    source: 'fuckyoualgorithm.vodyanitsa.top',
  },
  {
    id: 'fufupython-final-review',
    title: 'Python 程序设计 · 期末速成与复习手册',
    url: 'https://fuckyoupython.vodyanitsa.top/',
    description:
      '《Python 程序设计》期末速成与复习手册，涵盖教材知识点精讲、PTA 例题、往年题逐题解析、考前速查与交互式刷题。',
    category: 'resource',
    tags: ['Python 程序设计', '期末复习', '复习手册'],
    favicon: '/links/fufupython.svg',
    icon: 'menu_book',
    badge: '复习手册',
    source: 'fuckyoupython.vodyanitsa.top',
  },
]
