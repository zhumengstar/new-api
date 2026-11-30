import { Fragment, useEffect, useMemo, useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import {
  AlertTriangle,
  Box,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Coins,
  Copy,
  Cpu,
  Eye,
  EyeOff,
  ExternalLink,
  KeyRound,
  Layers,
  Loader2,
  RefreshCw,
  Search,
  Sparkles,
  Tag,
  Wand2,
  Zap,
} from 'lucide-react'
import { toast } from 'sonner'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import {
  ackUpstreamRatioAlerts,
  getChannelSourceDetail,
  quickHandshakeUpstreamSource,
  syncUpstreamSourceGroups,
  updateChannelSource,
} from '../api'
import type {
  UpstreamRatioChangeAlert,
  UpstreamRemoteGroupInfo,
  UpstreamRemoteModelPricing,
  UpstreamSourceDTO,
} from '../types'

interface UpstreamDomainGroupsModalProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  source: UpstreamSourceDTO | null
  onUpdated?: () => void
}

function formatRatioNum(val: number | undefined | null): string {
  if (val === undefined || val === null || !Number.isFinite(val)) return '-'
  return Number(val.toFixed(4)).toString()
}

function formatUsdPrice(val: number | undefined | null, digits = 4): string {
  if (val === undefined || val === null || !Number.isFinite(val)) return '-'
  if (val === 0) return '$0'
  if (val > 0 && val < 0.0001) return `$${val.toFixed(6).replace(/0+$/, '').replace(/\.$/, '')}`
  return `$${Number(val.toFixed(digits)).toString()}`
}

function maskApiKey(key?: string, reveal?: boolean): string {
  if (!key) return '未获取到 Key（需配置上游登录凭证或令牌权限）'
  if (reveal) return key
  if (key.length <= 18) return key
  return `${key.slice(0, 8)}••••${key.slice(-6)}`
}

export function UpstreamDomainGroupsModal({
  open,
  onOpenChange,
  source,
  onUpdated,
}: UpstreamDomainGroupsModalProps) {
  const queryClient = useQueryClient()
  const [groups, setGroups] = useState<UpstreamRemoteGroupInfo[]>([])
  const [alerts, setAlerts] = useState<UpstreamRatioChangeAlert[]>([])
  const [syncedAt, setSyncedAt] = useState<number | undefined>(undefined)
  const [revealedKeys, setRevealedKeys] = useState<Record<string, boolean>>({})
  const [copiedKeyGroup, setCopiedKeyGroup] = useState<string | null>(null)
  const [copiedAll, setCopiedAll] = useState(false)
  const [expandedGroups, setExpandedGroups] = useState<Record<string, boolean>>(
    {}
  )
  const [modelSearchByGroup, setModelSearchByGroup] = useState<
    Record<string, string>
  >({})
  const [billingFilterByGroup, setBillingFilterByGroup] = useState<
    Record<string, 'all' | 'token' | 'per_call'>
  >({})
  const [copiedModelKey, setCopiedModelKey] = useState<string | null>(null)
  const [handshakeOpen, setHandshakeOpen] = useState(false)
  const [pastedToken, setPastedToken] = useState('')
  const [pastedRefreshToken, setPastedRefreshToken] = useState('')

  const handshakeMutation = useMutation({
    mutationFn: async () => {
      if (!source) throw new Error('No source selected')
      return await quickHandshakeUpstreamSource({
        base_url: source.base_url,
        access_token: pastedToken.trim(),
        refresh_token: pastedRefreshToken.trim(),
      })
    },
    onSuccess: (data: any) => {
      toast.success(
        `握手成功！共获取 ${data?.groups_count ?? 0} 个分组，新生成 ${data?.created_keys ?? 0} 个 Key`
      )
      queryClient.invalidateQueries({ queryKey: ['channel-sources'] })
      queryClient.invalidateQueries({ queryKey: ['channels'] })
      onUpdated?.()
      setHandshakeOpen(false)
      setPastedToken('')
      setPastedRefreshToken('')
    },
    onError: (err: any) => {
      toast.error(err?.message || '握手失败，请检查凭证格式')
    },
  })

  useEffect(() => {
    if (source && open) {
      if (source.upstream_groups && source.upstream_groups.length > 0) {
        setGroups(source.upstream_groups)
      } else if (source.base_url) {
        getChannelSourceDetail(source.base_url)
          .then((res) => {
            if (res?.upstream_groups && res.upstream_groups.length > 0) {
              setGroups(res.upstream_groups)
            }
          })
          .catch(() => {})
      }
      setAlerts(
        (source.ratio_change_alerts ?? []).filter((a) => !a.acknowledged)
      )
    }
  }, [source, open])

  const syncMutation = useMutation({
    mutationFn: (autoCreateKeys: boolean) => {
      if (!source) throw new Error('No source selected')
      return syncUpstreamSourceGroups(source.base_url, autoCreateKeys)
    },
    onSuccess: (res) => {
      const incomingGroups =
        (res.data as any)?.groups ?? (res.data as any)?.upstream_groups ?? []
      const incomingAlerts =
        (res.data as any)?.alerts ?? (res.data as any)?.ratio_change_alerts ?? []
      const createdCount =
        (res.data as any)?.created_keys_count ??
        (res.data as any)?.created_key_count ??
        0

      if (incomingGroups.length > 0) {
        setGroups(incomingGroups)
      }
      setAlerts(incomingAlerts.filter((a: any) => !a.acknowledged))
      setSyncedAt(res.data.synced_at || Math.floor(Date.now() / 1000))
      queryClient.invalidateQueries({ queryKey: ['channel-sources'] })
      onUpdated?.()
      if (createdCount > 0) {
        toast.success(
          res.message || `已自动生成 ${createdCount} 个分组专属 API Key`
        )
      } else if (res.data.changed_ratios_count > 0) {
        toast.warning(
          `检测到 ${res.data.changed_ratios_count} 个上游分组倍率发生变化！`
        )
      }
    },
    onError: (err: unknown) => {
      toast.error(
        err instanceof Error ? err.message : '拉取上游站点分组与 Key 失败'
      )
    },
  })

  // 打开弹窗时自动触发拉取与自动创建缺失分组 API Key + 同步最新模型与价格列表
  useEffect(() => {
    if (open && source?.base_url) {
      syncMutation.mutate(true)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, source?.base_url])

  const ackMutation = useMutation({
    mutationFn: (params: { alert_id?: string; apply_to_local?: boolean }) => {
      if (!source) throw new Error('No source selected')
      return ackUpstreamRatioAlerts({
        base_url: source.base_url,
        ...params,
      })
    },
    onSuccess: (res) => {
      toast.success(res.message || '已处理分组倍率变更提醒')
      setAlerts([])
      queryClient.invalidateQueries({ queryKey: ['channel-sources'] })
      onUpdated?.()
    },
    onError: (err: unknown) => {
      toast.error(err instanceof Error ? err.message : '操作失败')
    },
  })

  const applyAllRatiosMutation = useMutation({
    mutationFn: async () => {
      if (!source) throw new Error('No source selected')
      const nextGroupRatios: Record<string, number> = {
        ...(source.group_cost_ratios ?? {}),
      }
      for (const g of groups) {
        if (g.group_name && g.effective_ratio > 0) {
          nextGroupRatios[g.group_name] = Number(g.effective_ratio.toFixed(6))
        }
      }
      await updateChannelSource({
        base_url: source.base_url,
        group_cost_ratios: nextGroupRatios,
      })
      if (alerts.length > 0) {
        await ackUpstreamRatioAlerts({
          base_url: source.base_url,
          apply_to_local: true,
        })
      }
    },
    onSuccess: () => {
      toast.success('已将上游全部分组折算倍率同步至本地分组成本配置')
      setAlerts([])
      queryClient.invalidateQueries({ queryKey: ['channel-sources'] })
      onUpdated?.()
    },
    onError: (err: unknown) => {
      toast.error(err instanceof Error ? err.message : '同步倍率失败')
    },
  })

  const discountScale = useMemo(() => {
    const s = source?.cost_discount_scale
    return s && s > 0 ? s : 1
  }, [source?.cost_discount_scale])

  const localGroupSet = useMemo(() => {
    return new Set(source?.groups ?? [])
  }, [source?.groups])

  const totalUniqueModelsCount = useMemo(() => {
    const set = new Set<string>()
    for (const g of groups) {
      for (const m of g.models ?? []) {
        if (m.model_name) set.add(m.model_name)
      }
    }
    return set.size
  }, [groups])

  const toggleGroupExpand = (groupName: string) => {
    setExpandedGroups((prev) => ({
      ...prev,
      [groupName]: !prev[groupName],
    }))
  }

  const allExpanded = useMemo(() => {
    if (groups.length === 0) return false
    return groups.every((g) => expandedGroups[g.group_name])
  }, [groups, expandedGroups])

  const handleToggleAllGroups = () => {
    if (allExpanded) {
      setExpandedGroups({})
    } else {
      const next: Record<string, boolean> = {}
      for (const g of groups) {
        next[g.group_name] = true
      }
      setExpandedGroups(next)
    }
  }

  const handleCopyKey = (groupName: string, apiKey?: string) => {
    if (!apiKey) {
      toast.error('该分组暂无可用 API Key')
      return
    }
    navigator.clipboard.writeText(apiKey)
    setCopiedKeyGroup(groupName)
    toast.success(`已复制分组 [${groupName}] 的 API Key`)
    setTimeout(() => {
      setCopiedKeyGroup((prev) => (prev === groupName ? null : prev))
    }, 1800)
  }

  const handleCopyAllKeys = () => {
    const withKeys = groups.filter((g) => g.api_key)
    if (withKeys.length === 0) {
      toast.error('当前暂无可复制的分组 API Key')
      return
    }
    const text = withKeys
      .map(
        (g) =>
          `${g.group_name}\t原始倍率:${formatRatioNum(g.raw_ratio)}x\t折算成本:${formatRatioNum(g.effective_ratio)}x\t${g.api_key}`
      )
      .join('\n')
    navigator.clipboard.writeText(text)
    setCopiedAll(true)
    toast.success(`已一键复制 ${withKeys.length} 个分组的倍率与 API Key`)
    setTimeout(() => setCopiedAll(false), 2000)
  }

  const handleCopyModelText = (key: string, text: string, label: string) => {
    navigator.clipboard.writeText(text)
    setCopiedModelKey(key)
    toast.success(label)
    setTimeout(() => {
      setCopiedModelKey((prev) => (prev === key ? null : prev))
    }, 1500)
  }

  if (!source) return null

  const keysCount = groups.filter((g) => Boolean(g.api_key)).length
  const isAccountVerified = groups.some(
    (g) => Boolean(g.account_verified) || Boolean(g.api_key)
  )

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className='max-h-[92vh] flex flex-col sm:max-w-6xl md:max-w-7xl w-[97vw] p-0 gap-0 overflow-hidden'>
        <DialogHeader className='px-5 py-4 border-b bg-muted/20 shrink-0'>
          <div className='flex flex-wrap items-center justify-between gap-2 pr-6'>
            <div className='flex flex-wrap items-center gap-2'>
              <DialogTitle className='text-base font-bold font-mono flex items-center gap-2'>
                <Layers className='h-4 w-4 text-violet-600' />
                {source.display_base_url || source.base_url}
              </DialogTitle>
              {(source.merged_base_urls?.length ?? 0) > 1 && (
                <Badge
                  variant='secondary'
                  className='text-[11px] bg-violet-500/10 text-violet-700 dark:text-violet-300'
                >
                  已合并 {source.merged_base_urls!.length} 个同站域名
                </Badge>
              )}
              {isAccountVerified && (
                <Badge
                  variant='outline'
                  className='text-[11px] border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300 font-medium'
                >
                  账号级专属倍率与价格
                </Badge>
              )}
              {discountScale !== 1 && (
                <Badge
                  variant='outline'
                  className='text-[11px] border-indigo-500/30 bg-indigo-500/10 text-indigo-700 dark:text-indigo-300 font-mono'
                >
                  充值折算 ×{formatRatioNum(discountScale)} (1:
                  {formatRatioNum(1 / discountScale)})
                </Badge>
              )}
              <Badge variant='outline' className='text-[11px] font-mono'>
                共 {groups.length} 个分组 · {keysCount} 个专属 Key ·{' '}
                {totalUniqueModelsCount} 个上游模型
              </Badge>
            </div>

            <div className='flex flex-wrap items-center gap-1.5'>
              {groups.length > 0 && (
                <Button
                  type='button'
                  size='sm'
                  variant='outline'
                  className='h-7 px-2.5 text-xs gap-1'
                  onClick={handleToggleAllGroups}
                >
                  <Cpu className='h-3.5 w-3.5 text-violet-600' />
                  {allExpanded ? '收起全部模型' : '展开全部模型与价格'}
                </Button>
              )}
              <Button
                type='button'
                size='sm'
                variant={handshakeOpen ? 'secondary' : 'outline'}
                className='h-7 px-2.5 text-xs gap-1 text-violet-700 dark:text-violet-300 border-violet-500/30'
                onClick={() => setHandshakeOpen(!handshakeOpen)}
              >
                <Zap className='h-3.5 w-3.5 text-amber-500' />
                {handshakeOpen ? '收起握手助手' : 'Turnstile 握手助手'}
              </Button>
              <Button
                type='button'
                size='sm'
                variant='outline'
                className='h-7 px-2.5 text-xs gap-1'
                disabled={syncMutation.isPending}
                onClick={() => syncMutation.mutate(true)}
              >
                {syncMutation.isPending ? (
                  <Loader2 className='h-3.5 w-3.5 animate-spin' />
                ) : (
                  <RefreshCw className='h-3.5 w-3.5' />
                )}
                拉取分组并自动生成 Key
              </Button>
              <Button
                type='button'
                size='sm'
                variant='outline'
                className='h-7 px-2.5 text-xs gap-1'
                disabled={keysCount === 0}
                onClick={handleCopyAllKeys}
              >
                {copiedAll ? (
                  <Check className='h-3.5 w-3.5 text-emerald-600' />
                ) : (
                  <Copy className='h-3.5 w-3.5' />
                )}
                复制全部 Key
              </Button>
              <Button
                type='button'
                size='sm'
                className='h-7 px-2.5 text-xs gap-1 bg-violet-600 hover:bg-violet-700 text-white'
                disabled={
                  groups.length === 0 || applyAllRatiosMutation.isPending
                }
                onClick={() => applyAllRatiosMutation.mutate()}
              >
                {applyAllRatiosMutation.isPending ? (
                  <Loader2 className='h-3.5 w-3.5 animate-spin' />
                ) : (
                  <Wand2 className='h-3.5 w-3.5' />
                )}
                同步倍率到本地
              </Button>
            </div>
          </div>
          <DialogDescription className='text-xs flex flex-wrap items-center justify-between gap-2 pt-1'>
            <span>
              点击任意分组行即可展开查看该分组下的<strong>完整模型列表</strong>与
              <strong>上游详细价格</strong>（含输入、输出、缓存读、缓存写、各项倍率及按次单价）。
            </span>
            {syncedAt ? (
              <span className='text-[11px] font-mono text-muted-foreground shrink-0'>
                最近同步: {new Date(syncedAt * 1000).toLocaleString()}
              </span>
            ) : null}
          </DialogDescription>
        </DialogHeader>

        <div className='flex-1 overflow-y-auto p-5 space-y-4'>
          {/* 会话握手与 Turnstile 穿透助手 */}
          {handshakeOpen && (
            <div className='rounded-lg border border-violet-500/30 bg-violet-50/50 dark:bg-violet-950/20 p-4 space-y-3.5'>
              <div className='flex items-center justify-between'>
                <div className='flex items-center gap-2'>
                  <Zap className='h-4 w-4 text-violet-600' />
                  <span className='text-xs font-semibold text-violet-900 dark:text-violet-200'>
                    Cloudflare Turnstile 免密直连与会话握手助手
                  </span>
                </div>
                <Button
                  type='button'
                  size='sm'
                  variant='ghost'
                  className='h-6 px-2 text-[11px]'
                  onClick={() => setHandshakeOpen(false)}
                >
                  收起
                </Button>
              </div>

              <div className='grid grid-cols-1 md:grid-cols-2 gap-3 text-xs'>
                {/* 方案 A: 浏览器一键握手书签脚本 */}
                <div className='rounded border bg-background/80 p-3 space-y-2'>
                  <div className='font-semibold text-foreground flex items-center justify-between'>
                    <span>方案 A：浏览器一键回传（书签/控制台）</span>
                    <Button
                      type='button'
                      size='sm'
                      variant='outline'
                      className='h-5 px-1.5 text-[10px] gap-1'
                      onClick={() => {
                        const origin = window.location.origin
                        const code = `javascript:(function(){const tk=localStorage.getItem('auth_token')||localStorage.getItem('token')||'';const rt=localStorage.getItem('refresh_token')||'';if(!tk){alert('未在当前页面检测到Token，请先登录！');return;}fetch('${origin}/api/channel/sources/quick_handshake',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({base_url:location.origin,access_token:tk,refresh_token:rt})}).then(r=>r.json()).then(d=>{if(d.success){alert('🎉 握手成功！'+d.message)}else{alert('❌ 握手失败: '+(d.message||''))}}).catch(e=>alert('❌ 请求失败: '+e.message));})();`
                        navigator.clipboard.writeText(code)
                        toast.success('已复制书签脚本！可在上游网站书签或控制台运行')
                      }}
                    >
                      <Copy className='h-3 w-3' />
                      复制脚本
                    </Button>
                  </div>
                  <p className='text-[11px] text-muted-foreground leading-relaxed'>
                    在原生 Chrome/Edge 登录上游后，直接在控制台执行或点击书签，脚本将自动读取 LocalStorage 中的 AccessToken 与 RefreshToken 并极速同步！
                  </p>
                  <Button
                    type='button'
                    size='sm'
                    variant='secondary'
                    className='h-6 text-[11px] w-full gap-1'
                    onClick={() => {
                      if (!source) return
                      const url = source.dashboard_url || source.base_url
                      window.open(url, '_blank')
                    }}
                  >
                    <ExternalLink className='h-3 w-3' />
                    新标签页打开上游控制台
                  </Button>
                </div>

                {/* 方案 B: 快捷粘贴凭证自动解析 */}
                <div className='rounded border bg-background/80 p-3 space-y-2'>
                  <div className='font-semibold text-foreground'>
                    方案 B：快捷粘贴 Token / RefreshToken
                  </div>
                  <div className='space-y-1.5'>
                    <Input
                      placeholder='Access Token / JWT (或 NewAPI System Token)'
                      value={pastedToken}
                      onChange={(e) => setPastedToken(e.target.value)}
                      className='h-7 text-xs font-mono'
                    />
                    <Input
                      placeholder='Refresh Token（用于自动免盾静默轮转，可选）'
                      value={pastedRefreshToken}
                      onChange={(e) => setPastedRefreshToken(e.target.value)}
                      className='h-7 text-xs font-mono'
                    />
                  </div>
                  <Button
                    type='button'
                    size='sm'
                    className='h-6 text-[11px] w-full bg-violet-600 hover:bg-violet-700 text-white gap-1'
                    disabled={!pastedToken.trim() || handshakeMutation.isPending}
                    onClick={() => handshakeMutation.mutate()}
                  >
                    {handshakeMutation.isPending ? (
                      <Loader2 className='h-3 w-3 animate-spin' />
                    ) : (
                      <Zap className='h-3 w-3' />
                    )}
                    保存并立即全自动补齐 Key
                  </Button>
                </div>
              </div>
            </div>
          )}

          {/* 分组倍率变动提醒横幅 */}
          {alerts.length > 0 && (
            <div className='rounded-lg border border-amber-500/40 bg-amber-500/10 p-3.5 space-y-2.5'>
              <div className='flex flex-wrap items-center justify-between gap-2'>
                <div className='flex items-center gap-2 text-amber-800 dark:text-amber-300 font-semibold text-xs'>
                  <AlertTriangle className='h-4 w-4 text-amber-600 shrink-0' />
                  <span>
                    检测到 {alerts.length}{' '}
                    个上游分组倍率发生变动，请核对是否需要调整渠道成本或下游售价！
                  </span>
                </div>
                <div className='flex items-center gap-1.5'>
                  <Button
                    type='button'
                    size='sm'
                    className='h-6 px-2.5 text-[11px] bg-amber-600 hover:bg-amber-700 text-white'
                    disabled={ackMutation.isPending}
                    onClick={() => ackMutation.mutate({ apply_to_local: true })}
                  >
                    同步新倍率并确认
                  </Button>
                  <Button
                    type='button'
                    size='sm'
                    variant='outline'
                    className='h-6 px-2.5 text-[11px] border-amber-500/40 hover:bg-amber-500/20'
                    disabled={ackMutation.isPending}
                    onClick={() =>
                      ackMutation.mutate({ apply_to_local: false })
                    }
                  >
                    已知晓，忽略提醒
                  </Button>
                </div>
              </div>
              <div className='grid grid-cols-1 sm:grid-cols-2 gap-2'>
                {alerts.map((alert) => {
                  const oldRaw = alert.old_raw_ratio ?? alert.old_ratio
                  const newRaw = alert.new_raw_ratio ?? alert.new_ratio
                  const oldEff = alert.old_eff_ratio ?? alert.old_effective_ratio
                  const newEff = alert.new_eff_ratio ?? alert.new_effective_ratio
                  const isDrop =
                    typeof oldRaw === 'number' &&
                    typeof newRaw === 'number' &&
                    newRaw < oldRaw
                  return (
                    <div
                      key={alert.id}
                      className='flex items-center justify-between gap-2 rounded-md bg-background/80 border border-amber-500/30 px-2.5 py-1.5 text-xs shadow-2xs'
                    >
                      <div className='flex items-center gap-1.5 min-w-0'>
                        <Badge
                          variant='outline'
                          className='font-mono text-[11px] border-amber-500/40 text-amber-700 dark:text-amber-300 shrink-0'
                        >
                          {alert.group_name}
                        </Badge>
                        <span className='font-mono text-[11px] text-muted-foreground truncate'>
                          原始: {formatRatioNum(oldRaw)}x →{' '}
                          <strong
                            className={cn(
                              'font-bold',
                              isDrop ? 'text-emerald-600 dark:text-emerald-400' : 'text-amber-600'
                            )}
                          >
                            {formatRatioNum(newRaw)}x
                          </strong>
                        </span>
                      </div>
                      <span className='font-mono text-[11px] text-indigo-600 dark:text-indigo-400 shrink-0'>
                        折算: {formatRatioNum(oldEff)}x →{' '}
                        <strong>
                          {formatRatioNum(newEff)}x
                        </strong>
                      </span>
                    </div>
                  )
                })}
              </div>
            </div>
          )}

          {/* 加载态 */}
          {syncMutation.isPending && groups.length === 0 ? (
            <div className='flex flex-col items-center justify-center py-14 text-muted-foreground gap-2.5'>
              <Loader2 className='h-6 w-6 animate-spin text-violet-600' />
              <p className='text-xs'>
                正在实时连接上游站点拉取所有分组倍率、专属 API Key 及完整模型价格列表...
              </p>
            </div>
          ) : groups.length === 0 ? (
            <div className='flex flex-col items-center justify-center py-12 text-center border rounded-lg border-dashed bg-muted/10 px-4'>
              <KeyRound className='h-8 w-8 text-muted-foreground/50 mb-2' />
              <p className='text-sm font-medium text-foreground'>
                暂未获取到该站点的上游分组列表
              </p>
              <p className='text-xs text-muted-foreground mt-1 max-w-md'>
                请确认已在右侧工作台配置该站点的上游账号密码或系统访问令牌（Access
                Token），或点击上方「拉取分组并自动生成 Key」重试。
              </p>
            </div>
          ) : (
            <div className='rounded-lg border overflow-x-auto'>
              <table className='w-full text-xs min-w-[880px]'>
                <thead>
                  <tr className='border-b bg-muted/40 text-muted-foreground'>
                    <th className='text-left font-medium px-3.5 py-2.5 min-w-[220px]'>
                      上游分组名称 / 说明 (点击行展开模型与价格)
                    </th>
                    <th className='text-right font-medium px-3 py-2.5 w-[90px] whitespace-nowrap'>
                      上游分组倍率
                    </th>
                    <th className='text-right font-medium px-3 py-2.5 w-[100px] whitespace-nowrap'>
                      折算成本倍率
                    </th>
                    <th className='text-left font-medium px-3 py-2.5 min-w-[280px]'>
                      对应专属 API Key (自动生成 / 匹配)
                    </th>
                    <th className='text-right font-medium px-3.5 py-2.5 w-[150px] whitespace-nowrap'>
                      操作
                    </th>
                  </tr>
                </thead>
                <tbody className='divide-y'>
                  {groups.map((g) => {
                    const isRevealed = Boolean(revealedKeys[g.group_name])
                    const isLocalBound = localGroupSet.has(g.group_name)
                    const isExpanded = Boolean(expandedGroups[g.group_name])
                    const groupModels = g.models ?? []
                    const modelCount = g.model_count ?? groupModels.length
                    const perCallCount = groupModels.filter(
                      (m) => m.quota_type === 1
                    ).length
                    const tokenCount = groupModels.length - perCallCount
                    const localConfiguredRatio =
                      source.group_cost_ratios?.[g.group_name]

                    const searchKw = (
                      modelSearchByGroup[g.group_name] ?? ''
                    )
                      .trim()
                      .toLowerCase()
                    const billingFilter =
                      billingFilterByGroup[g.group_name] ?? 'all'

                    const filteredModels = groupModels.filter((m) => {
                      if (
                        billingFilter === 'token' &&
                        m.quota_type === 1
                      ) {
                        return false
                      }
                      if (
                        billingFilter === 'per_call' &&
                        m.quota_type !== 1
                      ) {
                        return false
                      }
                      if (!searchKw) return true
                      const hay = [
                        m.model_name,
                        m.display_name,
                        m.vendor_name,
                        m.description,
                        m.tags,
                        m.model_note,
                        m.billing_expr_summary,
                        ...(m.aliases ?? []),
                        ...(m.supported_endpoint_types ?? []),
                      ]
                        .filter(Boolean)
                        .join(' ')
                        .toLowerCase()
                      return hay.includes(searchKw)
                    })

                    return (
                      <Fragment key={g.group_name}>
                        <tr
                          onClick={() => toggleGroupExpand(g.group_name)}
                          className={`cursor-pointer select-none transition-colors ${
                            isExpanded
                              ? 'bg-violet-500/8 hover:bg-violet-500/12'
                              : g.ratio_changed
                                ? 'bg-amber-500/10 hover:bg-amber-500/15'
                                : 'hover:bg-muted/40'
                          }`}
                        >
                          <td className='px-3.5 py-2.5 align-middle'>
                            <div className='flex items-start gap-2'>
                              <span className='mt-0.5 text-muted-foreground shrink-0'>
                                {isExpanded ? (
                                  <ChevronDown className='h-4 w-4 text-violet-600' />
                                ) : (
                                  <ChevronRight className='h-4 w-4' />
                                )}
                              </span>
                              <div className='min-w-0 flex-1'>
                                <div className='flex flex-wrap items-center gap-1.5'>
                                  <span className='font-mono font-semibold text-foreground text-xs'>
                                    {g.group_name}
                                  </span>
                                  <Badge
                                    variant='outline'
                                    className={`h-4 px-1.5 text-[10px] font-mono ${
                                      modelCount > 0
                                        ? 'border-violet-500/40 bg-violet-500/10 text-violet-700 dark:text-violet-300'
                                        : 'text-muted-foreground'
                                    }`}
                                  >
                                    {modelCount} 个模型
                                  </Badge>
                                  {perCallCount > 0 && (
                                    <Badge
                                      variant='outline'
                                      className='h-4 px-1.5 text-[10px] font-mono border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-300'
                                    >
                                      按次 {perCallCount}
                                    </Badge>
                                  )}
                                  {isLocalBound && (
                                    <Badge
                                      variant='secondary'
                                      className='h-4 px-1.5 text-[10px] bg-emerald-500/10 text-emerald-700 dark:text-emerald-300'
                                    >
                                      本地在用
                                    </Badge>
                                  )}
                                  {g.ratio_changed && (
                                    <Badge
                                      variant='outline'
                                      className='h-4 px-1.5 text-[10px] border-amber-500/50 bg-amber-500/15 text-amber-700 dark:text-amber-300 font-mono'
                                    >
                                      ⚠️ 倍率变动:{' '}
                                      {formatRatioNum(g.previous_ratio)}x →{' '}
                                      {formatRatioNum(g.raw_ratio)}x
                                    </Badge>
                                  )}
                                  {g.key_auto_created && (
                                    <Badge
                                      variant='outline'
                                      className='h-4 px-1.5 text-[10px] border-violet-500/40 bg-violet-500/10 text-violet-700 dark:text-violet-300 gap-0.5'
                                    >
                                      <Sparkles className='h-2.5 w-2.5' />
                                      自动生成Key
                                    </Badge>
                                  )}
                                </div>
                                {g.description && (
                                  <p
                                    className='text-[11px] text-muted-foreground mt-0.5 truncate'
                                    title={g.description}
                                  >
                                    {g.description}
                                  </p>
                                )}
                              </div>
                            </div>
                          </td>

                          <td className='px-3 py-2.5 text-right font-mono align-middle whitespace-nowrap'>
                            <span className='inline-flex items-center rounded bg-muted px-1.5 py-0.5 font-semibold text-foreground'>
                              {formatRatioNum(g.raw_ratio)}x
                            </span>
                          </td>

                          <td className='px-3 py-2.5 text-right font-mono align-middle whitespace-nowrap'>
                            <div className='flex flex-col items-end gap-0.5'>
                              <span className='inline-flex items-center rounded bg-indigo-500/10 text-indigo-700 dark:text-indigo-300 px-1.5 py-0.5 font-bold'>
                                {formatRatioNum(g.effective_ratio)}x
                              </span>
                              {localConfiguredRatio !== undefined &&
                                Math.abs(
                                  localConfiguredRatio - g.effective_ratio
                                ) > 1e-5 && (
                                  <span className='text-[10px] text-amber-600 dark:text-amber-400'>
                                    本地当前:{' '}
                                    {formatRatioNum(localConfiguredRatio)}x
                                  </span>
                                )}
                            </div>
                          </td>

                          <td
                            className='px-3 py-2.5 align-middle whitespace-nowrap'
                            onClick={(e) => e.stopPropagation()}
                          >
                            {g.api_key ? (
                              <div className='flex items-center gap-1.5 flex-nowrap'>
                                <code
                                  onClick={() =>
                                    handleCopyKey(g.group_name, g.api_key)
                                  }
                                  title='点击直接复制完整 API Key'
                                  className='cursor-pointer rounded border border-emerald-500/25 bg-emerald-500/10 hover:bg-emerald-500/20 px-2 py-0.5 font-mono text-[11px] text-emerald-700 dark:text-emerald-300 font-medium select-all whitespace-nowrap break-keep shrink-0 transition-colors'
                                >
                                  {maskApiKey(g.api_key, isRevealed)}
                                </code>
                                {g.token_name && (
                                  <span
                                    className='text-[10px] text-muted-foreground truncate max-w-[120px] shrink-0'
                                    title={g.token_name}
                                  >
                                    ({g.token_name})
                                  </span>
                                )}
                              </div>
                            ) : (
                              <span className='text-[11px] text-muted-foreground italic whitespace-nowrap'>
                                暂未生成（需上游登录态支持创建令牌）
                              </span>
                            )}
                          </td>

                          <td
                            className='px-3.5 py-2.5 text-right align-middle whitespace-nowrap'
                            onClick={(e) => e.stopPropagation()}
                          >
                            <div className='inline-flex items-center justify-end gap-1'>
                              <Button
                                type='button'
                                size='sm'
                                variant={isExpanded ? 'secondary' : 'ghost'}
                                className='h-6 px-2 text-[11px] gap-1 text-violet-700 dark:text-violet-300'
                                onClick={() => toggleGroupExpand(g.group_name)}
                              >
                                <Box className='h-3 w-3' />
                                {isExpanded
                                  ? '收起模型'
                                  : `模型 (${modelCount})`}
                              </Button>
                              {g.api_key && (
                                <>
                                  <Button
                                    type='button'
                                    size='icon'
                                    variant='ghost'
                                    className='h-6 w-6'
                                    title={
                                      isRevealed ? '隐藏密钥' : '显示完整密钥'
                                    }
                                    onClick={() =>
                                      setRevealedKeys((prev) => ({
                                        ...prev,
                                        [g.group_name]: !prev[g.group_name],
                                      }))
                                    }
                                  >
                                    {isRevealed ? (
                                      <EyeOff className='h-3.5 w-3.5' />
                                    ) : (
                                      <Eye className='h-3.5 w-3.5' />
                                    )}
                                  </Button>
                                  <Button
                                    type='button'
                                    size='sm'
                                    variant='outline'
                                    className='h-6 px-2 text-[11px] gap-1'
                                    onClick={() =>
                                      handleCopyKey(g.group_name, g.api_key)
                                    }
                                  >
                                    {copiedKeyGroup === g.group_name ? (
                                      <>
                                        <CheckCircle2 className='h-3 w-3 text-emerald-600' />
                                        已复制
                                      </>
                                    ) : (
                                      <>
                                        <Copy className='h-3 w-3' />
                                        复制 Key
                                      </>
                                    )}
                                  </Button>
                                </>
                              )}
                            </div>
                          </td>
                        </tr>

                        {/* 展开的分组模型与详细价格面板 */}
                        {isExpanded && (
                          <tr className='bg-muted/15'>
                            <td colSpan={5} className='p-0'>
                              <div className='border-t border-b border-violet-500/20 bg-gradient-to-b from-violet-500/5 to-transparent px-4 py-3 space-y-3'>
                                {/* 工具栏：分组摘要 + 搜索过滤 + 一键复制全部模型名 */}
                                <div className='flex flex-wrap items-center justify-between gap-2'>
                                  <div className='flex flex-wrap items-center gap-2'>
                                    <Badge
                                      variant='secondary'
                                      className='font-mono text-xs bg-violet-500/15 text-violet-700 dark:text-violet-300'
                                    >
                                      分组 [{g.group_name}] 模型与价格明细
                                    </Badge>
                                    <span className='text-[11px] text-muted-foreground font-mono'>
                                      上游分组倍率:{' '}
                                      <strong className='text-foreground'>
                                        {formatRatioNum(g.raw_ratio)}x
                                      </strong>{' '}
                                      · 折算成本倍率:{' '}
                                      <strong className='text-indigo-600 dark:text-indigo-400'>
                                        {formatRatioNum(g.effective_ratio)}x
                                      </strong>
                                      {discountScale !== 1 && (
                                        <>
                                          {' '}
                                          (含充值折算 ×
                                          {formatRatioNum(discountScale)})
                                        </>
                                      )}
                                    </span>
                                  </div>

                                  <div className='flex flex-wrap items-center gap-1.5'>
                                    <div className='inline-flex items-center rounded-md border bg-background p-0.5 text-[11px]'>
                                      <button
                                        type='button'
                                        onClick={() =>
                                          setBillingFilterByGroup((prev) => ({
                                            ...prev,
                                            [g.group_name]: 'all',
                                          }))
                                        }
                                        className={`px-2 py-0.5 rounded transition-colors ${
                                          billingFilter === 'all'
                                            ? 'bg-violet-600 text-white font-medium'
                                            : 'text-muted-foreground hover:text-foreground'
                                        }`}
                                      >
                                        全部 ({groupModels.length})
                                      </button>
                                      <button
                                        type='button'
                                        onClick={() =>
                                          setBillingFilterByGroup((prev) => ({
                                            ...prev,
                                            [g.group_name]: 'token',
                                          }))
                                        }
                                        className={`px-2 py-0.5 rounded transition-colors ${
                                          billingFilter === 'token'
                                            ? 'bg-violet-600 text-white font-medium'
                                            : 'text-muted-foreground hover:text-foreground'
                                        }`}
                                      >
                                        按量 ({tokenCount})
                                      </button>
                                      <button
                                        type='button'
                                        onClick={() =>
                                          setBillingFilterByGroup((prev) => ({
                                            ...prev,
                                            [g.group_name]: 'per_call',
                                          }))
                                        }
                                        className={`px-2 py-0.5 rounded transition-colors ${
                                          billingFilter === 'per_call'
                                            ? 'bg-amber-600 text-white font-medium'
                                            : 'text-muted-foreground hover:text-foreground'
                                        }`}
                                      >
                                        按次 ({perCallCount})
                                      </button>
                                    </div>

                                    <div className='relative w-52'>
                                      <Search className='h-3.5 w-3.5 text-muted-foreground absolute left-2.5 top-1/2 -translate-y-1/2' />
                                      <Input
                                        value={
                                          modelSearchByGroup[g.group_name] ?? ''
                                        }
                                        onChange={(e) =>
                                          setModelSearchByGroup((prev) => ({
                                            ...prev,
                                            [g.group_name]: e.target.value,
                                          }))
                                        }
                                        placeholder='搜索模型、厂商、端点、备注...'
                                        className='h-7 pl-7 pr-2 text-xs'
                                      />
                                    </div>

                                    {filteredModels.length > 0 && (
                                      <Button
                                        type='button'
                                        size='sm'
                                        variant='outline'
                                        className='h-7 px-2 text-[11px] gap-1'
                                        onClick={() =>
                                          handleCopyModelText(
                                            `all-${g.group_name}`,
                                            filteredModels
                                              .map((m) => m.model_name)
                                              .join(','),
                                            `已复制分组 [${g.group_name}] 下 ${filteredModels.length} 个模型名称`
                                          )
                                        }
                                      >
                                        {copiedModelKey ===
                                        `all-${g.group_name}` ? (
                                          <Check className='h-3 w-3 text-emerald-600' />
                                        ) : (
                                          <Copy className='h-3 w-3' />
                                        )}
                                        复制模型名 ({filteredModels.length})
                                      </Button>
                                    )}
                                  </div>
                                </div>

                                {/* 模型价格详表 */}
                                {groupModels.length === 0 ? (
                                  <div className='rounded-md border border-dashed bg-background/60 py-6 text-center text-xs text-muted-foreground'>
                                    {syncMutation.isPending ? (
                                      <span className='inline-flex items-center gap-1.5'>
                                        <Loader2 className='h-3.5 w-3.5 animate-spin text-violet-600' />
                                        正在从上游接口 (/api/pricing 与 /v1/models) 获取该分组模型及价格明细...
                                      </span>
                                    ) : (
                                      '暂未获取到该分组下的模型列表，请点击右上角「拉取分组并自动生成 Key」重新同步。'
                                    )}
                                  </div>
                                ) : filteredModels.length === 0 ? (
                                  <div className='rounded-md border border-dashed bg-background/60 py-6 text-center text-xs text-muted-foreground'>
                                    没有匹配当前筛选条件的模型
                                  </div>
                                ) : (
                                  <div className='rounded-md border bg-background overflow-x-auto max-h-[420px] overflow-y-auto'>
                                    <table className='w-full text-[11px]'>
                                      <thead className='sticky top-0 z-10 bg-muted/90 backdrop-blur border-b text-muted-foreground'>
                                        <tr>
                                          <th className='text-left font-medium px-3 py-2 min-w-[240px]'>
                                            模型名称 / 厂商 / 端点 / 详细说明
                                          </th>
                                          <th className='text-center font-medium px-2 py-2 whitespace-nowrap min-w-[80px]'>
                                            计费模式
                                          </th>
                                          <th className='text-right font-medium px-2.5 py-2 whitespace-nowrap min-w-[165px]'>
                                            上游倍率明细 (基础 / 补全 / 缓存)
                                          </th>
                                          <th className='text-right font-medium px-2.5 py-2 whitespace-nowrap min-w-[165px]'>
                                            输入 / 输出价格 (或按次单价)
                                          </th>
                                          <th className='text-right font-medium px-3 py-2 whitespace-nowrap min-w-[165px]'>
                                            缓存读 / 缓存写价格 ($/M)
                                          </th>
                                        </tr>
                                      </thead>
                                      <tbody className='divide-y'>
                                        {filteredModels.map(
                                          (m: UpstreamRemoteModelPricing) => {
                                            const isPerCall =
                                              m.quota_type === 1
                                            const copyId = `${g.group_name}:${m.model_name}`
                                            const hasDiscountDiff =
                                              Math.abs(discountScale - 1) >
                                              1e-4
                                            const resolutionEntries =
                                              Object.entries(
                                                m.media_resolution_ratios ?? {}
                                              )

                                            return (
                                              <tr
                                                key={m.model_name}
                                                className='hover:bg-muted/30 transition-colors'
                                              >
                                                {/* 1. 模型名称、厂商、端点、别名、标签、说明 */}
                                                <td className='px-3 py-2 align-top'>
                                                  <div className='flex flex-wrap items-center gap-1.5'>
                                                    <code
                                                      onClick={() =>
                                                        handleCopyModelText(
                                                          copyId,
                                                          m.model_name,
                                                          `已复制模型名称: ${m.model_name}`
                                                        )
                                                      }
                                                      title='点击复制模型名称'
                                                      className='cursor-pointer font-mono font-bold text-xs text-foreground hover:text-violet-600 dark:hover:text-violet-400 inline-flex items-center gap-1'
                                                    >
                                                      {m.model_name}
                                                      {copiedModelKey ===
                                                      copyId ? (
                                                        <Check className='h-3 w-3 text-emerald-600' />
                                                      ) : (
                                                        <Copy className='h-2.5 w-2.5 opacity-50' />
                                                      )}
                                                    </code>

                                                    {m.vendor_name && (
                                                      <Badge
                                                        variant='secondary'
                                                        className='h-4 px-1.5 text-[10px] bg-sky-500/10 text-sky-700 dark:text-sky-300'
                                                      >
                                                        {m.vendor_name}
                                                      </Badge>
                                                    )}

                                                    {(
                                                      m.supported_endpoint_types ??
                                                      []
                                                    ).map((ep) => (
                                                      <Badge
                                                        key={ep}
                                                        variant='outline'
                                                        className='h-4 px-1 text-[9px] font-mono text-muted-foreground'
                                                      >
                                                        {ep}
                                                      </Badge>
                                                    ))}

                                                    {m.tags && (
                                                      <span className='inline-flex items-center gap-0.5 text-[10px] text-violet-600 dark:text-violet-400'>
                                                        <Tag className='h-2.5 w-2.5' />
                                                        {m.tags}
                                                      </span>
                                                    )}
                                                  </div>

                                                  {m.display_name &&
                                                    m.display_name !==
                                                      m.model_name && (
                                                      <div className='text-[10px] text-muted-foreground mt-0.5'>
                                                        显示名:{' '}
                                                        <span className='text-foreground/80'>
                                                          {m.display_name}
                                                        </span>
                                                      </div>
                                                    )}

                                                  {m.description && (
                                                    <div className='text-[10px] text-muted-foreground mt-0.5 line-clamp-2'>
                                                      {m.description}
                                                    </div>
                                                  )}

                                                  {(m.aliases?.length ?? 0) >
                                                    0 && (
                                                    <div className='text-[10px] text-muted-foreground mt-0.5 font-mono'>
                                                      别名:{' '}
                                                      {m.aliases!.join(', ')}
                                                    </div>
                                                  )}

                                                  {m.model_note && (
                                                    <div className='text-[10px] text-amber-700 dark:text-amber-300 mt-0.5 font-mono'>
                                                      说明: {m.model_note}
                                                    </div>
                                                  )}

                                                  {m.billing_expr_summary && (
                                                    <div
                                                      className='text-[10px] text-indigo-600 dark:text-indigo-400 mt-0.5 font-mono'
                                                      title={m.billing_expr}
                                                    >
                                                      计费公式:{' '}
                                                      {m.billing_expr_summary}
                                                    </div>
                                                  )}
                                                </td>

                                                {/* 2. 计费模式 */}
                                                <td className='px-2 py-2 text-center align-top whitespace-nowrap'>
                                                  <div className='flex flex-col items-center gap-1'>
                                                    {isPerCall ? (
                                                      <Badge
                                                        variant='outline'
                                                        className='h-5 px-1.5 text-[10px] border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-300 gap-0.5'
                                                      >
                                                        <Coins className='h-2.5 w-2.5' />
                                                        按次计费
                                                      </Badge>
                                                    ) : (
                                                      <Badge
                                                        variant='outline'
                                                        className='h-5 px-1.5 text-[10px] border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300'
                                                      >
                                                        按量 Token
                                                      </Badge>
                                                    )}
                                                    {m.billing_mode ===
                                                      'tiered_expr' && (
                                                      <span className='text-[9px] text-indigo-600 dark:text-indigo-400 font-mono'>
                                                        阶梯表达式
                                                      </span>
                                                    )}
                                                    {m.billing_mode ===
                                                      'group_rule' && (
                                                      <span className='text-[9px] text-amber-600 dark:text-amber-400 font-mono'>
                                                        分组专属价
                                                      </span>
                                                    )}
                                                  </div>
                                                </td>

                                                {/* 3. 上游倍率明细 */}
                                                <td className='px-2.5 py-2 text-right font-mono align-top whitespace-nowrap'>
                                                  {isPerCall ? (
                                                    <div className='space-y-0.5 text-[10px]'>
                                                      <div>
                                                        <span className='text-muted-foreground'>
                                                          分组倍率:{' '}
                                                        </span>
                                                        <span className='font-semibold text-foreground'>
                                                          {formatRatioNum(
                                                            g.raw_ratio
                                                          )}
                                                          x
                                                        </span>
                                                        {hasDiscountDiff && (
                                                          <span className='text-indigo-600 dark:text-indigo-400'>
                                                            {' '}
                                                            (折算{' '}
                                                            {formatRatioNum(
                                                              g.effective_ratio
                                                            )}
                                                            x)
                                                          </span>
                                                        )}
                                                      </div>
                                                      {(m.model_price ?? 0) >
                                                        0 && (
                                                        <div>
                                                          <span className='text-muted-foreground'>
                                                            基准单价:{' '}
                                                          </span>
                                                          <span className='text-foreground'>
                                                            {formatUsdPrice(
                                                              m.model_price
                                                            )}
                                                            /次
                                                          </span>
                                                        </div>
                                                      )}
                                                      {resolutionEntries.length >
                                                        0 && (
                                                        <div className='text-amber-700 dark:text-amber-300'>
                                                          分辨率:{' '}
                                                          {resolutionEntries
                                                            .map(
                                                              ([k, v]) =>
                                                                `${k}=${formatRatioNum(v)}x`
                                                            )
                                                            .join(' / ')}
                                                        </div>
                                                      )}
                                                    </div>
                                                  ) : (
                                                    <div className='space-y-0.5 text-[10px]'>
                                                      <div>
                                                        <span className='text-muted-foreground'>
                                                          模型基础:{' '}
                                                        </span>
                                                        <span className='font-semibold text-foreground'>
                                                          {formatRatioNum(
                                                            m.model_ratio
                                                          )}
                                                          x
                                                        </span>
                                                        <span className='text-muted-foreground'>
                                                          {' '}
                                                          · 补全:{' '}
                                                        </span>
                                                        <span className='font-semibold text-foreground'>
                                                          {formatRatioNum(
                                                            m.completion_ratio
                                                          )}
                                                          x
                                                        </span>
                                                      </div>
                                                      <div>
                                                        <span className='text-muted-foreground'>
                                                          缓存读:{' '}
                                                        </span>
                                                        <span className='text-sky-600 dark:text-sky-400 font-semibold'>
                                                          {formatRatioNum(
                                                            m.cache_ratio
                                                          )}
                                                          x
                                                        </span>
                                                        <span className='text-muted-foreground'>
                                                          {' '}
                                                          · 缓存写:{' '}
                                                        </span>
                                                        <span className='text-violet-600 dark:text-violet-400 font-semibold'>
                                                          {formatRatioNum(
                                                            m.create_cache_ratio
                                                          )}
                                                          x
                                                        </span>
                                                      </div>
                                                      <div>
                                                        <span className='text-muted-foreground'>
                                                          综合折算倍率:{' '}
                                                        </span>
                                                        <span className='text-indigo-600 dark:text-indigo-400 font-bold'>
                                                          {formatRatioNum(
                                                            (m.model_ratio ??
                                                              0) *
                                                              g.effective_ratio
                                                          )}
                                                          x
                                                        </span>
                                                      </div>
                                                      {((m.image_ratio ?? 0) >
                                                        0 ||
                                                        (m.audio_ratio ?? 0) >
                                                          0) && (
                                                        <div className='text-muted-foreground'>
                                                          {(m.image_ratio ??
                                                            0) > 0 &&
                                                            `图像:${formatRatioNum(m.image_ratio)}x `}
                                                          {(m.audio_ratio ??
                                                            0) > 0 &&
                                                            `音频:${formatRatioNum(m.audio_ratio)}x`}
                                                        </div>
                                                      )}
                                                    </div>
                                                  )}
                                                </td>

                                                {/* 4. 输入 / 输出价格 (或按次单价) */}
                                                <td className='px-2.5 py-2 text-right font-mono align-top whitespace-nowrap'>
                                                  {isPerCall ? (
                                                    <div className='space-y-0.5'>
                                                      <div className='text-xs font-bold text-amber-600 dark:text-amber-400'>
                                                        折算:{' '}
                                                        {formatUsdPrice(
                                                          m.effective_call_price
                                                        )}{' '}
                                                        / 次
                                                      </div>
                                                      {hasDiscountDiff && (
                                                        <div className='text-[10px] text-muted-foreground'>
                                                          上游账面:{' '}
                                                          {formatUsdPrice(
                                                            m.raw_call_price
                                                          )}{' '}
                                                          / 次
                                                        </div>
                                                      )}
                                                      {resolutionEntries.length >
                                                        0 &&
                                                        (m.effective_call_price ??
                                                          0) > 0 && (
                                                          <div className='text-[10px] text-muted-foreground pt-0.5'>
                                                            {resolutionEntries
                                                              .map(
                                                                ([k, r]) =>
                                                                  `${k}: ${formatUsdPrice((m.effective_call_price ?? 0) * r)}`
                                                              )
                                                              .join(' · ')}
                                                          </div>
                                                        )}
                                                    </div>
                                                  ) : (m.effective_input_price ??
                                                      0) > 0 ||
                                                    (m.raw_input_price ?? 0) >
                                                      0 ? (
                                                    <div className='space-y-0.5'>
                                                      <div className='text-[11px]'>
                                                        <span className='text-muted-foreground'>
                                                          输入:{' '}
                                                        </span>
                                                        <strong className='text-emerald-600 dark:text-emerald-400'>
                                                          {formatUsdPrice(
                                                            m.effective_input_price
                                                          )}
                                                          /M
                                                        </strong>
                                                        {hasDiscountDiff && (
                                                          <span className='text-[10px] text-muted-foreground ml-1'>
                                                            (上游{' '}
                                                            {formatUsdPrice(
                                                              m.raw_input_price
                                                            )}
                                                            )
                                                          </span>
                                                        )}
                                                      </div>
                                                      <div className='text-[11px]'>
                                                        <span className='text-muted-foreground'>
                                                          输出:{' '}
                                                        </span>
                                                        <strong className='text-indigo-600 dark:text-indigo-400'>
                                                          {formatUsdPrice(
                                                            m.effective_output_price
                                                          )}
                                                          /M
                                                        </strong>
                                                        {hasDiscountDiff && (
                                                          <span className='text-[10px] text-muted-foreground ml-1'>
                                                            (上游{' '}
                                                            {formatUsdPrice(
                                                              m.raw_output_price
                                                            )}
                                                            )
                                                          </span>
                                                        )}
                                                      </div>
                                                    </div>
                                                  ) : (
                                                    <span className='text-[10px] text-muted-foreground italic'>
                                                      未公开单价
                                                    </span>
                                                  )}
                                                </td>

                                                {/* 5. 缓存读 / 缓存写价格 ($/M) */}
                                                <td className='px-3 py-2 text-right font-mono align-top whitespace-nowrap'>
                                                  {(() => {
                                                    const effCacheRead =
                                                      m.effective_cache_read_price ??
                                                      m.effective_cache_read
                                                    const effCacheWrite =
                                                      m.effective_cache_write_price ??
                                                      m.effective_cache_write
                                                    if (isPerCall) {
                                                      return (
                                                        <span className='text-[10px] text-muted-foreground'>
                                                          按次一口价 (无缓存项)
                                                        </span>
                                                      )
                                                    }
                                                    if (
                                                      (effCacheRead ?? 0) > 0 ||
                                                      (effCacheWrite ?? 0) > 0
                                                    ) {
                                                      return (
                                                        <div className='space-y-0.5'>
                                                          <div className='text-[11px]'>
                                                            <span className='text-muted-foreground'>
                                                              缓存读:{' '}
                                                            </span>
                                                            <strong className='text-sky-600 dark:text-sky-400'>
                                                              {formatUsdPrice(
                                                                effCacheRead
                                                              )}
                                                              /M
                                                            </strong>
                                                            {hasDiscountDiff && (
                                                              <span className='text-[10px] text-muted-foreground ml-1'>
                                                                (上游{' '}
                                                                {formatUsdPrice(
                                                                  m.raw_cache_read_price
                                                                )}
                                                                )
                                                              </span>
                                                            )}
                                                          </div>
                                                          <div className='text-[11px]'>
                                                            <span className='text-muted-foreground'>
                                                              缓存写:{' '}
                                                            </span>
                                                            <strong className='text-violet-600 dark:text-violet-400'>
                                                              {formatUsdPrice(
                                                                effCacheWrite
                                                              )}
                                                              /M
                                                            </strong>
                                                            {hasDiscountDiff && (
                                                              <span className='text-[10px] text-muted-foreground ml-1'>
                                                                (上游{' '}
                                                                {formatUsdPrice(
                                                                  m.raw_cache_write_price
                                                                )}
                                                                )
                                                              </span>
                                                            )}
                                                          </div>
                                                        </div>
                                                      )
                                                    }
                                                    return (
                                                      <span className='text-[10px] text-muted-foreground italic'>
                                                        -
                                                      </span>
                                                    )
                                                  })()}
                                                </td>
                                              </tr>
                                            )
                                          }
                                        )}
                                      </tbody>
                                    </table>
                                  </div>
                                )}
                              </div>
                            </td>
                          </tr>
                        )}
                      </Fragment>
                    )
                  })}
                </tbody>
              </table>
            </div>
          )}
        </div>

        <div className='px-5 py-3 border-t bg-muted/20 flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground shrink-0'>
          <div className='flex items-center gap-2'>
            <span>
              提示：点击任意分组行可展开/收起该分组的完整模型与价格列表；点击模型名或{' '}
              <code className='font-mono'>sk-...</code> 密钥可直接复制。
            </span>
          </div>
          <div className='flex items-center gap-2'>
            {(source.dashboard_url || source.base_url) && (
              <Button
                type='button'
                size='sm'
                variant='ghost'
                className='h-7 px-2.5 text-xs gap-1'
                onClick={() =>
                  window.open(
                    source.dashboard_url || source.base_url,
                    '_blank',
                    'noopener,noreferrer'
                  )
                }
              >
                <ExternalLink className='h-3.5 w-3.5' />
                打开上游后台
              </Button>
            )}
            <Button
              type='button'
              size='sm'
              variant='outline'
              className='h-7 px-3 text-xs'
              onClick={() => onOpenChange(false)}
            >
              关闭
            </Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  )
}
