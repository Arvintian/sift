// Types mirroring the sift API JSON contract (internal/model).

export interface AIModelConfig {
  api_key?: string
  api_base?: string
  temperature?: number
  max_tokens?: number
  enable_thinking?: boolean
  rewrite_thinking?: boolean
  top_p?: number
  frequency_penalty?: number
  presence_penalty?: number
  timeout?: number
  max_retries?: number
  custom_headers?: Record<string, string>
  extra_parameters?: Record<string, unknown>
}

export interface ModelCapabilities {
  vector_dimension?: number
  max_input_tokens?: number
  supports_batch?: boolean
  supports_streaming?: boolean
  supports_functions?: boolean
  context_window?: number
  max_output_tokens?: number
  cost_per_1k_tokens?: number
}

export interface AIModel {
  id: string
  name: string
  description: string
  model_type: 'chat' | 'embedding' | string
  provider: string
  model_name: string
  config: AIModelConfig
  capabilities: ModelCapabilities
  status: string
  is_default: boolean
  is_active: boolean
  created_at: string
  updated_at: string
}

export interface DatasetConfig {
  chunk_size: number
  chunk_overlap: number
  index_params?: Record<string, unknown>
}

export interface Dataset {
  id: string
  name: string
  description: string
  dense_model_id: string
  analysis_model_id?: string | null
  config: DatasetConfig
  created_at: string
  updated_at: string
}

export interface DatasetStats {
  dataset: Dataset
  total_documents: number
  pending_docs: number
  processing_docs: number
  completed_docs: number
  failed_docs: number
  total_file_size: number
}

export interface Document {
  id: string
  dataset_id: string
  title: string
  filename: string
  file_path: string
  file_hash: string
  file_size: number
  metadata: Record<string, unknown> | null
  tags: string[] | null
  status: 'pending' | 'processing' | 'completed' | 'failed' | string
  progress_msg?: string
  created_at: string
  updated_at: string
}

export interface DocumentList {
  documents: Document[]
  total: number
  page: number
  page_size: number
}

export interface Chunk {
  id: string
  document_id: string
  dataset_id: string
  section_title: string
  content: string
  seq: number
  metadata?: Record<string, unknown> | null
}

export interface ChunkList {
  chunks: Chunk[]
  total: number
}

export interface UploadResult {
  document_id: string
  status: string
  message: string
  filename: string
  title: string
  size: number
}

export interface BatchDeleteResult {
  deleted: number
  failed: { document_id: string; reason: string; code: number }[]
}

export interface ReindexResult {
  message: string
  document_id: string
}

export interface ChatMessage {
  role: 'user' | 'assistant' | 'system'
  content: string
  // Thinking text echoed back on assistant turns; forwarded to the LLM.
  reasoning_content?: string
}

export interface SearchResult {
  chunk_id: string
  document_id: string
  document_title: string
  section_title: string
  content: string
  score: number
  metadata: Record<string, unknown> | null
  tags: string[] | null
  highlights?: string[]
}

export interface SearchResponse {
  query: string
  results: SearchResult[]
  total: number
  latency_ms: number
}

export interface QAResponse {
  answer: string
  context: SearchResult[]
  // The query actually used for retrieval; differs from the question
  // when multi-turn query rewriting kicked in.
  search_query?: string
  // The model's thinking text, when it emits one.
  reasoning?: string
}

export interface CheckResult {
  valid: boolean
  error?: string
  model_info?: unknown
}

export interface UpsertResult {
  action: 'created' | 'updated'
  model: AIModel
}