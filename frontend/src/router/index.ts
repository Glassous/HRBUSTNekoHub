import { createRouter, createWebHashHistory } from 'vue-router'
import { setUnauthorizedHandler } from '../api/client'
import { useAuthStore } from '../stores/auth'

const APP_TITLE = '理工猫咖'

const router = createRouter({
  history: createWebHashHistory(),
  routes: [
    {
      path: '/',
      name: 'home',
      component: () => import('../views/HomeView.vue'),
      meta: { title: '资料目录' },
    },
    {
      path: '/auth',
      name: 'auth',
      component: () => import('../views/AuthView.vue'),
      meta: { title: '登录与注册' },
    },
    {
      path: '/dynamics',
      name: 'dynamics',
      component: () => import('../views/DynamicsView.vue'),
      meta: { title: '校园动态' },
    },
    {
      path: '/dynamics/new',
      name: 'dynamics-new',
      component: () => import('../views/DynamicPublishView.vue'),
      meta: { title: '发布动态', requiresAuth: true },
    },
    {
      path: '/dynamics/:id(\\d+)',
      name: 'dynamics-detail',
      component: () => import('../views/DynamicsView.vue'),
      meta: { title: '动态详情' },
    },
    {
      path: '/materials/:id(\\d+)',
      name: 'material-detail',
      component: () => import('../views/MaterialDetailView.vue'),
      meta: { title: '文件详情' },
    },
    {
      path: '/links',
      name: 'links',
      component: () => import('../views/LinksView.vue'),
      meta: { title: '猫咖严选' },
    },
    {
      path: '/space',
      name: 'space',
      component: () => import('../views/SpaceView.vue'),
      meta: { title: '个人空间' },
    },
    {
      path: '/users/:id',
      name: 'user-space',
      component: () => import('../views/UserSpaceView.vue'),
      meta: { title: '用户空间' },
    },
    {
      path: '/profile',
      name: 'profile',
      component: () => import('../views/ProfileView.vue'),
      meta: { title: '设置' },
    },
    {
      path: '/profile/:section(overview|verify|profile|privacy|appeals|security|about)',
      name: 'profile-section',
      component: () => import('../views/ProfileView.vue'),
      meta: { title: '设置' },
    },
    {
      path: '/messages',
      name: 'messages',
      component: () => import('../views/MessagesView.vue'),
      meta: { title: '消息中心' },
    },
    ...(import.meta.env.DEV
      ? [
          {
            path: '/m3',
            name: 'm3-gallery',
            component: () => import('../m3/GalleryView.vue'),
            meta: { title: 'M3E 组件预览' },
          },
        ]
      : []),
    {
      path: '/:pathMatch(.*)*',
      name: 'not-found',
      component: () => import('../views/NotFoundView.vue'),
      meta: { title: '页面不存在' },
    },
  ],
})

router.beforeEach(async (to) => {
  const auth = useAuthStore()
  if (!auth.initialized) {
    await auth.fetchMe()
  }
  if (to.meta.requiresAuth && !auth.isLoggedIn) {
    return { name: 'auth', query: { redirect: to.fullPath } }
  }
  return true
})

router.afterEach((to) => {
  const pageTitle = typeof to.meta.title === 'string' ? to.meta.title : ''
  document.title = pageTitle ? `${pageTitle} · ${APP_TITLE}` : APP_TITLE
})

setUnauthorizedHandler(() => {
  const auth = useAuthStore()
  if (!auth.token) return
  auth.logout()
  router.push({ name: 'auth', query: { redirect: router.currentRoute.value.fullPath } })
})

export default router
