import { FileCheck2, Quote } from 'lucide-react';
import type { BoardColumn, BoardItem } from '../api/types';
import { Badge, Card, CardContent, FirewallShieldBadge, StatusIcon } from '../components/ui';
import { pathBasename } from '../lib/utils';
import { useWorkbench } from '../store/WorkbenchContext';

const COLUMNS: { key: BoardColumn; label: string }[] = [
  { key: 'blocked', label: '待核实卡点' },
  { key: 'todo', label: '待推进' },
  { key: 'resolved', label: '已消解' },
];

/**
 * BoardView slot (implemented in full by M5-2 inside `web/src/views/`).
 * Shell integration test contract: keep evidence triggers accessible with `data-testid="evidence-quote-trigger"` (or text containing `查看原话`).
 */
export function BoardView() {
  const { projectDetail, openSidePeek } = useWorkbench();
  if (!projectDetail) return null;

  const peopleById = new Map(projectDetail.people.people.map((p) => [p.id, p]));
  const itemsByCol: Record<BoardColumn, BoardItem[]> = {
    blocked: [],
    todo: [],
    resolved: [],
  };
  for (const item of projectDetail.board.items) {
    itemsByCol[item.column]?.push(item);
  }

  return (
    <div data-testid="board-view" className="grid h-full grid-cols-1 gap-3 p-4 lg:grid-cols-3">
      {COLUMNS.map((col) => {
        const items = itemsByCol[col.key];
        return (
          <section
            key={col.key}
            className="flex min-w-0 flex-col rounded-lg border border-border bg-muted/40"
          >
            <header className="flex items-center justify-between border-b border-border/80 px-3 py-2">
              <div className="flex items-center gap-2">
                <StatusIcon column={col.key} />
                <span className="text-xs font-semibold text-foreground">{col.label}</span>
              </div>
              <Badge variant="muted" className="tabular-nums">
                {items.length}
              </Badge>
            </header>

            <div className="flex-1 space-y-2 overflow-auto p-2.5 workbench-scroll">
              {items.length === 0 ? (
                <div className="rounded-md border border-dashed border-border/80 py-6 text-center text-[11px] text-muted-foreground">
                  暂无事项
                </div>
              ) : (
                items.map((item) => {
                  const targetPerson = item.target_person_id
                    ? peopleById.get(item.target_person_id)
                    : undefined;
                  const audit = item.deliverable_path
                    ? projectDetail.audits.records[item.deliverable_path]
                    : undefined;
                  const firstEvidence =
                    item.raised_evidence?.[0] ?? item.resolved_evidence?.[0];

                  return (
                    <Card
                      key={item.id}
                      className="transition-colors hover:border-slate-300"
                    >
                      <CardContent className="space-y-2 p-3">
                        <button
                          type="button"
                          onClick={() =>
                            openSidePeek({ kind: 'board_item', itemId: item.id })
                          }
                          className="block w-full text-left text-xs font-medium text-foreground hover:text-brand cursor-pointer"
                        >
                          {item.title}
                        </button>
                        <p className="line-clamp-2 text-[11px] text-muted-foreground leading-relaxed">
                          {item.description}
                        </p>

                        <div className="flex flex-wrap items-center gap-1.5 pt-0.5">
                          {targetPerson && (
                            <Badge variant="outline">{targetPerson.name}</Badge>
                          )}
                          {item.deadline && (
                            <Badge variant="warning" className="tabular-nums">
                              DDL {item.deadline}
                            </Badge>
                          )}
                          {item.resolved_by_user && (
                            <Badge variant="success">人工锁定</Badge>
                          )}
                          {item.deliverable_path && (
                            <button
                              type="button"
                              onClick={() =>
                                openSidePeek({
                                  kind: 'deliverable',
                                  path: item.deliverable_path!,
                                })
                              }
                              className="inline-flex items-center gap-1 rounded-md border border-border bg-muted/60 px-1.5 py-0.5 text-[11px] text-foreground hover:border-brand hover:text-brand cursor-pointer"
                            >
                              <FileCheck2 className="size-3" />
                              <span className="max-w-28 truncate">
                                {pathBasename(item.deliverable_path)}
                              </span>
                              <FirewallShieldBadge audit={audit} compact className="border-0 bg-transparent px-0 py-0" />
                            </button>
                          )}
                          {firstEvidence && (
                            <button
                              type="button"
                              data-testid="evidence-quote-trigger"
                              onClick={() =>
                                openSidePeek({
                                  kind: 'evidence',
                                  sourcePath: firstEvidence.source_path,
                                  quote: firstEvidence.quote,
                                })
                              }
                              className="inline-flex items-center gap-1 rounded-md border border-amber-200 bg-amber-50 px-1.5 py-0.5 text-[11px] text-amber-800 hover:bg-amber-100 cursor-pointer"
                            >
                              <Quote className="size-3" />
                              <span>查看原话</span>
                            </button>
                          )}
                        </div>
                      </CardContent>
                    </Card>
                  );
                })
              )}
            </div>
          </section>
        );
      })}
    </div>
  );
}
