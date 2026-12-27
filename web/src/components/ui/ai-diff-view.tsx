import * as React from 'react';
import { ChevronRight, FileDiff } from 'lucide-react';
import {
  computeInlineHighlight,
  type AiFileDiff,
  type DiffHunk,
  type DiffLine,
  type InlineHighlightSegment,
} from '../../lib/aiDiff';
import { cn } from '../../lib/utils';

export interface AiDiffViewProps {
  diff: AiFileDiff;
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
          tone === 'remove' ? 'bg-rose-200/85' : 'bg-emerald-200/85'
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
    // Highlight inline character edits when a single removed line is immediately followed by a single added line.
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
                className="flex gap-2 bg-rose-50/75 px-3 py-0.5 text-rose-950"
              >
                <span
                  aria-hidden="true"
                  className="w-3 shrink-0 select-none font-mono text-rose-500"
                >
                  -
                </span>
                <span className="min-w-0 flex-1 whitespace-pre-wrap break-words line-through decoration-rose-400/70">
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
                className="flex gap-2 bg-emerald-50/75 px-3 py-0.5 text-emerald-950"
              >
                <span
                  aria-hidden="true"
                  className="w-3 shrink-0 select-none font-mono text-emerald-600"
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
              className="flex gap-2 bg-white px-3 py-0.5 text-muted-foreground"
            >
              <span aria-hidden="true" className="w-3 shrink-0 select-none font-mono opacity-40">
                {' '}
              </span>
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

/**
 * Clean, sales-friendly diff viewer for AI edits to Markdown documents (AGENT.md, deliverables)
 * and structured JSON files (project card/guardrails, people, board).
 */
export function AiDiffView({ diff, className }: AiDiffViewProps) {
  const [showRawJsonLines, setShowRawJsonLines] = React.useState(false);

  const modeLabel =
    diff.mode === 'write_new'
      ? '本轮新写入内容'
      : diff.mode === 'write_diff'
        ? '重写前后对比'
        : '本轮局部修改';

  const hasStructured =
    diff.fileKind === 'json' && diff.structuredEntries.length > 0;

  return (
    <div data-testid="ai-diff-view" className={cn('space-y-3', className)}>
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border/75 bg-muted/35 px-3 py-2 text-xs">
        <span className="inline-flex items-center gap-1.5 font-medium text-foreground/85">
          <FileDiff className="size-3.5 text-muted-foreground" />
          <span>{modeLabel}</span>
        </span>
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
      </div>

      {hasStructured ? (
        <div className="space-y-2">
          {diff.structuredEntries.map((entry, idx) => (
            <div
              key={idx}
              data-testid="ai-structured-diff-item"
              className="rounded-lg border border-border/80 bg-white p-3 space-y-1.5 text-xs"
            >
              <div className="flex items-center justify-between gap-2">
                <span className="font-medium text-foreground/85">{entry.fieldLabel}</span>
                <span
                  className={cn(
                    'rounded px-1.5 py-0 text-[10px] font-medium',
                    entry.kind === 'added'
                      ? 'bg-emerald-50 text-emerald-700'
                      : entry.kind === 'removed'
                        ? 'bg-rose-50 text-rose-700'
                        : 'bg-muted text-muted-foreground'
                  )}
                >
                  {entry.kind === 'added'
                    ? '新增'
                    : entry.kind === 'removed'
                      ? '移除'
                      : '已调整'}
                </span>
              </div>

              {entry.before !== undefined && (
                <div className="rounded bg-rose-50/75 px-2.5 py-1.5 text-[12px] leading-relaxed text-rose-900 line-through decoration-rose-400/70 break-words">
                  {entry.before}
                </div>
              )}
              {entry.after !== undefined && (
                <div className="rounded bg-emerald-50/80 px-2.5 py-1.5 text-[12px] leading-relaxed text-emerald-950 break-words">
                  {entry.after}
                </div>
              )}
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
