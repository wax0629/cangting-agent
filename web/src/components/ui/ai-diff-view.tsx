import * as React from 'react';
import { ArrowRight, ChevronRight, FileDiff } from 'lucide-react';
import {
  BOARD_COLUMN_TEXT,
  computeInlineHighlight,
  type AiFileDiff,
  type BoardCardDiffEntry,
  type DiffHunk,
  type DiffLine,
  type InlineHighlightSegment,
} from '../../lib/aiDiff';
import { cn } from '../../lib/utils';
import { StatusIcon } from './status-icon';

export interface AiDiffViewProps {
  diff: AiFileDiff;
  onOpenBoardItem?: (itemId: string) => void;
  className?: string;
}

function renderSegments(
  segs: InlineHighlightSegment[],
  tone: 'add' | 'remove'
): React.ReactNode {
  return segs.map((seg, idx) =>
    seg.emphasized ? (
      <mark
        key={idx}
        className={cn(
          'rounded-xs px-0.5 text-inherit',
          tone === 'remove' ? 'bg-rose-200/80' : 'bg-emerald-200/85'
        )}
      >
        {seg.text}
      </mark>
    ) : (
      <React.Fragment key={idx}>{seg.text}</React.Fragment>
    )
  );
}

interface PairedDiffRow {
  line: DiffLine;
  inlineSegs?: InlineHighlightSegment[];
}

function pairInlineHighlights(lines: readonly DiffLine[]): PairedDiffRow[] {
  const rows: PairedDiffRow[] = [];
  let i = 0;
  while (i < lines.length) {
    const cur = lines[i];
    if (
      cur.kind === 'remove' &&
      i + 1 < lines.length &&
      lines[i + 1].kind === 'add' &&
      (i === 0 || lines[i - 1].kind !== 'remove') &&
      (i + 2 >= lines.length || lines[i + 2].kind !== 'add')
    ) {
      const next = lines[i + 1];
      const { beforeSegs, afterSegs } = computeInlineHighlight(cur.text, next.text);
      rows.push({ line: cur, inlineSegs: beforeSegs });
      rows.push({ line: next, inlineSegs: afterSegs });
      i += 2;
      continue;
    }
    rows.push({ line: cur });
    i += 1;
  }
  return rows;
}

function DiffChangeRow({
  tone,
  text,
}: {
  tone: 'remove' | 'add';
  text: string;
}) {
  return (
    <div
      data-diff-line={tone}
      className={cn(
        'flex items-start gap-2 rounded px-2.5 py-1.5 text-[12px] leading-relaxed',
        tone === 'remove'
          ? 'bg-rose-50/75 text-rose-950'
          : 'bg-emerald-50/80 text-emerald-950'
      )}
    >
      <span
        aria-label={tone === 'remove' ? '删除' : '新增'}
        className={cn(
          'mt-0.5 inline-flex size-4 shrink-0 select-none items-center justify-center rounded font-mono text-[11px] font-semibold leading-none',
          tone === 'remove'
            ? 'bg-rose-500/15 text-rose-600'
            : 'bg-emerald-500/15 text-emerald-700'
        )}
      >
        {tone === 'remove' ? '-' : '+'}
      </span>
      <span className="min-w-0 flex-1 whitespace-pre-wrap break-words">{text}</span>
    </div>
  );
}

function LineDiffHunkCard({
  hunk,
  index,
  total,
}: {
  hunk: DiffHunk;
  index: number;
  total: number;
}) {
  const paired = React.useMemo(() => pairInlineHighlights(hunk.lines), [hunk.lines]);

  return (
    <div
      data-testid="ai-diff-hunk"
      className="overflow-hidden rounded-lg border border-border/85 bg-white"
    >
      {total > 1 && (
        <div className="flex items-center justify-between border-b border-border/60 bg-muted/35 px-3 py-1.5 text-[11px] text-muted-foreground">
          <span className="font-medium text-foreground/75">改动片段 {index + 1}</span>
          <span className="flex items-center gap-2 tabular-nums">
            {hunk.addedCount > 0 && (
              <span className="text-emerald-700">+{hunk.addedCount}</span>
            )}
            {hunk.removedCount > 0 && (
              <span className="text-rose-700">-{hunk.removedCount}</span>
            )}
          </span>
        </div>
      )}

      <div className="divide-y divide-border/20 text-[12px] leading-[1.65]">
        {paired.map(({ line, inlineSegs }, idx) => {
          if (line.kind === 'ellipsis') {
            return (
              <div
                key={idx}
                className="bg-muted/30 px-3 py-1 text-center text-[11px] text-muted-foreground/80 select-none"
              >
                {line.text}
              </div>
            );
          }

          if (line.kind === 'remove') {
            return (
              <div
                key={idx}
                data-diff-line="remove"
                className="flex items-start gap-2 bg-rose-50/75 px-3 py-1 text-rose-950"
              >
                <span
                  aria-label="删除"
                  className="mt-0.5 inline-flex size-4 shrink-0 select-none items-center justify-center rounded bg-rose-500/15 font-mono text-[11px] font-semibold leading-none text-rose-600"
                >
                  -
                </span>
                <span className="min-w-0 flex-1 whitespace-pre-wrap break-words">
                  {inlineSegs ? renderSegments(inlineSegs, 'remove') : line.text || ' '}
                </span>
              </div>
            );
          }

          if (line.kind === 'add') {
            return (
              <div
                key={idx}
                data-diff-line="add"
                className="flex items-start gap-2 bg-emerald-50/75 px-3 py-1 text-emerald-950"
              >
                <span
                  aria-label="新增"
                  className="mt-0.5 inline-flex size-4 shrink-0 select-none items-center justify-center rounded bg-emerald-500/15 font-mono text-[11px] font-semibold leading-none text-emerald-700"
                >
                  +
                </span>
                <span className="min-w-0 flex-1 whitespace-pre-wrap break-words">
                  {inlineSegs ? renderSegments(inlineSegs, 'add') : line.text || ' '}
                </span>
              </div>
            );
          }

          return (
            <div
              key={idx}
              data-diff-line="context"
              className="flex items-start gap-2 bg-white px-3 py-1 text-muted-foreground"
            >
              <span aria-hidden="true" className="w-4 shrink-0 select-none" />
              <span className="min-w-0 flex-1 whitespace-pre-wrap break-words">
                {line.text || ' '}
              </span>
            </div>
          );
        })}
      </div>
    </div>
  );
}

function BoardCardDiffItem({
  entry,
  onOpenBoardItem,
}: {
  entry: BoardCardDiffEntry;
  onOpenBoardItem?: (itemId: string) => void;
}) {
  const kindMeta =
    entry.kind === 'added'
      ? {
          symbol: '+',
          label: '新增',
          cls: 'bg-emerald-50 text-emerald-700 border-emerald-200/80',
        }
      : entry.kind === 'removed'
        ? {
            symbol: '-',
            label: '删除',
            cls: 'bg-rose-50 text-rose-700 border-rose-200/80',
          }
        : entry.kind === 'moved'
          ? {
              symbol: '~',
              label: '修改 · 流转',
              cls: 'bg-amber-50 text-amber-700 border-amber-200/80',
            }
          : {
              symbol: '~',
              label: '修改',
              cls: 'bg-amber-50 text-amber-700 border-amber-200/80',
            };

  const isClickable = Boolean(entry.itemId && entry.kind !== 'removed' && onOpenBoardItem);

  const cardBody = (
    <>
      <div className="flex items-start justify-between gap-2">
        <div className="min-w-0 flex-1 space-y-1">
          <div className="flex flex-wrap items-center gap-1.5">
            <span
              className={cn(
                'inline-flex shrink-0 items-center gap-0.5 rounded border px-1.5 py-0 text-[10px] font-medium leading-4',
                kindMeta.cls
              )}
            >
              <span className="font-mono font-semibold">{kindMeta.symbol}</span>
              <span>{kindMeta.label}</span>
            </span>
            {entry.kind === 'added' && entry.toColumn && (
              <span className="inline-flex items-center gap-1 text-[11px] text-muted-foreground">
                <StatusIcon column={entry.toColumn} />
                <span>{BOARD_COLUMN_TEXT[entry.toColumn]}</span>
              </span>
            )}
            {entry.kind === 'removed' && entry.fromColumn && (
              <span className="inline-flex items-center gap-1 text-[11px] text-muted-foreground">
                <StatusIcon column={entry.fromColumn} />
                <span>原「{BOARD_COLUMN_TEXT[entry.fromColumn]}」</span>
              </span>
            )}
          </div>
          <div className="text-[13px] font-semibold leading-snug text-foreground break-words">
            {entry.title}
          </div>
        </div>

        {isClickable && (
          <ChevronRight
            aria-hidden="true"
            className="mt-0.5 size-4 shrink-0 text-muted-foreground/40 transition-all group-hover:translate-x-0.5 group-hover:text-foreground/75"
          />
        )}
      </div>

      {entry.kind === 'moved' && entry.fromColumn && entry.toColumn && (
        <div className="flex items-center gap-2 rounded-md bg-muted/40 px-2.5 py-1.5 text-[11.5px]">
          <span className="inline-flex items-center gap-1 text-muted-foreground">
            <StatusIcon column={entry.fromColumn} />
            <span>{BOARD_COLUMN_TEXT[entry.fromColumn]}</span>
          </span>
          <ArrowRight className="size-3 shrink-0 text-muted-foreground/70" />
          <span className="inline-flex items-center gap-1 font-medium text-foreground">
            <StatusIcon column={entry.toColumn} />
            <span>{BOARD_COLUMN_TEXT[entry.toColumn]}</span>
          </span>
        </div>
      )}

      {entry.summaryLines.length > 0 && (
        <div
          className={cn(
            'space-y-1.5 rounded-md border px-2.5 py-2 text-[12px]',
            entry.kind === 'removed'
              ? 'border-rose-200/70 bg-rose-50/55 text-rose-950'
              : 'border-emerald-200/70 bg-emerald-50/55 text-emerald-950'
          )}
        >
          {entry.summaryLines.map((row, idx) => (
            <div key={idx} className="flex items-start gap-2 leading-relaxed">
              <span className="w-14 shrink-0 text-[11px] font-medium opacity-70">
                {row.label}
              </span>
              <span className="min-w-0 flex-1 break-words">{row.value}</span>
            </div>
          ))}
        </div>
      )}

      {entry.fieldChanges.length > 0 && (
        <div className="space-y-2 border-t border-border/60 pt-2">
          {entry.fieldChanges.map((fc, idx) => (
            <div key={idx} className="space-y-1">
              <div className="text-[11px] font-medium text-muted-foreground">
                {fc.fieldLabel}
              </div>
              {fc.before !== undefined && <DiffChangeRow tone="remove" text={fc.before} />}
              {fc.after !== undefined && <DiffChangeRow tone="add" text={fc.after} />}
            </div>
          ))}
        </div>
      )}
    </>
  );

  if (isClickable) {
    return (
      <button
        type="button"
        data-testid="ai-board-card-diff"
        data-board-diff-kind={entry.kind}
        data-board-item-id={entry.itemId}
        title={`点击查看「${entry.title}」详情`}
        onClick={() => onOpenBoardItem!(entry.itemId!)}
        className="group block w-full rounded-lg border border-border/85 bg-white p-3 space-y-2.5 text-left transition-colors hover:border-foreground/25 hover:bg-muted/20 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/40 cursor-pointer"
      >
        {cardBody}
      </button>
    );
  }

  return (
    <div
      data-testid="ai-board-card-diff"
      data-board-diff-kind={entry.kind}
      data-board-item-id={entry.itemId}
      className="rounded-lg border border-border/85 bg-white p-3 space-y-2.5"
    >
      {cardBody}
    </div>
  );
}

type DiffFilterKind = 'all' | 'added' | 'modified' | 'removed';

/**
 * Clean, sales-friendly diff viewer for AI edits to Markdown documents (AGENT.md, deliverables),
 * card-driven Kanban board diffs, and structured JSON files (project card/guardrails, people).
 */
export function AiDiffView({ diff, onOpenBoardItem, className }: AiDiffViewProps) {
  const [showRawJsonLines, setShowRawJsonLines] = React.useState(false);
  const [filterKind, setFilterKind] = React.useState<DiffFilterKind>('all');

  React.useEffect(() => {
    setFilterKind('all');
  }, [diff]);

  const hasBoardCards = diff.boardCardDiffs.length > 0;
  const hasStructured =
    !hasBoardCards && diff.fileKind === 'json' && diff.structuredEntries.length > 0;
  const counts = diff.changeCounts;

  const activeCategoryCount = counts
    ? Number(counts.added > 0) + Number(counts.modified > 0) + Number(counts.removed > 0)
    : 0;

  const visibleBoardCards = React.useMemo(() => {
    if (!hasBoardCards || filterKind === 'all') return diff.boardCardDiffs;
    return diff.boardCardDiffs.filter((entry) => {
      if (filterKind === 'added') return entry.kind === 'added';
      if (filterKind === 'removed') return entry.kind === 'removed';
      return entry.kind === 'moved' || entry.kind === 'updated';
    });
  }, [diff.boardCardDiffs, filterKind, hasBoardCards]);

  const visibleStructured = React.useMemo(() => {
    if (!hasStructured || filterKind === 'all') return diff.structuredEntries;
    return diff.structuredEntries.filter((entry) => {
      if (filterKind === 'added') return entry.kind === 'added';
      if (filterKind === 'removed') return entry.kind === 'removed';
      return entry.kind === 'changed';
    });
  }, [diff.structuredEntries, filterKind, hasStructured]);

  const modeLabel = hasBoardCards
    ? `本轮涉及 ${diff.boardCardDiffs.length} 张看板事项`
    : hasStructured
      ? `本轮共 ${diff.structuredEntries.length} 项变更`
      : diff.mode === 'write_new'
        ? '本轮新写入内容'
        : diff.mode === 'write_diff'
          ? '重写前后对比'
          : '本轮局部修改';

  return (
    <div data-testid="ai-diff-view" className={cn('space-y-3', className)}>
      <div
        data-testid="ai-diff-summary-bar"
        className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border/75 bg-muted/35 px-3 py-2 text-xs"
      >
        <span className="inline-flex items-center gap-1.5 font-medium text-foreground/85">
          <FileDiff className="size-3.5 text-muted-foreground" />
          <span>{modeLabel}</span>
        </span>
        {counts && (hasBoardCards || hasStructured) ? (
          <div className="flex flex-wrap items-center gap-1.5 text-[11px] font-medium tabular-nums">
            {activeCategoryCount > 1 && (
              <button
                type="button"
                data-testid="ai-diff-filter-all"
                onClick={() => setFilterKind('all')}
                className={cn(
                  'rounded px-1.5 py-0.5 transition-colors cursor-pointer',
                  filterKind === 'all'
                    ? 'bg-primary text-primary-foreground'
                    : 'bg-white/80 text-muted-foreground hover:text-foreground'
                )}
              >
                全部
              </button>
            )}
            {counts.added > 0 && (
              <button
                type="button"
                data-testid="ai-diff-filter-added"
                onClick={() =>
                  setFilterKind((prev) => (prev === 'added' ? 'all' : 'added'))
                }
                className={cn(
                  'rounded border px-1.5 py-0.5 transition-colors cursor-pointer',
                  filterKind === 'added'
                    ? 'border-emerald-500 bg-emerald-600 text-white'
                    : 'border-emerald-200/80 bg-emerald-50 text-emerald-700 hover:bg-emerald-100/80'
                )}
              >
                +{counts.added} 新增
              </button>
            )}
            {counts.modified > 0 && (
              <button
                type="button"
                data-testid="ai-diff-filter-modified"
                onClick={() =>
                  setFilterKind((prev) => (prev === 'modified' ? 'all' : 'modified'))
                }
                className={cn(
                  'rounded border px-1.5 py-0.5 transition-colors cursor-pointer',
                  filterKind === 'modified'
                    ? 'border-amber-500 bg-amber-600 text-white'
                    : 'border-amber-200/80 bg-amber-50 text-amber-700 hover:bg-amber-100/80'
                )}
              >
                ~{counts.modified} 修改
              </button>
            )}
            {counts.removed > 0 && (
              <button
                type="button"
                data-testid="ai-diff-filter-removed"
                onClick={() =>
                  setFilterKind((prev) => (prev === 'removed' ? 'all' : 'removed'))
                }
                className={cn(
                  'rounded border px-1.5 py-0.5 transition-colors cursor-pointer',
                  filterKind === 'removed'
                    ? 'border-rose-500 bg-rose-600 text-white'
                    : 'border-rose-200/80 bg-rose-50 text-rose-700 hover:bg-rose-100/80'
                )}
              >
                -{counts.removed} 删除
              </button>
            )}
          </div>
        ) : (
          <div className="flex items-center gap-2 text-[11px] font-medium tabular-nums">
            {diff.addedLines > 0 && (
              <span className="rounded bg-emerald-50 px-1.5 py-0.5 text-emerald-700">
                +{diff.addedLines} 行
              </span>
            )}
            {diff.removedLines > 0 && (
              <span className="rounded bg-rose-50 px-1.5 py-0.5 text-rose-700">
                -{diff.removedLines} 行
              </span>
            )}
          </div>
        )}
      </div>

      {hasBoardCards ? (
        <div className="space-y-2.5">
          {visibleBoardCards.map((entry, idx) => (
            <BoardCardDiffItem
              key={entry.itemId ?? `${entry.title}-${idx}`}
              entry={entry}
              onOpenBoardItem={onOpenBoardItem}
            />
          ))}

          <div className="pt-1">
            <button
              type="button"
              onClick={() => setShowRawJsonLines((v) => !v)}
              className="inline-flex items-center gap-1 text-[11px] text-muted-foreground hover:text-foreground cursor-pointer"
            >
              <ChevronRight
                className={cn(
                  'size-3 transition-transform',
                  showRawJsonLines && 'rotate-90'
                )}
              />
              <span>{showRawJsonLines ? '收起原始改动行' : '查看原始改动行'}</span>
            </button>
            {showRawJsonLines && (
              <div className="mt-2 space-y-2.5">
                {diff.hunks.map((hunk, idx) => (
                  <LineDiffHunkCard
                    key={idx}
                    hunk={hunk}
                    index={idx}
                    total={diff.hunks.length}
                  />
                ))}
              </div>
            )}
          </div>
        </div>
      ) : hasStructured ? (
        <div className="space-y-2">
          {visibleStructured.map((entry, idx) => (
            <div
              key={idx}
              data-testid="ai-structured-diff-item"
              className="rounded-lg border border-border/80 bg-white p-3 space-y-1.5 text-xs"
            >
              <div className="flex items-center justify-between gap-2">
                <span className="font-medium text-foreground/85">{entry.fieldLabel}</span>
                <span
                  className={cn(
                    'inline-flex items-center gap-0.5 rounded border px-1.5 py-0 text-[10px] font-medium leading-4',
                    entry.kind === 'added'
                      ? 'border-emerald-200/80 bg-emerald-50 text-emerald-700'
                      : entry.kind === 'removed'
                        ? 'border-rose-200/80 bg-rose-50 text-rose-700'
                        : 'border-amber-200/80 bg-amber-50 text-amber-700'
                  )}
                >
                  <span className="font-mono font-semibold">
                    {entry.kind === 'added' ? '+' : entry.kind === 'removed' ? '-' : '~'}
                  </span>
                  <span>
                    {entry.kind === 'added'
                      ? '新增'
                      : entry.kind === 'removed'
                        ? '删除'
                        : '修改'}
                  </span>
                </span>
              </div>

              {entry.before !== undefined && <DiffChangeRow tone="remove" text={entry.before} />}
              {entry.after !== undefined && <DiffChangeRow tone="add" text={entry.after} />}
            </div>
          ))}

          <div className="pt-1">
            <button
              type="button"
              onClick={() => setShowRawJsonLines((v) => !v)}
              className="inline-flex items-center gap-1 text-[11px] text-muted-foreground hover:text-foreground cursor-pointer"
            >
              <ChevronRight
                className={cn(
                  'size-3 transition-transform',
                  showRawJsonLines && 'rotate-90'
                )}
              />
              <span>{showRawJsonLines ? '收起原始改动行' : '查看原始改动行'}</span>
            </button>
            {showRawJsonLines && (
              <div className="mt-2 space-y-2.5">
                {diff.hunks.map((hunk, idx) => (
                  <LineDiffHunkCard
                    key={idx}
                    hunk={hunk}
                    index={idx}
                    total={diff.hunks.length}
                  />
                ))}
              </div>
            )}
          </div>
        </div>
      ) : (
        <div className="space-y-2.5">
          {diff.hunks.map((hunk, idx) => (
            <LineDiffHunkCard
              key={idx}
              hunk={hunk}
              index={idx}
              total={diff.hunks.length}
            />
          ))}
        </div>
      )}
    </div>
  );
}
