import * as React from 'react';
import {
  Eye,
  FileCheck2,
  FilePlus2,
  FileText,
  FolderOpen,
  Loader2,
  PanelLeftClose,
  PanelLeftOpen,
  PanelRight,
  Pencil,
  Plus,
  RefreshCw,
  Save,
  Trash2,
  Users,
} from 'lucide-react';
import { apiClient } from '../api/client';
import type { FileEntry, FirewallAuditRecord } from '../api/types';
import {
  AiChangeDot,
  AiChangeTag,
  Banner,
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Input,
  MarkdownContent,
  Select,
  Textarea,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  getFirewallBadgeState,
} from '../components/ui';
import { aiDeliverableKey, aiSourceKey } from '../lib/aiChangeTracker';
import { cn, formatFileSize, formatTimestamp, pathBasename } from '../lib/utils';
import { formatErrorMessage, useWorkbenchCore } from '../store/WorkbenchContext';
import { DeliverableAuditEditor, describeApiConflict } from './viewShared';

interface SelectedDoc {
  kind: 'source' | 'deliverable';
  path: string;
}

function deliverableBucket(relPath: string): string {
  const parts = relPath.split('/');
  return parts.length >= 3 ? parts[1] : '_shared';
}

function AuditStatusDot({ audit }: { audit?: FirewallAuditRecord | null }) {
  const state = getFirewallBadgeState(audit);
  const color =
    state === 'pass'
      ? 'bg-emerald-500'
      : state === 'stale'
        ? 'bg-amber-500'
        : state === 'block'
          ? 'bg-red-500'
          : 'bg-slate-400';
  const label =
    state === 'pass'
      ? '防火墙已过审'
      : state === 'stale'
        ? audit?.stale_reason ?? '规则或正文已变更，需重新审校'
        : state === 'block'
          ? '防火墙拦截'
          : '待审校';
  return (
    <span
      title={label}
      aria-label={label}
      className={cn('inline-block size-2 shrink-0 rounded-full', color)}
    />
  );
}

interface SourceDocEditorProps {
  projectId: string;
  path: string;
  entry?: FileEntry;
  deletedOnServer?: boolean;
  onDeleted: (relPath: string) => void;
  onAbandonDeleted?: () => void;
  onDirtyChange?: (dirty: boolean) => void;
}

function SourceDocEditor({
  projectId,
  path,
  entry,
  deletedOnServer = false,
  onDeleted,
  onAbandonDeleted,
  onDirtyChange,
}: SourceDocEditorProps) {
  const { refreshVersion, openSidePeek, saveProjectDoc, deleteProjectDoc, pushToast } =
    useWorkbenchCore();

  const [serverContent, setServerContent] = React.useState('');
  const [draft, setDraft] = React.useState('');
  const [editing, setEditing] = React.useState(false);
  const [loading, setLoading] = React.useState(true);
  const [saving, setSaving] = React.useState(false);
  const [deleting, setDeleting] = React.useState(false);
  const [confirmDelete, setConfirmDelete] = React.useState(false);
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
    };
  }, [onDirtyChange]);

  React.useEffect(() => {
    let active = true;
    const controller = new AbortController();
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
      setDeleting(false);
      setConfirmDelete(false);
      setStaleNotice(false);
      serverVersionRef.current = '';
      editBaseVersionRef.current = '';
    }

    void apiClient
      .getProjectDoc(projectId, path, { signal: controller.signal })
      .then((res) => {
        if (!active) return;
        const changedOnServer = res.content !== serverContentRef.current;
        loadedKeyRef.current = docKey;
        serverContentRef.current = res.content;
        serverVersionRef.current = res.version ?? '';
        setServerContent(res.content);
        if (isTargetChange || !isDirtyRef.current) {
          editBaseVersionRef.current = res.version ?? '';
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
        if (isDirtyRef.current) return;
        setLoadError(formatErrorMessage(err));
        setLoading(false);
      });

    return () => {
      active = false;
      controller.abort();
    };
  }, [deletedOnServer, projectId, path, refreshVersion]);

  const handleSave = async () => {
    if (!draft.trim()) {
      setActionError({ title: '保存失败', detail: '原始资料内容不能为空。' });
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
      setDraft(res.content);
      setEditing(false);
      setStaleNotice(false);
      pushToast({
        tone: 'success',
        title: '已保存原始资料修改',
        description: pathBasename(path),
      });
    } catch (err) {
      if (!mountedRef.current || activeDocKeyRef.current !== targetKey) return;
      const formatted = describeApiConflict(err, '保存资料失败');
      setActionError(formatted);
      pushToast({
        tone: 'error',
        title: formatted.title,
        description: formatted.detail,
      });
    } finally {
      if (mountedRef.current && activeDocKeyRef.current === targetKey) {
        setSaving(false);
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
        title: '已删除原始资料',
        description: pathBasename(path),
      });
      onDeleted(path);
    } catch (err) {
      if (!mountedRef.current || activeDocKeyRef.current !== targetKey) return;
      setConfirmDelete(false);
      const formatted = describeApiConflict(err, '删除原始资料失败');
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
      <div className="flex items-center justify-center gap-2 py-12 text-xs text-muted-foreground">
        <Loader2 className="size-4 animate-spin" />
        <span>正在加载原始资料…</span>
      </div>
    );
  }

  if (loadError) {
    return (
      <div className="p-4">
        <Banner tone="error" title="无法读取原始资料" description={loadError} />
      </div>
    );
  }

  return (
    <div className="flex h-full min-h-0 flex-col" data-testid="source-doc-editor">
      <div className="shrink-0 space-y-2 border-b border-border/80 bg-white px-4 py-2.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <span className="truncate font-mono text-xs font-medium text-foreground">
              {pathBasename(path)}
            </span>
            {entry && (
              <span className="text-[11px] text-muted-foreground tabular-nums">
                {entry.lines} 行 · {formatFileSize(entry.size_bytes)}
                {entry.updated_at ? ` · ${formatTimestamp(entry.updated_at)}` : ''}
              </span>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            <Button
              variant="outline"
              size="xs"
              onClick={() => openSidePeek({ kind: 'evidence', sourcePath: path })}
            >
              <PanelRight className="size-3.5" />
              侧栏打开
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
                  data-testid="save-source-btn"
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
                data-testid="edit-source-btn"
                onClick={() => {
                  editBaseVersionRef.current = serverVersionRef.current;
                  setDraft(serverContent);
                  setEditing(true);
                  setActionError(null);
                }}
                disabled={deleting || deletedOnServer}
              >
                <Pencil className="size-3.5" />
                编辑
              </Button>
            )}

            {!confirmDelete && (
              <Button
                variant="ghost"
                size="xs"
                data-testid="delete-source-btn"
                className="text-muted-foreground hover:bg-red-50 hover:text-red-700"
                onClick={() => {
                  setConfirmDelete(true);
                  setActionError(null);
                }}
                disabled={saving || deleting}
              >
                <Trash2 className="size-3.5" />
                删除
              </Button>
            )}
          </div>
        </div>

        {confirmDelete && (
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-red-200 bg-red-50/80 px-3 py-2 text-xs text-red-900">
            <span>
              确认删除原始资料「{pathBasename(path)}」？若仍有项目卡、人物或看板引用其中的原话，将保留该资料以防记录失效。
            </span>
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
                data-testid="confirm-delete-source-btn"
                onClick={() => void handleDelete()}
                disabled={deleting}
              >
                {deleting && <Loader2 className="size-3 animate-spin" />}
                确认删除
              </Button>
            </div>
          </div>
        )}

        {actionError && (
          <Banner
            tone="error"
            title={actionError.title}
            description={actionError.detail}
            data-testid="doc-conflict-banner"
          />
        )}

        {deletedOnServer && (
          <Banner
            tone="warning"
            data-testid="doc-deleted-recovery-banner"
            title="该原始资料已在后台被删除"
            description="已为您保留当前未保存内容，请复制备份后再放弃并切换其他文档。"
          >
            <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
              <Button
                variant="outline"
                size="xxs"
                onClick={() => {
                  if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
                    void navigator.clipboard.writeText(draft);
                    pushToast({ tone: 'success', title: '已复制本地编辑内容' });
                  }
                }}
              >
                复制本地内容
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
            title="资料已在后台更新"
            description="为避免覆盖你未保存的编辑，暂未自动刷新。"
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

      <div className="min-h-0 flex-1 overflow-auto px-6 py-5 workbench-scroll">
        {editing ? (
          <Textarea
            aria-label="原始资料 Markdown 正文"
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            disabled={saving}
            readOnly={saving}
            className="min-h-[380px] h-full font-mono text-xs leading-relaxed resize-none"
          />
        ) : (
          <div className="max-w-3xl">
            <MarkdownContent content={serverContent} className="prose-preserve-breaks" />
          </div>
        )}
      </div>
    </div>
  );
}

const DOCS_TREE_COLLAPSED_KEY = 'cangting.docsTreeCollapsed';

function readStoredCollapse(key: string): boolean {
  try {
    return window.localStorage.getItem(key) === '1';
  } catch {
    return false;
  }
}

/**
 * DocsView: Plane Pages style two-pane workspace with collapsible Sources & recipient-grouped
 * Deliverables tree, inline Markdown preview/source editor, shared firewall review header,
 * and 409 anti-broken-link alerts.
 */
export function DocsView() {
  const {
    projectDetail,
    closeSidePeekIf,
    setAddSourceModalOpen,
    saveProjectDoc,
    pushToast,
    aiChanges,
    markAiChangeSeen,
  } = useWorkbenchCore();

  const [treeCollapsed, setTreeCollapsed] = React.useState<boolean>(() =>
    readStoredCollapse(DOCS_TREE_COLLAPSED_KEY)
  );
  const [selected, setSelected] = React.useState<SelectedDoc | null>(null);
  const [editorDirty, setEditorDirty] = React.useState(false);
  const editorDirtyRef = React.useRef(editorDirty);
  editorDirtyRef.current = editorDirty;
  const lastProjectIdRef = React.useRef<string | null>(null);

  const trySelectDoc = React.useCallback(
    (next: SelectedDoc, aiKeyToMark?: string) => {
      if (selected && selected.kind === next.kind && selected.path === next.path) {
        return;
      }
      if (editorDirty) {
        pushToast({
          tone: 'warning',
          title: '当前文档有未保存的修改',
          description: '请先点击「保存修改」或「取消」后再切换其他文档。',
        });
        return;
      }
      setSelected(next);
      if (aiKeyToMark) {
        markAiChangeSeen(aiKeyToMark);
      }
    },
    [editorDirty, markAiChangeSeen, pushToast, selected]
  );

  const toggleTree = React.useCallback((next: boolean) => {
    setTreeCollapsed(next);
    try {
      window.localStorage.setItem(DOCS_TREE_COLLAPSED_KEY, next ? '1' : '0');
    } catch {
      // Ignore storage failures in restricted environments.
    }
  }, []);

  const [newDelivOpen, setNewDelivOpen] = React.useState(false);
  const [newDelivBucket, setNewDelivBucket] = React.useState('_shared');
  const [newDelivName, setNewDelivName] = React.useState('');
  const [newDelivContent, setNewDelivContent] = React.useState('');
  const [creatingDeliv, setCreatingDeliv] = React.useState(false);
  const [createDelivError, setCreateDelivError] = React.useState<string | null>(null);

  const projectId = projectDetail?.project.id ?? null;
  const activeProjectIdRef = React.useRef<string | null>(projectId);
  activeProjectIdRef.current = projectId;

  // Keep selected document valid across project switches and deletions without discarding unsaved edits.
  React.useEffect(() => {
    const switchingProject = lastProjectIdRef.current !== projectId;
    lastProjectIdRef.current = projectId;
    if (!projectDetail) {
      setSelected(null);
      return;
    }
    setSelected((prev) => {
      if (prev && !switchingProject) {
        const exists =
          prev.kind === 'source'
            ? projectDetail.sources.some((s) => s.rel_path === prev.path)
            : projectDetail.deliverables.some((d) => d.rel_path === prev.path);
        if (exists || editorDirtyRef.current) return prev;
      }
      if (projectDetail.deliverables.length > 0) {
        return { kind: 'deliverable', path: projectDetail.deliverables[0].rel_path };
      }
      if (projectDetail.sources.length > 0) {
        return { kind: 'source', path: projectDetail.sources[0].rel_path };
      }
      return null;
    });
  }, [projectId, projectDetail]);

  if (!projectDetail) return null;

  const peopleById = new Map(projectDetail.people.people.map((p) => [p.id, p]));

  // Group deliverables by recipient bucket (`<person_id>` or `_shared`).
  const deliverableGroups = new Map<string, FileEntry[]>();
  for (const entry of projectDetail.deliverables) {
    const bucket = deliverableBucket(entry.rel_path);
    const list = deliverableGroups.get(bucket) ?? [];
    list.push(entry);
    deliverableGroups.set(bucket, list);
  }
  const sortedBuckets = Array.from(deliverableGroups.keys()).sort((a, b) => {
    if (a === '_shared') return 1;
    if (b === '_shared') return -1;
    return a.localeCompare(b);
  });

  const handleDocDeleted = (deletedProjectId: string, relPath: string) => {
    if (activeProjectIdRef.current === deletedProjectId) {
      setSelected((prev) => (prev?.path === relPath ? null : prev));
    }
    closeSidePeekIf(
      deletedProjectId,
      (current) =>
        (current.kind === 'evidence' && current.sourcePath === relPath) ||
        (current.kind === 'deliverable' && current.path === relPath)
    );
  };

  const handleCreateDeliverable = async (e: React.FormEvent) => {
    e.preventDefault();
    const cleaned = newDelivName
      .trim()
      .replace(/[\\/]/g, '-')
      .replace(/\.md$/i, '')
      .trim();
    if (!cleaned) {
      setCreateDelivError('请填写草稿文件名');
      return;
    }
    if (cleaned.startsWith('.') || cleaned.includes('..')) {
      setCreateDelivError('草稿文件名不能以小数点开头或包含连续点号');
      return;
    }
    if (!newDelivContent.trim()) {
      setCreateDelivError('请填写草稿正文内容');
      return;
    }
    const relPath = `deliverables/${newDelivBucket}/${cleaned}.md`;
    const existing = projectDetail.deliverables.find(
      (entry) => entry.rel_path.toLowerCase() === relPath.toLowerCase()
    );
    if (existing) {
      setCreateDelivError(
        `该目录下已存在同名草稿「${pathBasename(existing.rel_path)}」，请更换文件名，或直接在目录中打开原草稿编辑。`
      );
      return;
    }
    setCreatingDeliv(true);
    setCreateDelivError(null);
    try {
      await saveProjectDoc(relPath, newDelivContent, { projectId: projectDetail.project.id });
      setSelected({ kind: 'deliverable', path: relPath });
      setNewDelivOpen(false);
      setNewDelivName('');
      setNewDelivContent('');
      pushToast({
        tone: 'success',
        title: '已新建交付草稿',
        description: `${pathBasename(relPath)}（建议点击「重新过审」校验合规边界）`,
      });
    } catch (err) {
      setCreateDelivError(formatErrorMessage(err));
    } finally {
      setCreatingDeliv(false);
    }
  };

  const openNewDelivDialog = () => {
    setNewDelivBucket(projectDetail.people.people[0]?.id ?? '_shared');
    setNewDelivName('');
    setNewDelivContent('');
    setCreateDelivError(null);
    setNewDelivOpen(true);
  };

  const selectedSourceEntry =
    selected?.kind === 'source'
      ? projectDetail.sources.find((s) => s.rel_path === selected.path)
      : undefined;

  const totalDocsCount = projectDetail.sources.length + projectDetail.deliverables.length;

  return (
    <div
      data-testid="docs-view"
      className="flex h-full min-h-0 flex-col md:flex-row overflow-hidden"
    >
      {/* Left Document Tree (collapsible) */}
      {!treeCollapsed && (
        <aside
          data-testid="docs-tree"
          className="flex max-h-64 w-full shrink-0 flex-col border-b border-border/70 bg-muted/20 md:max-h-none md:w-[236px] md:border-b-0 md:border-r"
        >
          <div className="flex shrink-0 items-center justify-between gap-2 border-b border-border/70 px-3 py-2">
            <span className="truncate text-xs font-semibold text-foreground">
              资料目录
              <span className="ml-1 text-[11px] font-normal text-muted-foreground tabular-nums">
                ({totalDocsCount})
              </span>
            </span>
            <Tooltip>
              <TooltipTrigger asChild>
                <Button
                  variant="ghost"
                  size="icon-xs"
                  data-testid="collapse-docs-tree-btn"
                  aria-label="收起资料目录"
                  onClick={() => toggleTree(true)}
                >
                  <PanelLeftClose className="size-3.5 text-muted-foreground" />
                </Button>
              </TooltipTrigger>
              <TooltipContent side="right">收起资料目录</TooltipContent>
            </Tooltip>
          </div>

          <div className="flex-1 space-y-4 overflow-y-auto p-3 workbench-scroll">
            {/* Sources group */}
            <section className="space-y-1.5">
              <div className="flex items-center justify-between gap-1 px-1">
                <span className="inline-flex items-center gap-1.5 text-[11px] font-medium text-muted-foreground">
                  <FolderOpen className="size-3.5" />
                  原始资料 ({projectDetail.sources.length})
                </span>
                <button
                  type="button"
                  onClick={() => setAddSourceModalOpen(true)}
                  className="inline-flex items-center gap-0.5 rounded px-1.5 py-0.5 text-[11px] font-medium text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer"
                >
                  <Plus className="size-3" />
                  添加资料
                </button>
              </div>

              {projectDetail.sources.length === 0 ? (
                <p className="px-2 py-2 text-[11px] text-muted-foreground">暂无原始资料</p>
              ) : (
                <div className="space-y-0.5">
                  {projectDetail.sources.map((entry) => {
                    const active =
                      selected?.kind === 'source' && selected.path === entry.rel_path;
                    const docAiBadge = aiChanges.unseenByKey.get(aiSourceKey(entry.rel_path));
                    return (
                      <button
                        key={entry.rel_path}
                        type="button"
                        data-testid={`doc-tree-item-${entry.rel_path}`}
                        data-ai-changed={docAiBadge ? docAiBadge.kind : undefined}
                        onClick={() => {
                          trySelectDoc(
                            { kind: 'source', path: entry.rel_path },
                            docAiBadge?.key
                          );
                        }}
                        className={cn(
                          'flex w-full items-center justify-between gap-2 rounded-md px-2 py-1.5 text-left text-xs transition-colors cursor-pointer',
                          active
                            ? 'bg-accent font-medium text-foreground'
                            : docAiBadge
                              ? 'bg-rose-50/50 text-foreground hover:bg-rose-50/85'
                              : 'text-foreground/80 hover:bg-accent/60 hover:text-foreground'
                        )}
                      >
                        <span className="inline-flex min-w-0 items-center gap-1.5">
                          <FileText className="size-3.5 shrink-0 text-muted-foreground" />
                          <span className="truncate">{pathBasename(entry.rel_path)}</span>
                        </span>
                        <span className="inline-flex shrink-0 items-center gap-1.5">
                          {docAiBadge && (
                            <AiChangeDot
                              testId={`ai-change-dot-doc-${entry.rel_path}`}
                              title={docAiBadge.label}
                              className="size-1.5 ring-0"
                            />
                          )}
                          <span className="text-[10px] text-muted-foreground tabular-nums">
                            {entry.lines}行
                          </span>
                        </span>
                      </button>
                    );
                  })}
                </div>
              )}
            </section>

            {/* Deliverables grouped by person */}
            <section className="space-y-2 border-t border-border/70 pt-3">
              <div className="flex items-center justify-between gap-1 px-1">
                <span className="inline-flex items-center gap-1.5 text-[11px] font-medium text-muted-foreground">
                  <FileCheck2 className="size-3.5" />
                  交付草稿 ({projectDetail.deliverables.length})
                </span>
                <button
                  type="button"
                  onClick={openNewDelivDialog}
                  className="inline-flex items-center gap-0.5 rounded px-1.5 py-0.5 text-[11px] font-medium text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer"
                >
                  <FilePlus2 className="size-3" />
                  新建
                </button>
              </div>

              {sortedBuckets.length === 0 ? (
                <p className="px-2 py-2 text-[11px] text-muted-foreground">暂无交付草稿</p>
              ) : (
                <div className="space-y-2.5">
                  {sortedBuckets.map((bucket) => {
                    const entries = deliverableGroups.get(bucket) ?? [];
                    const person = bucket !== '_shared' ? peopleById.get(bucket) : undefined;
                    const groupLabel =
                      bucket === '_shared'
                        ? '公共共享'
                        : person
                          ? person.name
                          : bucket;

                    return (
                      <div key={bucket} className="space-y-1">
                        <div className="flex items-center gap-1.5 px-1.5 text-[11px] font-medium text-muted-foreground">
                          <Users className="size-3 shrink-0" />
                          <span className="truncate">{groupLabel}</span>
                        </div>
                        <div className="space-y-0.5 pl-1">
                          {entries.map((entry) => {
                            const active =
                              selected?.kind === 'deliverable' &&
                              selected.path === entry.rel_path;
                            const audit = projectDetail.audits.records[entry.rel_path];
                            const docAiBadge = aiChanges.unseenByKey.get(
                              aiDeliverableKey(entry.rel_path)
                            );
                            return (
                              <button
                                key={entry.rel_path}
                                type="button"
                                data-testid={`doc-tree-item-${entry.rel_path}`}
                                data-ai-changed={docAiBadge ? docAiBadge.kind : undefined}
                                onClick={() => {
                                  trySelectDoc(
                                    { kind: 'deliverable', path: entry.rel_path },
                                    docAiBadge?.key
                                  );
                                }}
                                className={cn(
                                  'flex w-full items-center justify-between gap-2 rounded-md px-2 py-1.5 text-left text-xs transition-colors cursor-pointer',
                                  active
                                    ? 'bg-accent font-medium text-foreground'
                                    : docAiBadge
                                      ? 'bg-rose-50/50 text-foreground hover:bg-rose-50/85'
                                      : 'text-foreground/80 hover:bg-accent/60 hover:text-foreground'
                                )}
                              >
                                <span className="inline-flex min-w-0 items-center gap-1.5">
                                  <FileCheck2 className="size-3.5 shrink-0 text-muted-foreground" />
                                  <span className="truncate">{pathBasename(entry.rel_path)}</span>
                                </span>
                                <span className="inline-flex shrink-0 items-center gap-1.5">
                                  {docAiBadge && (
                                    <AiChangeDot
                                      testId={`ai-change-dot-doc-${entry.rel_path}`}
                                      title={docAiBadge.label}
                                      className="size-1.5 ring-0"
                                    />
                                  )}
                                  <AuditStatusDot audit={audit} />
                                </span>
                              </button>
                            );
                          })}
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}
            </section>
          </div>
        </aside>
      )}

      {/* Right Document Pane */}
      <section className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-surface">
        {treeCollapsed && (
          <div
            data-testid="docs-collapsed-bar"
            className="flex shrink-0 items-center justify-between gap-2 border-b border-border/70 bg-muted/15 px-4 py-1.5"
          >
            <div className="flex min-w-0 flex-1 items-center gap-2">
              <Tooltip>
                <TooltipTrigger asChild>
                  <Button
                    variant="ghost"
                    size="xs"
                    data-testid="expand-docs-tree-btn"
                    aria-label="展开资料目录"
                    onClick={() => toggleTree(false)}
                    className="shrink-0 text-muted-foreground hover:text-foreground"
                  >
                    <PanelLeftOpen className="size-3.5" />
                    <span>目录</span>
                  </Button>
                </TooltipTrigger>
                <TooltipContent side="bottom">展开左侧资料目录</TooltipContent>
              </Tooltip>

              <span aria-hidden="true" className="h-4 w-px shrink-0 bg-border/70" />

              {totalDocsCount > 0 ? (
                <Select
                  size="xs"
                  aria-label="快速切换文档"
                  data-testid="docs-quick-switcher"
                  containerClassName="min-w-0 max-w-sm flex-1"
                  value={selected ? `${selected.kind}::${selected.path}` : ''}
                  onChange={(e) => {
                    const raw = e.target.value;
                    if (raw.startsWith('source::')) {
                      const nextPath = raw.slice('source::'.length);
                      trySelectDoc({ kind: 'source', path: nextPath }, aiSourceKey(nextPath));
                    } else if (raw.startsWith('deliverable::')) {
                      const nextPath = raw.slice('deliverable::'.length);
                      trySelectDoc(
                        { kind: 'deliverable', path: nextPath },
                        aiDeliverableKey(nextPath)
                      );
                    }
                  }}
                >
                  {projectDetail.sources.length > 0 && (
                    <optgroup label="原始资料">
                      {projectDetail.sources.map((entry) => (
                        <option key={entry.rel_path} value={`source::${entry.rel_path}`}>
                          {pathBasename(entry.rel_path)}
                        </option>
                      ))}
                    </optgroup>
                  )}
                  {sortedBuckets.map((bucket) => {
                    const entries = deliverableGroups.get(bucket) ?? [];
                    const person = bucket !== '_shared' ? peopleById.get(bucket) : undefined;
                    const groupLabel =
                      bucket === '_shared'
                        ? '交付草稿 · 公共共享'
                        : `交付草稿 · ${person ? person.name : bucket}`;
                    return (
                      <optgroup key={bucket} label={groupLabel}>
                        {entries.map((entry) => (
                          <option
                            key={entry.rel_path}
                            value={`deliverable::${entry.rel_path}`}
                          >
                            {pathBasename(entry.rel_path)}
                          </option>
                        ))}
                      </optgroup>
                    );
                  })}
                </Select>
              ) : (
                <span className="text-xs text-muted-foreground">暂无资料或交付草稿</span>
              )}
            </div>

            <div className="flex shrink-0 items-center gap-1.5">
              <Button
                variant="ghost"
                size="xxs"
                onClick={() => setAddSourceModalOpen(true)}
              >
                <Plus className="size-3" />
                添加资料
              </Button>
              <Button variant="outline" size="xxs" onClick={openNewDelivDialog}>
                <FilePlus2 className="size-3" />
                新建草稿
              </Button>
            </div>
          </div>
        )}
        {!selected ? (
          <div className="flex h-full flex-col items-center justify-center gap-3 p-8 text-center text-xs text-muted-foreground">
            <p>当前项目暂无资料或交付草稿，点击下方按钮添加第一份原始材料。</p>
            <Button variant="brand" size="xs" onClick={() => setAddSourceModalOpen(true)}>
              <Plus className="size-3.5" />
              添加新资料
            </Button>
          </div>
        ) : (
          <>
            {(() => {
              const selectedKey =
                selected.kind === 'source'
                  ? aiSourceKey(selected.path)
                  : aiDeliverableKey(selected.path);
              const selectedAiBadge = aiChanges.unseenByKey.get(selectedKey);
              if (!selectedAiBadge) return null;
              return (
                <div
                  data-testid="docs-selected-ai-strip"
                  className="flex shrink-0 items-center justify-between gap-2 border-b border-rose-200/75 bg-rose-50/45 px-4 py-1.5 text-[11px] text-rose-800"
                >
                  <div className="flex min-w-0 items-center gap-2">
                    <AiChangeTag badge={selectedAiBadge} />
                    <span className="truncate">
                      这份文档在最近一次 AI 同步中发生更新，核对后可标为已阅。
                    </span>
                  </div>
                  <button
                    type="button"
                    onClick={() => markAiChangeSeen(selectedKey)}
                    className="shrink-0 rounded px-1.5 py-0.5 text-[11px] font-medium text-rose-700 hover:bg-rose-100/80 cursor-pointer"
                  >
                    标为已阅
                  </button>
                </div>
              );
            })()}
            {selected.kind === 'source' ? (
              <SourceDocEditor
                key={`${projectDetail.project.id}::${selected.path}`}
                projectId={projectDetail.project.id}
                path={selected.path}
                entry={selectedSourceEntry}
                deletedOnServer={!selectedSourceEntry}
                onDeleted={(relPath) => handleDocDeleted(projectDetail.project.id, relPath)}
                onAbandonDeleted={() => {
                  setEditorDirty(false);
                  editorDirtyRef.current = false;
                  setSelected(
                    projectDetail.deliverables[0]
                      ? { kind: 'deliverable', path: projectDetail.deliverables[0].rel_path }
                      : projectDetail.sources[0]
                        ? { kind: 'source', path: projectDetail.sources[0].rel_path }
                        : null
                  );
                }}
                onDirtyChange={setEditorDirty}
              />
            ) : (
              <DeliverableAuditEditor
                key={`${projectDetail.project.id}::${selected.path}`}
                projectId={projectDetail.project.id}
                path={selected.path}
                allowDelete
                deletedOnServer={
                  !projectDetail.deliverables.some((d) => d.rel_path === selected.path)
                }
                onDeleted={(relPath) => handleDocDeleted(projectDetail.project.id, relPath)}
                onAbandonDeleted={() => {
                  setEditorDirty(false);
                  editorDirtyRef.current = false;
                  setSelected(
                    projectDetail.deliverables[0]
                      ? { kind: 'deliverable', path: projectDetail.deliverables[0].rel_path }
                      : projectDetail.sources[0]
                        ? { kind: 'source', path: projectDetail.sources[0].rel_path }
                        : null
                  );
                }}
                onDirtyChange={setEditorDirty}
                testId="docs-deliverable-editor"
              />
            )}
          </>
        )}
      </section>

      <Dialog open={newDelivOpen} onOpenChange={setNewDelivOpen}>
        <DialogContent className="max-w-lg">
          <DialogHeader>
            <DialogTitle>新建交付草稿</DialogTitle>
            <DialogDescription>
              新建待发交付草稿并归属至指定联系对象或公共目录，创建后可点击「重新过审」执行防火墙检查。
            </DialogDescription>
          </DialogHeader>

          {createDelivError && <Banner tone="error" description={createDelivError} />}

          <form onSubmit={(e) => void handleCreateDeliverable(e)} className="space-y-3">
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div className="space-y-1">
                <label htmlFor="new-deliv-bucket" className="text-xs font-medium">
                  接收对象目录
                </label>
                <Select
                  id="new-deliv-bucket"
                  value={newDelivBucket}
                  onChange={(e) => setNewDelivBucket(e.target.value)}
                >
                  {projectDetail.people.people.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}（{p.org}）
                    </option>
                  ))}
                  <option value="_shared">公共共享</option>
                </Select>
              </div>
              <div className="space-y-1">
                <label htmlFor="new-deliv-name" className="text-xs font-medium">
                  草稿文件名 *
                </label>
                <Input
                  id="new-deliv-name"
                  value={newDelivName}
                  onChange={(e) => setNewDelivName(e.target.value)}
                  placeholder="例如：微信跟进话术.md"
                  required
                />
              </div>
            </div>

            <div className="space-y-1">
              <label htmlFor="new-deliv-content" className="text-xs font-medium">
                草稿正文 *
              </label>
              <Textarea
                id="new-deliv-content"
                value={newDelivContent}
                onChange={(e) => setNewDelivContent(e.target.value)}
                rows={7}
                placeholder="输入待发沟通话术、清单或样例说明…"
                required
              />
            </div>

            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={() => setNewDelivOpen(false)}
                disabled={creatingDeliv}
              >
                取消
              </Button>
              <Button type="submit" variant="brand" disabled={creatingDeliv}>
                {creatingDeliv && <Loader2 className="size-3.5 animate-spin" />}
                保存草稿
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  );
}
