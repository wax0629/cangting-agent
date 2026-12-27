import * as React from 'react';
import { CopilotPanel } from '../../copilot';
import {
  MAX_RIGHT_PANEL_WIDTH,
  MIN_RIGHT_PANEL_WIDTH,
  useWorkbenchCore,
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
    leftSidebarCollapsed,
    rightPanelOpen,
    rightPanelWidth,
    setRightPanelWidth,
    toasts,
    dismissToast,
  } = useWorkbenchCore();

  const [dragging, setDragging] = React.useState(false);
  const dragCleanupRef = React.useRef<(() => void) | null>(null);

  const clampRightPanelForViewport = React.useCallback(
    (desiredWidth: number) => {
      if (typeof window === 'undefined' || !window.innerWidth) {
        return desiredWidth;
      }
      const leftWidth = leftSidebarCollapsed ? 56 : 244;
      const minCenterWidth = 440;
      const maxAllowed = Math.max(
        MIN_RIGHT_PANEL_WIDTH,
        Math.min(MAX_RIGHT_PANEL_WIDTH, window.innerWidth - leftWidth - minCenterWidth - 24)
      );
      return Math.min(desiredWidth, maxAllowed);
    },
    [leftSidebarCollapsed]
  );

  React.useEffect(() => {
    const onResize = () => {
      setRightPanelWidth(clampRightPanelForViewport(rightPanelWidth));
    };
    window.addEventListener('resize', onResize);
    return () => window.removeEventListener('resize', onResize);
  }, [clampRightPanelForViewport, rightPanelWidth, setRightPanelWidth]);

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
      setRightPanelWidth(clampRightPanelForViewport(startWidth + delta));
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
      setRightPanelWidth(clampRightPanelForViewport(rightPanelWidth + 24));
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

        <div className="flex h-full min-w-0 flex-1 overflow-hidden py-2 pr-2">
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
                className="group relative flex w-2 shrink-0 cursor-col-resize items-center justify-center focus-visible:outline-none"
              >
                <span
                  aria-hidden="true"
                  className={
                    dragging
                      ? 'h-full w-0.5 rounded-full bg-foreground/25 transition-colors'
                      : 'h-12 w-0.5 rounded-full bg-transparent transition-all group-hover:h-full group-hover:bg-foreground/15 group-focus-visible:h-full group-focus-visible:bg-foreground/25'
                  }
                />
              </div>
              <aside
                data-testid="right-copilot-shell"
                style={{ width: `${rightPanelWidth}px` }}
                className="flex h-full shrink-0 flex-col overflow-hidden rounded-lg border border-border bg-white shadow-2xs"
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
