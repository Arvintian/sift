import http, { request, getToken } from './client'
import type {
  AIModel, CheckResult, UpsertResult,
  Dataset, DatasetStats,
  Document, DocumentList, ChunkList, UploadResult, BatchDeleteResult, ReindexResult,
  SearchResponse, QAResponse, ChatMessage,
} from './types'

// ---------------------------------------------------------------------------
// models
// ---------------------------------------------------------------------------

export const listModels = async (params?: { model_type?: string; provider?: string; status?: string }) => {
  const res = await request<{ models: AIModel[]; total: number }>(() => http.get('/models', { params }))
  return res.models ?? []
}

export const createModel = (body: Partial<AIModel>) =>
  request(() => http.post('/models', body))

export const updateModel = (id: string, body: Record<string, unknown>) =>
  request(() => http.put(`/models/${id}`, body))

export const deleteModel = (id: string) =>
  request(() => http.delete(`/models/${id}`))

export const checkModel = (body: { model_type?: string; model_name: string; config?: Record<string, unknown> }) =>
  request<CheckResult>(() => http.post('/models/check', body))

export const upsertModel = (body: Record<string, unknown>) =>
  request<UpsertResult>(() => http.post('/models/upsert', body))

// ---------------------------------------------------------------------------
// datasets
// ---------------------------------------------------------------------------

export const listDatasets = async () => {
  const res = await request<{ datasets: Dataset[]; total: number }>(() =>
    http.get('/datasets'),
  )
  return res.datasets ?? []
}

export const getDataset = (id: string) => request(() => http.get(`/datasets/${id}`))

export const createDataset = (body: Record<string, unknown>) =>
  request(() => http.post('/datasets', body))

export const updateDataset = (id: string, body: Record<string, unknown>) =>
  request(() => http.put(`/datasets/${id}`, body))

export const deleteDataset = (id: string) => request(() => http.delete(`/datasets/${id}`))

export const datasetStats = (id: string) =>
  request<DatasetStats>(() => http.get(`/datasets/${id}/stats`))

// ---------------------------------------------------------------------------
// documents
// ---------------------------------------------------------------------------

export const listDocuments = (datasetId: string, params?: { page?: number; page_size?: number; document_ids?: string }) =>
  request<DocumentList>(() => http.get(`/datasets/${datasetId}/documents`, { params }))

export const getDocument = (datasetId: string, docId: string) =>
  request<Document>(() => http.get(`/datasets/${datasetId}/documents/${docId}`))

export function uploadDocument(datasetId: string, file: File, extra?: { title?: string; tags?: string[] }): Promise<UploadResult> {
  const form = new FormData()
  form.append('file', file)
  if (extra?.title) form.append('title', extra.title)
  if (extra?.tags?.length) form.append('tags', JSON.stringify(extra.tags))
  return request(() =>
    http.post(`/datasets/${datasetId}/documents`, form, {
      headers: { 'Content-Type': 'multipart/form-data' },
      timeout: 0,
    }),
  )
}

// getDocumentRaw fetches the original file as a blob (bypasses the JSON
// envelope); callers create an object URL to preview/download it.
export const getDocumentRaw = (datasetId: string, docId: string) =>
  http.get<Blob>(`/datasets/${datasetId}/documents/${docId}/raw`, { responseType: 'blob' })
    .then((resp) => resp.data)

export const listDocumentChunks = (datasetId: string, docId: string) =>
  request<ChunkList>(() => http.get(`/datasets/${datasetId}/documents/${docId}/chunks`))

export const updateDocument = (datasetId: string, docId: string, body: { metadata?: Record<string, unknown>; tags?: string[] }) =>
  request<Document>(() => http.patch(`/datasets/${datasetId}/documents/${docId}`, body))

export const deleteDocument = (datasetId: string, docId: string) =>
  request(() => http.delete(`/datasets/${datasetId}/documents/${docId}`))

export const batchDeleteDocuments = (datasetId: string, documentIds: string[]) =>
  request<BatchDeleteResult>(() => http.post(`/datasets/${datasetId}/documents/batch-delete`, { document_ids: documentIds }))

export const reindexDocument = (datasetId: string, docId: string) =>
  request<ReindexResult>(() => http.post(`/datasets/${datasetId}/documents/${docId}/reindex`))

// ---------------------------------------------------------------------------
// search / qa
// ---------------------------------------------------------------------------

export const search = (body: {
  query: string
  dataset_id?: string
  top_k?: number
  retrieval_mode?: string
  similarity_threshold?: number
  tags?: string[]
}) => request<SearchResponse>(() => http.post('/search', body))

export const ask = (body: {
  query: string
  dataset_id?: string
  top_k?: number
  retrieval_mode?: string
  similarity_threshold?: number
  chat_history?: ChatMessage[]
}) => request<QAResponse>(() => http.post('/qa', { ...body, stream: false }))

// askStream consumes the SSE endpoint via fetch (axios cannot stream in
// browser). Calls onDelta for each generated fragment; resolves with the
// final payload from the "done" event.
export async function askStream(
  body: {
    query: string
    dataset_id?: string
    top_k?: number
    retrieval_mode?: string
    similarity_threshold?: number
    chat_history?: ChatMessage[]
  },
  onDelta: (delta: string) => void,
  signal?: AbortSignal,
  onReasoning?: (delta: string) => void,
): Promise<QAResponse> {
  const resp = await fetch('/api/v1/qa', {
    method: 'POST',
    signal,
    headers: {
      'Content-Type': 'application/json',
      ...(getToken() ? { Authorization: `Bearer ${getToken()}` } : {}),
    },
    body: JSON.stringify({ ...body, stream: true }),
  })
  if (!resp.ok || !resp.body) {
    let msg = `HTTP ${resp.status}`
    try {
      const j = await resp.json()
      if (j.message) msg = j.message
    } catch { /* ignore */ }
    if (resp.status === 401) window.dispatchEvent(new Event('sift:unauthorized'))
    throw new Error(msg)
  }

  const reader = resp.body.getReader()
  const decoder = new TextDecoder()
  let buf = ''
  let final: QAResponse | null = null
  let streamErr: string | null = null

  while (true) {
    const { done, value } = await reader.read()
    if (done) break
    buf += decoder.decode(value, { stream: true })
    // SSE frames are separated by a blank line.
    let idx: number
    while ((idx = buf.indexOf('\n\n')) >= 0) {
      const frame = buf.slice(0, idx)
      buf = buf.slice(idx + 2)
      let event = 'message'
      let data = ''
      for (const line of frame.split('\n')) {
        if (line.startsWith('event: ')) event = line.slice(7).trim()
        else if (line.startsWith('data: ')) data = line.slice(6)
      }
      if (!data) continue
      try {
        const payload = JSON.parse(data)
        if (event === 'delta') onDelta(payload.delta ?? '')
        else if (event === 'reasoning') onReasoning?.(payload.delta ?? '')
        else if (event === 'done') final = payload as QAResponse
        else if (event === 'error') streamErr = payload.message ?? 'unknown error'
      } catch { /* malformed frame, skip */ }
    }
  }
  if (streamErr) throw new Error(streamErr)
  if (!final) throw new Error('连接中断,未收到完整回答')
  return final
}