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
import { Check, Copy, RefreshCw } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'

import { getLogPayloadCapture } from '../../api'
import type { UsageLog } from '../../data/schema'
import type { LogPayloadCaptureData } from '../../types'

function formatCompactBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB']
  let val = bytes
  let idx = 0
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024
    idx++
  }
  return `${val >= 10 || idx === 0 ? val.toFixed(0) : val.toFixed(1)} ${units[idx]}`
}

function tryFormatBody(raw: string | undefined, pretty: boolean): string {
  if (!raw) return ''
  if (!pretty) return raw
  try {
    return JSON.stringify(JSON.parse(raw), null, 2)
  } catch {
    return raw
  }
}

export function R2CaptureViewer({
  log,
  isAdmin,
}: {
  log: UsageLog
  isAdmin: boolean
}) {
  const { t } = useTranslation()
  const { copiedText, copyToClipboard } = useCopyToClipboard({ notify: false })
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [data, setData] = useState<LogPayloadCaptureData | null>(null)
  const [pretty, setPretty] = useState(true)
  const [activeTab, setActiveTab] = useState('response')

  const loadCapture = useCallback(async () => {
    if (!isAdmin || (!log.request_id && !log.id)) return
    setLoading(true)
    setError(null)
    try {
      const res = await getLogPayloadCapture(
        log.request_id ? { request_id: log.request_id } : { log_id: log.id }
      )
      if (!res.success) {
        setError(res.message || t('Failed to load R2 payload'))
        setData(null)
      } else {
        setData(res.data ?? { found: false })
      }
    } catch (err) {
      setError(
        err instanceof Error ? err.message : t('Failed to load R2 payload')
      )
      setData(null)
    } finally {
      setLoading(false)
    }
  }, [isAdmin, log.id, log.request_id, t])

  useEffect(() => {
    setData(null)
    setError(null)
    if (isAdmin && (log.request_id || log.id)) {
      void loadCapture()
    }
  }, [isAdmin, log.id, log.request_id, loadCapture])

  if (!isAdmin || (!log.request_id && !log.id)) {
    return null
  }

  const archive = data?.archive
  const meta = data?.meta
  const reqDisplay = tryFormatBody(archive?.request_body, pretty)
  const respDisplay = tryFormatBody(archive?.response_body, pretty)
  const activeBody = activeTab === 'request' ? reqDisplay : respDisplay

  const savingsPercent =
    meta && meta.raw_bytes > 0
      ? Math.max(0, Math.round((1 - meta.compressed_bytes / meta.raw_bytes) * 100))
      : 0

  return (
    <div className='space-y-2'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='flex flex-wrap items-center gap-2'>
          <Label className='text-xs font-semibold'>
            {t('Captured Request & Response (R2)')}
          </Label>
          {meta && (
            <Badge variant='secondary' className='text-[10px]'>
              {formatCompactBytes(meta.raw_bytes)} -&gt;{' '}
              {formatCompactBytes(meta.compressed_bytes)} (Zstd -{savingsPercent}
              %)
            </Badge>
          )}
          {archive?.is_stream && (
            <Badge variant='outline' className='text-[10px]'>
              {t('SSE Compacted')}
            </Badge>
          )}
          {archive?.truncated && (
            <Badge variant='outline' className='text-[10px]'>
              {t('Truncated')}
            </Badge>
          )}
        </div>
        <div className='flex items-center gap-1.5'>
          {archive && (
            <Button
              type='button'
              variant='ghost'
              size='sm'
              className='h-6 px-2 text-xs'
              onClick={() => setPretty((v) => !v)}
            >
              {pretty ? t('Raw') : t('Format JSON')}
            </Button>
          )}
          <Button
            type='button'
            variant='ghost'
            size='sm'
            className='h-6 px-2 text-xs'
            disabled={loading}
            onClick={() => void loadCapture()}
          >
            <RefreshCw
              className={`mr-1 size-3 ${loading ? 'animate-spin' : ''}`}
            />
            {t('Reload')}
          </Button>
        </div>
      </div>

      {loading && !data && (
        <div className='text-muted-foreground rounded-md border p-3 text-xs'>
          {t('Loading archived payload from R2...')}
        </div>
      )}

      {error && (
        <div className='border-destructive/40 text-destructive rounded-md border p-3 text-xs'>
          {error}
        </div>
      )}

      {!loading && !error && data && !data.found && (
        <div className='text-muted-foreground rounded-md border border-dashed p-3 text-xs'>
          {t(
            'No R2 payload archive found for this log (capture disabled, skipped by filter, or already evicted by budget).'
          )}
        </div>
      )}

      {archive && (
        <Tabs value={activeTab} onValueChange={setActiveTab} className='w-full'>
          <div className='flex items-center justify-between gap-2'>
            <TabsList>
              <TabsTrigger value='response'>{t('Response')}</TabsTrigger>
              <TabsTrigger value='request'>{t('Request')}</TabsTrigger>
            </TabsList>
            {activeBody && (
              <Button
                type='button'
                variant='ghost'
                size='sm'
                className='h-7 gap-1 px-2 text-xs'
                onClick={() => copyToClipboard(activeBody)}
                aria-label={t('Copy to clipboard')}
              >
                {copiedText === activeBody ? (
                  <Check className='size-3 text-green-600' />
                ) : (
                  <Copy className='size-3' />
                )}
                {t('Copy')}
              </Button>
            )}
          </div>
          <TabsContent value='response' className='mt-2'>
            <pre className='bg-muted/30 max-h-72 overflow-auto rounded-md border p-2.5 font-mono text-xs leading-relaxed break-all whitespace-pre-wrap'>
              {respDisplay || t('(empty response body)')}
            </pre>
          </TabsContent>
          <TabsContent value='request' className='mt-2'>
            <pre className='bg-muted/30 max-h-72 overflow-auto rounded-md border p-2.5 font-mono text-xs leading-relaxed break-all whitespace-pre-wrap'>
              {reqDisplay || t('(empty request body)')}
            </pre>
          </TabsContent>
        </Tabs>
      )}
    </div>
  )
}
