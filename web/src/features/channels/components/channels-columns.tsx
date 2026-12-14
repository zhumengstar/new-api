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
/* eslint-disable react-refresh/only-export-components */
import { useQuery, useQueryClient } from '@tanstack/react-query'
import type { ColumnDef } from '@tanstack/react-table'
import {
  AlertTriangle,
  Check,
  ChevronDown,
  ChevronRight,
  ExternalLink,
  ListOrdered,
  Pencil,
  Shuffle,
  SlidersHorizontal,
  X,
} from 'lucide-react'
import { useState, useMemo, useContext, useEffect, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { BadgeListCell } from '@/components/data-table'
import { GroupBadge } from '@/components/group-badge'
import { ProviderBadge } from '@/components/provider-badge'
import { StatusBadge, type StatusBadgeProps } from '@/components/status-badge'
import { TableId } from '@/components/table-id'
import { TruncatedText } from '@/components/truncated-text'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { usePricingData } from '@/features/pricing/hooks'
import { getChannelSources } from '@/features/exclusive-channels/api'
import { toIntlLocale } from '@/i18n/languages'
import {
  formatCurrencyFromUSD,
  formatQuotaWithCurrency,
  getCurrencyLabel,
} from '@/lib/currency'
import { formatTimestampToDate } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { ROLE } from '@/lib/roles'
import { createServerError } from '@/lib/server-error-message'
import { cn, truncateText } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

import {
  getCodexUsage,
  setChannelBalance,
  updateChannelAdaptiveEnabled,
  updateChannel,
  updateChannelBalance,
} from '../api'
import {
  CHANNEL_SITE_TYPE_OPTIONS,
  CHANNEL_STATUS_CONFIG,
  CHANNEL_TYPE_TASK_PLUGIN,
  MODEL_FETCHABLE_TYPES,
} from '../constants'
import {
  formatRelativeTime,
  formatResponseTime,
  getBalanceVariant,
  getChannelTypeIcon,
  getChannelTypeLabel,
  getChannelSiteTypeLabel,
  getDetectedChannelSiteTypeLabel,
  getResponseTimeConfig,
  isMultiKeyChannel,
  parseModelsList,
  parseGroupsList,
  sortGroupsByRatio,
  parseChannelSettings,
  channelsQueryKeys,
  handleUpdateChannelField,
  handleUpdateTagField,
  createChannelFieldUpdateScheduler,
  isTagAggregateRow,
  type TagRow,
} from '../lib'
import { parseUpstreamUpdateMeta } from '../lib/upstream-update-utils'
import type { Channel } from '../types'
import { ChannelRowActionsLayoutContext } from './channel-row-actions-context'
import { TaskPluginChannelBadge } from './channel-type-badge'
import { useChannels } from './channels-provider'
import { DataTableRowActions } from './data-table-row-actions'
import { DataTableTagRowActions } from './data-table-tag-row-actions'
import {
  CodexUsageDialog,
  type CodexUsageDialogData,
} from './dialogs/codex-usage-dialog'
import { NumericSpinnerInput } from './numeric-spinner-input'

const SENSITIVE_MASK = '••••'

const DEFAULT_CHANNEL_BASE_URLS: Record<number, string> = {
  1: 'api.openai.com',
  2: 'oa.api2d.net',
  4: 'localhost:11434',
  5: 'api.openai-sb.com',
  6: 'api.openaimax.com',
  7: 'api.ohmygpt.com',
  9: 'api.caipacity.com',
  10: 'api.aiproxy.io',
  12: 'api.api2gpt.com',
  13: 'api.aigc2d.com',
  14: 'api.anthropic.com',
  15: 'aip.baidubce.com',
  16: 'open.bigmodel.cn',
  17: 'dashscope.aliyuncs.com',
  19: 'api.360.cn',
  20: 'openrouter.ai',
  21: 'api.aiproxy.io',
  22: 'fastgpt.run',
  23: 'hunyuan.tencentcloudapi.com',
  24: 'generativelanguage.googleapis.com',
  25: 'api.moonshot.cn',
  26: 'open.bigmodel.cn',
  27: 'api.perplexity.ai',
  31: 'api.lingyiwanwu.com',
  34: 'api.cohere.ai',
  35: 'api.minimax.chat',
  37: 'api.dify.ai',
  38: 'api.jina.ai',
  39: 'api.cloudflare.com',
  40: 'api.siliconflow.cn',
  42: 'api.mistral.ai',
  43: 'api.deepseek.com',
  44: 'api.moka.ai',
  45: 'ark.cn-beijing.volces.com',
  46: 'qianfan.baidubce.com',
  48: 'api.x.ai',
  49: 'api.coze.cn',
  50: 'api.klingai.com',
  51: 'visual.volcengineapi.com',
  52: 'api.vidu.cn',
  53: 'llm.submodel.ai',
  54: 'ark.cn-beijing.volces.com',
  55: 'api.openai.com',
  56: 'api.replicate.com',
  57: 'chatgpt.com',
}

export function getChannelHostOrAddress(channel: Channel): string | null {
  const baseUrl = channel.base_url?.trim()
  if (baseUrl) {
    try {
      const url = baseUrl.includes('://') ? new URL(baseUrl) : new URL(`http://${baseUrl}`)
      if (url.host) return url.host
    } catch {
      const match = baseUrl.match(/^(?:https?:\/\/)?([^\/\s?#]+)/i)
      if (match && match[1]) return match[1]
    }
  }

  const name = channel.name?.trim()
  if (name) {
    const urlMatch = name.match(/https?:\/\/([^\/\s,;]+)/i)
    if (urlMatch && urlMatch[1]) {
      return urlMatch[1]
    }
    const ipMatch = name.match(/\b(?:\d{1,3}\.){3}\d{1,3}(?::\d+)?\b/)
    if (ipMatch && ipMatch[0]) {
      return ipMatch[0]
    }
  }

  if (channel.type && DEFAULT_CHANNEL_BASE_URLS[channel.type]) {
    return DEFAULT_CHANNEL_BASE_URLS[channel.type]
  }

  return null
}

function parseIonetMeta(otherInfo: string | null | undefined): null | {
  source?: string
  deployment_id?: string
} {
  if (!otherInfo) {
    return null
  }
  try {
    const parsed = JSON.parse(otherInfo)
    if (parsed && typeof parsed === 'object') {
      return parsed
    }
  } catch {
    return null
  }
  return null
}

function AdaptiveRoutingCell({ channel }: { channel: Channel }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [isSaving, setIsSaving] = useState(false)

  if (isTagAggregateRow(channel)) {
    return <span className='text-muted-foreground text-xs'>-</span>
  }

  const evaluatedAt = channel.adaptive_last_evaluated_at
    ? formatTimestampToDate(channel.adaptive_last_evaluated_at)
    : t('Never')
  const appliedAt = channel.adaptive_last_applied_at
    ? formatTimestampToDate(channel.adaptive_last_applied_at)
    : t('Never')
  const rawReason = channel.adaptive_last_reason?.trim() || ''
  const reason = rawReason
    ? rawReason
        .split(';')
        .map((item) => {
          const marker = 'contains non-adaptive channel'
          if (item.includes(marker)) {
            return t('Adaptive routing blocked by non-adaptive channels')
          }
          return item.trim()
        })
        .filter(Boolean)
        .filter((item, index, items) => items.indexOf(item) === index)
        .join('; ')
    : t('No update')

  const handleChange = async (enabled: boolean) => {
    if (enabled === channel.adaptive_enabled || isSaving) return
    setIsSaving(true)
    try {
      const response = await updateChannelAdaptiveEnabled(channel.id, enabled)
      if (!response.success) {
        throw new Error(response.message || t('Failed to update channel'))
      }
      toast.success(t('Channel updated successfully'))
      await queryClient.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
    } catch (error) {
      toast.error(
        error instanceof Error ? error.message : t('Failed to update channel')
      )
    } finally {
      setIsSaving(false)
    }
  }

  return (
    <TooltipProvider>
      <Tooltip>
        <TooltipTrigger
          render={
            <span
              className='inline-flex items-center'
              onClick={(event) => event.stopPropagation()}
              onPointerDown={(event) => event.stopPropagation()}
            >
              <Switch
                size='sm'
                checked={channel.adaptive_enabled}
                disabled={isSaving}
                aria-label={t('Adaptive routing')}
                onCheckedChange={(checked) => void handleChange(!!checked)}
              />
            </span>
          }
        />
        <TooltipContent side='top' className='max-w-sm'>
          <div className='space-y-1 text-xs'>
            <p>
              {channel.adaptive_enabled ? t('Enabled') : t('Disabled')}
            </p>
            {channel.adaptive_enabled && (
              <>
                <p>
                  {t('Last Evaluated')}: {evaluatedAt}
                </p>
                <p>
                  {t('Last Applied')}: {appliedAt}
                </p>
                <p className='break-words'>{reason}</p>
              </>
            )}
          </div>
        </TooltipContent>
      </Tooltip>
    </TooltipProvider>
  )
}

/**
 * Upstream update tags (+N / -N) shown on channel name for model-fetchable channels
 */
function UpstreamUpdateTags({ channel }: { channel: Channel }) {
  const { upstream, setCurrentRow } = useChannels()
  if (!MODEL_FETCHABLE_TYPES.has(channel.type)) {
    return null
  }

  const meta = parseUpstreamUpdateMeta(channel.settings)
  if (!meta.enabled) {
    return null
  }

  const addCount = meta.pendingAddModels.length
  const removeCount = meta.pendingRemoveModels.length
  if (addCount === 0 && removeCount === 0) {
    return null
  }

  return (
    <div className='flex items-center gap-0.5'>
      {addCount > 0 && (
        <StatusBadge
          label={`+${addCount}`}
          variant='success'
          size='sm'
          copyable={false}
          className='cursor-pointer'
          onClick={(e: React.MouseEvent) => {
            e.stopPropagation()
            setCurrentRow(channel)
            upstream.openModal(
              channel,
              meta.pendingAddModels,
              meta.pendingRemoveModels,
              'add'
            )
          }}
        />
      )}
      {removeCount > 0 && (
        <StatusBadge
          label={`-${removeCount}`}
          variant='danger'
          size='sm'
          copyable={false}
          className='cursor-pointer'
          onClick={(e: React.MouseEvent) => {
            e.stopPropagation()
            setCurrentRow(channel)
            upstream.openModal(
              channel,
              meta.pendingAddModels,
              meta.pendingRemoveModels,
              'remove'
            )
          }}
        />
      )}
    </div>
  )
}

/**
 * Priority cell component with inline editing
 */
function PriorityCell({ channel }: { channel: Channel }) {
  if (isTagAggregateRow(channel)) {
    return <TagPriorityCell channel={channel} />
  }

  return (
    <div>
      <ChannelFieldCell
        channelId={channel.id}
        value={channel.priority}
        field='priority'
        min={0}
      />
    </div>
  )
}

function TagPriorityCell({ channel }: { channel: TagRow }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const priority = channel.priority
  const [confirmOpen, setConfirmOpen] = useState(false)
  const [pendingValue, setPendingValue] = useState<number | null>(null)
  const tag = channel.tag || ''
  const channelCount = channel.children?.length || 0

  return (
    <>
      <NumericSpinnerInput
        value={priority ?? 0}
        onChange={(value) => {
          setPendingValue(value)
          setConfirmOpen(true)
        }}
        min={-999}
      />
      <ConfirmDialog
        open={confirmOpen}
        onOpenChange={setConfirmOpen}
        title={t('Confirm Batch Update')}
        desc={t(
          'This will update the priority to {{value}} for all {{count}} channel(s) with tag "{{tag}}". Continue?',
          { value: pendingValue, count: channelCount, tag }
        )}
        confirmText={t('Update')}
        handleConfirm={() => {
          if (pendingValue !== null) {
            handleUpdateTagField(tag, 'priority', pendingValue, queryClient)
          }
          setConfirmOpen(false)
        }}
      />
    </>
  )
}

function ChannelFieldCell({
  channelId,
  value,
  field,
  min,
  max,
}: {
  channelId: number
  value: number | null | undefined
  field: 'priority' | 'weight' | 'name'
  min: number
  max?: number
}) {
  const queryClient = useQueryClient()
  const fieldUpdateScheduler = useMemo(
    () =>
      createChannelFieldUpdateScheduler((nextValue) => {
        void handleUpdateChannelField(channelId, field, nextValue, queryClient)
      }),
    [channelId, field, queryClient]
  )

  useEffect(() => () => fieldUpdateScheduler.flush(), [fieldUpdateScheduler])

  return (
    <NumericSpinnerInput
      value={value ?? 0}
      onChange={fieldUpdateScheduler.schedule}
      onCommit={fieldUpdateScheduler.flush}
      min={min}
      max={max}
    />
  )
}

function ContactCell({ channel }: { channel: Channel }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [editing, setEditing] = useState(false)
  const [value, setValue] = useState(channel.contact)
  const inputRef = useRef<HTMLInputElement>(null)

  useEffect(() => {
    setValue(channel.contact)
  }, [channel.contact])

  const commit = () => {
    const nextContact = value.trim()
    setEditing(false)
    if (nextContact === channel.contact) return
    void handleUpdateChannelField(
      channel.id,
      'contact',
      nextContact,
      queryClient
    )
  }

  if (editing) {
    return (
      <input
        ref={inputRef}
        aria-label={t('Contact')}
        className='border-input bg-background focus-visible:border-ring focus-visible:ring-ring/30 h-7 w-full rounded-md border px-2 text-xs outline-none focus-visible:ring-2'
        value={value}
        onChange={(event) => setValue(event.target.value)}
        onBlur={commit}
        onKeyDown={(event) => {
          if (event.key === 'Enter') commit()
          if (event.key === 'Escape') {
            setValue(channel.contact)
            setEditing(false)
          }
        }}
        autoFocus
      />
    )
  }

  return (
    <button
      type='button'
      className='hover:bg-muted focus-visible:border-ring focus-visible:ring-ring/30 flex h-7 w-full min-w-0 items-center rounded-md px-2 text-left text-xs transition-colors outline-none focus-visible:ring-2'
      onClick={() => {
        setEditing(true)
        requestAnimationFrame(() => inputRef.current?.focus())
      }}
      title={t('Edit contact')}
    >
      <span className='truncate'>
        {value || <span className='text-muted-foreground'>-</span>}
      </span>
    </button>
  )
}

export function NameCell({
  channel,
  sensitiveVisible,
}: {
  channel: Channel
  sensitiveVisible: boolean
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [editing, setEditing] = useState(false)
  const [value, setValue] = useState(channel.name)
  const inputRef = useRef<HTMLInputElement>(null)

  useEffect(() => {
    const cleanName =
      channel.base_url?.trim()?.replace(/\/+$/, '') || channel.name
    setValue(cleanName)
  }, [channel.name, channel.base_url])

  const commit = () => {
    const nextName = value.trim()
    setEditing(false)
    if (!nextName || nextName === channel.name) {
      setValue(channel.name)
      return
    }
    void handleUpdateChannelField(channel.id, 'name', nextName, queryClient)
  }

  if (!sensitiveVisible) {
    return (
      <TruncatedText
        text={SENSITIVE_MASK}
        className='font-medium'
        maxWidth='max-w-full'
      />
    )
  }

  if (editing) {
    return (
      <input
        ref={inputRef}
        aria-label={t('Name')}
        className='bg-background h-8 w-full rounded border px-2 text-sm'
        value={value}
        onChange={(event) => setValue(event.target.value)}
        onBlur={commit}
        onKeyDown={(event) => {
          if (event.key === 'Enter') commit()
          if (event.key === 'Escape') {
            setValue(channel.name)
            setEditing(false)
          }
        }}
        autoFocus
      />
    )
  }

  const siteURL = channel.base_url?.trim()
  const canOpenSite = Boolean(siteURL && /^https?:\/\//i.test(siteURL))
  const isNoBalance = channel.upstream_no_balance === true
  const noBalanceReason = channel.upstream_no_balance_reason?.trim()

  return (
    <div className='flex min-w-0 items-center gap-1'>
      <button
        type='button'
        aria-label={`${t('Edit')} ${t('Name')}`}
        className='hover:bg-muted/50 min-w-0 flex-1 rounded px-1 py-1 text-left'
        onClick={() => {
          setEditing(true)
          requestAnimationFrame(() => inputRef.current?.focus())
        }}
        title={
          isNoBalance
            ? `上游无余额（实时日志评估）${noBalanceReason ? `：${noBalanceReason}` : ''}`
            : `${t('Edit')} ${t('Name')}`
        }
      >
        <TruncatedText
          text={value}
          className={
            isNoBalance
              ? 'font-semibold text-red-600 dark:text-red-400'
              : 'font-medium'
          }
          maxWidth='max-w-full'
        />
      </button>
      {canOpenSite && (
        <TooltipProvider delay={100}>
          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  variant='ghost'
                  size='icon'
                  className='h-6 w-6 shrink-0'
                  aria-label={t('Open')}
                  onClick={(event) => {
                    event.stopPropagation()
                    window.open(siteURL, '_blank', 'noopener,noreferrer')
                  }}
                >
                  <ExternalLink className='h-3.5 w-3.5' />
                </Button>
              }
            />
            <TooltipContent side='top'>{t('Open')}</TooltipContent>
          </Tooltip>
        </TooltipProvider>
      )}
    </div>
  )
}

export function SiteTypeCell({ channel }: { channel: Channel }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [editing, setEditing] = useState(false)
  const selectRef = useRef<HTMLSelectElement>(null)
  const configuredOption = CHANNEL_SITE_TYPE_OPTIONS.find(
    (option) => option.value === (channel.site_type || '')
  )
  const siteTypeLabel = channel.site_type
    ? t(configuredOption?.label || 'Unknown')
    : getChannelSiteTypeLabel(channel.type) || t('Auto detect (default)')

  if (editing) {
    return (
      <select
        ref={selectRef}
        aria-label={t('Site Type')}
        className='border-input bg-background focus-visible:border-ring focus-visible:ring-ring/30 h-7 w-full min-w-0 rounded-md border px-2 text-xs outline-none focus-visible:ring-2'
        value={channel.site_type || ''}
        onBlur={() => setEditing(false)}
        onChange={(event) => {
          setEditing(false)
          void handleUpdateChannelField(
            channel.id,
            'site_type',
            event.target.value || null,
            queryClient
          )
        }}
        onKeyDown={(event) => {
          if (event.key === 'Escape') {
            setEditing(false)
          }
        }}
        autoFocus
      >
        {CHANNEL_SITE_TYPE_OPTIONS.map((option) => (
          <option key={option.value} value={option.value}>
            {t(option.label)}
          </option>
        ))}
      </select>
    )
  }

  return (
    <button
      type='button'
      aria-label={`${t('Edit')} ${t('Site Type')}`}
      className='border-input bg-muted/40 hover:bg-muted focus-visible:border-ring focus-visible:ring-ring/30 inline-flex h-7 w-full min-w-0 items-center gap-1 rounded-md border px-2 text-xs font-medium transition-colors outline-none focus-visible:ring-2'
      onClick={() => {
        setEditing(true)
        requestAnimationFrame(() => selectRef.current?.focus())
      }}
      title={`${t('Edit')} ${t('Site Type')}`}
    >
      <span className='truncate'>{siteTypeLabel}</span>
      <ChevronDown
        className='text-muted-foreground size-3 shrink-0'
        aria-hidden
      />
    </button>
  )
}

/**
 * Weight cell component with inline editing
 */
function WeightCell({ channel }: { channel: Channel }) {
  if (isTagAggregateRow(channel)) {
    return <TagWeightCell channel={channel} />
  }

  return (
    <ChannelFieldCell
      channelId={channel.id}
      value={channel.weight}
      field='weight'
      min={0}
    />
  )
}

function TagWeightCell({ channel }: { channel: TagRow }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const weight = channel.weight
  const [confirmOpen, setConfirmOpen] = useState(false)
  const [pendingValue, setPendingValue] = useState<number | null>(null)
  const tag = channel.tag || ''
  const channelCount = channel.children?.length || 0

  return (
    <>
      <NumericSpinnerInput
        value={weight ?? 0}
        onChange={(value) => {
          setPendingValue(value)
          setConfirmOpen(true)
        }}
        min={0}
      />
      <ConfirmDialog
        open={confirmOpen}
        onOpenChange={setConfirmOpen}
        title={t('Confirm Batch Update')}
        desc={t(
          'This will update the weight to {{value}} for all {{count}} channel(s) with tag "{{tag}}". Continue?',
          { value: pendingValue, count: channelCount, tag }
        )}
        confirmText={t('Update')}
        handleConfirm={() => {
          if (pendingValue !== null) {
            handleUpdateTagField(tag, 'weight', pendingValue, queryClient)
          }
          setConfirmOpen(false)
        }}
      />
    </>
  )
}

/**
 * Inline balance/used values longer than this switch to locale-aware compact
 * notation (e.g. "$28万"); the precise value stays available in the tooltip.
 */
const MAX_INLINE_BALANCE_CHARS = 8

/**
 * Used quota is independent from the site balance, so it keeps its own column
 * after splitting the former combined balance cell.
 */
export function UsedQuotaCell({ channel }: { channel: Channel }) {
  const { t, i18n } = useTranslation()
  const layout = useContext(ChannelRowActionsLayoutContext)
  const { sensitiveVisible } = useChannels()
  const usedQuota = channel.used_quota || 0
  const currencyLabel = getCurrencyLabel()
  const tokenSuffix = currencyLabel === 'Tokens' ? ' Tokens' : ''
  const withSuffix = (value: string) =>
    tokenSuffix && value !== '-' ? `${value}${tokenSuffix}` : value
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const usedFull = withSuffix(
    formatQuotaWithCurrency(usedQuota, {
      digitsLarge: 2,
      digitsSmall: 4,
      abbreviate: true,
      showSymbol: true,
    })
  )
  const usedDisplay =
    usedFull.length > MAX_INLINE_BALANCE_CHARS
      ? withSuffix(
          formatQuotaWithCurrency(usedQuota, {
            compact: true,
            locale: 'en-US',
            showSymbol: true,
          })
        )
      : usedFull
  const usedLabel = `${t('Used:')} ${usedFull}`
  const maskedUsedLabel = `${t('Used:')} ${SENSITIVE_MASK}`

  return (
    <TooltipProvider>
      <Tooltip>
        <TooltipTrigger
          render={
            <StatusBadge
              label={sensitiveVisible ? usedDisplay : SENSITIVE_MASK}
              variant='neutral'
              size='sm'
              copyable={false}
              showDot={false}
              className='-ml-1.5 cursor-help'
            />
          }
        />
        <TooltipContent>
          <p>{sensitiveVisible ? usedLabel : maskedUsedLabel}</p>
        </TooltipContent>
      </Tooltip>
    </TooltipProvider>
  )
}

/**
 * Site balance remains an explicit, on-demand query. It is not inferred from
 * quota usage or the upstream model ratio snapshot.
 */
export function SiteBalanceCell({ channel }: { channel: Channel }) {
  const { t, i18n } = useTranslation()
  const layout = useContext(ChannelRowActionsLayoutContext)
  const { sensitiveVisible, setCurrentRow, setOpen } = useChannels()
  const queryClient = useQueryClient()
  const isTagRow = isTagAggregateRow(channel)
  const balance = channel.balance || 0
  const hasSiteBalance = channel.balance_updated_time > 0
  const [isUpdating, setIsUpdating] = useState(false)
  const [isEditingBalance, setIsEditingBalance] = useState(false)
  const [editBalanceValue, setEditBalanceValue] = useState('')
  const [isSavingBalance, setIsSavingBalance] = useState(false)
  const [codexUsageOpen, setCodexUsageOpen] = useState(false)
  const [codexUsageResponse, setCodexUsageResponse] =
    useState<CodexUsageDialogData | null>(null)
  const currencyLabel = getCurrencyLabel()
  const tokenSuffix = currencyLabel === 'Tokens' ? ' Tokens' : ''
  const withSuffix = (value: string) =>
    tokenSuffix && value !== '-' ? `${value}${tokenSuffix}` : value

  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const balanceFormatOptions = {
    digitsLarge: 2,
    digitsSmall: 4,
    abbreviate: false,
    showSymbol: true,
  } as const
  const remainingFull = hasSiteBalance
    ? withSuffix(formatCurrencyFromUSD(balance, balanceFormatOptions))
    : '-'
  const remainingDisplay =
    remainingFull.length > MAX_INLINE_BALANCE_CHARS
      ? withSuffix(
          formatCurrencyFromUSD(balance, {
            compact: true,
            locale: 'en-US',
            showSymbol: true,
          })
        )
      : remainingFull
  const remainingLabel = `${t('Remaining:')} ${remainingFull}`
  const maskedRemainingLabel = `${t('Remaining:')} ${SENSITIVE_MASK}`

  if (isTagRow) {
    return <span className='text-muted-foreground text-xs'>-</span>
  }

  const variant = hasSiteBalance ? getBalanceVariant(balance) : 'neutral'

  const handleClickUpdate = async () => {
    if (isUpdating) {
      return
    }

    setIsUpdating(true)
    if (channel.type === 57) {
      try {
        const res = await getCodexUsage(channel.id)
        if (!res.success) {
          throw createServerError(res, t('Failed to fetch usage'))
        }
        setCodexUsageResponse(res)
        setCodexUsageOpen(true)
      } catch (error) {
        handleServerError(error, t('Failed to fetch usage'))
      } finally {
        setIsUpdating(false)
      }
      return
    }

    setIsUpdating(false)
    setCurrentRow(channel)
    setOpen('balance-query')
  }
  let remainingBadgeLabel = sensitiveVisible ? remainingDisplay : SENSITIVE_MASK
  if (sensitiveVisible && isUpdating) {
    remainingBadgeLabel = t('Updating...')
  } else if (sensitiveVisible && channel.type === 57) {
    remainingBadgeLabel = t('Account Info')
  }
  let remainingTooltipLabel = remainingLabel
  if (!sensitiveVisible) {
    remainingTooltipLabel = maskedRemainingLabel
  } else if (channel.type === 57) {
    remainingTooltipLabel = t('Click to view Codex usage')
  }
  let remainingBadgeVariant: StatusBadgeProps['variant'] = variant
  if (channel.type === 57) {
    remainingBadgeVariant = 'info'
  } else if (isUpdating) {
    remainingBadgeVariant = 'neutral'
  }

  const handleSaveInlineBalance = async () => {
    const trimmed = editBalanceValue.trim()
    const isClear = trimmed === '' || trimmed === '-'
    const parsed = isClear ? 0 : Number(trimmed)
    if (!isClear && (!Number.isFinite(parsed) || parsed < 0)) {
      toast.error('请输入有效的非负余额数值，或输入 - 设为不计算')
      return
    }
    setIsSavingBalance(true)
    try {
      const res = await setChannelBalance(channel.id, parsed, 'manual', isClear)
      if (!res?.success) {
        throw createServerError(res, t('Failed to update balance'))
      }
      await queryClient.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
      toast.success(
        isClear
          ? '已设为横杆 -（不计算余额，同地址渠道已同步）'
          : '余额已更新（同地址渠道已同步）'
      )
      setIsEditingBalance(false)
    } catch (error) {
      handleServerError(error, t('Failed to update balance'))
    } finally {
      setIsSavingBalance(false)
    }
  }

  return (
    <TooltipProvider>
      {isEditingBalance ? (
        <div className='flex items-center gap-1'>
          <Input
            type='text'
            inputMode='decimal'
            placeholder='金额 或 -'
            aria-label='编辑余额'
            value={editBalanceValue}
            disabled={isSavingBalance}
            autoFocus
            className='h-7 w-20 px-1.5 font-mono text-xs'
            onChange={(e) => setEditBalanceValue(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') {
                e.preventDefault()
                void handleSaveInlineBalance()
              } else if (e.key === 'Escape') {
                e.preventDefault()
                setIsEditingBalance(false)
              }
            }}
          />
          <Button
            type='button'
            variant='ghost'
            size='icon'
            aria-label='保存余额'
            disabled={isSavingBalance}
            className='h-6 w-6 shrink-0 text-emerald-600'
            onClick={() => void handleSaveInlineBalance()}
          >
            <Check className='h-3.5 w-3.5' />
          </Button>
          <Button
            type='button'
            variant='ghost'
            size='icon'
            aria-label='取消编辑余额'
            disabled={isSavingBalance}
            className='h-6 w-6 shrink-0'
            onClick={() => setIsEditingBalance(false)}
          >
            <X className='h-3.5 w-3.5' />
          </Button>
        </div>
      ) : (
        <div className='inline-flex items-center gap-0.5'>
          <Tooltip>
            <TooltipTrigger
              render={
                <StatusBadge
                  label={remainingBadgeLabel}
                  variant={remainingBadgeVariant}
                  size='sm'
                  copyable={false}
                  showDot={false}
                  className='-ml-1.5 cursor-pointer'
                  onClick={handleClickUpdate}
                />
              }
            />
            <TooltipContent>
              <p>{remainingTooltipLabel}</p>
              {channel.type !== 57 && <p>点击编辑余额（日志实时扣减）</p>}
            </TooltipContent>
          </Tooltip>
          {sensitiveVisible && channel.type !== 57 && (
            <Button
              type='button'
              variant='ghost'
              size='icon'
              aria-label='编辑余额'
              title='编辑余额'
              className='text-muted-foreground hover:text-foreground h-5 w-5 shrink-0'
              onClick={(e) => {
                e.stopPropagation()
                setEditBalanceValue(hasSiteBalance ? String(Number(balance.toFixed(4))) : '')
                setIsEditingBalance(true)
              }}
            >
              <Pencil className='h-3 w-3' />
            </Button>
          )}
        </div>
      )}

      <CodexUsageDialog
        open={codexUsageOpen}
        onOpenChange={setCodexUsageOpen}
        channelName={channel.name}
        channelId={channel.id}
        channelDisplayName={sensitiveVisible ? undefined : SENSITIVE_MASK}
        channelDisplayId={sensitiveVisible ? undefined : SENSITIVE_MASK}
        response={codexUsageResponse}
        onRefresh={async () => {
          if (isUpdating) {
            return
          }
          setIsUpdating(true)
          try {
            const res = await getCodexUsage(channel.id)
            if (!res.success) {
              throw createServerError(res, t('Failed to fetch usage'))
            }
            setCodexUsageResponse(res)
          } catch (error) {
            handleServerError(error, t('Failed to fetch usage'))
          } finally {
            setIsUpdating(false)
          }
        }}
        isRefreshing={isUpdating}
      />
    </TooltipProvider>
  )
}

export function ChannelRatioCell({ channel }: { channel: Channel }) {
  const { t, i18n } = useTranslation()
  const queryClient = useQueryClient()
  const initialRatio =
    channel.channel_ratio != null && channel.channel_ratio >= 0
      ? channel.channel_ratio
      : null
  const [currentRatio, setCurrentRatio] = useState(initialRatio)
  const [draft, setDraft] = useState(
    initialRatio === null ? '' : String(initialRatio)
  )
  const [editing, setEditing] = useState(false)
  const [isSaving, setIsSaving] = useState(false)
  const lastPropRatio = useRef(initialRatio)
  const cancelBlur = useRef(false)

  // 检查是否自有号池渠道（无外部成本）
  const isSelfHosted = Boolean(
    channel.base_url?.includes('147.124.216.251') ||
      channel.name?.includes('147.124.216.251') ||
      channel.base_url?.includes('127.0.0.1') ||
      channel.base_url?.includes('localhost')
  )

  // 尝试获取来源档案列表（利用 queryClient 共享缓存）
  const { data: sourcesData } = useQuery({
    queryKey: ['channel-sources-list'],
    queryFn: async () => {
      try {
        const data = await getChannelSources()
        return Array.isArray(data) ? data : []
      } catch {
        return []
      }
    },
    staleTime: 60 * 1000,
  })

  // 计算继承自来源的倍率
  const inheritedSourceRatio = useMemo(() => {
    if (!sourcesData) return null
    const list = Array.isArray(sourcesData) ? sourcesData : []
    const clean = (url?: string) =>
      (url || '').toLowerCase().replace(/^https?:\/\//, '').replace(/\/+$/, '')
    const targetUrl = clean(channel.base_url || channel.name)
    if (!targetUrl) return null
    const matched = list.find(
      (s) =>
        clean(s.base_url) === targetUrl ||
        clean(s.display_base_url) === targetUrl
    )
    return matched?.default_cost_ratio != null && matched.default_cost_ratio >= 0
      ? matched.default_cost_ratio
      : null
  }, [sourcesData, channel.base_url, channel.name])

  useEffect(() => {
    const nextRatio =
      channel.channel_ratio != null && channel.channel_ratio >= 0
        ? channel.channel_ratio
        : null
    if (nextRatio === lastPropRatio.current) return
    lastPropRatio.current = nextRatio
    // eslint-disable-next-line react-hooks/set-state-in-effect
    setCurrentRatio(nextRatio)
    if (!editing) {
      setDraft(nextRatio === null ? '' : String(nextRatio))
    }
  }, [channel.channel_ratio, editing])

  if (isTagAggregateRow(channel)) {
    return <span className='text-muted-foreground text-xs'>-</span>
  }

  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const ratioNumberFormat = new Intl.NumberFormat(locale, {
    maximumSignificantDigits: 6,
    useGrouping: false,
  })

  const hasCustomRatio = currentRatio !== null && currentRatio >= 0

  const commitRatio = async () => {
    if (isSaving) return

    const normalizedDraft = draft.trim().replace(',', '.')
    let nextRatio: number | null = null
    if (normalizedDraft !== '') {
      const parsed = Number(normalizedDraft)
      if (!Number.isFinite(parsed) || parsed < 0 || parsed > 1_000_000) {
        setDraft(currentRatio === null ? '' : String(currentRatio))
        setEditing(false)
        toast.error('成本倍率不能为负数')
        return
      }
      nextRatio = parsed
    }
    if (nextRatio === currentRatio) {
      setEditing(false)
      return
    }

    setIsSaving(true)
    try {
      const response = await updateChannel(channel.id, {
        channel_ratio: nextRatio,
      })
      if (!response.success) {
        throw new Error(response.message || t('Failed to update channel'))
      }
      setCurrentRatio(nextRatio)
      setDraft(nextRatio === null ? '' : String(nextRatio))
      setEditing(false)
      toast.success(
        nextRatio !== null
          ? `渠道 #${channel.id} 独立倍率已成功更新为 ${nextRatio}x`
          : `渠道 #${channel.id} 独立倍率已清除 (继承上游)`
      )
      void queryClient.invalidateQueries({
        queryKey: channelsQueryKeys.lists(),
      })
      void queryClient.invalidateQueries({
        queryKey: ['logs'],
      })
      void queryClient.invalidateQueries({
        queryKey: ['channel-sources-list'],
      })
    } catch (error) {
      toast.error(
        error instanceof Error ? error.message : t('Failed to update channel')
      )
    } finally {
      setIsSaving(false)
    }
  }

  if (editing) {
    return (
      <input
        type='text'
        inputMode='decimal'
        placeholder='0或留空'
        aria-label={t('Channel Ratio')}
        value={draft}
        autoFocus
        disabled={isSaving}
        onChange={(event) => {
          const nextDraft = event.target.value
          if (/^\d*(?:[.,]\d*)?$/.test(nextDraft)) {
            setDraft(nextDraft)
          }
        }}
        onBlur={() => {
          if (cancelBlur.current) {
            cancelBlur.current = false
            return
          }
          void commitRatio()
        }}
        onKeyDown={(event) => {
          if (event.key === 'Enter') {
            event.preventDefault()
            event.currentTarget.blur()
          } else if (event.key === 'Escape') {
            cancelBlur.current = true
            setDraft(currentRatio === null ? '' : String(currentRatio))
            setEditing(false)
          }
        }}
        className='border-input bg-background focus-visible:border-ring focus-visible:ring-ring/30 h-7 w-20 rounded-md border px-2 text-center font-mono text-sm tabular-nums outline-none focus-visible:ring-2'
      />
    )
  }

  let cellDisplay: React.ReactNode
  let tooltipText = ''

  if (hasCustomRatio) {
    cellDisplay = (
      <span
        className={cn(
          'font-semibold',
          currentRatio === 0
            ? 'text-teal-600 dark:text-teal-400'
            : 'text-foreground'
        )}
      >
        {ratioNumberFormat.format(currentRatio!)}x
      </span>
    )
    tooltipText = `渠道 #${channel.id} 独立倍率: ${currentRatio}x${currentRatio === 0 ? ' (0成本/免成本)' : ''} (点击可直接修改)`
  } else if (isSelfHosted) {
    cellDisplay = (
      <span className='inline-flex items-center rounded border border-teal-500/30 bg-teal-500/10 px-1 py-0.5 text-[10.5px] font-medium text-teal-700 dark:text-teal-300'>
        自有
      </span>
    )
    tooltipText = `自有号池渠道 (0外部成本)，点击可配置专属倍率`
  } else if (inheritedSourceRatio !== null) {
    cellDisplay = (
      <span className='inline-flex items-center gap-1 font-mono text-muted-foreground'>
        <span>{ratioNumberFormat.format(inheritedSourceRatio)}x</span>
        <span className='text-[9px] text-violet-500 bg-violet-500/10 px-0.5 rounded'>
          来源
        </span>
      </span>
    )
    tooltipText = `继承上游来源默认倍率: ${inheritedSourceRatio}x (点击可为此渠道配置专属独立倍率)`
  } else {
    cellDisplay = <span className='text-muted-foreground text-xs'>-</span>
    tooltipText = `未配置倍率 (点击可配置专属独立倍率)`
  }

  return (
    <button
      type='button'
      aria-label={`${t('Edit')} ${t('Channel Ratio')}`}
      title={tooltipText}
      disabled={isSaving}
      onClick={() => {
        cancelBlur.current = false
        setDraft(currentRatio === null ? '' : String(currentRatio))
        setEditing(true)
      }}
      className='border-input bg-muted/40 hover:bg-muted focus-visible:border-ring focus-visible:ring-ring/30 inline-flex h-7 min-w-14 cursor-text items-center justify-center rounded-md border px-2 font-mono text-sm tabular-nums transition-colors outline-none focus-visible:ring-2 disabled:cursor-default disabled:opacity-60'
    >
      {cellDisplay}
    </button>
  )
}

/**
 * Generate channels columns configuration
 */
export function useChannelsColumns(
  options: {
    enableSelection?: boolean
  } = {}
): ColumnDef<Channel>[] {
  const { t, i18n } = useTranslation()
  const { sensitiveVisible, setCurrentEditGroup, setOpen } = useChannels()
  const { groupRatio } = usePricingData()
  const currentUser = useAuthStore((s) => s.auth.user)
  const isAdmin = (currentUser?.role ?? 0) >= ROLE.ADMIN
  const enableSelection = options.enableSelection ?? true
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  // The column definitions only depend on the translation function, the active
  // locale, and sensitive-data visibility. Memoizing keeps the array (and every
  // cell renderer reference) stable across unrelated re-renders, so react-table
  // does not invalidate the whole row model on each parent render.
  return useMemo<ColumnDef<Channel>[]>(
    () => [
      // Checkbox column
      ...(enableSelection
        ? [
            {
              id: 'select',
              header: ({ table }) => (
                <Checkbox
                  checked={table.getIsAllPageRowsSelected()}
                  indeterminate={table.getIsSomePageRowsSelected()}
                  onCheckedChange={(value) =>
                    table.toggleAllPageRowsSelected(!!value)
                  }
                  aria-label={t('Select all')}
                />
              ),
              cell: ({ row }) => {
                const isTagRow = isTagAggregateRow(row.original)

                // Don't show checkbox for tag rows
                if (isTagRow) {
                  return null
                }

                return (
                  <Checkbox
                    checked={row.getIsSelected()}
                    onCheckedChange={(value) => row.toggleSelected(!!value)}
                    aria-label={t('Select row')}
                  />
                )
              },
              enableSorting: false,
              enableHiding: false,
              enableResizing: false,
              size: 40,
            } satisfies ColumnDef<Channel>,
          ]
        : []),

      // ID column
      {
        accessorKey: 'id',
        header: t('ID'),
        meta: { mobileHidden: true },
        cell: ({ row }) => {
          const id = row.getValue('id') as number
          return <TableId value={sensitiveVisible ? id : SENSITIVE_MASK} />
        },
        size: 80,
      },
      // Cost billing mode column (按次 / 按量)
      {
        id: 'cost_mode',
        header: '成本模式',
        cell: ({ row }) => {
          if (isTagAggregateRow(row.original)) {
            return <span className='text-muted-foreground text-xs'>-</span>
          }
          const ch = row.original
          const rules = Array.isArray(ch.model_cost_rules)
            ? ch.model_cost_rules
            : []
          const perCallPrices = rules
            .filter((r) => r.mode === 'per_call' && typeof r.price === 'number' && r.price > 0)
            .map((r) => r.price as number)
          const fmtPrice = (p: number) =>
            `$${Number(p.toFixed(4)).toString()}`

          if (perCallPrices.length > 0) {
            const minP = Math.min(...perCallPrices)
            const maxP = Math.max(...perCallPrices)
            const rangeText =
              Math.abs(maxP - minP) < 1e-6
                ? fmtPrice(minP)
                : `${fmtPrice(minP)}~${fmtPrice(maxP).replace('$', '')}`
            return (
              <span
                title={`按次计费成本（共 ${perCallPrices.length} 条按次模型规则，区间 ${rangeText}/次）`}
                className='inline-flex items-center gap-1 rounded-md border border-violet-500/30 bg-violet-500/10 px-2 py-0.5 text-xs font-medium whitespace-nowrap text-violet-700 dark:text-violet-300'
              >
                <span className='font-semibold'>按次</span>
                <span className='font-mono text-[11px] opacity-90'>{rangeText}</span>
              </span>
            )
          }

          const ratioVal =
            typeof ch.channel_ratio === 'number' && Number.isFinite(ch.channel_ratio)
              ? ch.channel_ratio
              : null
          const ratioText =
            ratioVal != null ? `${Number(ratioVal.toFixed(4))}x` : ''

          return (
            <span
              title={`按量计费成本${ratioText ? `（渠道倍率 ${ratioText}）` : ''}`}
              className='inline-flex items-center gap-1 rounded-md border border-sky-500/30 bg-sky-500/10 px-2 py-0.5 text-xs font-medium whitespace-nowrap text-sky-700 dark:text-sky-300'
            >
              <span className='font-semibold'>按量</span>
              {ratioText && (
                <span className='font-mono text-[11px] opacity-90'>{ratioText}</span>
              )}
            </span>
          )
        },
        size: 135,
      },
      // Site Balance column (placed immediately to the right of cost_mode)
      {
        accessorKey: 'balance',
        header: t('Site Balance'),
        cell: ({ row }) => <SiteBalanceCell channel={row.original} />,
        size: 150,
      },
      // Name column
      {
        accessorKey: 'name',
        header: t('Name'),
        meta: { mobileTitle: true },
        cell: ({ row }) => {
          const isTagRow = isTagAggregateRow(row.original)
          const name = row.getValue('name') as string
          const channel = row.original

          // Tag row with expand/collapse
          if (isTagRow) {
            const tag = (row.original as TagRow).tag || name
            const childrenCount = (row.original as TagRow).children?.length || 0

            return (
              <div className='flex items-center gap-2'>
                <Button
                  variant='ghost'
                  size='sm'
                  className='h-6 w-6 p-0'
                  onClick={row.getToggleExpandedHandler()}
                >
                  {row.getIsExpanded() ? (
                    <ChevronDown className='h-4 w-4' />
                  ) : (
                    <ChevronRight className='h-4 w-4' />
                  )}
                </Button>
                <div className='flex items-center gap-1.5'>
                  <span className='font-semibold'>Tag：{tag}</span>
                  <StatusBadge
                    label={`${childrenCount} channels`}
                    variant='blue'
                    size='sm'
                    copyable={false}
                  />
                </div>
              </div>
            )
          }

          // Regular channel row
          const settings = parseChannelSettings(channel.setting)
          const isPassThrough = settings.pass_through_body_enabled === true
          const hasParamOverride = Boolean(channel.param_override?.trim())
          const hostOrAddress = getChannelHostOrAddress(channel)
          let boundUserCount = 0
          let allowBindOtherChannels = false
          let allowOtherUsers = false
          if (channel.settings) {
            try {
              const parsedOther = JSON.parse(channel.settings)
              if (Array.isArray(parsedOther.allowed_user_ids)) {
                boundUserCount = parsedOther.allowed_user_ids.filter(
                  (n: unknown) => Number.isFinite(Number(n)) && Number(n) > 0
                ).length
              }
              allowBindOtherChannels =
                parsedOther.allow_bind_users_other_channels === true
              allowOtherUsers = parsedOther.allow_other_users === true
            } catch {
              // ignore
            }
          }

          return (
            <div className='flex max-w-full min-w-0 items-center gap-2'>
              <div className='flex max-w-full min-w-0 flex-col gap-0.5'>
                <div className='flex max-w-full min-w-0 items-center gap-1.5'>
                  <NameCell
                    channel={channel}
                    sensitiveVisible={sensitiveVisible}
                  />
                  {boundUserCount > 0 && (
                    <TooltipProvider delay={100}>
                      <Tooltip>
                        <TooltipTrigger
                          render={
                            <span className='inline-flex shrink-0 items-center rounded border border-purple-500/30 bg-purple-500/10 px-1.5 py-0.5 text-[11px] font-medium text-purple-600 dark:text-purple-400'>
                              专属({boundUserCount}人)
                            </span>
                          }
                        />
                        <TooltipContent side='top' className='max-w-xs text-xs'>
                          <div>已绑定 {boundUserCount} 位专属客户</div>
                          <div className='text-muted-foreground mt-0.5'>
                            • 绑定客户请求其他公共渠道：{allowBindOtherChannels ? '已开启' : '已关闭（仅走本渠道）'}
                          </div>
                          <div className='text-muted-foreground'>
                            • 其他用户请求本渠道：{allowOtherUsers ? '已开启' : '已关闭（仅绑定客户可用）'}
                          </div>
                        </TooltipContent>
                      </Tooltip>
                    </TooltipProvider>
                  )}

                  {isPassThrough && (
                    <TooltipProvider delay={100}>
                      <Tooltip>
                        <TooltipTrigger
                          render={
                            <AlertTriangle className='h-3.5 w-3.5 flex-shrink-0 text-amber-500' />
                          }
                        />
                        <TooltipContent side='top'>
                          {t(
                            'Request body pass-through is enabled. The request body will be sent directly to the upstream without any conversion.'
                          )}
                        </TooltipContent>
                      </Tooltip>
                    </TooltipProvider>
                  )}
                  {hasParamOverride && (
                    <TooltipProvider delay={100}>
                      <Tooltip>
                        <TooltipTrigger
                          render={
                            <SlidersHorizontal className='text-info h-3.5 w-3.5 flex-shrink-0' />
                          }
                        />
                        <TooltipContent side='top'>
                          {t('Override request parameters')}
                        </TooltipContent>
                      </Tooltip>
                    </TooltipProvider>
                  )}
                  <UpstreamUpdateTags channel={channel} />
                </div>
                {hostOrAddress &&
                  !channel.name
                    ?.toLowerCase()
                    .includes(hostOrAddress.toLowerCase()) && (
                    <div
                      className='text-muted-foreground/80 hover:text-foreground font-mono text-[11px] leading-tight select-all truncate'
                      title={sensitiveVisible ? hostOrAddress : undefined}
                    >
                      {sensitiveVisible ? hostOrAddress : SENSITIVE_MASK}
                    </div>
                  )}
                {channel.remark && (
                  <TooltipProvider delay={200}>
                    <Tooltip>
                      <TooltipTrigger
                        render={
                          <span className='text-muted-foreground text-xs' />
                        }
                      >
                        {truncateText(channel.remark, 40)}
                      </TooltipTrigger>
                      <TooltipContent side='bottom' className='max-w-xs'>
                        {channel.remark}
                      </TooltipContent>
                    </Tooltip>
                  </TooltipProvider>
                )}
              </div>
            </div>
          )
        },
        size: 260,
        // Allow the column to collapse; fixed table layout clips cell content
        // instead of using text length as the effective minimum width.
        minSize: 20,
      },

      {
        id: 'contact',
        accessorFn: (row) => (isTagAggregateRow(row) ? '' : row.contact),
        header: t('Contact'),
        cell: ({ row }) =>
          isTagAggregateRow(row.original) ? (
            <span className='text-muted-foreground'>-</span>
          ) : (
            <ContactCell channel={row.original} />
          ),
        size: 132,
      },

      // Site type column
      {
        id: 'site_type',
        accessorFn: (row) => {
          if (isTagAggregateRow(row)) return ''
          return (
            getDetectedChannelSiteTypeLabel(row.site_type) ||
            getChannelSiteTypeLabel(row.type) ||
            ''
          )
        },
        header: t('Site Type'),
        cell: ({ row }) => {
          if (isTagAggregateRow(row.original)) {
            return <span className='text-muted-foreground'>-</span>
          }

          return <SiteTypeCell channel={row.original} />
        },
        size: 116,
        minSize: 20,
        maxSize: 128,
      },

      // Type column
      {
        accessorKey: 'type',
        header: t('Type'),
        cell: ({ row }) => {
          const isTagRow = isTagAggregateRow(row.original)

          if (isTagRow) {
            return (
              <StatusBadge
                label={t('Tag Aggregate')}
                variant='blue'
                size='sm'
                copyable={false}
                className='-ml-1.5'
              />
            )
          }

          const type = row.getValue('type') as number
          const typeNameKey = getChannelTypeLabel(type)
          const typeName = t(typeNameKey)
          const iconName = getChannelTypeIcon(type)
          const channel = row.original as Channel
          const isMultiKey = isMultiKeyChannel(channel)
          const multiKeyMode = channel.channel_info?.multi_key_mode ?? 'random'
          const MultiKeyModeIcon =
            multiKeyMode === 'random' ? Shuffle : ListOrdered
          const multiKeyTooltip =
            multiKeyMode === 'random'
              ? t('Multi-key: Random rotation')
              : t('Multi-key: Polling rotation')

          const ionetMeta = parseIonetMeta(channel.other_info)
          const isIonet = ionetMeta?.source === 'ionet'
          const deploymentId =
            typeof ionetMeta?.deployment_id === 'string'
              ? ionetMeta?.deployment_id
              : undefined

          return (
            <div className='flex max-w-full min-w-0 items-center gap-2 overflow-hidden'>
              {isMultiKey && (
                <TooltipProvider delay={100}>
                  <Tooltip>
                    <TooltipTrigger
                      render={
                        <span className='border-border bg-muted text-primary inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-md border' />
                      }
                    >
                      <MultiKeyModeIcon className='h-3 w-3' />
                    </TooltipTrigger>
                    <TooltipContent side='top'>
                      {multiKeyTooltip}
                    </TooltipContent>
                  </Tooltip>
                </TooltipProvider>
              )}
              {type === CHANNEL_TYPE_TASK_PLUGIN ? (
                <TaskPluginChannelBadge
                  pluginKey={
                    parseChannelSettings(channel.setting)?.task_plugin_key
                  }
                />
              ) : (
                <TooltipProvider delay={300}>
                  <Tooltip>
                    <TooltipTrigger
                      render={
                        <div className='max-w-full min-w-0 overflow-hidden' />
                      }
                    >
                      <ProviderBadge
                        iconKey={`${iconName}.Color`}
                        iconSize={18}
                        label={typeName}
                        colorText={false}
                        copyable={false}
                        showDot={false}
                        className='max-w-full min-w-0 overflow-hidden'
                      />
                    </TooltipTrigger>
                    <TooltipContent side='top'>{typeName}</TooltipContent>
                  </Tooltip>
                </TooltipProvider>
              )}
              {isIonet && (
                <TooltipProvider delay={100}>
                  <Tooltip>
                    <TooltipTrigger
                      render={
                        <span
                          className='flex cursor-pointer items-center gap-1.5 text-xs font-medium'
                          onClick={(e) => {
                            e.stopPropagation()
                            if (!deploymentId) {
                              return
                            }
                            const targetUrl = `/models/deployments?dFilter=${encodeURIComponent(String(deploymentId))}`
                            window.open(targetUrl, '_blank', 'noopener')
                          }}
                        />
                      }
                    >
                      <StatusBadge
                        label='IO.NET'
                        variant='purple'
                        size='sm'
                        copyable={false}
                        className='cursor-pointer'
                      />
                    </TooltipTrigger>
                    <TooltipContent side='top'>
                      <div className='max-w-xs space-y-1'>
                        <div className='text-xs'>
                          {t('From IO.NET deployment')}
                        </div>
                        {deploymentId && (
                          <div className='text-muted-foreground font-mono text-xs'>
                            {t('Deployment ID')}: {deploymentId}
                          </div>
                        )}
                        <div className='text-muted-foreground text-xs'>
                          {t('Click to open deployment')}
                        </div>
                      </div>
                    </TooltipContent>
                  </Tooltip>
                </TooltipProvider>
              )}
            </div>
          )
        },
        filterFn: (row, id, value) => {
          if (!value || value.length === 0 || value.includes('all')) {
            return true
          }
          return value.includes(String(row.getValue(id)))
        },
        size: 220,
        enableSorting: false,
      },

      // Status column
      {
        accessorKey: 'status',
        header: t('Status'),
        meta: { mobileBadge: true },
        cell: ({ row }) => {
          const isTagRow = isTagAggregateRow(row.original)
          const status = row.getValue('status') as number
          const channel = row.original as Channel

          // Tag row: show aggregated status
          if (isTagRow) {
            const childrenCount = (row.original as TagRow).children?.length || 0
            const hasEnabled = status === 1

            if (hasEnabled) {
              return (
                <StatusBadge
                  label={`Active (${childrenCount})`}
                  variant='success'
                  size='sm'
                  copyable={false}
                  className='-ml-1.5'
                />
              )
            } else {
              return (
                <StatusBadge
                  label={`Inactive (${childrenCount})`}
                  variant='neutral'
                  size='sm'
                  copyable={false}
                  className='-ml-1.5'
                />
              )
            }
          }

          // Regular channel row
          const config =
            CHANNEL_STATUS_CONFIG[
              status as keyof typeof CHANNEL_STATUS_CONFIG
            ] || CHANNEL_STATUS_CONFIG[0]

          const isMultiKey = isMultiKeyChannel(channel)
          const keySize = channel.channel_info?.multi_key_size ?? 0
          const disabledCount = channel.channel_info?.multi_key_status_list
            ? Object.keys(channel.channel_info.multi_key_status_list).length
            : 0
          const enabledCount = Math.max(0, keySize - disabledCount)
          const label =
            isMultiKey && keySize > 0
              ? `${t(config.label)} (${enabledCount}/${keySize})`
              : t(config.label)

          // Auto-disabled: show reason and time tooltip
          if (status === 3) {
            let statusReason = ''
            let statusTime = ''
            try {
              const otherInfo = channel.other_info
                ? JSON.parse(channel.other_info)
                : null
              if (otherInfo) {
                statusReason = otherInfo.status_reason || ''
                statusTime = otherInfo.status_time
                  ? formatTimestampToDate(otherInfo.status_time)
                  : ''
              }
            } catch {
              /* empty */
            }

            if (statusReason || statusTime) {
              return (
                <TooltipProvider delay={100}>
                  <Tooltip>
                    <TooltipTrigger render={<span />}>
                      <StatusBadge
                        label={label}
                        variant={config.variant}
                        size='sm'
                        copyable={false}
                      />
                    </TooltipTrigger>
                    <TooltipContent side='top' className='max-w-xs'>
                      <div className='space-y-1 text-xs'>
                        {statusReason && (
                          <div>
                            {t('Reason:')} {statusReason}
                          </div>
                        )}
                        {statusTime && (
                          <div>
                            {t('Time:')} {statusTime}
                          </div>
                        )}
                      </div>
                    </TooltipContent>
                  </Tooltip>
                </TooltipProvider>
              )
            }
          }

          return (
            <StatusBadge
              label={label}
              variant={config.variant}
              size='sm'
              copyable={false}
            />
          )
        },
        filterFn: (row, id, value) => {
          if (!value || value.length === 0 || value.includes('all')) {
            return true
          }
          const status = row.getValue(id) as number
          if (value.includes('enabled')) {
            return status === 1
          }
          if (value.includes('disabled')) {
            return status !== 1
          }
          return false
        },
        size: 120,
        enableSorting: false,
      },

      // Models column
      {
        accessorKey: 'models',
        header: t('Models'),
        meta: { mobileHidden: true },
        cell: ({ row }) => {
          const models = row.getValue('models') as string
          const modelArray = parseModelsList(models)
          return (
            <BadgeListCell
              items={modelArray.map((model) => (
                <StatusBadge
                  key={model}
                  label={model}
                  autoColor={model}
                  size='sm'
                  className='font-mono'
                />
              ))}
            />
          )
        },
        size: 200,
        enableSorting: false,
      },

      // Group column
      {
        accessorKey: 'group',
        header: t('Groups'),
        meta: { mobileHidden: true },
        cell: ({ row }) => {
          const group = row.getValue('group') as string
          const groupArray = sortGroupsByRatio(
            parseGroupsList(group),
            groupRatio
          )
          if (groupArray.length === 0) {
            return <span className='text-muted-foreground text-xs'>-</span>
          }
          return (
            <div className='flex flex-col items-start gap-1 py-1 min-w-0 max-w-full'>
              {groupArray.map((g) => {
                const isAuto = g === 'auto'
                const canEdit = isAdmin && !isAuto
                const badge = (
                  <GroupBadge
                    group={g}
                    label={sensitiveVisible ? undefined : SENSITIVE_MASK}
                    ratio={groupRatio[g]}
                    size='sm'
                    containerClassName='max-w-full'
                    className={cn(
                      'max-w-none whitespace-normal break-words text-left',
                      canEdit && 'cursor-pointer hover:opacity-85 transition-opacity'
                    )}
                  />
                )

                if (!canEdit) {
                  return <span key={g}>{badge}</span>
                }

                return (
                  <button
                    key={g}
                    type='button'
                    onClick={(e) => {
                      e.stopPropagation()
                      setCurrentEditGroup(g)
                      setOpen('edit-group')
                    }}
                    title={t('Click to edit group name and default ratio')}
                    className='group/gbtn text-left max-w-full focus:outline-none focus-visible:ring-1 focus-visible:ring-ring rounded-md transition-transform hover:scale-[1.02]'
                  >
                    {badge}
                  </button>
                )
              })}
            </div>
          )
        },
        filterFn: (row, id, value) => {
          if (!value || value.length === 0 || value.includes('all')) {
            return true
          }
          const group = row.getValue(id) as string
          const groupArray = parseGroupsList(group)
          return groupArray.some((g) => value.includes(g))
        },
        size: 170,
      },

      // Tag column
      {
        accessorKey: 'tag',
        header: t('Tag'),
        meta: { mobileHidden: true },
        cell: ({ row }) => {
          const tag = row.getValue('tag') as string | null
          if (!tag) {
            return <span className='text-muted-foreground text-xs'>-</span>
          }

          return (
            <StatusBadge
              label={tag}
              autoColor={tag}
              size='sm'
              className='-ml-1.5'
            />
          )
        },
        size: 120,
        enableSorting: false,
      },

      // Priority column
      {
        accessorKey: 'priority',
        header: t('Priority'),
        meta: { mobileHidden: true },
        cell: ({ row }) => <PriorityCell channel={row.original} />,
        size: 100,
        sortDescFirst: true,
      },

      // Weight column
      {
        accessorKey: 'weight',
        header: t('Weight'),
        meta: { mobileHidden: true },
        cell: ({ row }) => <WeightCell channel={row.original} />,
        size: 90,
        sortDescFirst: true,
      },

      // Adaptive routing column
      {
        accessorKey: 'adaptive_enabled',
        header: t('Adaptive Routing'),
        meta: { mobileHidden: true },
        cell: ({ row }) => <AdaptiveRoutingCell channel={row.original} />,
        size: 130,
        enableSorting: false,
      },

      // Usage, channel ratio, and site balance are distinct values.
      {
        accessorKey: 'used_quota',
        header: t('Used Quota'),
        cell: ({ row }) => <UsedQuotaCell channel={row.original} />,
        size: 130,
      },

      {
        accessorKey: 'channel_ratio',
        header: t('Channel Ratio'),
        meta: { mobileHidden: true },
        cell: ({ row }) => <ChannelRatioCell channel={row.original} />,
        size: 130,
      },

      // Response Time column
      {
        accessorKey: 'response_time',
        header: t('Response'),
        meta: { mobileHidden: true },
        cell: ({ row }) => {
          const responseTime = row.getValue('response_time') as number
          const config = getResponseTimeConfig(responseTime)

          return (
            <StatusBadge
              label={formatResponseTime(responseTime, t)}
              variant={config.variant}
              size='sm'
              copyable={false}
              className='-ml-1.5'
            />
          )
        },
        size: 110,
      },

      // Test Time column
      {
        accessorKey: 'test_time',
        header: t('Last Tested'),
        meta: { mobileHidden: true },
        cell: ({ row }) => {
          const testTime = row.getValue('test_time') as number

          // For invalid timestamps, show "Never" badge
          if (!testTime || testTime === 0) {
            return <span className='text-muted-foreground text-xs'>-</span>
          }

          const timeText = formatRelativeTime(testTime, locale)
          const fullDate = formatTimestampToDate(testTime)

          // For valid timestamps, show tooltip with full date
          return (
            <TooltipProvider>
              <Tooltip>
                <TooltipTrigger
                  render={
                    <StatusBadge
                      label={timeText}
                      variant='neutral'
                      size='sm'
                      copyable={false}
                      className='-ml-1.5 cursor-pointer'
                    />
                  }
                />
                <TooltipContent side='top'>
                  <p className='font-mono text-sm'>{fullDate}</p>
                </TooltipContent>
              </Tooltip>
            </TooltipProvider>
          )
        },
        size: 120,
        enableSorting: false,
      },

      // Actions column
      {
        id: 'actions',
        header: () => t('Actions'),
        cell: ({ row }) => {
          // Check if this is a tag row (has children)
          const isTagRow = isTagAggregateRow(row.original)

          if (isTagRow) {
            return (
              <DataTableTagRowActions
                // eslint-disable-next-line @typescript-eslint/no-explicit-any
                row={row as any}
              />
            )
          }

          return <DataTableRowActions row={row} />
        },
        enableSorting: false,
        enableHiding: false,
        // Four compact actions fit at desktop width without making the
        // column consume excess space; it remains resizable within a safe
        // range so the controls do not disappear.
        size: 156,
        minSize: 140,
        maxSize: 200,
        meta: { pinned: 'right' as const },
      },
    ],
    [
      enableSelection,
      t,
      locale,
      sensitiveVisible,
      groupRatio,
      setCurrentEditGroup,
      setOpen,
      isAdmin,
    ]
  )
}
