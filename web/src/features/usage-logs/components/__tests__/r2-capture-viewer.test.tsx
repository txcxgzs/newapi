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

import * as logsApi from '../../api'
import type { UsageLog } from '../../data/schema'
import { R2CaptureViewer } from '../dialogs/r2-capture-viewer'

const sampleLog: UsageLog = {
  id: 42,
  user_id: 1,
  created_at: 1700000000,
  type: 2,
  content: 'ok',
  username: 'alice',
  token_name: 'tok',
  model_name: 'gpt-4o',
  quota: 100,
  prompt_tokens: 10,
  completion_tokens: 20,
  use_time: 1,
  is_stream: true,
  channel: 1,
  channel_name: 'openai',
  token_id: 2,
  group: 'default',
  ip: '1.2.3.4',
  other: '',
  request_id: 'req-r2-viewer-1',
  upstream_request_id: '',
}

describe('R2CaptureViewer', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  test('renders nothing for non-admin users', () => {
    const spy = vi.spyOn(logsApi, 'getLogPayloadCapture')
    const { container } = render(
      <R2CaptureViewer log={sampleLog} isAdmin={false} />
    )
    expect(container).toBeEmptyDOMElement()
    expect(spy).not.toHaveBeenCalled()
  })

  test('loads and toggles request and response payloads for admins', async () => {
    vi.spyOn(logsApi, 'getLogPayloadCapture').mockResolvedValue({
      success: true,
      data: {
        found: true,
        meta: {
          id: 1,
          request_id: 'req-r2-viewer-1',
          user_id: 1,
          token_id: 2,
          channel_id: 1,
          model_name: 'gpt-4o',
          http_status: 200,
          is_stream: true,
          object_key: 'relay-captures/2026/11/27/req-r2-viewer-1.json.zst',
          raw_bytes: 1000,
          compressed_bytes: 200,
          truncated: false,
          created_at: 1700000000,
        },
        archive: {
          v: 1,
          request_id: 'req-r2-viewer-1',
          method: 'POST',
          path: '/v1/chat/completions',
          model: 'gpt-4o',
          http_status: 200,
          is_stream: true,
          raw_bytes: 1000,
          request_body: '{"messages":[{"role":"user","content":"hello-req"}]}',
          response_body: '{"text":"hello-resp"}',
          captured_at: 1700000000,
        },
      },
    })

    render(<R2CaptureViewer log={sampleLog} isAdmin />)

    await waitFor(() => {
      expect(screen.getByText(/hello-resp/)).toBeInTheDocument()
    })
    expect(screen.getByText(/Zstd -80%/)).toBeInTheDocument()
    expect(screen.getByText('SSE Compacted')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('tab', { name: 'Request' }))
    await waitFor(() => {
      expect(screen.getByText(/hello-req/)).toBeInTheDocument()
    })
  })
})
