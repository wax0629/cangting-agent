import * as React from 'react';
import Markdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import { Eye, Loader2, Pencil, RefreshCw, Save, ShieldCheck } from 'lucide-react';
import { apiClient } from '../../api/client';
import { formatErrorMessage, useWorkbench } from '../../store/WorkbenchContext';
import { Badge } from '../ui/badge';
import { Button } from '../ui/button';
import { Textarea } from '../ui/textarea';
import { Banner } from '../ui/toast';

export interface MarkdownDocPeekProps {
  mode: 'company_manual' | 'agent_md';
  projectId: string | null;
}

/**
 * Side Peek preview/editor for `company/product-manual.md` (AI read-only, human editable)
 * and `projects/<id>/AGENT.md` (co-maintained project memory).
 */
export function MarkdownDocPeek({ mode, projectId }: MarkdownDocPeekProps) {
  const { projectDetail, refreshVersion, refreshCurrentProject, pushToast } = useWorkbench();

  const [serverContent, setServerContent] = React.useState('');
  const [draft, setDraft] = React.useState('');
  const [editing, setEditing] = React.useState(false);
  const [loading, setLoading] = React.useState(true);
  const [saving, setSaving] = React.useState(false);
  const [error, setError] = React.useState<string | null>(null);
  const [staleNotice, setStaleNotice] = React.useState(false);

  const serverContentRef = React.useRef('');
  const isDirty = editing && draft !== serverContent;
  const isDirtyRef = React.useRef(isDirty);
  isDirtyRef.current = isDirty;

  const loadContent = React.useCallback(
    async (signal?: AbortSignal, forceOverwrite = false) => {
      if (mode === 'agent_md' && !projectId) {
        serverContentRef.current = '';
        setServerContent('');
        setDraft('');
        setLoading(false);
        return;
      }
      setError(null);
      try {
        const res =
          mode === 'company_manual'
            ? await apiClient.getCompanyManual({ signal })
            : await apiClient.getProjectDoc(projectId!, 'AGENT.md', { signal });
        if (signal?.aborted) return;
        const changedOnServer = res.content !== serverContentRef.current;
        serverContentRef.current = res.content;
        setServerContent(res.content);
        if (!isDirtyRef.current || forceOverwrite) {
          setDraft(res.content);
          setStaleNotice(false);
        } else if (changedOnServer) {
          setStaleNotice(true);
        }
      } catch (err) {
        if (signal?.aborted) return;
        setError(formatErrorMessage(err));
      } finally {
        if (!signal?.aborted) {
          setLoading(false);
        }
      }
    },
    [mode, projectId]
  );

  React.useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setEditing(false);
    setStaleNotice(false);
    void loadContent(controller.signal, true);
    return () => controller.abort();
  }, [mode, projectId, loadContent]);

  // Sync background AGENT.md updates from the already-fetched project bundle without redundant GETs or false stale notices.
  React.useEffect(() => {
    if (refreshVersion === 0 || mode !== 'agent_md' || !projectId) return;
    if (!projectDetail || projectDetail.project.id !== projectId) return;
    const latestAgentMD = projectDetail.agent_md;
    if (latestAgentMD === serverContentRef.current) return;
    serverContentRef.current = latestAgentMD;
    setServerContent(latestAgentMD);
    if (isDirtyRef.current) {
      setStaleNotice(true);
    } else {
      setDraft(latestAgentMD);
      setStaleNotice(false);
    }
  }, [refreshVersion, mode, projectId, projectDetail]);

  const handleSave = async () => {
    setSaving(true);
    setError(null);
    try {
      if (mode === 'company_manual') {
        const res = await apiClient.putCompanyManual({ content: draft });
        serverContentRef.current = res.content;
        setServerContent(res.content);
        setDraft(res.content);
      } else if (projectId) {
        const res = await apiClient.putProjectDoc(projectId, {
          path: 'AGENT.md',
          content: draft,
        });
        serverContentRef.current = res.content;
        setServerContent(res.content);
        setDraft(res.content);
        await refreshCurrentProject({ silent: true });
      }
      setEditing(false);
      setStaleNotice(false);
      pushToast({
        tone: 'success',
        title: mode === 'company_manual' ? '已保存公司产品手册' : '已保存项目记忆 AGENT.md',
      });
    } catch (err) {
      setError(formatErrorMessage(err));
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
                保存
              </Button>
            </>
          ) : (
            <Button
              variant="outline"
              size="xs"
              onClick={() => setEditing(true)}
              disabled={loading}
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
            title="文档已在后台被助手更新"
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
            className="min-h-[420px] h-full font-mono text-xs leading-relaxed resize-none"
            placeholder="请输入纯 Markdown 正文（不含 YAML frontmatter）…"
          />
        ) : serverContent.trim().length > 0 ? (
          <div className="prose-workbench">
            <Markdown remarkPlugins={[remarkGfm]}>{serverContent}</Markdown>
          </div>
        ) : (
          <div className="rounded-lg border border-dashed border-border p-6 text-center text-xs text-muted-foreground">
            当前暂无内容，点击右上角「编辑」即可补充。
          </div>
        )}
      </div>
    </div>
  );
}
