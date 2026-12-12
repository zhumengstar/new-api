import {
  parseTiersFromExpr,
  splitBillingExprAndRequestRules,
  type ParsedTier,
} from '@/features/pricing/lib/billing-expr'
import type { PricingModel } from '@/features/pricing/types'

import type { UsageLog } from '../data/schema'
import type { LogOtherData } from '../types'
import { isPerCallBilling } from './utils'

export interface OriginalCostResult {
  /**
   * Calculated quota representing the original model value
   * 500,000 quota = $1.00 USD
   */
  originalQuota: number
  /**
   * Resolved actual model name used for calculation
   */
  actualModelName?: string
  /**
   * Whether this cost was calculated using actual model pricing
   */
  isCalculatedFromModel: boolean
}

export function getGroupRatio(other: LogOtherData | null): number | null {
  const userGroupRatio = other?.user_group_ratio
  if (
    userGroupRatio != null &&
    userGroupRatio !== -1 &&
    Number.isFinite(userGroupRatio)
  ) {
    return userGroupRatio
  }

  const groupRatio = other?.group_ratio
  if (groupRatio != null && groupRatio !== 1 && Number.isFinite(groupRatio)) {
    return groupRatio
  }

  return null
}

export function getFallbackOriginalQuota(
  log: UsageLog,
  other: LogOtherData | null
): number {
  const quota = other?.fee_quota ?? log.quota
  if (!quota || quota <= 0) return 0
  const ratio = getGroupRatio(other)
  if (ratio != null && ratio > 0) {
    return quota / ratio
  }
  return quota
}

/**
 * Find the most suitable PricingModel with token-based pricing for the given log
 */
export function findActualPricingModel(
  log: UsageLog,
  _other: LogOtherData | null,
  pricingModels: PricingModel[]
): PricingModel | null {
  if (!pricingModels || pricingModels.length === 0) return null

  // 严格按照请求的模型进行计算，不要使用实际模型
  const candidates: string[] = []
  if (log.model_name) {
    candidates.push(log.model_name.trim())
  }

  const derivedCandidates: string[] = []
  for (const name of candidates) {
    if (name.endsWith('-c')) {
      derivedCandidates.push(name.slice(0, -2))
    }
    if (name.includes('-thinking-c')) {
      derivedCandidates.push(name.replace('-thinking-c', '-thinking'))
      derivedCandidates.push(name.replace('-thinking-c', ''))
    }
    if (name.endsWith('-thinking')) {
      derivedCandidates.push(name.slice(0, -9))
    }
    if (name.endsWith('-fast')) {
      derivedCandidates.push(name.slice(0, -5))
    }
    if (name.endsWith('-preview')) {
      derivedCandidates.push(name.slice(0, -8))
    }
    if (name.endsWith('-low') || name.endsWith('-high')) {
      derivedCandidates.push(name.slice(0, -4))
    }
    if (name.endsWith('-tiered')) {
      derivedCandidates.push(name.slice(0, -7))
    }
    if (name.startsWith('a/')) {
      derivedCandidates.push(name.slice(2))
    }
    if (name.includes('.0')) {
      derivedCandidates.push(name.replace('.0', ''))
    }
  }

  const allCandidates = Array.from(
    new Set([...candidates, ...derivedCandidates])
  ).filter(Boolean)

  // Pass 0: 优先精准匹配具有完整官方 billing_expr（阶梯/公式定价）的模型
  for (const cand of allCandidates) {
    const candLower = cand.toLowerCase()
    const match = pricingModels.find(
      (m) =>
        m.model_name.toLowerCase() === candLower &&
        Boolean(m.billing_expr) &&
        m.billing_expr?.trim() !== ''
    )
    if (match) return match
  }

  // Pass 1: find a model with real token-based pricing (quota_type === 0 or model_ratio > 0)
  // 避开由于未配置 fallback 到 37.5 导致价格放大 100 倍的衍生条目，优先选真实配置
  for (const cand of allCandidates) {
    const candLower = cand.toLowerCase()
    const match = pricingModels.find(
      (m) =>
        m.model_name.toLowerCase() === candLower &&
        (m.quota_type === 0 || m.model_ratio > 0) &&
        !(m.model_ratio >= 35 && candLower.includes('flash'))
    )
    if (match) return match
  }

  // Pass 2: any model matching by name
  for (const cand of allCandidates) {
    const candLower = cand.toLowerCase()
    const match = pricingModels.find(
      (m) => m.model_name.toLowerCase() === candLower
    )
    if (match) return match
  }

  return null
}

/**
 * Calculate quota cost based on token counts and PricingModel unit prices
 */
export function calculateTokensCostQuota(
  log: UsageLog,
  other: LogOtherData | null,
  model: PricingModel
): number | null {
  const upstreamUsage = other?.admin_info?.upstream_usage as {
    prompt_tokens?: number
    completion_tokens?: number
    total_tokens?: number
    cache_read_tokens?: number
    cache_creation_tokens?: number
    cache_creation_5m?: number
    cache_creation_1h?: number
    is_claude_semantic?: boolean
  } | undefined

  const promptTokens = upstreamUsage?.prompt_tokens ?? log.prompt_tokens ?? 0
  const completionTokens = upstreamUsage?.completion_tokens ?? log.completion_tokens ?? 0
  // 当上游未单独区分返回缓存读/写时（为0），继承日志中已生效的实际缓存数量
  const cacheReadTokens =
    (upstreamUsage?.cache_read_tokens && upstreamUsage.cache_read_tokens > 0)
      ? upstreamUsage.cache_read_tokens
      : (other?.cache_tokens ?? 0)
  const cacheWrite5m = upstreamUsage?.cache_creation_5m ?? other?.cache_creation_tokens_5m ?? 0
  const cacheWrite1h = upstreamUsage?.cache_creation_1h ?? other?.cache_creation_tokens_1h ?? 0
  const upstreamWrite =
    (cacheWrite5m > 0 || cacheWrite1h > 0)
      ? cacheWrite5m + cacheWrite1h
      : (upstreamUsage?.cache_creation_tokens ?? 0)
  const customerWrite =
    ((other?.cache_creation_tokens_5m || 0) + (other?.cache_creation_tokens_1h || 0)) ||
    (other?.cache_creation_tokens ?? 0)
  const cacheWriteTokens = upstreamWrite > 0 ? upstreamWrite : customerWrite

  if (
    promptTokens === 0 &&
    completionTokens === 0 &&
    cacheReadTokens === 0 &&
    cacheWriteTokens === 0
  ) {
    return null
  }

  let inputPrice = 0 // $/M
  let outputPrice = 0 // $/M
  let cacheReadPrice = 0 // $/M
  let cacheCreatePrice = 0 // $/M
  let cacheCreate1hPrice = 0 // $/M

  const mName = model?.model_name || ''
  const isClaude =
    mName.includes('claude') ||
    mName.includes('opus') ||
    mName.includes('sonnet')
  const isGemini = mName.includes('gemini')
  const defaultCacheRatio = isClaude ? 0.1 : isGemini ? 0.25 : 0.1
  const effectiveModelCacheRatio =
    typeof model.cache_ratio === 'number' &&
    model.cache_ratio > 0 &&
    model.cache_ratio < 1
      ? model.cache_ratio
      : defaultCacheRatio

  if (model.billing_expr && model.billing_expr.trim() !== '') {
    try {
      const split = splitBillingExprAndRequestRules(model.billing_expr)
      const tiers = parseTiersFromExpr(split.billingExpr)
      if (tiers && tiers.length > 0) {
        let matchedTier: ParsedTier | undefined
        if (other?.matched_tier) {
          matchedTier = tiers.find(
            (t) =>
              t.label?.toLowerCase() === other.matched_tier?.toLowerCase()
          )
        }
        if (!matchedTier) {
          matchedTier =
            tiers.find((t) => t.label === 'base' || t.label === 'standard') ||
            tiers[0]
        }
        if (matchedTier) {
          inputPrice = Number(matchedTier.inputPrice ?? 0)
          outputPrice = Number(
            matchedTier.outputPrice ??
              inputPrice * (model.completion_ratio || 1)
          )
          cacheReadPrice = Number(
            matchedTier.cacheReadPrice ??
              inputPrice * effectiveModelCacheRatio
          )
          cacheCreatePrice = Number(
            matchedTier.cacheCreatePrice ??
              inputPrice * (model.create_cache_ratio ?? 1.25)
          )
          cacheCreate1hPrice = Number(
            matchedTier.cacheCreate1hPrice ??
              cacheCreatePrice * 2.0
          )
        }
      }
    } catch {
      // Ignore parse failure, fall back to model_ratio below
    }
  }

  if (inputPrice === 0 && model.model_ratio > 0) {
    const mLower = model.model_name.toLowerCase()
    const isSuspicious =
      model.model_ratio >= 35 &&
      (mLower.includes('flash') || mLower.includes('lite') || mLower.includes('mini') || mLower.includes('haiku'))
    const effectiveRatio = isSuspicious
      ? (mLower.includes('lite') ? 0.125 : 0.375)
      : model.model_ratio
    inputPrice = effectiveRatio * 2.0
    outputPrice = inputPrice * (model.completion_ratio || 1)
    cacheReadPrice = inputPrice * effectiveModelCacheRatio
    cacheCreatePrice = inputPrice * (model.create_cache_ratio ?? 1.25)
    cacheCreate1hPrice = cacheCreatePrice * 2.0
  }

  if (inputPrice === 0 && outputPrice === 0) {
    return null
  }

  const isClaudeSemantic =
    upstreamUsage?.is_claude_semantic ??
    (other?.usage_semantic === 'anthropic' ||
      (typeof other?.admin_info?.usage_billing_path === 'string' &&
        other.admin_info.usage_billing_path.includes('anthropic')))

  // Gemini 和 OpenAI 协议中 prompt_tokens 包含缓存，需扣除已享受折扣的缓存，避免全价双重叠加
  // Claude 原生协议中 input_tokens 本身不包含缓存，不应扣除
  let normalPromptTokens = promptTokens
  if (!isClaudeSemantic) {
    normalPromptTokens = Math.max(
      0,
      promptTokens - cacheReadTokens - cacheWriteTokens
    )
  }

  const effectiveCacheCreatePrice =
    cacheWrite1h > 0 && cacheCreate1hPrice > 0
      ? (cacheWrite5m * cacheCreatePrice + cacheWrite1h * cacheCreate1hPrice)
      : cacheWriteTokens * cacheCreatePrice

  const totalUSD =
    (normalPromptTokens * inputPrice +
      completionTokens * outputPrice +
      cacheReadTokens * cacheReadPrice +
      effectiveCacheCreatePrice) /
    1_000_000

  // 1 USD = 500,000 quota
  return Math.round(totalUSD * 500_000)
}

/**
 * Compute the original cost result for a usage log row
 */
export function computeOriginalCostResult(
  log: UsageLog,
  other: LogOtherData | null,
  pricingModels?: PricingModel[]
): OriginalCostResult {
  // If not consumption or error log with 0 quota & 0 tokens, return 0
  if (log.type !== 2) {
    return {
      originalQuota: 0,
      isCalculatedFromModel: false,
    }
  }

  const hasTokens =
    (log.prompt_tokens || 0) > 0 ||
    (log.completion_tokens || 0) > 0 ||
    (other?.cache_tokens || 0) > 0 ||
    (other?.cache_creation_tokens || 0) > 0 ||
    Boolean(other?.admin_info?.upstream_usage)

  // 核心原则：成本必须按上游实际模型单价与 Token 独立核算，绝不能拿对客扣费 (log.quota / ratio) 倒推！
  // 哪怕本平台对客户清零了缓存、按全量收取了全价，上游的实际采购成本依旧应精准体现上游的真实扣费
  if (hasTokens && pricingModels && pricingModels.length > 0) {
    const actualModel = findActualPricingModel(log, other, pricingModels)
    if (actualModel) {
      const calculatedQuota = calculateTokensCostQuota(log, other, actualModel)
      if (calculatedQuota != null && calculatedQuota > 0) {
        return {
          originalQuota: calculatedQuota,
          actualModelName: actualModel.model_name,
          isCalculatedFromModel: true,
        }
      }
    }
  }

  // 仅在完全没有配置 PricingModel 定价时回退
  const fallback = getFallbackOriginalQuota(log, other)
  return {
    originalQuota: fallback,
    isCalculatedFromModel: false,
  }
}
