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
import { zodResolver } from '@hookform/resolvers/zod'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import * as z from 'zod'

import { StatusBadge } from '@/components/status-badge'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Progress } from '@/components/ui/progress'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Separator } from '@/components/ui/separator'
import { Switch } from '@/components/ui/switch'
import { handleServerError } from '@/lib/handle-server-error'

import {
  getR2CaptureStats,
  pruneR2CaptureStorage,
  testR2CaptureConnection,
} from '../api'
import {
  SettingsForm,
  SettingsFormGrid,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useUpdateOption } from '../hooks/use-update-option'
import type { R2CaptureStats } from '../types'
import { safeNumberFieldProps } from '../utils/numeric-field'

const r2CaptureSchema = z.object({
  r2_capture: z.object({
    enabled: z.boolean(),
    endpoint: z.string(),
    bucket: z.string(),
    region: z.string(),
    access_key_id: z.string(),
    secret_access_key: z.string(),
    path_prefix: z.string(),
    capture_mode: z.enum(['all', 'errors_only', 'targeted']),
    target_user_ids: z.string(),
    target_token_ids: z.string(),
    target_channel_ids: z.string(),
    max_body_kb: z.coerce.number().int().min(4).max(4096),
    max_storage_mb: z.coerce.number().int().min(10).max(10485760),
    strip_media: z.boolean(),
    compact_sse: z.boolean(),
  }),
})

type R2CaptureFormInput = z.input<typeof r2CaptureSchema>
type R2CaptureFormValues = z.output<typeof r2CaptureSchema>

export type R2CaptureDefaultValues = {
  'r2_capture.enabled': boolean
  'r2_capture.endpoint': string
  'r2_capture.bucket': string
  'r2_capture.region': string
  'r2_capture.access_key_id': string
  'r2_capture.secret_access_key': string
  'r2_capture.secret_configured'?: boolean
  'r2_capture.path_prefix': string
  'r2_capture.capture_mode': string
  'r2_capture.target_user_ids': string
  'r2_capture.target_token_ids': string
  'r2_capture.target_channel_ids': string
  'r2_capture.max_body_kb': number
  'r2_capture.max_storage_mb': number
  'r2_capture.strip_media': boolean
  'r2_capture.compact_sse': boolean
}

type PersistedR2CaptureValues = {
  'r2_capture.enabled': boolean
  'r2_capture.endpoint': string
  'r2_capture.bucket': string
  'r2_capture.region': string
  'r2_capture.access_key_id': string
  'r2_capture.secret_access_key': string
  'r2_capture.path_prefix': string
  'r2_capture.capture_mode': 'all' | 'errors_only' | 'targeted'
  'r2_capture.target_user_ids': string
  'r2_capture.target_token_ids': string
  'r2_capture.target_channel_ids': string
  'r2_capture.max_body_kb': number
  'r2_capture.max_storage_mb': number
  'r2_capture.strip_media': boolean
  'r2_capture.compact_sse': boolean
}

function normalizeCaptureMode(
  mode: string
): 'all' | 'errors_only' | 'targeted' {
  if (mode === 'errors_only' || mode === 'targeted') {
    return mode
  }
  return 'all'
}

function normalizeDefaultValues(
  defaults: R2CaptureDefaultValues
): PersistedR2CaptureValues {
  return {
    'r2_capture.enabled': Boolean(defaults['r2_capture.enabled']),
    'r2_capture.endpoint': defaults['r2_capture.endpoint'] ?? '',
    'r2_capture.bucket': defaults['r2_capture.bucket'] ?? '',
    'r2_capture.region': defaults['r2_capture.region'] || 'auto',
    'r2_capture.access_key_id': defaults['r2_capture.access_key_id'] ?? '',
    'r2_capture.secret_access_key': '',
    'r2_capture.path_prefix':
      defaults['r2_capture.path_prefix'] || 'relay-captures',
    'r2_capture.capture_mode': normalizeCaptureMode(
      defaults['r2_capture.capture_mode']
    ),
    'r2_capture.target_user_ids': defaults['r2_capture.target_user_ids'] ?? '',
    'r2_capture.target_token_ids': defaults['r2_capture.target_token_ids'] ?? '',
    'r2_capture.target_channel_ids':
      defaults['r2_capture.target_channel_ids'] ?? '',
    'r2_capture.max_body_kb': Number(defaults['r2_capture.max_body_kb']) || 128,
    'r2_capture.max_storage_mb':
      Number(defaults['r2_capture.max_storage_mb']) || 1024,
    'r2_capture.strip_media': defaults['r2_capture.strip_media'] ?? true,
    'r2_capture.compact_sse': defaults['r2_capture.compact_sse'] ?? true,
  }
}

function buildFormDefaults(
  v: PersistedR2CaptureValues
): R2CaptureFormValues {
  return {
    r2_capture: {
      enabled: v['r2_capture.enabled'],
      endpoint: v['r2_capture.endpoint'],
      bucket: v['r2_capture.bucket'],
      region: v['r2_capture.region'],
      access_key_id: v['r2_capture.access_key_id'],
      secret_access_key: '',
      path_prefix: v['r2_capture.path_prefix'],
      capture_mode: v['r2_capture.capture_mode'],
      target_user_ids: v['r2_capture.target_user_ids'],
      target_token_ids: v['r2_capture.target_token_ids'],
      target_channel_ids: v['r2_capture.target_channel_ids'],
      max_body_kb: v['r2_capture.max_body_kb'],
      max_storage_mb: v['r2_capture.max_storage_mb'],
      strip_media: v['r2_capture.strip_media'],
      compact_sse: v['r2_capture.compact_sse'],
    },
  }
}

function formatBytesCompact(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let val = bytes
  let idx = 0
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024
    idx++
  }
  return `${val >= 10 || idx === 0 ? val.toFixed(0) : val.toFixed(1)} ${units[idx]}`
}

export function R2CaptureSection(props: {
  defaultValues: R2CaptureDefaultValues
}) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()
  const initialPersisted = useMemo(
    () => normalizeDefaultValues(props.defaultValues),
    [props.defaultValues]
  )
  const baselineRef = useRef<PersistedR2CaptureValues>(initialPersisted)
  const baselineSerializedRef = useRef(JSON.stringify(initialPersisted))

  const [stats, setStats] = useState<R2CaptureStats | null>(null)
  const [testingConn, setTestingConn] = useState(false)
  const [pruning, setPruning] = useState(false)
  const [secretConfigured, setSecretConfigured] = useState(
    Boolean(props.defaultValues['r2_capture.secret_configured'])
  )

  const form = useForm<R2CaptureFormInput, unknown, R2CaptureFormValues>({
    resolver: zodResolver(r2CaptureSchema),
    defaultValues: buildFormDefaults(initialPersisted),
  })

  const fetchStats = useCallback(async () => {
    try {
      const res = await getR2CaptureStats()
      if (res.success && res.data) {
        setStats(res.data)
      }
    } catch {
      // Ignore transient stats errors on initial render
    }
  }, [])

  useEffect(() => {
    const serialized = JSON.stringify(initialPersisted)
    if (serialized === baselineSerializedRef.current) return
    baselineRef.current = initialPersisted
    baselineSerializedRef.current = serialized
    form.reset(buildFormDefaults(initialPersisted))
    setSecretConfigured(
      Boolean(props.defaultValues['r2_capture.secret_configured'])
    )
  }, [initialPersisted, form, props.defaultValues])

  useEffect(() => {
    void fetchStats()
  }, [fetchStats])

  const onSubmit = async (values: R2CaptureFormValues) => {
    const c = values.r2_capture
    const nextValues: PersistedR2CaptureValues = {
      'r2_capture.enabled': c.enabled,
      'r2_capture.endpoint': c.endpoint.trim(),
      'r2_capture.bucket': c.bucket.trim(),
      'r2_capture.region': c.region.trim() || 'auto',
      'r2_capture.access_key_id': c.access_key_id.trim(),
      'r2_capture.secret_access_key': c.secret_access_key.trim(),
      'r2_capture.path_prefix': c.path_prefix.trim() || 'relay-captures',
      'r2_capture.capture_mode': c.capture_mode,
      'r2_capture.target_user_ids': c.target_user_ids.trim(),
      'r2_capture.target_token_ids': c.target_token_ids.trim(),
      'r2_capture.target_channel_ids': c.target_channel_ids.trim(),
      'r2_capture.max_body_kb': c.max_body_kb,
      'r2_capture.max_storage_mb': c.max_storage_mb,
      'r2_capture.strip_media': c.strip_media,
      'r2_capture.compact_sse': c.compact_sse,
    }

    // Save credentials and limits before enabling `r2_capture.enabled`,
    // because the backend validates that credentials exist before enabling.
    const orderedKeys: Array<keyof PersistedR2CaptureValues> = [
      'r2_capture.endpoint',
      'r2_capture.bucket',
      'r2_capture.region',
      'r2_capture.access_key_id',
      'r2_capture.secret_access_key',
      'r2_capture.path_prefix',
      'r2_capture.capture_mode',
      'r2_capture.target_user_ids',
      'r2_capture.target_token_ids',
      'r2_capture.target_channel_ids',
      'r2_capture.max_body_kb',
      'r2_capture.max_storage_mb',
      'r2_capture.strip_media',
      'r2_capture.compact_sse',
      'r2_capture.enabled',
    ]

    const changedKeys = orderedKeys.filter((key) => {
      if (key === 'r2_capture.secret_access_key') {
        return nextValues[key] !== ''
      }
      return nextValues[key] !== baselineRef.current[key]
    })

    if (changedKeys.length === 0) {
      toast.info(t('No changes to save'))
      return
    }

    for (const key of changedKeys) {
      await updateOption.mutateAsync({ key, value: nextValues[key] })
      if (key === 'r2_capture.secret_access_key' && nextValues[key] !== '') {
        setSecretConfigured(true)
      }
    }

    const savedSnapshot: PersistedR2CaptureValues = {
      ...nextValues,
      'r2_capture.secret_access_key': '',
    }
    baselineRef.current = savedSnapshot
    baselineSerializedRef.current = JSON.stringify(savedSnapshot)
    form.reset(buildFormDefaults(savedSnapshot))
    void fetchStats()
  }

  const handleTestConnection = async () => {
    setTestingConn(true)
    try {
      const c = form.getValues('r2_capture')
      const res = await testR2CaptureConnection({
        endpoint: c.endpoint.trim(),
        bucket: c.bucket.trim(),
        region: c.region.trim(),
        access_key_id: c.access_key_id.trim(),
        secret_access_key: c.secret_access_key.trim(),
      })
      if (res.success) {
        toast.success(t('R2 connection successful'))
      } else {
        handleServerError(res)
      }
    } catch (error) {
      handleServerError(error, t('R2 connection test failed'))
    } finally {
      setTestingConn(false)
    }
  }

  const handlePrune = async (mode: 'budget' | 'all') => {
    setPruning(true)
    try {
      const res = await pruneR2CaptureStorage(mode)
      if (res.success) {
        const deleted = res.data?.deleted ?? 0
        const freed = formatBytesCompact(res.data?.freed_bytes ?? 0)
        toast.success(
          t('Cleaned {{count}} archives ({{size}} freed)', {
            count: deleted,
            size: freed,
          })
        )
        void fetchStats()
      } else {
        handleServerError(res)
      }
    } catch (error) {
      handleServerError(error, t('Cleanup failed'))
    } finally {
      setPruning(false)
    }
  }

  const usagePercent = Math.min(100, Math.round(stats?.usage_percent ?? 0))
  const savedRatio =
    stats && stats.total_raw_bytes > 0
      ? Math.max(
          0,
          Math.round(
            (1 - stats.total_compressed_bytes / stats.total_raw_bytes) * 100
          )
        )
      : 0

  return (
    <SettingsSection title={t('R2 Request & Response Archiving')}>
      <div className='mb-6 rounded-lg border p-4'>
        <div className='mb-3 flex flex-wrap items-center justify-between gap-2'>
          <div className='flex items-center gap-2'>
            <span className='text-sm font-medium'>
              {t('R2 Storage Budget & Usage')}
            </span>
            <StatusBadge
              variant={stats?.ready ? 'success' : 'neutral'}
              copyable={false}
            >
              {stats?.ready ? t('Capture active') : t('Capture inactive')}
            </StatusBadge>
          </div>
          <div className='flex flex-wrap items-center gap-2'>
            <Button
              type='button'
              variant='outline'
              size='sm'
              disabled={testingConn}
              onClick={handleTestConnection}
            >
              {testingConn ? t('Testing...') : t('Test Connection')}
            </Button>
            <Button
              type='button'
              variant='outline'
              size='sm'
              disabled={pruning}
              onClick={() => void handlePrune('budget')}
            >
              {t('Evict to Budget')}
            </Button>
            <AlertDialog>
              <AlertDialogTrigger
                render={
                  <Button
                    type='button'
                    variant='destructive'
                    size='sm'
                    disabled={pruning}
                  >
                    {t('Purge All')}
                  </Button>
                }
              />
              <AlertDialogContent>
                <AlertDialogHeader>
                  <AlertDialogTitle>
                    {t('Purge all R2 capture archives?')}
                  </AlertDialogTitle>
                  <AlertDialogDescription>
                    {t(
                      'This permanently deletes all captured request and response objects from Cloudflare R2 and clears the index table.'
                    )}
                  </AlertDialogDescription>
                </AlertDialogHeader>
                <AlertDialogFooter>
                  <AlertDialogCancel>{t('Cancel')}</AlertDialogCancel>
                  <AlertDialogAction onClick={() => void handlePrune('all')}>
                    {t('Confirm Purge')}
                  </AlertDialogAction>
                </AlertDialogFooter>
              </AlertDialogContent>
            </AlertDialog>
          </div>
        </div>

        <Progress value={usagePercent} className='mb-2 h-2' />
        <div className='text-muted-foreground flex flex-wrap justify-between gap-2 text-xs'>
          <span>
            {t('Stored')}: {formatBytesCompact(stats?.total_compressed_bytes ?? 0)}{' '}
            / {formatBytesCompact(stats?.max_storage_bytes ?? 0)} ({usagePercent}%)
          </span>
          <span>
            {t('Objects')}: {stats?.object_count ?? 0}
          </span>
          <span>
            {t('Original payload volume')}:{' '}
            {formatBytesCompact(stats?.total_raw_bytes ?? 0)} (
            {t('Saved {{percent}}%', { percent: savedRatio })})
          </span>
        </div>
      </div>

      <Form {...form}>
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)}>
          <SettingsPageFormActions
            onSave={form.handleSubmit(onSubmit)}
            isSaving={updateOption.isPending}
          />

          <FormField
            control={form.control}
            name='r2_capture.enabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('Enable R2 payload capture')}</FormLabel>
                  <FormDescription>
                    {t(
                      'Asynchronously compress and upload relay request/response payloads to Cloudflare R2 without blocking client streaming, and view them inside usage logs.'
                    )}
                  </FormDescription>
                </SettingsSwitchContent>
                <FormControl>
                  <Switch
                    checked={field.value}
                    onCheckedChange={field.onChange}
                  />
                </FormControl>
                <FormMessage />
              </SettingsSwitchItem>
            )}
          />

          <Separator />

          <h4 className='font-medium'>{t('Cloudflare R2 Credentials')}</h4>
          <SettingsFormGrid>
            <FormField
              control={form.control}
              name='r2_capture.endpoint'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('S3 Endpoint URL')}</FormLabel>
                  <FormControl>
                    <Input
                      placeholder='https://<account_id>.r2.cloudflarestorage.com'
                      {...field}
                    />
                  </FormControl>
                  <FormDescription>
                    {t(
                      'Cloudflare R2 S3 API endpoint (without bucket name).'
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='r2_capture.bucket'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Bucket Name')}</FormLabel>
                  <FormControl>
                    <Input placeholder='newapi-captures' {...field} />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='r2_capture.access_key_id'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Access Key ID')}</FormLabel>
                  <FormControl>
                    <Input {...field} />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='r2_capture.secret_access_key'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>
                    {t('Secret Access Key')}{' '}
                    {secretConfigured ? `(${t('Configured')})` : ''}
                  </FormLabel>
                  <FormControl>
                    <Input
                      type='password'
                      placeholder={
                        secretConfigured
                          ? t('Leave empty to keep existing secret')
                          : ''
                      }
                      {...field}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='r2_capture.region'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Region')}</FormLabel>
                  <FormControl>
                    <Input placeholder='auto' {...field} />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='r2_capture.path_prefix'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Object Key Prefix')}</FormLabel>
                  <FormControl>
                    <Input placeholder='relay-captures' {...field} />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
          </SettingsFormGrid>

          <Separator />

          <h4 className='font-medium'>{t('Traffic Scope & Storage Optimization')}</h4>
          <SettingsFormGrid>
            <FormField
              control={form.control}
              name='r2_capture.capture_mode'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Capture Mode')}</FormLabel>
                  <Select
                    value={field.value}
                    onValueChange={(v) =>
                      field.onChange(normalizeCaptureMode(v ?? 'all'))
                    }
                  >
                    <FormControl>
                      <SelectTrigger className='w-full'>
                        <SelectValue />
                      </SelectTrigger>
                    </FormControl>
                    <SelectContent>
                      <SelectItem value='all'>
                        {t('All matching requests')}
                      </SelectItem>
                      <SelectItem value='errors_only'>
                        {t('Errors only (HTTP >= 400)')}
                      </SelectItem>
                      <SelectItem value='targeted'>
                        {t('Targeted IDs only')}
                      </SelectItem>
                    </SelectContent>
                  </Select>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='r2_capture.max_storage_mb'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Storage Upper Budget (MB)')}</FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={10}
                      max={10485760}
                      step={1}
                      {...safeNumberFieldProps(field)}
                    />
                  </FormControl>
                  <FormDescription>
                    {t(
                      'When compressed R2 usage exceeds this cap, oldest archives are automatically evicted down to 90%.'
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='r2_capture.max_body_kb'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Max Body Per Side (KB)')}</FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={4}
                      max={4096}
                      step={1}
                      {...safeNumberFieldProps(field)}
                    />
                  </FormControl>
                  <FormDescription>
                    {t(
                      'Applies after SSE reassembly & media stripping, then compressed via Zstd best level.'
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='r2_capture.target_user_ids'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Target User IDs')}</FormLabel>
                  <FormControl>
                    <Input placeholder='e.g. 12, 34' {...field} />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='r2_capture.target_token_ids'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Target Token IDs')}</FormLabel>
                  <FormControl>
                    <Input placeholder='e.g. 101, 102' {...field} />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='r2_capture.target_channel_ids'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Target Channel IDs')}</FormLabel>
                  <FormControl>
                    <Input placeholder='e.g. 5, 8' {...field} />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
          </SettingsFormGrid>

          <SettingsFormGrid>
            <FormField
              control={form.control}
              name='r2_capture.strip_media'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Strip base64 images & audio blobs')}</FormLabel>
                    <FormDescription>
                      {t(
                        'Replace large inline base64 media payloads with compact byte-size placeholders before compressing.'
                      )}
                    </FormDescription>
                  </SettingsSwitchContent>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                    />
                  </FormControl>
                </SettingsSwitchItem>
              )}
            />
            <FormField
              control={form.control}
              name='r2_capture.compact_sse'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Reassemble streaming SSE chunks')}</FormLabel>
                    <FormDescription>
                      {t(
                        'Collapse hundreds of repetitive SSE delta frames into one compact JSON with final text, reasoning, tool calls, and usage.'
                      )}
                    </FormDescription>
                  </SettingsSwitchContent>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                    />
                  </FormControl>
                </SettingsSwitchItem>
              )}
            />
          </SettingsFormGrid>
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
