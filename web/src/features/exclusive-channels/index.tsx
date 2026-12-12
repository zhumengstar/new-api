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
import {
  BadgeDollarSign,
  Coins,
  ExternalLink,
  ShieldCheck,
  TrendingUp,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { Button } from '@/components/ui/button'
import { getGroups } from '@/features/users/api'
import { cn } from '@/lib/utils'

import { getChannelSources, getChannelTodayIncome } from './api'
import { UpstreamSourcesView } from './components/upstream-sources-view'

export function ExclusiveChannels() {
  const { t } = useTranslation()
  const navigate = useNavigate()

  // 拉取全量分组列表
  const { data: groupsData } = useQuery({
    queryKey: ['exclusive-channel-groups'],
    queryFn: async () => {
      const res = await getGroups()
      return res?.data || []
    },
    staleTime: 5 * 60 * 1000,
  })

  // 拉取今日渠道收入统计（30分钟缓存）
  const { data: todayIncomeData } = useQuery({
    queryKey: ['exclusive-channels-today-income'],
    queryFn: async () => {
      return await getChannelTodayIncome()
    },
    refetchInterval: 30 * 60 * 1000,
    staleTime: 5 * 60 * 1000,
  })

  // 拉取来源数据（与子组件共享同一 queryKey，零重复请求）
  const { data: sourcesData } = useQuery({
    queryKey: ['channel-sources-list'],
    queryFn: async () => {
      const data = await getChannelSources()
      return data || []
    },
    staleTime: 60 * 1000,
  })

  const sourceList = Array.isArray(sourcesData) ? sourcesData : []
  const sumSourceIncome = sourceList.reduce(
    (acc, s) => acc + (s.today_income || 0),
    0
  )
  const sumSourceCost = sourceList.reduce(
    (acc, s) => acc + (s.today_estimated_cost || 0),
    0
  )
  const totalIncome =
    todayIncomeData?.total_income && todayIncomeData.total_income > 0
      ? todayIncomeData.total_income
      : sumSourceIncome
  const totalProfit = totalIncome - sumSourceCost
  const grossMargin =
    totalIncome > 0 ? Math.round((totalProfit / totalIncome) * 1000) / 10 : 0

  const allGroups = groupsData || ['default']

  return (
    <SectionPageLayout fixedContent>
      {/* 顶部标题栏：标题 + 核心经营指标内联展示（省去独立汇总卡片行） */}
      <SectionPageLayout.Title>
        <div className='flex flex-wrap items-center gap-3'>
          <div className='flex items-center gap-2'>
            <ShieldCheck className='size-5 text-primary' />
            <span>{t('Exclusive & Cost', '来源成本')}</span>
          </div>

          <div className='flex flex-wrap items-center gap-2 text-xs font-normal'>
            <span className='inline-flex items-center gap-1 rounded-md border border-emerald-500/25 bg-emerald-500/10 px-2 py-0.5 font-mono text-emerald-700 dark:text-emerald-300'>
              <BadgeDollarSign className='size-3.5' />
              <span className='font-sans text-[11px] opacity-85'>今日收入</span>
              <span className='font-bold'>${totalIncome.toFixed(2)}</span>
            </span>

            <span className='inline-flex items-center gap-1 rounded-md border border-indigo-500/25 bg-indigo-500/10 px-2 py-0.5 font-mono text-indigo-700 dark:text-indigo-300'>
              <Coins className='size-3.5' />
              <span className='font-sans text-[11px] opacity-85'>预计成本</span>
              <span className='font-bold'>~${sumSourceCost.toFixed(2)}</span>
            </span>

            <span
              className={cn(
                'inline-flex items-center gap-1 rounded-md border px-2 py-0.5 font-mono font-semibold',
                totalProfit >= 0
                  ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300'
                  : 'border-rose-500/30 bg-rose-500/10 text-rose-700 dark:text-rose-300'
              )}
            >
              <TrendingUp className='size-3.5' />
              <span>
                {totalProfit >= 0
                  ? `毛利 +$${totalProfit.toFixed(2)} (${grossMargin}%)`
                  : `倒挂 -$${Math.abs(totalProfit).toFixed(2)}`}
              </span>
            </span>
          </div>
        </div>
      </SectionPageLayout.Title>

      <SectionPageLayout.Actions>
        <Button
          variant='secondary'
          size='sm'
          onClick={() => navigate({ to: '/channels' })}
          className='h-8 text-xs'
        >
          <ExternalLink className='size-3.5 mr-1.5' />
          {t('All Channels Configuration', '标准渠道管理')}
        </Button>
      </SectionPageLayout.Actions>

      {/* 主体内容 */}
      <SectionPageLayout.Content>
        <div className='flex h-full min-h-0 flex-col overflow-hidden pb-1'>
          <UpstreamSourcesView
            allGroups={allGroups}
            onNavigateToChannelsWithFilter={(filterText) => {
              navigate({
                to: '/channels',
                search: {
                  filter: filterText,
                },
              })
            }}
          />
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
export default ExclusiveChannels
