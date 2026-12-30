import { createRouter, createWebHistory } from 'vue-router'

export const router = createRouter({
  history: createWebHistory('/'),
  routes: [
    { path: '/', redirect: '/datasets' },
    {
      path: '/datasets',
      name: 'datasets',
      component: () => import('../views/DatasetsView.vue'),
    },
    {
      path: '/datasets/:id/documents',
      name: 'documents',
      component: () => import('../views/DocumentsView.vue'),
      props: true,
    },
    {
      path: '/models',
      name: 'models',
      component: () => import('../views/ModelsView.vue'),
    },
    {
      path: '/search',
      name: 'search',
      component: () => import('../views/SearchView.vue'),
    },
    {
      path: '/qa',
      name: 'qa',
      component: () => import('../views/QaView.vue'),
    },
  ],
})