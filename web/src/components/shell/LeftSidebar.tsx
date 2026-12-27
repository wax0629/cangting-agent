import * as React from 'react';
import {
  BookOpen,
  ClipboardList,
  FolderKanban,
  FolderOpen,
  Loader2,
  PanelLeftClose,
  PanelLeftOpen,
  Plus,
  RotateCcw,
  Users,
  Waves,
} from 'lucide-react';
import { cn } from '../../lib/utils';
import {
  formatErrorMessage,
  useWorkbenchCore,
  type WorkbenchView,
} from '../../store/WorkbenchContext';
import {
  AiChangeDot,
  Badge,
  Banner,
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Input,
  ProjectStatusDot,
  Textarea,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '../ui';

const VIEW_ITEMS: {
  key: WorkbenchView;
  label: string;
  icon: React.ComponentType<{ className?: string }>;
}[] = [
  { key: 'board', label: '推进看板', icon: FolderKanban },
  { key: 'card', label: '项目卡与守则', icon: ClipboardList },
  { key: 'people', label: '人物与沟通边界', icon: Users },
  { key: 'docs', label: '资料库与交付件', icon: FolderOpen },
];

/** Collapsible left navigation rail for project switching, 4 views, company manual, and demo reset. */
export function LeftSidebar() {
  const {
    projects,
    projectsLoading,
    selectedProjectId,
    selectProject,
    projectDetail,
    activeView,
    setActiveView,
    leftSidebarCollapsed,
    toggleLeftSidebar,
    openSidePeek,
    createProjectModalOpen,
    setCreateProjectModalOpen,
    resetDialogOpen,
    setResetDialogOpen,
    createProject,
    resetWorkspace,
    pushToast,
    aiChanges,
  } = useWorkbenchCore();

  const [resetting, setResetting] = React.useState(false);

  const pendingCardUpdatesCount = React.useMemo(() => {
    if (!projectDetail || projectDetail.project.id !== selectedProjectId) return 0;
    const updates = projectDetail.project.card_updates ?? [];
    return updates.filter((cu) => cu.status === 'pending').length;
  }, [projectDetail, selectedProjectId]);

  const handleConfirmReset = async () => {
    setResetting(true);
    try {
      await resetWorkspace();
      setResetDialogOpen(false);
    } catch (err) {
      pushToast({
        tone: 'error',
        title: '恢复初始演示状态失败',
        description: formatErrorMessage(err),
      });
    } finally {
      setResetting(false);
    }
  };

  return (
    <>
      <aside
        data-testid="left-sidebar"
        data-collapsed={leftSidebarCollapsed ? 'true' : 'false'}
        className={cn(
          'flex h-full shrink-0 flex-col bg-sidebar text-sidebar-foreground transition-[width] duration-150 select-none',
          leftSidebarCollapsed ? 'w-[56px]' : 'w-[244px]'
        )}
      >
        <div
          className={cn(
            'flex h-14 shrink-0 items-center px-3 pt-1.5',
            leftSidebarCollapsed ? 'justify-center' : 'justify-between'
          )}
        >
          {!leftSidebarCollapsed && (
            <div className="flex min-w-0 items-center gap-2.5 px-1">
              <div className="flex size-7 shrink-0 items-center justify-center rounded-lg bg-primary text-primary-foreground shadow-2xs">
                <Waves className="size-4" />
              </div>
              <div className="min-w-0 space-y-0.5">
                <div className="truncate text-[13px] font-semibold leading-none text-foreground">
                  沧汀水下科技
                </div>
                <div className="truncate text-[10.5px] leading-none text-sidebar-muted">
                  AI 销售工作台
                </div>
              </div>
            </div>
          )}

          <Tooltip>
            <TooltipTrigger asChild>
              <Button
                variant="ghost"
                size="icon-xs"
                onClick={toggleLeftSidebar}
                aria-label={leftSidebarCollapsed ? '展开左侧导航栏' : '折叠左侧导航栏'}
              >
                {leftSidebarCollapsed ? (
                  <PanelLeftOpen className="size-4 text-sidebar-muted" />
                ) : (
                  <PanelLeftClose className="size-4 text-sidebar-muted" />
                )}
              </Button>
            </TooltipTrigger>
            <TooltipContent side="right">
              {leftSidebarCollapsed ? '展开导航栏' : '收起导航栏'}
            </TooltipContent>
          </Tooltip>
        </div>

        <div className="flex min-h-0 flex-1 flex-col overflow-y-auto px-2.5 py-3 workbench-scroll">
          {/* Section 1: Spacious Single-Row Projects */}
          <div className="space-y-1.5">
            {!leftSidebarCollapsed ? (
              <div className="flex items-center justify-between px-2.5 pb-1">
                <span className="text-[11px] font-medium tracking-wide text-sidebar-muted">
                  跟进项目
                  <span className="ml-1.5 tabular-nums opacity-75">{projects.length}</span>
                </span>
                <button
                  type="button"
                  onClick={() => setCreateProjectModalOpen(true)}
                  className="inline-flex items-center gap-0.5 rounded-md px-1.5 py-0.5 text-[11px] font-medium text-sidebar-muted transition-colors hover:bg-sidebar-accent hover:text-foreground cursor-pointer"
                >
                  <Plus className="size-3" />
                  新建项目
                </button>
              </div>
            ) : (
              <div className="flex justify-center pb-1">
                <Tooltip>
                  <TooltipTrigger asChild>
                    <Button
                      variant="ghost"
                      size="icon-xs"
                      onClick={() => setCreateProjectModalOpen(true)}
                      aria-label="新建项目"
                    >
                      <Plus className="size-3.5 text-sidebar-muted" />
                    </Button>
                  </TooltipTrigger>
                  <TooltipContent side="right">新建跟进项目</TooltipContent>
                </Tooltip>
              </div>
            )}

            {projectsLoading ? (
              <div className="flex items-center justify-center py-4 text-xs text-sidebar-muted">
                <Loader2 className="size-3.5 animate-spin" />
              </div>
            ) : projects.length === 0 ? (
              !leftSidebarCollapsed && (
                <div className="rounded-md border border-dashed border-sidebar-border px-3 py-4 text-center text-[11.5px] text-sidebar-muted">
                  暂无跟进项目
                </div>
              )
            ) : (
              <nav aria-label="跟进项目列表" className="space-y-1">
                {projects.map((proj) => {
                  const active = proj.id === selectedProjectId;
                  if (leftSidebarCollapsed) {
                    return (
                      <Tooltip key={proj.id}>
                        <TooltipTrigger asChild>
                          <button
                            type="button"
                            onClick={() => selectProject(proj.id)}
                            aria-label={`${proj.id} ${proj.name}`}
                            aria-current={active ? 'page' : undefined}
                            className={cn(
                              'mx-auto flex size-8 items-center justify-center rounded-md text-xs font-semibold transition-colors cursor-pointer',
                              active
                                ? 'bg-sidebar-accent text-sidebar-accent-foreground'
                                : 'text-sidebar-muted hover:bg-sidebar-accent/70 hover:text-foreground'
                            )}
                          >
                            {proj.name.slice(0, 1)}
                          </button>
                        </TooltipTrigger>
                        <TooltipContent side="right">
                          <div className="font-medium">{proj.name}</div>
                          <div className="opacity-80">
                            {proj.client_org} · {proj.stage}
                          </div>
                        </TooltipContent>
                      </Tooltip>
                    );
                  }

                  return (
                    <Tooltip key={proj.id}>
                      <TooltipTrigger asChild>
                        <button
                          type="button"
                          data-project-id={proj.id}
                          aria-current={active ? 'page' : undefined}
                          onClick={() => selectProject(proj.id)}
                          className={cn(
                            'flex h-9 w-full items-center gap-2.5 rounded-lg px-2.5 text-left text-[12.5px] transition-colors cursor-pointer',
                            active
                              ? 'bg-sidebar-accent font-medium text-sidebar-accent-foreground'
                              : 'text-sidebar-foreground/85 hover:bg-sidebar-accent/60 hover:text-foreground'
                          )}
                        >
                          <ProjectStatusDot status={proj.status} />
                          <span className="min-w-0 flex-1 truncate">{proj.name}</span>
                        </button>
                      </TooltipTrigger>
                      <TooltipContent side="right" className="max-w-60 space-y-0.5">
                        <div className="font-medium">{proj.name}</div>
                        <div className="text-[11px] opacity-85">{proj.stage}</div>
                        <div className="text-[11px] opacity-75">{proj.client_org}</div>
                      </TooltipContent>
                    </Tooltip>
                  );
                })}
              </nav>
            )}
          </div>

          <div className="my-4 h-px bg-sidebar-border/75" />

          {/* Section 2: Current Project 4 Views */}
          <div className="space-y-1.5">
            {!leftSidebarCollapsed && (
              <div className="px-2.5 pb-1 text-[11px] font-medium tracking-wide text-sidebar-muted">
                工作区视图
              </div>
            )}

            <nav aria-label="工作台视图切换" className="space-y-1">
              {VIEW_ITEMS.map((item) => {
                const Icon = item.icon;
                const active = activeView === item.key;
                const badgeCount = item.key === 'card' ? pendingCardUpdatesCount : 0;
                const aiViewCount = aiChanges.unseenViewCounts[item.key];

                if (leftSidebarCollapsed) {
                  return (
                    <Tooltip key={item.key}>
                      <TooltipTrigger asChild>
                        <button
                          type="button"
                          onClick={() => setActiveView(item.key)}
                          aria-label={item.label}
                          aria-current={active ? 'page' : undefined}
                          className={cn(
                            'relative mx-auto flex size-8 items-center justify-center rounded-md transition-colors cursor-pointer',
                            active
                              ? 'bg-sidebar-accent text-foreground'
                              : 'text-sidebar-muted hover:bg-sidebar-accent/60 hover:text-foreground'
                          )}
                        >
                          <Icon className="size-4" />
                          {badgeCount > 0 && (
                            <span
                              data-testid="pending-card-updates-badge"
                              className="absolute -right-0.5 -top-0.5 flex size-3.5 items-center justify-center rounded-full bg-amber-500 text-[9px] font-bold text-white tabular-nums"
                            >
                              {badgeCount}
                            </span>
                          )}
                          {aiViewCount > 0 && (
                            <AiChangeDot
                              testId={`nav-ai-dot-${item.key}`}
                              title={`AI 最近更新了 ${aiViewCount} 项`}
                              className={cn(
                                'absolute ring-sidebar',
                                badgeCount > 0 ? '-right-0.5 -bottom-0.5' : '-right-0.5 -top-0.5'
                              )}
                            />
                          )}
                        </button>
                      </TooltipTrigger>
                      <TooltipContent side="right">
                        {item.label}
                        {badgeCount > 0 ? `（${badgeCount} 项待拍板）` : ''}
                        {aiViewCount > 0 ? ` · AI 更新 ${aiViewCount} 项` : ''}
                      </TooltipContent>
                    </Tooltip>
                  );
                }

                return (
                  <button
                    key={item.key}
                    type="button"
                    data-view-nav={item.key}
                    aria-current={active ? 'page' : undefined}
                    onClick={() => setActiveView(item.key)}
                    className={cn(
                      'flex h-9 w-full items-center justify-between gap-2 rounded-lg px-2.5 text-[12.5px] transition-colors cursor-pointer',
                      active
                        ? 'bg-sidebar-accent font-medium text-sidebar-accent-foreground'
                        : 'text-sidebar-muted hover:bg-sidebar-accent/60 hover:text-foreground'
                    )}
                  >
                    <span className="inline-flex min-w-0 items-center gap-2.5">
                      <Icon className="size-4 shrink-0 opacity-80" />
                      <span className="truncate">{item.label}</span>
                    </span>
                    {(badgeCount > 0 || aiViewCount > 0) && (
                      <span className="inline-flex shrink-0 items-center gap-1.5">
                        {badgeCount > 0 && (
                          <Badge
                            variant="warning"
                            data-testid="pending-card-updates-badge"
                            className="shrink-0 px-1.5 py-0 text-[10px] tabular-nums"
                          >
                            {badgeCount}
                          </Badge>
                        )}
                        {aiViewCount > 0 && (
                          <AiChangeDot
                            testId={`nav-ai-dot-${item.key}`}
                            title={`AI 最近更新了 ${aiViewCount} 项`}
                            className="ring-sidebar"
                          />
                        )}
                      </span>
                    )}
                  </button>
                );
              })}
            </nav>
          </div>
        </div>

        {/* Footer: Global Company Manual & Demo Reset */}
        <div className="shrink-0 space-y-1 border-t border-sidebar-border/70 px-2.5 py-3">
          {leftSidebarCollapsed ? (
            <>
              <Tooltip>
                <TooltipTrigger asChild>
                  <Button
                    variant="ghost"
                    size="icon-xs"
                    className="mx-auto flex size-8"
                    onClick={() => openSidePeek({ kind: 'company_manual' })}
                    aria-label="公司产品手册"
                  >
                    <BookOpen className="size-4 text-sidebar-muted" />
                  </Button>
                </TooltipTrigger>
                <TooltipContent side="right">公司产品手册</TooltipContent>
              </Tooltip>
              <Tooltip>
                <TooltipTrigger asChild>
                  <Button
                    variant="ghost"
                    size="icon-xs"
                    className="mx-auto flex size-8"
                    onClick={() => setResetDialogOpen(true)}
                    aria-label="恢复初始演示状态"
                  >
                    <RotateCcw className="size-4 text-sidebar-muted" />
                  </Button>
                </TooltipTrigger>
                <TooltipContent side="right">恢复初始演示状态</TooltipContent>
              </Tooltip>
            </>
          ) : (
            <>
              <button
                type="button"
                onClick={() => openSidePeek({ kind: 'company_manual' })}
                className="flex h-8.5 w-full items-center gap-2.5 rounded-lg px-2.5 text-[12.5px] text-sidebar-foreground/85 transition-colors hover:bg-sidebar-accent/70 hover:text-foreground cursor-pointer"
              >
                <BookOpen className="size-4 shrink-0 text-sidebar-muted" />
                <span className="truncate">公司产品手册</span>
              </button>
              <button
                type="button"
                onClick={() => setResetDialogOpen(true)}
                className="flex h-8.5 w-full items-center gap-2.5 rounded-lg px-2.5 text-[12.5px] text-sidebar-muted transition-colors hover:bg-red-50/70 hover:text-red-700 cursor-pointer"
              >
                <RotateCcw className="size-4 shrink-0" />
                <span className="truncate">恢复初始演示状态</span>
              </button>
            </>
          )}
        </div>
      </aside>

      <CreateProjectDialog
        open={createProjectModalOpen}
        onOpenChange={setCreateProjectModalOpen}
        onCreate={createProject}
      />

      <Dialog open={resetDialogOpen} onOpenChange={setResetDialogOpen}>
        <DialogContent className="max-w-md">
          <DialogHeader>
            <DialogTitle>恢复初始演示状态？</DialogTitle>
            <DialogDescription>
              将重置全部工作区文件、项目卡更新、看板事项、交付草稿及 AI 对话历史，恢复至沧汀 3 个预置演示项目的初始基准状态。此操作不可撤销。
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button
              variant="outline"
              onClick={() => setResetDialogOpen(false)}
              disabled={resetting}
            >
              取消
            </Button>
            <Button
              variant="destructive"
              onClick={() => void handleConfirmReset()}
              disabled={resetting}
            >
              {resetting && <Loader2 className="size-3.5 animate-spin" />}
              确认重置
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}

function CreateProjectDialog({
  open,
  onOpenChange,
  onCreate,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreate: (input: {
    id?: string;
    name: string;
    client_org: string;
    partner_org?: string;
    stage?: string;
    summary?: string;
  }) => Promise<unknown>;
}) {
  const [id, setId] = React.useState('');
  const [name, setName] = React.useState('');
  const [clientOrg, setClientOrg] = React.useState('');
  const [partnerOrg, setPartnerOrg] = React.useState('');
  const [stage, setStage] = React.useState('');
  const [summary, setSummary] = React.useState('');
  const [submitting, setSubmitting] = React.useState(false);
  const [error, setError] = React.useState<string | null>(null);

  const handleSubmit = async (event: React.FormEvent) => {
    event.preventDefault();
    if (!name.trim() || !clientOrg.trim()) {
      setError('项目名称与客户单位为必填项');
      return;
    }
    setSubmitting(true);
    setError(null);
    try {
      await onCreate({
        id: id.trim() || undefined,
        name: name.trim(),
        client_org: clientOrg.trim(),
        partner_org: partnerOrg.trim() || undefined,
        stage: stage.trim() || undefined,
        summary: summary.trim() || undefined,
      });
      setId('');
      setName('');
      setClientOrg('');
      setPartnerOrg('');
      setStage('');
      setSummary('');
      onOpenChange(false);
    } catch (err) {
      setError(formatErrorMessage(err));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        onOpenChange(next);
        if (!next) setError(null);
      }}
    >
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>新建跟进项目</DialogTitle>
          <DialogDescription>
            创建空白销售项目工作区，方便沉淀拜访记录、干系人档案与推进事项。
          </DialogDescription>
        </DialogHeader>

        {error && <Banner tone="error" description={error} />}

        <form onSubmit={(e) => void handleSubmit(e)} className="space-y-3">
          <div className="grid grid-cols-2 gap-2.5">
            <div className="space-y-1">
              <label htmlFor="new-proj-name" className="text-xs font-medium text-foreground">
                项目名称 *
              </label>
              <Input
                id="new-proj-name"
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="例如：青江水库闸门巡检"
                required
              />
            </div>
            <div className="space-y-1">
              <label htmlFor="new-proj-id" className="text-xs font-medium text-foreground">
                项目编号（选填）
              </label>
              <Input
                id="new-proj-id"
                value={id}
                onChange={(e) => setId(e.target.value)}
                placeholder="留空自动生成"
              />
            </div>
          </div>

          <div className="grid grid-cols-2 gap-2.5">
            <div className="space-y-1">
              <label htmlFor="new-proj-client" className="text-xs font-medium text-foreground">
                客户单位 *
              </label>
              <Input
                id="new-proj-client"
                value={clientOrg}
                onChange={(e) => setClientOrg(e.target.value)}
                placeholder="例如：青江流域管理局"
                required
              />
            </div>
            <div className="space-y-1">
              <label htmlFor="new-proj-partner" className="text-xs font-medium text-foreground">
                渠道/合作方（选填）
              </label>
              <Input
                id="new-proj-partner"
                value={partnerOrg}
                onChange={(e) => setPartnerOrg(e.target.value)}
                placeholder="例如：华海工程总包"
              />
            </div>
          </div>

          <div className="space-y-1">
            <label htmlFor="new-proj-stage" className="text-xs font-medium text-foreground">
              当前阶段（选填，15字以内）
            </label>
            <Input
              id="new-proj-stage"
              value={stage}
              onChange={(e) => setStage(e.target.value)}
              placeholder="默认：初步接洽"
              maxLength={15}
            />
          </div>

          <div className="space-y-1">
            <label htmlFor="new-proj-summary" className="text-xs font-medium text-foreground">
              项目简述（选填）
            </label>
            <Textarea
              id="new-proj-summary"
              value={summary}
              onChange={(e) => setSummary(e.target.value)}
              rows={2}
              placeholder="简要记录客户需求背景与当前跟进重点…"
              maxLength={160}
            />
          </div>

          <DialogFooter>
            <Button
              variant="outline"
              onClick={() => onOpenChange(false)}
              disabled={submitting}
            >
              取消
            </Button>
            <Button type="submit" variant="brand" disabled={submitting}>
              {submitting && <Loader2 className="size-3.5 animate-spin" />}
              创建项目
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
