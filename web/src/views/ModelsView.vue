<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Plus, Refresh, Delete, Edit, Connection } from '@element-plus/icons-vue'
import { listModels, createModel, updateModel, deleteModel, checkModel } from '../api'
import { apiError } from '../api/client'
import type { AIModel } from '../api/types'

const loading = ref(false)
const models = ref<AIModel[]>([])
const filterType = ref('')

const dialogVisible = ref(false)
const editing = ref<AIModel | null>(null)
const saving = ref(false)
const checking = ref(false)
const checkResult = ref<{ valid: boolean; error?: string } | null>(null)

const form = reactive({
  name: '',
  description: '',
  model_type: 'chat',
  provider: 'custom',
  model_name: '',
  api_base: '',
  api_key: '',
  temperature: undefined as number | undefined,
  max_tokens: undefined as number | undefined,
  vector_dimension: undefined as number | undefined,
  is_default: false,
  is_active: true,
})

async function load() {
  loading.value = true
  try {
    models.value = await listModels(filterType.value ? { model_type: filterType.value } : undefined)
  } catch (e) {
    ElMessage.error(apiError(e).message)
  } finally {
    loading.value = false
  }
}

function openCreate() {
  editing.value = null
  checkResult.value = null
  Object.assign(form, {
    name: '', description: '', model_type: 'chat', provider: 'custom',
    model_name: '', api_base: '', api_key: '',
    temperature: undefined, max_tokens: undefined, vector_dimension: undefined,
    is_default: false, is_active: true,
  })
  dialogVisible.value = true
}

function openEdit(m: AIModel) {
  editing.value = m
  checkResult.value = null
  Object.assign(form, {
    name: m.name,
    description: m.description,
    model_type: m.model_type,
    provider: m.provider || 'custom',
    model_name: m.model_name,
    api_base: m.config?.api_base ?? '',
    api_key: m.config?.api_key ?? '',
    temperature: m.config?.temperature,
    max_tokens: m.config?.max_tokens,
    vector_dimension: m.capabilities?.vector_dimension,
    is_default: m.is_default,
    is_active: m.is_active,
  })
  dialogVisible.value = true
}

function buildConfig(): Record<string, unknown> {
  const cfg: Record<string, unknown> = {}
  if (form.api_base) cfg.api_base = form.api_base
  if (form.api_key) cfg.api_key = form.api_key
  if (form.temperature !== undefined) cfg.temperature = form.temperature
  if (form.max_tokens !== undefined) cfg.max_tokens = form.max_tokens
  return cfg
}

async function save() {
  if (!form.name || !form.model_name) {
    ElMessage.warning('名称和模型标识必填')
    return
  }
  saving.value = true
  try {
    if (editing.value) {
      const body: Record<string, unknown> = {
        name: form.name,
        description: form.description,
        provider: form.provider,
        model_name: form.model_name,
        config: buildConfig(),
        is_default: form.is_default,
        is_active: form.is_active,
      }
      if (form.model_type === 'embedding') {
        body.capabilities = {
          ...(editing.value.capabilities ?? {}),
          ...(form.vector_dimension ? { vector_dimension: form.vector_dimension } : {}),
        }
      }
      await updateModel(editing.value.id, body)
      ElMessage.success('已更新')
    } else {
      const body: Record<string, unknown> = {
        name: form.name,
        description: form.description,
        model_type: form.model_type,
        provider: form.provider,
        model_name: form.model_name,
        config: buildConfig(),
        is_default: form.is_default,
      }
      if (form.model_type === 'embedding' && form.vector_dimension) {
        body.capabilities = { vector_dimension: form.vector_dimension }
      }
      await createModel(body)
      ElMessage.success('已创建')
    }
    dialogVisible.value = false
    await load()
  } catch (e) {
    ElMessage.error(apiError(e).message)
  } finally {
    saving.value = false
  }
}

async function doCheck() {
  if (!form.model_name) {
    ElMessage.warning('请先填写模型标识')
    return
  }
  checking.value = true
  checkResult.value = null
  try {
    checkResult.value = await checkModel({
      model_type: form.model_type,
      model_name: form.model_name,
      config: buildConfig(),
    })
  } catch (e) {
    checkResult.value = { valid: false, error: apiError(e).message }
  } finally {
    checking.value = false
  }
}

async function remove(m: AIModel) {
  await ElMessageBox.confirm(`确认删除模型「${m.name}」?`, '删除模型', {
    type: 'warning', confirmButtonText: '删除', cancelButtonText: '取消',
  })
  try {
    await deleteModel(m.id)
    ElMessage.success('已删除')
    await load()
  } catch (e) {
    ElMessage.error(apiError(e).message)
  }
}

const typeLabel = (t: string) =>
  ({ chat: '对话', embedding: '向量化' }[t] ?? t)
const typeTag = (t: string) =>
  ({ chat: 'primary', embedding: 'success' }[t] ?? 'info')

onMounted(load)
</script>

<template>
  <div class="page">
    <div class="page-header">
      <div style="display: flex; align-items: center; gap: 12px">
        <h2>模型管理</h2>
        <el-select v-model="filterType" clearable placeholder="全部类型" style="width: 130px" @change="load">
          <el-option label="对话 chat" value="chat" />
          <el-option label="向量化 embedding" value="embedding" />
        </el-select>
      </div>
      <el-button type="primary" :icon="Plus" @click="openCreate">新建模型</el-button>
    </div>

    <el-table :data="models" v-loading="loading" stripe>
      <el-table-column label="名称" min-width="160">
        <template #default="{ row }">
          <div>
            {{ row.name }}
            <el-tag v-if="row.is_default" size="small" type="success" style="margin-left: 6px">默认</el-tag>
          </div>
          <div class="text-muted mono">{{ row.id }}</div>
        </template>
      </el-table-column>
      <el-table-column label="类型" width="110">
        <template #default="{ row }">
          <el-tag :type="typeTag(row.model_type)" size="small">{{ typeLabel(row.model_type) }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column label="Provider / 模型" min-width="180">
        <template #default="{ row }">
          <div>{{ row.provider }}</div>
          <div class="text-muted mono">{{ row.model_name }}</div>
        </template>
      </el-table-column>
      <el-table-column label="API Base" min-width="180" show-overflow-tooltip>
        <template #default="{ row }">
          <span class="text-muted mono">{{ row.config?.api_base || '-' }}</span>
        </template>
      </el-table-column>
      <el-table-column label="状态" width="90">
        <template #default="{ row }">
          <el-tag :type="row.is_active ? 'success' : 'info'" size="small">
            {{ row.is_active ? '启用' : '停用' }}
          </el-tag>
        </template>
      </el-table-column>
      <el-table-column label="操作" width="160" fixed="right">
        <template #default="{ row }">
          <el-button link type="primary" :icon="Edit" @click="openEdit(row)">编辑</el-button>
          <el-button link type="danger" :icon="Delete" @click="remove(row)">删除</el-button>
        </template>
      </el-table-column>
      <template #empty>
        <el-empty description="暂无模型,点击右上角新建" />
      </template>
    </el-table>

    <el-dialog
      v-model="dialogVisible"
      :title="editing ? '编辑模型' : '新建模型'"
      width="560px"
    >
      <el-form :model="form" label-width="110px">
        <el-form-item label="名称" required>
          <el-input v-model="form.name" placeholder="显示名称" />
        </el-form-item>
        <el-form-item label="描述">
          <el-input v-model="form.description" />
        </el-form-item>
        <el-form-item v-if="!editing" label="类型">
          <el-select v-model="form.model_type" style="width: 100%">
            <el-option label="对话 chat" value="chat" />
            <el-option label="向量化 embedding" value="embedding" />
          </el-select>
        </el-form-item>
        <el-form-item label="Provider">
          <el-select v-model="form.provider" style="width: 100%">
            <el-option label="OpenAI 兼容" value="custom" />
          </el-select>
        </el-form-item>
        <el-form-item label="模型标识" required>
          <el-input v-model="form.model_name" placeholder="如 gpt-4o-mini / text-embedding-v3" />
        </el-form-item>
        <el-form-item label="API Base">
          <el-input v-model="form.api_base" placeholder="如 https://api.openai.com/v1" />
        </el-form-item>
        <el-form-item label="API Key">
          <el-input v-model="form.api_key" type="password" show-password
            :placeholder="editing && !form.api_key ? '(不修改则留空)' : 'sk-...'" />
        </el-form-item>
        <el-form-item v-if="form.model_type === 'chat' || form.model_type === 'vision'" label="Temperature">
          <el-input-number v-model="form.temperature" :min="0" :max="2" :step="0.1" />
        </el-form-item>
        <el-form-item v-if="form.model_type === 'embedding'" label="向量维度">
          <el-input-number v-model="form.vector_dimension" :min="1" :max="16384" :step="128" />
        </el-form-item>
        <el-form-item v-if="form.model_type === 'chat' || form.model_type === 'vision'" label="Max Tokens">
          <el-input-number v-model="form.max_tokens" :min="1" :max="128000" :step="256" />
        </el-form-item>
        <el-form-item v-if="editing" label="设为默认">
          <el-switch v-model="form.is_default" />
        </el-form-item>
        <el-form-item v-if="editing" label="启用">
          <el-switch v-model="form.is_active" />
        </el-form-item>

        <el-form-item label="连通性">
          <el-button :icon="Connection" :loading="checking" @click="doCheck">测试连接</el-button>
          <el-tag v-if="checkResult" :type="checkResult.valid ? 'success' : 'danger'" size="small" style="margin-left: 10px">
            {{ checkResult.valid ? '连接成功' : checkResult.error }}
          </el-tag>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="dialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="saving" @click="save">保存</el-button>
      </template>
    </el-dialog>
  </div>
</template>