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
    projectDetail,
    saveProjectDoc,
    submitPrompt,
    pushToast,
  } = useWorkbench();

  const [filename, setFilename] = React.useState('');
  const [content, setContent] = React.useState('');
  const [submitting, setSubmitting] = React.useState<'save' | 'sync' | null>(null);
  const [error, setError] = React.useState<string | null>(null);

  const resetForm = () => {
    setFilename('');
    setContent('');
    setError(null);
  };

  const handleAction = async (mode: 'save' | 'sync') => {
    const relPath = toSourceRelPath(filename);
    if (!relPath) {
      setError('请填写资料文件名（例如：2026-04-12-微信补充.md）');
      return;
    }
    if (!content.trim()) {
      setError('请填写资料正文内容');
      return;
    }

    setSubmitting(mode);
    setError(null);
    try {
      await saveProjectDoc(relPath, content);
    } catch (err) {
      setError(formatErrorMessage(err));
      setSubmitting(null);
      return;
    }

    if (mode === 'sync') {
      try {
        await submitPrompt(
          `我刚新增了资料 ${relPath}，请阅读新资料并同步更新项目卡、看板事项、人物边界与相关交付草稿。`,
          { openCopilot: true }
        );
        pushToast({
          tone: 'success',
          title: '已保存资料并通知助手同步',
          description: relPath,
        });
      } catch (err) {
        pushToast({
          tone: 'warning',
          title: '资料已保存，但自动触发 AI 同步失败',
          description: `${relPath} · ${formatErrorMessage(err)}`,
        });
      }
    } else {
      pushToast({
        tone: 'success',
        title: '已保存新资料',
        description: relPath,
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
        if (!open) setError(null);
      }}
    >
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>添加新资料</DialogTitle>
          <DialogDescription>
            保存纯 Markdown 原始材料到 {projectDetail?.project.id ?? '当前项目'} 的
            sources/ 目录（不含 YAML 头）。
          </DialogDescription>
        </DialogHeader>

        {error && <Banner tone="error" description={error} />}

        <div className="space-y-3">
          <div className="space-y-1">
            <label htmlFor="add-source-filename" className="text-xs font-medium text-foreground">
              资料文件名
            </label>
            <Input
              id="add-source-filename"
              value={filename}
              onChange={(e) => setFilename(e.target.value)}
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
            disabled={submitting !== null}
          >
            {submitting === 'save' && <Loader2 className="size-3.5 animate-spin" />}
            仅保存资料
          </Button>
          <Button
            variant="brand"
            onClick={() => void handleAction('sync')}
            disabled={submitting !== null}
          >
            {submitting === 'sync' ? (
              <Loader2 className="size-3.5 animate-spin" />
            ) : (
              <Sparkles className="size-3.5" />
            )}
            保存并让助手同步项目
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
