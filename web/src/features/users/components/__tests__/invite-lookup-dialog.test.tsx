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
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { collectDeviceFingerprint } from '@/lib/device-fingerprint'

import * as usersApi from '../../api'
import { InviteLookupDialog } from '../dialogs/invite-lookup-dialog'

describe('InviteLookupDialog & DeviceFingerprint', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  test('collectDeviceFingerprint returns bounded structured hardware and environment fields', async () => {
    const fp = await collectDeviceFingerprint()
    expect(fp.fp_version).toBe(1)
    expect(typeof fp.timezone).toBe('string')
    expect(typeof fp.client_fp_hash).toBe('string')
    expect(fp.client_fp_hash?.length).toBeGreaterThan(0)
  })

  test('looks up invite code owner and displays collision risk badges', async () => {
    vi.spyOn(usersApi, 'getInviteRiskRecords').mockResolvedValue({
      success: true,
      data: { items: [], total: 0, page: 1, page_size: 30 },
    })
    const lookupSpy = vi
      .spyOn(usersApi, 'lookupAffiliateCode')
      .mockResolvedValue({
        success: true,
        data: {
          found: true,
          owner: {
            id: 7,
            username: 'alice-inviter',
            display_name: 'Alice',
            email: 'alice@example.com',
            role: 1,
            status: 1,
            aff_code: 'ALICE7',
            aff_count: 1,
            aff_quota: 0,
            aff_history_quota: 500,
            created_at: 1700000000,
            last_login_at: 1700000500,
            register_ip: '198.51.100.50',
            register_cf_country: 'TW',
            last_login_ip: '198.51.100.50',
            last_login_cf_country: 'TW',
            last_fingerprint_hash: 'fp123456',
          },
          risk_records: [
            {
              id: 1,
              aff_code: 'ALICE7',
              inviter_id: 7,
              inviter_username: 'alice-inviter',
              invitee_id: 8,
              invitee_username: 'bob-invitee',
              register_method: 'password',
              inviter_ip: '198.51.100.50',
              inviter_subnet: '198.51.100.0/24',
              inviter_cf_country: 'TW',
              inviter_fingerprint_hash: 'fp123456',
              inviter_hardware_hash: 'hw123456',
              inviter_user_agent: 'Mozilla/5.0',
              inviter_device_summary: 'Windows · Chrome · RTX 4070',
              inviter_snapshot_json: '{"network":{"client_ip":"198.51.100.50"}}',
              invitee_ip: '198.51.100.50',
              invitee_subnet: '198.51.100.0/24',
              invitee_cf_country: 'TW',
              invitee_fingerprint_hash: 'fp123456',
              invitee_hardware_hash: 'hw123456',
              invitee_user_agent: 'Mozilla/5.0',
              invitee_device_summary: 'Windows · Chrome · RTX 4070',
              invitee_snapshot_json: '{"network":{"client_ip":"198.51.100.50"}}',
              same_ip: true,
              same_subnet: false,
              same_fingerprint: true,
              same_hardware: true,
              suspicious_headless: false,
              risk_level: 'high',
              risk_reasons: 'same_ip,same_fingerprint,same_hardware',
              created_at: 1700000600,
            },
          ],
          legacy_invitees: [],
        },
      })

    render(<InviteLookupDialog open onOpenChange={() => {}} />)

    const input = screen.getByPlaceholderText('Enter invite code (aff_code)...')
    fireEvent.change(input, { target: { value: 'ALICE7' } })
    fireEvent.click(screen.getByRole('button', { name: 'Lookup Owner' }))

    await waitFor(() => {
      expect(lookupSpy).toHaveBeenCalledWith('ALICE7')
    })
    expect((await screen.findAllByText('alice-inviter')).length).toBeGreaterThanOrEqual(1)
    expect(screen.getByText('bob-invitee')).toBeInTheDocument()
    expect(screen.getByText('High Risk')).toBeInTheDocument()
    expect(screen.getByText('Same IP')).toBeInTheDocument()
    expect(screen.getByText('Same Fingerprint')).toBeInTheDocument()
  })
})
