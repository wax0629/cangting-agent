import * as React from 'react';
import {
  AlertTriangle,
  ChevronRight,
  ExternalLink,
  RotateCw,
  ShieldAlert,
  ShieldCheck,
  StopCircle,
} from 'lucide-react';
import type { SessionActionView } from '../api/types';
import { Badge } from '../components/ui';
import { cn } from '../lib/utils';
import type { SidePeekTarget } from '../store/WorkbenchContext';
import {
  formatCompactArgs,
  getToolContext,
  summarizeSessionAction,
  type ActionDisplaySummary,
  type ActionTone,
  type ToolContextEntry,
} from './actionUtils';

export interface ActionTraceProps {
  actions: SessionActionView[];
  projectId?: string | null;
  toolContextMap?: Map<string, ToolContextEntry>;
  existingDocPaths?: ReadonlySet<string>;
  healedByActionId?: Set<string>;
  recoveredBlockedIds?: Set<string>;
  onOpenSidePeek: (target: SidePeekTarget) => void;
}

function statusDotClass(tone: ActionTone): string {
  switch (tone) {
    case 'running':
      return 'bg-brand animate-pulse';
    case 'pending':
      return 'bg-slate-400 animate-pulse';
    case 'success':
      return 'bg-emerald-500';
    case 'intercepted':
      return 'bg-red-500';
    case 'error':
      return 'bg-red-500';
    case 'unknown':
      return 'bg-amber-500';
    case 'aborted':
      return 'bg-slate-400';
  }
}

interface ActionDisclosureRowProps {
  action: SessionActionView;
  summary: ActionDisplaySummary;
  isSelfHealed: boolean;
  wasRecoveredLater: boolean;
  onOpenSidePeek: (target: SidePeekTarget) => void;
}

const ActionDisclosureRow = React.memo(function ActionDisclosureRow({
  action,
  summary,
  isSelfHealed,
  wasRecoveredLater,
  onOpenSidePeek,
}: ActionDisclosureRowProps) {
  const [expanded, setExpanded] = React.useState(false);

  const argsPreview = React.useMemo(
    () => (expanded ? formatCompactArgs(summary.argsObject) : ''),
    [expanded, summary.argsObject]
  );

  const hasDetailContent = Boolean(
    summary.errorDetail ||
      summary.outputDetail ||
      summary.normalizedPath ||
      argsPreview
  );

  const isDanger = summary.tone === 'intercepted' || summary.tone === 'error';

  return (
    <div
      data-testid="action-trace-row"
      data-action-id={action.id}
      data-tool-name={action.tool_name}
      data-action-state={action.state}
      data-action-intercepted={summary.isIntercepted ? 'true' : undefined}
      className="min-w-0"
    >
      <div
        className={cn(
          'group flex min-w-0 items-center justify-between gap-1.5 rounded-md px-1.5 py-1 transition-colors',
          summary.isIntercepted
            ? 'bg-red-50/70 hover:bg-red-50'
            : 'hover:bg-muted/70'
        )}
      >
        <div className="flex min-w-0 flex-1 items-center gap-1">
          <button
            type="button"
            onClick={() => setExpanded((prev) => !prev)}
            aria-expanded={expanded}
            title={summary.title}
            className={cn(
              'flex items-center gap-1.5 text-left text-xs focus:outline-none focus-visible:ring-1 focus-visible:ring-ring rounded cursor-pointer',
              summary.targetLabel && summary.sidePeekTarget
                ? 'shrink-0'
                : 'min-w-0 flex-1'
            )}
          >
            <ChevronRight
              className={cn(
                'size-3 shrink-0 text-muted-foreground transition-transform duration-150',
                expanded && 'rotate-90 text-foreground'
              )}
            />

            <span
              aria-hidden="true"
              className={cn('size-1.5 shrink-0 rounded-full', statusDotClass(summary.tone))}
            />

            <span
              className={cn(
                'shrink-0 whitespace-nowrap font-medium',
                isDanger ? 'text-red-700' : 'text-foreground'
              )}
            >
              {summary.verb}
            </span>

            {summary.queryLabel && (
              <span className="min-w-0 truncate font-mono text-[11px] text-slate-700">
                · {summary.queryLabel}
              </span>
            )}

            {summary.targetLabel && !summary.sidePeekTarget && (
              <span className="min-w-0 truncate font-mono text-[11px] text-muted-foreground">
                · {summary.targetLabel}
              </span>
            )}

            {summary.targetLabel && summary.sidePeekTarget && (
              <span className="shrink-0 text-muted-foreground/70">·</span>
            )}
          </button>

          {summary.targetLabel && summary.sidePeekTarget && (
            <button
              type="button"
              data-testid="action-trace-path-link"
              aria-label={`侧边预览 ${summary.normalizedPath}`}
              onClick={(e) => {
                e.stopPropagation();
                onOpenSidePeek(summary.sidePeekTarget!);
              }}
              title={`在侧边预览打开 ${summary.normalizedPath}`}
              className="inline-flex min-w-0 items-center gap-1 rounded px-1 py-0.5 font-mono text-[11px] text-foreground/80 hover:bg-accent hover:text-foreground hover:underline cursor-pointer"
            >
              <span className="truncate">{summary.targetLabel}</span>
              <ExternalLink className="size-2.5 shrink-0 opacity-70" />
            </button>
          )}
        </div>

        <div className="flex shrink-0 items-center gap-1">
          {summary.isIntercepted && summary.badgeText && (
            <Badge
              variant="destructive"
              data-testid="action-intercept-badge"
              className="px-1.5 py-0 text-[10px] gap-0.5"
            >
              <ShieldAlert className="size-2.5" />
              {summary.badgeText}
            </Badge>
          )}

          {!summary.isIntercepted && summary.tone === 'error' && (
            <Badge variant="destructive" className="px-1.5 py-0 text-[10px] gap-0.5">
              <AlertTriangle className="size-2.5" />
              执行失败
            </Badge>
          )}

          {summary.firewallPassed && (
            <Badge
              variant="success"
              data-testid="action-firewall-pass-badge"
              className="px-1.5 py-0 text-[10px] gap-0.5"
            >
              <ShieldCheck className="size-2.5" />
              已过审
            </Badge>
          )}

          {isSelfHealed && (
            <Badge
              variant="info"
              data-testid="action-self-healed-badge"
              className="px-1.5 py-0 text-[10px] gap-0.5"
            >
              <RotateCw className="size-2.5" />
              自动修正重写
            </Badge>
          )}

          {summary.tone === 'unknown' && (
            <Badge
              variant="warning"
              data-testid="action-unknown-badge"
              className="px-1.5 py-0 text-[10px]"
            >
              待核实
            </Badge>
          )}

          {summary.tone === 'aborted' && (
            <Badge
              variant="muted"
              data-testid="action-aborted-badge"
              className="px-1.5 py-0 text-[10px] gap-0.5"
            >
              <StopCircle className="size-2.5" />
              已中止未执行
            </Badge>
          )}

          {summary.suffix && (
            <span className="shrink-0 text-[10.5px] text-muted-foreground tabular-nums">
              {summary.suffix}
            </span>
          )}

          {summary.durationLabel && (
            <span className="font-mono text-[10.5px] text-muted-foreground tabular-nums">
              {summary.durationLabel}
            </span>
          )}
        </div>
      </div>

      {expanded && hasDetailContent && (
        <div
          data-testid="action-trace-details"
          className={cn(
            'mt-1 ml-2.5 space-y-2 border-l-2 pl-3 py-1.5 text-[11.5px]',
            summary.isIntercepted
              ? 'border-red-300 bg-red-50/40 rounded-r-md pr-2.5'
              : isDanger
                ? 'border-red-200'
                : 'border-border'
          )}
        >
          {summary.normalizedPath && (
            <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-muted-foreground">
              <span className="font-mono break-all text-slate-700">
                {summary.normalizedPath}
              </span>
              {summary.sidePeekTarget && (
                <button
                  type="button"
                  onClick={() => onOpenSidePeek(summary.sidePeekTarget!)}
                  className="inline-flex shrink-0 items-center gap-1 rounded border border-border bg-muted/60 px-1.5 py-0.5 text-[10.5px] font-medium text-foreground/85 hover:bg-accent hover:text-foreground cursor-pointer"
                >
                  <ExternalLink className="size-2.5" />
                  侧边预览
                </button>
              )}
            </div>
          )}

          {summary.isIntercepted && (
            <div className="rounded-md border border-red-200 bg-white/90 p-2 space-y-1">
              <div className="flex items-center justify-between gap-2 text-[11px] font-semibold text-red-700">
                <span className="inline-flex items-center gap-1">
                  <ShieldAlert className="size-3.5 shrink-0" />
                  {summary.interceptionTitle ?? '防火墙/门禁已拦截'}
                </span>
                {wasRecoveredLater && (
                  <span className="text-[10.5px] font-medium text-emerald-700">
                    后续已自动修正重写
                  </span>
                )}
              </div>
              {summary.errorDetail && (
                <pre className="m-0 whitespace-pre-wrap break-words font-mono text-[11px] leading-relaxed text-red-900">
                  {summary.errorDetail}
                </pre>
              )}
            </div>
          )}

          {summary.tone === 'unknown' && (
            <div className="rounded-md border border-amber-200 bg-amber-50/70 p-2 space-y-1">
              <div className="text-[11px] font-semibold text-amber-800">
                操作在执行中被中断，是否已落盘待核实
              </div>
              {summary.errorDetail && (
                <pre className="m-0 whitespace-pre-wrap break-words font-mono text-[11px] leading-relaxed text-amber-900">
                  {summary.errorDetail}
                </pre>
              )}
            </div>
          )}

          {summary.tone === 'aborted' && (
            <div className="rounded-md border border-border bg-muted/40 p-2 space-y-1">
              <div className="text-[11px] font-medium text-muted-foreground">
                该操作在执行前已被手动中止
              </div>
              {summary.errorDetail && (
                <pre className="m-0 whitespace-pre-wrap break-words font-mono text-[11px] leading-relaxed text-muted-foreground">
                  {summary.errorDetail}
                </pre>
              )}
            </div>
          )}

          {!summary.isIntercepted &&
            summary.tone !== 'unknown' &&
            summary.tone !== 'aborted' &&
            summary.errorDetail && (
              <pre className="m-0 max-h-44 overflow-auto whitespace-pre-wrap break-words rounded-md border border-red-200 bg-red-50/60 p-2 font-mono text-[11px] leading-relaxed text-red-800 workbench-scroll">
                {summary.errorDetail}
              </pre>
            )}

          {summary.outputDetail && (
            <div className="space-y-0.5">
              <div className="text-[10.5px] font-medium text-muted-foreground">执行返回</div>
              <pre className="m-0 max-h-40 overflow-auto whitespace-pre-wrap break-words rounded-md border border-border bg-muted/50 p-2 font-mono text-[11px] leading-relaxed text-slate-700 workbench-scroll">
                {summary.outputDetail}
              </pre>
            </div>
          )}

          {argsPreview && (
            <div className="space-y-0.5">
              <div className="text-[10.5px] font-medium text-muted-foreground">调用参数</div>
              <pre className="m-0 max-h-36 overflow-auto whitespace-pre-wrap break-words rounded-md border border-border/80 bg-surface p-2 font-mono text-[11px] leading-relaxed text-muted-foreground workbench-scroll">
                {argsPreview}
              </pre>
            </div>
          )}
        </div>
      )}
    </div>
  );
});

/** High-density collapsible list of Eri workspace tool invocations (`ls`/`grep`/`read`/`write`/`edit`/`rm`). */
export function ActionTrace({
  actions,
  projectId,
  toolContextMap,
  existingDocPaths,
  healedByActionId,
  recoveredBlockedIds,
  onOpenSidePeek,
}: ActionTraceProps) {
  if (actions.length === 0) return null;

  const rows: React.ReactNode[] = [];
  let reads: React.ReactElement[] = [];
  const flushReads = () => {
    if (reads.length < 2) {
      rows.push(...reads);
    } else {
      rows.push(
        <details key={`reads-${reads[0].key}`}>
          <summary className="cursor-pointer px-1.5 py-1 text-[11px] text-muted-foreground">
            查阅资料 · {reads.length} 次
          </summary>
          {reads}
        </details>
      );
    }
    reads = [];
  };
  for (const [index, action] of actions.entries()) {
    const summary = summarizeSessionAction(
      action,
      projectId,
      getToolContext(toolContextMap, action),
      existingDocPaths
    );
    const row = (
      <ActionDisclosureRow
        key={action.id}
        action={action}
        summary={summary}
        isSelfHealed={Boolean(healedByActionId?.has(action.id))}
        wasRecoveredLater={Boolean(recoveredBlockedIds?.has(action.id))}
        onOpenSidePeek={onOpenSidePeek}
      />
    );
    if (action.run_id !== actions[index - 1]?.run_id) flushReads();
    if (
      summary.tone === 'success' &&
      !action.side_effect &&
      ['ls', 'grep', 'read'].includes(action.tool_name)
    ) {
      reads.push(row);
    } else {
      flushReads();
      rows.push(row);
    }
  }
  flushReads();

  return (
    <div
      data-testid="action-trace-list"
      className="my-1.5 space-y-0.5 rounded-lg border border-border/80 bg-muted/25 px-1.5 py-1.5"
    >
      {rows}
    </div>
  );
}
