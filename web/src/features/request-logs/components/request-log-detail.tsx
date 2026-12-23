import { useMutation, useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { CopyButton } from '@/components/copy-button'
import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import dayjs from '@/lib/dayjs'
import { formatBytes } from '@/lib/format'

import { deleteLog, getRequestDetail } from '../api'
import type { RequestLog } from '../types'
import { AttachmentViewer } from './attachment-viewer'
import { BodyViewer } from './body-viewer'

export function RequestLogDetail(props: {
  entry: RequestLog
  onClose: () => void
  onDeleted: () => void
}) {
  const { t } = useTranslation('requestLogs')
  const [confirm, setConfirm] = useState(false)
  const query = useQuery({
    queryKey: ['request-log-detail', props.entry.id],
    queryFn: () => getRequestDetail(props.entry.id),
    gcTime: 0,
    retry: false,
    meta: { errorToast: false },
  })
  const remove = useMutation({
    mutationFn: () => deleteLog(props.entry.id),
    onSuccess: () => {
      props.onDeleted()
      props.onClose()
    },
  })
  const metadata = query.data?.metadata
  return (
    <>
      <Dialog
        open
        onOpenChange={(open) => {
          if (!open) props.onClose()
        }}
        title={t('Request details')}
        description={props.entry.request_id}
        contentClassName='sm:max-w-6xl'
        contentHeight='76dvh'
      >
        {query.isPending && <LoadingState />}
        {query.isError && (
          <ErrorState
            title={t('Content unavailable')}
            onRetry={() => void query.refetch()}
          />
        )}
        {metadata && (
          <Tabs defaultValue='overview' className='min-w-0'>
            <TabsList className='mb-4 h-auto max-w-full flex-wrap justify-start'>
              <TabsTrigger value='overview'>{t('Overview')}</TabsTrigger>
              <TabsTrigger value='conversation'>
                {t('Conversation')}
              </TabsTrigger>
              <TabsTrigger value='request'>{t('Request')}</TabsTrigger>
              <TabsTrigger value='response'>{t('Response')}</TabsTrigger>
              <TabsTrigger value='attachments'>{t('Attachments')}</TabsTrigger>
            </TabsList>
            <TabsContent value='overview' className='space-y-4'>
              {props.entry.state !== 'ready' && (
                <p role='status' className='text-destructive'>
                  {t('Capture incomplete')}
                </p>
              )}
              <dl className='grid grid-cols-1 gap-3 text-sm sm:grid-cols-2'>
                {[
                  [
                    t('User'),
                    `${props.entry.username || t('Unknown user')} (#${props.entry.user_id})`,
                  ],
                  [t('Model'), props.entry.model],
                  [t('Channel ID'), props.entry.channel_id],
                  [t('Token name'), props.entry.token_name],
                  [t('Endpoint'), `${props.entry.method} ${props.entry.path}`],
                  [
                    t('Status'),
                    `${props.entry.status} · ${props.entry.outcome}`,
                  ],
                  [
                    t('Time'),
                    dayjs
                      .unix(props.entry.started_at)
                      .format('YYYY-MM-DD HH:mm:ss'),
                  ],
                  [
                    t('Expires'),
                    dayjs
                      .unix(props.entry.expires_at)
                      .format('YYYY-MM-DD HH:mm:ss'),
                  ],
                  [t('Duration'), `${props.entry.duration_ms} ms`],
                  [
                    t('Size'),
                    `${formatBytes(props.entry.request_bytes)} / ${formatBytes(props.entry.response_bytes)}`,
                  ],
                  [t('IP address'), metadata.ip],
                  [
                    t('Capture state'),
                    props.entry.capture_error || props.entry.state,
                  ],
                ].map(([label, value]) => (
                  <div key={String(label)} className='min-w-0'>
                    <dt className='text-muted-foreground text-xs'>{label}</dt>
                    <dd className='mt-1 break-all'>{value || '—'}</dd>
                  </div>
                ))}
              </dl>
              <div className='flex items-center gap-2 text-xs'>
                <span>{props.entry.request_id}</span>
                <CopyButton value={props.entry.request_id} />
              </div>
              {!!metadata.logical_request_ids?.length && (
                <pre className='overflow-auto text-xs'>
                  {metadata.logical_request_ids.join('\n')}
                </pre>
              )}
              <pre className='bg-muted max-h-72 overflow-auto rounded-md p-3 text-xs break-all whitespace-pre-wrap'>
                {JSON.stringify(
                  {
                    query: metadata.query,
                    request_headers: metadata.request_headers,
                    response_headers: metadata.response_headers,
                    request_complete: metadata.request_complete,
                    response_complete: metadata.response_complete,
                  },
                  null,
                  2
                )}
              </pre>
              <Button
                variant='destructive'
                size='sm'
                onClick={() => setConfirm(true)}
              >
                {t('Delete record')}
              </Button>
            </TabsContent>
            <TabsContent value='conversation' className='space-y-6'>
              <h3 className='font-medium'>{t('Request')}</h3>
              <BodyViewer id={props.entry.id} side='request' conversation />
              <h3 className='font-medium'>{t('Response')}</h3>
              <BodyViewer id={props.entry.id} side='response' conversation />
            </TabsContent>
            <TabsContent value='request'>
              <BodyViewer id={props.entry.id} side='request' />
            </TabsContent>
            <TabsContent value='response'>
              <BodyViewer id={props.entry.id} side='response' />
            </TabsContent>
            <TabsContent value='attachments' className='space-y-3'>
              {metadata.files?.length ? (
                metadata.files.map((attachment) => (
                  <AttachmentViewer
                    key={attachment.id}
                    id={props.entry.id}
                    attachment={attachment}
                  />
                ))
              ) : (
                <p className='text-muted-foreground'>{t('No attachments')}</p>
              )}
            </TabsContent>
          </Tabs>
        )}
      </Dialog>
      <ConfirmDialog
        open={confirm}
        onOpenChange={setConfirm}
        title={t('Delete record')}
        desc={t('Delete this record and all its files permanently?')}
        destructive
        isLoading={remove.isPending}
        handleConfirm={() => remove.mutate()}
      />
    </>
  )
}
