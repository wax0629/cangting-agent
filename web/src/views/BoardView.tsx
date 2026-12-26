import * as React from 'react';
import {
  ArrowRight,
  ArrowRightLeft,
  CalendarClock,
  Check,
  CheckCircle2,
  ExternalLink,
  Loader2,
  Lock,
  Plus,
  Quote,
  RotateCcw,
  User,
} from 'lucide-react';
import type { BoardColumn, BoardItem } from '../api/types';
import {
  Badge,
  Banner,
  Button,
  Card,
  CardContent,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  FirewallShieldBadge,
  Input,
  StatusIcon,
  Textarea,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '../components/ui';
import { cn, pathBasename } from '../lib/utils';
import { formatErrorMessage, useWorkbench } from '../store/WorkbenchContext';
import { BOARD_COLUMN_META, auditNotes, boardEvidenceTarget, createUniqueId } from './viewShared';

const COLUMNS: BoardColumn[] = ['blocked', 'todo', 'resolved'];

function extractOptionalTime(remainder: string): string {
  const timeMatch = remainder.match(
    /^(?:\s*(?:T|\s|上午|下午|中午|晚上)?\s*)(\d{1,2}):(\d{2})(?::(\d{2}))?/
  );
  if (timeMatch) {
    const hh = Number(timeMatch[1]);
    const mm = Number(timeMatch[2]);
    const ss = Number(timeMatch[3] ?? '0');
    if (hh >= 0 && hh <= 23 && mm >= 0 && mm <= 59 && ss >= 0 && ss <= 59) {
      return `0-${String(hh).padStart(2, '0')}:${String(mm).padStart(2, '0')}:${String(ss).padStart(2, '0')}`;
    }
  }
  return '1-99:99:99';
}

function extractDeadlineSortKey(deadline?: string): string | null {
  if (!deadline) return null;
  const trimmed = deadline.trim();
  if (!trimmed) return null;

  const isoMatch = trimmed.match(/(\d{4})[-/](\d{1,2})[-/](\d{1,2})/);
  if (isoMatch && isoMatch.index !== undefined) {
    const [full, y, m, d] = isoMatch;
    const remainder = trimmed.slice(isoMatch.index + full.length);
    return `0-${y}-${m.padStart(2, '0')}-${d.padStart(2, '0')}-${extractOptionalTime(remainder)}`;
  }

  const zhFullMatch = trimmed.match(/(\d{4})\s*年\s*(\d{1,2})\s*月\s*(\d{1,2})\s*日/);
  if (zhFullMatch && zhFullMatch.index !== undefined) {
    const [full, y, m, d] = zhFullMatch;
    const remainder = trimmed.slice(zhFullMatch.index + full.length);
    return `0-${y}-${m.padStart(2, '0')}-${d.padStart(2, '0')}-${extractOptionalTime(remainder)}`;
  }

  const mdMatch = trimmed.match(/(\d{1,2})[-/](\d{1,2})/);
  if (mdMatch && mdMatch.index !== undefined) {
    const [full, m, d] = mdMatch;
    const remainder = trimmed.slice(mdMatch.index + full.length);
    return `1-${m.padStart(2, '0')}-${d.padStart(2, '0')}-${extractOptionalTime(remainder)}`;
  }

  const zhMdMatch = trimmed.match(/(\d{1,2})\s*月\s*(\d{1,2})\s*日/);
  if (zhMdMatch && zhMdMatch.index !== undefined) {
    const [full, m, d] = zhMdMatch;
    const remainder = trimmed.slice(zhMdMatch.index + full.length);
    return `1-${m.padStart(2, '0')}-${d.padStart(2, '0')}-${extractOptionalTime(remainder)}`;
  }

  return `2-${trimmed}`;
}

function sortTodoByDeadline(items: BoardItem[]): BoardItem[] {
  return items
    .map((item, idx) => ({ item, idx, key: extractDeadlineSortKey(item.deadline) }))
    .sort((a, b) => {
      if (a.key && b.key) {
        const cmp = a.key.localeCompare(b.key);
        return cmp !== 0 ? cmp : a.idx - b.idx;
      }
      if (a.key) return -1;
      if (b.key) return 1;
      return a.idx - b.idx;
    })
    .map((entry) => entry.item);
}

interface NewBoardItemDraft {
  title: string;
  description: string;
  column: BoardColumn;
  targetPersonId: string;
  deadline: string;
  deliverablePath: string;
  isCrossProject: boolean;
  crossTargetProjectId: string;
  crossReason: string;
}

function emptyItemDraft(column: BoardColumn = 'todo'): NewBoardItemDraft {
  return {
    title: '',
    description: '',
    column,
    targetPersonId: '',
    deadline: '',
    deliverablePath: '',
    isCrossProject: false,
    crossTargetProjectId: '',
    crossReason: '',
  };
}

/**
 * Three-column Kanban progression board (`blocked` / `todo` / `resolved`) with DDL sorting,
 * cross-project transfer, user resolution locking, evidence triggers, and deliverable badges.
 */
export function BoardView() {
  const {
    projects,
    projectDetail,
    selectProject,
    openSidePeek,
    mutateBoard,
    transferBoardItem,
    pushToast,
  } = useWorkbench();

  const [personFilter, setPersonFilter] = React.useState<string>('all');
  const [busyItemIds, setBusyItemIds] = React.useState<Set<string>>(() => new Set());
  const [transferringItemIds, setTransferringItemIds] = React.useState<Set<string>>(
    () => new Set()
  );
  const [boardError, setBoardError] = React.useState<string | null>(null);

  const [addModalOpen, setAddModalOpen] = React.useState(false);
  const [newDraft, setNewDraft] = React.useState<NewBoardItemDraft>(() => emptyItemDraft('todo'));
  const [creating, setCreating] = React.useState(false);
  const [createError, setCreateError] = React.useState<string | null>(null);

  const projectId = projectDetail?.project.id ?? null;
  const boardItems = projectDetail?.board.items;
  React.useEffect(() => {
    setPersonFilter('all');
    setBoardError(null);
  }, [projectId]);

  React.useEffect(() => {
    if (
      personFilter !== 'all' &&
      boardItems &&
      !boardItems.some((item) => item.target_person_id === personFilter)
    ) {
      setPersonFilter('all');
    }
  }, [boardItems, personFilter]);

  if (!projectDetail) return null;

  const peopleById = new Map(projectDetail.people.people.map((p) => [p.id, p]));
  const projectsById = new Map(projects.map((p) => [p.id, p]));
  const otherProjects = projects.filter((p) => p.id !== projectDetail.project.id);

  const effectivePersonFilter =
    personFilter !== 'all' &&
    projectDetail.board.items.some((item) => item.target_person_id === personFilter)
      ? personFilter
      : 'all';

  const filteredItems =
    effectivePersonFilter === 'all'
      ? projectDetail.board.items
      : projectDetail.board.items.filter((item) => item.target_person_id === effectivePersonFilter);

  const itemsByCol: Record<BoardColumn, BoardItem[]> = {
    blocked: [],
    todo: [],
    resolved: [],
  };
  for (const item of filteredItems) {
    itemsByCol[item.column]?.push(item);
  }
  itemsByCol.todo = sortTodoByDeadline(itemsByCol.todo);

  const openAddDialog = (column: BoardColumn = 'todo') => {
    setNewDraft(emptyItemDraft(column));
    setCreateError(null);
    setAddModalOpen(true);
  };

  const handleQuickMove = async (item: BoardItem, nextColumn: BoardColumn) => {
    const targetProjectId = projectDetail.project.id;
    setBusyItemIds((prev) => new Set(prev).add(item.id));
    setBoardError(null);
    try {
      await mutateBoard(
        (latestItems) =>
          latestItems.map((entry) =>
            entry.id === item.id
              ? {
                  ...entry,
                  column: nextColumn,
                  resolved_by_user: nextColumn === 'resolved' ? true : false,
                }
              : entry
          ),
        { projectId: targetProjectId }
      );
      pushToast({
        tone: 'success',
        title:
          nextColumn === 'resolved'
            ? '已标记解决并人工锁定'
            : `已移至「${BOARD_COLUMN_META[nextColumn].label}」`,
        description: item.title,
      });
    } catch (err) {
      setBoardError(formatErrorMessage(err));
    } finally {
      setBusyItemIds((prev) => {
        const next = new Set(prev);
        next.delete(item.id);
        return next;
      });
    }
  };

  const handleTransfer = async (item: BoardItem) => {
    if (!item.cross_project) return;
    const targetProjectId = projectDetail.project.id;
    const targetId = item.cross_project.target_project_id;
    setTransferringItemIds((prev) => new Set(prev).add(item.id));
    setBoardError(null);
    try {
      const res = await transferBoardItem(item.id, targetId, { projectId: targetProjectId });
      const targetName = projectsById.get(targetId)?.name;
      pushToast({
        tone: 'success',
        title: res.already_applied
          ? `事项此前已转入 ${targetId}`
          : `已一键转入项目 ${targetId}`,
        description: targetName ? `${targetName} · ${item.title}` : item.title,
      });
    } catch (err) {
      const message = formatErrorMessage(err);
      setBoardError(message);
      pushToast({ tone: 'error', title: '跨项目转移失败', description: message });
    } finally {
      setTransferringItemIds((prev) => {
        const next = new Set(prev);
        next.delete(item.id);
        return next;
      });
    }
  };

  const handleCreateItem = async (e: React.FormEvent) => {
    e.preventDefault();
    const title = newDraft.title.trim();
    const description = newDraft.description.trim();
    if (!title) {
      setCreateError('请填写事项标题');
      return;
    }
    if (!description) {
      setCreateError('请填写事项说明');
      return;
    }
    if (newDraft.isCrossProject) {
      if (!newDraft.crossTargetProjectId) {
        setCreateError('请选择跨项目归属的目标项目');
        return;
      }
      if (!newDraft.crossReason.trim()) {
        setCreateError('请填写跨项目归属原因');
        return;
      }
    }

    const targetProjectId = projectDetail.project.id;
    const draftSnapshot = { ...newDraft };

    setCreating(true);
    setCreateError(null);
    try {
      await mutateBoard(
        (latestItems) => {
          const id = createUniqueId(
            'bi-manual',
            latestItems.map((it) => it.id)
          );
          const created: BoardItem = {
            id,
            title,
            description,
            column: draftSnapshot.column,
            target_person_id: draftSnapshot.targetPersonId || undefined,
            deadline: draftSnapshot.deadline.trim() || undefined,
            deliverable_path: draftSnapshot.deliverablePath || undefined,
            cross_project: draftSnapshot.isCrossProject
              ? {
                  target_project_id: draftSnapshot.crossTargetProjectId,
                  reason: draftSnapshot.crossReason.trim(),
                  transferred: false,
                }
              : undefined,
            resolved_by_user: draftSnapshot.column === 'resolved' ? true : undefined,
          };
          return [...latestItems, created];
        },
        { projectId: targetProjectId }
      );
      setAddModalOpen(false);
      pushToast({
        tone: 'success',
        title: '已新增看板事项',
        description: title,
      });
    } catch (err) {
      setCreateError(formatErrorMessage(err));
    } finally {
      setCreating(false);
    }
  };

  return (
    <div data-testid="board-view" className="flex h-full min-h-0 flex-col bg-white">
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-border/70 px-4 py-2">
        <div className="flex flex-wrap items-center gap-1">
          <span className="text-[11px] text-muted-foreground mr-1">
            筛选
          </span>
          <button
            type="button"
            onClick={() => setPersonFilter('all')}
            className={cn(
              'rounded-md px-2 py-0.5 text-[11px] font-medium transition-colors cursor-pointer',
              effectivePersonFilter === 'all'
                ? 'bg-primary text-primary-foreground'
                : 'text-muted-foreground hover:bg-accent hover:text-foreground'
            )}
          >
            全部 ({projectDetail.board.items.length})
          </button>
          {projectDetail.people.people.map((person) => {
            const count = projectDetail.board.items.filter(
              (item) => item.target_person_id === person.id
            ).length;
            if (count === 0) return null;
            return (
              <button
                key={person.id}
                type="button"
                onClick={() => setPersonFilter(person.id)}
                className={cn(
                  'rounded-md px-2 py-0.5 text-[11px] font-medium transition-colors cursor-pointer',
                  effectivePersonFilter === person.id
                    ? 'bg-primary text-primary-foreground'
                    : 'text-muted-foreground hover:bg-accent hover:text-foreground'
                )}
              >
                {person.name} ({count})
              </button>
            );
          })}
        </div>

        <Button
          variant="outline"
          size="xs"
          data-testid="add-board-item-btn"
          onClick={() => openAddDialog('todo')}
        >
          <Plus className="size-3.5" />
          新增事项
        </Button>
      </div>

      {boardError && (
        <div className="px-4 pt-3">
          <Banner tone="error" title="看板操作失败" description={boardError} />
        </div>
      )}

      <div className="grid min-h-0 flex-1 grid-cols-[repeat(3,minmax(12rem,1fr))] gap-2.5 overflow-x-auto p-3 workbench-scroll">
        {COLUMNS.map((colKey) => {
          const meta = BOARD_COLUMN_META[colKey];
          const items = itemsByCol[colKey];
          return (
            <section
              key={colKey}
              data-testid={`board-column-${colKey}`}
              className="flex min-h-0 min-w-0 flex-col rounded-lg bg-muted/45 overflow-hidden"
            >
              <header className="flex h-10 shrink-0 items-center justify-between gap-2 px-3">
                <Tooltip>
                  <TooltipTrigger asChild>
                    <div className="flex min-w-0 items-center gap-2 cursor-default">
                      <StatusIcon column={colKey} />
                      <span className="truncate text-xs font-medium text-foreground">
                        {meta.label}
                      </span>
                      <span className="text-xs text-muted-foreground tabular-nums">
                        {items.length}
                      </span>
                    </div>
                  </TooltipTrigger>
                  <TooltipContent side="bottom" className="max-w-60">
                    {meta.description}
                  </TooltipContent>
                </Tooltip>
                <Button
                  variant="ghost"
                  size="icon-xs"
                  title={`在「${meta.label}」下新增事项`}
                  aria-label={`在${meta.label}下新增事项`}
                  onClick={() => openAddDialog(colKey)}
                >
                  <Plus className="size-3.5 text-muted-foreground" />
                </Button>
              </header>

              <div className="flex-1 space-y-2 overflow-auto px-2 pb-2.5 workbench-scroll">
                {items.length === 0 ? (
                  <div className="rounded-md border border-dashed border-border/70 py-8 text-center text-[11px] text-muted-foreground">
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
                    const noteCount = auditNotes(audit).length;
                    const raisedCount = item.raised_evidence?.length ?? 0;
                    const resolvedCount = item.resolved_evidence?.length ?? 0;
                    const firstEvidence =
                      item.raised_evidence?.[0] ?? item.resolved_evidence?.[0];
                    const totalEvidence = raisedCount + resolvedCount;
                    const isBusy = busyItemIds.has(item.id);
                    const isTransferring = transferringItemIds.has(item.id);
                    const itemActionBusy = isBusy || isTransferring;
                    const crossTargetProject = item.cross_project
                      ? projectsById.get(item.cross_project.target_project_id)
                      : undefined;

                    return (
                      <Card
                        key={item.id}
                        data-testid={`board-card-${item.id}`}
                        onClick={(e) => {
                          const target = e.target as HTMLElement | null;
                          if (target?.closest('button, a, input, select, textarea')) return;
                          if (window.getSelection()?.toString()) return;
                          openSidePeek({ kind: 'board_item', itemId: item.id });
                        }}
                        className="group relative min-w-0 cursor-pointer overflow-hidden rounded-md border-border/60 bg-white shadow-2xs transition-all hover:border-foreground/25 hover:shadow-xs"
                      >
                        <div
                          onClick={(e) => e.stopPropagation()}
                          className="pointer-events-none absolute right-1.5 top-1.5 z-10 flex items-center gap-1 rounded-md border border-border/80 bg-white/95 p-0.5 shadow-sm backdrop-blur-xs opacity-0 transition-opacity group-hover:pointer-events-auto group-hover:opacity-100 group-focus-within:pointer-events-auto group-focus-within:opacity-100"
                        >
                          {item.column === 'blocked' && (
                            <button
                              type="button"
                              disabled={itemActionBusy}
                              title="移入待推进"
                              onClick={(e) => {
                                e.stopPropagation();
                                void handleQuickMove(item, 'todo');
                              }}
                              className="inline-flex items-center gap-0.5 rounded px-1.5 py-0.5 text-[10px] font-medium text-muted-foreground hover:bg-accent hover:text-foreground disabled:opacity-50 cursor-pointer"
                            >
                              <ArrowRight className="size-2.5" />
                              <span>待推进</span>
                            </button>
                          )}
                          {item.column !== 'resolved' ? (
                            <button
                              type="button"
                              data-testid={`resolve-item-${item.id}`}
                              disabled={itemActionBusy}
                              title="标记为已解决（自动挂人工锁定）"
                              onClick={(e) => {
                                e.stopPropagation();
                                void handleQuickMove(item, 'resolved');
                              }}
                              className="inline-flex items-center gap-0.5 rounded px-1.5 py-0.5 text-[10px] font-medium text-foreground/80 hover:bg-emerald-50 hover:text-emerald-700 disabled:opacity-50 cursor-pointer"
                            >
                              {isBusy ? (
                                <Loader2 className="size-2.5 animate-spin" />
                              ) : (
                                <Check className="size-2.5 text-emerald-600" />
                              )}
                              <span>已解决</span>
                            </button>
                          ) : (
                            <button
                              type="button"
                              data-testid={`reopen-item-${item.id}`}
                              disabled={itemActionBusy}
                              title="移回待推进（解除人工锁定）"
                              onClick={(e) => {
                                e.stopPropagation();
                                void handleQuickMove(item, 'todo');
                              }}
                              className="inline-flex items-center gap-0.5 rounded px-1.5 py-0.5 text-[10px] font-medium text-muted-foreground hover:bg-accent hover:text-foreground disabled:opacity-50 cursor-pointer"
                            >
                              {isBusy ? (
                                <Loader2 className="size-2.5 animate-spin" />
                              ) : (
                                <RotateCcw className="size-2.5" />
                              )}
                              <span>移回待推进</span>
                            </button>
                          )}
                        </div>

                        <CardContent className="min-w-0 space-y-2 p-2.5">
                          <div className="flex min-w-0 items-start gap-1.5">
                            <StatusIcon column={item.column} className="mt-0.5 shrink-0" />
                            <button
                              type="button"
                              onClick={(e) => {
                                e.stopPropagation();
                                openSidePeek({ kind: 'board_item', itemId: item.id });
                              }}
                              className="min-w-0 flex-1 text-left text-[12.5px] font-medium leading-snug text-foreground break-words focus:outline-none focus-visible:underline cursor-pointer"
                            >
                              {item.title}
                            </button>
                          </div>

                          {(targetPerson || item.resolved_by_user) && (
                            <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                              {targetPerson && (
                                <span
                                  title={targetPerson.name}
                                  className="inline-flex max-w-full min-w-0 items-center gap-1 rounded-md border border-border/70 bg-muted/50 px-1.5 py-0.5 text-[11px] text-foreground/80"
                                >
                                  <User className="size-3 shrink-0 text-muted-foreground" />
                                  <span className="min-w-0 wrap-anywhere">{targetPerson.name}</span>
                                </span>
                              )}
                              {item.resolved_by_user && (
                                <span
                                  data-testid={`user-locked-${item.id}`}
                                  title="人工锁定"
                                  className="inline-flex max-w-full min-w-0 items-center gap-1 rounded-md border border-border/70 bg-muted/50 px-1.5 py-0.5 text-[11px] text-muted-foreground"
                                >
                                  <Lock className="size-3 shrink-0 text-emerald-600" />
                                  <span className="truncate">人工锁定</span>
                                </span>
                              )}
                            </div>
                          )}

                          {item.deadline && (
                            <div className="flex min-w-0 max-w-full items-start gap-1 text-[11px] leading-relaxed text-muted-foreground tabular-nums">
                              <CalendarClock className="mt-0.5 size-3 shrink-0 text-amber-600/80" />
                              <span className="min-w-0 wrap-anywhere text-pretty">截止 {item.deadline}</span>
                            </div>
                          )}

                          {item.column === 'resolved' && item.resolution_note && (
                            <div className="rounded-md bg-muted/60 px-2.5 py-1.5 text-[11px] leading-relaxed text-muted-foreground">
                              <p className="wrap-anywhere">
                                <span className="font-medium text-foreground/80">解决说明：</span>
                                {item.resolution_note}
                              </p>
                            </div>
                          )}

                          <p
                            title={item.description}
                            className={cn(
                              'wrap-anywhere text-[11.5px] leading-relaxed text-muted-foreground',
                              item.column === 'resolved' && item.resolution_note ? 'line-clamp-1' : 'line-clamp-2'
                            )}
                          >
                            {item.description}
                          </p>

                          {item.cross_project && (
                            <div
                              data-testid={`cross-project-box-${item.id}`}
                              className="min-w-0 rounded-md border border-border/80 bg-muted/45 px-2.5 py-2 text-[11px] space-y-1.5 overflow-hidden"
                            >
                              <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
                                <span
                                  className="inline-flex min-w-0 items-center gap-1 font-medium text-foreground/90"
                                  title={`跨项目归属：${item.cross_project.target_project_id}${crossTargetProject ? ` · ${crossTargetProject.name}` : ''}`}
                                >
                                  <ArrowRightLeft className="size-3 shrink-0 text-muted-foreground" />
                                  <span className="wrap-anywhere">
                                    跨项目：{item.cross_project.target_project_id}
                                    {crossTargetProject ? ` · ${crossTargetProject.name}` : ''}
                                  </span>
                                </span>
                                {item.cross_project.transferred && (
                                  <Badge variant="success" className="shrink-0 px-1.5 py-0 text-[10px]">
                                    <CheckCircle2 className="size-2.5" />
                                    <span>已转入</span>
                                  </Badge>
                                )}
                              </div>
                              <p className="text-[11px] text-muted-foreground line-clamp-2 break-words">
                                {item.cross_project.reason}
                              </p>
                              <div className="flex items-center gap-1.5 pt-0.5">
                                {!item.cross_project.transferred ? (
                                  <Button
                                    variant="outline"
                                    size="xxs"
                                    data-testid={`transfer-item-${item.id}`}
                                    disabled={isTransferring}
                                    onClick={(e) => {
                                      e.stopPropagation();
                                      void handleTransfer(item);
                                    }}
                                  >
                                    {isTransferring ? (
                                      <Loader2 className="size-3 animate-spin" />
                                    ) : (
                                      <ArrowRightLeft className="size-3" />
                                    )}
                                    <span>
                                      转入 {item.cross_project.target_project_id}
                                    </span>
                                  </Button>
                                ) : (
                                  crossTargetProject && (
                                    <button
                                      type="button"
                                      onClick={(e) => {
                                        e.stopPropagation();
                                        selectProject(item.cross_project!.target_project_id);
                                      }}
                                      className="inline-flex max-w-full items-center gap-1 truncate text-[11px] font-medium text-foreground/80 hover:text-foreground hover:underline cursor-pointer"
                                    >
                                      <ExternalLink className="size-3 shrink-0" />
                                      <span className="truncate">
                                        前往 {item.cross_project.target_project_id} 查看
                                      </span>
                                    </button>
                                  )
                                )}
                              </div>
                            </div>
                          )}

                          {(firstEvidence || item.deliverable_path) && (
                            <div className="flex min-w-0 flex-wrap items-center gap-1">
                              {firstEvidence && (
                                <button
                                  type="button"
                                  data-testid="evidence-quote-trigger"
                                  title={`${pathBasename(firstEvidence.source_path)}：“${firstEvidence.quote}”`}
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    openSidePeek(boardEvidenceTarget(item, 0));
                                  }}
                                  aria-label={`查看原话 (${totalEvidence})`}
                                  className="inline-flex max-w-full min-w-0 items-center gap-0.5 rounded-md border border-border/70 bg-muted/50 px-1 py-0.5 text-[11px] text-muted-foreground transition-colors hover:border-foreground/30 hover:bg-accent hover:text-foreground cursor-pointer"
                                >
                                  <Quote className="size-3 shrink-0 text-amber-600/80" />
                                  <span>{totalEvidence > 1 ? `原话 ${totalEvidence}` : '查看原话'}</span>
                                </button>
                              )}
                              {item.deliverable_path && (
                                <button
                                  type="button"
                                  data-testid={`deliverable-pill-${item.id}`}
                                  title={pathBasename(item.deliverable_path)}
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    openSidePeek({
                                      kind: 'deliverable',
                                      path: item.deliverable_path!,
                                    });
                                  }}
                                  className="inline-flex max-w-full min-w-0 flex-wrap items-center gap-0.5 rounded-md border border-border/70 bg-muted/50 px-1 py-0.5 text-[11px] text-foreground/85 transition-colors hover:border-foreground/30 hover:bg-accent cursor-pointer"
                                >
                                  <span>打开草稿</span>
                                  <FirewallShieldBadge
                                    audit={audit}
                                    className="gap-0.5 border-0 bg-transparent px-0 py-0"
                                  />
                                  {noteCount > 0 && (
                                    <span className="text-amber-800">审校备注 {noteCount} 条</span>
                                  )}
                                </button>
                              )}
                            </div>
                          )}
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

      <Dialog open={addModalOpen} onOpenChange={setAddModalOpen}>
        <DialogContent className="max-w-lg">
          <DialogHeader>
            <DialogTitle>新增看板事项</DialogTitle>
            <DialogDescription>
              手动添加跟进卡点、待办动作或已解决记录，保存后立即同步至当前项目看板。
            </DialogDescription>
          </DialogHeader>

          {createError && <Banner tone="error" description={createError} />}

          <form onSubmit={(e) => void handleCreateItem(e)} className="space-y-3">
            <div className="space-y-1">
              <label htmlFor="new-board-title" className="text-xs font-medium text-foreground">
                事项标题 *
              </label>
              <Input
                id="new-board-title"
                value={newDraft.title}
                onChange={(e) => setNewDraft((d) => ({ ...d, title: e.target.value }))}
                placeholder="例如：向研发确认定制抓手交期"
                required
              />
            </div>

            <div className="space-y-1">
              <label htmlFor="new-board-desc" className="text-xs font-medium text-foreground">
                事项说明 *
              </label>
              <Textarea
                id="new-board-desc"
                value={newDraft.description}
                onChange={(e) => setNewDraft((d) => ({ ...d, description: e.target.value }))}
                rows={3}
                placeholder="补充具体背景、待确认问题或预期交付结果…"
                required
              />
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div className="space-y-1">
                <label htmlFor="new-board-col" className="text-xs font-medium text-foreground">
                  所在列
                </label>
                <select
                  id="new-board-col"
                  value={newDraft.column}
                  onChange={(e) =>
                    setNewDraft((d) => ({ ...d, column: e.target.value as BoardColumn }))
                  }
                  className="flex h-8.5 w-full rounded-md border border-input bg-surface px-2.5 text-xs text-foreground outline-none focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/30"
                >
                  {COLUMNS.map((col) => (
                    <option key={col} value={col}>
                      {BOARD_COLUMN_META[col].label}
                    </option>
                  ))}
                </select>
              </div>

              <div className="space-y-1">
                <label htmlFor="new-board-person" className="text-xs font-medium text-foreground">
                  关联人物（选填）
                </label>
                <select
                  id="new-board-person"
                  value={newDraft.targetPersonId}
                  onChange={(e) =>
                    setNewDraft((d) => ({ ...d, targetPersonId: e.target.value }))
                  }
                  className="flex h-8.5 w-full rounded-md border border-input bg-surface px-2.5 text-xs text-foreground outline-none focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/30"
                >
                  <option value="">不指定人物</option>
                  {projectDetail.people.people.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}（{p.org}）
                    </option>
                  ))}
                </select>
              </div>
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div className="space-y-1">
                <label htmlFor="new-board-ddl" className="text-xs font-medium text-foreground">
                  截止时间 DDL（选填）
                </label>
                <Input
                  id="new-board-ddl"
                  value={newDraft.deadline}
                  onChange={(e) => setNewDraft((d) => ({ ...d, deadline: e.target.value }))}
                  placeholder="例如：2026-12-25 12:00 前"
                />
              </div>

              <div className="space-y-1">
                <label htmlFor="new-board-deliv" className="text-xs font-medium text-foreground">
                  关联交付草稿（选填）
                </label>
                <select
                  id="new-board-deliv"
                  value={newDraft.deliverablePath}
                  onChange={(e) =>
                    setNewDraft((d) => ({ ...d, deliverablePath: e.target.value }))
                  }
                  className="flex h-8.5 w-full rounded-md border border-input bg-surface px-2.5 text-xs text-foreground outline-none focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/30"
                >
                  <option value="">无关联草稿</option>
                  {projectDetail.deliverables.map((entry) => (
                    <option key={entry.rel_path} value={entry.rel_path}>
                      {entry.rel_path}
                    </option>
                  ))}
                </select>
              </div>
            </div>

            {otherProjects.length > 0 && (
              <div className="space-y-2 rounded-md border border-border bg-muted/30 p-2.5">
                <label className="inline-flex items-center gap-2 text-xs font-medium text-foreground cursor-pointer select-none">
                  <input
                    type="checkbox"
                    checked={newDraft.isCrossProject}
                    onChange={(e) =>
                      setNewDraft((d) => ({
                        ...d,
                        isCrossProject: e.target.checked,
                        crossTargetProjectId:
                          e.target.checked && !d.crossTargetProjectId
                            ? otherProjects[0].id
                            : d.crossTargetProjectId,
                      }))
                    }
                    className="size-3.5 rounded accent-brand"
                  />
                  <span>标记为跨项目事项</span>
                </label>

                {newDraft.isCrossProject && (
                  <div className="grid grid-cols-1 gap-2 pt-1">
                    <select
                      aria-label="跨项目目标项目"
                      value={newDraft.crossTargetProjectId}
                      onChange={(e) =>
                        setNewDraft((d) => ({ ...d, crossTargetProjectId: e.target.value }))
                      }
                      className="flex h-8 w-full rounded-md border border-input bg-surface px-2.5 text-xs text-foreground outline-none"
                    >
                      {otherProjects.map((p) => (
                        <option key={p.id} value={p.id}>
                          {p.id} · {p.name}
                        </option>
                      ))}
                    </select>
                    <Input
                      value={newDraft.crossReason}
                      onChange={(e) =>
                        setNewDraft((d) => ({ ...d, crossReason: e.target.value }))
                      }
                      placeholder="填写跨项目归属原因（必填）"
                    />
                  </div>
                )}
              </div>
            )}

            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={() => setAddModalOpen(false)}
                disabled={creating}
              >
                取消
              </Button>
              <Button type="submit" variant="brand" disabled={creating}>
                {creating && <Loader2 className="size-3.5 animate-spin" />}
                创建事项
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  );
}
