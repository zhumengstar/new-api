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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { getRouteApi, useNavigate } from '@tanstack/react-router'
import { Ban, Bug, Eye, EyeOff, ShieldAlert } from 'lucide-react'
import { useCallback, useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { SectionPageLayout } from '@/components/layout'
import type { NavGroup } from '@/components/layout/types'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/switch'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { CacheStatsDialog } from '@/features/system-settings/general/channel-affinity/cache-stats-dialog'
import { useSidebarConfig } from '@/hooks/use-sidebar-config'
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import { SensitiveWordsConfigDialog } from './components/dialogs/sensitive-words-config-dialog'
import { UserInfoDialog } from './components/dialogs/user-info-dialog'
import {
  type LogsViewScope,
  UsageLogsProvider,
  useLogsViewScope,
  useUsageLogsContext,
} from './components/usage-logs-provider'
import { UsageLogsTable } from './components/usage-logs-table'
import {
  isUsageLogsSectionId,
  USAGE_LOGS_DEFAULT_SECTION,
  type UsageLogsSectionId,
} from './section-registry'

const route = getRouteApi('/_authenticated/usage-logs/$section')
const TASK_LOG_SECTIONS = ['drawing', 'task'] as const

const SECTION_META: Record<UsageLogsSectionId, { titleKey: string }> = {
  common: {
    titleKey: 'Common Logs',
  },
  drawing: {
    titleKey: 'Drawing Logs',
  },
  task: {
    titleKey: 'Task Logs',
  },
}

function UsageLogsContent() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const params = route.useParams()
  const activeCategory: UsageLogsSectionId =
    params.section && isUsageLogsSectionId(params.section)
      ? params.section
      : USAGE_LOGS_DEFAULT_SECTION
  const {
    selectedUserId,
    userInfoDialogOpen,
    setUserInfoDialogOpen,
    affinityTarget,
    affinityDialogOpen,
    setAffinityDialogOpen,
    sensitiveConfigOpen,
    setSensitiveConfigOpen,
    showErrorLogs,
    setShowErrorLogs,
  } = useUsageLogsContext()
  const { canManageScope, viewScope, setViewScope } = useLogsViewScope()
  const queryClient = useQueryClient()

  const { data: errorLogEnabled = false } = useQuery({
    queryKey: ['option-error-log-enabled'],
    queryFn: async () => {
      try {
        const res = await api.get<{
          success: boolean
          data: Array<{ key: string; value: string }>
        }>('/api/option/')
        const options = requireServerSuccess(res.data).data || []
        const item = options.find((o) => o.key === 'ErrorLogEnabled')
        return item?.value === 'true'
      } catch {
        return false
      }
    },
    enabled: canManageScope,
    staleTime: 30_000,
  })

  const toggleErrorLogMutation = useMutation({
    mutationFn: async (nextVal: boolean) => {
      const res = await api.put<{ success: boolean; message?: string }>(
        '/api/option/',
        {
          key: 'ErrorLogEnabled',
          value: String(nextVal),
        }
      )
      return requireServerSuccess(res.data)
    },
    onSuccess: (_, nextVal) => {
      queryClient.setQueryData(['option-error-log-enabled'], nextVal)
      toast.success(
        nextVal
          ? '已开启报错日志记录（即时生效）'
          : '已关闭报错日志记录（即时生效）'
      )
    },
    onError: (err: any) => {
      toast.error(err?.message || '切换报错日志开关失败')
    },
  })

  const { data: liteBlockEnabled = true } = useQuery({
    queryKey: ['option-lite-nginx-block-enabled'],
    queryFn: async () => {
      try {
        const res = await api.get<{
          success: boolean
          data: Array<{ key: string; value: string }>
        }>('/api/option/')
        const options = requireServerSuccess(res.data).data || []
        const item = options.find((o) => o.key === 'LiteModelNginxBlockEnabled')
        return item ? item.value === 'true' : true
      } catch {
        return true
      }
    },
    enabled: canManageScope,
    staleTime: 30_000,
  })

  const toggleLiteBlockMutation = useMutation({
    mutationFn: async (nextVal: boolean) => {
      const res = await api.put<{ success: boolean; message?: string }>(
        '/api/option/',
        {
          key: 'LiteModelNginxBlockEnabled',
          value: String(nextVal),
        }
      )
      return requireServerSuccess(res.data)
    },
    onSuccess: (_, nextVal) => {
      queryClient.setQueryData(['option-lite-nginx-block-enabled'], nextVal)
      toast.success(
        nextVal
          ? '已开启 Nginx 源头拦截 lite 模型（即时生效）'
          : '已关闭 Nginx 源头拦截 lite 模型（即时生效）'
      )
    },
    onError: (err: any) => {
      toast.error(err?.message || '切换 lite 模型拦截开关失败')
    },
  })
  const tabNavGroups = useMemo<NavGroup[]>(
    () => [
      {
        title: 'Task Logs',
        items: TASK_LOG_SECTIONS.map((section) => ({
          title: SECTION_META[section].titleKey,
          url: `/usage-logs/${section}`,
        })),
      },
    ],
    []
  )
  const filteredTabGroups = useSidebarConfig(tabNavGroups)
  const visibleSections = useMemo(
    () =>
      (filteredTabGroups[0]?.items ?? [])
        .map((item) => {
          if (!('url' in item) || typeof item.url !== 'string') return null
          return item.url.split('/').pop() ?? null
        })
        .filter((section): section is UsageLogsSectionId =>
          Boolean(section && isUsageLogsSectionId(section))
        ),
    [filteredTabGroups]
  )

  const handleSectionChange = useCallback(
    (section: string) => {
      void navigate({
        to: '/usage-logs/$section',
        params: { section: section as UsageLogsSectionId },
      })
    },
    [navigate]
  )

  const handleViewScopeChange = useCallback(
    (scope: string) => {
      if (scope === 'all' || scope === 'self') {
        setViewScope(scope as LogsViewScope)
      }
    },
    [setViewScope]
  )

  const pageMeta =
    activeCategory === 'common' ? SECTION_META.common : SECTION_META.task
  const showTaskSwitcher =
    activeCategory !== 'common' && visibleSections.length > 1

  return (
    <>
      <SectionPageLayout fixedContent>
        <SectionPageLayout.Title>
          {t(pageMeta.titleKey)}
        </SectionPageLayout.Title>
        <SectionPageLayout.Actions>
          {canManageScope && (
            <div className='flex items-center gap-2 max-sm:w-full max-sm:overflow-x-auto max-sm:flex-nowrap max-sm:pb-1'>
              <Button
                variant='outline'
                size='sm'
                onClick={() => {
                  const next = !showErrorLogs
                  setShowErrorLogs(next)
                  toast.success(
                    next ? '已开启列表展示报错日志' : '已隐藏列表中的报错日志'
                  )
                }}
                className={
                  showErrorLogs
                    ? 'h-8 shrink-0 whitespace-nowrap text-xs font-medium border-rose-500/35 bg-rose-500/[0.06] text-rose-600 dark:text-rose-400 hover:bg-rose-500/15'
                    : 'h-8 shrink-0 whitespace-nowrap text-xs font-medium text-muted-foreground hover:text-foreground'
                }
                title='切换是否在当前使用日志列表中展示报错日志（type=5）'
              >
                {showErrorLogs ? (
                  <Eye className='mr-1.5 h-3.5 w-3.5' />
                ) : (
                  <EyeOff className='mr-1.5 h-3.5 w-3.5' />
                )}
                {showErrorLogs ? '展示报错' : '不展示报错'}
              </Button>
              <label
                className='inline-flex h-8 shrink-0 cursor-pointer items-center gap-1.5 rounded-md border border-border/70 bg-background px-2.5 text-xs font-medium whitespace-nowrap shadow-2xs hover:bg-muted/40 transition-colors select-none'
                title='控制是否在 Nginx 源头直接拦截所有 lite 系列模型请求'
              >
                <Ban className='size-3.5 text-amber-500' />
                <span>lite拦截</span>
                <Switch
                  checked={liteBlockEnabled}
                  disabled={toggleLiteBlockMutation.isPending}
                  onCheckedChange={(checked) =>
                    toggleLiteBlockMutation.mutate(Boolean(checked))
                  }
                  className='scale-80'
                />
              </label>
              <label
                className='inline-flex h-8 shrink-0 cursor-pointer items-center gap-1.5 rounded-md border border-border/70 bg-background px-2.5 text-xs font-medium whitespace-nowrap shadow-2xs hover:bg-muted/40 transition-colors select-none'
                title='控制是否记录并落库请求报错日志（type=5），关闭后不再写入错误日志'
              >
                <Bug className='size-3.5 text-rose-500' />
                <span>报错日志</span>
                <Switch
                  checked={errorLogEnabled}
                  disabled={toggleErrorLogMutation.isPending}
                  onCheckedChange={(checked) =>
                    toggleErrorLogMutation.mutate(Boolean(checked))
                  }
                  className='scale-80'
                />
              </label>
              <Button
                variant='outline'
                size='sm'
                onClick={() => setSensitiveConfigOpen(true)}
                className='h-8 shrink-0 whitespace-nowrap text-xs font-medium border-amber-500/30 text-amber-600 dark:text-amber-400 hover:bg-amber-500/10'
              >
                <ShieldAlert className='mr-1.5 h-3.5 w-3.5 text-amber-500' />
                {t('Sensitive Words & Billing', '敏感词与计费设置')}
              </Button>
              <Tabs value={viewScope} onValueChange={handleViewScopeChange} className='shrink-0'>
                <TabsList>
                  <TabsTrigger value='all'>{t('All')}</TabsTrigger>
                  <TabsTrigger value='self'>{t('Only Mine')}</TabsTrigger>
                </TabsList>
              </Tabs>
            </div>
          )}
        </SectionPageLayout.Actions>
        <SectionPageLayout.Content>
          <div className='flex h-full min-h-0 flex-col gap-2'>
            {showTaskSwitcher && (
              <Tabs value={activeCategory} onValueChange={handleSectionChange}>
                <TabsList className='max-w-full flex-wrap justify-start group-data-horizontal/tabs:h-auto'>
                  {visibleSections.map((section) => (
                    <TabsTrigger key={section} value={section}>
                      {t(SECTION_META[section].titleKey)}
                    </TabsTrigger>
                  ))}
                </TabsList>
              </Tabs>
            )}
            <div className='min-h-0 flex-1'>
              <UsageLogsTable logCategory={activeCategory} />
            </div>
          </div>
        </SectionPageLayout.Content>
      </SectionPageLayout>

      <UserInfoDialog
        userId={selectedUserId}
        open={userInfoDialogOpen}
        onOpenChange={setUserInfoDialogOpen}
      />

      <CacheStatsDialog
        open={affinityDialogOpen}
        onOpenChange={setAffinityDialogOpen}
        target={
          affinityTarget
            ? {
                rule_name: affinityTarget.rule_name || '',
                using_group:
                  affinityTarget.using_group ||
                  affinityTarget.selected_group ||
                  '',
                key_hint: affinityTarget.key_hint || '',
                key_fp: affinityTarget.key_fp || '',
              }
            : null
        }
      />

      <SensitiveWordsConfigDialog
        open={sensitiveConfigOpen}
        onOpenChange={setSensitiveConfigOpen}
      />
    </>
  )
}

export function UsageLogs() {
  return (
    <UsageLogsProvider>
      <UsageLogsContent />
    </UsageLogsProvider>
  )
}
