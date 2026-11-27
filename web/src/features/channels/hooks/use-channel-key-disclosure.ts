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
import { isAxiosError } from 'axios'
import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { useSecureVerification } from '@/features/auth/secure-verification'
import { handleServerError } from '@/lib/handle-server-error'
import { AuthOperationError } from '@/lib/secure-verification'
import { createServerError } from '@/lib/server-error-message'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { getChannelKey } from '../api'

function isSecurityProofRequiredError(error: unknown): boolean {
  if (!isAxiosError(error)) return false
  const data = error.response?.data as { code?: unknown } | undefined
  return data?.code === 'SECURITY_PROOF_REQUIRED'
}

export function useChannelKeyDisclosure(
  open: boolean,
  channelId: number | null
) {
  const { t } = useTranslation()
  const channelKeyVerificationEnabled = useSystemConfigStore(
    (s) => s.config.channelKeyVerificationEnabled === true
  )
  const verification = useSecureVerification()
  const cancelVerification = verification.cancel
  const requestVerification = verification.requestVerification
  const [disclosedKey, setDisclosedKey] = useState<{
    channelId: number
    key: string
  } | null>(null)
  const [isChannelKeyLoading, setIsChannelKeyLoading] = useState(false)
  const operation = useRef<AbortController | null>(null)

  useEffect(() => {
    setDisclosedKey(null)
    setIsChannelKeyLoading(false)
    return () => {
      operation.current?.abort()
      operation.current = null
      cancelVerification()
    }
  }, [open, channelId, cancelVerification])

  const revealWithProof = useCallback(
    async (current: AbortController) => {
      if (!channelId) return
      const proof = await requestVerification({
        scope: 'channel.key.read',
        context: { channel_id: channelId },
        title: t('Verify to view channel key'),
        description: t(
          'Use Passkey or 2FA to confirm your identity before revealing this channel key.'
        ),
      })
      if (!proof || operation.current !== current) return
      setIsChannelKeyLoading(true)
      const res = await getChannelKey(
        channelId,
        proof.proof_token,
        current.signal
      )
      if (operation.current !== current) return
      if (!res.success) {
        throw createServerError(res, t('Failed to fetch channel key'))
      }
      setDisclosedKey({ channelId, key: res.data?.key ?? '' })
      toast.success(t('Channel key unlocked'))
    },
    [channelId, requestVerification, t]
  )

  const handleRevealKey = useCallback(async () => {
    if (!channelId || !open || operation.current) return
    const current = new AbortController()
    operation.current = current
    try {
      if (channelKeyVerificationEnabled) {
        await revealWithProof(current)
        return
      }

      setIsChannelKeyLoading(true)
      try {
        const res = await getChannelKey(channelId, undefined, current.signal)
        if (operation.current !== current) return
        if (!res.success && res.code === 'SECURITY_PROOF_REQUIRED') {
          setIsChannelKeyLoading(false)
          await revealWithProof(current)
          return
        }
        if (!res.success) {
          throw createServerError(res, t('Failed to fetch channel key'))
        }
        setDisclosedKey({ channelId, key: res.data?.key ?? '' })
        toast.success(t('Channel key unlocked'))
      } catch (directError) {
        if (
          operation.current === current &&
          !current.signal.aborted &&
          isSecurityProofRequiredError(directError)
        ) {
          setIsChannelKeyLoading(false)
          await revealWithProof(current)
          return
        }
        throw directError
      }
    } catch (error) {
      if (operation.current === current && !current.signal.aborted) {
        handleServerError(AuthOperationError.from(error))
      }
    } finally {
      if (operation.current === current) {
        operation.current = null
        setIsChannelKeyLoading(false)
      }
    }
  }, [channelId, open, channelKeyVerificationEnabled, revealWithProof, t])

  const channelKey =
    open && disclosedKey?.channelId === channelId ? disclosedKey.key : null
  return { channelKey, isChannelKeyLoading, handleRevealKey, verification }
}
