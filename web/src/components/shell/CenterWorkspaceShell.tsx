import {
  Brain,
  Loader2,
  PanelRightClose,
  PanelRightOpen,
  Plus,
  RefreshCw,
} from 'lucide-react';
import type { ProjectStatus } from '../../api/types';
import { formatErrorMessage, useWorkbenchCore } from '../../store/WorkbenchContext';
import { BoardView, DocsView, PeopleView, ProjectCardView } from '../../views';
import { AiChangeDot, Badge, Banner, Button, ProjectStatusDot, Tooltip, TooltipContent, TooltipTrigger } from '../ui';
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
    aiChanges,
  } = useWorkbenchCore();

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
      <header className="flex h-12 shrink-0 items-center justify-between gap-3 border-b border-border/80 px-4">
        <div className="flex min-w-0 flex-1 items-center gap-2 overflow-hidden">
          {project ? (
            <>
              <ProjectStatusDot
                status={project.status}
                className="shrink-0"
              />
              <h1
                title={`${project.name}（${project.client_org}${project.partner_org ? ` · ${project.partner_org}` : ''}）`}
                className="min-w-0 flex-1 truncate text-[13.5px] font-semibold tracking-tight text-foreground"
              >
                {project.name}
              </h1>
              {project.stage && (
                <Badge
                  variant="muted"
                  className="hidden max-w-[152px] shrink-0 border-border/60 bg-muted/55 px-2 py-0.5 text-[11px] font-normal text-muted-foreground @3xl:inline-flex"
                  title={`${statusLabel[project.status]} · ${project.stage}`}
                >
                  {project.stage}
                </Badge>
              )}
            </>
          ) : (
            <span className="truncate text-xs text-muted-foreground">
              {isLoading ? '正在加载项目工作台…' : '请选择或新建跟进项目'}
            </span>
          )}
        </div>

        <div className="flex shrink-0 items-center gap-1.5">
          <Tooltip>
            <TooltipTrigger asChild>
              <Button
                variant="ghost"
                size="xs"
                disabled={!project}
                onClick={() => openSidePeek({ kind: 'agent_md' })}
                title={aiChanges.agentMdUnseen ? '项目记忆与跟进纪要（AI 刚更新）' : '项目记忆与跟进纪要'}
                aria-label="项目记忆"
                className="relative text-muted-foreground hover:text-foreground"
              >
                <Brain className="size-3.5" />
                <span className="hidden @xl:inline">项目记忆</span>
                {aiChanges.agentMdUnseen && (
                  <AiChangeDot
                    testId="agent-md-ai-dot"
                    title="AI 最近更新了项目记忆"
                    className="absolute right-0.5 top-0.5"
                  />
                )}
              </Button>
            </TooltipTrigger>
            <TooltipContent side="bottom">
              {aiChanges.agentMdUnseen ? '项目记忆与跟进纪要（AI 刚更新）' : '项目记忆与跟进纪要'}
            </TooltipContent>
          </Tooltip>

          <Button
            variant="default"
            size="xs"
            disabled={!project}
            onClick={() => setAddSourceModalOpen(true)}
            aria-label="添加资料"
          >
            <Plus className="size-3.5" />
            <span className="hidden @sm:inline">添加资料</span>
          </Button>

          <Tooltip>
            <TooltipTrigger asChild>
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
                <span className="hidden @2xl:inline">AI 助手</span>
              </Button>
            </TooltipTrigger>
            <TooltipContent side="bottom">
              {rightPanelOpen ? '收起 AI 助手栏' : '展开 AI 助手栏'}
            </TooltipContent>
          </Tooltip>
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
