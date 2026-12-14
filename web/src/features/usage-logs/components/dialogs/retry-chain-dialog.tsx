import { Check, Copy, GitBranch, CheckCircle2, XCircle, ShieldAlert } from 'lucide-react'
import { useState } from 'react'

import { Dialog } from '@/components/dialog'
import { StatusBadge } from '@/components/status-badge'
import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'
import { cn } from '@/lib/utils'

import type { LogOtherData, RetryHopInfo, UsageLog } from '../../types'

interface RetryChainDialogProps {
  log: UsageLog
  other: LogOtherData | null
  open: boolean
  onOpenChange: (open: boolean) => void
}

function getStageMeta(stage: string, statusCode?: number) {
  if (stage === 'success' || statusCode === 200) {
    return {
      label: '最终成功',
      variant: 'success' as const,
      Icon: CheckCircle2,
      borderClass: 'border-emerald-500/30 bg-emerald-500/5',
    }
  }
  if (stage === 'cost_guard') {
    return {
      label: '防亏本拦截',
      variant: 'warning' as const,
      Icon: ShieldAlert,
      borderClass: 'border-amber-500/35 bg-amber-500/5',
    }
  }
  if (stage === 'get_channel') {
    return {
      label: '选路不可用',
      variant: 'warning' as const,
      Icon: XCircle,
      borderClass: 'border-orange-500/30 bg-orange-500/5',
    }
  }
  return {
    label: '上游报错',
    variant: 'destructive' as const,
    Icon: XCircle,
    borderClass: 'border-rose-500/30 bg-rose-500/5',
  }
}

function formatDurationMs(ms?: number): string {
  if (!ms || ms <= 0) return ''
  if (ms < 1000) return `${ms}ms`
  return `${(ms / 1000).toFixed(2)}s`
}

export function RetryChainDialog({
  log,
  other,
  open,
  onOpenChange,
}: RetryChainDialogProps) {
  const { copyToClipboard } = useCopyToClipboard()
  const [copiedIdx, setCopiedIdx] = useState<number | null>(null)

  const retryChain: RetryHopInfo[] = Array.isArray(other?.admin_info?.retry_chain)
    ? other.admin_info.retry_chain
    : []
  const rawUseChannel = other?.admin_info?.use_channel ?? []
  const useChannel = Array.isArray(rawUseChannel)
    ? rawUseChannel.map(String).filter(Boolean)
    : []

  const handleCopy = (text: string, idx: number) => {
    void copyToClipboard(text)
    setCopiedIdx(idx)
    setTimeout(() => setCopiedIdx((prev) => (prev === idx ? null : prev)), 1500)
  }

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={
        <span className='flex items-center gap-2'>
          <GitBranch className='size-4 text-amber-500' />
          <span>全链路调度与报错详情</span>
          {retryChain.length > 0 ? (
            <StatusBadge
              label={`共 ${retryChain.length} 跳`}
              variant='neutral'
              size='sm'
              copyable={false}
            />
          ) : useChannel.length > 0 ? (
            <StatusBadge
              label={`共 ${useChannel.length} 跳`}
              variant='neutral'
              size='sm'
              copyable={false}
            />
          ) : null}
        </span>
      }
      description={`用户 ${log.username || '-'} · 模型 ${log.model_name || '-'}${log.request_id ? ` · 请求 ID: ${log.request_id}` : ''}`}
      contentClassName='sm:max-w-2xl max-h-[85vh] overflow-hidden flex flex-col'
    >
      <div className='flex flex-col gap-3 overflow-y-auto pr-1 text-xs'>
        {retryChain.length > 0 ? (
          retryChain.map((hop, idx) => {
            const meta = getStageMeta(hop.stage, hop.status_code)
            const Icon = meta.Icon
            const dur = formatDurationMs(hop.duration_ms)
            const errorText = hop.error?.trim()

            return (
              <div
                key={`${hop.attempt}-${hop.channel_id}-${idx}`}
                className={cn(
                  'rounded-lg border p-3 transition-colors',
                  meta.borderClass
                )}
              >
                <div className='flex flex-wrap items-center justify-between gap-2'>
                  <div className='flex flex-wrap items-center gap-1.5'>
                    <Icon className='size-3.5 shrink-0 opacity-85' />
                    <span className='font-mono font-semibold text-foreground'>
                      #{hop.attempt || idx + 1}
                    </span>
                    <StatusBadge
                      label={`#${hop.channel_id}`}
                      autoColor={String(hop.channel_id)}
                      size='sm'
                      showDot={false}
                      copyable={false}
                      className='font-mono'
                    />
                    {hop.channel_name && (
                      <span className='font-medium text-foreground/90 break-all'>
                        {hop.channel_name}
                      </span>
                    )}
                    {hop.upstream_model &&
                      hop.upstream_model !== log.model_name && (
                        <StatusBadge
                          label={`→ ${hop.upstream_model}`}
                          variant='neutral'
                          size='sm'
                          showDot={false}
                          copyable={false}
                          className='font-mono'
                        />
                      )}
                  </div>
                  <div className='flex items-center gap-1.5 shrink-0'>
                    <StatusBadge
                      label={meta.label}
                      variant={meta.variant}
                      size='sm'
                      showDot={false}
                      copyable={false}
                    />
                    {typeof hop.status_code === 'number' &&
                      hop.status_code > 0 && (
                        <StatusBadge
                          label={`HTTP ${hop.status_code}`}
                          variant={
                            hop.status_code >= 200 && hop.status_code < 300
                              ? 'success'
                              : 'destructive'
                          }
                          size='sm'
                          showDot={false}
                          copyable={false}
                          className='font-mono'
                        />
                      )}
                    {dur && (
                      <span className='font-mono text-[11px] text-muted-foreground tabular-nums'>
                        {dur}
                      </span>
                    )}
                  </div>
                </div>

                {errorText && (
                  <div className='mt-2 flex items-start justify-between gap-2 rounded bg-background/80 px-2.5 py-2 border border-border/60'>
                    <pre className='font-mono text-[11px] leading-relaxed whitespace-pre-wrap break-all text-foreground/90 flex-1'>
                      {errorText}
                    </pre>
                    <button
                      type='button'
                      onClick={() => handleCopy(errorText, idx)}
                      className='text-muted-foreground hover:text-foreground shrink-0 p-1 rounded transition-colors'
                      title='复制报错详情'
                    >
                      {copiedIdx === idx ? (
                        <Check className='size-3.5 text-emerald-500' />
                      ) : (
                        <Copy className='size-3.5' />
                      )}
                    </button>
                  </div>
                )}
              </div>
            )
          })
        ) : (
          <div className='flex flex-col gap-2.5'>
            {useChannel.length > 0 && (
              <div className='rounded-lg border border-border/70 bg-muted/30 p-3'>
                <div className='font-medium text-foreground mb-1'>
                  渠道调度顺序
                </div>
                <div className='font-mono text-muted-foreground break-all'>
                  {useChannel.map((id) => `#${id}`).join(' → ')}
                </div>
                <div className='mt-1.5 text-[11px] text-muted-foreground'>
                  该历史日志在逐跳详情上线前产生，仅保留了渠道链路顺序；以下为最终记录的报错信息：
                </div>
              </div>
            )}
            {log.content && (
              <div className='rounded-lg border border-rose-500/30 bg-rose-500/5 p-3'>
                <div className='flex items-center justify-between mb-1'>
                  <span className='font-medium text-rose-600 dark:text-rose-400'>
                    最终报错原因
                  </span>
                  <button
                    type='button'
                    onClick={() => handleCopy(log.content, -1)}
                    className='text-muted-foreground hover:text-foreground p-1 rounded'
                    title='复制'
                  >
                    {copiedIdx === -1 ? (
                      <Check className='size-3.5 text-emerald-500' />
                    ) : (
                      <Copy className='size-3.5' />
                    )}
                  </button>
                </div>
                <pre className='font-mono text-[11px] leading-relaxed whitespace-pre-wrap break-all text-foreground/90'>
                  {log.content}
                </pre>
              </div>
            )}
          </div>
        )}
      </div>
    </Dialog>
  )
}
