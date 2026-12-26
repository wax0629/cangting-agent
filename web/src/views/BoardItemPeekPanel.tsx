import * as React from 'react';
import {
  ArrowRightLeft,
  CalendarClock,
  Check,
  CheckCircle2,
  FileCheck2,
  Loader2,
  Lock,
  Pencil,
  Quote,
  RotateCcw,
  Save,
  Trash2,
  User,
  X,
} from 'lucide-react';
import type { BoardColumn, BoardItem } from '../api/types';
import {
  Badge,
  Banner,
  Button,
  FirewallShieldBadge,
  Input,
  StatusIcon,
  Textarea,
} from '../components/ui';
import { cn, pathBasename } from '../lib/utils';
import { formatErrorMessage, useWorkbench } from '../store/WorkbenchContext';
import { BOARD_COLUMN_META } from './viewShared';

export interface BoardItemPeekPanelProps {
  itemId: string;
}

const COLUMNS: BoardColumn[] = ['blocked', 'todo', 'resolved'];

interface EditState {
  title: string;
  description: string;
  column: BoardColumn;
  targetPersonId: string;
  deadline: string;
  deliverablePath: string;
  resolutionNote: string;
  isCrossProject: boolean;
  crossTargetProjectId: string;
  crossReason: string;
}

function toEditState(item: BoardItem): EditState {
  return {
    title: item.title,
    description: item.description,
    column: item.column,
    targetPersonId: item.target_person_id ?? '',
    deadline: item.deadline ?? '',
    deliverablePath: item.deliverable_path ?? '',
    resolutionNote: item.resolution_note ?? '',
    isCrossProject: Boolean(item.cross_project),
    crossTargetProjectId: item.cross_project?.target_project_id ?? '',
    crossReason: item.cross_project?.reason ?? '',
  };
}

/** Side Peek panel for inspecting full evidence chains and inline editing/saving a board item. */
export function BoardItemPeekPanel({ itemId }: BoardItemPeekPanelProps) {
  const {
    projects,
    projectDetail,
    openSidePeek,
    closeSidePeekIf,
    mutateBoard,
    transferBoardItem,
    pushToast,
  } = useWorkbench();

  const item = projectDetail?.board.items.find((entry) => entry.id === itemId);

  const [editing, setEditing] = React.useState(false);
  const [form, setForm] = React.useState<EditState | null>(null);
  const [editBaseline, setEditBaseline] = React.useState<{
    state: EditState;
    item: BoardItem;
  } | null>(null);
  const [saving, setSaving] = React.useState(false);
  const [transferring, setTransferring] = React.useState(false);
  const [confirmDelete, setConfirmDelete] = React.useState(false);
  const [error, setError] = React.useState<string | null>(null);

  const mountedRef = React.useRef(true);
  React.useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const currentProjectId = projectDetail?.project.id ?? null;
  React.useEffect(() => {
    setEditing(false);
    setConfirmDelete(false);
    setError(null);
    setForm(null);
    setEditBaseline(null);
  }, [itemId, currentProjectId]);

  if (!projectDetail || !item) {
    return (
      <div className="p-4" data-testid="board-item-peek-panel">
        <Banner tone="warning" title="未找到该看板事项" description={`事项 ID: ${itemId}`} />
      </div>
    );
  }

  const person = projectDetail.people.people.find((p) => p.id === item.target_person_id);
  const audit = item.deliverable_path
    ? projectDetail.audits.records[item.deliverable_path]
    : undefined;
  const otherProjects = projects.filter((p) => p.id !== projectDetail.project.id);

  const startEdit = () => {
    const initial = toEditState(item);
    setForm(initial);
    setEditBaseline({ state: initial, item });
    setEditing(true);
    setConfirmDelete(false);
    setError(null);
  };

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!form) return;
    const title = form.title.trim();
    const description = form.description.trim();
    if (!title) {
      setError('事项标题不能为空');
      return;
    }
    if (!description) {
      setError('事项说明不能为空');
      return;
    }
    if (form.isCrossProject) {
      if (!form.crossTargetProjectId) {
        setError('请选择跨项目归属的目标项目');
        return;
      }
      if (!form.crossReason.trim()) {
        setError('请填写跨项目归属原因');
        return;
      }
    }

    const targetProjectId = projectDetail.project.id;
    const editedItemId = item.id;
    const normalizedForm: EditState = {
      ...form,
      title,
      description,
      deadline: form.deadline.trim(),
      resolutionNote: form.resolutionNote.trim(),
      crossReason: form.crossReason.trim(),
    };
    const baseline = editBaseline ?? { state: toEditState(item), item };

    setSaving(true);
    setError(null);
    try {
      await mutateBoard(
        (latestItems) => {
          const latest = latestItems.find((entry) => entry.id === editedItemId);
          if (!latest) {
            throw new Error('该看板事项已在后台被删除，无法保存修改。');
          }
          const latestState = toEditState(latest);
          const base = baseline.state;
          const conflicts: string[] = [];

          const mergeScalar = <K extends keyof EditState>(
            key: K,
            label: string
          ): EditState[K] => {
            const userVal = normalizedForm[key];
            const baseVal = base[key];
            const latestVal = latestState[key];
            if (userVal === baseVal) {
              return latestVal;
            }
            if (latestVal !== baseVal && userVal !== latestVal) {
              conflicts.push(label);
            }
            return userVal;
          };

          const mergedTitle = mergeScalar('title', '事项标题');
          const mergedDesc = mergeScalar('description', '事项说明');
          const mergedTargetPerson = mergeScalar('targetPersonId', '跟进对象');
          const mergedDeadline = mergeScalar('deadline', '截止时间');
          const mergedDeliverable = mergeScalar('deliverablePath', '关联草稿');
          const mergedResolutionNote = mergeScalar('resolutionNote', '解决说明');

          let mergedColumn: BoardColumn = latest.column;
          let mergedResolvedByUser = latest.resolved_by_user;
          if (normalizedForm.column !== base.column) {
            const statusChangedInBg =
              latest.column !== base.column ||
              Boolean(latest.resolved_by_user) !== Boolean(baseline.item.resolved_by_user);
            if (statusChangedInBg && normalizedForm.column !== latest.column) {
              conflicts.push('事项状态与人工锁定');
            } else {
              mergedColumn = normalizedForm.column;
              mergedResolvedByUser =
                mergedColumn === 'resolved'
                  ? latest.column === 'resolved'
                    ? latest.resolved_by_user
                    : true
                  : false;
            }
          }

          const crossUserChanged =
            normalizedForm.isCrossProject !== base.isCrossProject ||
            normalizedForm.crossTargetProjectId !== base.crossTargetProjectId ||
            normalizedForm.crossReason !== base.crossReason;
          const crossBgChanged =
            latestState.isCrossProject !== base.isCrossProject ||
            latestState.crossTargetProjectId !== base.crossTargetProjectId ||
            latestState.crossReason !== base.crossReason ||
            Boolean(latest.cross_project?.transferred) !==
              Boolean(baseline.item.cross_project?.transferred);

          let mergedCrossProject = latest.cross_project;
          if (crossUserChanged) {
            if (crossBgChanged) {
              conflicts.push('跨项目归属');
            } else {
              mergedCrossProject = normalizedForm.isCrossProject
                ? {
                    target_project_id: normalizedForm.crossTargetProjectId,
                    reason: normalizedForm.crossReason,
                    transferred:
                      latest.cross_project?.target_project_id ===
                      normalizedForm.crossTargetProjectId
                        ? latest.cross_project.transferred
                        : false,
                  }
                : undefined;
            }
          }

          if (conflicts.length > 0) {
            throw new Error(
              `以下字段已在后台更新，请先核对最新状态后再保存：${conflicts.join('、')}`
            );
          }

          const updatedItem: BoardItem = {
            ...latest,
            title: mergedTitle,
            description: mergedDesc,
            column: mergedColumn,
            target_person_id: mergedTargetPerson || undefined,
            deadline: mergedDeadline || undefined,
            deliverable_path: mergedDeliverable || undefined,
            resolution_note: mergedResolutionNote || undefined,
            cross_project: mergedCrossProject,
            resolved_by_user: mergedResolvedByUser,
          };

          return latestItems.map((entry) =>
            entry.id === editedItemId ? updatedItem : entry
          );
        },
        { projectId: targetProjectId }
      );
      if (mountedRef.current) {
        setEditing(false);
        setEditBaseline(null);
      }
      pushToast({ tone: 'success', title: '已保存看板事项修改', description: title });
    } catch (err) {
      if (mountedRef.current) {
        setError(formatErrorMessage(err));
      }
    } finally {
      if (mountedRef.current) {
        setSaving(false);
      }
    }
  };

  const handleQuickToggleStatus = async (nextColumn: BoardColumn) => {
    const targetProjectId = projectDetail.project.id;
    const targetItemId = item.id;
    setSaving(true);
    setError(null);
    try {
      await mutateBoard(
        (latestItems) =>
          latestItems.map((entry) =>
            entry.id === targetItemId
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
            : `已移回「${BOARD_COLUMN_META[nextColumn].label}」`,
        description: item.title,
      });
    } catch (err) {
      if (mountedRef.current) {
        setError(formatErrorMessage(err));
      }
    } finally {
      if (mountedRef.current) {
        setSaving(false);
      }
    }
  };

  const handleTransfer = async () => {
    if (!item.cross_project) return;
    const targetProjectId = projectDetail.project.id;
    setTransferring(true);
    setError(null);
    try {
      const res = await transferBoardItem(item.id, item.cross_project.target_project_id, {
        projectId: targetProjectId,
      });
      pushToast({
        tone: 'success',
        title: res.already_applied
          ? `事项此前已转入 ${item.cross_project.target_project_id}`
          : `已一键转入 ${item.cross_project.target_project_id}`,
        description: item.title,
      });
    } catch (err) {
      if (mountedRef.current) {
        setError(formatErrorMessage(err));
      }
    } finally {
      if (mountedRef.current) {
        setTransferring(false);
      }
    }
  };

  const handleDelete = async () => {
    const targetProjectId = projectDetail.project.id;
    const deletedId = item.id;
    setSaving(true);
    setError(null);
    try {
      await mutateBoard(
        (latestItems) => latestItems.filter((entry) => entry.id !== deletedId),
        { projectId: targetProjectId }
      );
      pushToast({ tone: 'success', title: '已删除看板事项', description: item.title });
      closeSidePeekIf(
        targetProjectId,
        (current) => current.kind === 'board_item' && current.itemId === deletedId
      );
    } catch (err) {
      if (mountedRef.current) {
        setError(formatErrorMessage(err));
      }
    } finally {
      if (mountedRef.current) {
        setSaving(false);
      }
    }
  };

  return (
    <div className="flex h-full flex-col" data-testid="board-item-peek-panel">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border bg-muted/40 px-4 py-2">
        <div className="flex items-center gap-1.5">
          <StatusIcon column={item.column} />
          <Badge variant="outline">{BOARD_COLUMN_META[item.column].label}</Badge>
          {item.resolved_by_user && (
            <Badge variant="success">
              <Lock className="size-3" />
              人工锁定
            </Badge>
          )}
        </div>

        <div className="flex items-center gap-1.5">
          {!editing ? (
            <>
              {item.column !== 'resolved' ? (
                <Button
                  variant="outline"
                  size="xs"
                  disabled={saving}
                  onClick={() => void handleQuickToggleStatus('resolved')}
                >
                  <Check className="size-3.5 text-emerald-600" />
                  标记已解决
                </Button>
              ) : (
                <Button
                  variant="outline"
                  size="xs"
                  disabled={saving}
                  onClick={() => void handleQuickToggleStatus('todo')}
                >
                  <RotateCcw className="size-3.5" />
                  移回待推进
                </Button>
              )}
              <Button
                variant="outline"
                size="xs"
                data-testid="edit-board-item-btn"
                disabled={saving}
                onClick={startEdit}
              >
                <Pencil className="size-3.5" />
                编辑
              </Button>
              <Button
                variant="ghost"
                size="icon-xs"
                aria-label="删除事项"
                className="text-muted-foreground hover:text-red-700 hover:bg-red-50"
                disabled={saving}
                onClick={() => setConfirmDelete((prev) => !prev)}
              >
                <Trash2 className="size-3.5" />
              </Button>
            </>
          ) : (
            <Button
              variant="ghost"
              size="xs"
              onClick={() => {
                setEditing(false);
                setError(null);
              }}
              disabled={saving}
            >
              <X className="size-3.5" />
              取消编辑
            </Button>
          )}
        </div>
      </div>

      <div className="flex-1 space-y-4 overflow-auto p-4 workbench-scroll">
        {error && <Banner tone="error" title="保存或操作失败" description={error} />}

        {confirmDelete && !editing && (
          <div className="flex items-center justify-between gap-2 rounded-md border border-red-200 bg-red-50/80 px-3 py-2 text-xs text-red-900">
            <span>确认删除事项「{item.title}」？</span>
            <div className="flex items-center gap-1.5 shrink-0">
              <Button
                variant="ghost"
                size="xxs"
                onClick={() => setConfirmDelete(false)}
                disabled={saving}
              >
                取消
              </Button>
              <Button
                variant="destructive"
                size="xxs"
                onClick={() => void handleDelete()}
                disabled={saving}
              >
                确认删除
              </Button>
            </div>
          </div>
        )}

        {editing && form ? (
          <form onSubmit={(e) => void handleSave(e)} className="space-y-3">
            <div className="space-y-1">
              <label htmlFor="edit-board-title" className="text-xs font-medium text-foreground">
                事项标题 *
              </label>
              <Input
                id="edit-board-title"
                value={form.title}
                onChange={(e) => setForm((prev) => prev && { ...prev, title: e.target.value })}
                disabled={saving}
                required
              />
            </div>

            <div className="space-y-1">
              <label htmlFor="edit-board-desc" className="text-xs font-medium text-foreground">
                事项说明 *
              </label>
              <Textarea
                id="edit-board-desc"
                value={form.description}
                onChange={(e) =>
                  setForm((prev) => prev && { ...prev, description: e.target.value })
                }
                rows={4}
                disabled={saving}
                required
              />
            </div>

            <div className="grid grid-cols-2 gap-3">
              <div className="space-y-1">
                <label htmlFor="edit-board-col" className="text-xs font-medium text-foreground">
                  所属列
                </label>
                <select
                  id="edit-board-col"
                  value={form.column}
                  onChange={(e) =>
                    setForm(
                      (prev) => prev && { ...prev, column: e.target.value as BoardColumn }
                    )
                  }
                  disabled={saving}
                  className="flex h-8.5 w-full rounded-md border border-input bg-surface px-2.5 text-xs text-foreground outline-none"
                >
                  {COLUMNS.map((col) => (
                    <option key={col} value={col}>
                      {BOARD_COLUMN_META[col].label}
                    </option>
                  ))}
                </select>
              </div>

              <div className="space-y-1">
                <label
                  htmlFor="edit-board-person"
                  className="text-xs font-medium text-foreground"
                >
                  关联人物
                </label>
                <select
                  id="edit-board-person"
                  value={form.targetPersonId}
                  onChange={(e) =>
                    setForm((prev) => prev && { ...prev, targetPersonId: e.target.value })
                  }
                  disabled={saving}
                  className="flex h-8.5 w-full rounded-md border border-input bg-surface px-2.5 text-xs text-foreground outline-none"
                >
                  <option value="">不指定人物</option>
                  {projectDetail.people.people.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </select>
              </div>
            </div>

            {form.column === 'resolved' && item.column !== 'resolved' && (
              <p className="rounded bg-emerald-50 px-2.5 py-1.5 text-[11px] text-emerald-800">
                移入「已解决」后将自动挂上人工锁定标记，后续 AI 同步不会误将其退回待办。
              </p>
            )}

            <div className="space-y-1">
              <label htmlFor="edit-board-ddl" className="text-xs font-medium text-foreground">
                截止时间 DDL
              </label>
              <Input
                id="edit-board-ddl"
                value={form.deadline}
                onChange={(e) => setForm((prev) => prev && { ...prev, deadline: e.target.value })}
                disabled={saving}
                placeholder="例如：2026-12-25 12:00 前"
              />
            </div>

            <div className="space-y-1">
              <label htmlFor="edit-board-deliv" className="text-xs font-medium text-foreground">
                关联交付草稿
              </label>
              <select
                id="edit-board-deliv"
                value={form.deliverablePath}
                onChange={(e) =>
                  setForm((prev) => prev && { ...prev, deliverablePath: e.target.value })
                }
                disabled={saving}
                className="flex h-8.5 w-full rounded-md border border-input bg-surface px-2.5 text-xs text-foreground outline-none"
              >
                <option value="">无关联草稿</option>
                {projectDetail.deliverables.map((entry) => (
                  <option key={entry.rel_path} value={entry.rel_path}>
                    {entry.rel_path}
                  </option>
                ))}
              </select>
            </div>

            <div className="space-y-1">
              <label htmlFor="edit-board-note" className="text-xs font-medium text-foreground">
                解决说明（选填）
              </label>
              <Textarea
                id="edit-board-note"
                value={form.resolutionNote}
                onChange={(e) =>
                  setForm((prev) => prev && { ...prev, resolutionNote: e.target.value })
                }
                rows={2}
                disabled={saving}
                placeholder="记录结论或无需处理的原因…"
              />
            </div>

            {otherProjects.length > 0 && (
              <div className="space-y-2 rounded-md border border-border bg-muted/30 p-2.5">
                <label className="inline-flex items-center gap-2 text-xs font-medium text-foreground cursor-pointer select-none">
                  <input
                    type="checkbox"
                    checked={form.isCrossProject}
                    onChange={(e) =>
                      setForm(
                        (prev) =>
                          prev && {
                            ...prev,
                            isCrossProject: e.target.checked,
                            crossTargetProjectId:
                              e.target.checked && !prev.crossTargetProjectId
                                ? otherProjects[0].id
                                : prev.crossTargetProjectId,
                          }
                      )
                    }
                    disabled={saving}
                    className="size-3.5 rounded accent-brand"
                  />
                  <span>跨项目归属标记</span>
                </label>
                {form.isCrossProject && (
                  <div className="space-y-2 pt-1">
                    <select
                      aria-label="跨项目目标项目"
                      value={form.crossTargetProjectId}
                      onChange={(e) =>
                        setForm(
                          (prev) => prev && { ...prev, crossTargetProjectId: e.target.value }
                        )
                      }
                      disabled={saving}
                      className="flex h-8 w-full rounded-md border border-input bg-surface px-2.5 text-xs text-foreground outline-none"
                    >
                      {otherProjects.map((p) => (
                        <option key={p.id} value={p.id}>
                          {p.id} · {p.name}
                        </option>
                      ))}
                    </select>
                    <Input
                      value={form.crossReason}
                      onChange={(e) =>
                        setForm((prev) => prev && { ...prev, crossReason: e.target.value })
                      }
                      disabled={saving}
                      placeholder="填写跨项目归属原因"
                    />
                  </div>
                )}
              </div>
            )}

            <div className="flex items-center justify-end gap-2 pt-2">
              <Button
                type="button"
                variant="outline"
                size="xs"
                onClick={() => setEditing(false)}
                disabled={saving}
              >
                取消
              </Button>
              <Button
                type="submit"
                variant="brand"
                size="xs"
                data-testid="save-board-item-btn"
                disabled={saving}
              >
                {saving ? (
                  <Loader2 className="size-3.5 animate-spin" />
                ) : (
                  <Save className="size-3.5" />
                )}
                保存修改
              </Button>
            </div>
          </form>
        ) : (
          <>
            <div className="space-y-2 min-w-0">
              <h3 className="text-sm font-semibold leading-snug text-foreground break-words">
                {item.title}
              </h3>
              <div className="flex min-w-0 flex-wrap gap-1.5 overflow-hidden">
                {person && (
                  <Badge variant="outline" title={`${person.name} · ${person.org}`}>
                    <User className="size-3 shrink-0 text-muted-foreground" />
                    <span className="min-w-0 truncate">
                      {person.name} · {person.org}
                    </span>
                  </Badge>
                )}
                {item.deadline && (
                  <Badge
                    variant="outline"
                    className="border-amber-200/85 bg-amber-50/85 text-amber-800 tabular-nums"
                    title={`DDL ${item.deadline}`}
                  >
                    <CalendarClock className="size-3 shrink-0 text-amber-600" />
                    <span className="min-w-0 truncate">DDL {item.deadline}</span>
                  </Badge>
                )}
              </div>
              <p className="whitespace-pre-wrap text-xs leading-relaxed text-muted-foreground break-words">
                {item.description}
              </p>
            </div>

            {item.resolution_note && (
              <div className="rounded-r-md border border-emerald-200/70 border-l-[3px] border-l-emerald-500/80 bg-emerald-50/45 p-3 text-xs text-foreground space-y-1">
                <div className="text-[11px] font-medium text-emerald-800">解决说明</div>
                <p className="leading-relaxed whitespace-pre-wrap">{item.resolution_note}</p>
              </div>
            )}

            {item.cross_project && (
              <div
                className={cn(
                  'rounded-md border p-3 text-xs text-foreground space-y-2',
                  item.cross_project.transferred
                    ? 'border-emerald-200/80 bg-emerald-50/50'
                    : 'border-indigo-200/90 bg-indigo-50/65'
                )}
              >
                <div className="flex items-center justify-between gap-2">
                  <span
                    className={cn(
                      'inline-flex min-w-0 items-center gap-1.5 font-semibold',
                      item.cross_project.transferred ? 'text-emerald-800' : 'text-indigo-800'
                    )}
                  >
                    <ArrowRightLeft
                      className={cn(
                        'size-3.5 shrink-0',
                        item.cross_project.transferred ? 'text-emerald-600' : 'text-indigo-600'
                      )}
                    />
                    <span className="truncate">
                      跨项目事项 → {item.cross_project.target_project_id}
                    </span>
                  </span>
                  {item.cross_project.transferred && (
                    <Badge variant="success">
                      <CheckCircle2 className="size-3" />
                      <span>已转入</span>
                    </Badge>
                  )}
                </div>
                <p
                  className={cn(
                    'leading-relaxed',
                    item.cross_project.transferred ? 'text-emerald-900/80' : 'text-indigo-950/80'
                  )}
                >
                  {item.cross_project.reason}
                </p>
                {!item.cross_project.transferred && (
                  <Button
                    variant="default"
                    size="xs"
                    disabled={transferring}
                    onClick={() => void handleTransfer()}
                    className="bg-indigo-600 text-white hover:bg-indigo-700"
                  >
                    {transferring ? (
                      <Loader2 className="size-3.5 animate-spin" />
                    ) : (
                      <ArrowRightLeft className="size-3.5" />
                    )}
                    一键转入 {item.cross_project.target_project_id}
                  </Button>
                )}
              </div>
            )}

            {item.deliverable_path && (
              <div className="space-y-1.5">
                <div className="text-[11px] font-semibold text-muted-foreground">关联交付草稿</div>
                <button
                  type="button"
                  title={pathBasename(item.deliverable_path)}
                  onClick={() =>
                    openSidePeek({ kind: 'deliverable', path: item.deliverable_path! })
                  }
                  className="flex w-full items-center justify-between gap-2 rounded-md border border-sky-200/80 bg-sky-50/45 px-3 py-2 text-left text-xs text-slate-800 transition-colors hover:border-sky-300 hover:bg-sky-50/85 cursor-pointer"
                >
                  <span className="inline-flex min-w-0 items-center gap-1.5">
                    <FileCheck2 className="size-3.5 shrink-0 text-brand" />
                    <span className="truncate font-mono">
                      {pathBasename(item.deliverable_path)}
                    </span>
                  </span>
                  <FirewallShieldBadge audit={audit} />
                </button>
              </div>
            )}

            {item.raised_evidence && item.raised_evidence.length > 0 && (
              <div className="space-y-1.5">
                <div className="text-[11px] font-semibold text-muted-foreground">
                  提出依据 ({item.raised_evidence.length})
                </div>
                <div className="space-y-1.5">
                  {item.raised_evidence.map((ev, idx) => (
                    <button
                      key={`raised-${ev.source_path}-${idx}`}
                      type="button"
                      onClick={() =>
                        openSidePeek({
                          kind: 'evidence',
                          sourcePath: ev.source_path,
                          quote: ev.quote,
                        })
                      }
                      className="flex w-full flex-col gap-1 rounded-md border border-border/80 border-l-2 border-l-amber-500/80 bg-muted/20 p-2.5 text-left text-xs text-foreground transition-colors hover:bg-muted/45 cursor-pointer"
                    >
                      <div className="flex items-start gap-1.5">
                        <Quote className="mt-0.5 size-3.5 shrink-0 text-amber-600/80" />
                        <span className="leading-relaxed">“{ev.quote}”</span>
                      </div>
                      <span className="pl-5 font-mono text-[10px] text-muted-foreground">
                        {pathBasename(ev.source_path)}
                      </span>
                    </button>
                  ))}
                </div>
              </div>
            )}

            {item.resolved_evidence && item.resolved_evidence.length > 0 && (
              <div className="space-y-1.5">
                <div className="text-[11px] font-semibold text-muted-foreground">
                  解决依据 ({item.resolved_evidence.length})
                </div>
                <div className="space-y-1.5">
                  {item.resolved_evidence.map((ev, idx) => (
                    <button
                      key={`resolved-${ev.source_path}-${idx}`}
                      type="button"
                      onClick={() =>
                        openSidePeek({
                          kind: 'evidence',
                          sourcePath: ev.source_path,
                          quote: ev.quote,
                        })
                      }
                      className="flex w-full flex-col gap-1 rounded-md border border-border/80 border-l-2 border-l-emerald-500/80 bg-muted/20 p-2.5 text-left text-xs text-foreground transition-colors hover:bg-muted/45 cursor-pointer"
                    >
                      <div className="flex items-start gap-1.5">
                        <Quote className="mt-0.5 size-3.5 shrink-0 text-emerald-600/80" />
                        <span className="leading-relaxed">“{ev.quote}”</span>
                      </div>
                      <span className="pl-5 font-mono text-[10px] text-muted-foreground">
                        {pathBasename(ev.source_path)}
                      </span>
                    </button>
                  ))}
                </div>
              </div>
            )}
          </>
        )}
      </div>
    </div>
  );
}
