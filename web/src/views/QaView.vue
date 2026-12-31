<script setup lang="ts">
import { nextTick, onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { Promotion, Delete, Document, Loading, MagicStick, ArrowDown } from '@element-plus/icons-vue'
import { ask, askStream, listDatasets } from '../api'
import { apiError } from '../api/client'
import { renderMarkdown } from '../utils/markdown'
import type { Dataset, ChatMessage, QAResponse, SearchResult } from '../api/types'

interface UiMessage {
  role: 'user' | 'assistant'
  content: string
  // Model thinking text; echoed back in chat_history so the next LLM
  // call sees the full previous reasoning.
  reasoning?: string
  // Thinking UX state: when reasoning began/ended (ms epoch) and the
  // user's manual expand/collapse override (undefined = auto: expanded
  // while thinking, collapsed once the answer starts).
  thinkingStart?: number
  thinkingMs?: number
  thinkingOpen?: boolean
  context?: SearchResult[]
  streaming?: boolean
  error?: boolean
  // The query actually sent to retrieval (may be rewritten from the
  // user's question in multi-turn conversations).
  searchQuery?: string
  queryRewritten?: boolean
}

const datasets = ref<Dataset[]>([])
const messages = ref<UiMessage[]>([])
const input = ref('')
const sending = ref(false)
let abort: AbortController | null = null

const settings = reactive({
  dataset_id: '' as string,
  top_k: 10,
  retrieval_mode: 'standard',
  // Default 0.3 filters out weak vector matches; users can slide to 0.
  similarity_threshold: 0.3,
  use_history: true,
  stream: true,
})

const ctxVisible = ref(false)
const ctxItems = ref<SearchResult[]>([])

async function loadDatasets() {
  try {
    datasets.value = await listDatasets()
    // backend /qa requires an explicit dataset_id; preselect the first
    // dataset so an empty selection cannot fail the request.
    if (!settings.dataset_id && datasets.value.length) {
      settings.dataset_id = datasets.value[0].id
    }
  } catch (e) {
    ElMessage.error(apiError(e).message)
  }
}

function showContext(items: SearchResult[]) {
  ctxItems.value = items
  ctxVisible.value = true
}

async function send() {
  const q = input.value.trim()
  if (!q || sending.value) return
  input.value = ''
  // Build history BEFORE pushing the current question: including it would
  // make even the first turn send chat_history, triggering a pointless
  // backend query rewrite.
  const history: ChatMessage[] = settings.use_history
    ? messages.value
        .filter((m) => !m.error)
        .map((m) => ({
          role: m.role,
          content: m.content,
          // Forward thinking text so the LLM sees complete prior turns.
          ...(m.reasoning ? { reasoning_content: m.reasoning } : {}),
        }))
    : []
  messages.value.push({ role: 'user', content: q })
  // Must be reactive: streaming deltas mutate this object field by field,
  // and only proxy-trapped writes trigger re-renders. Pushing a plain
  // object would make the answer appear all at once when some other
  // reactive state (e.g. sending) happens to change.
  const assistant = reactive<UiMessage>({ role: 'assistant', content: '', streaming: true })
  messages.value.push(assistant)
  await scrollBottom()

  sending.value = true
  abort = new AbortController()
  try {
    const payload = {
      query: q,
      dataset_id: settings.dataset_id || undefined,
      top_k: settings.top_k,
      retrieval_mode: settings.retrieval_mode,
      similarity_threshold: settings.similarity_threshold,
      chat_history: history.length ? history : undefined,
    }
    let final: QAResponse
    if (settings.stream) {
      final = await askStream(payload, (delta) => {
        // First answer chunk ends the thinking phase: freeze its duration.
        if (assistant.thinkingStart !== undefined && assistant.thinkingMs === undefined) {
          assistant.thinkingMs = Date.now() - assistant.thinkingStart
        }
        assistant.content += delta
        scrollBottom()
      }, abort.signal, (r) => {
        if (assistant.thinkingStart === undefined) assistant.thinkingStart = Date.now()
        assistant.reasoning = (assistant.reasoning ?? '') + r
        scrollBottom()
      })
    } else {
      // Blocking call: axios has no AbortSignal support, so the stop
      // button is hidden in this mode; the answer arrives all at once.
      final = await ask(payload)
    }
    assistant.content = final.answer || assistant.content
    assistant.reasoning = final.reasoning || assistant.reasoning
    assistant.context = final.context
    assistant.searchQuery = final.search_query || undefined
    assistant.queryRewritten = !!final.search_query && final.search_query !== q
  } catch (e) {
    if ((e as Error).name === 'AbortError') {
      assistant.content += ' (已停止生成)'
    } else {
      assistant.error = true
      assistant.content = apiError(e).message
    }
  } finally {
    assistant.streaming = false
    sending.value = false
    abort = null
    await scrollBottom()
  }
}

// thinkingExpanded: the user's manual toggle wins; otherwise auto —
// expanded while the model is still thinking (no answer chunks yet),
// collapsed once the answer starts streaming.
function thinkingExpanded(m: UiMessage): boolean {
  return m.thinkingOpen ?? !!(m.streaming && !m.content)
}

function toggleThinking(m: UiMessage) {
  if (!m.reasoning) return // header-only "thinking" state: nothing to expand
  m.thinkingOpen = !thinkingExpanded(m)
}

function thinkingTitle(m: UiMessage): string {
  if (m.streaming && !m.content) return '思考中…'
  if (m.thinkingMs) return `已思考 ${(m.thinkingMs / 1000).toFixed(1)} 秒`
  return '思考过程'
}

function stop() {
  abort?.abort()
}

function clear() {
  messages.value = []
}

const listRef = ref<HTMLElement>()
async function scrollBottom() {
  await nextTick()
  const el = listRef.value
  if (el) el.scrollTop = el.scrollHeight
}

onMounted(loadDatasets)
</script>

<template>
  <div class="qa-layout">
    <div class="qa-main">
      <div class="qa-messages" ref="listRef">
        <el-empty
          v-if="!messages.length"
          description="基于知识库提问,回答将附带引用来源"
          style="margin-top: 80px"
        />
        <div
          v-for="(m, i) in messages"
          :key="i"
          class="msg"
          :class="m.role"
        >
          <!-- One consistent thinking panel from the moment the request is
               sent until the answer arrives: "thinking" shows in the panel
               header (loading icon), then the reasoning streams inside it. -->
          <div
            v-if="m.role === 'assistant' && (m.reasoning || (m.streaming && !m.content))"
            class="thinking"
          >
            <div class="thinking-header" @click="toggleThinking(m)">
              <el-icon v-if="m.streaming && !m.content" class="is-loading"><Loading /></el-icon>
              <el-icon v-else><MagicStick /></el-icon>
              <span>{{ thinkingTitle(m) }}</span>
              <span v-if="m.reasoning && !thinkingExpanded(m)" class="thinking-count">{{ m.reasoning.length }} 字</span>
              <el-icon v-if="m.reasoning" class="thinking-arrow" :class="{ expanded: thinkingExpanded(m) }">
                <ArrowDown />
              </el-icon>
            </div>
            <div v-if="m.reasoning" v-show="thinkingExpanded(m)" class="thinking-content">
              <span>{{ m.reasoning }}</span>
              <span v-if="m.streaming && !m.content" class="cursor">▍</span>
            </div>
          </div>
          <!-- While no answer has arrived, the panel above already shows
               progress; an empty bubble would be redundant. -->
          <div
            v-if="!(m.role === 'assistant' && !m.content)"
            class="bubble" :class="{ error: m.error }"
          >
            <!-- Render markdown only once streaming finished; mid-stream
                 partial markdown would flicker between renders. -->
            <span
              v-if="m.role === 'assistant' && !m.streaming && !m.error && m.content"
              class="markdown-body"
              v-html="renderMarkdown(m.content)"
            />
            <span v-else style="white-space: pre-wrap">{{ m.content }}</span>
            <span v-if="m.streaming" class="cursor">▍</span>
          </div>
          <div v-if="m.searchQuery || m.context?.length" class="refs">
            <el-tag
              v-if="m.context?.length"
              size="small"
              type="info"
              style="cursor: pointer"
              @click="showContext(m.context!)"
            >
              <el-icon><Document /></el-icon>
              {{ m.context.length }} 条引用
            </el-tag>
            <el-tag v-if="m.queryRewritten" size="small" type="warning">已改写</el-tag>
            <span v-if="m.searchQuery" class="search-query">检索: {{ m.searchQuery }}</span>
          </div>
        </div>
      </div>

      <div class="qa-input">
        <el-input
          v-model="input"
          type="textarea"
          :rows="2"
          resize="none"
          placeholder="输入问题,Enter 发送,Shift+Enter 换行"
          @keydown.enter.exact.prevent="send"
        />
        <div class="qa-actions">
          <div>
            <el-button v-if="sending && settings.stream" @click="stop">停止</el-button>
            <el-button v-else type="primary" :icon="Promotion" :disabled="!input.trim()" @click="send">
              发送
            </el-button>
            <el-button :icon="Delete" @click="clear">清空</el-button>
          </div>
          <div>
            <el-checkbox v-model="settings.use_history" size="small">携带对话历史</el-checkbox>
            <el-checkbox v-model="settings.stream" size="small">流式输出</el-checkbox>
          </div>
        </div>
      </div>
    </div>

    <el-aside width="280px" class="qa-settings">
      <h3>设置</h3>
      <el-form label-position="top" size="small">
        <el-form-item label="数据集">
          <el-select v-model="settings.dataset_id" clearable placeholder="全部" style="width: 100%">
            <el-option v-for="d in datasets" :key="d.id" :label="d.name" :value="d.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="检索模式">
          <el-select v-model="settings.retrieval_mode" style="width: 100%">
            <el-option label="标准(向量召回)" value="standard" />
            <el-option label="深度(扩大候选池)" value="deep" />
          </el-select>
        </el-form-item>
        <el-form-item label="Top K">
          <el-input-number v-model="settings.top_k" :min="1" :max="50" style="width: 100%" />
        </el-form-item>
        <el-form-item label="相似度阈值">
          <el-slider v-model="settings.similarity_threshold" :min="0" :max="1" :step="0.05" />
        </el-form-item>
      </el-form>
    </el-aside>

    <!-- citation drawer -->
    <el-drawer v-model="ctxVisible" title="引用来源" size="480px">
      <el-card
        v-for="(c, i) in ctxItems"
        :key="c.chunk_id"
        style="margin-bottom: 12px"
      >
        <div style="display: flex; justify-content: space-between">
          <strong>#{{ i + 1 }} {{ c.document_title }}</strong>
          <el-tag size="small">{{ c.score.toFixed(4) }}</el-tag>
        </div>
        <div v-if="c.section_title" class="text-muted">{{ c.section_title }}</div>
        <div class="ctx-content">{{ c.content }}</div>
      </el-card>
    </el-drawer>
  </div>
</template>

<style scoped>
.qa-layout {
  display: flex;
  height: 100%;
}
.qa-main {
  flex: 1;
  display: flex;
  flex-direction: column;
  min-width: 0;
}
.qa-messages {
  flex: 1;
  overflow-y: auto;
  padding: 20px 24px;
}
.msg {
  display: flex;
  flex-direction: column;
  margin-bottom: 16px;
}
.msg.user {
  align-items: flex-end;
}
.msg.assistant {
  align-items: flex-start;
}
.bubble {
  max-width: 76%;
  padding: 10px 14px;
  border-radius: 10px;
  line-height: 1.6;
  white-space: normal;
  word-break: break-word;
}
.msg.user .bubble {
  background: #409eff;
  color: #fff;
}
.msg.assistant .bubble {
  background: #fff;
  border: 1px solid #e4e7ed;
}
.bubble.error {
  background: #fef0f0;
  border-color: #fde2e2;
  color: #f56c6c;
}
.cursor {
  animation: blink 1s step-start infinite;
}
@keyframes blink {
  50% { opacity: 0; }
}
.refs {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 6px;
}

.search-query {
  font-size: 12px;
  color: #909399;
  word-break: break-all;
}

.thinking {
  max-width: 76%;
  margin-bottom: 8px;
  border: 1px solid #e4e7ed;
  border-radius: 10px;
  background: #f7f8fa;
  font-size: 12px;
  overflow: hidden;
}

.thinking-header {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 8px 12px;
  cursor: pointer;
  user-select: none;
  color: #606266;
}

.thinking-count {
  color: #c0c4cc;
}

.thinking-arrow {
  margin-left: auto;
  color: #909399;
  transition: transform 0.2s;
}

.thinking-arrow.expanded {
  transform: rotate(180deg);
}

.thinking-content {
  padding: 8px 12px 10px 32px;
  white-space: pre-wrap;
  color: #909399;
  line-height: 1.7;
  max-height: 260px;
  overflow: auto;
}
.qa-input {
  border-top: 1px solid #e4e7ed;
  background: #fff;
  padding: 12px 16px;
}
.qa-actions {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-top: 8px;
}
.qa-settings {
  background: #fff;
  border-left: 1px solid #e4e7ed;
  padding: 16px;
  width: 280px;
  overflow-y: auto;
}
.qa-settings h3 {
  margin: 0 0 12px;
}
.ctx-content {
  margin-top: 8px;
  white-space: pre-wrap;
  line-height: 1.6;
  max-height: 200px;
  overflow: auto;
  color: #606266;
}
</style>