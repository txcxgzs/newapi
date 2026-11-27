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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { useState } from 'react'
import { beforeEach, expect, test, vi } from 'vitest'

import * as settingsApi from '../../api'
import { SettingsPageProvider } from '../../components/settings-page-context'
import { R2CaptureSection } from '../r2-capture-section'

function Fixture() {
  const [container, setContainer] = useState<HTMLDivElement | null>(null)
  return (
    <>
      <div ref={setContainer} />
      <SettingsPageProvider actionsContainer={container}>
        <R2CaptureSection
          defaultValues={{
            'r2_capture.enabled': false,
            'r2_capture.endpoint': 'https://acct.r2.cloudflarestorage.com',
            'r2_capture.bucket': 'my-bucket',
            'r2_capture.region': 'auto',
            'r2_capture.access_key_id': 'ak',
            'r2_capture.secret_access_key': '',
            'r2_capture.secret_configured': true,
            'r2_capture.path_prefix': 'relay-captures',
            'r2_capture.capture_mode': 'all',
            'r2_capture.target_user_ids': '',
            'r2_capture.target_token_ids': '',
            'r2_capture.target_channel_ids': '',
            'r2_capture.max_body_kb': 128,
            'r2_capture.max_storage_mb': 1024,
            'r2_capture.strip_media': true,
            'r2_capture.compact_sse': true,
          }}
        />
      </SettingsPageProvider>
    </>
  )
}

beforeEach(() => {
  vi.restoreAllMocks()
})

test('renders R2 stats and invokes test connection', async () => {
  vi.spyOn(settingsApi, 'getR2CaptureStats').mockResolvedValue({
    success: true,
    data: {
      object_count: 15,
      total_compressed_bytes: 512 * 1024,
      total_raw_bytes: 2 * 1024 * 1024,
      max_storage_mb: 1024,
      max_storage_bytes: 1024 * 1024 * 1024,
      usage_percent: 0.05,
      enabled: false,
      ready: false,
    },
  })
  const testConnSpy = vi
    .spyOn(settingsApi, 'testR2CaptureConnection')
    .mockResolvedValue({ success: true, message: 'R2 connection successful' })

  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <Fixture />
    </QueryClientProvider>
  )

  await waitFor(() => {
    expect(screen.getByText(/Objects:\s*15/)).toBeInTheDocument()
  })

  fireEvent.click(screen.getByRole('button', { name: 'Test Connection' }))
  await waitFor(() => {
    expect(testConnSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        endpoint: 'https://acct.r2.cloudflarestorage.com',
        bucket: 'my-bucket',
        access_key_id: 'ak',
      })
    )
  })
})
