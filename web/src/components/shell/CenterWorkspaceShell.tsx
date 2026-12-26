import {
  Brain,
  Building2,
  Loader2,
  PanelRightClose,
  PanelRightOpen,
  Plus,
  RefreshCw,
} from 'lucide-react';
import type { ProjectStatus } from '../../api/types';
import { formatErrorMessage, useWorkbench } from '../../store/WorkbenchContext';
import { BoardView, DocsView, PeopleView, ProjectCardView } from '../../views';
import { Badge, Banner, Button, ProjectStatusDot } from '../ui';
import { LastDiffBanner } from './LastDiffBanner';
import { SidePeekDrawer } from './SidePeekDrawer';

const statusLabel: Record<ProjectStatus, string> = {
  active: '跟进中',
  on_hold: '暂缓',
  closed: '已结项',
};

/**
 * Center Column 2 shell: project topbar, LastDiff banner, full-width active view canvas,
 * and absolute-positioned SidePeekDrawer inside the canvas container.
 */
export function CenterWorkspaceShell() {
  const {
    selectedProjectId,
    projectDetail,
    projectLoading,
    projectsLoading,
    projectsError,
    projectError,
    activeView,
    rightPanelOpen,
    toggleRightPanel,
    openSidePeek,
    setAddSourceModalOpen,
    refreshCurrentProject,
  } = useWorkbench();

  const project =
    projectDetail && projectDetail.project.id === selectedProjectId
      ? projectDetail.project
      : null;
  const activeError = selectedProjectId ? projectError : projectsError ?? projectError;
  const isLoading = !project && (projectLoading || (!selectedProjectId && projectsLoading));

  return (
    <main
      data-testid="center-workspace-shell"
      className="@container relative flex h-full min-w-0 flex-1 flex-col overflow-hidden rounded-lg border border-border bg-white shadow-2xs"
    >
      <header className="grid shrink-0 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-2 gap-y-0.5 border-b border-border/80 px-3.5 py-1.5 @lg:px-4">
        {project ? (
          <>
            <h1
              title={project.name}
              className="line-clamp-2 wrap-anywhere text-balance text-[13px] font-semibold text-foreground"
            >
              {project.name}
            </h1>
            <div className="col-span-2 row-start-2 flex min-w-0 items-center gap-2 text-[11px] text-muted-foreground">
              <span className="max-w-1/3 truncate font-mono font-medium" title={project.id}>
                {project.id}
              </span>
              <span className="inline-flex min-w-0 items-center gap-1">
                <Building2 className="size-3.5 shrink-0 opacity-70" />
                <span className="truncate" title={project.client_org}>{project.client_org}</span>
                {project.partner_org && (
                  <span className="hidden truncate @lg:inline" title={project.partner_org}>
                    · {project.partner_org}
                  </span>
                )}
              </span>
              <Badge
                variant="muted"
                className="max-w-[42%] gap-1.5"
                title={`${statusLabel[project.status]} · ${project.stage}`}
              >
                <ProjectStatusDot status={project.status} />
                <span className="min-w-0 truncate">
                  {statusLabel[project.status]}{project.stage && ` · ${project.stage}`}
                </span>
              </Badge>
            </div>
          </>
        ) : (
          <span className="truncate text-xs text-muted-foreground">
            {isLoading ? '正在加载项目工作台…' : '请选择或新建跟进项目'}
          </span>
        )}
        <div className="col-start-2 row-start-1 flex items-center gap-1.5">
          <Button
            variant="ghost"
            size="xs"
            disabled={!project}
            onClick={() => openSidePeek({ kind: 'agent_md' })}
            title="项目记忆 AGENT.md"
            className="text-muted-foreground hover:text-foreground"
          >
            <Brain className="size-3.5" />
            <span className="hidden @md:inline">项目记忆</span>
          </Button>

          <Button
            variant="default"
            size="xs"
            disabled={!project}
            onClick={() => setAddSourceModalOpen(true)}
          >
            <Plus className="size-3.5" />
            <span>添加资料</span>
          </Button>

          <Button
            variant={rightPanelOpen ? 'secondary' : 'outline'}
            size="xs"
            onClick={toggleRightPanel}
            aria-pressed={rightPanelOpen}
            aria-label={rightPanelOpen ? '收起 AI 助手' : '展开 AI 助手'}
          >
            {rightPanelOpen ? (
              <PanelRightClose className="size-3.5" />
            ) : (
              <PanelRightOpen className="size-3.5" />
            )}
            <span className="hidden @lg:inline">AI 助手</span>
          </Button>
        </div>
      </header>

      <LastDiffBanner />

      {/* Mount SidePeekDrawer inside the below-header canvas container so topbar controls and LastDiffBanner stay uncovered */}
      <div
        data-testid="center-canvas-container"
        className="relative flex min-h-0 flex-1 flex-col overflow-hidden"
      >
        <div
          data-testid="center-view-canvas"
          className="min-h-0 flex-1 overflow-auto bg-white workbench-scroll"
        >
          {activeError && !project ? (
            <div className="mx-auto max-w-lg p-6">
              <Banner
                tone="error"
                title={selectedProjectId ? '加载项目详情失败' : '加载项目列表失败'}
                description={formatErrorMessage(activeError)}
              >
                <Button
                  variant="outline"
                  size="xs"
                  className="mt-2"
                  onClick={() => void refreshCurrentProject({ silent: false })}
                >
                  <RefreshCw className="size-3.5" />
                  重试
                </Button>
              </Banner>
            </div>
          ) : isLoading ? (
            <div className="flex h-full items-center justify-center gap-2 text-xs text-muted-foreground">
              <Loader2 className="size-4 animate-spin" />
              <span>正在加载项目数据…</span>
            </div>
          ) : !project ? (
            <div className="flex h-full items-center justify-center p-6 text-xs text-muted-foreground">
              请从左侧选择一个跟进项目，或点击「新建项目」开始。
            </div>
          ) : (
            <>
              {activeView === 'board' && <BoardView />}
              {activeView === 'card' && <ProjectCardView />}
              {activeView === 'people' && <PeopleView />}
              {activeView === 'docs' && <DocsView />}
            </>
          )}
        </div>

        {/* Absolute overlay strictly inside Column 2 below header: never shrinks view canvas or overlaps Column 3 */}
        <SidePeekDrawer />
      </div>
    </main>
  );
}
