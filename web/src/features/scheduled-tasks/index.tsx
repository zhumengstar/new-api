import { useCallback, useEffect, useMemo, useState } from 'react'
import {
  Activity,
  AlertTriangle,
  CheckCircle2,
  Clock,
  PauseCircle,
  Play,
  RefreshCw,
} from 'lucide-react'
import { toast } from 'sonner'

import { SectionPageLayout } from '@/components/layout'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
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

interface ErrorSpikeItem {
  channel_id: number
  model_name: string
  error_text: string
  count: number
  avg_sec: number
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
  if (!ts) return '未执行'
  const d = new Date(ts * 1000)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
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
  web_reverse_warnings: '官逆/短拒答',
  model_mismatches: '模型不一致',
  error_spikes: '报错峰值',
  hung_timeouts: '超时>120s',
  probed: '探测渠道',
  recovered: '已恢复',
  channels_updated: '调优渠道',
  users_updated: '调优用户',
}

export function ScheduledTasksPage() {
  const [tasks, setTasks] = useState<ScheduledTaskState[]>([])
  const [hasAnomaly, setHasAnomaly] = useState(false)
  const [totalAnomalies, setTotalAnomalies] = useState(0)
  const [selectedKey, setSelectedKey] = useState<string>('anomaly_and_web_reverse_monitor')
  const [runs, setRuns] = useState<ScheduledTaskRun[]>([])
  const [selectedRunId, setSelectedRunId] = useState<number | null>(null)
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

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        <span className='flex items-center gap-2'>
          <Activity className='text-primary h-5 w-5' />
          <span>定时任务监控（管理员专用）</span>
        </span>
      </SectionPageLayout.Title>
      <SectionPageLayout.Actions>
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
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content className='space-y-4'>
        {hasAnomaly ? (
          <Alert variant='destructive'>
            <AlertTriangle className='h-4 w-4' />
            <AlertTitle>检测到 {totalAnomalies} 项运行异常（含官逆/短拒答或报错峰值）</AlertTitle>
            <AlertDescription className='flex items-center justify-between'>
              <span>请点击下方异常任务的时间线记录查看具体触发渠道、报错详情与示例请求号。</span>
              <Button
                size='sm'
                variant='outline'
                onClick={() => setSelectedKey('anomaly_and_web_reverse_monitor')}
              >
                查看异常巡检
              </Button>
            </AlertDescription>
          </Alert>
        ) : (
          <Alert className='border-emerald-500/30 bg-emerald-500/5 text-emerald-700 dark:text-emerald-300'>
            <CheckCircle2 className='h-4 w-4 text-emerald-600' />
            <AlertTitle>全站定时任务运行正常</AlertTitle>
            <AlertDescription>
              所有已启用的定时任务与异常巡检均未发现高危异常（每 5 分钟自动巡检一次）。
            </AlertDescription>
          </Alert>
        )}

        {/* 任务卡片与启停控制 */}
        <div className='grid gap-3 md:grid-cols-2 xl:grid-cols-3'>
          {tasks.map((task) => {
            const keyInfo = parseJSONSafe<Record<string, unknown>>(task.last_key_info)
            const isSelected = task.task_key === selectedKey
            return (
              <Card
                key={task.task_key}
                className={cn(
                  'cursor-pointer transition-all',
                  isSelected && 'ring-primary ring-2',
                  task.anomaly_count > 0 && task.enabled && 'border-red-500/50'
                )}
                onClick={() => setSelectedKey(task.task_key)}
              >
                <CardHeader className='pb-2'>
                  <div className='flex items-start justify-between gap-2'>
                    <div className='min-w-0'>
                      <CardTitle className='text-sm font-semibold'>{task.name}</CardTitle>
                      <div className='mt-1 flex flex-wrap items-center gap-1.5'>
                        <Badge variant='secondary' className='text-[11px]'>
                          <Clock className='mr-1 h-3 w-3' />
                          {task.interval_desc}
                        </Badge>
                        {!task.enabled ? (
                          <Badge variant='outline' className='text-muted-foreground text-[11px]'>
                            <PauseCircle className='mr-1 h-3 w-3' />
                            已停止
                          </Badge>
                        ) : task.anomaly_count > 0 ? (
                          <Badge variant='destructive' className='text-[11px]'>
                            异常 {task.anomaly_count} 项
                          </Badge>
                        ) : (
                          <Badge className='bg-emerald-600 text-[11px] text-white'>正常</Badge>
                        )}
                      </div>
                    </div>
                    <div
                      className='flex items-center gap-2'
                      onClick={(e) => e.stopPropagation()}
                    >
                      <Button
                        size='sm'
                        variant='ghost'
                        className='h-7 px-2 text-xs'
                        disabled={runningKey === task.task_key}
                        onClick={() => void handleRunNow(task.task_key)}
                      >
                        <Play className='mr-1 h-3 w-3' />
                        {runningKey === task.task_key ? '执行中' : '立即执行'}
                      </Button>
                      <Switch
                        checked={task.enabled}
                        onCheckedChange={(v) => void handleToggle(task.task_key, v)}
                        aria-label={`启停 ${task.name}`}
                      />
                    </div>
                  </div>
                </CardHeader>
                <CardContent className='space-y-2 pt-0 text-xs'>
                  <p className='text-muted-foreground line-clamp-2'>{task.description}</p>
                  <div className='bg-muted/50 rounded px-2 py-1.5 font-medium'>
                    {task.last_summary || '暂无执行摘要'}
                  </div>
                  {keyInfo && Object.keys(keyInfo).length > 0 && (
                    <div className='flex flex-wrap gap-1'>
                      {Object.entries(keyInfo).map(([k, v]) => (
                        <span
                          key={k}
                          className='bg-background rounded border px-1.5 py-0.5 font-mono text-[11px]'
                        >
                          {KEY_INFO_LABELS[k] || k}: {String(v)}
                        </span>
                      ))}
                    </div>
                  )}
                  <div className='text-muted-foreground flex justify-between text-[11px]'>
                    <span>上次执行: {formatTs(task.last_run_at)}</span>
                    <span>耗时: {task.last_duration_ms}ms</span>
                  </div>
                </CardContent>
              </Card>
            )
          })}
        </div>

        {/* 按时间每条点击查看执行详情 */}
        <Card>
          <CardHeader className='pb-3'>
            <CardTitle className='flex items-center justify-between text-base'>
              <span>
                执行时间线：{selectedTask?.name || selectedKey}（按时间每条点击查看详情）
              </span>
              <span className='text-muted-foreground text-xs font-normal'>
                共 {runs.length} 条记录
              </span>
            </CardTitle>
          </CardHeader>
          <CardContent>
            <div className='grid gap-4 lg:grid-cols-12'>
              {/* 左侧按时间列表 */}
              <div className='max-h-[460px] space-y-1.5 overflow-y-auto pr-1 lg:col-span-5'>
                {runs.length === 0 ? (
                  <div className='text-muted-foreground py-8 text-center text-sm'>
                    暂无执行记录，可点击卡片右上角「立即执行」触发一次。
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
                          'hover:bg-muted/60 w-full rounded-md border p-2.5 text-left transition-colors',
                          active && 'border-primary bg-primary/5'
                        )}
                      >
                        <div className='flex items-center justify-between gap-2'>
                          <span className='font-mono text-xs font-semibold'>
                            {formatTs(run.started_at)}
                          </span>
                          <div className='flex items-center gap-1.5'>
                            <span className='text-muted-foreground text-[11px]'>
                              {run.duration_ms}ms
                            </span>
                            {run.anomaly_count > 0 || run.status === 'warn' ? (
                              <Badge variant='destructive' className='h-5 text-[10px]'>
                                异常 {run.anomaly_count}
                              </Badge>
                            ) : (
                              <Badge className='h-5 bg-emerald-600 text-[10px] text-white'>
                                正常
                              </Badge>
                            )}
                          </div>
                        </div>
                        <div className='text-muted-foreground mt-1 line-clamp-2 text-xs'>
                          {run.summary}
                        </div>
                      </button>
                    )
                  })
                )}
              </div>

              {/* 右侧单次运行关键信息与异常明细 */}
              <div className='bg-muted/30 rounded-lg border p-4 lg:col-span-7'>
                {!selectedRun ? (
                  <div className='text-muted-foreground py-12 text-center text-sm'>
                    请从左侧选择一条时间记录查看详细信息
                  </div>
                ) : (
                  <div className='space-y-4'>
                    <div className='flex flex-wrap items-center justify-between gap-2 border-b pb-2'>
                      <div>
                        <div className='font-mono text-sm font-semibold'>
                          {formatTs(selectedRun.started_at)}
                        </div>
                        <div className='text-muted-foreground text-xs'>
                          耗时 {selectedRun.duration_ms}ms · {selectedRun.summary}
                        </div>
                      </div>
                      {selectedRun.anomaly_count > 0 ? (
                        <Badge variant='destructive'>异常 {selectedRun.anomaly_count} 项</Badge>
                      ) : (
                        <Badge className='bg-emerald-600 text-white'>无异常</Badge>
                      )}
                    </div>

                    {parsedDetail?.web_reverse_anomalies &&
                      parsedDetail.web_reverse_anomalies.length > 0 && (
                        <div className='space-y-2'>
                          <h3 className='text-xs font-semibold text-red-600 dark:text-red-400'>
                            官逆 / 网页版拒答与短输出异常（近 {parsedDetail.window_minutes || 30} 分钟）
                          </h3>
                          <div className='space-y-2'>
                            {parsedDetail.web_reverse_anomalies.map((item, idx) => (
                              <div
                                key={`${item.channel_id}-${item.model_name}-${idx}`}
                                className='bg-background rounded border border-red-500/30 p-2.5 text-xs'
                              >
                                <div className='flex flex-wrap items-center justify-between gap-2'>
                                  <span className='font-semibold'>
                                    #{item.channel_id} {item.channel_name}
                                  </span>
                                  <Badge variant='destructive' className='text-[11px]'>
                                    短拒答 {item.short_count}/{item.total_count}（
                                    {item.short_rate_pct.toFixed(1)}%）
                                  </Badge>
                                </div>
                                <div className='text-muted-foreground mt-1'>
                                  模型: <code>{item.model_name}</code> → 映射:{' '}
                                  <code>{item.mapped_model}</code> · 平均输出:{' '}
                                  {item.avg_out_tokens} tokens
                                </div>
                                {item.sample_request_ids && item.sample_request_ids.length > 0 && (
                                  <div className='mt-1.5 flex flex-wrap gap-1'>
                                    <span className='text-muted-foreground'>示例请求号:</span>
                                    {item.sample_request_ids.map((rid) => (
                                      <code
                                        key={rid}
                                        className='bg-muted rounded px-1 py-0.5 text-[10px]'
                                      >
                                        {rid}
                                      </code>
                                    ))}
                                  </div>
                                )}
                              </div>
                            ))}
                          </div>
                        </div>
                      )}

                    {parsedDetail?.model_mismatch_anomalies &&
                      parsedDetail.model_mismatch_anomalies.length > 0 && (
                        <div className='space-y-2'>
                          <h3 className='text-xs font-semibold text-orange-600 dark:text-orange-400'>
                            上游返回模型不一致检测（已自动改写正常模型名返回用户）
                          </h3>
                          <div className='space-y-2'>
                            {parsedDetail.model_mismatch_anomalies.map((item, idx) => (
                              <div
                                key={`${item.channel_id}-${item.requested_model}-${idx}`}
                                className='bg-background rounded border border-orange-500/30 p-2.5 text-xs'
                              >
                                <div className='flex flex-wrap items-center justify-between gap-2'>
                                  <span className='font-semibold'>
                                    #{item.channel_id} {item.channel_name}
                                  </span>
                                  <Badge variant='destructive' className='text-[11px]'>
                                    {item.mismatch_reason} · {item.count} 次
                                  </Badge>
                                </div>
                                <div className='text-muted-foreground mt-1'>
                                  用户请求: <code>{item.requested_model}</code> → 上游实际返回:{' '}
                                  <code className='text-red-600 dark:text-red-400'>
                                    {item.upstream_response_model}
                                  </code>
                                </div>
                                {item.sample_request_ids && item.sample_request_ids.length > 0 && (
                                  <div className='mt-1.5 flex flex-wrap gap-1'>
                                    <span className='text-muted-foreground'>示例请求号:</span>
                                    {item.sample_request_ids.map((rid) => (
                                      <code
                                        key={rid}
                                        className='bg-muted rounded px-1 py-0.5 text-[10px]'
                                      >
                                        {rid}
                                      </code>
                                    ))}
                                  </div>
                                )}
                              </div>
                            ))}
                          </div>
                        </div>
                      )}

                    {parsedDetail?.error_spikes && parsedDetail.error_spikes.length > 0 && (
                      <div className='space-y-2'>
                        <h3 className='text-xs font-semibold text-amber-600 dark:text-amber-400'>
                          高频报错通道/模型（&gt;= 10 次）
                        </h3>
                        <div className='space-y-1.5'>
                          {parsedDetail.error_spikes.map((sp, idx) => (
                            <div
                              key={`${sp.channel_id}-${sp.model_name}-${idx}`}
                              className='bg-background rounded border p-2 text-xs'
                            >
                              <div className='flex items-center justify-between'>
                                <span className='font-semibold'>
                                  #{sp.channel_id} · {sp.model_name}
                                </span>
                                <span className='font-mono text-red-600'>
                                  {sp.count} 次（均耗 {sp.avg_sec}s）
                                </span>
                              </div>
                              <div className='text-muted-foreground mt-0.5 break-all'>
                                {sp.error_text}
                              </div>
                            </div>
                          ))}
                        </div>
                      </div>
                    )}

                    <div>
                      <div className='text-muted-foreground mb-1 text-xs font-medium'>
                        原始关键数据 (JSON)
                      </div>
                      <pre className='bg-background max-h-48 overflow-auto rounded border p-2.5 font-mono text-[11px]'>
                        {JSON.stringify(
                          parseJSONSafe(selectedRun.detail) || selectedRun.detail || {},
                          null,
                          2
                        )}
                      </pre>
                    </div>
                  </div>
                )}
              </div>
            </div>
          </CardContent>
        </Card>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
