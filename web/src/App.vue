<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, ref } from 'vue'
import { useRoute } from 'vue-router'
import { ElMessage } from 'element-plus'
import {
  FolderOpened, Coin, Search, ChatDotRound,
} from '@element-plus/icons-vue'
import { getToken, setToken, unauthorizedEvent } from './api/client'

const route = useRoute()

const tokenVisible = ref(false)
const tokenInput = ref('')

function promptToken() {
  tokenInput.value = getToken()
  tokenVisible.value = true
}

function saveToken() {
  setToken(tokenInput.value.trim())
  tokenVisible.value = false
  ElMessage.success('Token 已保存')
  // Retry whatever failed: simplest is a reload of current view data.
  window.location.reload()
}

function onUnauthorized() {
  if (!tokenVisible.value) promptToken()
}

onMounted(() => {
  window.addEventListener(unauthorizedEvent, onUnauthorized)
  if (!getToken()) promptToken()
})
onBeforeUnmount(() => window.removeEventListener(unauthorizedEvent, onUnauthorized))

const activeMenu = computed(() => {
  if (route.path.startsWith('/datasets')) return '/datasets'
  return route.path
})
</script>

<template>
  <el-container style="height: 100%">
    <el-aside width="200px" style="background: #fff; border-right: 1px solid #e4e7ed">
      <div class="logo">
        <span class="logo-text">RAG 控制台</span>
      </div>
      <el-menu :default-active="activeMenu" router>
        <el-menu-item index="/datasets">
          <el-icon><FolderOpened /></el-icon>
          <span>数据集</span>
        </el-menu-item>
        <el-menu-item index="/models">
          <el-icon><Coin /></el-icon>
          <span>模型管理</span>
        </el-menu-item>
        <el-menu-item index="/search">
          <el-icon><Search /></el-icon>
          <span>检索测试</span>
        </el-menu-item>
        <el-menu-item index="/qa">
          <el-icon><ChatDotRound /></el-icon>
          <span>问答</span>
        </el-menu-item>
      </el-menu>
      <div class="aside-footer">
        <el-button link size="small" @click="promptToken">设置 Token</el-button>
      </div>
    </el-aside>

    <el-main style="padding: 0; overflow: auto">
      <router-view />
    </el-main>
  </el-container>

  <el-dialog
    v-model="tokenVisible"
    title="API Token"
    width="420px"
    :close-on-click-modal="false"
  >
    <el-alert
      v-if="!getToken()"
      type="info"
      :closable="false"
      title="服务端开启了 API 鉴权,请输入与 config.yaml 中 api.token 一致的 Bearer Token。若服务端未开启鉴权,留空即可。"
      style="margin-bottom: 12px"
    />
    <el-input
      v-model="tokenInput"
      type="password"
      show-password
      placeholder="sk-..."
      @keyup.enter="saveToken"
    />
    <template #footer>
      <el-button @click="tokenVisible = false">取消</el-button>
      <el-button type="primary" @click="saveToken">保存</el-button>
    </template>
  </el-dialog>
</template>

<style scoped>
.logo {
  display: flex;
  align-items: baseline;
  gap: 8px;
  padding: 18px 20px 12px;
}
.logo-text {
  font-size: 22px;
  font-weight: 700;
  letter-spacing: 1px;
}
.aside-footer {
  position: absolute;
  bottom: 12px;
  left: 20px;
}
</style>