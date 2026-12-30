<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox, type FormInstance, type FormRules } from 'element-plus'
import { Plus, Refresh, Delete, Edit, DataAnalysis, Document } from '@element-plus/icons-vue'
import {
  listDatasets, createDataset, updateDataset, deleteDataset,
  datasetStats, listModels,
} from '../api'
import { apiError } from '../api/client'
import type { Dataset, DatasetStats, AIModel } from '../api/types'

const router = useRouter()

const loading = ref(false)
const datasets = ref<Dataset[]>([])
const embeddingModels = ref<AIModel[]>([])

const statsVisible = ref(false)
const stats = ref<DatasetStats | null>(null)

const dialogVisible = ref(false)
const editing = ref<Dataset | null>(null)
const formRef = ref<FormInstance>()
const saving = ref(false)

const form = reactive({
  name: '',
  description: '',
  dense_model_id: '' as string | undefined,
  chunk_size: 1024,
  chunk_overlap: 128,
})

const rules: FormRules = {
  name: [{ required: true, message: '请输入名称', trigger: 'blur' }],
}

async function load() {
  loading.value = true
  try {
    datasets.value = await listDatasets()
  } catch (e) {
    ElMessage.error(apiError(e).message)
  } finally {
    loading.value = false
  }
}

async function loadModels() {
  try {
    embeddingModels.value = await listModels({ model_type: 'embedding' })
  } catch { /* non-fatal */ }
}

function openCreate() {
  editing.value = null
  Object.assign(form, {
    name: '', description: '',
    dense_model_id: embeddingModels.value.find((m) => m.is_default)?.id ?? undefined,
    chunk_size: 1024, chunk_overlap: 128,
  })
  dialogVisible.value = true
}

function openEdit(ds: Dataset) {
  editing.value = ds
  Object.assign(form, {
    name: ds.name,
    description: ds.description,
    dense_model_id: ds.dense_model_id || undefined,
    chunk_size: ds.config?.chunk_size ?? 1024,
    chunk_overlap: ds.config?.chunk_overlap ?? 128,
  })
  dialogVisible.value = true
}

async function save() {
  if (!formRef.value) return
  await formRef.value.validate()
  saving.value = true
  try {
    const body: Record<string, unknown> = {
      name: form.name,
      description: form.description,
      dense_model_id: form.dense_model_id || null,
      config: { chunk_size: form.chunk_size, chunk_overlap: form.chunk_overlap },
    }
    if (editing.value) {
      await updateDataset(editing.value.id, body)
      ElMessage.success('已更新')
    } else {
      await createDataset(body)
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

async function remove(ds: Dataset) {
  await ElMessageBox.confirm(
    `删除数据集「${ds.name}」会同时删除其全部文档、chunk 与向量,不可恢复。确认删除?`,
    '删除数据集',
    { type: 'warning', confirmButtonText: '删除', cancelButtonText: '取消' },
  )
  try {
    await deleteDataset(ds.id)
    ElMessage.success('已删除')
    await load()
  } catch (e) {
    ElMessage.error(apiError(e).message)
  }
}

async function showStats(ds: Dataset) {
  try {
    stats.value = await datasetStats(ds.id)
    statsVisible.value = true
  } catch (e) {
    ElMessage.error(apiError(e).message)
  }
}

function fmtSize(n: number) {
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${(n / 1024 / 1024).toFixed(1)} MB`
}

onMounted(() => {
  load()
  loadModels()
})
</script>

<template>
  <div class="page">
    <div class="page-header">
      <h2>数据集</h2>
      <el-button type="primary" :icon="Plus" @click="openCreate">新建数据集</el-button>
    </div>

    <el-table :data="datasets" v-loading="loading" stripe>
      <el-table-column prop="name" label="名称" min-width="200" show-overflow-tooltip>
        <template #default="{ row }">
          <el-link type="primary" @click="router.push(`/datasets/${row.id}/documents`)">
            {{ row.name }}
          </el-link>
        </template>
      </el-table-column>
      <el-table-column prop="description" label="描述" min-width="200" show-overflow-tooltip />
      <el-table-column label="Chunk 配置" width="120">
        <template #default="{ row }">
          <span class="text-muted">{{ row.config?.chunk_size }} / {{ row.config?.chunk_overlap }}</span>
        </template>
      </el-table-column>
      <el-table-column label="创建时间" width="170">
        <template #default="{ row }">
          <span class="text-muted">{{ new Date(row.created_at).toLocaleString() }}</span>
        </template>
      </el-table-column>
      <el-table-column label="操作" width="290" fixed="right" class-name="nowrap-cell">
        <template #default="{ row }">
          <el-button link type="primary" :icon="Document" @click="router.push(`/datasets/${row.id}/documents`)">文档</el-button>
          <el-button link type="primary" :icon="DataAnalysis" @click="showStats(row)">统计</el-button>
          <el-button link type="primary" :icon="Edit" @click="openEdit(row)">编辑</el-button>
          <el-button link type="danger" :icon="Delete" @click="remove(row)">删除</el-button>
        </template>
      </el-table-column>
      <template #empty>
        <el-empty description="暂无数据集,点击右上角新建" />
      </template>
    </el-table>

    <!-- create / edit dialog -->
    <el-dialog
      v-model="dialogVisible"
      :title="editing ? '编辑数据集' : '新建数据集'"
      width="560px"
    >
      <el-form ref="formRef" :model="form" :rules="rules" label-width="130px">
        <el-form-item label="名称" prop="name">
          <el-input v-model="form.name" placeholder="数据集名称" />
        </el-form-item>
        <el-form-item label="描述">
          <el-input v-model="form.description" type="textarea" :rows="2" />
        </el-form-item>
        <el-form-item label="Embedding 模型">
          <el-select v-model="form.dense_model_id" clearable placeholder="留空使用系统默认 embedding 模型" style="width: 100%">
            <el-option
              v-for="m in embeddingModels"
              :key="m.id"
              :label="`${m.name} (${m.model_name})`"
              :value="m.id"
            />
          </el-select>
        </el-form-item>
        <el-form-item label="Chunk 大小">
          <el-input-number v-model="form.chunk_size" :min="64" :max="8192" :step="64" />
        </el-form-item>
        <el-form-item label="Chunk 重叠">
          <el-input-number v-model="form.chunk_overlap" :min="0" :max="4096" :step="10" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="dialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="saving" @click="save">保存</el-button>
      </template>
    </el-dialog>

    <!-- stats dialog -->
    <el-dialog v-model="statsVisible" title="数据集统计" width="480px">
      <template v-if="stats">
        <h3 style="margin-top: 0">{{ stats.dataset.name }}</h3>
        <el-descriptions :column="2" border>
          <el-descriptions-item label="文档总数">{{ stats.total_documents }}</el-descriptions-item>
          <el-descriptions-item label="总大小">{{ fmtSize(stats.total_file_size) }}</el-descriptions-item>
          <el-descriptions-item label="待处理">
            <el-tag v-if="stats.pending_docs" type="warning" size="small">{{ stats.pending_docs }}</el-tag>
            <span v-else>0</span>
          </el-descriptions-item>
          <el-descriptions-item label="处理中">
            <el-tag v-if="stats.processing_docs" type="primary" size="small">{{ stats.processing_docs }}</el-tag>
            <span v-else>0</span>
          </el-descriptions-item>
          <el-descriptions-item label="已完成">
            <el-tag type="success" size="small">{{ stats.completed_docs }}</el-tag>
          </el-descriptions-item>
          <el-descriptions-item label="失败">
            <el-tag v-if="stats.failed_docs" type="danger" size="small">{{ stats.failed_docs }}</el-tag>
            <span v-else>0</span>
          </el-descriptions-item>
        </el-descriptions>
      </template>
      <template #footer>
        <el-button :icon="Refresh" @click="stats && showStats(stats.dataset)">刷新</el-button>
        <el-button type="primary" @click="statsVisible = false">关闭</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<style>
/* keep action buttons on a single line regardless of column width */
.nowrap-cell .cell {
  white-space: nowrap;
}
</style>