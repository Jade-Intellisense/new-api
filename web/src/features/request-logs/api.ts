import { api, getFreshAuthHeaders } from '@/lib/api'
import { createServerError } from '@/lib/server-error-message'

import type {
  BodyPage,
  Filters,
  LogConfig,
  RequestDetail,
  RequestLog,
  StorageStats,
} from './types'

const base = '/api/request-logs'

async function read<T>(path: string, params?: object): Promise<T> {
  const response = await api.get<{ success: boolean; data: T }>(base + path, {
    params,
  })
  if (!response.data.success) throw createServerError(response.data)
  return response.data.data
}
export function getRequestLogs(filters: Filters) {
  return read<{ items: RequestLog[]; total: number }>('', filters)
}
export function getRequestDetail(id: string) {
  return read<RequestDetail>(`/${id}`)
}
export function getBody(id: string, side: string, offset: number) {
  return read<BodyPage>(`/${id}/body/${side}`, { offset })
}
export function getConfig() {
  return read<{ config: LogConfig; directory: string }>('/config')
}
export function getStats() {
  return read<StorageStats>('/stats')
}
export async function updateConfig(config: LogConfig) {
  const response = await api.put(`${base}/config`, config)
  if (!response.data.success) throw createServerError(response.data)
}
export async function deleteLog(id: string) {
  const response = await api.delete(`${base}/${id}`)
  if (!response.data.success) throw createServerError(response.data)
}
export function filePath(id: string, fileId: string) {
  return `${base}/${id}/files/${fileId}`
}
export async function previewFile(path: string): Promise<Blob> {
  const response = await api.get<Blob>(path, { responseType: 'blob' })
  return response.data
}

// File System Access supports streaming large authenticated downloads. Other
// browsers use a Blob because native links cannot send the dashboard JWT.
export async function downloadFile(path: string, name: string): Promise<void> {
  const picker = (
    window as Window & {
      showSaveFilePicker?: (options: { suggestedName: string }) => Promise<{
        createWritable: () => Promise<WritableStream<Uint8Array>>
      }>
    }
  ).showSaveFilePicker
  if (picker) {
    let handle: Awaited<ReturnType<NonNullable<typeof picker>>>
    try {
      handle = await picker.call(window, { suggestedName: name })
    } catch (error) {
      if (error instanceof DOMException && error.name === 'AbortError') return
      throw error
    }
    const response = await fetch(path, {
      headers: await getFreshAuthHeaders(),
      cache: 'no-store',
      credentials: 'same-origin',
    })
    if (!response.ok || !response.body) throw new Error(response.statusText)
    await response.body.pipeTo(await handle.createWritable())
    return
  }
  const blob = await previewFile(path)
  const url = URL.createObjectURL(blob)
  try {
    const link = document.createElement('a')
    link.href = url
    link.download = name
    link.click()
  } finally {
    // A later task lets the browser start consuming the download URL.
    setTimeout(() => URL.revokeObjectURL(url), 1000)
  }
}
export function bodyDownloadPath(id: string, side: string) {
  return `${base}/${id}/body/${side}?download=1`
}
