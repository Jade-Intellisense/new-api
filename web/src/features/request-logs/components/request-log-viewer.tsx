import { useQuery } from '@tanstack/react-query'
import type { ColumnDef } from '@tanstack/react-table'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { DataTablePage, useDataTable } from '@/components/data-table'
import { ErrorState } from '@/components/error-state'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { toIntlLocale } from '@/i18n/languages'
import dayjs from '@/lib/dayjs'
import { formatBytes, formatNumber } from '@/lib/format'

import { getRequestLogs } from '../api'
import type { Filters, RequestLog } from '../types'
import { RequestLogDetail } from './request-log-detail'
import { StorageSettings } from './storage-settings'

const empty: RequestLog[] = []
export function RequestLogViewer() {
  const { t, i18n } = useTranslation('requestLogs')
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [filters, setFilters] = useState<Filters>({ p: 1, page_size: 20 })
  const [draft, setDraft] = useState<Partial<Filters>>({})
  const [start, setStart] = useState('')
  const [end, setEnd] = useState('')
  const [selected, setSelected] = useState<RequestLog | null>(null)
  const query = useQuery({
    queryKey: ['request-logs', filters],
    queryFn: () => getRequestLogs(filters),
    gcTime: 0,
    meta: { errorToast: false },
  })
  const columns: ColumnDef<RequestLog>[] = [
    {
      accessorKey: 'started_at',
      header: t('Time'),
      cell: ({ row }) => (
        <span className='whitespace-nowrap'>
          {dayjs.unix(row.original.started_at).format('MM-DD HH:mm:ss')}
        </span>
      ),
    },
    {
      accessorKey: 'username',
      header: t('User'),
      cell: ({ row }) => (
        <Button
          variant='link'
          size='sm'
          onClick={() => {
            const patch = {
              user_id: String(row.original.user_id),
              username: '',
            }
            setDraft((previous) => ({ ...previous, ...patch }))
            setFilters((previous) => ({ ...previous, ...patch, p: 1 }))
          }}
        >
          {row.original.username || t('Unknown user')}
        </Button>
      ),
    },
    { accessorKey: 'model', header: t('Model') },
    {
      accessorKey: 'status',
      header: t('Status'),
      cell: ({ row }) => (
        <span>
          {row.original.status} · {t(row.original.outcome)}
        </span>
      ),
    },
    { accessorKey: 'protocol', header: t('Protocol') },
    {
      accessorKey: 'duration_ms',
      header: t('Duration'),
      cell: ({ row }) => `${formatNumber(row.original.duration_ms, locale)} ms`,
    },
    {
      accessorKey: 'stored_bytes',
      header: t('Stored'),
      cell: ({ row }) => formatBytes(row.original.stored_bytes, locale),
    },
    {
      accessorKey: 'state',
      header: t('Capture state'),
      cell: ({ row }) => t(row.original.state),
    },
    {
      id: 'actions',
      header: t('Details'),
      cell: ({ row }) => (
        <Button
          size='sm'
          variant='outline'
          disabled={row.original.state === 'processing'}
          onClick={() => setSelected(row.original)}
        >
          {t('Details')}
        </Button>
      ),
    },
  ]
  const { table } = useDataTable({
    columns,
    data: query.data?.items ?? empty,
    totalCount: query.data?.total ?? 0,
    getRowId: (entry) => entry.id,
    pagination: { pageIndex: filters.p - 1, pageSize: filters.page_size },
    onPaginationChange: (updater) =>
      setFilters((previous) => {
        const old = { pageIndex: previous.p - 1, pageSize: previous.page_size }
        const next = typeof updater === 'function' ? updater(old) : updater
        return {
          ...previous,
          p: next.pageSize === old.pageSize ? next.pageIndex + 1 : 1,
          page_size: next.pageSize,
        }
      }),
    enableRowSelection: false,
    enableSorting: false,
    manualFiltering: true,
    manualPagination: true,
  })
  const invalidRange = !!start && !!end && dayjs(start).isAfter(dayjs(end))
  return (
    <div className='flex h-full min-h-0 flex-col gap-3'>
      <form
        className='flex shrink-0 flex-wrap items-end gap-2'
        onSubmit={(event) => {
          event.preventDefault()
          if (!invalidRange) {
            setFilters({
              ...draft,
              p: 1,
              page_size: filters.page_size,
              start_timestamp: start ? dayjs(start).unix() : undefined,
              end_timestamp: end ? dayjs(end).unix() : undefined,
            })
          }
        }}
      >
        {(
          [
            ['username', 'Username'],
            ['user_id', 'User ID'],
            ['model', 'Model'],
            ['channel_id', 'Channel ID'],
            ['token_name', 'Token name'],
            ['request_id', 'Request ID'],
          ] as const
        ).map(([key, label]) => (
          <Input
            key={key}
            className='w-36'
            aria-label={t(label)}
            placeholder={t(label)}
            type={
              key.endsWith('_id') && key !== 'request_id' ? 'number' : 'text'
            }
            min={0}
            value={draft[key] ?? ''}
            onChange={(event) =>
              setDraft((previous) => ({
                ...previous,
                [key]: event.target.value,
              }))
            }
          />
        ))}
        <NativeSelect
          aria-label={t('Status')}
          value={draft.outcome ?? ''}
          onChange={(event) =>
            setDraft((previous) => ({
              ...previous,
              outcome: event.target.value,
            }))
          }
        >
          <NativeSelectOption value=''>{t('All statuses')}</NativeSelectOption>
          {['success', 'failed', 'interrupted'].map((value) => (
            <NativeSelectOption key={value} value={value}>
              {t(value)}
            </NativeSelectOption>
          ))}
        </NativeSelect>
        <NativeSelect
          aria-label={t('Protocol')}
          value={draft.protocol ?? ''}
          onChange={(event) =>
            setDraft((previous) => ({
              ...previous,
              protocol: event.target.value,
            }))
          }
        >
          <NativeSelectOption value=''>{t('All protocols')}</NativeSelectOption>
          {['http', 'sse', 'websocket'].map((value) => (
            <NativeSelectOption key={value} value={value}>
              {value.toUpperCase()}
            </NativeSelectOption>
          ))}
        </NativeSelect>
        <label className='text-muted-foreground text-xs'>
          {t('Start time')}
          <Input
            type='datetime-local'
            value={start}
            onChange={(event) => setStart(event.target.value)}
          />
        </label>
        <label className='text-muted-foreground text-xs'>
          {t('End time')}
          <Input
            type='datetime-local'
            value={end}
            onChange={(event) => setEnd(event.target.value)}
          />
        </label>
        <Button type='submit' disabled={invalidRange}>
          {t('Search')}
        </Button>
        <Button
          variant='outline'
          type='button'
          onClick={() => {
            setDraft({})
            setStart('')
            setEnd('')
            setFilters({ p: 1, page_size: filters.page_size })
          }}
        >
          {t('Reset')}
        </Button>
        <Button
          variant='outline'
          type='button'
          disabled={query.isFetching}
          onClick={() => void query.refetch()}
        >
          {t('Refresh')}
        </Button>
        <StorageSettings />
      </form>
      {invalidRange && (
        <p role='alert' className='text-destructive text-sm'>
          {t('End time must be after start time')}
        </p>
      )}
      {query.isError ? (
        <ErrorState
          title={t('Failed to load request logs')}
          onRetry={() => void query.refetch()}
        />
      ) : (
        <DataTablePage
          table={table}
          columns={columns}
          isLoading={query.isPending}
          isFetching={query.isFetching}
          emptyTitle={t('No records')}
          className='h-auto min-h-0 flex-1'
          paginationInFooter={false}
          toolbarProps={null}
          hideMobile
        />
      )}
      {selected && (
        <RequestLogDetail
          entry={selected}
          onClose={() => setSelected(null)}
          onDeleted={() => void query.refetch()}
        />
      )}
    </div>
  )
}
