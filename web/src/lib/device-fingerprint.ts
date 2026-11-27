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
import { api } from './api'

export interface ClientDeviceFingerprint {
  fp_version: number
  platform?: string
  os_version?: string
  browser?: string
  user_agent?: string
  app_version?: string
  vendor?: string
  language?: string
  languages?: string[]
  timezone?: string
  timezone_offset?: number
  screen_width?: number
  screen_height?: number
  avail_width?: number
  avail_height?: number
  color_depth?: number
  pixel_depth?: number
  device_pixel_ratio?: number
  is_extended_screen?: boolean
  hardware_concurrency?: number
  device_memory?: number
  max_touch_points?: number
  canvas_hash?: string
  webgl_vendor?: string
  webgl_renderer?: string
  webgl_hash?: string
  audio_hash?: string
  fonts_hash?: string
  media_devices_summary?: string
  storage_flags?: string
  connection_type?: string
  connection_rtt?: number
  do_not_track?: string
  webdriver?: boolean
  plugins_count?: number
  ua_arch?: string
  ua_bitness?: string
  ua_model?: string
  ua_platform?: string
  ua_platform_version?: string
  ua_mobile?: boolean
  ua_full_version?: string
  client_fp_hash?: string
}

function fnv1aHex(input: string): string {
  let h1 = 0x811c9dc5
  let h2 = 0x811c9dc5
  for (let i = 0; i < input.length; i++) {
    const c = input.charCodeAt(i)
    h1 ^= c
    h1 = Math.imul(h1, 0x01000193)
    h2 ^= c ^ (i & 0xff)
    h2 = Math.imul(h2, 0x01000193)
  }
  return (
    (h1 >>> 0).toString(16).padStart(8, '0') +
    (h2 >>> 0).toString(16).padStart(8, '0')
  )
}

function getCanvasDigest(): string {
  try {
    const canvas = document.createElement('canvas')
    canvas.width = 240
    canvas.height = 48
    const ctx = canvas.getContext?.('2d')
    if (!ctx) return ''
    ctx.textBaseline = 'top'
    ctx.font = '14px "Arial", "Microsoft YaHei", sans-serif'
    ctx.fillStyle = '#f60'
    ctx.fillRect(10, 4, 64, 24)
    ctx.fillStyle = '#069'
    ctx.fillText('NewAPI-FP-Canvas-2026!@#中文', 4, 8)
    ctx.fillStyle = 'rgba(102, 204, 0, 0.7)'
    ctx.fillText('NewAPI-FP-Canvas-2026!@#中文', 6, 10)
    const dataUrl = canvas.toDataURL?.() ?? ''
    if (!dataUrl || dataUrl === 'data:,') return ''
    return fnv1aHex(dataUrl)
  } catch {
    return ''
  }
}

function getWebGLInfo(): {
  vendor: string
  renderer: string
  hash: string
} {
  try {
    const canvas = document.createElement('canvas')
    const gl = (canvas.getContext?.('webgl2') ||
      canvas.getContext?.('webgl') ||
      canvas.getContext?.('experimental-webgl')) as WebGLRenderingContext | null
    if (!gl) return { vendor: '', renderer: '', hash: '' }

    let vendor = ''
    let renderer = ''
    const debugInfo = gl.getExtension('WEBGL_debug_renderer_info')
    if (debugInfo) {
      vendor = String(gl.getParameter(debugInfo.UNMASKED_VENDOR_WEBGL) || '')
      renderer = String(
        gl.getParameter(debugInfo.UNMASKED_RENDERER_WEBGL) || ''
      )
    } else {
      vendor = String(gl.getParameter(gl.VENDOR) || '')
      renderer = String(gl.getParameter(gl.RENDERER) || '')
    }

    const params = [
      vendor,
      renderer,
      gl.getParameter(gl.VERSION),
      gl.getParameter(gl.SHADING_LANGUAGE_VERSION),
      gl.getParameter(gl.MAX_TEXTURE_SIZE),
      gl.getParameter(gl.MAX_VERTEX_ATTRIBS),
      gl.getParameter(gl.MAX_RENDERBUFFER_SIZE),
      gl.getSupportedExtensions?.()?.slice(0, 20).join(',') ?? '',
    ].join('|')

    return { vendor, renderer, hash: fnv1aHex(params) }
  } catch {
    return { vendor: '', renderer: '', hash: '' }
  }
}

async function getAudioDigest(): Promise<string> {
  try {
    const Ctor =
      window.OfflineAudioContext ||
      (window as unknown as { webkitOfflineAudioContext?: typeof OfflineAudioContext })
        .webkitOfflineAudioContext
    if (!Ctor) return ''
    const ctx = new Ctor(1, 4410, 44100)
    const osc = ctx.createOscillator()
    osc.type = 'triangle'
    osc.frequency.setValueAtTime(10000, ctx.currentTime)
    const comp = ctx.createDynamicsCompressor()
    osc.connect(comp)
    comp.connect(ctx.destination)
    osc.start(0)

    const rendered = await Promise.race([
      ctx.startRendering(),
      new Promise<null>((resolve) => setTimeout(() => resolve(null), 200)),
    ])
    if (!rendered) return ''
    const data = rendered.getChannelData(0)
    let acc = 0
    for (let i = 100; i < Math.min(data.length, 600); i++) {
      acc += Math.abs(data[i])
    }
    return fnv1aHex(acc.toFixed(12))
  } catch {
    return ''
  }
}

function getFontsDigest(): string {
  try {
    if (!document.body) return ''
    const testFonts = [
      'PingFang SC',
      'Microsoft YaHei',
      'SimHei',
      'Segoe UI',
      'SF Pro Text',
      'Roboto',
      'Noto Sans CJK SC',
      'Consolas',
      'Menlo',
      'JetBrains Mono',
    ]
    const span = document.createElement('span')
    span.style.position = 'absolute'
    span.style.left = '-9999px'
    span.style.fontSize = '72px'
    span.textContent = 'mmmmmmmmmmlli中文测试'
    span.style.fontFamily = 'monospace'
    document.body.appendChild(span)
    const baseW = span.offsetWidth
    const baseH = span.offsetHeight
    const matched: string[] = []
    for (const f of testFonts) {
      span.style.fontFamily = `"${f}", monospace`
      if (span.offsetWidth !== baseW || span.offsetHeight !== baseH) {
        matched.push(f)
      }
    }
    document.body.removeChild(span)
    return matched.length > 0 ? fnv1aHex(matched.join(',')) : ''
  } catch {
    return ''
  }
}

function getStorageFlags(): string {
  try {
    const flags = [
      navigator.cookieEnabled ? 'ck1' : 'ck0',
      typeof window.localStorage !== 'undefined' ? 'ls1' : 'ls0',
      typeof window.sessionStorage !== 'undefined' ? 'ss1' : 'ss0',
      typeof window.indexedDB !== 'undefined' ? 'idb1' : 'idb0',
    ]
    return flags.join(',')
  } catch {
    return ''
  }
}

export async function collectDeviceFingerprint(): Promise<ClientDeviceFingerprint> {
  if (typeof window === 'undefined' || typeof navigator === 'undefined') {
    return { fp_version: 1 }
  }

  const nav = navigator as Navigator & {
    deviceMemory?: number
    userAgentData?: {
      platform?: string
      mobile?: boolean
      brands?: Array<{ brand: string; version: string }>
      getHighEntropyValues?: (hints: string[]) => Promise<{
        architecture?: string
        bitness?: string
        model?: string
        platform?: string
        platformVersion?: string
        uaFullVersion?: string
        fullVersionList?: Array<{ brand: string; version: string }>
      }>
    }
    connection?: { effectiveType?: string; rtt?: number }
  }

  const fp: ClientDeviceFingerprint = {
    fp_version: 1,
    platform: nav.platform || '',
    user_agent: nav.userAgent || '',
    app_version: nav.appVersion || '',
    vendor: nav.vendor || '',
    language: nav.language || '',
    languages: Array.isArray(nav.languages) ? [...nav.languages] : [],
    timezone: (() => {
      try {
        return Intl.DateTimeFormat().resolvedOptions().timeZone || ''
      } catch {
        return ''
      }
    })(),
    timezone_offset: new Date().getTimezoneOffset(),
    screen_width: window.screen?.width ?? 0,
    screen_height: window.screen?.height ?? 0,
    avail_width: window.screen?.availWidth ?? 0,
    avail_height: window.screen?.availHeight ?? 0,
    color_depth: window.screen?.colorDepth ?? 0,
    pixel_depth: window.screen?.pixelDepth ?? 0,
    device_pixel_ratio: window.devicePixelRatio || 1,
    is_extended_screen: Boolean(
      (window.screen as Screen & { isExtended?: boolean })?.isExtended
    ),
    hardware_concurrency: nav.hardwareConcurrency ?? 0,
    device_memory: nav.deviceMemory ?? 0,
    max_touch_points: nav.maxTouchPoints ?? 0,
    do_not_track: nav.doNotTrack ?? '',
    webdriver: Boolean(nav.webdriver),
    plugins_count: nav.plugins?.length ?? 0,
    storage_flags: getStorageFlags(),
    connection_type: nav.connection?.effectiveType ?? '',
    connection_rtt: nav.connection?.rtt ?? 0,
  }

  fp.canvas_hash = getCanvasDigest()
  const webgl = getWebGLInfo()
  fp.webgl_vendor = webgl.vendor
  fp.webgl_renderer = webgl.renderer
  fp.webgl_hash = webgl.hash
  fp.fonts_hash = getFontsDigest()
  fp.audio_hash = await getAudioDigest()

  try {
    if (nav.userAgentData?.getHighEntropyValues) {
      const hev = await Promise.race([
        nav.userAgentData.getHighEntropyValues([
          'architecture',
          'bitness',
          'model',
          'platform',
          'platformVersion',
          'uaFullVersion',
          'fullVersionList',
        ]),
        new Promise<null>((resolve) => setTimeout(() => resolve(null), 150)),
      ])
      if (hev) {
        fp.ua_arch = hev.architecture || ''
        fp.ua_bitness = hev.bitness || ''
        fp.ua_model = hev.model || ''
        fp.ua_platform = hev.platform || nav.userAgentData.platform || ''
        fp.ua_platform_version = hev.platformVersion || ''
        fp.ua_mobile = Boolean(nav.userAgentData.mobile)
        const brandStr = hev.fullVersionList
          ?.map((b) => `${b.brand}/${b.version}`)
          .join(', ')
        fp.ua_full_version = brandStr || hev.uaFullVersion || ''
        if (fp.ua_full_version) fp.browser = fp.ua_full_version
        if (fp.ua_platform_version) fp.os_version = fp.ua_platform_version
      }
    }
  } catch {
    // Ignore unsupported User-Agent Client Hints APIs
  }

  try {
    if (nav.mediaDevices?.enumerateDevices) {
      const devs = await Promise.race([
        nav.mediaDevices.enumerateDevices(),
        new Promise<MediaDeviceInfo[]>((resolve) =>
          setTimeout(() => resolve([]), 150)
        ),
      ])
      let mic = 0
      let spk = 0
      let cam = 0
      for (const d of devs) {
        if (d.kind === 'audioinput') mic++
        else if (d.kind === 'audiooutput') spk++
        else if (d.kind === 'videoinput') cam++
      }
      if (mic + spk + cam > 0) {
        fp.media_devices_summary = `mic:${mic},spk:${spk},cam:${cam}`
      }
    }
  } catch {
    // Ignore media enumeration restrictions
  }

  fp.client_fp_hash = fnv1aHex(
    [
      fp.platform,
      fp.ua_platform_version,
      fp.webgl_renderer,
      fp.canvas_hash,
      fp.audio_hash,
      fp.fonts_hash,
      `${fp.screen_width}x${fp.screen_height}`,
      fp.timezone,
      fp.hardware_concurrency,
      fp.device_memory,
    ].join('|')
  )

  return fp
}

export async function reportDeviceFingerprint(
  action: 'aff_visit' | 'aff_copy' | 'fingerprint_ping',
  affCode?: string
): Promise<void> {
  try {
    const device_fingerprint = await collectDeviceFingerprint()
    await api.post(
      '/api/user/device_fingerprint',
      {
        action,
        aff_code: affCode,
        device_fingerprint,
      },
      {
        skipBusinessError: true,
        skipErrorHandler: true,
      }
    )
  } catch {
    // Silent best-effort telemetry
  }
}
