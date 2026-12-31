<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Upload, Delete, Refresh, Edit, RefreshRight, Document as DocumentIcon } from '@element-plus/icons-vue'
import {
  listDocuments, uploadDocument, updateDocument, deleteDocument,
  batchDeleteDocuments, reindexDocument, getDataset, listDocumentChunks,
  getDocumentRaw,
} from '../api'
import { apiError } from '../api/client'
import { renderMarkdown } from '../utils/markdown'
import type { Document, Chunk } from '../api/types'

const props = defineProps<{ id: string }>()

const loading = ref(false)
const docs = ref<Document[]>([])
const datasetName = ref('')
const total = ref(0)
const page = ref(1)
const pageSize = ref(20)
const selection = ref<Document[]>([])

const uploading = ref(false)
const fileInput = ref<HTMLInputElement>()

const editVisible = ref(false)
const editDoc = ref<Document | null>(null)
const editTags = ref('')
const editMetadata = ref('')
const saving = ref(false)

// chunks drawer
const chunksVisible = ref(false)
const chunksLoading = ref(false)
const chunks = ref<Chunk[]>([])
const chunkDoc = ref<Document | null>(null)

let pollTimer: ReturnType<typeof setTimeout> | null = null

const hasUnfinished = computed(() =>
  docs.value.some((d) => d.status === 'pending' || d.status === 'processing'),
)

async function load() {
  loading.value = true
  try {
    const res = await listDocuments(props.id, { page: page.value, page_size: pageSize.value })
    docs.value = res.documents ?? []
    total.value = res.total
  } catch (e) {
    ElMessage.error(apiError(e).message)
  } finally {
    loading.value = false
    schedulePoll()
  }
}

function schedulePoll() {
  if (pollTimer) clearTimeout(pollTimer)
  if (!hasUnfinished.value) return
  if (document.hidden) return
  pollTimer = setTimeout(() => { if (!document.hidden) load() }, 2500)
}

onMounted(async () => {
  try {
    const ds = await getDataset(props.id)
    datasetName.value = ds.name
  } catch { /* non-fatal */ }
  await load()
  document.addEventListener('visibilitychange', onVisibility)
})
onBeforeUnmount(() => {
  if (pollTimer) clearTimeout(pollTimer)
  document.removeEventListener('visibilitychange', onVisibility)
  revokePreviewUrl()
})
function onVisibility() {
  if (!document.hidden && hasUnfinished.value) load()
}

// ---------------------------------------------------------------------------
// upload
// ---------------------------------------------------------------------------

function pickFiles() {
  fileInput.value?.click()
}

async function onFilesChosen(ev: Event) {
  const input = ev.target as HTMLInputElement
  const files = Array.from(input.files ?? [])
  input.value = '' // allow re-selecting the same file
  if (!files.length) return
  uploading.value = true
  let ok = 0
  const failures: string[] = []
  for (const f of files) {
    try {
      await uploadDocument(props.id, f)
      ok++
    } catch (e) {
      failures.push(`${f.name}: ${apiError(e).message}`)
    }
  }
  uploading.value = false
  if (ok) ElMessage.success(`${ok} 个文件已提交,后台处理中`)
  for (const msg of failures) ElMessage.error(msg)
  await load()
}

// ---------------------------------------------------------------------------
// edit / delete / reindex
// ---------------------------------------------------------------------------

function openEdit(doc: Document) {
  editDoc.value = doc
  editTags.value = (doc.tags ?? []).join(', ')
  editMetadata.value = doc.metadata ? JSON.stringify(doc.metadata, null, 2) : ''
  editVisible.value = true
}

async function saveEdit() {
  if (!editDoc.value) return
  let metadata: Record<string, unknown> | undefined
  if (editMetadata.value.trim()) {
    try {
      metadata = JSON.parse(editMetadata.value)
    } catch {
      ElMessage.error('metadata 不是合法 JSON')
      return
    }
  }
  const tags = editTags.value.split(',').map((s) => s.trim()).filter(Boolean)
  saving.value = true
  try {
    await updateDocument(props.id, editDoc.value.id, {
      metadata: metadata ?? {},
      tags,
    })
    ElMessage.success('已更新')
    editVisible.value = false
    await load()
  } catch (e) {
    ElMessage.error(apiError(e).message)
  } finally {
    saving.value = false
  }
}

async function openChunks(doc: Document) {
  chunkDoc.value = doc
  chunks.value = []
  chunksVisible.value = true
  chunksLoading.value = true
  try {
    const res = await listDocumentChunks(props.id, doc.id)
    chunks.value = res.chunks ?? []
  } catch (e) {
    ElMessage.error(apiError(e).message)
  } finally {
    chunksLoading.value = false
  }
}

// Extensions treated as text and decoded as UTF-8 for in-app preview;
// anything else (pdf, images, ...) is previewed via an object URL.
const TEXT_EXTS = new Set([
  'md', 'markdown', 'txt', 'log', 'json', 'csv', 'tsv', 'xml', 'yaml', 'yml',
  'ini', 'conf', 'ts', 'tsx', 'js', 'go', 'py', 'java', 'sh', 'sql',
  'html', 'htm', 'css', 'scss',
])

const previewVisible = ref(false)
const previewLoading = ref(false)
const previewTitle = ref('')
const previewText = ref('')
const previewUrl = ref('')
const previewIsText = ref(false)
const previewIsMarkdown = ref(false)

const previewHtml = computed(() =>
  previewIsMarkdown.value ? renderMarkdown(previewText.value) : '',
)

function revokePreviewUrl() {
  if (previewUrl.value) {
    URL.revokeObjectURL(previewUrl.value)
    previewUrl.value = ''
  }
}

async function openRaw(doc: Document) {
  previewTitle.value = doc.title || doc.filename
  previewText.value = ''
  previewIsText.value = false
  previewIsMarkdown.value = false
  revokePreviewUrl()
  previewVisible.value = true
  previewLoading.value = true
  try {
    const blob = await getDocumentRaw(props.id, doc.id)
    const ext = (doc.filename.split('.').pop() ?? '').toLowerCase()
    if (TEXT_EXTS.has(ext)) {
      previewIsText.value = true
      previewIsMarkdown.value = ext === 'md' || ext === 'markdown'
      // Explicit UTF-8 decode: blob.text() ignores any encoding hints,
      // so no browser charset guessing / mojibake.
      previewText.value = await blob.text()
    } else {
      previewUrl.value = URL.createObjectURL(blob)
    }
  } catch (e) {
    ElMessage.error(apiError(e).message)
  } finally {
    previewLoading.value = false
  }
}

async function removeOne(doc: Document) {
  await ElMessageBox.confirm(`确认删除文档「${doc.title || doc.filename}」?`, '删除文档', {
    type: 'warning', confirmButtonText: '删除', cancelButtonText: '取消',
  })
  try {
    await deleteDocument(props.id, doc.id)
    ElMessage.success('已删除')
    await load()
  } catch (e) {
    ElMessage.error(apiError(e).message)
  }
}

async function removeSelected() {
  if (!selection.value.length) return
  await ElMessageBox.confirm(`确认删除选中的 ${selection.value.length} 个文档?`, '批量删除', {
    type: 'warning', confirmButtonText: '删除', cancelButtonText: '取消',
  })
  try {
    const res = await batchDeleteDocuments(props.id, selection.value.map((d) => d.id))
    if (res.failed?.length) {
      ElMessage.warning(`删除 ${res.deleted} 个,失败 ${res.failed.length} 个`)
    } else {
      ElMessage.success(`已删除 ${res.deleted} 个文档`)
    }
    await load()
  } catch (e) {
    ElMessage.error(apiError(e).message)
  }
}

async function reindex(doc: Document) {
  try {
    const res = await reindexDocument(props.id, doc.id)
    ElMessage.success(res.message || '已提交重建任务')
    await load()
  } catch (e) {
    ElMessage.error(apiError(e).message)
  }
}

// ---------------------------------------------------------------------------

const statusType = (s: string) =>
  ({ pending: 'info', processing: 'primary', completed: 'success', failed: 'danger' }[s] ?? 'info')

function fmtSize(n: number) {
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${(n / 1024 / 1024).toFixed(1)} MB`
}

watch(page, load)
</script>

<template>
  <div class="page">
    <div class="page-header">
      <div>
        <h2>{{ datasetName || '文档' }}</h2>
        <span class="text-muted">共 {{ total }} 个文档</span>
      </div>
      <div>
        <el-button :icon="Refresh" @click="load">刷新</el-button>
        <el-button
          v-if="selection.length"
          type="danger"
          :icon="Delete"
          @click="removeSelected"
        >
          删除选中 ({{ selection.length }})
        </el-button>
        <el-button type="primary" :icon="Upload" :loading="uploading" @click="pickFiles">
          上传文档
        </el-button>
        <input
          ref="fileInput"
          type="file"
          multiple
          hidden
          @change="onFilesChosen"
        />
      </div>
    </div>

    <el-table
      :data="docs"
      v-loading="loading"
      stripe
      @selection-change="selection = $event"
    >
      <el-table-column type="selection" width="40" />
      <el-table-column label="标题 / 文件名" min-width="200">
        <template #default="{ row }">
          <div class="doc-title" @click="openChunks(row)">{{ row.title || row.filename }}</div>
          <div class="text-muted">{{ row.filename }}</div>
        </template>
      </el-table-column>
      <el-table-column label="大小" width="90">
        <template #default="{ row }">{{ fmtSize(row.file_size) }}</template>
      </el-table-column>
      <el-table-column label="状态" width="200">
        <template #default="{ row }">
          <el-tag :type="statusType(row.status)" size="small">{{ row.status }}</el-tag>
          <div v-if="row.progress_msg" class="text-muted" style="margin-top: 2px">
            {{ row.progress_msg }}
          </div>
        </template>
      </el-table-column>
      <el-table-column label="标签" min-width="140">
        <template #default="{ row }">
          <el-tag
            v-for="t in row.tags ?? []"
            :key="t"
            size="small"
            type="info"
            style="margin-right: 4px"
          >{{ t }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column label="上传时间" width="170">
        <template #default="{ row }">
          <span class="text-muted">{{ new Date(row.created_at).toLocaleString() }}</span>
        </template>
      </el-table-column>
      <el-table-column label="操作" width="280" fixed="right">
        <template #default="{ row }">
          <div class="op-cell">
            <el-button link type="primary" :icon="DocumentIcon" @click="openRaw(row)">原文</el-button>
            <el-button link type="primary" :icon="Edit" @click="openEdit(row)">编辑</el-button>
            <el-button link type="primary" :icon="RefreshRight" @click="reindex(row)">重建</el-button>
            <el-button link type="danger" :icon="Delete" @click="removeOne(row)">删除</el-button>
          </div>
        </template>
      </el-table-column>
      <template #empty>
        <el-empty description="暂无文档,点击右上角上传">
          <el-button type="primary" :icon="Upload" @click="pickFiles">上传文档</el-button>
        </el-empty>
      </template>
    </el-table>

    <el-pagination
      v-if="total > pageSize"
      style="margin-top: 16px; justify-content: flex-end"
      layout="total, prev, pager, next"
      :total="total"
      :page-size="pageSize"
      v-model:current-page="page"
    />

    <!-- edit dialog -->
    <el-dialog v-model="editVisible" title="编辑文档" width="520px">
      <el-form label-width="90px">
        <el-form-item label="标签">
          <el-input v-model="editTags" placeholder="逗号分隔,如: api,guide" />
        </el-form-item>
        <el-form-item label="Metadata">
          <el-input
            v-model="editMetadata"
            type="textarea"
            :rows="6"
            class="mono"
            placeholder='JSON 对象,如 {"author": "arvin"}'
          />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="editVisible = false">取消</el-button>
        <el-button type="primary" :loading="saving" @click="saveEdit">保存</el-button>
      </template>
    </el-dialog>

    <!-- chunks drawer -->
    <el-drawer
      v-model="chunksVisible"
      :title="`Chunks — ${chunkDoc?.title || chunkDoc?.filename || ''}`"
      size="560px"
    >
      <div v-loading="chunksLoading">
        <el-empty
          v-if="!chunksLoading && !chunks.length"
          description="该文档暂无 chunk(可能尚未完成索引)"
        />
        <div v-for="c in chunks" :key="c.id" class="chunk-item">
          <div class="chunk-head">
            <el-tag size="small" type="info">#{{ c.seq }}</el-tag>
            <span v-if="c.section_title" class="chunk-section">{{ c.section_title }}</span>
          </div>
          <div class="chunk-content">{{ c.content }}</div>
        </div>
      </div>
    </el-drawer>

    <!-- raw document preview dialog -->
    <el-dialog
      v-model="previewVisible"
      :title="`原文预览 — ${previewTitle}`"
      width="70%"
      top="5vh"
      @closed="revokePreviewUrl"
    >
      <div v-loading="previewLoading" class="preview-body">
        <div v-if="previewIsMarkdown" class="markdown-body" v-html="previewHtml" />
        <pre v-else-if="previewIsText" class="preview-text">{{ previewText }}</pre>
        <iframe
          v-else-if="previewUrl"
          :src="previewUrl"
          class="preview-frame"
          title="原文预览"
        />
      </div>
    </el-dialog>
  </div>
</template>