import { useInfiniteQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { handleServerError } from '@/lib/handle-server-error'

import { bodyDownloadPath, downloadFile, getBody } from '../api'
import { ConversationViewer } from './conversation-viewer'

export function BodyViewer(props: {
  id: string
  side: 'request' | 'response'
  conversation?: boolean
}) {
  const { t } = useTranslation('requestLogs')
  const query = useInfiniteQuery({
    queryKey: ['request-log-body', props.id, props.side],
    queryFn: ({ pageParam }) => getBody(props.id, props.side, pageParam),
    initialPageParam: 0,
    getNextPageParam: (last) => (last.has_more ? last.next_offset : undefined),
    gcTime: 0,
    retry: false,
    meta: { errorToast: false },
  })
  if (query.isPending) return <LoadingState />
  if (query.isError) {
    return (
      <ErrorState
        title={t('Content unavailable')}
        description={t('The content may be disabled, expired or incomplete')}
        onRetry={() => void query.refetch()}
      />
    )
  }
  const text = query.data.pages.map((page) => page.text).join('')
  let formatted = text
  try {
    formatted = JSON.stringify(JSON.parse(text), null, 2)
  } catch {
    // Partial JSON, SSE and WebSocket logs retain their original text view.
  }
  return (
    <div className='space-y-3'>
      <div className='flex flex-wrap items-center gap-2'>
        <CopyButton value={formatted} />
        <Button
          variant='outline'
          size='sm'
          onClick={() =>
            void downloadFile(
              bodyDownloadPath(props.id, props.side),
              `${props.id}-${props.side}.txt`
            ).catch(handleServerError)
          }
        >
          {t('Download full content')}
        </Button>
        {query.hasNextPage && (
          <Button
            variant='outline'
            size='sm'
            disabled={query.isFetchingNextPage}
            onClick={() => void query.fetchNextPage()}
          >
            {t('Load more')}
          </Button>
        )}
        {query.hasNextPage && (
          <span className='text-muted-foreground text-xs'>
            {t('Showing part of the content')}
          </span>
        )}
      </div>
      {props.conversation ? (
        <ConversationViewer text={text} />
      ) : (
        <pre className='bg-muted max-h-[60dvh] overflow-auto rounded-md p-4 font-mono text-xs break-all whitespace-pre-wrap'>
          {formatted || t('Empty content')}
        </pre>
      )}
    </div>
  )
}
