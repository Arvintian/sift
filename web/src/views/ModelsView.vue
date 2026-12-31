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
  // Tri-state: undefined = unset (parameter not sent), true/false = sent.
  enable_thinking: undefined as boolean | undefined,
  rewrite_thinking: undefined as boolean | undefined,
  top_p: undefined as number | undefined,
  frequency_penalty: undefined as number | undefined,
  presence_penalty: undefined as number | undefined,
  timeout: undefined as number | undefined,
  max_retries: undefined as number | undefined,
  // JSON object textareas; edited as raw JSON, validated on build.
  custom_headers: '',
  extra_parameters: '',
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
    temperature: undefined, max_tokens: undefined,
    enable_thinking: undefined,
    rewrite_thinking: undefined,
    top_p: undefined, frequency_penalty: undefined, presence_penalty: undefined,
    timeout: undefined, max_retries: undefined,
    custom_headers: '', extra_parameters: '',
    vector_dimension: undefined,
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
    enable_thinking: m.config?.enable_thinking,
    rewrite_thinking: m.config?.rewrite_thinking,
    top_p: m.config?.top_p,
    frequency_penalty: m.config?.frequency_penalty,
    presence_penalty: m.config?.presence_penalty,
    timeout: m.config?.timeout,
    max_retries: m.config?.max_retries,
    custom_headers: m.config?.custom_headers ? JSON.stringify(m.config.custom_headers, null, 2) : '',
    extra_parameters: m.config?.extra_parameters ? JSON.stringify(m.config.extra_parameters, null, 2) : '',
    vector_dimension: m.capabilities?.vector_dimension,
    is_default: m.is_default,
    is_active: m.is_active,
  })
  dialogVisible.value = true
}

// parseJSONMap validates a JSON-object textarea. Empty text means "not
// set" (undefined); invalid JSON or a non-object throws so callers can
// surface the error instead of silently dropping the field.
function parseJSONMap(text: string, label: string): Record<string, unknown> | undefined {
  if (!text.trim()) return undefined
  let v: unknown
  try {
    v = JSON.parse(text)
  } catch {
    throw new Error(`${label} 不是合法 JSON`)
  }
  if (typeof v !== 'object' || v === null || Array.isArray(v)) {
    throw new Error(`${label} 必须是 JSON 对象,如 {"key": "value"}`)
  }
  return v as Record<string, unknown>
}

// buildConfig emits the full AIModelConfig. Since every backend field has
// an editor here, whole-object replacement on save is safe: fields left
// empty are deliberately removed, fields set via API elsewhere are visible
// and editable above.
function buildConfig(): Record<string, unknown> {
  const cfg: Record<string, unknown> = {}
  if (form.api_base) cfg.api_base = form.api_base
  if (form.api_key) cfg.api_key = form.api_key
  if (form.temperature !== undefined && form.temperature !== null) cfg.temperature = form.temperature
  if (form.max_tokens !== undefined && form.max_tokens !== null) cfg.max_tokens = form.max_tokens
  if (form.enable_thinking !== undefined && form.enable_thinking !== null) cfg.enable_thinking = form.enable_thinking
  if (form.rewrite_thinking !== undefined && form.rewrite_thinking !== null) cfg.rewrite_thinking = form.rewrite_thinking
  if (form.top_p !== undefined && form.top_p !== null) cfg.top_p = form.top_p
  if (form.frequency_penalty !== undefined && form.frequency_penalty !== null) cfg.frequency_penalty = form.frequency_penalty
  if (form.presence_penalty !== undefined && form.presence_penalty !== null) cfg.presence_penalty = form.presence_penalty
  if (form.timeout !== undefined && form.timeout !== null) cfg.timeout = form.timeout
  if (form.max_retries !== undefined && form.max_retries !== null) cfg.max_retries = form.max_retries
  const ch = parseJSONMap(form.custom_headers, '自定义请求头')
  if (ch) cfg.custom_headers = ch
  const ep = parseJSONMap(form.extra_parameters, '扩展参数')
  if (ep) cfg.extra_parameters = ep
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
        <el-form-item v-if="form.model_type === 'chat' || form.model_type === 'vision'" label="思考模式">
          <el-select v-model="form.enable_thinking" clearable style="width: 100%"
            placeholder="未设置(跟随服务商默认)">
            <el-option label="开启思考" :value="true" />
            <el-option label="关闭思考" :value="false" />
          </el-select>
        </el-form-item>
        <el-form-item v-if="form.model_type === 'chat' || form.model_type === 'vision'" label="改写思考">
          <el-select v-model="form.rewrite_thinking" clearable style="width: 100%"
            placeholder="未设置(跟随 API 默认)">
            <el-option label="开启思考" :value="true" />
            <el-option label="关闭思考" :value="false" />
          </el-select>
        </el-form-item>
        <el-form-item v-if="form.model_type === 'chat' || form.model_type === 'vision'" label="Top P">
          <el-input-number v-model="form.top_p" :min="0" :max="1" :step="0.05" />
        </el-form-item>
        <el-form-item v-if="form.model_type === 'chat' || form.model_type === 'vision'" label="Frequency Penalty">
          <el-input-number v-model="form.frequency_penalty" :min="-2" :max="2" :step="0.1" />
        </el-form-item>
        <el-form-item v-if="form.model_type === 'chat' || form.model_type === 'vision'" label="Presence Penalty">
          <el-input-number v-model="form.presence_penalty" :min="-2" :max="2" :step="0.1" />
        </el-form-item>
        <el-form-item label="超时(秒)">
          <el-input-number v-model="form.timeout" :min="1" :max="3600" :step="10"
            placeholder="默认 60" />
        </el-form-item>
        <el-form-item label="重试次数">
          <el-input-number v-model="form.max_retries" :min="0" :max="10" :step="1"
            placeholder="默认 3" />
        </el-form-item>
        <el-form-item label="自定义请求头">
          <el-input v-model="form.custom_headers" type="textarea" :rows="2" class="mono"
            placeholder='JSON 对象,如 {"X-Trace": "1"}' />
        </el-form-item>
        <el-form-item label="扩展参数">
          <el-input v-model="form.extra_parameters" type="textarea" :rows="2" class="mono"
            placeholder='原样透传给服务商,如 {"enable_thinking": false}' />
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