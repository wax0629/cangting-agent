import * as React from 'react';
import {
  AlertTriangle,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Copy,
  Eye,
  Loader2,
  Pencil,
  Quote,
  RefreshCw,
  Save,
  ShieldAlert,
  ShieldCheck,
  Trash2,
  XCircle,
} from 'lucide-react';
import { apiClient, isApiError } from '../api/client';
import type {
  BoardColumn,
  BoardItem,
  EvidenceRef,
  FirewallAuditRecord,
  PersonRole,
  ProjectStatus,
  RuleLevel,
  WorkstreamStatus,
} from '../api/types';
import {
  Badge,
  Banner,
  Button,
  FirewallShieldBadge,
  MarkdownContent,
  Textarea,
} from '../components/ui';
import { cn, formatTimestamp, pathBasename } from '../lib/utils';
import { formatErrorMessage, useWorkbench, type SidePeekTarget } from '../store/WorkbenchContext';

export const BOARD_COLUMN_META: Record<
  BoardColumn,
  { label: string; shortLabel: string; description: string }
> = {
  blocked: {
    label: '待核实卡点',
    shortLabel: '卡点',
    description: '还缺关键信息、待内部核定或受外部依赖卡住，暂不能直接推进',
  },
  todo: {
    label: '待推进',
    shortLabel: '待推进',
    description: '前提已具备、动作明确，可直接执行并按截止时间（DDL）推进',
  },
  resolved: {
    label: '已解决',
    shortLabel: '已解决',
    description: '已完成处理，或已被新消息澄清确认无需再做',
  },
};

export const PROJECT_STATUS_LABEL: Record<ProjectStatus, string> = {
  active: '跟进中',
  on_hold: '暂缓',
  closed: '已结项',
};

export const WORKSTREAM_STATUS_META: Record<
  WorkstreamStatus,
  { label: string; variant: 'info' | 'warning' | 'secondary' | 'muted' }
> = {
  active: { label: '推进中', variant: 'secondary' },
  needs_eval: { label: '待评估', variant: 'warning' },
  optional: { label: '可选跟进', variant: 'muted' },
  on_hold: { label: '暂缓', variant: 'muted' },
};

export const PERSON_ROLE_META: Record<
  PersonRole,
  { label: string; badgeVariant: 'info' | 'success' | 'warning' | 'secondary' | 'outline' }
> = {
  client_decision: { label: '业主决策人', badgeVariant: 'secondary' },
  client_tech: { label: '一线技术/执行', badgeVariant: 'secondary' },
  channel_partner: { label: '渠道/合作方', badgeVariant: 'secondary' },
  internal_team: { label: '内部协作', badgeVariant: 'secondary' },
  other: { label: '其他干系人', badgeVariant: 'outline' },
};

export const PERSON_ROLE_OPTIONS: PersonRole[] = [
  'client_decision',
  'client_tech',
  'channel_partner',
  'internal_team',
  'other',
];

export const WORKSTREAM_STATUS_OPTIONS: WorkstreamStatus[] = [
  'active',
  'needs_eval',
  'optional',
  'on_hold',
];

export const PROJECT_STATUS_OPTIONS: ProjectStatus[] = ['active', 'on_hold', 'closed'];

/** Generates a safe, unique identifier that does not collide with existing IDs (case-insensitively). */
export function createUniqueId(prefix: string, existingIds: Iterable<string>): string {
  const taken = new Set<string>();
  for (const id of existingIds) {
    taken.add(id.toLowerCase());
  }
  const baseStamp = Date.now().toString(36).slice(-5);
  let seq = 1;
  while (seq < 10000) {
    const candidate = `${prefix}-${baseStamp}-${seq}`;
    if (!taken.has(candidate.toLowerCase())) {
      return candidate;
    }
    seq += 1;
  }
  return `${prefix}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`;
}

/** Sanitizes a user-provided person ID into a safe path segment. */
export function normalizePersonId(raw: string): string {
  return raw
    .trim()
    .replace(/[\s/\\]+/g, '-')
    .replace(/\.{2,}/g, '-')
    .replace(/^[.-]+|[.-]+$/g, '');
}

/** Formats API 409/validation errors into a human-friendly headline + backend detail pair. */
export function describeApiConflict(
  err: unknown,
  fallbackTitle: string
): { title: string; detail: string } {
  const detail = formatErrorMessage(err);
  if (isApiError(err)) {
    if (err.code === 'evidence_broken') {
      return {
        title: '操作被拦截：会破坏现有原文证据引用（409）',
        detail,
      };
    }
    if (err.code === 'deliverable_referenced') {
      return {
        title: '无法删除草稿：仍被看板事项引用（409）',
        detail,
      };
    }
    if (err.code === 'conflict') {
      return {
        title: '无法保存变更：存在未解除的关联引用（409）',
        detail,
      };
    }
  }
  return { title: fallbackTitle, detail };
}

/** Styled REDLINE / GUIDELINE badge shared across ProjectCardView and PeopleView. */
export function RuleLevelBadge({
  level,
  className,
}: {
  level: RuleLevel;
  className?: string;
}) {
  return level === 'redline' ? (
    <Badge variant="redline" className={cn('mt-0.5 shrink-0', className)}>
      <ShieldAlert className="size-3" />
      <span>REDLINE</span>
    </Badge>
  ) : (
    <Badge variant="secondary" className={cn('mt-0.5 shrink-0', className)}>
      <span>GUIDELINE</span>
    </Badge>
  );
}

export function boardEvidenceTarget(item: BoardItem, index: number): SidePeekTarget {
  const raised = item.raised_evidence ?? [];
  const items = [...raised, ...(item.resolved_evidence ?? [])];
  return {
    kind: 'evidence',
    title: item.title,
    sourcePath: items[index].source_path,
    quote: items[index].quote,
    group: { items, index, raisedCount: raised.length },
  };
}

/** Renders clickable subtle quote triggers that open the exact verbatim highlight in Side Peek. */
export function EvidenceTriggerList({
  evidence,
  label = '查看原话',
  testId,
  compact = false,
  className,
}: {
  evidence?: EvidenceRef[];
  label?: string;
  testId?: string;
  compact?: boolean;
  className?: string;
}) {
  const { openSidePeek } = useWorkbench();
  if (!evidence || evidence.length === 0) return null;

  return (
    <div className={cn('flex min-w-0 flex-wrap items-center gap-1.5 overflow-hidden', className)}>
      {evidence.map((ev, idx) => (
        <button
          key={`${ev.source_path}-${idx}`}
          type="button"
          data-testid={idx === 0 ? testId : undefined}
          title={`${pathBasename(ev.source_path)}：“${ev.quote}”`}
          onClick={(e) => {
            e.stopPropagation();
            openSidePeek({
              kind: 'evidence',
              sourcePath: ev.source_path,
              quote: ev.quote,
              group: { items: evidence, index: idx },
            });
          }}
          className={cn(
            'inline-flex max-w-full min-w-0 items-center gap-1 rounded-md border border-border/80 bg-muted/50 px-1.5 py-0.5 text-[11px] text-muted-foreground transition-colors hover:border-foreground/30 hover:bg-accent hover:text-foreground cursor-pointer',
            compact ? 'max-w-[200px]' : 'max-w-[320px]'
          )}
        >
          <Quote className="size-3 shrink-0 text-amber-600/80" />
          <span className="min-w-0 truncate">
            {evidence.length > 1 ? `${label} ${idx + 1}` : label}
            {!compact && ev.quote ? ` · ${ev.quote}` : ''}
          </span>
        </button>
      ))}
    </div>
  );
}

export function auditNotes(audit?: FirewallAuditRecord | null) {
  return audit?.checks.filter((check) => check.note?.trim()) ?? [];
}

export interface DeliverableAuditEditorProps {
  projectId: string;
  path: string;
  compact?: boolean;
  allowDelete?: boolean;
  onDeleted?: (relPath: string) => void;
  testId?: string;
}

/**
 * Unified deliverable review & editor header + body shared between DocsView and SidePeekDrawer.
 * Supports firewall audit details, one-click pure Markdown copy, instant save, manual re-review,
 * and optional deletion with 409 deliverable_referenced handling.
 */
export function DeliverableAuditEditor({
  projectId,
  path,
  compact = false,
  allowDelete = false,
  onDeleted,
  testId,
}: DeliverableAuditEditorProps) {
  const {
    projectDetail,
    refreshVersion,
    saveProjectDoc,
    deleteProjectDoc,
    reviewDeliverable,
    pushToast,
  } = useWorkbench();

  const [serverContent, setServerContent] = React.useState('');
  const [draft, setDraft] = React.useState('');
  const [audit, setAudit] = React.useState<FirewallAuditRecord | null>(null);
  const [editing, setEditing] = React.useState(false);
  const [loading, setLoading] = React.useState(true);
  const [saving, setSaving] = React.useState(false);
  const [reviewing, setReviewing] = React.useState(false);
  const [deleting, setDeleting] = React.useState(false);
  const [confirmDelete, setConfirmDelete] = React.useState(false);
  const [copied, setCopied] = React.useState(false);
  const [editedPendingReview, setEditedPendingReview] = React.useState(false);
  const [checksExpanded, setChecksExpanded] = React.useState(false);
  const [loadError, setLoadError] = React.useState<string | null>(null);
  const [actionError, setActionError] = React.useState<{ title: string; detail: string } | null>(
    null
  );
  const [staleNotice, setStaleNotice] = React.useState(false);

  const mountedRef = React.useRef(true);
  const loadedKeyRef = React.useRef<string | null>(null);
  const activeDocKeyRef = React.useRef(`${projectId}::${path}`);
  activeDocKeyRef.current = `${projectId}::${path}`;
  const serverContentRef = React.useRef('');
  const copyTimerRef = React.useRef<ReturnType<typeof setTimeout> | null>(null);
  const isDirty = editing && draft !== serverContent;
  const isDirtyRef = React.useRef(isDirty);
  isDirtyRef.current = isDirty;

  React.useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      if (copyTimerRef.current !== null) {
        clearTimeout(copyTimerRef.current);
      }
    };
  }, []);

  React.useEffect(() => {
    let active = true;
    const controller = new AbortController();
    const docKey = `${projectId}::${path}`;
    const isTargetChange = loadedKeyRef.current !== docKey;

    if (isTargetChange) {
      setLoading(true);
      setLoadError(null);
      setActionError(null);
      setEditing(false);
      setSaving(false);
      setReviewing(false);
      setDeleting(false);
      setCopied(false);
      if (copyTimerRef.current !== null) {
        clearTimeout(copyTimerRef.current);
        copyTimerRef.current = null;
      }
      setConfirmDelete(false);
      setEditedPendingReview(false);
      setStaleNotice(false);
      setChecksExpanded(false);
    }

    void apiClient
      .getProjectDoc(projectId, path, { signal: controller.signal })
      .then((res) => {
        if (!active) return;
        const changedOnServer = res.content !== serverContentRef.current;
        loadedKeyRef.current = docKey;
        serverContentRef.current = res.content;
        setServerContent(res.content);
        setAudit(res.latest_audit);
        if (res.latest_audit && !res.latest_audit.passed) {
          setChecksExpanded(true);
        }
        if (res.latest_audit) {
          setEditedPendingReview(false);
        }
        if (isTargetChange || !isDirtyRef.current) {
          setDraft(res.content);
          setStaleNotice(false);
        } else if (changedOnServer) {
          setStaleNotice(true);
        }
        setLoadError(null);
        setLoading(false);
      })
      .catch((err) => {
        if (!active || controller.signal.aborted) return;
        setLoadError(formatErrorMessage(err));
        setLoading(false);
      });

    return () => {
      active = false;
      controller.abort();
    };
  }, [projectId, path, refreshVersion]);

  const recipientBucket = React.useMemo(() => {
    const parts = path.split('/');
    return parts.length >= 3 ? parts[1] : '';
  }, [path]);

  const recipientPerson = React.useMemo(
    () =>
      recipientBucket && recipientBucket !== '_shared'
        ? projectDetail?.people.people.find((p) => p.id === recipientBucket) ?? null
        : null,
    [projectDetail?.people.people, recipientBucket]
  );

  const handleCopyPureMarkdown = async () => {
    const textToCopy = editing ? draft : serverContent;
    if (!navigator.clipboard || typeof navigator.clipboard.writeText !== 'function') {
      pushToast({ tone: 'error', title: '当前环境不支持自动复制，请手动选中复制' });
      return;
    }
    try {
      await navigator.clipboard.writeText(textToCopy);
      setCopied(true);
      if (copyTimerRef.current !== null) {
        clearTimeout(copyTimerRef.current);
      }
      copyTimerRef.current = setTimeout(() => {
        copyTimerRef.current = null;
        setCopied(false);
      }, 1600);
      pushToast({ tone: 'success', title: '已复制纯净 Markdown 正文' });
    } catch {
      pushToast({ tone: 'error', title: '复制失败，请手动选中复制' });
    }
  };

  const handleSave = async () => {
    if (!draft.trim()) {
      setActionError({ title: '保存失败', detail: '交付草稿正文不能为空。' });
      return;
    }
    const targetKey = `${projectId}::${path}`;
    const submittedDraft = draft;
    setSaving(true);
    setActionError(null);
    try {
      const res = await saveProjectDoc(path, submittedDraft, { projectId });
      if (!mountedRef.current || activeDocKeyRef.current !== targetKey) return;
      serverContentRef.current = res.content;
      setServerContent(res.content);
      setDraft(res.content);
      setAudit(res.latest_audit);
      setEditing(false);
      setStaleNotice(false);
      if (!res.latest_audit) {
        setEditedPendingReview(true);
      }
      pushToast({
        tone: 'success',
        title: '已保存草稿修改',
        description: res.latest_audit
          ? '内容未变动，原审校结论仍有效'
          : '内容已更新，建议点击「重新过审」复核合规边界',
      });
    } catch (err) {
      if (!mountedRef.current || activeDocKeyRef.current !== targetKey) return;
      setActionError(describeApiConflict(err, '保存草稿失败'));
    } finally {
      if (mountedRef.current && activeDocKeyRef.current === targetKey) {
        setSaving(false);
      }
    }
  };

  const handleReview = async () => {
    if (isDirty) {
      setActionError({
        title: '请先保存修改',
        detail: '当前存在未保存的草稿编辑，请先点击「保存修改」后再发起防火墙重新过审。',
      });
      return;
    }
    const targetKey = `${projectId}::${path}`;
    setReviewing(true);
    setActionError(null);
    try {
      const res = await reviewDeliverable(path, { projectId });
      if (res.stale || !mountedRef.current || activeDocKeyRef.current !== targetKey) return;
      setAudit(res.audit);
      setEditedPendingReview(false);
      setChecksExpanded(!res.audit.passed);
      pushToast({
        tone: res.audit.passed ? 'success' : 'warning',
        title: res.audit.passed ? '防火墙审校已通过' : '防火墙审校拦截：发现合规风险',
        description: pathBasename(path),
      });
    } catch (err) {
      if (!mountedRef.current || activeDocKeyRef.current !== targetKey) return;
      setActionError({
        title: '防火墙重新过审失败',
        detail: formatErrorMessage(err),
      });
    } finally {
      if (mountedRef.current && activeDocKeyRef.current === targetKey) {
        setReviewing(false);
      }
    }
  };

  const handleDelete = async () => {
    const targetKey = `${projectId}::${path}`;
    setDeleting(true);
    setActionError(null);
    try {
      await deleteProjectDoc(path, { projectId });
      if (mountedRef.current && activeDocKeyRef.current === targetKey) {
        setConfirmDelete(false);
      }
      pushToast({
        tone: 'success',
        title: '已删除交付草稿',
        description: pathBasename(path),
      });
      onDeleted?.(path);
    } catch (err) {
      if (!mountedRef.current || activeDocKeyRef.current !== targetKey) return;
      setConfirmDelete(false);
      const formatted = describeApiConflict(err, '删除草稿失败');
      setActionError(formatted);
      pushToast({
        tone: 'error',
        title: formatted.title,
        description: formatted.detail,
      });
    } finally {
      if (mountedRef.current && activeDocKeyRef.current === targetKey) {
        setDeleting(false);
      }
    }
  };

  if (loading) {
    return (
      <div
        data-testid={testId}
        className="flex items-center justify-center gap-2 py-12 text-xs text-muted-foreground"
      >
        <Loader2 className="size-4 animate-spin" />
        <span>正在加载交付草稿…</span>
      </div>
    );
  }

  if (loadError) {
    return (
      <div data-testid={testId} className="p-4">
        <Banner tone="error" title="无法读取交付草稿" description={loadError} />
      </div>
    );
  }

  const failedChecks = audit ? audit.checks.filter((c) => !c.passed) : [];
  const passedChecksCount = audit ? audit.checks.filter((c) => c.passed).length : 0;
  const notes = auditNotes(audit);

  return (
    <div className="flex h-full min-h-0 flex-col" data-testid={testId}>
      <div
        data-testid="deliverable-audit-header"
        className="max-h-[60%] shrink-0 space-y-2 overflow-y-auto border-b border-border bg-muted/35 px-4 py-3 workbench-scroll"
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 flex-wrap items-center gap-1.5">
            {recipientPerson ? (
              <Badge variant="outline" title={`接收人：${recipientPerson.name}`}>
                接收人：{recipientPerson.name}
              </Badge>
            ) : recipientBucket === '_shared' ? (
              <Badge variant="outline" title="公共共享 (_shared)">公共共享 (_shared)</Badge>
            ) : null}
            {!audit && !isDirty && <FirewallShieldBadge audit={null} />}
            {isDirty ? (
              <span className="text-[11px] text-amber-800">未保存修改 · 待审校</span>
            ) : audit?.checked_at ? (
              <span className="text-[11px] text-muted-foreground tabular-nums">
                审校于 {formatTimestamp(audit.checked_at)}
              </span>
            ) : null}
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            <Button
              variant="outline"
              size="xs"
              data-testid="copy-deliverable-btn"
              title="仅复制 Markdown 正文，不含审校信息"
              onClick={() => void handleCopyPureMarkdown()}
            >
              {copied ? (
                <Check className="size-3.5 text-emerald-600" />
              ) : (
                <Copy className="size-3.5" />
              )}
              <span>{copied ? '已复制正文' : '一键复制正文'}</span>
            </Button>

            {editing ? (
              <>
                <Button
                  variant="ghost"
                  size="xs"
                  onClick={() => {
                    setDraft(serverContent);
                    setEditing(false);
                    setStaleNotice(false);
                    setActionError(null);
                  }}
                  disabled={saving}
                >
                  <Eye className="size-3.5" />
                  取消
                </Button>
                <Button
                  variant="brand"
                  size="xs"
                  data-testid="save-deliverable-btn"
                  onClick={() => void handleSave()}
                  disabled={saving}
                >
                  {saving ? (
                    <Loader2 className="size-3.5 animate-spin" />
                  ) : (
                    <Save className="size-3.5" />
                  )}
                  {saving ? '保存中…' : '保存修改'}
                </Button>
              </>
            ) : (
              <Button
                variant="outline"
                size="xs"
                data-testid="edit-deliverable-btn"
                onClick={() => {
                  setDraft(serverContent);
                  setChecksExpanded(false);
                  setEditing(true);
                  setActionError(null);
                }}
                disabled={reviewing || deleting}
              >
                <Pencil className="size-3.5" />
                编辑
              </Button>
            )}

            <Button
              variant={audit && !audit.passed ? 'destructive' : 'secondary'}
              size="xs"
              data-testid="review-deliverable-btn"
              onClick={() => void handleReview()}
              disabled={reviewing || saving || deleting || isDirty}
              title={isDirty ? '请先保存修改后再重新过审' : '调用独立防火墙重新审校该草稿'}
            >
              {reviewing ? (
                <Loader2 className="size-3.5 animate-spin" />
              ) : (
                <ShieldCheck className="size-3.5" />
              )}
              {reviewing ? '审校中…' : '重新过审'}
            </Button>

            {allowDelete && !confirmDelete && (
              <Button
                variant="ghost"
                size="xs"
                data-testid="delete-deliverable-btn"
                className="text-muted-foreground hover:text-red-700 hover:bg-red-50"
                onClick={() => {
                  setConfirmDelete(true);
                  setActionError(null);
                }}
                disabled={saving || reviewing || deleting}
              >
                <Trash2 className="size-3.5" />
                删除
              </Button>
            )}
          </div>
        </div>

        {confirmDelete && (
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-red-200 bg-red-50/80 px-3 py-2 text-xs text-red-900">
            <span>确认删除草稿「{pathBasename(path)}」？若仍关联看板事项，需先解除关联。</span>
            <div className="flex items-center gap-1.5">
              <Button
                variant="ghost"
                size="xxs"
                onClick={() => setConfirmDelete(false)}
                disabled={deleting}
              >
                取消
              </Button>
              <Button
                variant="destructive"
                size="xxs"
                data-testid="confirm-delete-deliverable-btn"
                onClick={() => void handleDelete()}
                disabled={deleting}
              >
                {deleting && <Loader2 className="size-3 animate-spin" />}
                确认删除
              </Button>
            </div>
          </div>
        )}

        {(isDirty || editedPendingReview || !audit) && (
          <div
            data-testid="deliverable-pending-review-notice"
            className="flex items-center gap-2 rounded-md border border-amber-200 bg-amber-50/80 px-2.5 py-1.5 text-[11px] text-amber-900"
          >
            <AlertTriangle className="size-3.5 shrink-0 text-amber-600" />
            <span>
              {isDirty
                ? '草稿有未保存修改；点击「保存修改」可立即秒存，保存后请点击「重新过审」。'
                : editedPendingReview
                  ? '人工修改后原审校签章已失效，对外发送前建议点击「重新过审」。'
                  : '该草稿尚未完成防火墙审校，对外发送前建议点击「重新过审」。'}
            </span>
          </div>
        )}

        {audit && (
          <div
            data-testid="deliverable-audit-summary"
            className={cn(
              'rounded-md border px-2.5 py-2 text-xs',
              isDirty
                ? 'border-slate-200 bg-slate-50/80 text-slate-700'
                : audit.passed
                  ? 'border-emerald-200 bg-emerald-50/60 text-emerald-950'
                  : 'border-red-200 bg-red-50/75 text-red-950'
            )}
          >
            <div className="flex items-center justify-between gap-2">
              <div className="flex min-w-0 items-center gap-1.5 font-medium">
                {isDirty ? (
                  <AlertTriangle className="size-3.5 shrink-0 text-amber-600" />
                ) : audit.passed ? (
                  <CheckCircle2 className="size-3.5 shrink-0 text-emerald-600" />
                ) : (
                  <XCircle className="size-3.5 shrink-0 text-red-600" />
                )}
                <span className="wrap-anywhere">
                  {isDirty
                    ? '上一已保存版本审校记录'
                    : audit.passed
                      ? `防火墙审校通过 · ${passedChecksCount}/${audit.checks.length} 项`
                      : `防火墙拦截：发现 ${failedChecks.length || 1} 项红线/合规违规`}
                </span>
              </div>

              {audit.checks.length > 0 && (
                <button
                  type="button"
                  aria-expanded={checksExpanded}
                  onClick={() => setChecksExpanded((prev) => !prev)}
                  className="inline-flex shrink-0 items-center gap-0.5 text-[11px] font-medium underline-offset-2 hover:underline cursor-pointer"
                >
                  <span>{checksExpanded ? '收起明细' : '查看明细'}</span>
                  {checksExpanded ? (
                    <ChevronUp className="size-3" />
                  ) : (
                    <ChevronDown className="size-3" />
                  )}
                </button>
              )}
            </div>

            {audit.auto_revised_note && (!isDirty || checksExpanded) && (
              <p className="mt-1 text-[11px] opacity-85">
                自愈说明：{audit.auto_revised_note}
              </p>
            )}

            {checksExpanded && audit.checks.length > 0 && (
              <ul
                data-testid="deliverable-audit-checks"
                className="mt-2 space-y-1.5 border-t border-current/10 pt-2"
              >
                {audit.checks.map((chk, idx) => (
                  <li
                    key={`${chk.rule_id}-${idx}`}
                    className={cn(
                      'rounded px-2 py-1 text-[11px] leading-relaxed',
                      chk.passed
                        ? 'bg-white/70 text-slate-800'
                        : 'border border-red-200 bg-white text-red-900'
                    )}
                  >
                    <div className="flex items-start gap-1.5">
                      {chk.passed ? (
                        <CheckCircle2 className="mt-0.5 size-3 shrink-0 text-emerald-600" />
                      ) : (
                        <XCircle className="mt-0.5 size-3 shrink-0 text-red-600" />
                      )}
                      <div className="min-w-0 flex-1">
                        <span className="font-mono text-[10px] text-muted-foreground mr-1.5">
                          [{chk.rule_id}]
                        </span>
                        <span className="font-medium">{chk.rule_summary}</span>
                        {chk.note && (
                          <div className="mt-0.5 text-[11px] text-muted-foreground break-words">
                            {chk.note}
                          </div>
                        )}
                      </div>
                    </div>
                  </li>
                ))}
              </ul>
            )}
          </div>
        )}

        {!isDirty && !checksExpanded && notes.length > 0 && (
          <div
            data-testid="deliverable-audit-notes"
            className="rounded-md border border-amber-200 bg-amber-50/80 px-2.5 py-2 text-xs leading-relaxed text-amber-900"
          >
            <div className="flex items-center gap-1.5 font-medium">
              <AlertTriangle className="size-3.5" />
              审校备注 · 仅供内部核对
            </div>
            {notes.map((check, idx) => (
              <p key={`${check.rule_id}-${idx}`} className="mt-1 whitespace-pre-wrap wrap-anywhere">
                {check.note}
              </p>
            ))}
          </div>
        )}

        {actionError && (
          <Banner
            tone="error"
            title={actionError.title}
            description={actionError.detail}
          />
        )}

        {staleNotice && (
          <Banner
            tone="warning"
            title="草稿已在后台更新"
            description="为避免覆盖你未保存的编辑，暂未自动覆盖当前编辑框。"
          >
            <Button
              variant="outline"
              size="xxs"
              className="mt-1.5"
              onClick={() => {
                setDraft(serverContent);
                setStaleNotice(false);
              }}
            >
              <RefreshCw className="size-3" />
              载入最新版本
            </Button>
          </Banner>
        )}
      </div>

      <div
        className={cn(
          'min-h-0 flex-1 overflow-auto workbench-scroll',
          compact ? 'p-4' : 'p-5'
        )}
      >
        {editing ? (
          <Textarea
            aria-label="交付草稿 Markdown 正文"
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            disabled={saving}
            readOnly={saving}
            className="min-h-[360px] h-full font-mono text-xs leading-relaxed resize-none"
            placeholder="请输入待发沟通正文…"
          />
        ) : serverContent.trim().length > 0 ? (
          <MarkdownContent content={serverContent} />
        ) : (
          <div className="rounded-lg border border-dashed border-border p-6 text-center text-xs text-muted-foreground">
            草稿内容为空，点击「编辑」补充正文。
          </div>
        )}
      </div>
    </div>
  );
}
