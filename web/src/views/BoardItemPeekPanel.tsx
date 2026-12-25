import { FileCheck2, Quote } from 'lucide-react';
import { Badge, Banner, StatusIcon } from '../components/ui';
import { pathBasename } from '../lib/utils';
import { useWorkbench } from '../store/WorkbenchContext';

export interface BoardItemPeekPanelProps {
  itemId: string;
}

/** Board item Side Peek slot (enriched with full inline editing by M5-2). */
export function BoardItemPeekPanel({ itemId }: BoardItemPeekPanelProps) {
  const { projectDetail, openSidePeek } = useWorkbench();
  const item = projectDetail?.board.items.find((entry) => entry.id === itemId);

  if (!item) {
    return (
      <div className="p-4">
        <Banner tone="warning" title="未找到该看板事项" description={`事项 ID: ${itemId}`} />
      </div>
    );
  }

  const person = projectDetail?.people.people.find((p) => p.id === item.target_person_id);

  return (
    <div className="space-y-4 p-4" data-testid="board-item-peek-panel">
      <div className="space-y-2">
        <div className="flex items-center gap-2">
          <StatusIcon column={item.column} />
          <h3 className="text-sm font-semibold text-foreground">{item.title}</h3>
        </div>
        <div className="flex flex-wrap gap-1.5">
          {person && <Badge variant="outline">{person.name}</Badge>}
          {item.deadline && <Badge variant="warning">DDL {item.deadline}</Badge>}
          {item.resolved_by_user && <Badge variant="success">人工锁定</Badge>}
        </div>
        <p className="text-xs leading-relaxed text-muted-foreground whitespace-pre-wrap">
          {item.description}
        </p>
      </div>

      {item.deliverable_path && (
        <div className="space-y-1.5">
          <div className="text-[11px] font-semibold text-muted-foreground">关联交付草稿</div>
          <button
            type="button"
            onClick={() =>
              openSidePeek({ kind: 'deliverable', path: item.deliverable_path! })
            }
            className="inline-flex items-center gap-1.5 rounded-md border border-border bg-muted/50 px-2.5 py-1.5 text-xs text-brand hover:bg-accent cursor-pointer"
          >
            <FileCheck2 className="size-3.5" />
            <span className="font-mono">{pathBasename(item.deliverable_path)}</span>
          </button>
        </div>
      )}

      {item.raised_evidence && item.raised_evidence.length > 0 && (
        <div className="space-y-1.5">
          <div className="text-[11px] font-semibold text-muted-foreground">原文证据</div>
          <div className="space-y-1.5">
            {item.raised_evidence.map((ev, idx) => (
              <button
                key={`${ev.source_path}-${idx}`}
                type="button"
                onClick={() =>
                  openSidePeek({
                    kind: 'evidence',
                    sourcePath: ev.source_path,
                    quote: ev.quote,
                  })
                }
                className="flex w-full items-start gap-2 rounded-md border border-amber-200 bg-amber-50/70 p-2 text-left text-xs text-amber-950 hover:bg-amber-100/70 cursor-pointer"
              >
                <Quote className="mt-0.5 size-3.5 shrink-0 text-amber-600" />
                <span className="line-clamp-3">{ev.quote}</span>
              </button>
            ))}
          </div>
        </div>
      )}
    </div>
  );
}
