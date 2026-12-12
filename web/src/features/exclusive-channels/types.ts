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
import type { Channel } from '@/features/channels/types'
import type { User } from '@/features/users/types'

export interface ChannelExclusiveUpdateRequest {
  group?: string
  allowed_user_ids?: number[]
  allow_bind_users_other_channels?: boolean
  allow_other_users?: boolean
  status?: number
}

export interface EnrichedChannel extends Channel {
  allowedUserIds: number[]
  allowBindUsersOtherChannels: boolean
  allowOtherUsers: boolean
  groupsList: string[]
  isExclusive: boolean
}

export type UserChannelBindingInfo = {
  user: User
  exclusiveChannels: EnrichedChannel[]
}

export interface GroupIncomeItem {
  group: string
  today_quota: number
  today_income: number
}

export interface SourceModelCostRule {
  group: string // '*' for all groups under this source, or specific group name
  models: string[]
  mode: 'per_call' | 'per_token' | 'ratio'
  price?: number // used when mode === 'per_call' ($/call)
  input_price?: number // used when mode === 'per_token' ($/1M input tokens)
  output_price?: number // used when mode === 'per_token' ($/1M output tokens)
  cost_ratio?: number // used when mode === 'ratio' (model independent ratio x)
  cache_read_ratio?: number // optional cache read discount ratio (e.g. 0.1)
  cache_create_ratio?: number // optional cache creation ratio (e.g. 1.25)
}

export interface SourceChannelBrief {
  id: number
  name: string
  group: string
  status: number
  priority: number
  weight: number
  channel_ratio: number
  today_quota: number
  today_income: number
  today_estimated_cost?: number
  today_gross_profit?: number
  today_gross_margin?: number
}

export interface UpstreamRemoteModelPricing {
  model_name: string
  display_name?: string
  description?: string
  vendor_name?: string
  tags?: string
  quota_type: number // 0 = 按量(token), 1 = 按次(per-call)
  billing_mode?: string // "classic" | "tiered_expr" | "group_rule" | "v1_models"
  billing_expr?: string
  billing_expr_summary?: string
  model_ratio?: number
  completion_ratio?: number
  cache_ratio?: number
  create_cache_ratio?: number
  image_ratio?: number
  audio_ratio?: number
  audio_completion_ratio?: number
  model_price?: number
  raw_call_price?: number
  effective_call_price?: number
  raw_input_price?: number
  raw_output_price?: number
  raw_cache_read_price?: number
  raw_cache_write_price?: number
  effective_input_price?: number
  effective_output_price?: number
  effective_cache_read?: number
  effective_cache_write?: number
  effective_cache_read_price?: number
  effective_cache_write_price?: number
  supported_endpoint_types?: string[]
  aliases?: string[]
  model_note?: string
  media_resolution_ratios?: Record<string, number>
  media_feature_ratios?: Record<string, number>
  media_capabilities?: string[]
  price_source?: string
}

export interface UpstreamRemoteGroupInfo {
  group_name: string
  group_id?: number
  description?: string
  raw_ratio: number
  effective_ratio: number
  previous_ratio?: number
  ratio_changed?: boolean
  ratio_changed_at?: number
  token_id?: number
  token_name?: string
  api_key?: string
  key_auto_created?: boolean
  is_user_accessible?: boolean
  account_verified?: boolean
  model_count?: number
  models?: UpstreamRemoteModelPricing[]
  updated_at?: number
}

export interface UpstreamRatioChangeAlert {
  id: string
  base_url?: string
  group_name: string
  old_ratio?: number
  new_ratio?: number
  old_raw_ratio?: number
  new_raw_ratio?: number
  old_effective_ratio?: number
  new_effective_ratio?: number
  old_eff_ratio?: number
  new_eff_ratio?: number
  detected_at: number
  acknowledged?: boolean
}

export interface UpstreamSourceDTO {
  base_url: string
  display_base_url: string
  merged_base_urls?: string[]
  dashboard_url?: string
  upstream_username?: string
  upstream_password?: string
  upstream_user_id?: string
  upstream_access_token?: string
  upstream_platform?: string
  cost_discount_scale?: number
  upstream_balance?: number
  upstream_raw_balance?: number
  upstream_used_quota?: number
  upstream_updated_at?: number
  created_at?: number
  wechat_name: string
  channel_count: number
  enabled_channel_count: number
  channel_ids: number[]
  channel_names: string[]
  channels?: SourceChannelBrief[]
  groups: string[]
  group_channel_counts?: Record<string, number>
  group_models?: Record<string, string[]>
  group_customer_ratios?: Record<string, number>
  channel_ratio: number
  default_cost_ratio?: number
  group_cost_ratios?: Record<string, number>
  channel_cost_ratios?: Record<number, number>
  model_cost_rules?: SourceModelCostRule[]
  cost_tier: number
  models: string[]
  model_prices: Record<string, number>
  today_quota?: number
  today_income?: number
  today_estimated_cost?: number
  today_gross_profit?: number
  today_gross_margin?: number
  configured_gross_margin?: number
  upstream_groups?: UpstreamRemoteGroupInfo[]
  upstream_group_count?: number
  ratio_change_alerts?: UpstreamRatioChangeAlert[]
  group_incomes?: Record<string, GroupIncomeItem>
}

export interface SyncUpstreamGroupsResponse {
  base_url: string
  dashboard_url: string
  platform: string
  cost_discount_scale: number
  groups: UpstreamRemoteGroupInfo[]
  alerts: UpstreamRatioChangeAlert[]
  created_keys_count: number
  changed_ratios_count: number
  synced_at: number
}

export interface ChannelIncomeItem {
  channel_id: number
  today_quota: number
  today_income: number
}

export interface ChannelTodayIncomeResponse {
  incomes: Record<number, ChannelIncomeItem>
  channel_group_incomes?: Record<number, Record<string, GroupIncomeItem>>
  total_quota: number
  total_income: number
  next_update_at: number
  interval_minutes: number
}

export interface UpdateUpstreamSourceRequest {
  base_url: string
  wechat_name?: string
  dashboard_url?: string
  upstream_username?: string
  upstream_password?: string
  upstream_user_id?: string
  upstream_access_token?: string
  upstream_platform?: string
  cost_discount_scale?: number
  upstream_balance?: number
  upstream_used_quota?: number
  channel_ratio?: number
  default_cost_ratio?: number
  group_cost_ratios?: Record<string, number>
  channel_cost_ratios?: Record<number, number>
  channel_statuses?: Record<number, number>
  model_cost_rules?: SourceModelCostRule[]
  group?: string
  apply_group_to_all_channels?: boolean
  cost_tier?: number
  model_prices?: Record<string, number>
}

export interface ProbeUpstreamSourceRequest {
  base_url: string
  dashboard_url?: string
  upstream_username?: string
  upstream_password?: string
  upstream_user_id?: string
  upstream_access_token?: string
  upstream_platform?: string
  cost_discount_scale?: number
}

export interface ProbeUpstreamSourceResponse {
  base_url: string
  dashboard_url: string
  platform: string
  balance_updated?: boolean
  upstream_balance?: number
  upstream_raw_balance?: number
  upstream_used_quota?: number
  upstream_updated_at?: number
  created_at?: number
  detected_group_ratios?: Record<string, number>
  detected_model_call_prices?: Record<string, number>
  cost_discount_scale?: number
}
