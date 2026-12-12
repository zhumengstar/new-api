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
import { useMemo } from 'react'
import {
  Scale,
  Calculator,
  TrendingUp,
  TrendingDown,
  Receipt,
  Coins,
  Copy,
  Layers,
  Percent,
  FileText,
  ArrowRight,
  Database,
  Info,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  parseTiersFromExpr,
  splitBillingExprAndRequestRules,
} from '@/features/pricing/lib/billing-expr'
import type { PricingModel } from '@/features/pricing/types'
import { formatLogQuota } from '@/lib/format'
import { cn } from '@/lib/utils'

import type { UsageLog } from '../../data/schema'
import {
  formatCompactUSD,
  formatRatioCompact,
  type ResolvedLogChannelCost,
} from '../../lib/channel-cost'
import {
  findActualPricingModel,
  type OriginalCostResult,
} from '../../lib/original-cost'
import type { LogOtherData } from '../../types'

interface CostComparisonDialogProps {
  log: UsageLog
  other: LogOtherData | null
  costResult: OriginalCostResult
  channelCostInfo: ResolvedLogChannelCost | null
  pricingModels: PricingModel[]
  open: boolean
  onOpenChange: (open: boolean) => void
}

export function CostComparisonDialog({
  log,
  other,
  costResult,
  channelCostInfo,
  pricingModels,
  open,
  onOpenChange,
}: CostComparisonDialogProps) {
  const { t } = useTranslation()

  // 1. 匹配官方定价模型并提取各维度单价 ($/M)
  const matchedPricing = useMemo(
    () => findActualPricingModel(log, other, pricingModels),
    [log, other, pricingModels]
  )

  const {
    inputPrice, // 普通输入价格 $/M
    outputPrice, // 补全输出价格 $/M
    cacheReadPrice, // 缓存输入 / 读取价格 $/M
    cacheCreatePrice, // 缓存写 / 创建价格 $/M
  } = useMemo(() => {
    let inP = 0
    let outP = 0
    let crP = 0
    let cwP = 0

    const mName = log?.model_name || ''
    const isClaudeModel =
      mName.includes('claude') ||
      mName.includes('opus') ||
      mName.includes('sonnet')
    const isGeminiModel = mName.includes('gemini')

    const defaultCr = isClaudeModel ? 0.1 : isGeminiModel ? 0.25 : 0.1
    const defaultCw = isClaudeModel ? 1.25 : isGeminiModel ? 1.0 : 1.25

    // 智能获取有效的缓存读取/写入比率，避免未配置时被默认设为 1
    const effectiveCrRatio =
      typeof matchedPricing?.cache_ratio === 'number' &&
      matchedPricing.cache_ratio > 0 &&
      matchedPricing.cache_ratio < 1
        ? matchedPricing.cache_ratio
        : defaultCr

    const effectiveCwRatio =
      typeof matchedPricing?.create_cache_ratio === 'number' &&
      matchedPricing.create_cache_ratio > 0
        ? matchedPricing.create_cache_ratio
        : defaultCw

    if (matchedPricing?.billing_expr && matchedPricing.billing_expr.trim() !== '') {
      try {
        const split = splitBillingExprAndRequestRules(matchedPricing.billing_expr)
        const tiers = parseTiersFromExpr(split.billingExpr)
        if (tiers && tiers.length > 0) {
          const tier =
            tiers.find(
              (t) =>
                t.label?.toLowerCase() === other?.matched_tier?.toLowerCase()
            ) ||
            tiers.find((t) => t.label === 'base' || t.label === 'standard') ||
            tiers[0]
          if (tier) {
            inP = Number(tier.inputPrice ?? 0)
            outP = Number(
              tier.outputPrice ?? inP * (matchedPricing.completion_ratio || 1)
            )
            crP = Number(
              tier.cacheReadPrice ?? inP * effectiveCrRatio
            )
            cwP = Number(
              tier.cacheCreatePrice ?? inP * effectiveCwRatio
            )
          }
        }
      } catch {
        // fall back below
      }
    }

    if (inP === 0 && matchedPricing && matchedPricing.model_ratio > 0) {
      const isSuspicious =
        matchedPricing.model_ratio >= 35 &&
        (mName.includes('flash') || mName.includes('lite') || mName.includes('mini') || mName.includes('haiku'))
      const effectiveRatio = isSuspicious
        ? (mName.includes('lite') ? 0.125 : 0.375)
        : matchedPricing.model_ratio

      inP = effectiveRatio * 2.0
      outP = inP * (matchedPricing.completion_ratio || 1)
      crP = inP * effectiveCrRatio
      cwP = inP * effectiveCwRatio
    }

    // 默认保底兜底（常见主流模型通用保底）
    if (inP === 0 && outP === 0) {
      if (mName.includes('opus')) {
        inP = 5.0
        outP = 25.0
        crP = 0.5
        cwP = 6.25
      } else if (mName.includes('sonnet')) {
        inP = 3.0
        outP = 15.0
        crP = 0.3
        cwP = 3.75
      } else if (mName.includes('flash')) {
        inP = 0.075
        outP = 0.3
        crP = 0.01875
        cwP = 0.075
      } else {
        inP = 1.0
        outP = 2.0
        crP = 0.1
        cwP = 1.25
      }
    }

    return {
      inputPrice: inP,
      outputPrice: outP,
      cacheReadPrice: crP,
      cacheCreatePrice: cwP,
    }
  }, [matchedPricing, other, log.model_name])

  // 2. 提取并计算【下游用户实际扣费】各个维度
  const quota = other?.fee_quota ?? log.quota ?? 0
  const incomeUSD = quota / 500000
  const group = log.group || other?.group || '默认分组'
  const groupRatio =
    other?.user_group_ratio && other.user_group_ratio !== -1
      ? other.user_group_ratio
      : typeof other?.group_ratio === 'number' && other.group_ratio > 0
        ? other.group_ratio
        : 1

  const customerPrompt = log.prompt_tokens || 0
  const customerCompletion = log.completion_tokens || 0
  const customerCacheRead = other?.cache_tokens || 0
  const customerCacheWrite =
    (other?.cache_creation_tokens_5m || 0) +
      (other?.cache_creation_tokens_1h || 0) ||
    (other?.cache_creation_tokens ?? 0)

  // 区分协议语义：Claude 语义下 input_tokens 为纯输入，Gemini/OpenAI 下需减去缓存
  const isClaudeSemantic =
    other?.usage_semantic === 'anthropic' ||
    (typeof other?.admin_info?.usage_billing_path === 'string' &&
      other.admin_info.usage_billing_path.includes('anthropic'))

  const customerNormalInput =
    customerCacheRead > 0 || customerCacheWrite > 0
      ? isClaudeSemantic
        ? customerPrompt
        : Math.max(0, customerPrompt - customerCacheRead - customerCacheWrite)
      : customerPrompt

  // 3. 提取并计算【上游渠道外采成本】各个维度
  const isSelf = channelCostInfo?.mode === 'self'
  const isCustomerPerCall =
    other?.billing_unit === 'token'
      ? false
      : (typeof other?.model_price === 'number' && other.model_price > 0) ||
        matchedPricing?.quota_type === 1 ||
        group.includes('按次')
  const isUpstreamPerCall =
    channelCostInfo?.mode === 'per_call' ||
    Boolean(channelCostInfo?.perCallUnitCostUSD && channelCostInfo.perCallUnitCostUSD > 0) ||
    (isCustomerPerCall && !isSelf)

  const costUSD = isSelf ? 0 : (channelCostInfo?.estimatedCostUSD ?? 0)
  const costRatio = channelCostInfo?.costRatio ?? null

  const upstreamUsage = other?.admin_info?.upstream_usage as
    | {
        prompt_tokens?: number
        completion_tokens?: number
        total_tokens?: number
        cache_read_tokens?: number
        cache_creation_tokens?: number
        cache_creation_5m?: number
        cache_creation_1h?: number
        is_claude_semantic?: boolean
      }
    | undefined

  const upstreamRawPrompt = upstreamUsage?.prompt_tokens ?? customerPrompt
  const upstreamCompletion = upstreamUsage?.completion_tokens ?? customerCompletion
  // 当上游未单独区分返回缓存读/写节点时（为0），继承日志中已实际生效的对客缓存量，避免全价双重叠加
  const upstreamCacheRead =
    (upstreamUsage?.cache_read_tokens && upstreamUsage.cache_read_tokens > 0)
      ? upstreamUsage.cache_read_tokens
      : customerCacheRead
  const upstreamDirectWrite =
    (upstreamUsage?.cache_creation_5m || 0) +
      (upstreamUsage?.cache_creation_1h || 0) ||
    (upstreamUsage?.cache_creation_tokens || 0)
  const upstreamCacheWrite =
    upstreamDirectWrite > 0 ? upstreamDirectWrite : customerCacheWrite
  const upstreamClaudeSemantic =
    upstreamUsage?.is_claude_semantic ?? isClaudeSemantic

  const upstreamNormalInput =
    upstreamCacheRead > 0 || upstreamCacheWrite > 0
      ? upstreamClaudeSemantic
        ? upstreamRawPrompt
        : Math.max(0, upstreamRawPrompt - upstreamCacheRead - upstreamCacheWrite)
      : upstreamRawPrompt

  // 各项对客小计 (USD)
  const customerInputCost = (customerNormalInput * inputPrice * groupRatio) / 1_000_000
  const customerCacheReadCost = (customerCacheRead * cacheReadPrice * groupRatio) / 1_000_000
  const customerCacheWriteCost = (customerCacheWrite * cacheCreatePrice * groupRatio) / 1_000_000
  const customerOutputCost = (customerCompletion * outputPrice * groupRatio) / 1_000_000

  // 各项上游成本小计 (USD)
  const effectiveCostRatio = isSelf ? 0 : (costRatio ?? 1)
  const upstreamInputCost = (upstreamNormalInput * inputPrice * effectiveCostRatio) / 1_000_000
  const upstreamCacheReadCost = (upstreamCacheRead * cacheReadPrice * effectiveCostRatio) / 1_000_000
  const upstreamCacheWriteCost = (upstreamCacheWrite * cacheCreatePrice * effectiveCostRatio) / 1_000_000
  const upstreamOutputCost = (upstreamCompletion * outputPrice * effectiveCostRatio) / 1_000_000

  // 严格确保上游真实总成本核算：
  // 若上游配置了按次计费 (mode === 'per_call')，严格以按次单价为准，绝不可被 Token 乘积覆盖回退为按量！
  const realUpstreamTotalCost = isSelf
    ? 0
    : upstreamInputCost +
      upstreamCacheReadCost +
      upstreamCacheWriteCost +
      upstreamOutputCost

  const displayCostUSD = isSelf
    ? 0
    : isUpstreamPerCall
      ? (channelCostInfo?.perCallUnitCostUSD ?? channelCostInfo?.estimatedCostUSD ?? costUSD)
      : (realUpstreamTotalCost > 0 ? realUpstreamTotalCost : costUSD)

  // 4. 毛利指标
  const profitUSD = incomeUSD - displayCostUSD
  const profitMargin =
    incomeUSD > 0 ? (profitUSD / incomeUSD) * 100 : displayCostUSD === 0 ? 100 : 0
  const isProfit = profitUSD >= 0

  // 复制文本
  const copyDetailText = () => {
    const text = `
=== 调用对账与全维度精算对比 ===
【请求信息】ID: ${log.id} · 模型: ${log.model_name} · 时间: ${new Date(log.created_at * 1000).toLocaleString()}
【利润总结】客户实付: ${formatLogQuota(quota)} ($${incomeUSD.toFixed(6)}) | 上游成本: $${displayCostUSD.toFixed(6)} | 净利润: ${profitUSD >= 0 ? '+' : ''}$${profitUSD.toFixed(6)} (${profitMargin.toFixed(1)}%)

--- 1. 官方定价基准 ---
* 普通输入: $${inputPrice.toFixed(4)}/M
* 补全输出: $${outputPrice.toFixed(4)}/M
* 缓存输入(读取): $${cacheReadPrice.toFixed(4)}/M
* 缓存写(创建): $${cacheCreatePrice.toFixed(4)}/M

--- 2. 下游客户扣费明细 (${isCustomerPerCall ? '按次扣费' : `执行倍率: ${groupRatio}x`}) ---
${isCustomerPerCall ? `* 模式: 按次固定扣费 ($${incomeUSD.toFixed(6)}/次，对应 ${quota.toLocaleString()} Quota)\n* 关联Tokens: 普通输入 ${customerNormalInput.toLocaleString()} / 补全输出 ${customerCompletion.toLocaleString()}` : `* 普通输入: ${customerNormalInput.toLocaleString()} Tokens → $${customerInputCost.toFixed(6)}
* 补全输出: ${customerCompletion.toLocaleString()} Tokens → $${customerOutputCost.toFixed(6)}
* 缓存输入: ${customerCacheRead.toLocaleString()} Tokens → $${customerCacheReadCost.toFixed(6)}
* 缓存写入: ${customerCacheWrite.toLocaleString()} Tokens → $${customerCacheWriteCost.toFixed(6)}`}
=> 实际扣除用户钱包: ${quota.toLocaleString()} Quota ($${incomeUSD.toFixed(6)})

--- 3. 上游渠道外采成本 (${isSelf ? '自有0成本' : isUpstreamPerCall ? '按次计费' : `采购倍率: ${costRatio}x`}) ---
${isSelf ? '* 自有号池集群承接，采购成本为 $0.00' : isUpstreamPerCall ? `* 模式: 上游按次固定计费 ($${displayCostUSD.toFixed(6)}/次)\n* 关联Tokens: 普通输入 ${upstreamNormalInput.toLocaleString()} / 补全输出 ${upstreamCompletion.toLocaleString()}` : `* 普通输入: ${upstreamNormalInput.toLocaleString()} Tokens → $${upstreamInputCost.toFixed(6)}
* 补全输出: ${upstreamCompletion.toLocaleString()} Tokens → $${upstreamOutputCost.toFixed(6)}
* 缓存输入: ${upstreamCacheRead.toLocaleString()} Tokens → $${upstreamCacheReadCost.toFixed(6)}
* 缓存写入: ${upstreamCacheWrite.toLocaleString()} Tokens → $${upstreamCacheWriteCost.toFixed(6)}`}
=> 实际支出渠道成本: $${displayCostUSD.toFixed(6)}

--- 4. 利差归因 ---
${isUpstreamPerCall || isCustomerPerCall ? `* 按次结算利差: 收入 $${incomeUSD.toFixed(6)} vs 成本 $${displayCostUSD.toFixed(6)} (净利: $${profitUSD.toFixed(6)})` : `* 倍率差价空间: 客户 ${groupRatio}x vs 渠道 ${effectiveCostRatio}x (净利差: ${(groupRatio - effectiveCostRatio).toFixed(4)}x)`}
* 净收益: $${profitUSD.toFixed(6)} (毛利率 ${profitMargin.toFixed(1)}%)
`.trim()

    navigator.clipboard.writeText(text)
  }

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={
        <div className='flex items-center gap-2 text-base font-semibold'>
          <Scale className='size-4 text-primary' />
          <span>费用扣除与成本全维度精算对比</span>
          <Badge
            variant='outline'
            className={cn(
              'ml-1 text-xs font-mono font-medium',
              isProfit
                ? 'bg-emerald-500/10 text-emerald-600 dark:text-emerald-400 border-emerald-500/20'
                : 'bg-rose-500/10 text-rose-600 dark:text-rose-400 border-rose-500/20'
            )}
          >
            {isProfit ? `毛利 +$${profitUSD.toFixed(4)}` : `倒挂 -$${Math.abs(profitUSD).toFixed(4)}`} ({profitMargin.toFixed(1)}%)
          </Badge>
        </div>
      }
      description='按「输入、输出、缓存输入、缓存写」等全维度逐项拆解对客扣费与渠道外采成本'
      contentClassName='max-w-4xl sm:max-w-4xl p-6 overflow-hidden'
      footer={
        <div className='flex w-full items-center justify-between'>
          <Button
            variant='outline'
            size='sm'
            onClick={copyDetailText}
            className='gap-1.5 text-xs'
          >
            <Copy className='size-3.5' />
            <span>复制全维度精算明细</span>
          </Button>
          <Button
            variant='secondary'
            size='sm'
            onClick={() => onOpenChange(false)}
          >
            关闭
          </Button>
        </div>
      }
    >
      <div className='space-y-4 py-1 text-sm max-h-[75vh] overflow-y-auto pr-1'>
        {/* 顶部指标卡片 */}
        <div className='grid grid-cols-2 gap-3 sm:grid-cols-4'>
          <div className='rounded-lg border bg-card p-3 shadow-xs'>
            <div className='text-muted-foreground flex items-center justify-between text-xs'>
              <span>客户实付 (收入)</span>
              <Receipt className='size-3.5 text-blue-500' />
            </div>
            <div className='mt-1 text-lg font-bold font-mono tracking-tight text-blue-600 dark:text-blue-400'>
              ${incomeUSD.toFixed(6)}
            </div>
            <div className='text-muted-foreground mt-0.5 text-[11px] font-mono'>
              {quota.toLocaleString()} Quota · {groupRatio}x
            </div>
          </div>

          <div className='rounded-lg border bg-card p-3 shadow-xs'>
            <div className='text-muted-foreground flex items-center justify-between text-xs'>
              <span>渠道外采 (成本)</span>
              <Coins className='size-3.5 text-amber-500' />
            </div>
            <div className='mt-1 text-lg font-bold font-mono tracking-tight text-amber-600 dark:text-amber-400'>
              {isSelf ? '$0.00' : `$${displayCostUSD.toFixed(6)}`}
            </div>
            <div className='text-muted-foreground mt-0.5 text-[11px]'>
              {isSelf
                ? '自有集群 (0成本)'
                : isUpstreamPerCall
                  ? `按次计费 $${displayCostUSD.toFixed(4)}/次`
                  : `外采倍率 ${costRatio != null ? `${costRatio}x` : '-'}`}
            </div>
          </div>

          <div className='rounded-lg border bg-card p-3 shadow-xs'>
            <div className='text-muted-foreground flex items-center justify-between text-xs'>
              <span>单笔净毛利</span>
              {isProfit ? (
                <TrendingUp className='size-3.5 text-emerald-500' />
              ) : (
                <TrendingDown className='size-3.5 text-rose-500' />
              )}
            </div>
            <div
              className={cn(
                'mt-1 text-lg font-bold font-mono tracking-tight',
                isProfit
                  ? 'text-emerald-600 dark:text-emerald-400'
                  : 'text-rose-600 dark:text-rose-400'
              )}
            >
              {isProfit ? '+' : ''}${profitUSD.toFixed(6)}
            </div>
            <div className='text-muted-foreground mt-0.5 text-[11px]'>
              {isProfit ? '产生正向收益' : '成本倒挂亏损'}
            </div>
          </div>

          <div className='rounded-lg border bg-card p-3 shadow-xs'>
            <div className='text-muted-foreground flex items-center justify-between text-xs'>
              <span>单笔利润率</span>
              <Percent className='size-3.5 text-purple-500' />
            </div>
            <div
              className={cn(
                'mt-1 text-lg font-bold font-mono tracking-tight',
                profitMargin >= 40
                  ? 'text-emerald-600 dark:text-emerald-400'
                  : profitMargin >= 0
                    ? 'text-blue-600 dark:text-blue-400'
                    : 'text-rose-600 dark:text-rose-400'
              )}
            >
              {profitMargin.toFixed(1)}%
            </div>
            <div className='text-muted-foreground mt-0.5 text-[11px]'>
              {profitMargin >= 50
                ? '极高毛利'
                : profitMargin >= 20
                  ? '健康毛利'
                  : profitMargin >= 0
                    ? '薄利运行'
                    : '亏损警报'}
            </div>
          </div>
        </div>

        {/* 核心全维度明细对比表格 */}
        <div className='rounded-xl border overflow-hidden bg-card'>
          <div className='bg-muted/50 px-4 py-2.5 flex items-center justify-between border-b text-xs font-semibold'>
            <div className='flex items-center gap-1.5'>
              <Layers className='size-4 text-primary' />
              <span>输入 / 输出 / 缓存输入 / 缓存写 全维度对比明细表</span>
            </div>
            <div className='text-muted-foreground font-mono font-normal'>
              基准价格模型: {matchedPricing?.model_name || log.model_name}
            </div>
          </div>

          <div className='overflow-x-auto'>
            <table className='w-full text-xs text-left'>
              <thead className='bg-muted/20 text-muted-foreground border-b text-[11px] uppercase tracking-wider'>
                <tr>
                  <th className='py-2 px-3 font-medium'>计费维度</th>
                  <th className='py-2 px-3 font-medium'>官方基准单价</th>
                  <th className='py-2 px-3 font-medium text-blue-600 dark:text-blue-400'>对客计费 Tokens</th>
                  <th className='py-2 px-3 font-medium text-blue-600 dark:text-blue-400'>对客实收 ($)</th>
                  <th className='py-2 px-3 font-medium text-amber-600 dark:text-amber-400'>上游真实 Tokens</th>
                  <th className='py-2 px-3 font-medium text-amber-600 dark:text-amber-400'>上游实付 ($)</th>
                  <th className='py-2 px-3 font-medium text-right text-emerald-600 dark:text-emerald-400'>利差贡献 ($)</th>
                </tr>
              </thead>
              <tbody className='divide-y font-mono'>
                {/* 1. 普通输入 */}
                <tr className='hover:bg-muted/30 transition-colors'>
                  <td className='py-2 px-3 font-sans font-medium flex items-center gap-1.5'>
                    <span className='size-2 rounded-full bg-blue-500 inline-block' />
                    <span>普通输入 (Input)</span>
                  </td>
                  <td className='py-2 px-3 text-muted-foreground'>${inputPrice.toFixed(4)}/M</td>
                  <td className='py-2 px-3'>{customerNormalInput.toLocaleString()}</td>
                  <td className='py-2 px-3 text-blue-600 dark:text-blue-400 font-medium'>
                    {isCustomerPerCall ? <span className='text-muted-foreground text-[10px] font-sans'>按次统包</span> : `$${customerInputCost.toFixed(6)}`}
                  </td>
                  <td className='py-2 px-3'>{upstreamNormalInput.toLocaleString()}</td>
                  <td className='py-2 px-3 text-amber-600 dark:text-amber-400 font-medium'>
                    {isSelf ? '$0.00' : isUpstreamPerCall ? <span className='text-muted-foreground text-[10px] font-sans'>按次统包</span> : `$${upstreamInputCost.toFixed(6)}`}
                  </td>
                  <td className='py-2 px-3 text-right font-medium text-emerald-600 dark:text-emerald-400'>
                    {isCustomerPerCall || isUpstreamPerCall ? '-' : `+${(customerInputCost - (isSelf ? 0 : upstreamInputCost)).toFixed(6)}`}
                  </td>
                </tr>

                {/* 2. 补全输出 */}
                <tr className='hover:bg-muted/30 transition-colors'>
                  <td className='py-2 px-3 font-sans font-medium flex items-center gap-1.5'>
                    <span className='size-2 rounded-full bg-purple-500 inline-block' />
                    <span>补全输出 (Output)</span>
                  </td>
                  <td className='py-2 px-3 text-muted-foreground'>${outputPrice.toFixed(4)}/M</td>
                  <td className='py-2 px-3'>{customerCompletion.toLocaleString()}</td>
                  <td className='py-2 px-3 text-blue-600 dark:text-blue-400 font-medium'>
                    {isCustomerPerCall ? <span className='text-muted-foreground text-[10px] font-sans'>按次统包</span> : `$${customerOutputCost.toFixed(6)}`}
                  </td>
                  <td className='py-2 px-3'>{upstreamCompletion.toLocaleString()}</td>
                  <td className='py-2 px-3 text-amber-600 dark:text-amber-400 font-medium'>
                    {isSelf ? '$0.00' : isUpstreamPerCall ? <span className='text-muted-foreground text-[10px] font-sans'>按次统包</span> : `$${upstreamOutputCost.toFixed(6)}`}
                  </td>
                  <td className='py-2 px-3 text-right font-medium text-emerald-600 dark:text-emerald-400'>
                    {isCustomerPerCall || isUpstreamPerCall ? '-' : `+${(customerOutputCost - (isSelf ? 0 : upstreamOutputCost)).toFixed(6)}`}
                  </td>
                </tr>

                {/* 3. 缓存输入 (读取/命中) */}
                <tr className='hover:bg-muted/30 transition-colors'>
                  <td className='py-2 px-3 font-sans font-medium flex items-center gap-1.5'>
                    <span className='size-2 rounded-full bg-emerald-500 inline-block' />
                    <span>缓存输入 (Cache Read)</span>
                  </td>
                  <td className='py-2 px-3 text-muted-foreground'>${cacheReadPrice.toFixed(4)}/M</td>
                  <td className='py-2 px-3'>
                    {customerCacheRead > 0 ? (
                      customerCacheRead.toLocaleString()
                    ) : (
                      <span className='text-muted-foreground text-[10px] font-sans'>0 (并入普通输入)</span>
                    )}
                  </td>
                  <td className='py-2 px-3 text-blue-600 dark:text-blue-400 font-medium'>
                    {isCustomerPerCall ? <span className='text-muted-foreground text-[10px] font-sans'>按次统包</span> : `$${customerCacheReadCost.toFixed(6)}`}
                  </td>
                  <td className='py-2 px-3'>
                    {upstreamCacheRead > 0 ? (
                      upstreamCacheRead.toLocaleString()
                    ) : (
                      <span className='text-muted-foreground text-[10px] font-sans'>0 (未命中缓存)</span>
                    )}
                  </td>
                  <td className='py-2 px-3 text-amber-600 dark:text-amber-400 font-medium'>
                    {isSelf ? '$0.00' : isUpstreamPerCall ? <span className='text-muted-foreground text-[10px] font-sans'>按次统包</span> : `$${upstreamCacheReadCost.toFixed(6)}`}
                  </td>
                  <td className='py-2 px-3 text-right font-medium text-emerald-600 dark:text-emerald-400'>
                    {isCustomerPerCall || isUpstreamPerCall ? '-' : `+${(customerCacheReadCost - (isSelf ? 0 : upstreamCacheReadCost)).toFixed(6)}`}
                  </td>
                </tr>

                {/* 4. 缓存写 (创建/写入) */}
                <tr className='hover:bg-muted/30 transition-colors'>
                  <td className='py-2 px-3 font-sans font-medium flex items-center gap-1.5'>
                    <span className='size-2 rounded-full bg-orange-500 inline-block' />
                    <span>缓存写 (Cache Write)</span>
                  </td>
                  <td className='py-2 px-3 text-muted-foreground'>${cacheCreatePrice.toFixed(4)}/M</td>
                  <td className='py-2 px-3'>
                    {customerCacheWrite > 0 ? (
                      customerCacheWrite.toLocaleString()
                    ) : (
                      <span className='text-muted-foreground text-[10px] font-sans'>0 (无创建缓存)</span>
                    )}
                  </td>
                  <td className='py-2 px-3 text-blue-600 dark:text-blue-400 font-medium'>
                    {isCustomerPerCall ? <span className='text-muted-foreground text-[10px] font-sans'>按次统包</span> : `$${customerCacheWriteCost.toFixed(6)}`}
                  </td>
                  <td className='py-2 px-3'>
                    {upstreamCacheWrite > 0 ? (
                      upstreamCacheWrite.toLocaleString()
                    ) : (
                      <span className='text-muted-foreground text-[10px] font-sans'>0 (无创建缓存)</span>
                    )}
                  </td>
                  <td className='py-2 px-3 text-amber-600 dark:text-amber-400 font-medium'>
                    {isSelf ? '$0.00' : isUpstreamPerCall ? <span className='text-muted-foreground text-[10px] font-sans'>按次统包</span> : `$${upstreamCacheWriteCost.toFixed(6)}`}
                  </td>
                  <td className='py-2 px-3 text-right font-medium text-emerald-600 dark:text-emerald-400'>
                    {isCustomerPerCall || isUpstreamPerCall ? '-' : `+${(customerCacheWriteCost - (isSelf ? 0 : upstreamCacheWriteCost)).toFixed(6)}`}
                  </td>
                </tr>

                {/* 合计行 */}
                <tr className='bg-muted/40 font-bold border-t'>
                  <td className='py-2 px-3 font-sans'>合计 (Total)</td>
                  <td className='py-2 px-3 text-muted-foreground'>-</td>
                  <td className='py-2 px-3 text-foreground'>
                    {(customerNormalInput + customerCompletion + customerCacheRead + customerCacheWrite).toLocaleString()}
                  </td>
                  <td className='py-2 px-3 text-blue-600 dark:text-blue-400'>
                    ${incomeUSD.toFixed(6)}
                  </td>
                  <td className='py-2 px-3 text-foreground'>
                    {(upstreamNormalInput + upstreamCompletion + upstreamCacheRead + upstreamCacheWrite).toLocaleString()}
                  </td>
                  <td className='py-2 px-3 text-amber-600 dark:text-amber-400'>
                    {isSelf ? '$0.00' : `$${displayCostUSD.toFixed(6)}`}
                  </td>
                  <td className='py-2 px-3 text-right text-emerald-600 dark:text-emerald-400'>
                    {profitUSD >= 0 ? '+' : ''}${profitUSD.toFixed(6)}
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>

        {/* 完整的公式展开与逻辑推导 */}
        <div className='grid grid-cols-1 gap-4 sm:grid-cols-2'>
          {/* 左栏：对客扣费完整公式展开 */}
          <div className='rounded-xl border border-blue-500/20 bg-blue-500/5 p-3.5 space-y-2 dark:border-blue-500/10 dark:bg-blue-950/10'>
            <div className='flex items-center justify-between pb-1.5 border-b border-blue-500/15'>
              <div className='flex items-center gap-1.5 font-medium text-xs text-blue-700 dark:text-blue-300'>
                <Calculator className='size-3.5' />
                <span>下游客户实际扣费展开公式</span>
              </div>
              <Badge variant='outline' className='text-[10px] bg-blue-500/10 text-blue-700 dark:text-blue-300 border-blue-500/20'>
                {isCustomerPerCall ? '按次扣费' : `倍率 ${groupRatio}x`}
              </Badge>
            </div>

            <div className='space-y-1.5 text-xs font-mono'>
              <div className='text-[11px] leading-relaxed bg-background/60 p-2 rounded border border-blue-500/10 space-y-1'>
                <div className='text-muted-foreground text-[10px] font-sans'>各项金额计算明细:</div>
                {isCustomerPerCall ? (
                  <div className='space-y-1'>
                    <div>客户按次固定扣费: <span className='text-blue-600 dark:text-blue-400 font-semibold'>${incomeUSD.toFixed(6)} / 次</span> ({quota.toLocaleString()} Quota · {groupRatio}x)</div>
                    <div className='text-muted-foreground text-[10px]'>消耗 Token: 普通输入 {customerNormalInput.toLocaleString()} / 补全输出 {customerCompletion.toLocaleString()} (统包于次费)</div>
                  </div>
                ) : (
                  <>
                    <div>普通输入: {customerNormalInput.toLocaleString()} × ${inputPrice.toFixed(4)}/M × {groupRatio}x = <span className='text-blue-600 dark:text-blue-400'>${customerInputCost.toFixed(6)}</span></div>
                    <div>补全输出: {customerCompletion.toLocaleString()} × ${outputPrice.toFixed(4)}/M × {groupRatio}x = <span className='text-blue-600 dark:text-blue-400'>${customerOutputCost.toFixed(6)}</span></div>
                    {customerCacheRead > 0 && (
                      <div>缓存输入: {customerCacheRead.toLocaleString()} × ${cacheReadPrice.toFixed(4)}/M × {groupRatio}x = <span className='text-emerald-600 dark:text-emerald-400'>${customerCacheReadCost.toFixed(6)}</span></div>
                    )}
                    {customerCacheWrite > 0 && (
                      <div>缓存写入: {customerCacheWrite.toLocaleString()} × ${cacheCreatePrice.toFixed(4)}/M × {groupRatio}x = <span className='text-amber-600 dark:text-amber-400'>${customerCacheWriteCost.toFixed(6)}</span></div>
                    )}
                  </>
                )}
              </div>

              <div className='flex items-center justify-between pt-1 px-1 text-[11px] font-sans'>
                <span className='text-muted-foreground'>实际钱包扣除 Quota:</span>
                <span className='font-bold font-mono text-foreground'>{quota.toLocaleString()} Quota (${incomeUSD.toFixed(6)})</span>
              </div>
            </div>
          </div>

          {/* 右栏：上游外采成本完整公式展开 */}
          <div className='rounded-xl border border-amber-500/20 bg-amber-500/5 p-3.5 space-y-2 dark:border-amber-500/10 dark:bg-amber-950/10'>
            <div className='flex items-center justify-between pb-1.5 border-b border-amber-500/15'>
              <div className='flex items-center gap-1.5 font-medium text-xs text-amber-700 dark:text-amber-300'>
                <Calculator className='size-3.5' />
                <span>上游渠道采购成本展开公式</span>
              </div>
              <Badge variant='outline' className='text-[10px] bg-amber-500/10 text-amber-700 dark:text-amber-300 border-amber-500/20'>
                {isSelf ? '自有 0成本' : isUpstreamPerCall ? `按次单价 $${displayCostUSD.toFixed(4)}/次` : `倍率 ${costRatio != null ? `${costRatio}x` : '-'}`}
              </Badge>
            </div>

            <div className='space-y-1.5 text-xs font-mono'>
              <div className='text-[11px] leading-relaxed bg-background/60 p-2 rounded border border-amber-500/10 space-y-1'>
                <div className='text-muted-foreground text-[10px] font-sans'>各项外采支出明细:</div>
                {isSelf ? (
                  <div className='text-teal-600 dark:text-teal-400 py-2'>
                    自有号池集群承接，API调用无额外外部采购开销，外采成本为 $0.00
                  </div>
                ) : isUpstreamPerCall ? (
                  <div className='space-y-1'>
                    <div>上游渠道按次固定采购: <span className='text-amber-600 dark:text-amber-400 font-semibold'>${displayCostUSD.toFixed(6)} / 次</span></div>
                    <div className='text-muted-foreground text-[10px]'>真实 Token: 输入 {upstreamNormalInput.toLocaleString()} / 输出 {upstreamCompletion.toLocaleString()} (统包于按次单价，不按量重复计费)</div>
                  </div>
                ) : (
                  <>
                    <div>普通输入: {upstreamNormalInput.toLocaleString()} × ${inputPrice.toFixed(4)}/M × {formatRatioCompact(effectiveCostRatio)}x = <span className='text-amber-600 dark:text-amber-400'>${upstreamInputCost.toFixed(6)}</span></div>
                    <div>补全输出: {upstreamCompletion.toLocaleString()} × ${outputPrice.toFixed(4)}/M × {formatRatioCompact(effectiveCostRatio)}x = <span className='text-amber-600 dark:text-amber-400'>${upstreamOutputCost.toFixed(6)}</span></div>
                    {upstreamCacheRead > 0 && (
                      <div>缓存输入: {upstreamCacheRead.toLocaleString()} × ${cacheReadPrice.toFixed(4)}/M × {formatRatioCompact(effectiveCostRatio)}x = <span className='text-emerald-600 dark:text-emerald-400'>${upstreamCacheReadCost.toFixed(6)}</span></div>
                    )}
                    {upstreamCacheWrite > 0 && (
                      <div>缓存写入: {upstreamCacheWrite.toLocaleString()} × ${cacheCreatePrice.toFixed(4)}/M × {formatRatioCompact(effectiveCostRatio)}x = <span className='text-orange-600 dark:text-orange-400'>${upstreamCacheWriteCost.toFixed(6)}</span></div>
                    )}
                  </>
                )}
              </div>

              <div className='flex items-center justify-between pt-1 px-1 text-[11px] font-sans'>
                <span className='text-muted-foreground'>承接渠道支出:</span>
                <span className='font-bold font-mono text-foreground'>
                  {isSelf ? '$0.00' : `$${displayCostUSD.toFixed(6)}`} (#{log.channel} {log.channel_name || '-'})
                </span>
              </div>
            </div>
          </div>
        </div>

        {/* 策略归因与利差解读 */}
        <div className='rounded-xl border bg-muted/30 p-3 space-y-2 text-xs'>
          <div className='flex items-center gap-1.5 font-semibold text-foreground'>
            <Info className='size-3.5 text-blue-500' />
            <span>利差根因与计费策略深度归因</span>
          </div>

          <div className='text-[11.5px] text-muted-foreground leading-relaxed space-y-1.5'>
            <div>
              1. <strong className='text-foreground'>{isUpstreamPerCall || isCustomerPerCall ? '按次结算定价利差' : '倍率差价红利'}</strong>:
              {isUpstreamPerCall || isCustomerPerCall ? (
                <span> 客户实付为 <span className='font-mono font-semibold text-blue-600 dark:text-blue-400'>${incomeUSD.toFixed(6)}</span>，上游渠道外采成本为 <span className='font-mono font-semibold text-amber-600 dark:text-amber-400'>${displayCostUSD.toFixed(6)}</span>，单笔净利润为 <span className='font-mono font-bold text-emerald-600 dark:text-emerald-400'>{profitUSD >= 0 ? '+' : ''}${profitUSD.toFixed(6)}</span> (毛利率 {profitMargin.toFixed(1)}%)。</span>
              ) : (
                <span> 客户付费倍率为 <span className='font-mono font-semibold text-blue-600 dark:text-blue-400'>{groupRatio}x</span>，渠道外采倍率为 <span className='font-mono font-semibold text-amber-600 dark:text-amber-400'>{isSelf ? '0x' : `${costRatio}x`}</span>。利差空间为 <span className='font-mono font-bold text-emerald-600 dark:text-emerald-400'>{(groupRatio - (isSelf ? 0 : (costRatio ?? 0))).toFixed(4)}x</span>{costRatio && costRatio > 0 && !isSelf ? ` (溢价约 ${((groupRatio / costRatio - 1) * 100).toFixed(1)}%)` : ''}。</span>
              )}
            </div>
            <div>
              2. <strong className='text-foreground'>{isUpstreamPerCall ? '用量覆盖与抗抖动保障' : '缓存结算策略'}</strong>: 
              {isUpstreamPerCall ? (
                <span> 该模型上游供货商已配置专属按次结算规则，单次调用固定成本 ${displayCostUSD.toFixed(6)}，有效规避高 Token 生成导致的成本失控风险。</span>
              ) : customerCacheRead === 0 && upstreamCacheRead > 0 ? (
                <span> 平台对客户执行普通输入全额结算，而上游供货商实际返回并享受了 <strong className='text-emerald-600 dark:text-emerald-400 font-mono'>{upstreamCacheRead.toLocaleString()} Tokens</strong> 的缓存折扣，此部分差额优惠全部转化为平台的超额留存利润。</span>
              ) : customerCacheRead > 0 ? (
                <span> 客户享受了平台透明传递的缓存折扣优惠，各项计费与成本按各自倍率同步折算。</span>
              ) : (
                <span> 双方均按常规输入与输出 Tokens 结算，收益结构稳健。</span>
              )}
            </div>
          </div>
        </div>
      </div>
    </Dialog>
  )
}
