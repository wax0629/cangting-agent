import * as React from 'react';
import { BookOpen, Brain, CheckSquare, FileCheck2, Quote, X } from 'lucide-react';
import { pathBasename } from '../../lib/utils';
import { useWorkbench, type SidePeekTarget } from '../../store/WorkbenchContext';
import { BoardItemPeekPanel, DeliverablePeekPanel } from '../../views';
import { Button } from '../ui/button';
import { MarkdownDocPeek } from './MarkdownDocPeek';
import { SourceQuoteViewer } from './SourceQuoteViewer';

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
        icon: <FileCheck2 className="size-3.5 text-brand" />,
      };
    case 'company_manual':
      return {
        title: '沧汀产品与业务手册',
        subtitle: 'company/product-manual.md',
        icon: <BookOpen className="size-3.5 text-blue-600" />,
      };
    case 'agent_md':
      return {
        title: '项目记忆与守则',
        subtitle: 'AGENT.md',
        icon: <Brain className="size-3.5 text-indigo-600" />,
      };
    case 'board_item':
      return {
        title: '看板事项详情',
        subtitle: target.itemId,
        icon: <CheckSquare className="size-3.5 text-emerald-600" />,
      };
  }
}

/**
 * Non-squeezing Side Peek overlay anchored strictly inside Column 2 (`CenterWorkspaceShell`).
 * Underlying main canvas width never shrinks, and Column 3 (`RightCopilot`) is never covered.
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
  } = useWorkbench();

  const hasOpenModal = createProjectModalOpen || addSourceModalOpen || resetDialogOpen;

  React.useEffect(() => {
    if (!sidePeek) return;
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
  }, [sidePeek, hasOpenModal, closeSidePeek]);

  if (!sidePeek) {
    return null;
  }

  const header = getPeekHeader(sidePeek);

  return (
    <aside
      role="complementary"
      aria-label={header.title}
      data-testid="side-peek-drawer"
      data-peek-kind={sidePeek.kind}
      className="absolute inset-y-0 right-0 z-20 flex w-[480px] max-w-full flex-col border-l border-border bg-surface shadow-xl"
    >
      <header className="flex h-12 shrink-0 items-center justify-between gap-2 border-b border-border px-4">
        <div className="flex min-w-0 items-center gap-2">
          <div className="flex size-6 shrink-0 items-center justify-center rounded-md bg-muted">
            {header.icon}
          </div>
          <div className="min-w-0">
            <div className="truncate text-xs font-semibold text-foreground">
              {header.title}
            </div>
            <div className="truncate font-mono text-[11px] text-muted-foreground">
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

        {sidePeek.kind === 'company_manual' && (
          <MarkdownDocPeek mode="company_manual" projectId={selectedProjectId} />
        )}

        {sidePeek.kind === 'agent_md' && (
          <MarkdownDocPeek mode="agent_md" projectId={selectedProjectId} />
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
  );
}
