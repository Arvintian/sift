<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { Search } from '@element-plus/icons-vue'
import { search, listDatasets } from '../api'
import { apiError } from '../api/client'
import type { Dataset, SearchResponse } from '../api/types'

const datasets = ref<Dataset[]>([])
const loading = ref(false)
const result = ref<SearchResponse | null>(null)

const form = reactive({
  query: '',
  dataset_id: '' as string,
  top_k: 10,
  retrieval_mode: 'standard',
  // Default 0.3 filters out weak vector matches; users can slide to 0.
  similarity_threshold: 0.3,
  tags: '' as string,
})

async function loadDatasets() {
  try {
    datasets.value = await listDatasets()
    // backend /search requires an explicit dataset_id; preselect the first
    // dataset so an empty selection cannot fail the request.
    if (!form.dataset_id && datasets.value.length) {
      form.dataset_id = datasets.value[0].id
    }
  } catch (e) {
    ElMessage.error(apiError(e).message)
  }
}

async function doSearch() {
  if (!form.query.trim()) {
    ElMessage.warning('请输入查询内容')
    return
  }
  loading.value = true
  try {
    const tags = form.tags.split(',').map((s) => s.trim()).filter(Boolean)
    result.value = await search({
      query: form.query.trim(),
      dataset_id: form.dataset_id || undefined,
      top_k: form.top_k,
      retrieval_mode: form.retrieval_mode,
      similarity_threshold: form.similarity_threshold,
      tags: tags.length ? tags : undefined,
    })
    if (!result.value.results.length) {
      ElMessage.info('未检索到结果')
    }
  } catch (e) {
    ElMessage.error(apiError(e).message)
  } finally {
    loading.value = false
  }
}

onMounted(loadDatasets)

function highlight(content: string, highlights?: string[]): string {
  // Return content with <mark> around highlight spans (server-provided).
  if (!highlights?.length) return content
  let out = content
  for (const h of highlights) {
    if (!h) continue
    out = out.replaceAll(h, `\u0000${h}\u0001`)
  }
  return out
    .replaceAll('\u0000', '<mark>')
    .replaceAll('\u0001', '</mark>')
}
</script>

<template>
  <div class="page">
    <div class="page-header"><h2>检索</h2></div>

    <el-card style="margin-bottom: 16px">
      <el-form :model="form" label-width="110px">
        <el-form-item label="查询">
          <el-input
            v-model="form.query"
            placeholder="输入查询文本,回车检索"
            @keyup.enter="doSearch"
          >
            <template #append>
              <el-button :icon="Search" :loading="loading" @click="doSearch">检索</el-button>
            </template>
          </el-input>
        </el-form-item>
        <el-row :gutter="16">
          <el-col :span="8">
            <el-form-item label="数据集">
              <el-select v-model="form.dataset_id" clearable placeholder="全部" style="width: 100%">
                <el-option v-for="d in datasets" :key="d.id" :label="d.name" :value="d.id" />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col :span="8">
            <el-form-item label="检索模式">
              <el-select v-model="form.retrieval_mode" style="width: 100%">
                <el-option label="标准(向量召回)" value="standard" />
                <el-option label="深度(扩大候选池)" value="deep" />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col :span="8">
            <el-form-item label="Top K">
              <el-input-number v-model="form.top_k" :min="1" :max="50" style="width: 100%" />
            </el-form-item>
          </el-col>
        </el-row>
        <el-row :gutter="16">
          <el-col :span="8">
            <el-form-item label="相似度阈值">
              <el-slider v-model="form.similarity_threshold" :min="0" :max="1" :step="0.05" show-input />
            </el-form-item>
          </el-col>
          <el-col :span="16">
            <el-form-item label="标签过滤">
              <el-input v-model="form.tags" placeholder="逗号分隔,如 api,guide(留空不过滤)" />
            </el-form-item>
          </el-col>
        </el-row>
      </el-form>
    </el-card>

    <div v-if="result" style="margin-bottom: 8px" class="text-muted">
      命中 {{ result.total }} 条 · 耗时 {{ result.latency_ms }}ms
    </div>

    <el-empty v-if="result && !result.results.length" description="无结果" />

    <el-card
      v-for="(r, i) in result?.results ?? []"
      :key="r.chunk_id"
      style="margin-bottom: 12px"
    >
      <div style="display: flex; justify-content: space-between; align-items: center">
        <div>
          <strong>#{{ i + 1 }} {{ r.document_title }}</strong>
          <span v-if="r.section_title" class="text-muted"> · {{ r.section_title }}</span>
        </div>
        <el-tag size="small" type="primary">{{ r.score.toFixed(4) }}</el-tag>
      </div>
      <div
        class="chunk-content"
        v-html="highlight(r.content, r.highlights)"
      />
      <div style="margin-top: 8px">
        <el-tag v-for="t in r.tags ?? []" :key="t" size="small" type="info" style="margin-right: 4px">
          {{ t }}
        </el-tag>
        <span class="text-muted mono" style="margin-left: 8px">{{ r.document_id }}</span>
      </div>
    </el-card>
  </div>
</template>

<style scoped>
.chunk-content {
  margin-top: 8px;
  white-space: pre-wrap;
  line-height: 1.6;
  color: #303133;
  max-height: 240px;
  overflow: auto;
}
.chunk-content :deep(mark) {
  background: #fdf6ec;
  color: #b88230;
  padding: 0 2px;
}
</style>