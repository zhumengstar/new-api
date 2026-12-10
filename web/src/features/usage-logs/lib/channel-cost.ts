import type {
  SourceChannelBrief,
  SourceModelCostRule,
  UpstreamSourceDTO,
} from '@/features/exclusive-channels/types'

import type { UsageLog } from '../data/schema'
import type { LogOtherData } from '../types'
import { isPerCallBilling } from './utils'

export interface ChannelSourceLookupEntry {
  source: UpstreamSourceDTO
  channel?: SourceChannelBrief
}

export interface ResolvedLogChannelCost {
  badgeLabel: string
  mode: 'self' | 'per_call' | 'per_token' | 'ratio'
  costRatio: number | null
  perCallUnitCostUSD: number | null
  estimatedCostUSD: number | null
  tooltipDetail: string
}

export interface ChannelSourceLookup {
  byChannelId: Map<number, ChannelSourceLookupEntry>
  byCleanUrl: Map<string, UpstreamSourceDTO>
}

function cleanUrlKey(raw: string | undefined | null): string {
  if (!raw) return ''
  return raw.trim().toLowerCase().replace(/\/+$/, '')
}

export function buildChannelSourceLookup(
  sources: UpstreamSourceDTO[] | { data?: UpstreamSourceDTO[] } | undefined
): ChannelSourceLookup {
  const byChannelId = new Map<number, ChannelSourceLookupEntry>()
  const byCleanUrl = new Map<string, UpstreamSourceDTO>()
  const list = Array.isArray(sources)
    ? sources
    : Array.isArray(sources?.data)
      ? sources.data
      : []

  for (const src of list) {
    if (!src) continue
    const mainKey = cleanUrlKey(src.base_url)
    if (mainKey) byCleanUrl.set(mainKey, src)
    const dispKey = cleanUrlKey(src.display_base_url)
    if (dispKey) byCleanUrl.set(dispKey, src)
    if (Array.isArray(src.merged_base_urls)) {
      for (const u of src.merged_base_urls) {
        const uk = cleanUrlKey(u)
        if (uk) byCleanUrl.set(uk, src)
      }
    }

    if (Array.isArray(src.channels)) {
      for (const ch of src.channels) {
        if (ch && typeof ch.id === 'number') {
          byChannelId.set(ch.id, { source: src, channel: ch })
        }
      }
    }
    if (Array.isArray(src.channel_ids)) {
      for (const id of src.channel_ids) {
        if (typeof id === 'number' && !byChannelId.has(id)) {
          byChannelId.set(id, { source: src })
        }
      }
    }
  }

  return { byChannelId, byCleanUrl }
}

export function formatRatioCompact(ratio: number | undefined | null): string {
  if (ratio == null || !Number.isFinite(ratio)) return '-'
  return ratio % 1 === 0
    ? String(ratio)
    : ratio.toFixed(4).replace(/\.?0+$/, '')
}

export function formatCompactUSD(amount: number): string {
  if (!Number.isFinite(amount) || amount === 0) return '$0'
  const sign = amount < 0 ? '-' : ''
  const abs = Math.abs(amount)
  if (abs >= 1) {
    return `${sign}$${abs.toFixed(4).replace(/\.?0+$/, '')}`
  }
  if (abs >= 0.01) {
    return `${sign}$${abs.toFixed(4).replace(/\.?0+$/, '')}`
  }
  const formatted = abs.toFixed(6).replace(/\.?0+$/, '')
  if (formatted === '0') return '$0'
  return `${sign}$${formatted}`
}

function normalizeModelForMatch(model: string): string {
  return model
    .trim()
    .toLowerCase()
    .replace(/^\[按次\]\s*/i, '')
    .replace(/^a\//i, '')
    .replace(/-c$/i, '')
}

function matchModelRule(
  rules: SourceModelCostRule[] | undefined,
  group: string,
  modelName: string,
  actualModelName: string,
  channelId?: number
): SourceModelCostRule | null {
  if (!Array.isArray(rules) || rules.length === 0) return null

  const candidates = Array.from(
    new Set([modelName.trim(), actualModelName.trim()].filter(Boolean))
  )
  const normCandidates = candidates.map(normalizeModelForMatch).filter(Boolean)
  const chKey = channelId ? `ch#${channelId}` : ''
  const chGroupKey = channelId && group ? `ch#${channelId}-${group}` : ''

  // Pass 0: 渠道专属模型规则匹配（最高优先级，只针对当前渠道当前模型）
  if (chKey) {
    for (const r of rules) {
      if (r.group !== chKey && r.group !== chGroupKey) continue
      if (
        r.models?.some(
          (m) =>
            m === '*' ||
            candidates.includes(m.trim()) ||
            normCandidates.includes(normalizeModelForMatch(m))
        )
      ) {
        return r
      }
    }
  }

  // Pass 1: exact group match + exact model match
  for (const r of rules) {
    if (r.group !== group) continue
    if (r.models?.some((m) => candidates.includes(m.trim()))) {
      return r
    }
  }
  // Pass 2: wildcard group '*' + exact model match
  for (const r of rules) {
    if (r.group !== '*') continue
    if (r.models?.some((m) => candidates.includes(m.trim()))) {
      return r
    }
  }
  // Pass 3: exact group match + normalized model match
  for (const r of rules) {
    if (r.group !== group) continue
    if (
      r.models?.some((m) => normCandidates.includes(normalizeModelForMatch(m)))
    ) {
      return r
    }
  }
  // Pass 4: wildcard group '*' + normalized model match
  for (const r of rules) {
    if (r.group !== '*') continue
    if (
      r.models?.some((m) => normCandidates.includes(normalizeModelForMatch(m)))
    ) {
      return r
    }
  }

  return null
}

function resolveChannelGroupCostRatio(
  channelId: number,
  group: string,
  source: UpstreamSourceDTO | undefined,
  channelBrief: SourceChannelBrief | undefined,
  matchedRule: SourceModelCostRule | null,
  isSelfHosted: boolean = false
): number | null {
  if (
    matchedRule?.mode === 'ratio' &&
    typeof matchedRule.cost_ratio === 'number' &&
    matchedRule.cost_ratio >= 0
  ) {
    return matchedRule.cost_ratio
  }

  if (!source) {
    if (
      channelBrief &&
      typeof channelBrief.channel_ratio === 'number' &&
      channelBrief.channel_ratio >= 0
    ) {
      return channelBrief.channel_ratio
    }
    return null
  }

  const gRatios = source.group_cost_ratios ?? {}

  // 若当前渠道在渠道自身属性中明确设置了 channel_ratio，严格以当前渠道设置为最高优先（即使等于1也生效）
  if (
    channelBrief &&
    typeof channelBrief.channel_ratio === 'number' &&
    channelBrief.channel_ratio >= 0
  ) {
    return channelBrief.channel_ratio
  }

  // 若当前请求命中的渠道自身已在来源配置中显式设置渠道覆盖倍率，严格优先采用
  const directChOverride =
    source.channel_cost_ratios &&
    typeof source.channel_cost_ratios[channelId] === 'number' &&
    source.channel_cost_ratios[channelId] >= 0
      ? source.channel_cost_ratios[channelId]
      : null
  if (directChOverride != null) {
    return directChOverride
  }

  const directChRatio =
    channelBrief &&
    typeof channelBrief.channel_ratio === 'number' &&
    channelBrief.channel_ratio >= 0 &&
    channelBrief.channel_ratio !== 1
      ? channelBrief.channel_ratio
      : null

  // 核心规则：同一来源同一分组下存在多个渠道时，若当前渠道未独立设置倍率，回退参考同组“最后一个渠道” (Last Channel)
  let effectiveChannelBrief = channelBrief
  let effectiveChannelId = channelId

  if (!directChRatio && source.channels && source.channels.length > 0) {
    const matchingChannels = group
      ? source.channels.filter((c) => {
          const cGroups = (c.group || '').split(',').map((s) => s.trim())
          return cGroups.includes(group)
        })
      : source.channels

    if (matchingChannels.length > 0) {
      const lastChannel = matchingChannels[matchingChannels.length - 1]
      if (lastChannel) {
        effectiveChannelBrief = lastChannel
        effectiveChannelId = lastChannel.id
      }
    }
  }

  const chOverrideVal =
    source.channel_cost_ratios &&
    typeof source.channel_cost_ratios[effectiveChannelId] === 'number' &&
    source.channel_cost_ratios[effectiveChannelId] > 0
      ? source.channel_cost_ratios[effectiveChannelId]
      : null

  // 优先级纠正 0：模型级独立倍率规则（如 ch#<id> 或指定分组下的 ratio 规则）直接覆盖渠道倍率
  if (
    matchedRule?.mode === 'ratio' &&
    typeof matchedRule.cost_ratio === 'number' &&
    matchedRule.cost_ratio >= 0
  ) {
    return matchedRule.cost_ratio
  }

  // 优先级纠正 1：渠道侧显式覆盖倍率最优先
  if (chOverrideVal != null) {
    return chOverrideVal
  }

  // 1. 渠道+分组专属倍率键（如 "ch#465-cc反重力按次"）
  let chGroupSpecificVal: number | null = null
  if (group) {
    const directChGroupKey = `ch#${effectiveChannelId}-${group}`
    if (
      typeof gRatios[directChGroupKey] === 'number' &&
      gRatios[directChGroupKey] > 0
    ) {
      chGroupSpecificVal = gRatios[directChGroupKey]
    } else {
      const chPrefix = `ch#${effectiveChannelId}-`
      for (const [k, v] of Object.entries(gRatios)) {
        if (k.startsWith(chPrefix) && typeof v === 'number' && v > 0) {
          const gList = k
            .slice(chPrefix.length)
            .split(',')
            .map((s) => s.trim())
          if (gList.includes(group)) {
            chGroupSpecificVal = v
            break
          }
        }
      }
    }
  }

  const groupRatioVal =
    group && typeof gRatios[group] === 'number' && gRatios[group] >= 0
      ? gRatios[group]
      : null

  const chRatio =
    effectiveChannelBrief &&
    typeof effectiveChannelBrief.channel_ratio === 'number' &&
    effectiveChannelBrief.channel_ratio >= 0 &&
    effectiveChannelBrief.channel_ratio !== 1
      ? effectiveChannelBrief.channel_ratio
      : null

  // 判断渠道自身倍率是否仅仅继承了站点级默认倍率（尚未同步分组倍率）
  const isChRatioInheritedDefault =
    chRatio != null &&
    ((typeof source.default_cost_ratio === 'number' &&
      source.default_cost_ratio > 0 &&
      Math.abs(chRatio - source.default_cost_ratio) < 1e-6) ||
      (typeof source.channel_ratio === 'number' &&
        source.channel_ratio > 0 &&
        Math.abs(chRatio - source.channel_ratio) < 1e-6))

  // 若分组倍率已明确同步为有效折算倍率（<1），且渠道自身倍率仅是站点默认兜底值，优先采用分组实际倍率
  if (isChRatioInheritedDefault && groupRatioVal != null && groupRatioVal < 1) {
    return groupRatioVal
  }

  // 若存在渠道自身设置的独立非默认倍率（不等于站点默认兜底值），优先采用渠道自身倍率
  if (chRatio != null && !isChRatioInheritedDefault) {
    return chRatio
  }

  if (chGroupSpecificVal != null) {
    return chGroupSpecificVal
  }

  if (groupRatioVal != null) {
    return groupRatioVal
  }

  if (
    effectiveChannelBrief &&
    typeof effectiveChannelBrief.channel_ratio === 'number' &&
    effectiveChannelBrief.channel_ratio > 0
  ) {
    return effectiveChannelBrief.channel_ratio
  }

  // 自有号池/本地代理集群若未明确设置专属倍率与分组倍率，禁止向下继承来源泛化默认倍率
  if (isSelfHosted) {
    return null
  }

  if (
    typeof source.default_cost_ratio === 'number' &&
    source.default_cost_ratio > 0
  ) {
    return source.default_cost_ratio
  }

  if (typeof source.channel_ratio === 'number' && source.channel_ratio > 0) {
    return source.channel_ratio
  }

  return null
}

export function resolveLogChannelCost(
  log: UsageLog,
  other: LogOtherData | null,
  originalQuota: number,
  lookup: ChannelSourceLookup
): ResolvedLogChannelCost | null {
  if (!log.channel) return null

  const entry = lookup.byChannelId.get(log.channel)
  let source = entry?.source
  const channelBrief = entry?.channel
  if (!source && log.channel_name) {
    const urlMatch = log.channel_name.match(/https?:\/\/[^\s,;]+/i)
    const candidateKey = cleanUrlKey(urlMatch ? urlMatch[0] : log.channel_name)
    if (candidateKey) {
      source = lookup.byCleanUrl.get(candidateKey)
    }
  }

  const group = (log.group || other?.group || '').trim()
  const modelName = (log.model_name || '').trim()
  // 严格按照请求的模型进行计算，不要使用实际模型
  const actualModelName = modelName

  const combinedIdent = `${source?.base_url ?? ''} ${source?.display_base_url ?? ''} ${log.channel_name ?? ''}`.toLowerCase()
  const isSelfHosted =
    combinedIdent.includes('147.124.216.251') ||
    combinedIdent.includes('127.0.0.1') ||
    combinedIdent.includes('localhost') ||
    combinedIdent.includes('自己') ||
    combinedIdent.includes('自有')

  const matchedRule = matchModelRule(
    source?.model_cost_rules,
    group,
    modelName,
    actualModelName,
    log.channel
  )

  let costRatio = resolveChannelGroupCostRatio(
    log.channel,
    group,
    source,
    channelBrief,
    matchedRule,
    isSelfHosted
  )
  if (
    costRatio == null &&
    typeof log.channel_ratio === 'number' &&
    log.channel_ratio >= 0
  ) {
    costRatio = log.channel_ratio
  }

  if (isSelfHosted && !matchedRule) {
    const hasExplicitChannelRatio =
      (channelBrief && typeof channelBrief.channel_ratio === 'number' && channelBrief.channel_ratio > 0) ||
      (source?.channel_cost_ratios && typeof source.channel_cost_ratios[log.channel] === 'number' && source.channel_cost_ratios[log.channel] > 0)
    const hasExplicitGroupRatio =
      group && source?.group_cost_ratios && typeof source.group_cost_ratios[group] === 'number' && source.group_cost_ratios[group] > 0

    if (!hasExplicitChannelRatio && !hasExplicitGroupRatio) {
      return {
        badgeLabel: '自有',
        mode: 'self',
        costRatio: 0,
        perCallUnitCostUSD: null,
        estimatedCostUSD: 0,
        tooltipDetail: '自有号池 / CLIProxyAPI 集群（无外采成本）',
      }
    }
  }

  const isLogPerCall =
    other?.billing_unit === 'token'
      ? false
      : isPerCallBilling(other?.model_price) || group.includes('按次')

  // Case 1: Explicit per-call model rule in source.model_cost_rules
  if (
    matchedRule?.mode === 'per_call' &&
    typeof matchedRule.price === 'number' &&
    matchedRule.price >= 0
  ) {
    const unitPrice = matchedRule.price
    return {
      badgeLabel: `${formatCompactUSD(unitPrice)}/次`,
      mode: 'per_call',
      costRatio,
      perCallUnitCostUSD: unitPrice,
      estimatedCostUSD: unitPrice,
      tooltipDetail: `按次成本单价: ${formatCompactUSD(unitPrice)}/次${costRatio != null ? ` (分组成本倍率 ${formatRatioCompact(costRatio)}x)` : ''}`,
    }
  }

  // Case 2: Explicit per-token model rule in source.model_cost_rules
  if (
    matchedRule?.mode === 'per_token' &&
    ((matchedRule.input_price ?? 0) > 0 || (matchedRule.output_price ?? 0) > 0)
  ) {
    const isWildcardRule =
      !matchedRule.group || matchedRule.group.trim() === '*'
    const ruleRatioScale =
      isWildcardRule &&
      typeof matchedRule.cost_ratio === 'number' &&
      matchedRule.cost_ratio > 0 &&
      costRatio != null &&
      costRatio > 0 &&
      Math.abs(matchedRule.cost_ratio - costRatio) > 1e-6
        ? costRatio / matchedRule.cost_ratio
        : 1
    const inP =
      Math.round((matchedRule.input_price ?? 0) * ruleRatioScale * 1e6) / 1e6
    const outP =
      Math.round((matchedRule.output_price ?? 0) * ruleRatioScale * 1e6) / 1e6
    const upstreamUsage = other?.admin_info?.upstream_usage as
      | {
          prompt_tokens?: number
          completion_tokens?: number
          cache_read_tokens?: number
          cache_creation_tokens?: number
          cache_creation_5m?: number
          cache_creation_1h?: number
          is_claude_semantic?: boolean
        }
      | undefined

    const isClaude =
      upstreamUsage?.is_claude_semantic ??
      (other?.usage_semantic === 'anthropic' ||
        (typeof other?.admin_info?.usage_billing_path === 'string' &&
          other.admin_info.usage_billing_path.includes('anthropic')))

    // 成本计算：若上游未单独区分透传缓存节点，优先继承日志中已生效的实际缓存读写，杜绝全量输入按全价重复计费
    const cacheRead =
      (upstreamUsage?.cache_read_tokens && upstreamUsage.cache_read_tokens > 0)
        ? upstreamUsage.cache_read_tokens
        : (other?.cache_tokens ?? 0)
    const upstreamCacheCreation =
      (upstreamUsage?.cache_creation_5m || 0) +
        (upstreamUsage?.cache_creation_1h || 0) ||
      (upstreamUsage?.cache_creation_tokens || 0)
    const customerCacheCreation =
      (other?.cache_creation_tokens_5m || 0) +
        (other?.cache_creation_tokens_1h || 0) ||
      (other?.cache_creation_tokens || 0)
    const cacheWrite =
      upstreamCacheCreation > 0 ? upstreamCacheCreation : customerCacheCreation
    const promptTokens =
      upstreamUsage?.prompt_tokens ?? log.prompt_tokens ?? 0
    const completionTokens =
      upstreamUsage?.completion_tokens ?? log.completion_tokens ?? 0
    const normalInput =
      cacheRead > 0 || cacheWrite > 0
        ? isClaude
          ? promptTokens
          : Math.max(0, promptTokens - cacheRead - cacheWrite)
        : promptTokens

    const mNameLower = (modelName || '').toLowerCase()
    const defaultCr =
      mNameLower.includes('claude') || mNameLower.includes('opus') || mNameLower.includes('sonnet')
        ? 0.1
        : 0.1
    const defaultCw =
      mNameLower.includes('claude') || mNameLower.includes('opus') || mNameLower.includes('sonnet')
        ? 1.25
        : 1.25

    const cReadRatio =
      matchedRule.cache_read_ratio ??
      (typeof other?.cache_ratio === 'number' && other.cache_ratio > 0
        ? other.cache_ratio
        : defaultCr)
    const cWriteRatio =
      matchedRule.cache_create_ratio ??
      (typeof other?.cache_creation_ratio === 'number' &&
      other.cache_creation_ratio > 0
        ? other.cache_creation_ratio
        : defaultCw)

    const tokenCostUSD =
      (normalInput * inP +
        cacheRead * inP * cReadRatio +
        cacheWrite * inP * cWriteRatio +
        completionTokens * outP) /
      1_000_000

    // 获取系统基准费用（请求力数折算 USD），用于和当前基准价格对比形成真实等效倍率
    const baseQuotaUSD =
      originalQuota > 0
        ? originalQuota / 500_000
        : (log.quota && log.quota > 0 ? log.quota / 500_000 : 0)

    // 严格优先采用用户写死的渠道倍率或规则倍率，绝不使用除法动态折算，彻底杜绝浮点数偏差
    let effectiveRatio: number | null = null
    if (costRatio != null && costRatio >= 0) {
      effectiveRatio = costRatio
    } else if (
      typeof matchedRule.cost_ratio === 'number' &&
      matchedRule.cost_ratio >= 0
    ) {
      effectiveRatio = matchedRule.cost_ratio
    } else if (baseQuotaUSD > 0 && tokenCostUSD > 0) {
      // 仅在完全没有配置倍率时兜底参考，并规整为简洁数字
      const rawCalculated = tokenCostUSD / baseQuotaUSD
      effectiveRatio = Math.round(rawCalculated * 10000) / 10000
    }

    const finalRatio =
      costRatio != null && costRatio >= 0 ? costRatio : effectiveRatio

    if (isLogPerCall) {
      const estUSD =
        tokenCostUSD > 0
          ? tokenCostUSD
          : finalRatio != null && originalQuota > 0
            ? (originalQuota / 500000) * finalRatio
            : null
      const label =
        finalRatio != null && finalRatio >= 0
          ? `${formatRatioCompact(finalRatio)}x`
          : estUSD != null && estUSD > 0
            ? `${formatCompactUSD(estUSD)}/次`
            : `入$${inP}/出$${outP}`
      return {
        badgeLabel: label,
        mode: 'per_call',
        costRatio: finalRatio,
        perCallUnitCostUSD: estUSD,
        estimatedCostUSD: estUSD,
        tooltipDetail: `对客按次计费 · 上游设置单价: 入$${inP} / 出$${outP} /M${
          finalRatio != null
            ? ` · 渠道成本倍率: ${formatRatioCompact(finalRatio)}x`
            : ''
        }${estUSD != null ? ` · 本次实际成本: ${formatCompactUSD(estUSD)}` : ''}`,
      }
    }

    const label =
      finalRatio != null && finalRatio >= 0
        ? `${formatRatioCompact(finalRatio)}x`
        : `入$${inP}/出$${outP}`
    return {
      badgeLabel: label,
      mode: 'per_token',
      costRatio: finalRatio,
      perCallUnitCostUSD: null,
      estimatedCostUSD: tokenCostUSD > 0 ? tokenCostUSD : null,
      tooltipDetail: `上游设置单价: 入$${inP} / 出$${outP} /M${
        finalRatio != null
          ? ` · 渠道成本倍率: ${formatRatioCompact(finalRatio)}x`
          : ''
      }${tokenCostUSD > 0 ? ` · 本次实际成本: ${formatCompactUSD(tokenCostUSD)}` : ''}`,
    }
  }

  // Case 3: Per-call price from source.model_prices
  const sourceModelPrice =
    source?.model_prices?.[modelName] ?? source?.model_prices?.[actualModelName]
  if (
    isLogPerCall &&
    typeof sourceModelPrice === 'number' &&
    sourceModelPrice > 0 &&
    (costRatio == null || costRatio === 1)
  ) {
    return {
      badgeLabel: `${formatCompactUSD(sourceModelPrice)}/次`,
      mode: 'per_call',
      costRatio,
      perCallUnitCostUSD: sourceModelPrice,
      estimatedCostUSD: sourceModelPrice,
      tooltipDetail: `按次成本单价: ${formatCompactUSD(sourceModelPrice)}/次`,
    }
  }

  // Case 4: Log is billed per-call on user side, but channel cost is configured by costRatio (按量倍率折算次费)
  if (isLogPerCall) {
    const baseCallPriceUSD =
      typeof other?.model_price === 'number' && other.model_price > 0
        ? other.model_price
        : originalQuota > 0
          ? originalQuota / 500000
          : (other?.fee_quota ?? log.quota ?? 0) / 500000

    if (costRatio != null && costRatio >= 0) {
      const callCostUSD =
        baseCallPriceUSD > 0
          ? Math.round(baseCallPriceUSD * costRatio * 1e6) / 1e6
          : 0
      const label = `${formatRatioCompact(costRatio)}x`
      return {
        badgeLabel: label,
        mode: 'per_call',
        costRatio,
        perCallUnitCostUSD: callCostUSD,
        estimatedCostUSD: callCostUSD,
        tooltipDetail: `按次折算成本: ${formatCompactUSD(callCostUSD)}/次 (基准 ${formatCompactUSD(baseCallPriceUSD)}/次 · 成本倍率 ${formatRatioCompact(costRatio)}x)${costRatio === 0 ? ' (0成本)' : ''}`,
      }
    }

    if (baseCallPriceUSD > 0) {
      return {
        badgeLabel: `${formatCompactUSD(baseCallPriceUSD)}/次`,
        mode: 'per_call',
        costRatio: null,
        perCallUnitCostUSD: baseCallPriceUSD,
        estimatedCostUSD: baseCallPriceUSD,
        tooltipDetail: `按次单价: ${formatCompactUSD(baseCallPriceUSD)}/次`,
      }
    }
  }

  // Case 5: Standard token-billed log with channel/group costRatio
  if (costRatio != null && costRatio >= 0) {
    const origUSD = originalQuota > 0 ? originalQuota / 500000 : 0
    const estUSD = origUSD * costRatio
    return {
      badgeLabel: `${formatRatioCompact(costRatio)}x`,
      mode: 'ratio',
      costRatio,
      perCallUnitCostUSD: null,
      estimatedCostUSD: estUSD,
      tooltipDetail: `渠道成本倍率: ${formatRatioCompact(costRatio)}x${costRatio === 0 ? ' (0成本/免成本)' : ''}${estUSD != null ? ` · 本次渠道成本: ${formatCompactUSD(estUSD)}` : ''}`,
    }
  }

  return null
}
