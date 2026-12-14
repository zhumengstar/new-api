import { useCallback, useEffect, useMemo, useState } from 'react'
import {
  Activity,
  AlertTriangle,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Clock,
  Copy,
  PauseCircle,
  Play,
  RefreshCw,
} from 'lucide-react'
import { toast } from 'sonner'

import { SectionPageLayout } from '@/components/layout'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Switch } from '@/components/ui/switch'
import { api } from '@/lib/api'
import { cn } from '@/lib/utils'

interface ScheduledTaskState {
  task_key: string
  name: string
  category: string
  interval_desc: string
  description: string
  enabled: boolean
  last_status: string
  last_summary: string
  last_key_info: string
  last_run_at: number
  last_duration_ms: number
  anomaly_count: number
  updated_at: number
}

interface ScheduledTaskRun {
  id: number
  task_key: string
  started_at: number
  duration_ms: number
  status: string
  summary: string
  key_info: string
  detail: string
  anomaly_count: number
}

interface WebReverseAnomalyItem {
  channel_id: number
  channel_name: string
  model_name: string
  mapped_model: string
  is_web_reverse: boolean
  total_count: number
  short_count: number
  short_rate_pct: number
  avg_out_tokens: number
  sample_request_ids?: string[]
}

interface ModelMismatchAnomalyItem {
  channel_id: number
  channel_name: string
  requested_model: string
  upstream_response_model: string
  mismatch_reason: string
  count: number
  sample_request_ids?: string[]
}

interface ErrorSpikeItem {
  channel_id: number
  model_name: string
  error_text: string
  count: number
  avg_sec: number
}

interface AnomalyDetail {
  window_minutes?: number
  ok_count?: number
  err_count?: number
  success_rate_pct?: number
  profit_usd?: number
  loss_count?: number
  loss_usd?: number
  hung_timeout_count?: number
  web_reverse_anomalies?: WebReverseAnomalyItem[]
  model_mismatch_anomalies?: ModelMismatchAnomalyItem[]
  error_spikes?: ErrorSpikeItem[]
}

function formatTs(ts: number): string {
  if (!ts || ts <= 0) return '尚未执行'
  const d = new Date(ts * 1000)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

function parseJSONSafe<T>(raw: string): T | null {
  if (!raw) return null
  try {
    return JSON.parse(raw) as T
  } catch {
    return null
  }
}

const KEY_INFO_LABELS: Record<string, string> = {
  success_rate_pct: '成功率',
  profit_usd: '30m净利',
  loss_usd: '30m亏损',
  model_mismatches: '模型不一致',
  web_reverse_warnings: '官逆/短输出',
  error_spikes: '报错峰值',
  hung_timeouts: '超时>120s',
  probed: '探测渠道',
  recovered: '已恢复',
  channels_updated: '调优渠道',
  users_updated: '调优用户',
}

type TaskFilter = 'all' | 'anomaly' | 'stopped'
type DetailTab = 'overview' | 'mismatch' | 'web_reverse' | 'errors'

export function ScheduledTasksPage() {
  const [tasks, setTasks] = useState<ScheduledTaskState[]>([])
  const [hasAnomaly, setHasAnomaly] = useState(false)
  const [totalAnomalies, setTotalAnomalies] = useState(0)
  const [taskFilter, setTaskFilter] = useState<TaskFilter>('all')
  const [selectedKey, setSelectedKey] = useState<string>('anomaly_and_web_reverse_monitor')
  const [runs, setRuns] = useState<ScheduledTaskRun[]>([])
  const [selectedRunId, setSelectedRunId] = useState<number | null>(null)
  const [detailTab, setDetailTab] = useState<DetailTab>('overview')
  const [showRawJson, setShowRawJson] = useState(false)
  const [loading, setLoading] = useState(false)
  const [runningKey, setRunningKey] = useState<string | null>(null)

  const fetchTasks = useCallback(async () => {
    setLoading(true)
    try {
      const res = await api.get('/api/scheduled_tasks')
      if (res.data?.success) {
        const list: ScheduledTaskState[] = res.data.data || []
        setTasks(list)
        setHasAnomaly(Boolean(res.data.has_anomaly))
        setTotalAnomalies(Number(res.data.total_anomalies || 0))
        if (list.length > 0 && !list.some((t) => t.task_key === selectedKey)) {
          setSelectedKey(list[0].task_key)
        }
      }
    } catch {
      toast.error('获取定时任务状态失败')
    } finally {
      setLoading(false)
    }
  }, [selectedKey])

  const fetchRuns = useCallback(async (taskKey: string) => {
    if (!taskKey) return
    try {
      const res = await api.get(`/api/scheduled_tasks/${encodeURIComponent(taskKey)}/runs?limit=50`)
      if (res.data?.success) {
        const list: ScheduledTaskRun[] = res.data.data || []
        setRuns(list)
        setSelectedRunId((prev) =>
          prev && list.some((r) => r.id === prev) ? prev : (list[0]?.id ?? null)
        )
      }
    } catch {
      toast.error('获取任务执行时间线失败')
    }
  }, [])

  useEffect(() => {
    void fetchTasks()
    const timer = setInterval(() => {
      void fetchTasks()
    }, 30000)
    return () => clearInterval(timer)
  }, [fetchTasks])

  useEffect(() => {
    setShowRawJson(false)
    setDetailTab('overview')
    void fetchRuns(selectedKey)
  }, [selectedKey, fetchRuns])

  const handleToggle = async (taskKey: string, nextEnabled: boolean) => {
    try {
      const res = await api.post(`/api/scheduled_tasks/${encodeURIComponent(taskKey)}/toggle`, {
        enabled: nextEnabled,
      })
      if (res.data?.success) {
        toast.success(nextEnabled ? '任务已启动' : '任务已停止')
        await fetchTasks()
      }
    } catch {
      toast.error('切换任务状态失败')
    }
  }

  const handleRunNow = async (taskKey: string) => {
    setRunningKey(taskKey)
    try {
      const res = await api.post(`/api/scheduled_tasks/${encodeURIComponent(taskKey)}/run`)
      if (res.data?.success) {
        toast.success('已立即执行并更新记录')
        setSelectedKey(taskKey)
        await fetchTasks()
        await fetchRuns(taskKey)
      }
    } catch {
      toast.error('手动触发执行失败')
    } finally {
      setRunningKey(null)
    }
  }

  const copyText = async (text: string) => {
    try {
      await navigator.clipboard.writeText(text)
      toast.success(`已复制: ${text}`)
    } catch {
      toast.error('复制失败')
    }
  }

  const filteredTasks = useMemo(() => {
    if (taskFilter === 'anomaly') return tasks.filter((t) => t.enabled && t.anomaly_count > 0)
    if (taskFilter === 'stopped') return tasks.filter((t) => !t.enabled)
    return tasks
  }, [tasks, taskFilter])

  const enabledCount = useMemo(() => tasks.filter((t) => t.enabled).length, [tasks])
  const selectedTask = useMemo(
    () => tasks.find((t) => t.task_key === selectedKey) || null,
    [tasks, selectedKey]
  )
  const selectedRun = useMemo(
    () => runs.find((r) => r.id === selectedRunId) || runs[0] || null,
    [runs, selectedRunId]
  )
  const parsedDetail = useMemo(
    () => parseJSONSafe<AnomalyDetail>(selectedRun?.detail || ''),
    [selectedRun]
  )
  const selectedKeyInfo = useMemo(
    () => parseJSONSafe<Record<string, unknown>>(selectedRun?.key_info || selectedTask?.last_key_info || ''),
    [selectedRun, selectedTask]
  )

  const mismatchList = parsedDetail?.model_mismatch_anomalies || []
  const webReverseList = parsedDetail?.web_reverse_anomalies || []
  const errorSpikeList = parsedDetail?.error_spikes || []
  const hasStructuredAnomalies =
    mismatchList.length > 0 || webReverseList.length > 0 || errorSpikeList.length > 0

  return (
    <SectionPageLayout fixedContent>
      <SectionPageLayout.Title>
        <span className='flex items-center gap-2'>
          <Activity className='text-primary h-4 w-4' />
          <span>定时任务监控</span>
          {hasAnomaly ? (
            <Badge variant='destructive' className='text-[11px]'>
              异常 {totalAnomalies} 项
            </Badge>
          ) : (
            <Badge className='bg-emerald-600 text-[11px] text-white'>运行正常</Badge>
          )}
        </span>
      </SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <div className='flex items-center gap-2'>
          <span className='text-muted-foreground hidden text-xs sm:inline'>
            已启用 {enabledCount}/{tasks.length} 个任务
          </span>
          <Button
            variant='outline'
            size='sm'
            disabled={loading}
            onClick={() => {
              void fetchTasks()
              void fetchRuns(selectedKey)
            }}
          >
            <RefreshCw className={cn('mr-1.5 h-3.5 w-3.5', loading && 'animate-spin')} />
            刷新
          </Button>
        </div>
      </SectionPageLayout.Actions>

      <SectionPageLayout.Content className='flex min-h-0 flex-col gap-3 overflow-hidden'>
        {/* 顶部紧凑状态条 */}
        {hasAnomaly ? (
          <div className='flex flex-wrap items-center justify-between gap-2 rounded-lg border border-red-500/40 bg-red-500/10 px-3 py-2 text-xs text-red-700 dark:text-red-300'>
            <div className='flex items-center gap-2'>
              <AlertTriangle className='h-4 w-4 shrink-0 text-red-600' />
              <span className='font-medium'>
                当前检测到 {totalAnomalies} 项异常（模型不一致 / 官逆短输出 / 报错峰值），点击左侧任务与时间线可按条排查。
              </span>
            </div>
            <Button
              size='sm'
              variant='destructive'
              className='h-7 text-xs'
              onClick={() => setSelectedKey('anomaly_and_web_reverse_monitor')}
            >
              定位异常巡检
            </Button>
          </div>
        ) : (
          <div className='flex items-center gap-2 rounded-lg border border-emerald-500/30 bg-emerald-500/5 px-3 py-2 text-xs text-emerald-700 dark:text-emerald-300'>
            <CheckCircle2 className='h-4 w-4 shrink-0 text-emerald-600' />
            <span>全站定时任务运行正常（每 5 分钟自动巡检一次）。</span>
          </div>
        )}

        {/* 主体三栏紧凑布局：左侧任务列表 | 中间按时间列表 | 右侧详情面板 */}
        <div className='grid min-h-0 flex-1 gap-3 lg:grid-cols-12'>
          {/* 左栏：定时任务列表 + 启停控制 */}
          <Card className='flex min-h-0 flex-col lg:col-span-4'>
            <CardHeader className='space-y-2 border-b px-3 py-2.5'>
              <div className='flex items-center justify-between'>
                <CardTitle className='text-sm'>定时任务 ({filteredTasks.length})</CardTitle>
                <div className='flex gap-1'>
                  {(
                    [
                      ['all', '全部'],
                      ['anomaly', '异常'],
                      ['stopped', '已停'],
                    ] as const
                  ).map(([key, label]) => (
                    <Button
                      key={key}
                      type='button'
                      size='sm'
                      variant={taskFilter === key ? 'default' : 'ghost'}
                      className='h-6 px-2 text-[11px]'
                      onClick={() => setTaskFilter(key)}
                    >
                      {label}
                    </Button>
                  ))}
                </div>
              </div>
            </CardHeader>
            <CardContent className='min-h-0 flex-1 space-y-1.5 overflow-y-auto p-2'>
              {filteredTasks.map((task) => {
                const isSelected = task.task_key === selectedKey
                return (
                  <div
                    key={task.task_key}
                    onClick={() => setSelectedKey(task.task_key)}
                    className={cn(
                      'hover:bg-muted/50 cursor-pointer rounded-md border p-2.5 transition-colors',
                      isSelected && 'border-primary bg-primary/5',
                      task.anomaly_count > 0 && task.enabled && !isSelected && 'border-red-500/40'
                    )}
                  >
                    <div className='flex items-center justify-between gap-2'>
                      <div className='min-w-0 flex-1'>
                        <div className='flex items-center gap-1.5'>
                          <span
                            className={cn(
                              'h-2 w-2 shrink-0 rounded-full',
                              !task.enabled
                                ? 'bg-muted-foreground/40'
                                : task.anomaly_count > 0
                                  ? 'bg-red-500'
                                  : 'bg-emerald-500'
                            )}
                          />
                          <span className='truncate text-xs font-semibold'>{task.name}</span>
                        </div>
                        <div className='text-muted-foreground mt-0.5 flex items-center gap-2 text-[11px]'>
                          <span className='inline-flex items-center gap-0.5'>
                            <Clock className='h-3 w-3' />
                            {task.interval_desc}
                          </span>
                          <span>·</span>
                          <span>{formatTs(task.last_run_at)}</span>
                        </div>
                      </div>
                      <div
                        className='flex shrink-0 items-center gap-1.5'
                        onClick={(e) => e.stopPropagation()}
                      >
                        <Button
                          size='icon'
                          variant='ghost'
                          className='h-6 w-6'
                          title='立即执行'
                          disabled={runningKey === task.task_key}
                          onClick={() => void handleRunNow(task.task_key)}
                        >
                          <Play
                            className={cn(
                              'h-3.5 w-3.5',
                              runningKey === task.task_key && 'animate-pulse text-primary'
                            )}
                          />
                        </Button>
                        <Switch
                          checked={task.enabled}
                          onCheckedChange={(v) => void handleToggle(task.task_key, v)}
                          aria-label={`启停 ${task.name}`}
                        />
                      </div>
                    </div>
                    <div className='mt-1.5 flex items-center justify-between gap-2 text-[11px]'>
                      <span className='text-muted-foreground truncate'>
                        {task.last_summary || '等待执行'}
                      </span>
                      {!task.enabled ? (
                        <Badge variant='outline' className='h-4 shrink-0 px-1 text-[10px]'>
                          <PauseCircle className='mr-0.5 h-2.5 w-2.5' />
                          已停
                        </Badge>
                      ) : task.anomaly_count > 0 ? (
                        <Badge variant='destructive' className='h-4 shrink-0 px-1 text-[10px]'>
                          异常 {task.anomaly_count}
                        </Badge>
                      ) : null}
                    </div>
                  </div>
                )
              })}
            </CardContent>
          </Card>

          {/* 中栏：按时间每条点击 */}
          <Card className='flex min-h-0 flex-col lg:col-span-3'>
            <CardHeader className='border-b px-3 py-2.5'>
              <CardTitle className='flex items-center justify-between text-sm'>
                <span>执行时间线</span>
                <span className='text-muted-foreground text-xs font-normal'>{runs.length} 条</span>
              </CardTitle>
            </CardHeader>
            <CardContent className='min-h-0 flex-1 space-y-1.5 overflow-y-auto p-2'>
              {runs.length === 0 ? (
                <div className='text-muted-foreground flex h-32 flex-col items-center justify-center gap-2 text-center text-xs'>
                  <span>暂无历史执行记录</span>
                  {selectedTask && (
                    <Button
                      size='sm'
                      variant='outline'
                      className='h-7 text-xs'
                      disabled={runningKey === selectedTask.task_key}
                      onClick={() => void handleRunNow(selectedTask.task_key)}
                    >
                      <Play className='mr-1 h-3 w-3' />
                      立即执行一次
                    </Button>
                  )}
                </div>
              ) : (
                runs.map((run) => {
                  const active = selectedRun?.id === run.id
                  return (
                    <button
                      key={run.id}
                      type='button'
                      onClick={() => setSelectedRunId(run.id)}
                      className={cn(
                        'hover:bg-muted/60 w-full rounded-md border p-2 text-left transition-colors',
                        active && 'border-primary bg-primary/5'
                      )}
                    >
                      <div className='flex items-center justify-between gap-1'>
                        <span className='font-mono text-[11px] font-semibold'>
                          {formatTs(run.started_at)}
                        </span>
                        {run.anomaly_count > 0 || run.status === 'warn' ? (
                          <Badge variant='destructive' className='h-4 px-1 text-[10px]'>
                            异常 {run.anomaly_count}
                          </Badge>
                        ) : (
                          <Badge className='h-4 bg-emerald-600 px-1 text-[10px] text-white'>
                            正常
                          </Badge>
                        )}
                      </div>
                      <div className='text-muted-foreground mt-1 line-clamp-2 text-[11px]'>
                        {run.summary}
                      </div>
                      <div className='text-muted-foreground mt-0.5 text-[10px]'>
                        耗时 {run.duration_ms}ms
                      </div>
                    </button>
                  )
                })
              )}
            </CardContent>
          </Card>

          {/* 右栏：关键信息指标 + 分类异常明细 */}
          <Card className='flex min-h-0 flex-col lg:col-span-5'>
            <CardHeader className='space-y-1.5 border-b px-4 py-2.5'>
              <div className='flex items-center justify-between gap-2'>
                <CardTitle className='truncate text-sm'>
                  {selectedTask?.name || selectedKey}
                </CardTitle>
                {selectedTask && (
                  <Button
                    size='sm'
                    variant='outline'
                    className='h-7 px-2 text-xs'
                    disabled={runningKey === selectedTask.task_key}
                    onClick={() => void handleRunNow(selectedTask.task_key)}
                  >
                    <Play className='mr-1 h-3 w-3' />
                    立即执行
                  </Button>
                )}
              </div>
              {selectedTask?.description && (
                <p className='text-muted-foreground text-xs'>{selectedTask.description}</p>
              )}
            </CardHeader>

            <CardContent className='min-h-0 flex-1 space-y-3 overflow-y-auto p-3'>
              {/* 关键指标徽章区 */}
              {selectedKeyInfo && Object.keys(selectedKeyInfo).length > 0 && (
                <div className='grid grid-cols-2 gap-1.5 sm:grid-cols-3'>
                  {Object.entries(selectedKeyInfo).map(([k, v]) => (
                    <div key={k} className='bg-muted/40 rounded border px-2.5 py-1.5'>
                      <div className='text-muted-foreground text-[10px]'>
                        {KEY_INFO_LABELS[k] || k}
                      </div>
                      <div className='font-mono text-xs font-semibold'>{String(v)}</div>
                    </div>
                  ))}
                </div>
              )}

              {!selectedRun ? (
                <div className='text-muted-foreground py-12 text-center text-xs'>
                  请从左侧选择任务或时间线记录查看详细诊断信息
                </div>
              ) : (
                <>
                  {/* 异常分类标签页 */}
                  {hasStructuredAnomalies && (
                    <div className='flex flex-wrap gap-1 border-b pb-2'>
                      {(
                        [
                          ['overview', '全部概览'],
                          ['mismatch', `模型不一致 (${mismatchList.length})`],
                          ['web_reverse', `官逆/短输出 (${webReverseList.length})`],
                          ['errors', `报错峰值 (${errorSpikeList.length})`],
                        ] as const
                      ).map(([tabKey, label]) => (
                        <Button
                          key={tabKey}
                          type='button'
                          size='sm'
                          variant={detailTab === tabKey ? 'default' : 'outline'}
                          className='h-7 px-2.5 text-xs'
                          onClick={() => setDetailTab(tabKey)}
                        >
                          {label}
                        </Button>
                      ))}
                    </div>
                  )}

                  {/* 模型不一致明细 */}
                  {(detailTab === 'overview' || detailTab === 'mismatch') &&
                    mismatchList.length > 0 && (
                      <div className='space-y-1.5'>
                        <h4 className='text-xs font-semibold text-orange-600 dark:text-orange-400'>
                          上游返回模型不一致（已改写正常返回给用户）
                        </h4>
                        {mismatchList.map((item, idx) => (
                          <div
                            key={`${item.channel_id}-${item.requested_model}-${idx}`}
                            className='rounded border border-orange-500/30 bg-orange-500/5 p-2 text-xs'
                          >
                            <div className='flex items-center justify-between gap-2'>
                              <span className='truncate font-semibold'>
                                #{item.channel_id} {item.channel_name}
                              </span>
                              <Badge variant='destructive' className='h-5 shrink-0 text-[10px]'>
                                {item.mismatch_reason} · {item.count} 次
                              </Badge>
                            </div>
                            <div className='text-muted-foreground mt-1 text-[11px]'>
                              请求 <code>{item.requested_model}</code> → 上游返回{' '}
                              <code className='text-red-600 dark:text-red-400'>
                                {item.upstream_response_model}
                              </code>
                            </div>
                            {item.sample_request_ids && item.sample_request_ids.length > 0 && (
                              <div className='mt-1 flex flex-wrap gap-1'>
                                {item.sample_request_ids.map((rid) => (
                                  <button
                                    key={rid}
                                    type='button'
                                    onClick={() => void copyText(rid)}
                                    className='bg-background hover:bg-muted inline-flex items-center gap-1 rounded border px-1.5 py-0.5 font-mono text-[10px]'
                                    title='点击复制请求号'
                                  >
                                    {rid}
                                    <Copy className='h-2.5 w-2.5 opacity-60' />
                                  </button>
                                ))}
                              </div>
                            )}
                          </div>
                        ))}
                      </div>
                    )}

                  {/* 官逆 / 短输出明细 */}
                  {(detailTab === 'overview' || detailTab === 'web_reverse') &&
                    webReverseList.length > 0 && (
                      <div className='space-y-1.5'>
                        <h4 className='text-xs font-semibold text-red-600 dark:text-red-400'>
                          官逆 / 短输出异常（prompt&gt;=500 且 out&lt;60）
                        </h4>
                        {webReverseList.map((item, idx) => (
                          <div
                            key={`${item.channel_id}-${item.model_name}-${idx}`}
                            className='rounded border border-red-500/30 bg-red-500/5 p-2 text-xs'
                          >
                            <div className='flex items-center justify-between gap-2'>
                              <span className='truncate font-semibold'>
                                #{item.channel_id} {item.channel_name}
                              </span>
                              <Badge variant='destructive' className='h-5 shrink-0 text-[10px]'>
                                {item.short_count}/{item.total_count}（
                                {item.short_rate_pct.toFixed(1)}%）
                              </Badge>
                            </div>
                            <div className='text-muted-foreground mt-1 text-[11px]'>
                              <code>{item.model_name}</code> → <code>{item.mapped_model}</code> · 均出{' '}
                              {item.avg_out_tokens} tok
                            </div>
                            {item.sample_request_ids && item.sample_request_ids.length > 0 && (
                              <div className='mt-1 flex flex-wrap gap-1'>
                                {item.sample_request_ids.map((rid) => (
                                  <button
                                    key={rid}
                                    type='button'
                                    onClick={() => void copyText(rid)}
                                    className='bg-background hover:bg-muted inline-flex items-center gap-1 rounded border px-1.5 py-0.5 font-mono text-[10px]'
                                    title='点击复制请求号'
                                  >
                                    {rid}
                                    <Copy className='h-2.5 w-2.5 opacity-60' />
                                  </button>
                                ))}
                              </div>
                            )}
                          </div>
                        ))}
                      </div>
                    )}

                  {/* 高频报错峰值 */}
                  {(detailTab === 'overview' || detailTab === 'errors') &&
                    errorSpikeList.length > 0 && (
                      <div className='space-y-1.5'>
                        <h4 className='text-xs font-semibold text-amber-600 dark:text-amber-400'>
                          高频报错通道/模型（&gt;= 10 次）
                        </h4>
                        {errorSpikeList.map((sp, idx) => (
                          <div
                            key={`${sp.channel_id}-${sp.model_name}-${idx}`}
                            className='bg-muted/30 rounded border p-2 text-xs'
                          >
                            <div className='flex items-center justify-between gap-2'>
                              <span className='font-semibold'>
                                #{sp.channel_id} · {sp.model_name}
                              </span>
                              <span className='font-mono text-[11px] text-red-600'>
                                {sp.count} 次 · 均 {sp.avg_sec}s
                              </span>
                            </div>
                            <div className='text-muted-foreground mt-0.5 break-all text-[11px]'>
                              {sp.error_text}
                            </div>
                          </div>
                        ))}
                      </div>
                    )}

                  {/* 折叠原始 JSON，避免刷屏 */}
                  <div className='border-t pt-2'>
                    <button
                      type='button'
                      className='text-muted-foreground hover:text-foreground flex items-center gap-1 text-xs'
                      onClick={() => setShowRawJson((v) => !v)}
                    >
                      {showRawJson ? (
                        <ChevronDown className='h-3.5 w-3.5' />
                      ) : (
                        <ChevronRight className='h-3.5 w-3.5' />
                      )}
                      <span>查看本次执行原始 JSON 数据</span>
                    </button>
                    {showRawJson && (
                      <pre className='bg-muted/40 mt-2 max-h-56 overflow-auto rounded border p-2.5 font-mono text-[11px]'>
                        {JSON.stringify(
                          parseJSONSafe(selectedRun.detail) || selectedRun.detail || {},
                          null,
                          2
                        )}
                      </pre>
                    )}
                  </div>
                </>
              )}
            </CardContent>
          </Card>
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
