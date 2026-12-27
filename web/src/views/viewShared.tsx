import * as React from 'react';
import {
  AlertTriangle,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Copy,
  Eye,
  FileDiff,
  FileText,
  Loader2,
  Pencil,
  Quote,
  RefreshCw,
  Save,
  Shield,
  ShieldAlert,
  ShieldCheck,
  Sparkles,
  Trash2,
  XCircle,
} from 'lucide-react';
import { apiClient, isApiError } from '../api/client';
import type {
  BoardColumn,
  EvidenceRef,
  FirewallAuditRecord,
  PersonRole,
  ProjectStatus,
  RuleLevel,
  WorkstreamStatus,
} from '../api/types';
import {
  AiDiffView,
  Badge,
  Banner,
  Button,
  FirewallShieldBadge,
  MarkdownContent,
  Textarea,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '../components/ui';
import type { AiFileDiff } from '../lib/aiDiff';
import { buildDeliverableContext } from '../lib/copilotContext';
import { cn, formatTimestamp, pathBasename } from '../lib/utils';
import { formatErrorMessage, useWorkbenchCore } from '../store/WorkbenchContext';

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
    description: '前提已具备、动作明确，可直接执行并按截止时间推进',
  },
  resolved: {
    label: '已解决',
    shortLabel: '已解决',
    description: '已完成处理，或已被新消息澄清确认无需再做',
  },
};

/** Replaces leaked backend status/enum identifiers in read-only prose with plain Chinese labels. */
export function humanizeBusinessText(text: string): string {
  if (!text) return text;
  return text
    .replace(/暂缓\s*[（(]\s*`?on_hold`?\s*[）)]/gi, '暂缓')
    .replace(/(?:待(?:内部研发)?评估)\s*[（(]\s*`?needs?_eval`?\s*[）)]/gi, (m) =>
      m.replace(/\s*[（(]\s*`?needs?_eval`?\s*[）)]/i, '')
    )
    .replace(/推进中\s*[（(]\s*`?active`?\s*[）)]/gi, '推进中')
    .replace(/(?:可选跟进|独立选配)\s*[（(]\s*`?optional`?\s*[）)]/gi, (m) =>
      m.replace(/\s*[（(]\s*`?optional`?\s*[）)]/i, '')
    )
    .replace(/([（(])\s*`?active`?(\s*[，,、；;）)])/gi, '$1推进中$2')
    .replace(/([（(])\s*`?needs?_eval`?(\s*[，,、；;）)])/gi, '$1待评估$2')
    .replace(/([（(])\s*`?on_hold`?(\s*[，,、；;）)])/gi, '$1暂缓$2')
    .replace(/([（(])\s*`?optional`?(\s*[，,、；;）)])/gi, '$1可选跟进$2')
    .replace(/`needs?_eval`|\bneeds?_eval\b/gi, '待评估')
    .replace(/`on_hold`|\bon_hold\b/gi, '暂缓')
    .replace(/`in_progress`|\bin_progress\b/gi, '推进中')
    .replace(/`cross_project`|\bcross_project\b/gi, '跨项目')
    .replace(/`pending_transfer`|\bpending_transfer\b/gi, '待转出')
    .replace(/`resolved_by_user`|\bresolved_by_user\b/gi, '人工已锁定')
    .replace(/`active`/gi, '推进中')
    .replace(/`optional`/gi, '可选跟进');
}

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
    if (err.code === 'version_conflict') {
      return {
        title: '内容已被后台更新（409）',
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

/** Compact icon-only REDLINE / GUIDELINE indicator shared across ProjectCardView and PeopleView. */
export function RuleLevelBadge({
  level,
  className,
}: {
  level: RuleLevel;
  className?: string;
}) {
  const isRedline = level === 'redline';
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <span
          data-slot="badge"
          aria-label={isRedline ? '硬红线' : '沟通准则'}
          className={cn(
            'mt-0.5 inline-flex size-5 shrink-0 items-center justify-center rounded-md cursor-default',
            isRedline
              ? 'bg-red-500/10 text-red-600'
              : 'bg-muted text-muted-foreground',
            className
          )}
        >
          {isRedline ? (
            <ShieldAlert className="size-3.5" aria-hidden="true" />
          ) : (
            <Shield className="size-3.5" aria-hidden="true" />
          )}
          <span className="sr-only">{isRedline ? 'REDLINE' : 'GUIDELINE'}</span>
        </span>
      </TooltipTrigger>
      <TooltipContent side="top">
        {isRedline ? '硬红线 · 对外沟通严禁触碰' : '沟通准则 · 建议遵循'}
      </TooltipContent>
    </Tooltip>
  );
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
  const { openSidePeek } = useWorkbenchCore();
  if (!evidence || evidence.length === 0) return null;

  return (
    <div className={cn('flex min-w-0 flex-wrap items-center gap-1 overflow-hidden', className)}>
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
            });
          }}
          className={cn(
            'inline-flex max-w-full min-w-0 items-center gap-1 rounded px-1.5 py-0.5 text-[11px] text-muted-foreground transition-colors hover:bg-accent hover:text-foreground cursor-pointer',
            compact ? 'max-w-[200px]' : 'max-w-[320px]'
          )}
        >
          <Quote className="size-2.5 shrink-0 text-muted-foreground/75" />
          <span className="min-w-0 truncate">
            {evidence.length > 1 ? `${label} ${idx + 1}` : label}
            {!compact && ev.quote ? ` · ${ev.quote}` : ''}
          </span>
        </button>
      ))}
    </div>
  );
}

export interface DeliverableAuditEditorProps {
  projectId: string;
  path: string;
  aiDiff?: AiFileDiff;
  compact?: boolean;
  allowDelete?: boolean;
  deletedOnServer?: boolean;
  onDeleted?: (relPath: string) => void;
  onAbandonDeleted?: () => void;
  onDirtyChange?: (dirty: boolean) => void;
  testId?: string;
}

/**
 * Unified deliverable review & editor header + body shared between DocsView and SidePeekDrawer.
 * Supports AI diff inspection, firewall audit details, one-click pure Markdown copy, instant save,
 * manual re-review, and optional deletion with 409 deliverable_referenced handling.
 */
export function DeliverableAuditEditor({
  projectId,
  path,
  aiDiff,
  compact = false,
  allowDelete = false,
  deletedOnServer = false,
  onDeleted,
  onAbandonDeleted,
  onDirtyChange,
  testId,
}: DeliverableAuditEditorProps) {
  const {
    projectDetail,
    refreshVersion,
    saveProjectDoc,
    deleteProjectDoc,
    reviewDeliverable,
    attachCopilotContext,
    pushToast,
  } = useWorkbenchCore();

  const [serverContent, setServerContent] = React.useState('');
  const [serverVersion, setServerVersion] = React.useState('');
  const [draft, setDraft] = React.useState('');
  const [audit, setAudit] = React.useState<FirewallAuditRecord | null>(null);
  const [editing, setEditing] = React.useState(false);
  const [viewMode, setViewMode] = React.useState<'diff' | 'full'>(aiDiff ? 'diff' : 'full');

  React.useEffect(() => {
    setViewMode(aiDiff ? 'diff' : 'full');
  }, [aiDiff, path, projectId]);
  const [loading, setLoading] = React.useState(true);
  const [saving, setSaving] = React.useState(false);
  const [reviewing, setReviewing] = React.useState(false);
  const [syncingAfterReview, setSyncingAfterReview] = React.useState(false);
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
  const serverVersionRef = React.useRef('');
  const editBaseVersionRef = React.useRef('');
  const docFetchSeqRef = React.useRef(0);
  const docAbortRef = React.useRef<AbortController | null>(null);
  const copyTimerRef = React.useRef<ReturnType<typeof setTimeout> | null>(null);
  const isDirty = editing && draft !== serverContent;
  const isDirtyRef = React.useRef(isDirty);
  isDirtyRef.current = isDirty;

  React.useEffect(() => {
    onDirtyChange?.(isDirty);
  }, [isDirty, onDirtyChange]);

  React.useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      onDirtyChange?.(false);
      docAbortRef.current?.abort();
      if (copyTimerRef.current !== null) {
        clearTimeout(copyTimerRef.current);
      }
    };
  }, [onDirtyChange]);

  const fetchLatestDoc = React.useCallback(
    async (options: { isTargetChange?: boolean; expectedAuditFallback?: FirewallAuditRecord | null } = {}) => {
      const targetKey = `${projectId}::${path}`;
      docAbortRef.current?.abort();
      const controller = new AbortController();
      docAbortRef.current = controller;
      docFetchSeqRef.current += 1;
      const seq = docFetchSeqRef.current;

      const res = await apiClient.getProjectDoc(projectId, path, { signal: controller.signal });
      if (
        !mountedRef.current ||
        controller.signal.aborted ||
        seq !== docFetchSeqRef.current ||
        activeDocKeyRef.current !== targetKey
      ) {
        return null;
      }

      const changedOnServer = res.content !== serverContentRef.current;
      loadedKeyRef.current = targetKey;
      serverContentRef.current = res.content;
      serverVersionRef.current = res.version ?? '';
      setServerContent(res.content);
      setServerVersion(res.version ?? '');
      const resolvedAudit = res.latest_audit ?? options.expectedAuditFallback ?? null;
      setAudit(resolvedAudit);
      if (resolvedAudit && (!resolvedAudit.passed || resolvedAudit.stale)) {
        setChecksExpanded(true);
      }
      if (resolvedAudit) {
        setEditedPendingReview(false);
      }
      if (options.isTargetChange || !isDirtyRef.current) {
        editBaseVersionRef.current = res.version ?? '';
        setDraft(res.content);
        setStaleNotice(false);
      } else if (changedOnServer) {
        setStaleNotice(true);
      }
      setLoadError(null);
      setLoading(false);
      return res;
    },
    [path, projectId]
  );

  React.useEffect(() => {
    const docKey = `${projectId}::${path}`;
    const isTargetChange = loadedKeyRef.current !== docKey;
    if (deletedOnServer && !isTargetChange && isDirtyRef.current) {
      return;
    }

    if (isTargetChange) {
      setLoading(true);
      setLoadError(null);
      setActionError(null);
      setEditing(false);
      setSaving(false);
      setReviewing(false);
      setSyncingAfterReview(false);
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
      serverVersionRef.current = '';
      editBaseVersionRef.current = '';
      setServerVersion('');
    }

    const reqSeq = docFetchSeqRef.current + 1;
    void fetchLatestDoc({ isTargetChange }).catch((err) => {
      if (!mountedRef.current || docFetchSeqRef.current !== reqSeq || activeDocKeyRef.current !== docKey) {
        return;
      }
      if (err instanceof DOMException && err.name === 'AbortError') return;
      if (isDirtyRef.current) {
        return;
      }
      setLoadError(formatErrorMessage(err));
      setLoading(false);
    });

    return () => {
      docAbortRef.current?.abort();
    };
  }, [deletedOnServer, fetchLatestDoc, path, projectId, refreshVersion]);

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
      pushToast({ tone: 'success', title: '已复制正文' });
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
      const res = await saveProjectDoc(path, submittedDraft, {
        projectId,
        expectedVersion: editBaseVersionRef.current || undefined,
      });
      if (!mountedRef.current || activeDocKeyRef.current !== targetKey) return;
      serverContentRef.current = res.content;
      serverVersionRef.current = res.version ?? '';
      editBaseVersionRef.current = res.version ?? '';
      setServerContent(res.content);
      setServerVersion(res.version ?? '');
      setDraft(res.content);
      setAudit(res.latest_audit);
      setEditing(false);
      setStaleNotice(false);
      if (!res.latest_audit || res.latest_audit.stale) {
        setEditedPendingReview(true);
      }
      pushToast({
        tone: 'success',
        title: '已保存草稿修改',
        description:
          res.latest_audit && !res.latest_audit.stale
            ? '内容未变动，原审校结论仍有效'
            : '内容或适用规则已更新，建议点击「重新过审」复核合规边界',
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
      const reviewedVersion = res.content_version || res.audit.content_version || '';
      if (reviewedVersion && serverVersionRef.current && reviewedVersion !== serverVersionRef.current) {
        // The server reviewed a newer body than currently displayed; fetch the matching body through
        // the single sequenced loader before exposing the pass badge or allowing one-click copy.
        setSyncingAfterReview(true);
        try {
          const latestDoc = await fetchLatestDoc({ expectedAuditFallback: res.audit });
          if (!latestDoc || !mountedRef.current || activeDocKeyRef.current !== targetKey) return;
          setEditedPendingReview(false);
          setStaleNotice(false);
          const effectiveAfterSync = latestDoc.latest_audit ?? res.audit;
          setChecksExpanded(
            !effectiveAfterSync.passed ||
              Boolean(effectiveAfterSync.stale) ||
              effectiveAfterSync.checks.some((c) => Boolean(c.note))
          );
          pushToast({
            tone: effectiveAfterSync.passed && !effectiveAfterSync.stale ? 'success' : 'warning',
            title:
              effectiveAfterSync.passed && !effectiveAfterSync.stale
                ? '已同步最新正文，防火墙审校通过'
                : '草稿或适用规则有变动，请核查最新状态',
            description: pathBasename(path),
          });
        } catch {
          if (!mountedRef.current || activeDocKeyRef.current !== targetKey) return;
          setAudit({
            ...res.audit,
            stale: true,
            stale_reason: '草稿正文在后台发生了更新，请刷新同步最新正文后再复制发送',
          });
        } finally {
          if (mountedRef.current && activeDocKeyRef.current === targetKey) {
            setSyncingAfterReview(false);
          }
        }
        return;
      }
      setAudit(res.audit);
      setEditedPendingReview(false);
      setChecksExpanded(!res.audit.passed || Boolean(res.audit.stale) || res.audit.checks.some((c) => Boolean(c.note)));
      pushToast({
        tone: res.audit.passed && !res.audit.stale ? 'success' : 'warning',
        title: res.audit.passed && !res.audit.stale ? '防火墙审校已通过' : '防火墙审校拦截：发现合规风险',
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

  const versionMismatched = Boolean(
    audit?.content_version && serverVersion && audit.content_version !== serverVersion
  );
  const effectiveAudit: FirewallAuditRecord | null = audit
    ? versionMismatched || syncingAfterReview
      ? {
          ...audit,
          stale: true,
          stale_reason: syncingAfterReview
            ? '正在同步与审校结果对应的最新草稿正文，请稍候…'
            : '当前展示的正文版本与最近审校版本不一致，请刷新或重新过审',
        }
      : audit
    : null;
  const auditIsStale = Boolean(effectiveAudit?.stale);
  const copyBlockedByReviewSync = reviewing || syncingAfterReview || versionMismatched;
  const copilotAuditForContext: FirewallAuditRecord | undefined = effectiveAudit
    ? isDirty || editedPendingReview
      ? { ...effectiveAudit, stale: true }
      : effectiveAudit
    : undefined;
  const failedChecks = effectiveAudit ? effectiveAudit.checks.filter((c) => !c.passed) : [];
  const passedChecksCount = effectiveAudit
    ? effectiveAudit.checks.filter((c) => c.passed).length
    : 0;

  return (
    <div className="flex h-full min-h-0 flex-col" data-testid={testId}>
      <div
        data-testid="deliverable-audit-header"
        className="shrink-0 space-y-2 border-b border-border/80 bg-white px-4 py-2.5"
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 flex-wrap items-center gap-1.5">
            {recipientPerson ? (
              <Badge variant="outline" title={`接收人：${recipientPerson.name}`}>
                接收人：{recipientPerson.name}
              </Badge>
            ) : recipientBucket === '_shared' ? (
              <Badge variant="outline" title="公共共享">公共共享</Badge>
            ) : null}
            {(isDirty || !effectiveAudit || !effectiveAudit.passed || auditIsStale) && (
              <FirewallShieldBadge audit={isDirty ? null : effectiveAudit} />
            )}
            {isDirty ? (
              <span className="text-[11px] text-amber-800">未保存修改 · 待审校</span>
            ) : effectiveAudit?.checked_at ? (
              <span className="text-[11px] text-muted-foreground tabular-nums">
                审校于 {formatTimestamp(effectiveAudit.checked_at)}
              </span>
            ) : null}
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            <Button
              variant="outline"
              size="xs"
              data-testid="copy-deliverable-btn"
              disabled={copyBlockedByReviewSync}
              title={
                copyBlockedByReviewSync
                  ? '正在核对或同步最新审校正文，完成后可复制'
                  : '复制纯净正文，可直接粘贴发送'
              }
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
                    editBaseVersionRef.current = serverVersionRef.current;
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
                  disabled={saving || deletedOnServer}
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
                  editBaseVersionRef.current = serverVersionRef.current;
                  setDraft(serverContent);
                  setEditing(true);
                  setActionError(null);
                }}
                disabled={reviewing || deleting || deletedOnServer}
              >
                <Pencil className="size-3.5" />
                编辑
              </Button>
            )}

            <Button
              variant={audit && !audit.passed ? 'destructive' : 'ghost'}
              size="xs"
              data-testid="review-deliverable-btn"
              className={cn(
                !(audit && !audit.passed) && 'text-muted-foreground hover:text-foreground'
              )}
              onClick={() => void handleReview()}
              disabled={reviewing || syncingAfterReview || saving || deleting || isDirty || deletedOnServer}
              title={isDirty ? '请先保存修改后再重新过审' : '调用独立防火墙重新审校该草稿'}
            >
              {reviewing || syncingAfterReview ? (
                <Loader2 className="size-3.5 animate-spin" />
              ) : (
                <ShieldCheck className="size-3.5" />
              )}
              {reviewing ? '审校中…' : syncingAfterReview ? '同步正文中…' : '重新过审'}
            </Button>

            <Button
              variant="ghost"
              size="xs"
              data-testid="ask-copilot-deliverable"
              className="text-muted-foreground hover:text-foreground"
              disabled={saving || reviewing || syncingAfterReview || deleting || deletedOnServer}
              onClick={() =>
                attachCopilotContext(
                  buildDeliverableContext(projectId, path, copilotAuditForContext)
                )
              }
            >
              <Sparkles className="size-3.5" />
              引用到助手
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

        {(isDirty || editedPendingReview || !effectiveAudit || auditIsStale) && (
          <div
            data-testid="deliverable-pending-review-notice"
            className="flex items-center gap-2 rounded-md border border-amber-200 bg-amber-50/80 px-2.5 py-1.5 text-[11px] text-amber-900"
          >
            <AlertTriangle className="size-3.5 shrink-0 text-amber-600" />
            <span>
              {isDirty
                ? '草稿有未保存修改；点击「保存修改」可立即秒存，保存后请点击「重新过审」。'
                : auditIsStale
                  ? effectiveAudit?.stale_reason || '正文或适用审校规则已变更，旧签章已失效，请点击「重新过审」。'
                  : editedPendingReview
                    ? '人工修改后原审校签章已失效，对外发送前建议点击「重新过审」。'
                    : '该草稿尚未完成防火墙审校，对外发送前建议点击「重新过审」。'}
            </span>
          </div>
        )}

        {effectiveAudit && (
          <div
            data-testid="deliverable-audit-summary"
            className={cn(
              'rounded-md border px-2.5 py-1.5 text-xs',
              isDirty || auditIsStale
                ? 'border-amber-200/80 bg-amber-50/50 text-amber-950'
                : effectiveAudit.passed
                  ? 'border-emerald-200/70 bg-emerald-50/40 text-emerald-900'
                  : 'border-red-200 bg-red-50/75 text-red-950'
            )}
          >
            <div className="flex items-center justify-between gap-2">
              <div className="flex min-w-0 items-center gap-1.5 font-medium">
                {isDirty || auditIsStale ? (
                  <AlertTriangle className="size-3.5 shrink-0 text-amber-600" />
                ) : effectiveAudit.passed ? (
                  <CheckCircle2 className="size-3.5 shrink-0 text-emerald-600" />
                ) : (
                  <XCircle className="size-3.5 shrink-0 text-red-600" />
                )}
                <span className="truncate">
                  {isDirty
                    ? effectiveAudit.passed
                      ? `上一已保存版本审校记录（曾通过 ${passedChecksCount}/${effectiveAudit.checks.length} 项）· 当前未保存正文尚未过审`
                      : `上一已保存版本审校记录（曾拦截 ${failedChecks.length || 1} 项违规）· 当前未保存正文尚未过审`
                    : auditIsStale
                      ? `历史审校记录已过期（曾通过 ${passedChecksCount}/${effectiveAudit.checks.length} 项）· 规则或正文已变更，需重新过审`
                      : effectiveAudit.passed
                        ? `防火墙审校通过（${passedChecksCount}/${effectiveAudit.checks.length} 项合规检查通过）`
                        : `防火墙拦截：发现 ${failedChecks.length || 1} 项红线/合规违规`}
                </span>
              </div>

              {effectiveAudit.checks.length > 0 && (
                <button
                  type="button"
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

            {effectiveAudit.auto_revised_note && (
              <p className="mt-1 text-[11px] opacity-85">
                自愈说明：{effectiveAudit.auto_revised_note}
              </p>
            )}

            {checksExpanded && effectiveAudit.checks.length > 0 && (
              <ul
                data-testid="deliverable-audit-checks"
                className="mt-2 space-y-1.5 border-t border-current/10 pt-2"
              >
                {effectiveAudit.checks.map((chk, idx) => (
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
                        <span className="sr-only">[{chk.rule_id}]</span>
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

        {aiDiff && !editing && (
          <div className="flex items-center justify-between gap-2">
            <div
              role="tablist"
              aria-label="草稿查看模式"
              className="inline-flex items-center rounded-md border border-border/80 bg-muted/40 p-0.5 text-[11px]"
            >
              <button
                type="button"
                role="tab"
                data-testid="deliverable-tab-diff"
                aria-selected={viewMode === 'diff'}
                onClick={() => setViewMode('diff')}
                className={cn(
                  'inline-flex items-center gap-1 rounded px-2 py-0.5 font-medium transition-colors cursor-pointer',
                  viewMode === 'diff'
                    ? 'bg-white text-foreground shadow-2xs'
                    : 'text-muted-foreground hover:text-foreground'
                )}
              >
                <FileDiff className="size-3" />
                <span>本次改动</span>
              </button>
              <button
                type="button"
                role="tab"
                data-testid="deliverable-tab-full"
                aria-selected={viewMode === 'full'}
                onClick={() => setViewMode('full')}
                className={cn(
                  'inline-flex items-center gap-1 rounded px-2 py-0.5 font-medium transition-colors cursor-pointer',
                  viewMode === 'full'
                    ? 'bg-white text-foreground shadow-2xs'
                    : 'text-muted-foreground hover:text-foreground'
                )}
              >
                <FileText className="size-3" />
                <span>完整正文</span>
              </button>
            </div>
          </div>
        )}

        {actionError && (
          <Banner
            tone="error"
            title={actionError.title}
            description={actionError.detail}
          />
        )}

        {deletedOnServer && (
          <Banner
            tone="warning"
            data-testid="doc-deleted-recovery-banner"
            title="该草稿已在后台被删除"
            description="已为您保留当前未保存正文，建议先复制备份，再放弃本地草稿并切换其他文档。"
          >
            <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
              <Button
                variant="outline"
                size="xxs"
                onClick={() => void handleCopyPureMarkdown()}
              >
                <Copy className="size-3" />
                复制本地正文
              </Button>
              {onAbandonDeleted && (
                <Button
                  variant="destructive"
                  size="xxs"
                  data-testid="abandon-deleted-doc-btn"
                  onClick={() => {
                    setEditing(false);
                    setDraft(serverContent);
                    onDirtyChange?.(false);
                    onAbandonDeleted();
                  }}
                >
                  放弃并退出
                </Button>
              )}
            </div>
          </Banner>
        )}

        {staleNotice && !deletedOnServer && (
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
                editBaseVersionRef.current = serverVersionRef.current;
                setDraft(serverContent);
                setStaleNotice(false);
                setActionError(null);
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
          compact ? 'p-4' : 'px-6 py-5'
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
        ) : aiDiff && viewMode === 'diff' ? (
          <AiDiffView diff={aiDiff} />
        ) : serverContent.trim().length > 0 ? (
          <div className={cn(!compact && 'max-w-3xl')}>
            <MarkdownContent content={serverContent} />
          </div>
        ) : (
          <div className="rounded-lg border border-dashed border-border p-6 text-center text-xs text-muted-foreground">
            草稿内容为空，点击「编辑」补充正文。
          </div>
        )}
      </div>
    </div>
  );
}
