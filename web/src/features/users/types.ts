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
import { z } from 'zod'

import type { AdminPermissionMatrix } from '@/lib/admin-permissions'

// ============================================================================
// User Schema & Types
// ============================================================================

/** User status: 1 = enabled, 2 = disabled, 3+ = other states */
export const userStatusSchema = z.number()
export type UserStatus = z.infer<typeof userStatusSchema>

/** User role: 1 = common user, 10 = admin, 100 = root */
export const userRoleSchema = z.number()
export type UserRole = z.infer<typeof userRoleSchema>

export const userSchema = z.object({
  id: z.number(),
  username: z.string(),
  display_name: z.string(),
  password: z.string().optional(),
  github_id: z.string().optional(),
  oidc_id: z.string().optional(),
  wechat_id: z.string().optional(),
  telegram_id: z.string().optional(),
  email: z.string().optional(),
  quota: z.number(),
  gift_quota: z.number().optional(),
  used_quota: z.number(),
  request_count: z.number(),
  group: z.string(),
  aff_code: z.string().optional(),
  aff_count: z.number().optional(),
  aff_quota: z.number().optional(),
  aff_history_quota: z.number().optional(),
  inviter_id: z.number().optional(),
  linux_do_id: z.string().optional(),
  status: userStatusSchema,
  role: userRoleSchema,
  created_at: z.number().optional(),
  updated_at: z.number().optional(),
  last_login_at: z.number().optional(),
  register_ip: z.string().optional(),
  register_cf_country: z.string().optional(),
  last_login_ip: z.string().optional(),
  last_login_cf_country: z.string().optional(),
  last_fingerprint_hash: z.string().optional(),
  DeletedAt: z.any().nullable().optional(),
  remark: z.string().optional(),
  admin_permissions: z
    .record(z.string(), z.record(z.string(), z.boolean()))
    .optional(),
  admin_audit_reason_rules: z
    .record(z.string(), z.record(z.string(), z.boolean()))
    .optional(),
})
export type User = z.infer<typeof userSchema>

export const userListSchema = z.array(userSchema)

// ============================================================================
// API Request/Response Types
// ============================================================================

/** Generic API response */
export interface ApiResponse<T = unknown> {
  success: boolean
  message?: string
  data?: T
}

export type UserSortBy =
  | 'id'
  | 'username'
  | 'quota'
  | 'group'
  | 'created_at'
  | 'last_login_at'

export type UserSortOrder = 'asc' | 'desc'

export interface GetUsersParams {
  p?: number
  page_size?: number
  sort_by?: UserSortBy
  sort_order?: UserSortOrder
}

export interface GetUsersResponse {
  success: boolean
  message?: string
  data?: {
    items: User[]
    total: number
    page: number
    page_size: number
  }
}

export interface SearchUsersParams {
  keyword?: string
  group?: string
  role?: string
  status?: string
  p?: number
  page_size?: number
  sort_by?: UserSortBy
  sort_order?: UserSortOrder
}

export interface UserFormData {
  username: string
  display_name: string
  password?: string
  role?: number // Only used when creating user
  quota?: number // Only used when updating user
  group?: string // Only used when updating user
  remark?: string // Only used when updating user
  admin_permissions?: AdminPermissionMatrix
  admin_audit_reason_rules?: AdminPermissionMatrix
}

export type ManageUserAction =
  | 'promote'
  | 'promote_finance'
  | 'demote'
  | 'enable'
  | 'disable'
  | 'delete'
  | 'add_quota'
  | 'add_gift_quota'

export type QuotaAdjustMode = 'add' | 'subtract' | 'override'

export interface ManageUserQuotaPayload {
  id: number
  action: 'add_quota' | 'add_gift_quota'
  mode: QuotaAdjustMode
  value: number
}

// ============================================================================
// Dialog Types
// ============================================================================

export type UsersDialogType =
  | 'create'
  | 'update'
  | 'delete'
  | 'invite-lookup'

export interface UserDeviceSnapshot {
  id: number
  user_id: number
  username: string
  role: number
  action: string
  aff_code: string
  client_ip: string
  ip_subnet: string
  cf_ipcountry: string
  cf_ray: string
  is_cloudflare: boolean
  x_forwarded_for: string
  remote_addr: string
  fingerprint_hash: string
  hardware_hash: string
  canvas_hash: string
  webgl_vendor: string
  webgl_renderer: string
  audio_hash: string
  platform: string
  os_version: string
  browser: string
  timezone: string
  screen_resolution: string
  color_depth: number
  device_pixel_ratio: string
  languages: string
  hardware_concurrency: number
  device_memory: string
  max_touch_points: number
  is_webdriver: boolean
  risk_flags: string
  user_agent: string
  device_summary: string
  raw_details_json: string
  created_at: number
}

export interface InviteRiskRecord {
  id: number
  aff_code: string
  inviter_id: number
  inviter_username: string
  invitee_id: number
  invitee_username: string
  register_method: string
  inviter_ip: string
  inviter_subnet: string
  inviter_cf_country: string
  inviter_fingerprint_hash: string
  inviter_hardware_hash: string
  inviter_user_agent: string
  inviter_device_summary: string
  inviter_snapshot_json: string
  invitee_ip: string
  invitee_subnet: string
  invitee_cf_country: string
  invitee_fingerprint_hash: string
  invitee_hardware_hash: string
  invitee_user_agent: string
  invitee_device_summary: string
  invitee_snapshot_json: string
  same_ip: boolean
  same_subnet: boolean
  same_fingerprint: boolean
  same_hardware: boolean
  suspicious_headless: boolean
  risk_level: string
  risk_reasons: string
  created_at: number
}

export interface InviteLookupOwner {
  id: number
  username: string
  display_name: string
  email: string
  role: number
  status: number
  aff_code: string
  aff_count: number
  aff_quota: number
  aff_history_quota: number
  created_at: number
  last_login_at: number
  register_ip: string
  register_cf_country: string
  last_login_ip: string
  last_login_cf_country: string
  last_fingerprint_hash: string
}

export interface LegacyInviteeItem {
  id: number
  username: string
  display_name: string
  status: number
  created_at: number
  register_ip: string
  register_cf_country: string
  last_login_ip: string
  last_login_cf_country: string
  last_fingerprint_hash: string
}

export interface InviteLookupData {
  found: boolean
  owner?: InviteLookupOwner
  owner_latest_device?: UserDeviceSnapshot
  risk_records?: InviteRiskRecord[]
  risk_total?: number
  legacy_invitees?: LegacyInviteeItem[]
}
