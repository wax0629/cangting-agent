import * as React from 'react';
import { Eye, FileDiff, FileText, Loader2, Pencil, RefreshCw, Save, X } from 'lucide-react';
import { apiClient } from '../../api/client';
import type { AiFileDiff } from '../../lib/aiDiff';
import { cn } from '../../lib/utils';
import { formatErrorMessage, useWorkbenchCore } from '../../store/WorkbenchContext';
import { humanizeBusinessText } from '../../views/viewShared';
import { AiDiffView } from '../ui/ai-diff-view';
import { Button } from '../ui/button';
import { DialogDescription, DialogTitle } from '../ui/dialog';
import { MarkdownContent } from '../ui/markdown';
import { Textarea } from '../ui/textarea';
import { Banner } from '../ui/toast';

export interface MarkdownDocPeekProps {
  mode: 'company_manual' | 'agent_md';
  projectId: string | null;
  aiDiff?: AiFileDiff;
  onDirtyChange?: (dirty: boolean) => void;
  modalHeader?: {
    title: string;
    subtitle: string;
    icon: React.ReactNode;
    onClose: () => void;
  };
}

/**
 * Side Peek preview/editor for `company/product-manual.md` (AI read-only, human editable,
 * independent of selected project) and `projects/<id>/AGENT.md` (sourced solely from the
 * active project detail snapshot to prevent stale GET races across resets).
 */
export function MarkdownDocPeek({
  mode,
  projectId,
  aiDiff,
  onDirtyChange,
  modalHeader,
}: MarkdownDocPeekProps) {
  const {
    projectDetail,
    projectLoading,
    workspaceResetVersion,
    saveProjectDoc,
    notifyCompanyManualUpdated,
    pushToast,
  } = useWorkbenchCore();

  const [serverContent, setServerContent] = React.useState('');
  const [draft, setDraft] = React.useState('');
  const [editing, setEditing] = React.useState(false);
  const [viewMode, setViewMode] = React.useState<'diff' | 'full'>(aiDiff ? 'diff' : 'full');
  const [loading, setLoading] = React.useState(true);

  React.useEffect(() => {
    setViewMode(aiDiff ? 'diff' : 'full');
  }, [aiDiff, mode, projectId]);
  const [saving, setSaving] = React.useState(false);
  const [error, setError] = React.useState<string | null>(null);
  const [staleNotice, setStaleNotice] = React.useState(false);

  const serverContentRef = React.useRef('');
  const serverVersionRef = React.useRef('');
  const editBaseVersionRef = React.useRef('');
  const manualLoadedRef = React.useRef(false);
  const manualFetchSeqRef = React.useRef(0);
  const loadedAgentProjectRef = React.useRef<string | null>(null);
  const activeProjectIdRef = React.useRef(projectId);
  activeProjectIdRef.current = projectId;
  const activeModeRef = React.useRef(mode);
  activeModeRef.current = mode;

  const isDirty = editing && draft !== serverContent;
  const isDirtyRef = React.useRef(isDirty);
  isDirtyRef.current = isDirty;

  React.useEffect(() => {
    onDirtyChange?.(isDirty);
  }, [isDirty, onDirtyChange]);

  React.useEffect(() => {
    return () => {
      onDirtyChange?.(false);
    };
  }, [onDirtyChange]);

  // Global company manual lifecycle: strictly decoupled from projectId so switching projects never discards edits.
  React.useEffect(() => {
    if (mode !== 'company_manual') {
      manualLoadedRef.current = false;
      return;
    }
    const controller = new AbortController();
    manualFetchSeqRef.current += 1;
    const seq = manualFetchSeqRef.current;
    const isInitialLoad = !manualLoadedRef.current;

    if (isInitialLoad) {
      setLoading(true);
      setEditing(false);
      setStaleNotice(false);
    }
    setError(null);

    void apiClient
      .getCompanyManual({ signal: controller.signal })
      .then((res) => {
        if (controller.signal.aborted || seq !== manualFetchSeqRef.current) return;
        const changedOnServer = res.content !== serverContentRef.current;
        const wasInitial = !manualLoadedRef.current;
        manualLoadedRef.current = true;
        serverContentRef.current = res.content;
        serverVersionRef.current = res.version ?? '';
        setServerContent(res.content);
        if (wasInitial || !isDirtyRef.current) {
          editBaseVersionRef.current = res.version ?? '';
          setDraft(res.content);
          setStaleNotice(false);
        } else if (changedOnServer) {
          setStaleNotice(true);
        }
        setLoading(false);
      })
      .catch((err) => {
        if (controller.signal.aborted || seq !== manualFetchSeqRef.current) return;
        setError(formatErrorMessage(err));
        setLoading(false);
      });

    return () => controller.abort();
  }, [mode, workspaceResetVersion]);

  // Project AGENT.md lifecycle: single source of truth from matching projectDetail.agent_md.
  React.useEffect(() => {
    if (mode !== 'agent_md') {
      loadedAgentProjectRef.current = null;
      return;
    }
    if (!projectId) {
      loadedAgentProjectRef.current = null;
      serverContentRef.current = '';
      setServerContent('');
      setDraft('');
      setEditing(false);
      setStaleNotice(false);
      setError(null);
      setLoading(false);
      return;
    }

    const switchingProject = loadedAgentProjectRef.current !== projectId;
    const matchedDetail =
      projectDetail && projectDetail.project.id === projectId ? projectDetail : null;

    if (!matchedDetail) {
      if (switchingProject) {
        serverContentRef.current = '';
        setServerContent('');
        setDraft('');
        setEditing(false);
        setStaleNotice(false);
        setError(null);
      }
      setLoading(projectLoading);
      return;
    }

    const latestAgentMD = matchedDetail.agent_md;
    const latestAgentVersion = matchedDetail.agent_md_version ?? '';
    if (switchingProject) {
      loadedAgentProjectRef.current = projectId;
      serverContentRef.current = latestAgentMD;
      serverVersionRef.current = latestAgentVersion;
      editBaseVersionRef.current = latestAgentVersion;
      setServerContent(latestAgentMD);
      setDraft(latestAgentMD);
      setEditing(false);
      setStaleNotice(false);
      setError(null);
      setLoading(false);
      return;
    }

    setLoading(false);
    if (latestAgentMD === serverContentRef.current) {
      if (latestAgentVersion) {
        serverVersionRef.current = latestAgentVersion;
        if (!isDirtyRef.current) {
          editBaseVersionRef.current = latestAgentVersion;
        }
      }
      return;
    }
    serverContentRef.current = latestAgentMD;
    if (latestAgentVersion) {
      serverVersionRef.current = latestAgentVersion;
    }
    setServerContent(latestAgentMD);
    if (isDirtyRef.current) {
      setStaleNotice(true);
    } else {
      editBaseVersionRef.current = latestAgentVersion;
      setDraft(latestAgentMD);
      setStaleNotice(false);
    }
  }, [mode, projectId, projectDetail, projectLoading]);

  const handleSave = async () => {
    const submittedDraft = draft;
    const targetMode = mode;
    const targetProjectId = projectId;
    setSaving(true);
    setError(null);
    try {
      if (targetMode === 'company_manual') {
        manualFetchSeqRef.current += 1;
        const res = await apiClient.putCompanyManual({
          content: submittedDraft,
          expected_version: editBaseVersionRef.current || undefined,
        });
        if (activeModeRef.current === 'company_manual') {
          serverContentRef.current = res.content;
          serverVersionRef.current = res.version ?? '';
          editBaseVersionRef.current = res.version ?? '';
          setServerContent(res.content);
          setDraft(res.content);
          setEditing(false);
          setStaleNotice(false);
        }
        notifyCompanyManualUpdated();
      } else if (targetProjectId) {
        const res = await saveProjectDoc('AGENT.md', submittedDraft, {
          projectId: targetProjectId,
          expectedVersion: editBaseVersionRef.current || undefined,
        });
        if (
          activeModeRef.current === 'agent_md' &&
          activeProjectIdRef.current === targetProjectId
        ) {
          serverContentRef.current = res.content;
          serverVersionRef.current = res.version ?? '';
          editBaseVersionRef.current = res.version ?? '';
          setServerContent(res.content);
          setDraft(res.content);
          setEditing(false);
          setStaleNotice(false);
        }
      }
      pushToast({
        tone: 'success',
        title:
          targetMode === 'company_manual' ? '已保存公司产品手册' : '已保存项目记忆',
      });
    } catch (err) {
      if (
        activeModeRef.current === targetMode &&
        (targetMode === 'company_manual' || activeProjectIdRef.current === targetProjectId)
      ) {
        setError(formatErrorMessage(err));
      }
    } finally {
      setSaving(false);
    }
  };

  const actionButtons = editing ? (
    <>
      <Button
        variant="ghost"
        size="xs"
        onClick={() => {
          setDraft(serverContent);
          setEditing(false);
          setStaleNotice(false);
        }}
        disabled={saving}
      >
        <Eye className="size-3.5" />
        取消
      </Button>
      <Button
        variant="default"
        size="xs"
        onClick={() => void handleSave()}
        disabled={saving}
      >
        {saving ? (
          <Loader2 className="size-3.5 animate-spin" />
        ) : (
          <Save className="size-3.5" />
        )}
        {saving ? '保存中…' : '保存'}
      </Button>
    </>
  ) : (
    <div className="flex items-center gap-1.5">
      {aiDiff && (
        <div
          role="tablist"
          aria-label="文档查看模式"
          className="inline-flex items-center rounded-md border border-border/80 bg-muted/40 p-0.5 text-[11px]"
        >
          <button
            type="button"
            role="tab"
            data-testid="doc-tab-diff"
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
            data-testid="doc-tab-full"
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
      )}
      <Button
        variant="outline"
        size="xs"
        onClick={() => {
          editBaseVersionRef.current = serverVersionRef.current;
          setEditing(true);
        }}
        disabled={loading || (mode === 'agent_md' && !projectId)}
      >
        <Pencil className="size-3.5" />
        编辑
      </Button>
    </div>
  );

  return (
    <div className="flex h-full flex-col">
      {modalHeader ? (
        <header className="flex h-12 shrink-0 items-center justify-between gap-3 border-b border-border px-5">
          <div className="flex min-w-0 items-center gap-2.5">
            <div className="flex size-7 shrink-0 items-center justify-center rounded-md bg-muted">
              {modalHeader.icon}
            </div>
            <div className="min-w-0">
              <DialogTitle className="truncate text-sm font-semibold text-foreground">
                {modalHeader.title}
              </DialogTitle>
              <DialogDescription className="truncate font-mono text-[11px] text-muted-foreground">
                {modalHeader.subtitle}
              </DialogDescription>
            </div>
          </div>

          <div className="flex shrink-0 items-center gap-1.5">
            {actionButtons}
            <span aria-hidden="true" className="mx-1 h-4 w-px bg-border" />
            <Button
              variant="ghost"
              size="icon-xs"
              onClick={modalHeader.onClose}
              aria-label="关闭文档弹窗"
              title="关闭 (ESC)"
            >
              <X className="size-4" />
            </Button>
          </div>
        </header>
      ) : (
        <div className="flex items-center justify-end gap-2 border-b border-border/80 bg-muted/25 px-5 py-2">
          <div className="flex items-center gap-1.5 shrink-0">{actionButtons}</div>
        </div>
      )}

      {error && (
        <div className="px-5 pt-3">
          <Banner tone="error" title="保存或读取失败" description={error} />
        </div>
      )}

      {staleNotice && (
        <div className="px-5 pt-3">
          <Banner
            tone="warning"
            title="文档已在后台更新"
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
                setError(null);
              }}
            >
              <RefreshCw className="size-3" />
              载入最新版本
            </Button>
          </Banner>
        </div>
      )}

      <div className="flex-1 overflow-auto px-6 py-5 workbench-scroll">
        {loading ? (
          <div className="flex items-center justify-center gap-2 py-12 text-xs text-muted-foreground">
            <Loader2 className="size-4 animate-spin" />
            <span>正在加载文档…</span>
          </div>
        ) : editing ? (
          <Textarea
            aria-label={mode === 'company_manual' ? '公司产品手册内容' : '项目记忆内容'}
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            disabled={saving}
            readOnly={saving}
            className="min-h-[420px] h-full font-mono text-xs leading-relaxed resize-none"
            placeholder="请输入文档正文…"
          />
        ) : aiDiff && viewMode === 'diff' ? (
          <AiDiffView diff={aiDiff} />
        ) : serverContent.trim().length > 0 ? (
          <MarkdownContent
            content={mode === 'agent_md' ? humanizeBusinessText(serverContent) : serverContent}
          />
        ) : (
          <div className="rounded-lg border border-dashed border-border p-6 text-center text-xs text-muted-foreground">
            当前暂无内容，点击右上角「编辑」即可补充。
          </div>
        )}
      </div>
    </div>
  );
}
