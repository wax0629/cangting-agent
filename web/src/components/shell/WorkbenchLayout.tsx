import * as React from 'react';
import { CopilotPanel } from '../../copilot';
import {
  MAX_RIGHT_PANEL_WIDTH,
  MIN_RIGHT_PANEL_WIDTH,
  useWorkbench,
} from '../../store/WorkbenchContext';
import { AddSourceModal } from '../../views';
import { ToastViewport, TooltipProvider } from '../ui';
import { CenterWorkspaceShell } from './CenterWorkspaceShell';
import { LeftSidebar } from './LeftSidebar';

/**
 * Strict three-column horizontal workbench layout:
 * 1) Collapsible LeftSidebar
 * 2) Full-width CenterWorkspaceShell (with non-squeezing absolute SidePeekDrawer inside)
 * 3) Collapsible & resizable RightCopilot panel
 */
export function WorkbenchLayout() {
  const {
    rightPanelOpen,
    rightPanelWidth,
    setRightPanelWidth,
    toasts,
    dismissToast,
  } = useWorkbench();

  const [dragging, setDragging] = React.useState(false);
  const dragCleanupRef = React.useRef<(() => void) | null>(null);

  React.useEffect(() => {
    return () => {
      dragCleanupRef.current?.();
      dragCleanupRef.current = null;
    };
  }, []);

  const handleResizePointerDown = (event: React.PointerEvent<HTMLDivElement>) => {
    event.preventDefault();
    dragCleanupRef.current?.();

    const startX = event.clientX;
    const startWidth = rightPanelWidth;
    setDragging(true);

    const onPointerMove = (moveEvent: PointerEvent) => {
      const delta = startX - moveEvent.clientX;
      setRightPanelWidth(startWidth + delta);
    };

    const cleanup = () => {
      window.removeEventListener('pointermove', onPointerMove);
      window.removeEventListener('pointerup', cleanup);
      window.removeEventListener('pointercancel', cleanup);
      setDragging(false);
      dragCleanupRef.current = null;
    };

    dragCleanupRef.current = cleanup;
    window.addEventListener('pointermove', onPointerMove);
    window.addEventListener('pointerup', cleanup);
    window.addEventListener('pointercancel', cleanup);
  };

  const handleResizeKeyDown = (event: React.KeyboardEvent<HTMLDivElement>) => {
    if (event.key === 'ArrowLeft') {
      event.preventDefault();
      setRightPanelWidth(rightPanelWidth + 24);
    } else if (event.key === 'ArrowRight') {
      event.preventDefault();
      setRightPanelWidth(rightPanelWidth - 24);
    }
  };

  return (
    <TooltipProvider>
      <div
        data-testid="workbench-shell"
        className="flex h-screen w-screen overflow-hidden bg-background text-foreground"
      >
        <LeftSidebar />

        <div className="flex h-full min-w-0 flex-1 overflow-hidden">
          <CenterWorkspaceShell />

          {rightPanelOpen && (
            <>
              <div
                role="separator"
                tabIndex={0}
                aria-label="调整 AI 助手栏宽度"
                aria-orientation="vertical"
                aria-valuemin={MIN_RIGHT_PANEL_WIDTH}
                aria-valuemax={MAX_RIGHT_PANEL_WIDTH}
                aria-valuenow={rightPanelWidth}
                onPointerDown={handleResizePointerDown}
                onKeyDown={handleResizeKeyDown}
                className={
                  dragging
                    ? 'w-1 shrink-0 cursor-col-resize bg-brand/50 transition-colors'
                    : 'w-1 shrink-0 cursor-col-resize bg-border/80 transition-colors hover:bg-brand/40 focus-visible:bg-brand/50 focus-visible:outline-none'
                }
              />
              <aside
                data-testid="right-copilot-shell"
                style={{ width: `${rightPanelWidth}px` }}
                className="flex h-full shrink-0 flex-col overflow-hidden bg-surface"
              >
                <CopilotPanel />
              </aside>
            </>
          )}
        </div>
      </div>

      <AddSourceModal />
      <ToastViewport toasts={toasts} onDismiss={dismissToast} />
    </TooltipProvider>
  );
}
