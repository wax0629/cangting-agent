import * as React from 'react';
import { Eye, Loader2, Pencil, RefreshCw, Save, ShieldCheck } from 'lucide-react';
import { apiClient } from '../../api/client';
import { formatErrorMessage, useWorkbench } from '../../store/WorkbenchContext';
import { Badge } from '../ui/badge';
import { Button } from '../ui/button';
import { MarkdownContent } from '../ui/markdown';
import { Textarea } from '../ui/textarea';
import { Banner } from '../ui/toast';

export interface MarkdownDocPeekProps {
  mode: 'company_manual' | 'agent_md';
  projectId: string | null;
}

/**
 * Side Peek preview/editor for `company/product-manual.md` (AI read-only, human editable,
 * independent of selected project) and `projects/<id>/AGENT.md` (sourced solely from the
 * active project detail snapshot to prevent stale GET races across resets).
 */
export function MarkdownDocPeek({ mode, projectId }: MarkdownDocPeekProps) {
  const {
    projectDetail,
    projectLoading,
    workspaceResetVersion,
    saveProjectDoc,
    pushToast,
  } = useWorkbench();

  const [serverContent, setServerContent] = React.useState('');
  const [draft, setDraft] = React.useState('');
  const [editing, setEditing] = React.useState(false);
  const [loading, setLoading] = React.useState(true);
  const [saving, setSaving] = React.useState(false);
  const [error, setError] = React.useState<string | null>(null);
  const [staleNotice, setStaleNotice] = React.useState(false);

  const serverContentRef = React.useRef('');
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
        setServerContent(res.content);
        if (wasInitial || !isDirtyRef.current) {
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
    if (switchingProject) {
      loadedAgentProjectRef.current = projectId;
      serverContentRef.current = latestAgentMD;
      setServerContent(latestAgentMD);
      setDraft(latestAgentMD);
      setEditing(false);
      setStaleNotice(false);
      setError(null);
      setLoading(false);
      return;
    }

    setLoading(false);
    if (latestAgentMD === serverContentRef.current) return;
    serverContentRef.current = latestAgentMD;
    setServerContent(latestAgentMD);
    if (isDirtyRef.current) {
      setStaleNotice(true);
    } else {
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
        const res = await apiClient.putCompanyManual({ content: submittedDraft });
        if (activeModeRef.current === 'company_manual') {
          serverContentRef.current = res.content;
          setServerContent(res.content);
          setDraft(res.content);
          setEditing(false);
          setStaleNotice(false);
        }
      } else if (targetProjectId) {
        const res = await saveProjectDoc('AGENT.md', submittedDraft, {
          projectId: targetProjectId,
        });
        if (
          activeModeRef.current === 'agent_md' &&
          activeProjectIdRef.current === targetProjectId
        ) {
          serverContentRef.current = res.content;
          setServerContent(res.content);
          setDraft(res.content);
          setEditing(false);
          setStaleNotice(false);
        }
      }
      pushToast({
        tone: 'success',
        title:
          targetMode === 'company_manual' ? '已保存公司产品手册' : '已保存项目记忆 AGENT.md',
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

  return (
    <div className="flex h-full flex-col">
      <div className="flex items-center justify-between gap-2 border-b border-border bg-muted/40 px-4 py-2">
        <div className="flex items-center gap-2 min-w-0">
          {mode === 'company_manual' ? (
            <Badge variant="info">
              <ShieldCheck className="size-3" />
              AI 硬只读 · 人工可维护
            </Badge>
          ) : (
            <Badge variant="outline">人机共管 · 立即约束审校</Badge>
          )}
        </div>

        <div className="flex items-center gap-1.5 shrink-0">
          {editing ? (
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
                variant="brand"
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
            <Button
              variant="outline"
              size="xs"
              onClick={() => setEditing(true)}
              disabled={loading || (mode === 'agent_md' && !projectId)}
            >
              <Pencil className="size-3.5" />
              编辑
            </Button>
          )}
        </div>
      </div>

      {error && (
        <div className="px-4 pt-3">
          <Banner tone="error" title="保存或读取失败" description={error} />
        </div>
      )}

      {staleNotice && (
        <div className="px-4 pt-3">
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
                setDraft(serverContent);
                setStaleNotice(false);
              }}
            >
              <RefreshCw className="size-3" />
              载入最新版本
            </Button>
          </Banner>
        </div>
      )}

      <div className="flex-1 overflow-auto p-4 workbench-scroll">
        {loading ? (
          <div className="flex items-center justify-center gap-2 py-12 text-xs text-muted-foreground">
            <Loader2 className="size-4 animate-spin" />
            <span>正在加载文档…</span>
          </div>
        ) : editing ? (
          <Textarea
            aria-label={mode === 'company_manual' ? '公司产品手册内容' : '项目记忆 AGENT.md 内容'}
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            disabled={saving}
            readOnly={saving}
            className="min-h-[420px] h-full font-mono text-xs leading-relaxed resize-none"
            placeholder="请输入纯 Markdown 正文（不含 YAML frontmatter）…"
          />
        ) : serverContent.trim().length > 0 ? (
          <MarkdownContent content={serverContent} />
        ) : (
          <div className="rounded-lg border border-dashed border-border p-6 text-center text-xs text-muted-foreground">
            当前暂无内容，点击右上角「编辑」即可补充。
          </div>
        )}
      </div>
    </div>
  );
}
