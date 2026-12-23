import { useTranslation } from 'react-i18next'

import { Markdown } from '@/components/ui/markdown'

import { conversationMessages } from '../lib/conversation'

export function ConversationViewer(props: { text: string }) {
  const { t } = useTranslation('requestLogs')
  const messages = conversationMessages(props.text)
  if (!messages.length) {
    return (
      <p className='text-muted-foreground text-sm'>
        {t('Use the raw view for this format')}
      </p>
    )
  }
  return (
    <div className='space-y-3'>
      {messages.map((message) => (
        <article key={message.id} className='min-w-0 rounded-lg border p-4'>
          <p className='text-muted-foreground mb-2 text-xs font-medium uppercase'>
            {message.role}
          </p>
          <Markdown>{message.text}</Markdown>
        </article>
      ))}
    </div>
  )
}
