import * as React from 'react';
import { FileUp, Loader2, Sparkles } from 'lucide-react';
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
import { cn } from '../lib/utils';
import { formatErrorMessage, useModelUnavailable, useWorkbench } from '../store/WorkbenchContext';
import { describeApiConflict } from './viewShared';

function toSourceRelPath(rawName: string): string {
  const cleaned = rawName
    .trim()
    .replace(/^sources\//, '')
    .replace(/[\\/]/g, '-');
  if (!cleaned) return '';
  if (/\.(txt|md)$/i.test(cleaned)) {
    const stem = cleaned.replace(/\.(txt|md)$/i, '').trim();
    return stem ? `sources/${stem}.md` : '';
  }
  return `sources/${cleaned}.md`;
}

function isSupportedTextFile(file: File): boolean {
  const lower = file.name.toLowerCase();
  return lower.endsWith('.md') || lower.endsWith('.txt');
}

async function readTextFile(file: File): Promise<string> {
  if (typeof file.text === 'function') {
    const raw = await file.text();
    return raw.replace(/^\uFEFF/, '');
  }
  return new Promise<string>((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result ?? '').replace(/^\uFEFF/, ''));
    reader.onerror = () => reject(new Error('读取本地文件失败'));
    reader.readAsText(file, 'utf-8');
  });
}

/** AddSourceModal with local .md/.txt drag-drop/upload, duplicate overwrite guard, and dual Save / Save+Sync actions. */
export function AddSourceModal() {
  const {
    addSourceModalOpen,
    setAddSourceModalOpen,
    selectedProjectId,
    workspaceHardResetVersion,
    projectDetail,
    saveProjectDoc,
    submitPrompt,
    pushToast,
  } = useWorkbench();

  const [filename, setFilename] = React.useState('');
  const [content, setContent] = React.useState('');
  const [loadedFileName, setLoadedFileName] = React.useState<string | null>(null);
  const [isDragging, setIsDragging] = React.useState(false);
  const [overwriteConfirmedPath, setOverwriteConfirmedPath] = React.useState<string | null>(
    null
  );
  const [submitting, setSubmitting] = React.useState<'save' | 'sync' | null>(null);
  const [error, setError] = React.useState<{ title?: string; detail: string } | null>(null);
  const fileInputRef = React.useRef<HTMLInputElement | null>(null);
  const submittingRef = React.useRef<'save' | 'sync' | null>(submitting);
  submittingRef.current = submitting;

  const importSeqRef = React.useRef(0);
  const selectedProjectIdRef = React.useRef(selectedProjectId);
  selectedProjectIdRef.current = selectedProjectId;
  const modalOpenRef = React.useRef(addSourceModalOpen);
  modalOpenRef.current = addSourceModalOpen;
  const hardResetVersionRef = React.useRef(workspaceHardResetVersion);
  hardResetVersionRef.current = workspaceHardResetVersion;

  const modelUnavailable = useModelUnavailable();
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

  const resetForm = React.useCallback(() => {
    importSeqRef.current += 1;
    setFilename('');
    setContent('');
    setLoadedFileName(null);
    setIsDragging(false);
    setOverwriteConfirmedPath(null);
    setError(null);
  }, []);

  React.useEffect(() => {
    importSeqRef.current += 1;
    if (submittingRef.current === null) {
      resetForm();
    }
  }, [selectedProjectId, workspaceHardResetVersion, resetForm]);

  React.useEffect(() => {
    if (!addSourceModalOpen) {
      importSeqRef.current += 1;
    }
  }, [addSourceModalOpen]);

  const handleImportFile = async (file: File | null | undefined) => {
    if (!file) return;
    if (!isSupportedTextFile(file)) {
      setError({ detail: '仅支持导入 .md 或 .txt 纯文本文件' });
      return;
    }
    const seq = ++importSeqRef.current;
    const importProjectId = selectedProjectIdRef.current;
    const importResetVersion = hardResetVersionRef.current;
    const isStaleImport = () =>
      importSeqRef.current !== seq ||
      !modalOpenRef.current ||
      selectedProjectIdRef.current !== importProjectId ||
      hardResetVersionRef.current !== importResetVersion;

    try {
      const text = await readTextFile(file);
      if (isStaleImport()) return;
      if (!text.trim()) {
        setError({ detail: `文件 ${file.name} 内容为空` });
        return;
      }
      const normalizedTitle = file.name.toLowerCase().endsWith('.txt')
        ? `${file.name.slice(0, -4)}.md`
        : file.name;
      setFilename(normalizedTitle);
      setContent(text);
      setLoadedFileName(file.name);
      setOverwriteConfirmedPath(null);
      setError(null);
    } catch (err) {
      if (isStaleImport()) return;
      setError({ detail: formatErrorMessage(err) });
    }
  };

  const handleAction = async (mode: 'save' | 'sync') => {
    if (!activeDetail) {
      setError({ detail: '当前项目尚未加载完成，请稍后重试' });
      return;
    }
    if (!relPath) {
      setError({ detail: '请填写资料文件名（例如：2026-04-12-微信补充.md）' });
      return;
    }
    if (!content.trim()) {
      setError({ detail: '请填写资料正文内容' });
      return;
    }
    if (duplicateSource && !overwriteConfirmed) {
      setError({
        detail: `已存在同名资料 ${relPath}，请更换文件名，或勾选下方「确认覆盖已有资料」后再提交。`,
      });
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
      setError(describeApiConflict(err, '保存资料失败'));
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
          title: '资料已保存，已请求助手同步项目',
          description: `${targetProjectId} · ${submittedPath}`,
        });
      } catch (err) {
        pushToast({
          tone: 'warning',
          title: '资料已保存，未能启动项目同步',
          description: `${targetProjectId} · ${submittedPath}。稍后可在助手中同步，无需再次保存。\n${formatErrorMessage(err)}`,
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
          importSeqRef.current += 1;
          setIsDragging(false);
          setOverwriteConfirmedPath(null);
          setError(null);
        }
      }}
    >
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>添加新资料</DialogTitle>
          <DialogDescription>
            {activeDetail ? `${activeDetail.project.name} · ${activeDetail.project.id}` : '当前项目'}
          </DialogDescription>
        </DialogHeader>

        {error && (
          <Banner
            tone="error"
            title={error.title}
            description={error.detail}
            data-testid="add-source-error-banner"
          />
        )}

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
          <div
            data-testid="add-source-dropzone"
            onDragOver={(e) => {
              e.preventDefault();
              setIsDragging(true);
            }}
            onDragLeave={(e) => {
              e.preventDefault();
              if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
                setIsDragging(false);
              }
            }}
            onDrop={(e) => {
              e.preventDefault();
              setIsDragging(false);
              if (submitting !== null) return;
              const file = e.dataTransfer?.files?.[0];
              void handleImportFile(file);
            }}
            className={cn(
              'flex items-center justify-between gap-3 rounded-lg border border-dashed px-3 py-2.5 text-xs transition-colors',
              isDragging
                ? 'border-brand bg-brand-soft/60 text-brand'
                : 'border-border bg-muted/35 text-muted-foreground'
            )}
          >
            <div className="flex min-w-0 items-center gap-2">
              <FileUp className="size-4 shrink-0 text-muted-foreground" />
              <span className="truncate">
                {loadedFileName
                  ? `已载入本地文件：${loadedFileName}`
                  : '拖入本地 .md / .txt 文件，或点击右侧选择文件导入'}
              </span>
            </div>
            <input
              ref={fileInputRef}
              type="file"
              accept=".md,.txt,text/markdown,text/plain"
              data-testid="add-source-file-input"
              className="hidden"
              onChange={(e) => {
                const file = e.target.files?.[0];
                void handleImportFile(file);
                e.target.value = '';
              }}
            />
            <Button
              type="button"
              variant="outline"
              size="xxs"
              onClick={() => fileInputRef.current?.click()}
              disabled={submitting !== null}
            >
              选择文件
            </Button>
          </div>

          <div className="space-y-1">
            <div className="flex items-center justify-between gap-2">
              <label htmlFor="add-source-filename" className="text-xs font-medium text-foreground">
                资料文件名
              </label>
              {relPath && (
                <span className="font-mono text-[11px] text-muted-foreground">
                  将保存至 {relPath}
                </span>
              )}
            </div>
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

        {modelUnavailable && (
          <p className="text-xs text-muted-foreground">
            助手暂不可用，建议先保存资料，稍后在助手中同步项目。
          </p>
        )}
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
