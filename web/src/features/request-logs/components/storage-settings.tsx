import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { Controller, useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import z from 'zod'

import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { toIntlLocale } from '@/i18n/languages'
import dayjs from '@/lib/dayjs'
import { formatBytes, formatNumber } from '@/lib/format'

import { getConfig, getStats, updateConfig } from '../api'

const schema = z.object({
  enabled: z.boolean(),
  save_request: z.boolean(),
  save_response: z.boolean(),
  save_media: z.boolean(),
  retention_days: z.number().int().min(1).max(3650),
  min_free_gb: z.number().int().min(0).max(1048576),
})

export function StorageSettings() {
  const { t, i18n } = useTranslation('requestLogs')
  const [open, setOpen] = useState(false)
  const client = useQueryClient()
  const query = useQuery({
    queryKey: ['request-log-config'],
    queryFn: getConfig,
    enabled: open,
  })
  const stats = useQuery({
    queryKey: ['request-log-stats'],
    queryFn: getStats,
    enabled: open,
  })
  const form = useForm<z.infer<typeof schema>>({
    resolver: zodResolver(schema),
  })
  useEffect(() => {
    if (query.data && open) form.reset(query.data.config)
  }, [query.data, open, form])
  const mutation = useMutation({
    mutationFn: updateConfig,
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey: ['request-log-config'] })
      setOpen(false)
    },
  })
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  return (
    <Dialog
      open={open}
      onOpenChange={setOpen}
      title={t('Storage settings')}
      trigger={<Button variant='outline'>{t('Storage settings')}</Button>}
    >
      {query.isPending && <LoadingState />}
      {query.isError && <ErrorState onRetry={() => void query.refetch()} />}
      {query.data && (
        <form
          onSubmit={form.handleSubmit((values) => mutation.mutate(values))}
          className='space-y-4'
        >
          <p className='text-muted-foreground text-sm'>
            {t(
              'Captures contain private conversations and original media. Only super administrators can access them.'
            )}
          </p>
          {(
            ['enabled', 'save_request', 'save_response', 'save_media'] as const
          ).map((name, index) => (
            <div key={name} className='flex items-center justify-between gap-4'>
              <Label htmlFor={`requestlog-${name}`}>
                {t(
                  [
                    'Enable request logging',
                    'Save requests',
                    'Save responses',
                    'Extract media attachments',
                  ][index]
                )}
              </Label>
              <Controller
                control={form.control}
                name={name}
                render={({ field }) => (
                  <Switch
                    id={`requestlog-${name}`}
                    checked={field.value ?? false}
                    onCheckedChange={field.onChange}
                  />
                )}
              />
            </div>
          ))}
          <div className='grid gap-4 sm:grid-cols-2'>
            <div className='space-y-2'>
              <Label htmlFor='requestlog-retention'>
                {t('Retention days')}
              </Label>
              <Input
                id='requestlog-retention'
                type='number'
                min={1}
                max={3650}
                {...form.register('retention_days', { valueAsNumber: true })}
              />
              {form.formState.errors.retention_days && (
                <p role='alert' className='text-destructive text-xs'>
                  {t('Enter a valid value')}
                </p>
              )}
            </div>
            <div className='space-y-2'>
              <Label htmlFor='requestlog-reserve'>
                {t('Minimum free space (GB)')}
              </Label>
              <Input
                id='requestlog-reserve'
                type='number'
                min={0}
                max={1048576}
                {...form.register('min_free_gb', { valueAsNumber: true })}
              />
              {form.formState.errors.min_free_gb && (
                <p role='alert' className='text-destructive text-xs'>
                  {t('Enter a valid value')}
                </p>
              )}
            </div>
          </div>
          <p className='text-muted-foreground text-xs break-all'>
            {query.data.directory}
          </p>
          <p className='text-muted-foreground text-xs'>
            {t(
              'The retention setting applies to new requests. Expired records are removed hourly.'
            )}
          </p>
          {stats.data && (
            <div className='bg-muted space-y-1 rounded-md p-3 text-xs'>
              <p>
                {t('Records')} · {formatNumber(stats.data.count, locale)}
              </p>
              <p>
                {t('Stored')} · {formatBytes(stats.data.stored_bytes)}
              </p>
              <p>
                {t('Free disk space')} · {formatBytes(stats.data.free_bytes)}
              </p>
              <p>
                {t('Capture failures')} ·{' '}
                {formatNumber(stats.data.failures, locale)}
              </p>
              <p>
                {t('Last cleanup')} ·{' '}
                {stats.data.last_cleanup
                  ? dayjs
                      .unix(stats.data.last_cleanup)
                      .format('YYYY-MM-DD HH:mm:ss')
                  : '—'}
              </p>
              {(!stats.data.storage_available || stats.data.cleanup_failed) && (
                <p role='alert' className='text-destructive'>
                  {t('Storage needs attention')}
                </p>
              )}
            </div>
          )}
          {stats.isError && (
            <p role='alert' className='text-destructive text-xs'>
              {t('Storage needs attention')}
            </p>
          )}
          <Button type='submit' disabled={mutation.isPending}>
            {t('Save')}
          </Button>
        </form>
      )}
    </Dialog>
  )
}
