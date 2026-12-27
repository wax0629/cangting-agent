import * as React from 'react';
import {
  ArrowLeft,
  BookOpen,
  Brain,
  CheckSquare,
  ExternalLink,
  FileCheck2,
  FileDiff,
  Quote,
  X,
} from 'lucide-react';
import { pathBasename } from '../../lib/utils';
import { useWorkbenchCore, type SidePeekTarget, type WorkbenchView } from '../../store/WorkbenchContext';
import { BoardItemPeekPanel, DeliverablePeekPanel } from '../../views';
import {
  AiDiffView,
  Button,
  Dialog,
  DialogContent,
} from '../ui';
import { MarkdownDocPeek } from './MarkdownDocPeek';
import { SourceQuoteViewer } from './SourceQuoteViewer';

const VIEW_LABEL: Record<WorkbenchView, string> = {
  board: '推进看板',
  card: '项目卡与守则',
  people: '人物与沟通边界',
  docs: '资料库与交付件',
};

function isModalDocPeek(
  target: SidePeekTarget | null
): target is { kind: 'company_manual' } | { kind: 'agent_md'; aiDiff?: import('../../lib/aiDiff').AiFileDiff } {
  return target?.kind === 'company_manual' || target?.kind === 'agent_md';
}

function getPeekHeader(target: SidePeekTarget): {
  title: string;
  subtitle?: string;
  icon: React.ReactNode;
} {
  switch (target.kind) {
    case 'evidence':
      return {
        title: target.title ?? (target.quote ? '原文证据定位' : '原始资料预览'),
        subtitle: pathBasename(target.sourcePath),
        icon: <Quote className="size-3.5 text-amber-600" />,
      };
    case 'deliverable':
      return {
        title: '交付草稿审校',
        subtitle: pathBasename(target.path),
        icon: <FileCheck2 className="size-3.5 text-foreground/80" />,
      };
    case 'company_manual':
      return {
        title: '沧汀产品与业务手册',
        subtitle: '公司标准口径与服务边界',
        icon: <BookOpen className="size-3.5 text-foreground/80" />,
      };
    case 'agent_md':
      return {
        title: '项目记忆与守则',
        subtitle: '项目长期记忆与跟进纪要',
        icon: <Brain className="size-3.5 text-foreground/80" />,
      };
    case 'board_item':
      return {
        title: '看板事项详情',
        icon: <CheckSquare className="size-3.5 text-emerald-600" />,
      };
    case 'ai_diff':
      return {
        title: '本轮 AI 改动对比',
        subtitle: target.diff.title,
        icon: <FileDiff className="size-3.5 text-emerald-600" />,
      };
  }
}

/**
 * Renders long-form standalone documents (`company_manual` / `agent_md`) in a spacious
 * centered modal dialog, while keeping contextual side-by-side panels (`evidence` /
 * `deliverable` / `board_item`) as a non-squeezing Side Peek drawer inside Column 2
 * with click-outside dismissal.
 */
export function SidePeekDrawer() {
  const {
    sidePeek,
    sidePeekSeq,
    openSidePeek,
    closeSidePeek,
    setSidePeekDirty,
    setActiveView,
    selectedProjectId,
    refreshVersion,
    createProjectModalOpen,
    addSourceModalOpen,
    resetDialogOpen,
    pushToast,
  } = useWorkbenchCore();

  const [docDirty, setDocDirty] = React.useState(false);

  const hasOpenModal = createProjectModalOpen || addSourceModalOpen || resetDialogOpen;
  const isDocModal = isModalDocPeek(sidePeek);
  const peekIdentity = !sidePeek
    ? ''
    : sidePeek.kind === 'deliverable'
      ? `deliverable:${sidePeek.path}`
      : sidePeek.kind === 'board_item'
        ? `board_item:${sidePeek.itemId}`
        : sidePeek.kind === 'evidence'
          ? `evidence:${sidePeek.sourcePath}`
          : sidePeek.kind;

  React.useEffect(() => {
    setDocDirty(false);
    setSidePeekDirty(false);
  }, [peekIdentity, selectedProjectId, setSidePeekDirty]);

  React.useEffect(() => {
    setSidePeekDirty(docDirty);
  }, [docDirty, setSidePeekDirty]);

  React.useEffect(() => {
    return () => {
      setSidePeekDirty(false);
    };
  }, [setSidePeekDirty]);

  const warnUnsavedDocEdit = React.useCallback(() => {
    pushToast({
      tone: 'warning',
      title: '当前有未保存的修改',
      description: '请先点击「保存」或「取消」退出编辑后再关闭窗口。',
    });
  }, [pushToast]);

  const handleRequestPeekClose = React.useCallback(() => {
    if (docDirty) {
      warnUnsavedDocEdit();
      return;
    }
    closeSidePeek();
  }, [closeSidePeek, docDirty, warnUnsavedDocEdit]);

  React.useEffect(() => {
    if (!sidePeek || isDocModal) return;
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      // Respect top-layer modals: Radix consumes Escape via preventDefault() before the event bubbles to window.
      if (
        event.defaultPrevented ||
        hasOpenModal ||
        document.querySelector('[role="dialog"][data-state="open"]')
      ) {
        return;
      }
      event.preventDefault();
      handleRequestPeekClose();
    };
    window.addEventListener('keydown', handleKeyDown);
    return () => {
      window.removeEventListener('keydown', handleKeyDown);
    };
  }, [sidePeek, isDocModal, hasOpenModal, handleRequestPeekClose]);

  if (!sidePeek) {
    return null;
  }

  const header = getPeekHeader(sidePeek);

  if (isDocModal) {
    const handleRequestDocClose = () => {
      if (docDirty) {
        warnUnsavedDocEdit();
        return;
      }
      closeSidePeek();
    };

    return (
      <Dialog
        open
        onOpenChange={(open) => {
          if (!open) handleRequestDocClose();
        }}
      >
        <DialogContent
          hideClose
          data-testid="doc-modal-dialog"
          data-peek-kind={sidePeek.kind}
          onEscapeKeyDown={(event) => {
            if (hasOpenModal) {
              event.preventDefault();
              return;
            }
            if (docDirty) {
              event.preventDefault();
              warnUnsavedDocEdit();
            }
          }}
          onInteractOutside={(event) => {
            if (docDirty) {
              event.preventDefault();
              warnUnsavedDocEdit();
            }
          }}
          className="flex h-[82vh] max-h-[82vh] w-[calc(100%-2rem)] max-w-3xl flex-col gap-0 overflow-hidden p-0"
        >
          <div className="min-h-0 flex-1 overflow-hidden">
            <MarkdownDocPeek
              mode={sidePeek.kind}
              projectId={selectedProjectId}
              aiDiff={sidePeek.kind === 'agent_md' ? sidePeek.aiDiff : undefined}
              onDirtyChange={setDocDirty}
              modalHeader={{
                title: header.title,
                subtitle: header.subtitle ?? '',
                icon: header.icon,
                onClose: handleRequestDocClose,
              }}
            />
          </div>
        </DialogContent>
      </Dialog>
    );
  }

  return (
    <>
      <div
        data-testid="side-peek-backdrop"
        aria-hidden="true"
        onClick={handleRequestPeekClose}
        className="absolute inset-0 z-10 bg-black/[0.03] transition-opacity"
      />
      <aside
        role="complementary"
        aria-label={header.title}
        data-testid="side-peek-drawer"
        data-peek-kind={sidePeek.kind}
        className="absolute inset-y-0 right-0 z-20 flex w-[480px] max-w-full flex-col border-l border-border bg-white shadow-xl"
      >
        <header className="flex h-11 shrink-0 items-center justify-between gap-2 border-b border-border px-4">
          <div className="flex min-w-0 items-center gap-2">
            {sidePeek.kind === 'board_item' && sidePeek.returnDiff && (
              <Button
                variant="ghost"
                size="icon-xs"
                data-testid="side-peek-back-to-diff"
                onClick={() => {
                  if (docDirty) {
                    warnUnsavedDocEdit();
                    return;
                  }
                  openSidePeek({ kind: 'ai_diff', diff: sidePeek.returnDiff! });
                }}
                aria-label="返回本轮改动对比"
                title="返回本轮改动对比"
              >
                <ArrowLeft className="size-3.5" />
              </Button>
            )}
            <div className="flex size-6 shrink-0 items-center justify-center rounded-md bg-muted">
              {header.icon}
            </div>
            <div className="min-w-0">
              <div className="truncate text-xs font-semibold text-foreground">
                {header.title}
              </div>
              {header.subtitle && (
                <div className="truncate font-mono text-[11px] text-muted-foreground">
                  {header.subtitle}
                </div>
              )}
            </div>
          </div>

          <div className="flex shrink-0 items-center gap-1.5">
            {sidePeek.kind === 'ai_diff' && sidePeek.diff.targetView && (
              <Button
                variant="outline"
                size="xxs"
                data-testid="ai-diff-open-view-btn"
                onClick={() => {
                  setActiveView(sidePeek.diff.targetView!);
                  closeSidePeek();
                }}
              >
                <ExternalLink className="size-3" />
                <span>前往{VIEW_LABEL[sidePeek.diff.targetView]}</span>
              </Button>
            )}
            <Button
              variant="ghost"
              size="icon-xs"
              onClick={handleRequestPeekClose}
              aria-label="关闭侧边抽屉"
              title="关闭 (ESC)"
            >
              <X className="size-4" />
            </Button>
          </div>
        </header>

        <div className="min-h-0 flex-1 overflow-auto workbench-scroll">
          {sidePeek.kind === 'evidence' && selectedProjectId && (
            <SourceQuoteViewer
              projectId={selectedProjectId}
              sourcePath={sidePeek.sourcePath}
              quote={sidePeek.quote}
              refreshVersion={refreshVersion}
              scrollTrigger={sidePeekSeq}
            />
          )}

          {sidePeek.kind === 'deliverable' && selectedProjectId && (
            <DeliverablePeekPanel
              projectId={selectedProjectId}
              path={sidePeek.path}
              aiDiff={sidePeek.aiDiff}
              onDirtyChange={setDocDirty}
            />
          )}

          {sidePeek.kind === 'board_item' && (
            <BoardItemPeekPanel
              itemId={sidePeek.itemId}
              onDirtyChange={setDocDirty}
            />
          )}

          {sidePeek.kind === 'ai_diff' && (
            <div data-testid="ai-diff-peek-panel" className="p-4">
              <AiDiffView
                diff={sidePeek.diff}
                onOpenBoardItem={(itemId) => {
                  setActiveView('board');
                  openSidePeek({
                    kind: 'board_item',
                    itemId,
                    returnDiff: sidePeek.diff,
                  });
                }}
              />
            </div>
          )}
        </div>
      </aside>
    </>
  );
}
