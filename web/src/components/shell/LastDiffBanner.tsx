import * as React from 'react';
import {
  ArrowRight,
  ChevronDown,
  ChevronUp,
  FileCheck2,
  FilePlus2,
  Sparkles,
  Users,
} from 'lucide-react';
import type { BoardColumn, ProjectDiff } from '../../api/types';
import { formatTimestamp, pathBasename } from '../../lib/utils';
import { useWorkbench } from '../../store/WorkbenchContext';
import { Badge } from '../ui/badge';

const columnLabel: Record<BoardColumn | '', string> = {
  '': '新增',
  blocked: '待核实卡点',
  todo: '待推进',
  resolved: '已消解',
};

/** Reports whether a ProjectDiff contains at least one user-visible workspace change. */
export function hasProjectDiffChanges(diff: ProjectDiff | null | undefined): diff is ProjectDiff {
  if (!diff) return false;
  return (
    diff.sources_changed.length > 0 ||
    diff.card_updates_added.length > 0 ||
    diff.people_changed.length > 0 ||
    diff.board_transitions.length > 0 ||
    diff.deliverables_updated.length > 0 ||
    diff.agent_md_changed
  );
}

/**
 * Compact expandable banner displayed below the project topbar whenever `.last_diff.json`
 * reports workspace updates from the most recent Agent sync run.
 */
export function LastDiffBanner() {
  const { projectDetail, openSidePeek, setActiveView } = useWorkbench();
  const [expanded, setExpanded] = React.useState(false);

  const projectId = projectDetail?.project.id ?? null;
  React.useEffect(() => {
    setExpanded(false);
  }, [projectId]);

  const diff = projectDetail?.last_diff;
  if (!hasProjectDiffChanges(diff)) {
    return null;
  }

  const summaryParts: string[] = [];
  if (diff.board_transitions.length > 0) {
    summaryParts.push(`${diff.board_transitions.length} 条看板流转`);
  }
  if (diff.card_updates_added.length > 0) {
    summaryParts.push(`${diff.card_updates_added.length} 项项目卡更新`);
  }
  if (diff.deliverables_updated.length > 0) {
    summaryParts.push(`${diff.deliverables_updated.length} 份交付草稿更新`);
  }
  if (diff.sources_changed.length > 0) {
    summaryParts.push(`${diff.sources_changed.length} 份资料变更`);
  }
  if (diff.people_changed.length > 0) {
    summaryParts.push(`${diff.people_changed.length} 位人物档案变更`);
  }
  if (diff.agent_md_changed) {
    summaryParts.push('AGENT.md 已更新');
  }

  return (
    <section
      data-testid="last-diff-banner"
      className="shrink-0 border-b border-border/80 bg-muted/45 px-4 py-2 text-xs"
    >
      <div className="flex items-center justify-between gap-3">
        <button
          type="button"
          onClick={() => setExpanded((prev) => !prev)}
          aria-expanded={expanded}
          className="flex min-w-0 flex-1 items-center gap-2 text-left text-foreground hover:text-foreground/80 cursor-pointer"
        >
          <Sparkles className="size-3.5 shrink-0 text-muted-foreground" />
          <span className="font-medium shrink-0">最近同步变更</span>
          <span className="truncate text-muted-foreground">{summaryParts.join(' · ')}</span>
          {diff.computed_at && (
            <span className="hidden sm:inline text-[11px] text-muted-foreground/75 tabular-nums shrink-0">
              {formatTimestamp(diff.computed_at)}
            </span>
          )}
        </button>

        <button
          type="button"
          onClick={() => setExpanded((prev) => !prev)}
          aria-label={expanded ? '收起变更明细' : '展开变更明细'}
          className="inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] font-medium text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer"
        >
          <span>{expanded ? '收起' : '明细'}</span>
          {expanded ? <ChevronUp className="size-3.5" /> : <ChevronDown className="size-3.5" />}
        </button>
      </div>

      {expanded && (
        <div
          data-testid="last-diff-details"
          className="mt-2.5 grid max-h-[34vh] gap-2 overflow-y-auto border-t border-border/70 pt-2.5 pr-1 sm:grid-cols-2 workbench-scroll"
        >
          {diff.board_transitions.length > 0 && (
            <div className="rounded-md border border-border/80 bg-white p-2.5 space-y-1.5">
              <div className="text-[11px] font-medium text-muted-foreground">看板事项变化</div>
              <ul className="space-y-1">
                {diff.board_transitions.map((tr) => (
                  <li key={`${tr.item_id}-${tr.to_column}`} className="flex items-center justify-between gap-2">
                    <button
                      type="button"
                      onClick={() => openSidePeek({ kind: 'board_item', itemId: tr.item_id })}
                      className="min-w-0 truncate text-left text-xs text-foreground hover:underline cursor-pointer"
                    >
                      {tr.title}
                    </button>
                    <span className="inline-flex items-center gap-1 shrink-0 text-[11px] text-muted-foreground">
                      <span>{columnLabel[tr.from_column]}</span>
                      <ArrowRight className="size-3" />
                      <Badge variant="muted" className="px-1.5 py-0 text-[10px]">
                        {columnLabel[tr.to_column]}
                      </Badge>
                    </span>
                  </li>
                ))}
              </ul>
            </div>
          )}

          {diff.deliverables_updated.length > 0 && (
            <div className="rounded-md border border-border/80 bg-white p-2.5 space-y-1.5">
              <div className="text-[11px] font-medium text-muted-foreground">更新的交付草稿</div>
              <ul className="space-y-1">
                {diff.deliverables_updated.map((relPath) => (
                  <li key={relPath}>
                    <button
                      type="button"
                      onClick={() => openSidePeek({ kind: 'deliverable', path: relPath })}
                      className="inline-flex max-w-full items-center gap-1.5 text-xs text-foreground hover:underline cursor-pointer"
                    >
                      <FileCheck2 className="size-3.5 shrink-0 text-muted-foreground" />
                      <span className="truncate font-mono">{pathBasename(relPath)}</span>
                    </button>
                  </li>
                ))}
              </ul>
            </div>
          )}

          {diff.sources_changed.length > 0 && (
            <div className="rounded-md border border-border/80 bg-white p-2.5 space-y-1.5">
              <div className="text-[11px] font-medium text-muted-foreground">资料库新增/变更</div>
              <ul className="space-y-1">
                {diff.sources_changed.map((relPath) => (
                  <li key={relPath}>
                    <button
                      type="button"
                      onClick={() => openSidePeek({ kind: 'evidence', sourcePath: relPath })}
                      className="inline-flex max-w-full items-center gap-1.5 text-xs text-foreground hover:underline cursor-pointer"
                    >
                      <FilePlus2 className="size-3.5 shrink-0 text-muted-foreground" />
                      <span className="truncate font-mono">{pathBasename(relPath)}</span>
                    </button>
                  </li>
                ))}
              </ul>
            </div>
          )}

          {(diff.card_updates_added.length > 0 ||
            diff.people_changed.length > 0 ||
            diff.agent_md_changed) && (
            <div className="rounded-md border border-border/80 bg-white p-2.5 space-y-1.5">
              <div className="text-[11px] font-medium text-muted-foreground">结构化档案更新</div>
              <div className="flex flex-wrap gap-1.5">
                {diff.card_updates_added.length > 0 && (
                  <button
                    type="button"
                    onClick={() => setActiveView('card')}
                    className="inline-flex items-center gap-1 rounded border border-border bg-muted/60 px-2 py-0.5 text-[11px] text-foreground hover:bg-accent cursor-pointer"
                  >
                    查看 {diff.card_updates_added.length} 项项目卡更新
                  </button>
                )}
                {diff.people_changed.length > 0 && (
                  <button
                    type="button"
                    onClick={() => setActiveView('people')}
                    className="inline-flex items-center gap-1 rounded border border-border bg-muted/60 px-2 py-0.5 text-[11px] text-foreground hover:bg-accent cursor-pointer"
                  >
                    <Users className="size-3" />
                    {diff.people_changed.length} 位人物档案更新
                  </button>
                )}
                {diff.agent_md_changed && (
                  <button
                    type="button"
                    onClick={() => openSidePeek({ kind: 'agent_md' })}
                    className="inline-flex items-center gap-1 rounded border border-border bg-muted/60 px-2 py-0.5 text-[11px] text-foreground hover:bg-accent cursor-pointer"
                  >
                    查看 AGENT.md
                  </button>
                )}
              </div>
            </div>
          )}
        </div>
      )}
    </section>
  );
}
