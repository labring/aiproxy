// src/types/log.ts

// 价格信息
export interface LogPrice {
  cache_creation_price: number
  cache_creation_price_unit: number
  cached_price: number
  cached_price_unit: number
  image_input_price: number
  image_input_price_unit: number
  audio_input_price: number
  audio_input_price_unit: number
  video_input_price: number
  video_input_price_unit: number
  input_price: number
  input_price_unit: number
  output_price: number
  output_price_unit: number
  image_output_price: number
  image_output_price_unit: number
  audio_output_price: number
  audio_output_price_unit: number
  per_request_price: number
  thinking_mode_output_price: number
  thinking_mode_output_price_unit: number
  web_search_price: number
  web_search_price_unit: number
}

// 使用情况
export interface LogUsage {
  cache_creation_tokens: number
  cached_tokens: number
  image_input_tokens: number
  audio_input_tokens: number
  video_input_tokens: number
  input_tokens: number
  output_tokens: number
  image_output_tokens: number
  audio_output_tokens: number
  reasoning_tokens: number
  total_tokens: number
  web_search_count: number
}

// 消费金额明细
export interface LogAmount {
  input_amount?: number
  image_input_amount?: number
  audio_input_amount?: number
  video_input_amount?: number
  output_amount?: number
  image_output_amount?: number
  audio_output_amount?: number
  cached_amount?: number
  cache_creation_amount?: number
  web_search_amount?: number
  used_amount?: number
}

// 计费条件上下文
export interface LogUsageContext {
  resolution?: string
  native_resolution?: string
  quality?: string
  service_tier?: string
  input_media?: boolean
  input_video?: boolean
  output_audio?: boolean
}

// 请求详情
export interface LogRequestDetail {
  id: number
  log_id: number
  request_body: string
  request_body_truncated: boolean
  response_body: string
  response_body_truncated: boolean
}

// 日志记录
export interface LogRecord {
  channel: number
  code: number
  content: string
  created_at: string
  endpoint: string
  group: string
  id: number
  ip: string
  metadata: Record<string, string>
  mode: number
  model: string
  price: LogPrice
  request_at: string
  request_detail: LogRequestDetail
  request_id: string
  prompt_cache_key?: string
  upstream_id: string
  retry_at: string
  retry_times: number
  service_tier?: string
  token_id: number
  token_name: string
  ttfb_milliseconds: number
  usage: LogUsage
  usage_context?: LogUsageContext
  x_forwarded_for?: string
  // 兼容旧接口字段
  used_amount?: number
  // 新接口金额明细字段
  amount?: LogAmount
  user: string
}

// 日志响应数据
export interface LogResponse {
  channels: number[]
  logs: LogRecord[]
  models: string[]
  token_names: string[]
  total: number
}

// 日志过滤器
export interface LogFilters {
  model?: string
  token_name?: string
  channel?: number
  keyword?: string
  start_timestamp?: number
  end_timestamp?: number
  timezone?: string
  code_type?: 'all' | 'success' | 'error'
  page?: number
  per_page?: number
}

export type LogExportOrder =
  | 'desc'
  | 'asc'

export interface LogExportParams {
  model?: string
  token_name?: string
  channel?: number
  start_timestamp?: number
  end_timestamp?: number
  timezone?: string
  code_type?: 'all' | 'success' | 'error'
  code?: number
  request_id?: string
  upstream_id?: string
  ip?: string
  user?: string
  include_detail?: boolean
  include_channel?: boolean
  include_retry_at?: boolean
  max_entries?: number
  chunk_interval?: string
  order?: LogExportOrder
}

// 日志列表请求参数
export interface LogListParams extends LogFilters {
  group?: string
}
