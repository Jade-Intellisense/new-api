import { Suspense, lazy, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import './locales'

const Viewer = lazy(() =>
  import('./components/request-log-viewer').then((module) => ({
    default: module.RequestLogViewer,
  }))
)

export function RequestLogsButton() {
  const { t } = useTranslation('requestLogs')
  const [open, setOpen] = useState(false)
  const role = useAuthStore((state) => state.auth.user?.role)
  if (role !== ROLE.SUPER_ADMIN) return null
  return (
    <Dialog
      open={open}
      onOpenChange={setOpen}
      title={t('Request logs')}
      contentClassName='sm:max-w-[96vw]'
      contentHeight='84dvh'
      bodyClassName='flex h-full min-h-0 flex-col'
      trigger={<Button variant='outline'>{t('Request logs')}</Button>}
    >
      {open && (
        <Suspense fallback={<LoadingState />}>
          <Viewer />
        </Suspense>
      )}
    </Dialog>
  )
}
