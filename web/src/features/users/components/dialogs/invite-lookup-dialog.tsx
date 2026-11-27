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
import { Search, ShieldAlert, Fingerprint } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { formatTimestamp } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import { getInviteRiskRecords, lookupAffiliateCode } from '../../api'
import type { InviteLookupData, InviteRiskRecord } from '../../types'

function formatJsonBlock(raw?: string): string {
  if (!raw) return ''
  try {
    return JSON.stringify(JSON.parse(raw), null, 2)
  } catch {
    return raw
  }
}

function RiskBadge({ level }: { level: string }) {
  const { t } = useTranslation()
  if (level === 'high') {
    return <Badge variant='destructive'>{t('High Risk')}</Badge>
  }
  if (level === 'medium') {
    return <Badge variant='secondary'>{t('Medium Risk')}</Badge>
  }
  return <Badge variant='outline'>{t('Normal')}</Badge>
}

function RiskCollisionPills({ record }: { record: InviteRiskRecord }) {
  const { t } = useTranslation()
  return (
    <div className='flex flex-wrap gap-1'>
      {record.same_ip && <Badge variant='destructive'>{t('Same IP')}</Badge>}
      {!record.same_ip && record.same_subnet && (
        <Badge variant='secondary'>{t('Same Subnet')}</Badge>
      )}
      {record.same_fingerprint && (
        <Badge variant='destructive'>{t('Same Fingerprint')}</Badge>
      )}
      {record.same_hardware && (
        <Badge variant='secondary'>{t('Same Hardware')}</Badge>
      )}
      {record.suspicious_headless && (
        <Badge variant='destructive'>{t('WebDriver / Headless')}</Badge>
      )}
    </div>
  )
}

function RiskPairCard({ record }: { record: InviteRiskRecord }) {
  const { t } = useTranslation()
  const [expanded, setExpanded] = useState(false)

  return (
    <div className='space-y-2 rounded-lg border p-3 text-xs'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='flex flex-wrap items-center gap-2'>
          <RiskBadge level={record.risk_level} />
          <span className='font-mono font-medium'>{record.aff_code}</span>
          <span>
            {t('Inviter')}: <strong>{record.inviter_username}</strong> (#
            {record.inviter_id})
          </span>
          <span>-&gt;</span>
          <span>
            {t('Invitee')}: <strong>{record.invitee_username}</strong> (#
            {record.invitee_id})
          </span>
          <Badge variant='outline' className='text-[10px]'>
            {record.register_method}
          </Badge>
        </div>
        <div className='flex items-center gap-2'>
          <span className='text-muted-foreground'>
            {formatTimestamp(record.created_at)}
          </span>
          <Button
            type='button'
            size='sm'
            variant='ghost'
            className='h-6 px-2 text-xs'
            onClick={() => setExpanded((v) => !v)}
          >
            {expanded ? t('Hide Fingerprint JSON') : t('Full Fingerprint JSON')}
          </Button>
        </div>
      </div>

      <RiskCollisionPills record={record} />

      <div className='grid grid-cols-1 gap-3 md:grid-cols-2'>
        <div className='bg-muted/30 space-y-1 rounded-md border p-2'>
          <div className='font-medium'>{t('Inviter Telemetry')}</div>
          <div className='font-mono'>
            IP: {record.inviter_ip || '—'}{' '}
            {record.inviter_cf_country ? `[CF:${record.inviter_cf_country}]` : ''}
          </div>
          <div className='font-mono break-all'>
            FP: {record.inviter_fingerprint_hash || '—'} | HW:{' '}
            {record.inviter_hardware_hash || '—'}
          </div>
          <div className='text-muted-foreground break-all'>
            {record.inviter_device_summary || record.inviter_user_agent || '—'}
          </div>
        </div>
        <div className='bg-muted/30 space-y-1 rounded-md border p-2'>
          <div className='font-medium'>{t('Invitee Telemetry')}</div>
          <div className='font-mono'>
            IP: {record.invitee_ip || '—'}{' '}
            {record.invitee_cf_country ? `[CF:${record.invitee_cf_country}]` : ''}
          </div>
          <div className='font-mono break-all'>
            FP: {record.invitee_fingerprint_hash || '—'} | HW:{' '}
            {record.invitee_hardware_hash || '—'}
          </div>
          <div className='text-muted-foreground break-all'>
            {record.invitee_device_summary || record.invitee_user_agent || '—'}
          </div>
        </div>
      </div>

      {expanded && (
        <div className='grid grid-cols-1 gap-3 md:grid-cols-2'>
          <div>
            <div className='mb-1 font-medium'>{t('Inviter Raw Details')}</div>
            <pre className='bg-muted/40 max-h-60 overflow-auto rounded border p-2 font-mono text-[11px] whitespace-pre-wrap'>
              {formatJsonBlock(record.inviter_snapshot_json) || '—'}
            </pre>
          </div>
          <div>
            <div className='mb-1 font-medium'>{t('Invitee Raw Details')}</div>
            <pre className='bg-muted/40 max-h-60 overflow-auto rounded border p-2 font-mono text-[11px] whitespace-pre-wrap'>
              {formatJsonBlock(record.invitee_snapshot_json) || '—'}
            </pre>
          </div>
        </div>
      )}
    </div>
  )
}

export function InviteLookupDialog({
  open,
  onOpenChange,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const { t } = useTranslation()
  const [affCodeInput, setAffCodeInput] = useState('')
  const [lookupLoading, setLookupLoading] = useState(false)
  const [lookupResult, setLookupResult] = useState<InviteLookupData | null>(
    null
  )
  const [ownerJsonOpen, setOwnerJsonOpen] = useState(false)

  const [filterAffCode, setFilterAffCode] = useState('')
  const [filterUsername, setFilterUsername] = useState('')
  const [filterIP, setFilterIP] = useState('')
  const [filterRiskLevel, setFilterRiskLevel] = useState('all')
  const [records, setRecords] = useState<InviteRiskRecord[]>([])
  const [recordsTotal, setRecordsTotal] = useState(0)
  const [recordsLoading, setRecordsLoading] = useState(false)

  const handleLookup = async (e?: React.FormEvent) => {
    e?.preventDefault()
    const code = affCodeInput.trim()
    if (!code) {
      toast.info(t('Please enter an affiliate invite code'))
      return
    }
    setLookupLoading(true)
    setOwnerJsonOpen(false)
    try {
      const res = await lookupAffiliateCode(code)
      if (res.success && res.data) {
        setLookupResult(res.data)
      } else {
        handleServerError(res)
      }
    } catch (error) {
      handleServerError(error)
    } finally {
      setLookupLoading(false)
    }
  }

  const loadRiskRecords = useCallback(async () => {
    setRecordsLoading(true)
    try {
      const res = await getInviteRiskRecords({
        aff_code: filterAffCode.trim() || undefined,
        username: filterUsername.trim() || undefined,
        ip: filterIP.trim() || undefined,
        risk_level: filterRiskLevel,
        p: 1,
        page_size: 30,
      })
      if (res.success && res.data) {
        setRecords(res.data.items ?? [])
        setRecordsTotal(res.data.total ?? 0)
      }
    } catch (error) {
      handleServerError(error)
    } finally {
      setRecordsLoading(false)
    }
  }, [filterAffCode, filterIP, filterRiskLevel, filterUsername])

  useEffect(() => {
    if (open) {
      void loadRiskRecords()
    }
  }, [open, loadRiskRecords])

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={t('Invite Code Owner & Device Fingerprint Audit')}
      description={t(
        'Trace who owns any referral code, inspect Cloudflare real IPs, and compare full inviter/invitee hardware fingerprints.'
      )}
      contentClassName='max-w-5xl'
    >
      <Tabs defaultValue='lookup' className='w-full'>
        <TabsList className='mb-3'>
          <TabsTrigger value='lookup' className='gap-1.5'>
            <Search className='size-3.5' />
            {t('Invite Code Owner Lookup')}
          </TabsTrigger>
          <TabsTrigger value='risk-audit' className='gap-1.5'>
            <ShieldAlert className='size-3.5' />
            {t('Referral Risk & Fingerprint Log')}
          </TabsTrigger>
        </TabsList>

        <TabsContent value='lookup' className='space-y-4'>
          <form onSubmit={handleLookup} className='flex gap-2'>
            <Input
              value={affCodeInput}
              onChange={(e) => setAffCodeInput(e.target.value)}
              placeholder={t('Enter invite code (aff_code)...')}
              className='max-w-xs font-mono'
            />
            <Button type='submit' disabled={lookupLoading}>
              {lookupLoading ? t('Searching...') : t('Lookup Owner')}
            </Button>
          </form>

          <div className='max-h-[60vh] overflow-y-auto pr-2'>
            {lookupResult && !lookupResult.found && (
              <div className='text-muted-foreground rounded-md border border-dashed p-6 text-center text-sm'>
                {t('No user found matching this invite code.')}
              </div>
            )}

            {lookupResult?.found && lookupResult.owner && (
              <div className='space-y-4'>
                <div className='space-y-2 rounded-lg border p-4 text-xs'>
                  <div className='flex flex-wrap items-center justify-between gap-2'>
                    <div className='flex flex-wrap items-center gap-2 text-sm'>
                      <Fingerprint className='size-4' />
                      <strong>{lookupResult.owner.username}</strong>
                      <Badge variant='secondary' className='font-mono'>
                        #{lookupResult.owner.id}
                      </Badge>
                      <Badge variant='outline' className='font-mono'>
                        aff_code: {lookupResult.owner.aff_code}
                      </Badge>
                    </div>
                    {lookupResult.owner_latest_device && (
                      <Button
                        type='button'
                        size='sm'
                        variant='outline'
                        className='h-7 text-xs'
                        onClick={() => setOwnerJsonOpen((v) => !v)}
                      >
                        {ownerJsonOpen
                          ? t('Hide Owner Fingerprint')
                          : t('Inspect Owner Fingerprint')}
                      </Button>
                    )}
                  </div>

                  <div className='grid grid-cols-1 gap-2 md:grid-cols-3'>
                    <div>
                      <span className='text-muted-foreground'>
                        {t('Display Name')}:
                      </span>{' '}
                      {lookupResult.owner.display_name || '—'}
                    </div>
                    <div>
                      <span className='text-muted-foreground'>
                        {t('Email')}:
                      </span>{' '}
                      {lookupResult.owner.email || '—'}
                    </div>
                    <div>
                      <span className='text-muted-foreground'>
                        {t('Invited Count')}:
                      </span>{' '}
                      {lookupResult.owner.aff_count}
                    </div>
                    <div className='font-mono'>
                      <span className='text-muted-foreground font-sans'>
                        {t('Register IP')}:
                      </span>{' '}
                      {lookupResult.owner.register_ip || '—'}{' '}
                      {lookupResult.owner.register_cf_country
                        ? `[CF:${lookupResult.owner.register_cf_country}]`
                        : ''}
                    </div>
                    <div className='font-mono'>
                      <span className='text-muted-foreground font-sans'>
                        {t('Last Login IP')}:
                      </span>{' '}
                      {lookupResult.owner.last_login_ip || '—'}{' '}
                      {lookupResult.owner.last_login_cf_country
                        ? `[CF:${lookupResult.owner.last_login_cf_country}]`
                        : ''}
                    </div>
                    <div className='font-mono'>
                      <span className='text-muted-foreground font-sans'>
                        {t('Latest FP Hash')}:
                      </span>{' '}
                      {lookupResult.owner.last_fingerprint_hash || '—'}
                    </div>
                  </div>

                  {lookupResult.owner_latest_device && (
                    <div className='text-muted-foreground pt-1 break-all'>
                      {t('Latest Device')}:{' '}
                      {lookupResult.owner_latest_device.device_summary ||
                        lookupResult.owner_latest_device.user_agent}
                    </div>
                  )}

                  {ownerJsonOpen && lookupResult.owner_latest_device && (
                    <pre className='bg-muted/40 max-h-60 overflow-auto rounded border p-2 font-mono text-[11px] whitespace-pre-wrap'>
                      {formatJsonBlock(
                        lookupResult.owner_latest_device.raw_details_json
                      )}
                    </pre>
                  )}
                </div>

                <div className='space-y-2'>
                  <h4 className='text-sm font-medium'>
                    {t('Attributed Invitees ({{count}})', {
                      count: lookupResult.risk_records?.length ?? 0,
                    })}
                  </h4>
                  {(lookupResult.risk_records?.length ?? 0) === 0 ? (
                    <div className='text-muted-foreground rounded-md border border-dashed p-3 text-xs'>
                      {t(
                        'No detailed fingerprint referral records captured for this user yet.'
                      )}
                    </div>
                  ) : (
                    lookupResult.risk_records?.map((rec) => (
                      <RiskPairCard key={rec.id} record={rec} />
                    ))
                  )}
                </div>

                {(lookupResult.legacy_invitees?.length ?? 0) > 0 && (
                  <div className='space-y-2'>
                    <h4 className='text-sm font-medium'>
                      {t('Historical Invitees ({{count}})', {
                        count: lookupResult.legacy_invitees?.length ?? 0,
                      })}
                    </h4>
                    <div className='space-y-1.5'>
                      {lookupResult.legacy_invitees?.map((item) => (
                        <div
                          key={item.id}
                          className='flex flex-wrap items-center justify-between gap-2 rounded border p-2 text-xs'
                        >
                          <span>
                            <strong>{item.username}</strong> (#{item.id})
                          </span>
                          <span className='font-mono'>
                            {t('Reg')}: {item.register_ip || '—'} ·{' '}
                            {t('Last')}: {item.last_login_ip || '—'}
                          </span>
                          <span className='text-muted-foreground'>
                            {formatTimestamp(item.created_at)}
                          </span>
                        </div>
                      ))}
                    </div>
                  </div>
                )}
              </div>
            )}
          </div>
        </TabsContent>

        <TabsContent value='risk-audit' className='space-y-3'>
          <div className='grid grid-cols-1 gap-2 sm:grid-cols-5'>
            <Input
              value={filterAffCode}
              onChange={(e) => setFilterAffCode(e.target.value)}
              placeholder={t('Invite Code')}
              className='font-mono'
            />
            <Input
              value={filterUsername}
              onChange={(e) => setFilterUsername(e.target.value)}
              placeholder={t('Inviter / Invitee')}
            />
            <Input
              value={filterIP}
              onChange={(e) => setFilterIP(e.target.value)}
              placeholder={t('IP Address')}
              className='font-mono'
            />
            <Select
              value={filterRiskLevel}
              onValueChange={(v) => setFilterRiskLevel(v ?? 'all')}
            >
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value='all'>{t('All Risks')}</SelectItem>
                <SelectItem value='high'>{t('High Risk')}</SelectItem>
                <SelectItem value='medium'>{t('Medium Risk')}</SelectItem>
                <SelectItem value='none'>{t('Normal')}</SelectItem>
              </SelectContent>
            </Select>
            <Button
              type='button'
              onClick={() => void loadRiskRecords()}
              disabled={recordsLoading}
            >
              {recordsLoading ? t('Loading...') : t('Filter')}
            </Button>
          </div>

          <div className='text-muted-foreground text-xs'>
            {t('Total matched records: {{total}}', { total: recordsTotal })}
          </div>

          <div className='max-h-[55vh] overflow-y-auto pr-2'>
            <div className='space-y-2'>
              {records.length === 0 ? (
                <div className='text-muted-foreground rounded-md border border-dashed p-6 text-center text-xs'>
                  {t('No referral fingerprint records match the current filters.')}
                </div>
              ) : (
                records.map((rec) => <RiskPairCard key={rec.id} record={rec} />)
              )}
            </div>
          </div>
        </TabsContent>
      </Tabs>
    </Dialog>
  )
}
