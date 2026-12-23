export interface RequestLog {
  id: string
  request_id: string
  user_id: number
  username: string
  model: string
  channel_id: number
  token_id: number
  token_name: string
  method: string
  path: string
  status: number
  outcome: string
  protocol: string
  started_at: number
  duration_ms: number
  expires_at: number
  request_bytes: number
  response_bytes: number
  stored_bytes: number
  state: string
  capture_error: string
}
export interface Attachment {
  id: string
  name: string
  content_type: string
  size: number
  side: string
}
export interface RequestDetail {
  entry: RequestLog
  metadata: {
    request_headers: Record<string, string[]>
    response_headers: Record<string, string[]>
    query: string
    ip: string
    request_complete: boolean
    response_complete: boolean
    files: Attachment[]
    logical_request_ids?: string[]
  }
}
export interface Filters {
  p: number
  page_size: number
  username?: string
  user_id?: string
  model?: string
  channel_id?: string
  token_name?: string
  request_id?: string
  outcome?: string
  protocol?: string
  start_timestamp?: number
  end_timestamp?: number
}
export interface LogConfig {
  enabled: boolean
  save_request: boolean
  save_response: boolean
  save_media: boolean
  retention_days: number
  min_free_gb: number
}
export interface StorageStats {
  count: number
  stored_bytes: number
  free_bytes: number
  storage_available: boolean
  failures: number
  last_cleanup: number
  cleanup_failed: boolean
}
export interface BodyPage {
  text: string
  next_offset: number
  has_more: boolean
  content_type: string
}
