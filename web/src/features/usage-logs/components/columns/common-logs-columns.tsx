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
import { useQuery } from '@tanstack/react-query'
import { useNavigate } from '@tanstack/react-router'
import type { ColumnDef } from '@tanstack/react-table'
import { GitBranch, Sparkles, KeyRound, Calculator } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { GroupBadge } from '@/components/group-badge'
import { StatusBadge, type StatusBadgeProps } from '@/components/status-badge'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { getChannelSources } from '@/features/exclusive-channels/api'
import { usePricingData } from '@/features/pricing/hooks/use-pricing-data'
import {
  normalizeTierLabel,
  parseTaskTiersFromExpr,
} from '@/features/pricing/lib/billing-expr'
import {
  formatTaskUsageUnitPrice,
  getTaskUsagePriceUnitLabelKey,
} from '@/features/pricing/lib/dynamic-price'
import { pluginUsageSchema } from '@/features/pricing/lib/plugin-pricing'
import { taskUsageUnitLabel } from '@/features/pricing/lib/task-price-display'
import type { BillingUsageSchema } from '@/features/pricing/types'
import { getUserAvatarFallback, getUserAvatarStyle } from '@/lib/avatar'
import { formatBillingCurrencyFromUSD } from '@/lib/currency'
import { formatLogQuota, formatTimestampToDate } from '@/lib/format'
import { cn } from '@/lib/utils'

import { LOG_TYPE_ALL_VALUE, LOG_TYPE_ENUM } from '../../constants'
import type { UsageLog } from '../../data/schema'
import {
  formatModelName,
  decodeBillingExprB64,
  getTieredBillingSummary,
  hasAnyCacheTokens,
  parseLogOther,
  isViolationFeeLog,
  renderAuditContent,
} from '../../lib/format'
import {
  isDisplayableLogType,
  isTimingLogType,
  getLogTypeConfig,
  isPerCallBilling,
} from '../../lib/utils'
import type { LogOtherData } from '../../types'
import { CostComparisonDialog } from '../dialogs/cost-comparison-dialog'
import { DetailsDialog } from '../dialogs/details-dialog'
import { RetryChainDialog } from '../dialogs/retry-chain-dialog'
import { LogCostDisplay, OriginalCostDisplay } from '../log-cost-display'
import {
  buildChannelSourceLookup,
  formatCompactUSD,
  resolveLogChannelCost,
} from '../../lib/channel-cost'
import { computeOriginalCostResult, getGroupRatio } from '../../lib/original-cost'
import { ModelBadge } from '../model-badge'
import {
  TimingMetricsCell,
  StreamTpsCell,
  resolveEffectiveStreamStatus,
} from '../timing-metrics-cell'
import { useUsageLogsContext } from '../usage-logs-provider'
import { ChannelRatioQuickEdit } from './channel-ratio-quick-edit'

interface DetailSegment {
  text: string
  muted?: boolean
  danger?: boolean
}

function formatRatioCompact(ratio: number | undefined): string {
  if (ratio == null || !Number.isFinite(ratio)) return '-'
  return ratio % 1 === 0
    ? String(ratio)
    : ratio.toFixed(4).replace(/\.?0+$/, '')
}

function buildDetailSegments(
  log: UsageLog,
  other: LogOtherData | null,
  t: (key: string, opts?: Record<string, unknown>) => string,
  isAdmin: boolean,
  language: string,
  usageSchema?: BillingUsageSchema
): DetailSegment[] {
  const segments = buildTypeDetailSegments(log, other, t, language, usageSchema)
  const adminSegments: DetailSegment[] = []
  // Quota saturation is a rare, admin-only anomaly marker; surface it first
  // and in danger styling so it stands out on the related billing log. The
  // backend already strips admin_info for non-admins; gate on isAdmin too as
  // defense in depth so the marker never leaks if that changes.
  if (isAdmin && other?.admin_info?.quota_saturation) {
    adminSegments.push({ text: t('Quota clamped'), danger: true })
  }
  if (isAdmin && other?.is_system_prompt_overwritten) {
    segments.push({
      text: t('System Prompt Override'),
      danger: true,
    })
  }
  return [...adminSegments, ...segments]
}

function buildTypeDetailSegments(
  log: UsageLog,
  other: LogOtherData | null,
  t: (key: string, opts?: Record<string, unknown>) => string,
  language: string,
  usageSchema?: BillingUsageSchema
): DetailSegment[] {
  // Top-up, audit, and login logs can carry a localized operation descriptor.
  if (log.type === 1 || log.type === 3 || log.type === 7) {
    const text = renderAuditContent(other, t)
    return text ? [{ text }] : []
  }

  if (log.type === 6) {
    return [{ text: t('Async task refund') }]
  }

  if (log.type !== 2) return []

  const isViolation = isViolationFeeLog(other)
  if (isViolation) {
    const segments: DetailSegment[] = []
    segments.push({ text: t('Violation Fee'), danger: true })
    if (other?.violation_fee_code) {
      segments.push({
        text: other.violation_fee_code,
        muted: true,
      })
    }
    segments.push({
      text: `${t('Fee')}: ${formatLogQuota(other?.fee_quota ?? log.quota)}`,
      muted: true,
    })
    return segments
  }

  if (!other) return []

  const segments: DetailSegment[] = []

  const priceOpts = { digitsLarge: 4, digitsSmall: 6, abbreviate: false }
  const formatPrice = (price: number) =>
    `${formatBillingCurrencyFromUSD(price, priceOpts)}/M`
  const formatPriceCompact = (price: number) =>
    formatBillingCurrencyFromUSD(price, priceOpts)
  const formatPriceList = (prices: string[], showUnit: boolean) => {
    const text = prices.join(' / ')
    return showUnit ? `${text}/M` : text
  }
  const isTieredExpr = other.billing_mode === 'tiered_expr'
  const tieredSummary = getTieredBillingSummary(other)
  if (isTieredExpr && other.is_task) {
    const tiers = parseTaskTiersFromExpr(
      decodeBillingExprB64(other.expr_b64),
      usageSchema,
      true
    )
    const tier = tiers.find(
      (entry) =>
        Boolean(other.matched_tier) &&
        normalizeTierLabel(entry.label) ===
          normalizeTierLabel(other.matched_tier)
    )
    if (tier) {
      const prices = Object.entries(tier.unitPrices).map(([field, price]) => {
        const definition = usageSchema?.[field]
        const unitKey = getTaskUsagePriceUnitLabelKey(definition?.unit)
        const unitLabel = taskUsageUnitLabel(definition, language, t(unitKey))
        return `${field} ${formatTaskUsageUnitPrice(price, { tokenUnit: 'M' })}/${unitLabel}`
      })
      if (tier.constant > 0) {
        prices.push(
          `${t('Additional charge')} ${formatTaskUsageUnitPrice(tier.constant, { tokenUnit: 'M' })}/${t('request')}`
        )
      }
      segments.push({
        text: `${tier.label || t('Default')} · ${prices.join(' · ')}`,
      })
    } else {
      segments.push({
        text: `${t('Dynamic Pricing')} · ${t('No matching results')}`,
        muted: true,
      })
    }
  } else if (isTieredExpr) {
    if (tieredSummary) {
      const baseEntries = tieredSummary.priceEntries
        .filter((entry) => ['inputPrice', 'outputPrice'].includes(entry.field))
        .map((entry) => formatPriceCompact(entry.price))
      if (baseEntries.length > 0) {
        const tierLabel = tieredSummary.tier.label || t('Default')
        segments.push({
          text: `${tierLabel} · ${formatPriceList(baseEntries, true)}`,
        })
      }

      const cacheEntries = tieredSummary.priceEntries
        .filter((entry) =>
          ['cacheReadPrice', 'cacheCreatePrice', 'cacheCreate1hPrice'].includes(
            entry.field
          )
        )
        .map((entry) => {
          return formatPriceCompact(entry.price)
        })
      if (cacheEntries.length > 0) {
        segments.push({
          text: `${t('Cache')} ${formatPriceList(cacheEntries, false)}`,
          muted: true,
        })
      }

      const otherEntries = tieredSummary.priceEntries
        .filter(
          (entry) =>
            ![
              'inputPrice',
              'outputPrice',
              'cacheReadPrice',
              'cacheCreatePrice',
              'cacheCreate1hPrice',
            ].includes(entry.field)
        )
        .map((entry) =>
          entry.unit
            ? `${tieredSummary.tier.label || t('Default')} · ${t(entry.shortLabel)} ${formatPriceCompact(entry.price)}/${t(entry.unit)}`
            : `${t(entry.shortLabel)} ${formatPrice(entry.price)}`
        )
      if (otherEntries.length > 0) {
        segments.push({
          text: otherEntries.join(' · '),
          muted: true,
        })
      }
    } else {
      segments.push({
        text: `${t('Dynamic Pricing')} · ${t('No matching results')}`,
        muted: true,
      })
    }
  } else {
    const modelPrice = other.model_price
    const isPerCall = isPerCallBilling(modelPrice)
    if (isPerCall && modelPrice != null) {
      segments.push({
        text: `${t('Per-call')} · ${formatBillingCurrencyFromUSD(modelPrice, priceOpts)}`,
      })
    } else if (other.model_ratio != null) {
      const inputPriceUSD = other.model_ratio * 2.0
      const baseEntries = [formatPriceCompact(inputPriceUSD)]
      if (other.completion_ratio != null) {
        baseEntries.push(
          formatPriceCompact(inputPriceUSD * other.completion_ratio)
        )
      }
      segments.push({
        text: `${t('Standard')} · ${formatPriceList(baseEntries, true)}`,
      })

      if (hasAnyCacheTokens(other)) {
        const cacheEntries = [
          other.cache_ratio != null && other.cache_ratio !== 1
            ? formatPriceCompact(inputPriceUSD * other.cache_ratio)
            : null,
          other.cache_creation_ratio != null && other.cache_creation_ratio !== 1
            ? formatPriceCompact(inputPriceUSD * other.cache_creation_ratio)
            : null,
          other.cache_creation_ratio_1h != null &&
          other.cache_creation_ratio_1h !== 0
            ? formatPriceCompact(inputPriceUSD * other.cache_creation_ratio_1h)
            : null,
        ].filter(Boolean) as string[]

        if (cacheEntries.length > 0) {
          segments.push({
            text: `${t('Cache')} ${formatPriceList(cacheEntries, false)}`,
            muted: true,
          })
        }
      }
    } else {
      const userGroupRatio = other.user_group_ratio
      const groupRatio = other.group_ratio
      const isUserGroup =
        userGroupRatio != null &&
        Number.isFinite(userGroupRatio) &&
        userGroupRatio !== -1
      const effectiveRatio = isUserGroup ? userGroupRatio : groupRatio
      const ratioLabel = isUserGroup
        ? t('User Exclusive Ratio')
        : t('Group Ratio')

      if (effectiveRatio != null && Number.isFinite(effectiveRatio)) {
        segments.push({
          text: `${ratioLabel} ${formatRatioCompact(effectiveRatio)}x`,
        })
      }
    }
  }

  return segments
}

export function useCommonLogsColumns(
  isAdmin: boolean,
  isRoot: boolean
): ColumnDef<UsageLog>[] {
  const { t } = useTranslation()
  const { models: pricingModels } = usePricingData()
  const { data: upstreamSourcesList } = useQuery({
    queryKey: ['channel-sources-list', 'brief'],
    queryFn: async () => {
      try {
        const res = await getChannelSources(true)
        return res || []
      } catch {
        return []
      }
    },
    enabled: isAdmin,
    staleTime: 60_000,
  })
  const channelSourceLookup = useMemo(
    () => buildChannelSourceLookup(upstreamSourcesList),
    [upstreamSourcesList]
  )
  const columns: ColumnDef<UsageLog>[] = [
    {
      accessorKey: 'created_at',
      header: t('Time'),
      cell: ({ row }) => {
        const log = row.original
        const timestamp = row.getValue('created_at') as number
        const config = getLogTypeConfig(log.type)

        return (
          <div className='flex min-w-0 flex-col gap-0.5'>
            <span className='truncate font-mono text-xs tabular-nums'>
              {formatTimestampToDate(timestamp)}
            </span>
            <StatusBadge
              label={t(config.label)}
              variant={config.color as StatusBadgeProps['variant']}
              size='sm'
              copyable={false}
              className='-ml-1.5 !text-xs [&_span]:!text-xs'
            />
          </div>
        )
      },
      filterFn: (row, _id, value) => {
        if (!Array.isArray(value) || value.length === 0) return true
        if (value.includes(LOG_TYPE_ALL_VALUE)) return true
        if (value.includes(String(LOG_TYPE_ENUM.EMPTY_RESPONSE))) {
          return (
            row.original.type === LOG_TYPE_ENUM.CONSUME &&
            (row.original.completion_tokens ?? 0) === 0
          )
        }
        if (value.includes(String(LOG_TYPE_ENUM.NON_EMPTY_RESPONSE))) {
          return (
            row.original.type === LOG_TYPE_ENUM.CONSUME &&
            (row.original.completion_tokens ?? 0) > 0
          )
        }
        if (
          value.includes(String(LOG_TYPE_ENUM.PROFIT_POSITIVE)) ||
          value.includes(String(LOG_TYPE_ENUM.PROFIT_NEGATIVE))
        ) {
          return row.original.type === LOG_TYPE_ENUM.CONSUME
        }
        return value.includes(String(row.original.type))
      },
      enableHiding: false,
      size: 180,
    },
  ]

  if (isAdmin) {
    columns.push(
      {
        id: 'channel',
        header: t('Channel'),
        accessorFn: (row) => row.channel,
        cell: function ChannelCell({ row }) {
          const { sensitiveVisible, setAffinityTarget, setAffinityDialogOpen } =
            useUsageLogsContext()
          const navigate = useNavigate()
          const [retryDialogOpen, setRetryDialogOpen] = useState(false)
          const log = row.original

          if (!isDisplayableLogType(log.type)) return null

          const other = parseLogOther(log.other)
          const affinity = other?.admin_info?.channel_affinity
          const rawUseChannel = other?.admin_info?.use_channel ?? []
          const useChannel = Array.isArray(rawUseChannel)
            ? rawUseChannel.map(String).filter(Boolean)
            : []
          const retryChain = Array.isArray(other?.admin_info?.retry_chain)
            ? other.admin_info.retry_chain
            : []
          const hasRetryChain = useChannel.length > 1 || retryChain.length > 1
          const showAdminRetryTrigger =
            isAdmin && (hasRetryChain || retryChain.length > 0)
          const channelChain = hasRetryChain
            ? useChannel.join(' → ')
            : undefined
          const channelDisplay = log.channel_name
            ? `${log.channel_name} #${log.channel}`
            : `#${log.channel}`
          const channelIdDisplay = `#${log.channel}`
          const channelName = sensitiveVisible ? log.channel_name : '••••'
          const multiKeyIndex = other?.admin_info?.multi_key_index
          const showMultiKeyIndex =
            other?.admin_info?.is_multi_key === true &&
            typeof multiKeyIndex === 'number' &&
            Number.isFinite(multiKeyIndex)
          const costResult =
            log.type === 2
              ? computeOriginalCostResult(log, other, pricingModels)
              : { originalQuota: 0 }
          const channelCostInfo = resolveLogChannelCost(
            log,
            other,
            costResult.originalQuota,
            channelSourceLookup
          )
          const channelInfo = channelSourceLookup.byChannelId.get(log.channel)
          let source = channelInfo?.source
          if (!source && log.channel_name) {
            const urlMatch = log.channel_name.match(/https?:\/\/[^\s,;]+/i)
            const candidateKey = urlMatch
              ? urlMatch[0].trim().toLowerCase().replace(/\/+$/, '')
              : ''
            if (candidateKey) {
              source = channelSourceLookup.byCleanUrl.get(candidateKey)
            }
          }
          const logGroup = (log.group || other?.group || '').trim()
          const logModel = (
            other?.admin_info?.origin_model_name ||
            log.model_name ||
            ''
          ).trim()

          return (
            <Tooltip>
                <TooltipTrigger
                  render={
                    <div className='flex max-w-[220px] flex-col gap-0.5' />
                  }
                >
                  <div className='relative flex items-center gap-1.5 flex-nowrap'>
                    <StatusBadge
                      label={channelIdDisplay}
                      autoColor={String(log.channel)}
                      copyable={false}
                      size='sm'
                      showDot={false}
                      title={`点击编辑渠道 #${log.channel}`}
                      className='font-mono cursor-pointer shrink-0 hover:underline hover:brightness-95 active:scale-95'
                      onClick={(e) => {
                        e.stopPropagation()
                        if (log.channel > 0) {
                          void navigate({
                            to: '/channels',
                            search: {
                              filter: String(log.channel),
                              editId: Number(log.channel),
                            },
                          })
                        }
                      }}
                    />
                    {channelCostInfo ? (
                      <ChannelRatioQuickEdit
                        channelId={log.channel}
                        channelName={log.channel_name}
                        group={logGroup}
                        modelName={logModel}
                        source={source}
                        currentRatio={channelCostInfo.costRatio}
                        perCallPrice={
                          channelCostInfo.mode === 'per_call'
                            ? channelCostInfo.perCallUnitCostUSD
                            : null
                        }
                        badgeLabel={channelCostInfo.badgeLabel}
                        badgeMode={channelCostInfo.mode}
                        tooltipDetail={channelCostInfo.tooltipDetail}
                        isAdmin={isAdmin}
                      />
                    ) : isAdmin && log.channel > 0 ? (
                      <ChannelRatioQuickEdit
                        channelId={log.channel}
                        channelName={log.channel_name}
                        group={logGroup}
                        modelName={logModel}
                        source={source}
                        currentRatio={null}
                        isAdmin={isAdmin}
                      />
                    ) : null}
                    {showMultiKeyIndex && (
                      <StatusBadge
                        label={String(multiKeyIndex)}
                        size='sm'
                        showDot={false}
                        copyable={false}
                        variant='neutral'
                        className='h-4 min-w-4 justify-center rounded px-1 font-mono text-[10px] shrink-0'
                        aria-label={`${t('Key')} ${multiKeyIndex}`}
                      />
                    )}
                    {showAdminRetryTrigger ? (
                      <>
                        <button
                          type='button'
                          className='text-muted-foreground hover:text-foreground hover:bg-amber-500/10 focus-visible:ring-ring inline-flex size-5 shrink-0 items-center justify-center rounded-full transition-colors focus-visible:ring-2 focus-visible:outline-none cursor-pointer'
                          aria-label={t('Retry Chain')}
                          title='点击查看全链路报错详情'
                          onClick={(e) => {
                            e.stopPropagation()
                            setRetryDialogOpen(true)
                          }}
                        >
                          <GitBranch
                            className='size-3.5 text-amber-500'
                            aria-hidden='true'
                          />
                        </button>
                        <RetryChainDialog
                          log={log}
                          other={other}
                          open={retryDialogOpen}
                          onOpenChange={setRetryDialogOpen}
                        />
                      </>
                    ) : hasRetryChain ? (
                      <Popover>
                        <PopoverTrigger
                          render={
                            <button
                              type='button'
                              className='text-muted-foreground hover:text-foreground focus-visible:ring-ring inline-flex size-5 shrink-0 items-center justify-center rounded-full transition-colors focus-visible:ring-2 focus-visible:outline-none'
                              aria-label={t('Retry Chain')}
                              onClick={(e) => e.stopPropagation()}
                            />
                          }
                        >
                          <GitBranch
                            className='size-3.5 text-amber-500'
                            aria-hidden='true'
                          />
                        </PopoverTrigger>
                        <PopoverContent
                          side='top'
                          align='start'
                          className='w-64 text-xs'
                        >
                          <div className='flex flex-col gap-1'>
                            <p className='font-medium'>{t('Retry Chain')}</p>
                            <p className='text-muted-foreground font-mono break-all'>
                              {channelChain}
                            </p>
                          </div>
                        </PopoverContent>
                      </Popover>
                    ) : null}
                    {affinity && (
                      <button
                        type='button'
                        className='absolute -top-1 -right-1 leading-none text-amber-500'
                        onClick={(e) => {
                          e.stopPropagation()
                          setAffinityTarget({
                            rule_name: affinity.rule_name || '',
                            using_group:
                              affinity.using_group ||
                              affinity.selected_group ||
                              '',
                            key_hint: affinity.key_hint || '',
                            key_fp: affinity.key_fp || '',
                          })
                          setAffinityDialogOpen(true)
                        }}
                      >
                        <Sparkles className='size-3 fill-current' />
                      </button>
                    )}
                  </div>
                  {log.channel_name && (() => {
                    const rawName = (log.channel_name || '').trim()
                    const strippedName =
                      rawName.replace(/^(?:\[[^\]]+\]\s*)+/, '').trim() || rawName
                    const urlMatch = rawName.match(/https?:\/\/[^\s,;]+/i)
                    const isBareDomain =
                      !urlMatch &&
                      strippedName.includes('.') &&
                      !strippedName.includes(' ')
                    const targetUrl = urlMatch
                      ? urlMatch[0]
                      : isBareDomain
                        ? `https://${strippedName}`
                        : ''
                    const displayLabel = sensitiveVisible ? strippedName : '••••'

                    return (
                      <span
                        className='text-muted-foreground/70 hover:text-foreground hover:underline cursor-pointer truncate [font-family:var(--font-body)] !text-xs'
                        title={
                          targetUrl
                            ? `在新标签页打开 ${targetUrl}`
                            : `点击编辑渠道 #${log.channel}`
                        }
                        onClick={(e) => {
                          e.stopPropagation()
                          if (sensitiveVisible && targetUrl) {
                            window.open(targetUrl, '_blank', 'noopener,noreferrer')
                            return
                          }
                          if (log.channel > 0) {
                            void navigate({
                              to: '/channels',
                              search: {
                                filter: String(log.channel),
                                editId: Number(log.channel),
                              },
                            })
                          }
                        }}
                      >
                        {displayLabel}
                      </span>
                    )
                  })()}
                </TooltipTrigger>
                <TooltipContent>
                  <div className='space-y-1'>
                    <p>
                      {sensitiveVisible ? channelDisplay : channelIdDisplay}
                    </p>
                    {channelCostInfo && (
                      <p className='text-amber-400 dark:text-amber-300 font-mono text-xs font-medium'>
                        {channelCostInfo.tooltipDetail}
                      </p>
                    )}
                    {channelChain && (
                      <p className='text-muted-foreground text-xs'>
                        {t('Chain')}: {channelChain}
                      </p>
                    )}
                    {showMultiKeyIndex && (
                      <p className='text-muted-foreground text-xs'>
                        {t('Key')}: {multiKeyIndex}
                      </p>
                    )}
                    {affinity && (
                      <div className='border-t pt-1 text-xs'>
                        <p className='font-medium'>{t('Channel Affinity')}</p>
                        <p>
                          {t('Rule')}: {affinity.rule_name || '-'}
                        </p>
                        <p>
                          {t('Group')}:{' '}
                          {sensitiveVisible
                            ? affinity.using_group ||
                              affinity.selected_group ||
                              '-'
                            : '••••'}
                        </p>
                      </div>
                    )}
                  </div>
                </TooltipContent>
              </Tooltip>
          )
        },
      },
      {
        id: 'user',
        header: t('User'),
        accessorFn: (row) => row.username,
        cell: function UserCell({ row }) {
          const { sensitiveVisible, setSelectedUserId, setUserInfoDialogOpen } =
            useUsageLogsContext()
          const log = row.original

          if (!log.username) return null

          return (
            <button
              type='button'
              className='flex items-center gap-1.5 text-left'
              onClick={(e) => {
                e.stopPropagation()
                setSelectedUserId(log.user_id)
                setUserInfoDialogOpen(true)
              }}
            >
              <Avatar className='ring-border/60 size-6 ring-1 max-sm:hidden'>
                <AvatarFallback
                  className={cn(
                    'text-[11px] font-semibold',
                    !sensitiveVisible && 'bg-muted text-muted-foreground'
                  )}
                  style={
                    sensitiveVisible
                      ? getUserAvatarStyle(log.username)
                      : undefined
                  }
                >
                  {sensitiveVisible ? getUserAvatarFallback(log.username) : '•'}
                </AvatarFallback>
              </Avatar>
              <Tooltip>
                <TooltipTrigger
                  render={
                    <span className='text-muted-foreground max-w-[100px] truncate text-sm hover:underline' />
                  }
                >
                  {sensitiveVisible ? log.username : '••••'}
                </TooltipTrigger>
                {sensitiveVisible && log.username.length > 12 && (
                  <TooltipContent side='top'>{log.username}</TooltipContent>
                )}
              </Tooltip>
            </button>
          )
        },
      }
    )
  }

  columns.push({
    accessorKey: 'token_name',
    header: t('Token'),
    cell: function TokenNameCell({ row }) {
      const { sensitiveVisible } = useUsageLogsContext()
      const log = row.original
      if (!isDisplayableLogType(log.type)) return null

      const tokenName = log.token_name
      if (!tokenName) return null

      const other = parseLogOther(log.other)
      const displayName = sensitiveVisible ? tokenName : '••••'
      let group = log.group
      if (!group) group = other?.group || ''
      const groupRatio = getGroupRatio(other)

      return (
        <div className='flex max-w-[200px] flex-col gap-0.5'>
          <Tooltip>
            <TooltipTrigger render={<div className='max-w-full' />}>
              <StatusBadge
                label={displayName}
                icon={KeyRound}
                copyText={sensitiveVisible ? tokenName : undefined}
                size='sm'
                showDot={false}
                className='border-border/60 bg-muted/30 text-foreground h-6 max-w-full gap-1.5 overflow-hidden rounded-md border px-2 py-0.5 [font-family:var(--font-body)]'
              />
            </TooltipTrigger>
            {sensitiveVisible && tokenName.length > 16 && (
              <TooltipContent side='top' className='max-w-xs break-all'>
                {tokenName}
              </TooltipContent>
            )}
          </Tooltip>
          {(group || groupRatio != null) && (
            <span className='block max-w-full truncate text-xs leading-none'>
              {group ? (
                <GroupBadge
                  group={group}
                  label={sensitiveVisible ? undefined : '••••'}
                  type='text'
                  size='sm'
                  className='inline align-baseline text-xs leading-none [&>span]:leading-none'
                />
              ) : null}
              {group && groupRatio != null ? ' ' : null}
              {groupRatio != null ? (
                <span className='text-muted-foreground/60 relative top-px align-baseline tabular-nums'>
                  {formatRatioCompact(groupRatio)}x
                </span>
              ) : null}
            </span>
          )}
        </div>
      )
    },
    size: 160,
  })
  columns.push(
    {
      accessorKey: 'model_name',
      header: t('Model'),
      cell: function ModelCell({ row }) {
        const log = row.original
        if (!isDisplayableLogType(log.type)) return null

        const modelInfo = formatModelName(log)

        return (
          <div className='flex w-fit flex-col gap-0.5'>
            <ModelBadge
              modelName={modelInfo.name}
              actualModel={isAdmin ? modelInfo.actualModel : undefined}
            />
          </div>
        )
      },
      meta: { mobileTitle: true },
    },
    {
      accessorKey: 'is_stream',
      header: t('Stream'),
      cell: ({ row }) => {
        const log = row.original
        if (!isTimingLogType(log.type)) return null

        const useTime = row.getValue('use_time') as number
        const other = parseLogOther(log.other)
        const tokensPerSecond =
          useTime > 0 && log.completion_tokens > 0
            ? log.completion_tokens / useTime
            : null

        return (
          <StreamTpsCell
            isStream={log.is_stream}
            isTask={other?.is_task === true}
            tokensPerSecond={tokensPerSecond}
            streamStatus={resolveEffectiveStreamStatus(log, other)}
          />
        )
      },
      meta: { label: t('Stream') },
    },
    {
      accessorKey: 'prompt_tokens',
      header: 'Tokens',
      cell: ({ row }) => {
        const log = row.original
        if (!isDisplayableLogType(log.type)) return null

        const other = parseLogOther(log.other)

        const promptTokens = log.prompt_tokens || 0
        const completionTokens = log.completion_tokens || 0
        if (promptTokens === 0 && completionTokens === 0) {
          return <span className='text-muted-foreground text-xs'>-</span>
        }

        const upstreamUsage = other?.admin_info?.upstream_usage as
          | {
              cache_read_tokens?: number
              cache_creation_tokens?: number
            }
          | undefined
        const cacheReadTokens =
          other?.cache_tokens || upstreamUsage?.cache_read_tokens || 0
        const cacheWrite5m = other?.cache_creation_tokens_5m || 0
        const cacheWrite1h = other?.cache_creation_tokens_1h || 0
        const hasSplitCache = cacheWrite5m > 0 || cacheWrite1h > 0
        const cacheWriteTokens = hasSplitCache
          ? cacheWrite5m + cacheWrite1h
          : other?.cache_creation_tokens ||
            upstreamUsage?.cache_creation_tokens ||
            0

        return (
          <div className='flex flex-col gap-0.5'>
            <span className='font-mono text-xs font-medium tabular-nums'>
              {promptTokens.toLocaleString()} /{' '}
              {completionTokens.toLocaleString()}
            </span>
            {(cacheReadTokens > 0 || cacheWriteTokens > 0) && (
              <div className='flex items-center gap-1 text-[11px]'>
                {cacheReadTokens > 0 && (
                  <span className='text-muted-foreground/60'>
                    {t('Cache')}↓ {cacheReadTokens.toLocaleString()}
                  </span>
                )}
                {cacheWriteTokens > 0 && (
                  <span className='text-muted-foreground/60'>
                    ↑ {cacheWriteTokens.toLocaleString()}
                  </span>
                )}
              </div>
            )}
          </div>
        )
      },
    },
    {
      id: 'original_cost',
      accessorFn: (row) => {
        const other = parseLogOther(row.other)
        return computeOriginalCostResult(row, other, pricingModels).originalQuota
      },
      header: () => (
        <Tooltip>
          <TooltipTrigger
            render={
              <span className='flex cursor-help items-center gap-1'>
                {t('Request Cost')}
              </span>
            }
          />
          <TooltipContent>
            <span>{t('Original cost calculated by actual model')}</span>
          </TooltipContent>
        </Tooltip>
      ),
      cell: ({ row }) => {
        const log = row.original
        if (!isDisplayableLogType(log.type) || log.type !== 2) {
          return <span className='text-muted-foreground text-xs'>-</span>
        }

        const other = parseLogOther(log.other)
        const costResult = computeOriginalCostResult(log, other, pricingModels)
        const quota = other?.fee_quota ?? log.quota
        const ratio = getGroupRatio(other)

        return (
          <OriginalCostDisplay
            originalQuota={costResult.originalQuota}
            actualQuota={quota}
            ratio={ratio}
            actualModelName={isAdmin ? costResult.actualModelName : undefined}
            isCalculatedFromModel={
              isAdmin ? costResult.isCalculatedFromModel : false
            }
          />
        )
      },
      meta: { label: t('Request Cost') },
    },
    {
      accessorKey: 'quota',
      header: t('Cost'),
      cell: function CostCell({ row }) {
        const [costDialogOpen, setCostDialogOpen] = useState(false)
        const log = row.original
        if (!isDisplayableLogType(log.type)) return null

        const quota = row.getValue('quota') as number
        const other = parseLogOther(log.other)
        const costResult =
          isAdmin && log.type === 2
            ? computeOriginalCostResult(log, other, pricingModels)
            : { originalQuota: 0, isCalculatedFromModel: false }
        const channelCostInfo =
          isAdmin && log.type === 2
            ? resolveLogChannelCost(
                log,
                other,
                costResult.originalQuota,
                channelSourceLookup
              )
            : null

        const isSelf = channelCostInfo?.mode === 'self'
        const costUSD = isSelf ? 0 : (channelCostInfo?.estimatedCostUSD ?? 0)

        // 利润计算与单笔毛利率
        const incomeUSD = ((other?.fee_quota ?? quota) || 0) / 500_000
        const profitUSD = incomeUSD - costUSD
        const profitMargin =
          incomeUSD > 0
            ? (profitUSD / incomeUSD) * 100
            : costUSD === 0
              ? 100
              : -100
        const isProfit = profitUSD >= 0

        return (
          <div className='flex flex-col gap-0.5 leading-tight'>
            <div className='flex items-center gap-1.5 flex-wrap'>
              <LogCostDisplay quota={quota} other={other} />
              {channelCostInfo && (
                <button
                  type='button'
                  onClick={(e) => {
                    e.stopPropagation()
                    setCostDialogOpen(true)
                  }}
                  className={cn(
                    'inline-flex items-center gap-0.5 rounded px-1 py-0.5 font-mono text-[10px] tabular-nums font-semibold cursor-pointer border transition-colors hover:brightness-110',
                    isSelf
                      ? 'bg-teal-500/10 text-teal-700 dark:text-teal-300 border-teal-500/25'
                      : isProfit
                        ? 'bg-emerald-500/10 text-emerald-700 dark:text-emerald-300 border-emerald-500/25'
                        : 'bg-rose-500/15 text-rose-700 dark:text-rose-300 border-rose-500/35'
                  )}
                  title={`点击查看精算详情 | 收入: $${incomeUSD.toFixed(6)} · 成本: $${costUSD.toFixed(6)} · 利润: ${profitUSD >= 0 ? '+' : ''}$${profitUSD.toFixed(6)} (${profitMargin.toFixed(1)}%)`}
                >
                  {isSelf ? (
                    '自有 100%'
                  ) : (
                    <>
                      <span>{isProfit ? '+' : ''}{formatCompactUSD(profitUSD)}</span>
                      <span className='opacity-80 text-[9px]'>({profitMargin.toFixed(0)}%)</span>
                    </>
                  )}
                </button>
              )}
            </div>
            {channelCostInfo && (
              <>
                <button
                  type='button'
                  onClick={(e) => {
                    e.stopPropagation()
                    setCostDialogOpen(true)
                  }}
                  className={cn(
                    'group inline-flex items-center gap-1 font-mono text-[10.5px] leading-tight tabular-nums whitespace-nowrap rounded px-1 -mx-1 py-0.5 cursor-pointer text-left transition-colors',
                    'hover:bg-muted/80 hover:text-foreground',
                    channelCostInfo.mode === 'self'
                      ? 'text-teal-600/75 dark:text-teal-400/75 font-normal'
                      : channelCostInfo.mode === 'per_call'
                        ? 'text-amber-600/90 dark:text-amber-400/90 font-medium'
                        : 'text-muted-foreground/75'
                  )}
                  title='点击查看成本核算方式与客户实际扣费对比'
                >
                  <span className='group-hover:underline'>
                    成本 {formatCompactUSD(costUSD)}
                  </span>
                  <Calculator className='size-2.5 opacity-60 group-hover:opacity-100' />
                </button>
                <CostComparisonDialog
                  log={log}
                  other={other}
                  costResult={costResult}
                  channelCostInfo={channelCostInfo}
                  pricingModels={pricingModels}
                  open={costDialogOpen}
                  onOpenChange={setCostDialogOpen}
                />
              </>
            )}
          </div>
        )
      },
    },

    {
      accessorKey: 'use_time',
      header: t('Timing'),
      cell: ({ row }) => {
        const log = row.original
        if (!isTimingLogType(log.type)) return null

        const useTime = row.getValue('use_time') as number
        const other = parseLogOther(log.other)

        return (
          <TimingMetricsCell
            useTimeSec={useTime}
            completionTokens={log.completion_tokens}
            frtMs={other?.frt}
            isStream={log.is_stream}
          />
        )
      },
    },

    {
      accessorKey: 'content',
      header: t('Details'),
      cell: function DetailsCell({ row }) {
        const { t, i18n } = useTranslation()
        const [dialogOpen, setDialogOpen] = useState(false)
        const log = row.original
        const other = parseLogOther(log.other)
        const displayLog =
          isAdmin && other?.admin_info?.actual_error
            ? { ...log, content: other.admin_info.actual_error }
            : log

        const pricingData = usePricingData(
          log.type === 2 &&
            other?.is_task === true &&
            other.billing_mode === 'tiered_expr'
        )
        const usageSchema = pluginUsageSchema(
          pricingData.models.find(
            (model) => model.model_name === log.model_name
          ),
          other?.admin_info?.task_plugin?.key
        )
        const segments = buildDetailSegments(
          displayLog,
          other,
          t,
          isAdmin,
          i18n.language,
          usageSchema
        )
        const primary = segments[0]
        const hasMore = segments.length > 1
        let primaryTextClass = 'text-foreground'
        if (primary?.muted) {
          primaryTextClass = 'text-muted-foreground/60'
        } else if (primary?.danger) {
          primaryTextClass = 'text-red-600 dark:text-red-400 font-medium'
        }
        let detailPreview = <span className='text-muted-foreground/40'>—</span>
        if (primary) {
          detailPreview = (
            <span
              className={cn(
                'truncate leading-snug group-hover:underline',
                primaryTextClass
              )}
            >
              {primary.text}
              {hasMore && (
                <span className='text-muted-foreground/40 ml-0.5'>
                  +{segments.length - 1}
                </span>
              )}
            </span>
          )
        } else if (displayLog.content) {
          detailPreview = (
            <span className='text-muted-foreground truncate group-hover:underline'>
              {displayLog.content}
            </span>
          )
        }

        return (
          <>
            <button
              type='button'
              className='group flex max-w-[200px] items-center gap-1 text-left text-xs'
              onClick={() => setDialogOpen(true)}
              title={t('Click to view full details')}
            >
              {detailPreview}
            </button>
            <DetailsDialog
              log={displayLog}
              isAdmin={isAdmin}
              isRoot={isRoot}
              open={dialogOpen}
              onOpenChange={setDialogOpen}
            />
          </>
        )
      },
      size: 180,
      maxSize: 200,
    }
  )

  return columns
}
