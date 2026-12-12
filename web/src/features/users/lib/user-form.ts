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

import {
  type PermissionCatalog,
  type AdminPermissionMatrix,
  normalizeAdminPermissions,
} from '@/lib/admin-permissions'
import { quotaUnitsToDollars } from '@/lib/format'
import { ROLE } from '@/lib/roles'

import { DEFAULT_GROUP } from '../constants'
import { type UserFormData, type User, type UserModelPriceRule, type UserChannelModelRule, type UserPerCallThresholdRule } from '../types'

// ============================================================================
// Form Schema
// ============================================================================

export const userModelPriceRuleSchema = z.object({
  group: z.string().min(1),
  models: z.array(z.string()).min(1),
  price: z.number().min(0),
})

export const userChannelModelRuleSchema = z.object({
  channel_id: z.number().int().positive(),
  models: z.array(z.string()).min(1),
  group: z.string().optional(),
  remark: z.string().optional(),
})

export const userPerCallThresholdRuleSchema = z.object({
  models: z.array(z.string()).min(1),
  min_input_tokens: z.number().int().min(0),
})

export const userFormSchema = z.object({
  username: z.string().min(1, 'Username is required'),
  display_name: z.string().optional(),
  password: z.string().optional(),
  role: z.number().optional(),
  quota_dollars: z.number().min(0).optional(),
  group: z.string().optional(),
  user_group_ratios: z.record(z.string(), z.number().min(0)).optional(),
  user_model_price_rules: z.array(userModelPriceRuleSchema).optional(),
  disabled_groups: z.array(z.string()).optional(),
  user_group_channels: z.record(z.string(), z.array(z.number())).optional(),
  user_channel_model_rules: z.array(userChannelModelRuleSchema).optional(),
  user_per_call_thresholds: z.array(userPerCallThresholdRuleSchema).optional(),
  remark: z.string().optional(),
  admin_permissions: z
    .record(z.string(), z.record(z.string(), z.boolean()))
    .optional(),
})

export type UserFormValues = z.infer<typeof userFormSchema>

// ============================================================================
// Form Defaults
// ============================================================================

export const USER_FORM_DEFAULT_VALUES: UserFormValues = {
  username: '',
  display_name: '',
  password: '',
  role: 1, // Default to common user
  quota_dollars: 0,
  group: DEFAULT_GROUP,
  user_group_ratios: {},
  user_model_price_rules: [],
  disabled_groups: [],
  user_group_channels: {},
  user_channel_model_rules: [],
  user_per_call_thresholds: [],
  remark: '',
  // Filled against the backend catalog at render time; see UsersMutateDrawer.
  admin_permissions: {},
}

// ============================================================================
// Helper Parsers
// ============================================================================

export function parseUserGroupChannels(
  setting?: string
): Record<string, number[]> {
  if (!setting) return {}
  try {
    const parsed = typeof setting === 'string' ? JSON.parse(setting) : setting
    const source = parsed?.user_group_channels || {}
    const result: Record<string, number[]> = {}
    for (const [k, v] of Object.entries(source)) {
      if (k && Array.isArray(v)) {
        const ids = v
          .map((id: any) => Number(id))
          .filter((id: number) => Number.isInteger(id) && id > 0)
        if (ids.length > 0) {
          result[k] = ids
        }
      }
    }
    return result
  } catch {
    return {}
  }
}

export function parseUserDisabledGroups(setting?: string): string[] {
  if (!setting) return []
  try {
    const parsed = typeof setting === 'string' ? JSON.parse(setting) : setting
    if (Array.isArray(parsed?.disabled_groups)) {
      return Array.from(
        new Set(
          parsed.disabled_groups
            .map((g: any) => String(g || '').trim())
            .filter(Boolean)
        )
      )
    }
    return []
  } catch {
    return []
  }
}

export function parseUserGroupRatios(setting?: string): Record<string, number> {
  if (!setting) return {}
  try {
    const parsed = typeof setting === 'string' ? JSON.parse(setting) : setting
    const source = parsed?.user_group_ratios || {}
    const result: Record<string, number> = {}
    for (const [k, v] of Object.entries(source)) {
      const num = Number(v)
      if (k && Number.isFinite(num) && num >= 0) {
        result[k] = num
      }
    }
    return result
  } catch {
    return {}
  }
}

export function parseUserModelPriceRules(
  setting?: string,
  fallbackGroup = 'default'
): UserModelPriceRule[] {
  if (!setting) return []
  try {
    const parsed = typeof setting === 'string' ? JSON.parse(setting) : setting
    if (Array.isArray(parsed?.user_model_price_rules)) {
      return parsed.user_model_price_rules
        .map((r: any) => ({
          group: String(r?.group || '').trim(),
          models: Array.from(
            new Set(
              (Array.isArray(r?.models) ? r.models : [])
                .map((m: any) => String(m).trim())
                .filter(Boolean)
            )
          ),
          price: Number(r?.price ?? 0),
        }))
        .filter(
          (r: UserModelPriceRule) =>
            r.group &&
            r.models.length > 0 &&
            Number.isFinite(r.price) &&
            r.price >= 0
        )
    }
    if (parsed?.user_model_prices && typeof parsed.user_model_prices === 'object') {
      return Object.entries(parsed.user_model_prices)
        .map(([m, p]) => ({
          group: fallbackGroup,
          models: [m],
          price: Number(p),
        }))
        .filter((r) => r.models[0] && Number.isFinite(r.price) && r.price >= 0)
    }
    return []
  } catch {
    return []
  }
}

export function parseUserPerCallThresholds(
  setting?: string
): UserPerCallThresholdRule[] {
  if (!setting) return []
  try {
    const parsed = typeof setting === 'string' ? JSON.parse(setting) : setting
    if (!Array.isArray(parsed?.user_per_call_thresholds)) return []
    return parsed.user_per_call_thresholds
      .map((r: any) => ({
        models: Array.from(
          new Set(
            (Array.isArray(r?.models) ? r.models : [])
              .map((m: any) => String(m).trim())
              .filter(Boolean)
          )
        ),
        min_input_tokens: Math.max(0, Math.round(Number(r?.min_input_tokens ?? 0))),
      }))
      .filter(
        (r: UserPerCallThresholdRule) =>
          r.models.length > 0 && Number.isFinite(r.min_input_tokens) && r.min_input_tokens >= 0
      )
  } catch {
    return []
  }
}

export function parseUserChannelModelRules(
  setting?: string
): UserChannelModelRule[] {
  if (!setting) return []
  try {
    const parsed = typeof setting === 'string' ? JSON.parse(setting) : setting
    if (Array.isArray(parsed?.user_channel_model_rules)) {
      return parsed.user_channel_model_rules
        .filter(
          (r: any) =>
            r &&
            typeof r.channel_id === 'number' &&
            r.channel_id > 0 &&
            Array.isArray(r.models) &&
            r.models.length > 0
        )
        .map((r: any) => ({
          channel_id: Number(r.channel_id),
          models: Array.from(
            new Set(
              r.models.map((m: any) => String(m).trim()).filter(Boolean)
            )
          ),
          group: r.group ? String(r.group).trim() : undefined,
          remark: r.remark ? String(r.remark).trim() : undefined,
        }))
    }
    return []
  } catch {
    return []
  }
}

// ============================================================================
// Form Data Transformation
// ============================================================================

/**
 * Transform form data to API payload
 */
export function transformFormDataToPayload(
  data: UserFormValues,
  userId?: number,
  catalog?: PermissionCatalog
): UserFormData & { id?: number } {
  const payload: UserFormData & { id?: number } = {
    username: data.username,
    display_name: data.display_name || data.username,
    password: data.password || undefined,
  }

  const role = userId === undefined ? data.role || 1 : (data.role ?? 0)

  // Only send the permission matrix when the target is an admin and the catalog
  // is available; without the catalog we cannot build a full matrix, so we omit
  // the field (the backend then leaves existing permissions untouched).
  if (role >= ROLE.ADMIN && catalog) {
    payload.admin_permissions = normalizeAdminPermissions(
      data.admin_permissions as AdminPermissionMatrix | undefined,
      catalog
    )
  }

  // For create: only send required fields
  if (userId === undefined) {
    payload.role = role
  } else {
    // For update: quota is adjusted atomically via /api/user/manage, not sent here
    payload.group = data.group
    payload.user_group_ratios = data.user_group_ratios
    payload.user_model_price_rules = data.user_model_price_rules
    payload.disabled_groups = data.disabled_groups
    payload.user_group_channels = data.user_group_channels
    payload.user_channel_model_rules = data.user_channel_model_rules
    payload.user_per_call_thresholds = data.user_per_call_thresholds
    payload.remark = data.remark || undefined
    payload.id = userId
  }

  return payload
}

/**
 * Transform user data to form defaults. The admin permission matrix is passed
 * through as-is (the backend already returns a full matrix); it is filled against
 * the catalog at render time in UsersMutateDrawer.
 */
export function mergeAndSortPriceRules<
  T extends { group: string; models: string[]; price: number },
>(rules: T[]): T[] {
  const map = new Map<string, T>()
  for (const rule of rules) {
    const group = (rule.group || '').trim()
    const price = Number(rule.price)
    if (!group || !Number.isFinite(price) || price < 0) continue
    const key = `${group}::${Number(price.toFixed(8))}`
    const existing = map.get(key)
    if (existing) {
      const seen = new Set(existing.models)
      for (const m of rule.models || []) {
        const trimmed = m.trim()
        if (trimmed && !seen.has(trimmed)) {
          existing.models.push(trimmed)
          seen.add(trimmed)
        }
      }
    } else {
      const deduped: string[] = []
      const seen = new Set<string>()
      for (const m of rule.models || []) {
        const trimmed = m.trim()
        if (trimmed && !seen.has(trimmed)) {
          deduped.push(trimmed)
          seen.add(trimmed)
        }
      }
      if (deduped.length > 0) {
        map.set(key, {
          ...rule,
          group,
          models: deduped,
          price,
        })
      }
    }
  }
  return Array.from(map.values()).sort((a, b) => {
    const g = a.group.localeCompare(b.group, 'zh-CN')
    if (g !== 0) return g
    return a.price - b.price
  })
}

export function transformUserToFormDefaults(user: User): UserFormValues {
  const groups = (user.group || DEFAULT_GROUP)
    .split(',')
    .map((g) => g.trim())
    .filter(Boolean)
  const groupRatios = parseUserGroupRatios(user.setting)
  const priceRules = mergeAndSortPriceRules(
    parseUserModelPriceRules(user.setting, groups[0] || 'default')
  )
  const disabledGroups = parseUserDisabledGroups(user.setting)
  const groupChannels = parseUserGroupChannels(user.setting)
  const channelModelRules = parseUserChannelModelRules(user.setting)
  const perCallThresholds = parseUserPerCallThresholds(user.setting)

  return {
    username: user.username,
    display_name: user.display_name,
    password: '',
    role: user.role,
    quota_dollars: quotaUnitsToDollars(user.quota),
    group: user.group || DEFAULT_GROUP,
    user_group_ratios: groupRatios,
    user_model_price_rules: priceRules,
    disabled_groups: disabledGroups,
    user_group_channels: groupChannels,
    user_channel_model_rules: channelModelRules,
    user_per_call_thresholds: perCallThresholds,
    remark: user.remark || '',
    admin_permissions: user.admin_permissions ?? {},
  }
}
