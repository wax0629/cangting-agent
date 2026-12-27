import * as React from 'react';
import {
  ArrowRight,
  ArrowRightLeft,
  CalendarClock,
  Check,
  CheckCircle2,
  ExternalLink,
  FileCheck2,
  Loader2,
  Lock,
  Plus,
  Quote,
  RotateCcw,
  User,
} from 'lucide-react';
import type { BoardColumn, BoardItem } from '../api/types';
import {
  AiChangeDot,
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
  getFirewallBadgeState,
  Input,
  Select,
  StatusIcon,
  Textarea,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '../components/ui';
import { aiBoardKey, aiDeliverableKey } from '../lib/aiChangeTracker';
import { BOARD_DRAG_MIME, isDeliverableAlignedWithRecipient } from '../lib/copilotContext';
import { cn, pathBasename } from '../lib/utils';
import { formatErrorMessage, useWorkbenchCore } from '../store/WorkbenchContext';
import { BOARD_COLUMN_META, createUniqueId } from './viewShared';

const COLUMNS: BoardColumn[] = ['blocked', 'todo', 'resolved'];

const COLUMN_DROP_HINT: Record<BoardColumn, string> = {
  blocked: '松开移入「待核实卡点」',
  todo: '松开移入「待推进」',
  resolved: '松开标为已解决并锁定',
};

function isDeliverableAllowedForPerson(relPath: string, targetPersonId: string): boolean {
  if (!targetPersonId) return true;
  const parts = relPath.split('/');
  const bucket = parts.length >= 3 ? parts[1] : '';
  return bucket === '_shared' || bucket === targetPersonId;
}

function extractOptionalTime(remainder: string): string {
  const timeMatch = remainder.match(
    /^\s*(?:T|\s)?(凌晨|早上|上午|中午|下午|傍晚|晚上)?\s*(\d{1,2}):(\d{2})(?::(\d{2}))?/
  );
  if (timeMatch) {
    const period = timeMatch[1] ?? '';
    let hh = Number(timeMatch[2]);
    const mm = Number(timeMatch[3]);
    const ss = Number(timeMatch[4] ?? '0');
    if ((period === '下午' || period === '傍晚' || period === '晚上') && hh >= 1 && hh <= 11) {
      hh += 12;
    } else if (period === '中午' && hh >= 1 && hh <= 6) {
      hh += 12;
    } else if ((period === '凌晨' || period === '上午') && hh === 12) {
      hh = 0;
    }
    if (hh >= 0 && hh <= 23 && mm >= 0 && mm <= 59 && ss >= 0 && ss <= 59) {
      return `0-${String(hh).padStart(2, '0')}:${String(mm).padStart(2, '0')}:${String(ss).padStart(2, '0')}`;
    }
  }
  const periodOnly = remainder.match(/^\s*(凌晨|早上|上午|中午|下午|傍晚|晚上|晚)/);
  if (periodOnly) {
    const periodRank: Record<string, string> = {
      凌晨: '05:59:59',
      早上: '09:00:00',
      上午: '11:59:59',
      中午: '12:59:59',
      下午: '17:59:59',
      傍晚: '18:59:59',
      晚上: '23:59:59',
      晚: '23:59:59',
    };
    return `0-${periodRank[periodOnly[1]] ?? '23:59:59'}`;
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
    setActiveDragBoardItemId,
    pushToast,
    aiChanges,
    markAiChangeSeen,
  } = useWorkbenchCore();

  const [personFilter, setPersonFilter] = React.useState<string>('all');
  const [busyItemIds, setBusyItemIds] = React.useState<Set<string>>(() => new Set());
  const [transferringItemIds, setTransferringItemIds] = React.useState<Set<string>>(
    () => new Set()
  );
  const [draggingItemId, setDraggingItemId] = React.useState<string | null>(null);
  const [dragOverColumn, setDragOverColumn] = React.useState<BoardColumn | null>(null);
  const dragSourceColumnRef = React.useRef<BoardColumn | null>(null);
  const suppressClickRef = React.useRef(false);
  const suppressClickTimerRef = React.useRef<number | null>(null);
  const [boardError, setBoardError] = React.useState<string | null>(null);
  const [optimisticMoves, setOptimisticMoves] = React.useState<
    Record<string, { column: BoardColumn; resolved_by_user: boolean }>
  >({});

  const [addModalOpen, setAddModalOpen] = React.useState(false);
  const [newDraft, setNewDraft] = React.useState<NewBoardItemDraft>(() => emptyItemDraft('todo'));
  const [creating, setCreating] = React.useState(false);
  const [createError, setCreateError] = React.useState<string | null>(null);

  const projectId = projectDetail?.project.id ?? null;
  const boardItems = projectDetail?.board.items;
  React.useEffect(() => {
    setPersonFilter('all');
    setDraggingItemId(null);
    setDragOverColumn(null);
    dragSourceColumnRef.current = null;
    setBoardError(null);
  }, [projectId]);

  React.useEffect(() => {
    return () => {
      if (suppressClickTimerRef.current !== null) {
        window.clearTimeout(suppressClickTimerRef.current);
      }
    };
  }, []);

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
    const optimistic = optimisticMoves[`${projectDetail.project.id}:${item.id}`];
    const displayItem = optimistic
      ? {
          ...item,
          column: optimistic.column,
          resolved_by_user: optimistic.resolved_by_user,
        }
      : item;
    itemsByCol[displayItem.column]?.push(displayItem);
  }
  itemsByCol.todo = sortTodoByDeadline(itemsByCol.todo);

  const openAddDialog = (column: BoardColumn = 'todo') => {
    setNewDraft(emptyItemDraft(column));
    setCreateError(null);
    setAddModalOpen(true);
  };

  const clearDragState = () => {
    setDraggingItemId(null);
    setDragOverColumn(null);
    dragSourceColumnRef.current = null;
    setActiveDragBoardItemId(null);
  };

  const releaseClickSuppressionSoon = () => {
    if (suppressClickTimerRef.current !== null) {
      window.clearTimeout(suppressClickTimerRef.current);
    }
    suppressClickTimerRef.current = window.setTimeout(() => {
      suppressClickRef.current = false;
      suppressClickTimerRef.current = null;
    }, 80);
  };

  const handleCardDragStart = (e: React.DragEvent, item: BoardItem) => {
    if (busyItemIds.has(item.id) || transferringItemIds.has(item.id)) {
      e.preventDefault();
      return;
    }
    if (
      document.activeElement instanceof HTMLElement &&
      e.currentTarget.contains(document.activeElement)
    ) {
      document.activeElement.blur();
    }
    suppressClickRef.current = true;
    dragSourceColumnRef.current = item.column;
    setDraggingItemId(item.id);
    setActiveDragBoardItemId(item.id);
    if (e.dataTransfer) {
      e.dataTransfer.effectAllowed = 'copyMove';
      e.dataTransfer.setData(BOARD_DRAG_MIME, item.id);
      e.dataTransfer.setData('text/plain', item.id);
    }
  };

  const handleCardDragEnd = () => {
    clearDragState();
    releaseClickSuppressionSoon();
  };

  const handleColumnDragOver = (e: React.DragEvent, colKey: BoardColumn) => {
    const types = Array.from(e.dataTransfer?.types ?? []);
    const hasBoardPayload =
      Boolean(draggingItemId) ||
      types.includes(BOARD_DRAG_MIME) ||
      types.includes('text/plain');
    if (!hasBoardPayload) return;
    e.preventDefault();
    if (e.dataTransfer) {
      e.dataTransfer.dropEffect = 'move';
    }
    if (dragOverColumn !== colKey) {
      setDragOverColumn(colKey);
    }
  };

  const handleColumnDragLeave = (e: React.DragEvent<HTMLElement>, colKey: BoardColumn) => {
    if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
      setDragOverColumn((prev) => (prev === colKey ? null : prev));
    }
  };

  const handleColumnDrop = (e: React.DragEvent, colKey: BoardColumn) => {
    e.preventDefault();
    const droppedId =
      e.dataTransfer?.getData(BOARD_DRAG_MIME) ||
      e.dataTransfer?.getData('text/plain') ||
      draggingItemId;
    clearDragState();
    releaseClickSuppressionSoon();
    if (!droppedId) return;
    const droppedItem = projectDetail.board.items.find((entry) => entry.id === droppedId);
    if (
      !droppedItem ||
      droppedItem.column === colKey ||
      busyItemIds.has(droppedItem.id) ||
      transferringItemIds.has(droppedItem.id)
    ) {
      return;
    }
    void handleQuickMove(droppedItem, colKey);
  };

  const handleQuickMove = async (item: BoardItem, nextColumn: BoardColumn) => {
    markAiChangeSeen(aiBoardKey(item.id));
    const targetProjectId = projectDetail.project.id;
    const optimisticKey = `${targetProjectId}:${item.id}`;
    setOptimisticMoves((prev) => ({
      ...prev,
      [optimisticKey]: {
        column: nextColumn,
        resolved_by_user: nextColumn === 'resolved',
      },
    }));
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
      setOptimisticMoves((prev) => {
        if (!(optimisticKey in prev)) return prev;
        const next = { ...prev };
        delete next[optimisticKey];
        return next;
      });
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
      const targetName = projectsById.get(targetId)?.name ?? '目标项目';
      pushToast({
        tone: 'success',
        title: res.already_applied
          ? `事项此前已转入「${targetName}」`
          : `已一键转入「${targetName}」`,
        description: item.title,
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

      <div className="grid min-h-0 flex-1 grid-cols-1 gap-3 p-3.5 @xl:grid-cols-3">
        {COLUMNS.map((colKey) => {
          const meta = BOARD_COLUMN_META[colKey];
          const items = itemsByCol[colKey];
          const isDropActive =
            dragOverColumn === colKey &&
            (dragSourceColumnRef.current === null || dragSourceColumnRef.current !== colKey);
          const headerTintClass =
            colKey === 'blocked'
              ? 'border-amber-500/15 bg-amber-500/[0.045]'
              : colKey === 'todo'
                ? 'border-blue-500/12 bg-blue-500/[0.035]'
                : 'border-border/45 bg-transparent';
          const dropHighlightClass =
            colKey === 'blocked'
              ? 'border-amber-500/60 bg-amber-500/[0.04] ring-2 ring-amber-500/15'
              : colKey === 'todo'
                ? 'border-blue-500/55 bg-blue-500/[0.035] ring-2 ring-blue-500/15'
                : 'border-emerald-500/55 bg-emerald-500/[0.035] ring-2 ring-emerald-500/15';
          const dropHintToneClass =
            colKey === 'blocked'
              ? 'border-amber-500/45 bg-amber-50/95 text-amber-800'
              : colKey === 'todo'
                ? 'border-blue-500/45 bg-blue-50/95 text-blue-800'
                : 'border-emerald-500/45 bg-emerald-50/95 text-emerald-800';
          return (
            <section
              key={colKey}
              data-testid={`board-column-${colKey}`}
              data-drop-active={isDropActive ? 'true' : undefined}
              onDragOver={(e) => handleColumnDragOver(e, colKey)}
              onDragLeave={(e) => handleColumnDragLeave(e, colKey)}
              onDrop={(e) => handleColumnDrop(e, colKey)}
              className={cn(
                'relative flex min-h-0 min-w-0 flex-col rounded-xl border overflow-hidden transition-colors',
                isDropActive
                  ? dropHighlightClass
                  : colKey === 'resolved'
                    ? 'border-border/40 bg-muted/25'
                    : 'border-border/55 bg-muted/50'
              )}
            >
              <header
                className={cn(
                  'flex h-10 shrink-0 items-center justify-between gap-2 border-b px-3',
                  headerTintClass
                )}
              >
                <Tooltip>
                  <TooltipTrigger asChild>
                    <div className="flex min-w-0 items-center gap-2 cursor-default">
                      <StatusIcon column={colKey} />
                      <span
                        className={cn(
                          'truncate text-[12.5px] font-semibold',
                          colKey === 'resolved' ? 'text-foreground/75' : 'text-foreground'
                        )}
                      >
                        {meta.label}
                      </span>
                      <span className="text-xs font-normal text-muted-foreground tabular-nums">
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

              <div className="flex-1 space-y-2 overflow-auto p-2.5 workbench-scroll">
                {items.length === 0 ? (
                  !isDropActive && (
                    <div className="rounded-lg border border-dashed border-border/80 py-8 text-center text-[11px] text-muted-foreground">
                      暂无事项
                    </div>
                  )
                ) : (
                  items.map((item) => {
                    const targetPerson = item.target_person_id
                      ? peopleById.get(item.target_person_id)
                      : undefined;
                    const deliverableAligned = item.deliverable_path
                      ? isDeliverableAlignedWithRecipient(
                          item.deliverable_path,
                          item.target_person_id
                        )
                      : true;
                    const rawAudit = item.deliverable_path
                      ? projectDetail.audits.records[item.deliverable_path]
                      : undefined;
                    const audit = !item.deliverable_path
                      ? undefined
                      : !deliverableAligned
                        ? {
                            checked_at: rawAudit?.checked_at ?? '',
                            recipient_id: rawAudit?.recipient_id ?? '',
                            passed: false,
                            stale: true,
                            stale_reason: '该草稿所属收件人与当前跟进对象不一致，请勿直接按他方审校结论外发',
                            checks: [],
                          }
                        : rawAudit;
                    const firewallState = item.deliverable_path
                      ? getFirewallBadgeState(audit)
                      : null;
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
                    const crossTargetLabel = crossTargetProject?.name ?? '其他项目';
                    const isPendingCrossProject = Boolean(
                      item.cross_project && !item.cross_project.transferred
                    );
                    const isResolved = item.column === 'resolved';
                    const hasFooter = Boolean(
                      targetPerson || item.resolved_by_user || firstEvidence
                    );

                    const deliverableToneClass =
                      firewallState === 'block'
                        ? 'border-red-200/90 bg-red-50/60 text-red-950 hover:border-red-300 hover:bg-red-50'
                        : firewallState === 'stale'
                          ? 'border-amber-200/90 bg-amber-50/60 text-amber-950 hover:border-amber-300 hover:bg-amber-50'
                          : 'border-border/80 bg-muted/35 text-foreground/85 hover:border-foreground/25 hover:bg-muted/65';
                    const deliverableIconTone =
                      firewallState === 'block'
                        ? 'text-red-600'
                        : firewallState === 'stale'
                          ? 'text-amber-600'
                          : 'text-muted-foreground';

                    const isDragging = draggingItemId === item.id;
                    const aiBadge = aiChanges.unseenByKey.get(aiBoardKey(item.id));
                    const deliverableAiBadge = item.deliverable_path
                      ? aiChanges.unseenByKey.get(aiDeliverableKey(item.deliverable_path))
                      : undefined;

                    return (
                      <Card
                        key={item.id}
                        data-testid={`board-card-${item.id}`}
                        data-dragging={isDragging ? 'true' : undefined}
                        data-ai-changed={aiBadge ? aiBadge.kind : undefined}
                        draggable={!itemActionBusy}
                        onDragStart={(e) => handleCardDragStart(e, item)}
                        onDragEnd={handleCardDragEnd}
                        onClick={(e) => {
                          if (suppressClickRef.current) return;
                          const target = e.target as HTMLElement | null;
                          if (target?.closest('button, a, input, select, textarea')) return;
                          if (window.getSelection()?.toString()) return;
                          openSidePeek({ kind: 'board_item', itemId: item.id });
                        }}
                        className={cn(
                          'group relative min-w-0 overflow-hidden rounded-lg transition-[border-color,box-shadow,background-color,opacity]',
                          itemActionBusy ? 'cursor-pointer' : 'cursor-grab active:cursor-grabbing',
                          isDragging && 'opacity-45 ring-1 ring-foreground/15',
                          isPendingCrossProject
                            ? 'border-red-500/30 bg-card shadow-[0_1px_2px_rgba(220,38,38,0.06)] hover:border-red-500/50 hover:shadow-[0_3px_8px_rgba(220,38,38,0.1)]'
                            : isResolved
                              ? 'border-border/55 bg-card/70 shadow-none hover:border-border/90 hover:bg-card'
                              : 'border-border/85 bg-card shadow-[0_1px_2px_rgba(0,0,0,0.035)] hover:border-foreground/20 hover:shadow-[0_2px_6px_rgba(0,0,0,0.06)]'
                        )}
                      >
                        {aiBadge && (
                          <AiChangeDot
                            testId={`ai-change-dot-${item.id}`}
                            title={
                              aiBadge.detail
                                ? `${aiBadge.label} · ${aiBadge.detail}`
                                : aiBadge.label
                            }
                            className="pointer-events-none absolute right-2 top-2 z-10 transition-opacity group-hover:opacity-0"
                          />
                        )}
                        {item.cross_project && (
                          <div
                            data-testid={`cross-project-box-${item.id}`}
                            onClick={(e) => e.stopPropagation()}
                            className={cn(
                              'flex min-w-0 items-center justify-between gap-2.5 border-b px-3 py-2',
                              item.cross_project.transferred
                                ? 'border-border/60 bg-muted/30'
                                : 'border-red-500/12 bg-red-500/[0.04]'
                            )}
                          >
                            <div className="min-w-0 flex-1 space-y-0.5">
                              <div className="flex min-w-0 items-center gap-1.5">
                                <span
                                  className={cn(
                                    'inline-flex shrink-0 items-center gap-1 text-[10.5px] font-medium leading-none',
                                    item.cross_project.transferred
                                      ? 'text-muted-foreground'
                                      : 'text-red-600'
                                  )}
                                  title={`归属其他项目：${crossTargetLabel}`}
                                >
                                  <ArrowRightLeft className="size-3 shrink-0" />
                                  <span>
                                    {item.cross_project.transferred ? '已转出至' : '归属其他项目'}
                                  </span>
                                </span>
                                {item.cross_project.transferred && (
                                  <Badge
                                    variant="success"
                                    className="shrink-0 px-1.5 py-0 text-[10px]"
                                  >
                                    <CheckCircle2 className="size-2.5" />
                                    <span>已转入</span>
                                  </Badge>
                                )}
                              </div>

                              {(crossTargetProject || item.cross_project.reason) && (
                                <p
                                  title={item.cross_project.reason || crossTargetProject?.name}
                                  className={cn(
                                    'truncate text-[11.5px] leading-snug',
                                    item.cross_project.transferred
                                      ? 'text-muted-foreground'
                                      : 'font-medium text-foreground/85'
                                  )}
                                >
                                  {crossTargetProject
                                    ? crossTargetProject.name
                                    : item.cross_project.reason}
                                </p>
                              )}
                            </div>

                            {!item.cross_project.transferred ? (
                              <button
                                type="button"
                                data-testid={`transfer-item-${item.id}`}
                                disabled={isTransferring}
                                title={`移入「${crossTargetLabel}」`}
                                onClick={(e) => {
                                  e.stopPropagation();
                                  void handleTransfer(item);
                                }}
                                className="inline-flex shrink-0 items-center gap-1 rounded-md bg-red-500/10 px-2 py-1 text-[11px] font-medium text-red-700 transition-colors hover:bg-red-600 hover:text-white disabled:opacity-50 cursor-pointer"
                              >
                                {isTransferring ? (
                                  <Loader2 className="size-3 animate-spin" />
                                ) : (
                                  <>
                                    <span>转入</span>
                                    <ArrowRight className="size-3 shrink-0" />
                                  </>
                                )}
                              </button>
                            ) : (
                              crossTargetProject && (
                                <button
                                  type="button"
                                  title={`前往「${crossTargetProject.name}」查看`}
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    selectProject(item.cross_project!.target_project_id);
                                  }}
                                  className="inline-flex shrink-0 items-center gap-0.5 rounded-md px-1.5 py-1 text-[11px] font-medium text-muted-foreground transition-colors hover:bg-accent hover:text-foreground cursor-pointer"
                                >
                                  <span>查看</span>
                                  <ExternalLink className="size-3 shrink-0" />
                                </button>
                              )
                            )}
                          </div>
                        )}

                        <CardContent
                          data-testid={`card-body-${item.id}`}
                          className="relative min-w-0 space-y-2 p-3"
                        >
                          <div
                            data-testid={`quick-actions-${item.id}`}
                            onClick={(e) => e.stopPropagation()}
                            className={cn(
                              'pointer-events-none absolute right-2 top-2 z-10 flex items-center gap-1 rounded-md border border-border/90 bg-card/95 p-0.5 shadow-sm backdrop-blur-xs opacity-0 transition-opacity focus-within:pointer-events-auto focus-within:opacity-100',
                              !isDragging &&
                                'group-hover:pointer-events-auto group-hover:opacity-100'
                            )}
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

                          <button
                            type="button"
                            title={item.description || item.title}
                            onClick={(e) => {
                              e.stopPropagation();
                              if (suppressClickRef.current) return;
                              if (e.detail > 0) {
                                e.currentTarget.blur();
                              }
                              openSidePeek({ kind: 'board_item', itemId: item.id });
                            }}
                            className={cn(
                              'block w-full text-left text-[13px] leading-[1.45] tracking-[-0.005em] break-words focus:outline-none focus-visible:underline cursor-pointer',
                              isResolved
                                ? 'font-normal text-foreground/60'
                                : 'font-medium text-foreground'
                            )}
                          >
                            {item.title}
                          </button>

                          {item.deadline && (
                            <div className="min-w-0">
                              <span
                                title={`DDL ${item.deadline}`}
                                className="inline-flex max-w-full min-w-0 items-center gap-1.5 text-[11.5px] leading-snug font-medium text-foreground/75 tabular-nums"
                              >
                                <CalendarClock className="size-3 shrink-0 text-amber-600" />
                                <span className="min-w-0 truncate">{item.deadline}</span>
                              </span>
                            </div>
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
                              className={cn(
                                'flex w-full min-w-0 items-center justify-between gap-2 rounded-md border px-2 py-1.5 text-left text-[11px] transition-colors cursor-pointer',
                                deliverableToneClass
                              )}
                            >
                              <span className="inline-flex min-w-0 flex-1 items-center gap-1.5">
                                {deliverableAiBadge && (
                                  <AiChangeDot
                                    testId={`ai-change-dot-deliverable-${item.id}`}
                                    title="AI 刚更新了这份草稿"
                                    className="size-1.5 ring-0"
                                  />
                                )}
                                <FileCheck2
                                  className={cn('size-3.5 shrink-0', deliverableIconTone)}
                                />
                                <span className="min-w-0 truncate font-medium">
                                  {pathBasename(item.deliverable_path)}
                                </span>
                              </span>
                              <FirewallShieldBadge
                                audit={audit}
                                compact={firewallState !== 'block'}
                                className={cn(
                                  firewallState === 'block'
                                    ? 'px-1.5 py-0 text-[10px]'
                                    : 'border-0 bg-transparent px-0 py-0'
                                )}
                              />
                            </button>
                          )}

                          {isResolved && item.resolution_note && (
                            <div className="rounded-md bg-muted/55 px-2.5 py-1.5 text-[11px] leading-relaxed text-muted-foreground">
                              <p className="line-clamp-2 break-words">
                                <span className="font-medium text-foreground/70">解决说明：</span>
                                {item.resolution_note}
                              </p>
                            </div>
                          )}

                          {hasFooter && (
                            <div className="flex min-w-0 items-center justify-between gap-1.5 pt-1">
                              <div className="flex min-w-0 items-center gap-1.5 overflow-hidden">
                                {targetPerson && (
                                  <span
                                    title={targetPerson.name}
                                    className="inline-flex min-w-0 items-center gap-1 text-[11px] text-muted-foreground"
                                  >
                                    <User className="size-3 shrink-0 text-muted-foreground/75" />
                                    <span className="min-w-0 truncate font-medium text-foreground/70">
                                      {targetPerson.name}
                                    </span>
                                  </span>
                                )}
                                {item.resolved_by_user && (
                                  <span
                                    data-testid={`user-locked-${item.id}`}
                                    title="人工锁定"
                                    className="inline-flex shrink-0 items-center gap-0.5 text-[10px] font-medium text-emerald-700"
                                  >
                                    <Lock className="size-2.5 shrink-0" />
                                    <span>已锁定</span>
                                  </span>
                                )}
                              </div>

                              {firstEvidence && (
                                <button
                                  type="button"
                                  data-testid="evidence-quote-trigger"
                                  title={`${pathBasename(firstEvidence.source_path)}：“${firstEvidence.quote}”`}
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    openSidePeek({
                                      kind: 'evidence',
                                      sourcePath: firstEvidence.source_path,
                                      quote: firstEvidence.quote,
                                    });
                                  }}
                                  className="inline-flex shrink-0 items-center gap-1 rounded px-1 py-0.5 text-[10.5px] text-muted-foreground transition-colors hover:bg-accent hover:text-foreground cursor-pointer"
                                >
                                  <Quote className="size-2.5 shrink-0 text-muted-foreground/75" />
                                  <span>
                                    {totalEvidence > 1 ? `查看原话 (${totalEvidence})` : '查看原话'}
                                  </span>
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
              {isDropActive && (
                <div
                  data-testid={`board-drop-hint-${colKey}`}
                  className={cn(
                    'pointer-events-none absolute inset-x-2.5 bottom-2.5 z-20 rounded-lg border border-dashed px-3 py-1.5 text-center text-[11px] font-medium shadow-xs backdrop-blur-xs',
                    dropHintToneClass
                  )}
                >
                  {COLUMN_DROP_HINT[colKey]}
                </div>
              )}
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
                <Select
                  id="new-board-col"
                  value={newDraft.column}
                  onChange={(e) =>
                    setNewDraft((d) => ({ ...d, column: e.target.value as BoardColumn }))
                  }
                >
                  {COLUMNS.map((col) => (
                    <option key={col} value={col}>
                      {BOARD_COLUMN_META[col].label}
                    </option>
                  ))}
                </Select>
              </div>

              <div className="space-y-1">
                <label htmlFor="new-board-person" className="text-xs font-medium text-foreground">
                  关联人物（选填）
                </label>
                <Select
                  id="new-board-person"
                  value={newDraft.targetPersonId}
                  onChange={(e) => {
                    const nextPerson = e.target.value;
                    setNewDraft((d) => ({
                      ...d,
                      targetPersonId: nextPerson,
                      deliverablePath:
                        !d.deliverablePath ||
                        isDeliverableAllowedForPerson(d.deliverablePath, nextPerson)
                          ? d.deliverablePath
                          : '',
                    }));
                  }}
                >
                  <option value="">不指定人物</option>
                  {projectDetail.people.people.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}（{p.org}）
                    </option>
                  ))}
                </Select>
              </div>
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div className="space-y-1">
                <label htmlFor="new-board-ddl" className="text-xs font-medium text-foreground">
                  截止时间（选填）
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
                <Select
                  id="new-board-deliv"
                  value={newDraft.deliverablePath}
                  onChange={(e) =>
                    setNewDraft((d) => ({ ...d, deliverablePath: e.target.value }))
                  }
                >
                  <option value="">无关联草稿</option>
                  {projectDetail.deliverables
                    .filter((entry) =>
                      isDeliverableAllowedForPerson(entry.rel_path, newDraft.targetPersonId)
                    )
                    .map((entry) => (
                      <option key={entry.rel_path} value={entry.rel_path}>
                        {entry.rel_path}
                      </option>
                    ))}
                </Select>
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
                    <Select
                      aria-label="跨项目目标项目"
                      value={newDraft.crossTargetProjectId}
                      onChange={(e) =>
                        setNewDraft((d) => ({ ...d, crossTargetProjectId: e.target.value }))
                      }
                    >
                      {otherProjects.map((p) => (
                        <option key={p.id} value={p.id}>
                          {p.name}
                        </option>
                      ))}
                    </Select>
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
