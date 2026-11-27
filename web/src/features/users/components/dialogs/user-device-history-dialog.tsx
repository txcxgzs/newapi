/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { formatTimestamp } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import { getUserDeviceHistory } from '../../api'
import type { UserDeviceSnapshot } from '../../types'

function formatRaw(raw?: string): string {
  if (!raw) return ''
  try {
    return JSON.stringify(JSON.parse(raw), null, 2)
  } catch {
    return raw
  }
}

export function UserDeviceHistoryDialog({
  open,
  onOpenChange,
  userId,
  username,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  userId: number
  username: string
}) {
  const { t } = useTranslation()
  const [loading, setLoading] = useState(false)
  const [items, setItems] = useState<UserDeviceSnapshot[]>([])
  const [expandedId, setExpandedId] = useState<number | null>(null)

  useEffect(() => {
    if (!open || userId <= 0) return
    let cancelled = false
    setLoading(true)
    setExpandedId(null)
    const load = async () => {
      try {
        const res = await getUserDeviceHistory(userId, 50)
        if (!cancelled && res.success) {
          setItems(res.data ?? [])
        }
      } catch (err) {
        if (!cancelled) handleServerError(err)
      } finally {
        if (!cancelled) setLoading(false)
      }
    }
    void load()
    return () => {
      cancelled = true
    }
  }, [open, userId])

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={t('IP & Device Fingerprint History — {{username}}', { username })}
      description={t(
        'Cloudflare-unwrapped real client IPs and full browser/hardware fingerprints recorded for this account.'
      )}
      contentClassName='max-w-4xl'
    >
      <div className='max-h-[65vh] overflow-y-auto pr-2'>
        {loading && (
          <div className='text-muted-foreground p-4 text-center text-xs'>
            {t('Loading device history...')}
          </div>
        )}
        {!loading && items.length === 0 && (
          <div className='text-muted-foreground rounded-md border border-dashed p-6 text-center text-xs'>
            {t('No IP or device fingerprint snapshots recorded for this user yet.')}
          </div>
        )}
        <div className='space-y-2'>
          {items.map((snap) => (
            <div
              key={snap.id}
              className='space-y-1.5 rounded-lg border p-3 text-xs'
            >
              <div className='flex flex-wrap items-center justify-between gap-2'>
                <div className='flex flex-wrap items-center gap-1.5'>
                  <Badge variant='secondary'>{snap.action}</Badge>
                  <span className='font-mono font-medium'>
                    {snap.client_ip || '—'}
                  </span>
                  {snap.cf_ipcountry && (
                    <Badge variant='outline' className='text-[10px]'>
                      CF:{snap.cf_ipcountry}
                    </Badge>
                  )}
                  {snap.is_webdriver && (
                    <Badge variant='destructive' className='text-[10px]'>
                      WebDriver
                    </Badge>
                  )}
                </div>
                <div className='flex items-center gap-2'>
                  <span className='text-muted-foreground'>
                    {formatTimestamp(snap.created_at)}
                  </span>
                  <Button
                    type='button'
                    size='sm'
                    variant='ghost'
                    className='h-6 px-2 text-xs'
                    onClick={() =>
                      setExpandedId((cur) => (cur === snap.id ? null : snap.id))
                    }
                  >
                    {expandedId === snap.id
                      ? t('Hide JSON')
                      : t('Raw Details')}
                  </Button>
                </div>
              </div>

              <div className='text-muted-foreground grid grid-cols-1 gap-1 sm:grid-cols-2'>
                <div className='font-mono break-all'>
                  FP: {snap.fingerprint_hash || '—'} | HW:{' '}
                  {snap.hardware_hash || '—'}
                </div>
                <div className='font-mono break-all'>
                  Canvas: {snap.canvas_hash || '—'} | Audio:{' '}
                  {snap.audio_hash || '—'}
                </div>
                <div>
                  GPU: {snap.webgl_renderer || '—'} ({snap.webgl_vendor || '—'})
                </div>
                <div>
                  {t('Screen/CPU')}: {snap.screen_resolution || '—'} ·{' '}
                  {snap.hardware_concurrency || 0}c /{' '}
                  {snap.device_memory || '0'}GB · {snap.timezone || '—'}
                </div>
              </div>

              {expandedId === snap.id && (
                <pre className='bg-muted/40 max-h-60 overflow-auto rounded border p-2 font-mono text-[11px] whitespace-pre-wrap'>
                  {formatRaw(snap.raw_details_json)}
                </pre>
              )}
            </div>
          ))}
        </div>
      </div>
    </Dialog>
  )
}
