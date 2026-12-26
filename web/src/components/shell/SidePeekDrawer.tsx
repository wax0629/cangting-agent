import * as React from 'react';
import { BookOpen, Brain, CheckSquare, ChevronLeft, ChevronRight, FileCheck2, Quote, X } from 'lucide-react';
import { pathBasename } from '../../lib/utils';
import { useWorkbench, type SidePeekTarget } from '../../store/WorkbenchContext';
import { BoardItemPeekPanel, DeliverablePeekPanel } from '../../views';
import {
  Button,
  Dialog,
  DialogContent,
} from '../ui';
import { MarkdownDocPeek } from './MarkdownDocPeek';
import { SourceQuoteViewer } from './SourceQuoteViewer';

function isModalDocPeek(target: SidePeekTarget | null): target is { kind: 'company_manual' } | { kind: 'agent_md' } {
  return target?.kind === 'company_manual' || target?.kind === 'agent_md';
}

function getPeekHeader(target: SidePeekTarget): {
  title: string;
  subtitle: string;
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
        subtitle: target.path,
        icon: <FileCheck2 className="size-3.5 text-foreground/80" />,
      };
    case 'company_manual':
      return {
        title: '沧汀产品与业务手册',
        subtitle: 'company/product-manual.md',
        icon: <BookOpen className="size-3.5 text-foreground/80" />,
      };
    case 'agent_md':
      return {
        title: '项目记忆与守则',
        subtitle: 'AGENT.md',
        icon: <Brain className="size-3.5 text-foreground/80" />,
      };
    case 'board_item':
      return {
        title: '看板事项详情',
        subtitle: target.itemId,
        icon: <CheckSquare className="size-3.5 text-emerald-600" />,
      };
  }
}

function EvidenceNavigation({ target }: { target: Extract<SidePeekTarget, { kind: 'evidence' }> }) {
  const { openSidePeek } = useWorkbench();
  const { group } = target;
  if (!group || group.items.length < 2) return null;
  const { items, index, raisedCount } = group;
  const goTo = (next: number) => {
    const ref = items[next];
    if (!ref) return;
    openSidePeek({
      ...target,
      sourcePath: ref.source_path,
      quote: ref.quote,
      group: { ...group, index: next },
    });
  };

  return (
    <nav
      aria-label="原话核对"
      className="flex shrink-0 flex-wrap items-center justify-between gap-1 border-b border-border px-4 py-1.5 text-xs"
    >
      <div className="flex items-center gap-1">
        {raisedCount !== undefined && raisedCount > 0 && raisedCount < items.length ? (
          <>
            <Button
              size="xxs"
              variant={index < raisedCount ? 'secondary' : 'ghost'}
              aria-pressed={index < raisedCount}
              onClick={() => goTo(0)}
            >
              提出依据 {raisedCount}
            </Button>
            <Button
              size="xxs"
              variant={index >= raisedCount ? 'secondary' : 'ghost'}
              aria-pressed={index >= raisedCount}
              onClick={() => goTo(raisedCount)}
            >
              解决依据 {items.length - raisedCount}
            </Button>
          </>
        ) : (
          <span className="text-muted-foreground">
            {raisedCount === undefined ? '原文依据' : raisedCount ? '提出依据' : '解决依据'}
          </span>
        )}
      </div>
      <div className="flex items-center gap-1">
        <Button
          size="icon-xs"
          variant="ghost"
          aria-label="上一条原话"
          disabled={index === 0}
          onClick={() => goTo(index - 1)}
        >
          <ChevronLeft />
        </Button>
        <span aria-live="polite" className="tabular-nums">{index + 1} / {items.length}</span>
        <Button
          size="icon-xs"
          variant="ghost"
          aria-label="下一条原话"
          disabled={index === items.length - 1}
          onClick={() => goTo(index + 1)}
        >
          <ChevronRight />
        </Button>
      </div>
    </nav>
  );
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
    closeSidePeek,
    selectedProjectId,
    refreshVersion,
    createProjectModalOpen,
    addSourceModalOpen,
    resetDialogOpen,
    pushToast,
  } = useWorkbench();

  const [docDirty, setDocDirty] = React.useState(false);
  const drawerRef = React.useRef<HTMLElement>(null);
  const bodyRef = React.useRef<HTMLDivElement>(null);

  const hasOpenModal = createProjectModalOpen || addSourceModalOpen || resetDialogOpen;
  const isDocModal = isModalDocPeek(sidePeek);
  const peekKind = sidePeek?.kind ?? null;

  React.useLayoutEffect(() => {
    if (peekKind !== 'evidence') return;
    const drawer = drawerRef.current;
    const trigger = document.activeElement;
    drawer?.focus({ preventScroll: true });
    return () => {
      if (
        trigger instanceof HTMLElement &&
        trigger.isConnected &&
        (document.activeElement === document.body || drawer?.contains(document.activeElement))
      ) {
        trigger.focus({ preventScroll: true });
      }
    };
  }, [peekKind]);

  React.useLayoutEffect(() => {
    if (peekKind === 'evidence' && bodyRef.current) bodyRef.current.scrollTop = 0;
  }, [peekKind, sidePeekSeq]);

  React.useEffect(() => {
    setDocDirty(false);
  }, [peekKind]);

  const warnUnsavedDocEdit = React.useCallback(() => {
    pushToast({
      tone: 'warning',
      title: '当前有未保存的修改',
      description: '请先点击「保存」或「取消」退出编辑后再关闭窗口。',
    });
  }, [pushToast]);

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
      closeSidePeek();
    };
    window.addEventListener('keydown', handleKeyDown);
    return () => {
      window.removeEventListener('keydown', handleKeyDown);
    };
  }, [sidePeek, isDocModal, hasOpenModal, closeSidePeek]);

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
              onDirtyChange={setDocDirty}
              modalHeader={{
                title: header.title,
                subtitle: header.subtitle,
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
        onClick={closeSidePeek}
        className="absolute inset-0 z-10 bg-black/[0.03] transition-opacity"
      />
      <aside
        ref={drawerRef}
        tabIndex={-1}
        role="complementary"
        aria-label={header.title}
        data-testid="side-peek-drawer"
        data-peek-kind={sidePeek.kind}
        className="absolute inset-y-0 right-0 z-20 flex w-[480px] max-w-full flex-col border-l border-border bg-white shadow-xl"
      >
        <header className="flex h-11 shrink-0 items-center justify-between gap-2 border-b border-border px-4">
          <div className="flex min-w-0 items-center gap-2">
            <div className="flex size-6 shrink-0 items-center justify-center rounded-md bg-muted">
              {header.icon}
            </div>
            <div className="min-w-0">
              <div title={header.title} className="truncate text-xs font-semibold text-foreground">
                {header.title}
              </div>
              <div title={header.subtitle} className="truncate font-mono text-[11px] text-muted-foreground">
                {header.subtitle}
              </div>
            </div>
          </div>

          <Button
            variant="ghost"
            size="icon-xs"
            onClick={closeSidePeek}
            aria-label="关闭侧边抽屉"
            title="关闭 (ESC)"
          >
            <X className="size-4" />
          </Button>
        </header>

        {sidePeek.kind === 'evidence' && <EvidenceNavigation target={sidePeek} />}

        <div ref={bodyRef} className="min-h-0 flex-1 overflow-auto workbench-scroll">
          {sidePeek.kind === 'evidence' && selectedProjectId && (
            <SourceQuoteViewer
              key={`${selectedProjectId}::${sidePeek.sourcePath}`}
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
            />
          )}

          {sidePeek.kind === 'board_item' && (
            <BoardItemPeekPanel itemId={sidePeek.itemId} />
          )}
        </div>
      </aside>
    </>
  );
}
