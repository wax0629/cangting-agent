import * as React from 'react';
import { Loader2, Sparkles } from 'lucide-react';
import {
  Banner,
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Input,
  Textarea,
} from '../components/ui';
import { formatErrorMessage, useWorkbench } from '../store/WorkbenchContext';

function toSourceRelPath(rawName: string): string {
  const cleaned = rawName
    .trim()
    .replace(/^sources\//, '')
    .replace(/[\\/]/g, '-');
  if (!cleaned) return '';
  return cleaned.endsWith('.md') ? `sources/${cleaned}` : `sources/${cleaned}.md`;
}

/** AddSourceModal slot (enriched with file drag-drop by M5-2 inside `web/src/views/`). */
export function AddSourceModal() {
  const {
    addSourceModalOpen,
    setAddSourceModalOpen,
    selectedProjectId,
    projectDetail,
    saveProjectDoc,
    submitPrompt,
    pushToast,
  } = useWorkbench();

  const [filename, setFilename] = React.useState('');
  const [content, setContent] = React.useState('');
  const [overwriteConfirmedPath, setOverwriteConfirmedPath] = React.useState<string | null>(
    null
  );
  const [submitting, setSubmitting] = React.useState<'save' | 'sync' | null>(null);
  const [error, setError] = React.useState<string | null>(null);

  const activeDetail =
    projectDetail && projectDetail.project.id === selectedProjectId ? projectDetail : null;
  const relPath = toSourceRelPath(filename);
  const duplicateSource = React.useMemo(
    () =>
      relPath && activeDetail
        ? activeDetail.sources.find((entry) => entry.rel_path === relPath) ?? null
        : null,
    [activeDetail, relPath]
  );
  const overwriteConfirmed = Boolean(duplicateSource && overwriteConfirmedPath === relPath);

  const resetForm = () => {
    setFilename('');
    setContent('');
    setOverwriteConfirmedPath(null);
    setError(null);
  };

  const handleAction = async (mode: 'save' | 'sync') => {
    if (!activeDetail) {
      setError('当前项目尚未加载完成，请稍后重试');
      return;
    }
    if (!relPath) {
      setError('请填写资料文件名（例如：2026-04-12-微信补充.md）');
      return;
    }
    if (!content.trim()) {
      setError('请填写资料正文内容');
      return;
    }
    if (duplicateSource && !overwriteConfirmed) {
      setError(`已存在同名资料 ${relPath}，请更换文件名，或勾选下方「确认覆盖已有资料」后再提交。`);
      return;
    }

    // Bind both save and optional Agent sync to the project snapshot at submission time.
    const targetProjectId = activeDetail.project.id;
    const submittedPath = relPath;
    const submittedContent = content;

    setSubmitting(mode);
    setError(null);
    try {
      await saveProjectDoc(submittedPath, submittedContent, {
        projectId: targetProjectId,
      });
    } catch (err) {
      setError(formatErrorMessage(err));
      setSubmitting(null);
      return;
    }

    if (mode === 'sync') {
      try {
        await submitPrompt(
          `我刚新增了资料 ${submittedPath}，请阅读新资料并同步更新项目卡、看板事项、人物边界与相关交付草稿。`,
          { projectId: targetProjectId, openCopilot: true }
        );
        pushToast({
          tone: 'success',
          title: '已保存资料并通知助手同步',
          description: `${targetProjectId} · ${submittedPath}`,
        });
      } catch (err) {
        pushToast({
          tone: 'warning',
          title: '资料已保存，但自动触发 AI 同步失败',
          description: `${targetProjectId} · ${submittedPath} · ${formatErrorMessage(err)}`,
        });
      }
    } else {
      pushToast({
        tone: 'success',
        title: duplicateSource ? '已覆盖更新资料' : '已保存新资料',
        description: `${targetProjectId} · ${submittedPath}`,
      });
    }

    resetForm();
    setAddSourceModalOpen(false);
    setSubmitting(null);
  };

  return (
    <Dialog
      open={addSourceModalOpen}
      onOpenChange={(open) => {
        setAddSourceModalOpen(open);
        if (!open) {
          setOverwriteConfirmedPath(null);
          setError(null);
        }
      }}
    >
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>添加新资料</DialogTitle>
          <DialogDescription>
            保存纯 Markdown 原始材料到 {activeDetail?.project.id ?? '当前项目'} 的
            sources/ 目录（不含 YAML 头）。
          </DialogDescription>
        </DialogHeader>

        {error && <Banner tone="error" description={error} />}

        {duplicateSource && (
          <Banner
            tone="warning"
            title={`已存在同名资料 ${relPath}`}
            description="直接保存将替换原有资料内容；建议修改文件名，或明确勾选确认覆盖。"
          >
            <label className="mt-2 inline-flex items-center gap-2 text-xs font-medium text-amber-950 cursor-pointer select-none">
              <input
                type="checkbox"
                data-testid="confirm-overwrite-source"
                checked={overwriteConfirmed}
                onChange={(e) => {
                  setOverwriteConfirmedPath(e.target.checked ? relPath : null);
                  if (e.target.checked) setError(null);
                }}
                className="size-3.5 rounded border-amber-400 accent-amber-600"
              />
              <span>确认覆盖已有资料 {relPath}</span>
            </label>
          </Banner>
        )}

        <div className="space-y-3">
          <div className="space-y-1">
            <label htmlFor="add-source-filename" className="text-xs font-medium text-foreground">
              资料文件名
            </label>
            <Input
              id="add-source-filename"
              value={filename}
              onChange={(e) => {
                setFilename(e.target.value);
                setError(null);
              }}
              placeholder="例如：2026-04-12-客户微信补充.md"
            />
          </div>

          <div className="space-y-1">
            <label htmlFor="add-source-content" className="text-xs font-medium text-foreground">
              资料正文（纯 Markdown）
            </label>
            <Textarea
              id="add-source-content"
              value={content}
              onChange={(e) => setContent(e.target.value)}
              rows={8}
              placeholder="粘贴拜访纪要、客户微信或邮件原文…"
            />
          </div>
        </div>

        <DialogFooter>
          <Button
            variant="outline"
            onClick={() => void handleAction('save')}
            disabled={submitting !== null || !activeDetail}
          >
            {submitting === 'save' && <Loader2 className="size-3.5 animate-spin" />}
            {overwriteConfirmed ? '确认覆盖并保存' : '仅保存资料'}
          </Button>
          <Button
            variant="brand"
            onClick={() => void handleAction('sync')}
            disabled={submitting !== null || !activeDetail}
          >
            {submitting === 'sync' ? (
              <Loader2 className="size-3.5 animate-spin" />
            ) : (
              <Sparkles className="size-3.5" />
            )}
            {overwriteConfirmed ? '确认覆盖并同步项目' : '保存并让助手同步项目'}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
