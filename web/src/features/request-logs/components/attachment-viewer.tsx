import { useMutation } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { formatBytes } from '@/lib/format'

import { downloadFile, filePath, previewFile } from '../api'
import type { Attachment } from '../types'

export function AttachmentViewer(props: {
  id: string
  attachment: Attachment
}) {
  const { t } = useTranslation('requestLogs')
  const [url, setUrl] = useState('')
  const path = filePath(props.id, props.attachment.id)
  const preview = useMutation({
    mutationFn: () => previewFile(path),
    onSuccess: (blob) => setUrl(URL.createObjectURL(blob)),
    gcTime: 0,
  })
  const download = useMutation({
    mutationFn: () => downloadFile(`${path}?download=1`, props.attachment.name),
  })
  useEffect(
    () => () => {
      if (url) URL.revokeObjectURL(url)
    },
    [url]
  )
  const kind = props.attachment.content_type
  const image = kind.startsWith('image/') && kind !== 'image/svg+xml'
  const audio = kind.startsWith('audio/')
  const video = kind.startsWith('video/')
  return (
    <article className='min-w-0 space-y-3 rounded-lg border p-4'>
      <div className='flex flex-wrap items-center gap-2'>
        <span className='min-w-0 flex-1 truncate font-medium'>
          {props.attachment.name}
        </span>
        <span className='text-muted-foreground text-xs'>
          {formatBytes(props.attachment.size)}
        </span>
        {(image || audio || video) && !url && (
          <Button
            size='sm'
            variant='outline'
            disabled={preview.isPending}
            onClick={() => preview.mutate()}
          >
            {t('Preview')}
          </Button>
        )}
        <Button
          size='sm'
          variant='outline'
          disabled={download.isPending}
          onClick={() => download.mutate()}
        >
          {t('Download')}
        </Button>
      </div>
      <p className='text-muted-foreground text-xs'>
        {kind} ·{' '}
        {t(props.attachment.side === 'request' ? 'Request' : 'Response')}
      </p>
      {url && image && (
        <img
          src={url}
          alt={props.attachment.name}
          className='max-h-96 max-w-full rounded-md object-contain'
        />
      )}
      {url && audio && <audio controls src={url} className='w-full' />}
      {url && video && (
        <video controls src={url} className='max-h-96 w-full rounded-md' />
      )}
    </article>
  )
}
