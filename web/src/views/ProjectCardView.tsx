import * as React from 'react';
import {
  ArrowRight,
  Check,
  GitBranch,
  Loader2,
  Lock,
  Pencil,
  Plus,
  Save,
  Scale,
  ShieldAlert,
  Sparkles,
  Trash2,
  X,
} from 'lucide-react';
import type {
  CardUpdate,
  Conflict,
  ConflictSide,
  ProjectStatus,
  RuleItem,
  RuleLevel,
  Workstream,
  WorkstreamStatus,
} from '../api/types';
import {
  AiChangeDot,
  AiChangeTag,
  Badge,
  Banner,
  Button,
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
  Input,
  ProjectStatusDot,
  Select,
  Textarea,
} from '../components/ui';
import {
  aiCardUpdateKey,
  aiConflictKey,
  aiGuardrailKey,
  aiWorkstreamKey,
} from '../lib/aiChangeTracker';
import { buildCardUpdateContext, buildConflictContext } from '../lib/copilotContext';
import { cn } from '../lib/utils';
import { formatErrorMessage, useWorkbenchCore } from '../store/WorkbenchContext';
import {
  EvidenceTriggerList,
  PERSON_ROLE_META,
  PROJECT_STATUS_LABEL,
  PROJECT_STATUS_OPTIONS,
  RuleLevelBadge,
  WORKSTREAM_STATUS_META,
  WORKSTREAM_STATUS_OPTIONS,
  createUniqueId,
  humanizeBusinessText,
} from './viewShared';

function sortCardUpdates(updates: CardUpdate[]): CardUpdate[] {
  const rank = (status: CardUpdate['status']) =>
    status === 'pending' ? 0 : status === 'confirmed' ? 1 : 2;
  return updates
    .map((cu, idx) => ({ cu, idx }))
    .sort((a, b) => rank(a.cu.status) - rank(b.cu.status) || a.idx - b.idx)
    .map((entry) => entry.cu);
}

/**
 * ProjectCardView: Circle Triage diff review for `card_updates`, editable project metadata,
 * workstreams, stakeholder conflicts comparison cards, and project guardrails (REDLINE / GUIDELINE).
 */
interface ConflictSideDraft extends ConflictSide {
  clearedEvidenceHint?: boolean;
}

export function ProjectCardView() {
  const {
    projectDetail,
    patchProject,
    mutateProject,
    decideCardUpdate,
    attachCopilotContext,
    pushToast,
    aiChanges,
    markAiChangeSeen,
  } = useWorkbenchCore();

  const [updateFilter, setUpdateFilter] = React.useState<'all' | 'pending'>('all');
  const [decidingId, setDecidingId] = React.useState<string | null>(null);
  const [pageError, setPageError] = React.useState<string | null>(null);

  const [editingMeta, setEditingMeta] = React.useState(false);
  const [metaDraft, setMetaDraft] = React.useState({
    name: '',
    client_org: '',
    partner_org: '',
    status: 'active' as ProjectStatus,
    stage: '',
    summary: '',
  });
  const [metaBaseline, setMetaBaseline] = React.useState<typeof metaDraft | null>(null);
  const [savingMeta, setSavingMeta] = React.useState(false);

  const [editingWsId, setEditingWsId] = React.useState<string | null>(null);
  const [wsDraft, setWsDraft] = React.useState<{
    title: string;
    status: WorkstreamStatus;
    summary: string;
  }>({ title: '', status: 'active', summary: '' });
  const [addingWs, setAddingWs] = React.useState(false);
  const [savingWs, setSavingWs] = React.useState(false);

  const [editingConflictId, setEditingConflictId] = React.useState<string | null>(null);
  const [addingConflict, setAddingConflict] = React.useState(false);
  const [conflictDraft, setConflictDraft] = React.useState<{
    topic: string;
    sides: ConflictSideDraft[];
  }>({ topic: '', sides: [] });
  const [savingConflict, setSavingConflict] = React.useState(false);

  const [editingRuleId, setEditingRuleId] = React.useState<string | null>(null);
  const [addingRule, setAddingRule] = React.useState(false);
  const [ruleDraft, setRuleDraft] = React.useState<{ level: RuleLevel; content: string }>({
    level: 'redline',
    content: '',
  });
  const [savingRule, setSavingRule] = React.useState(false);

  const projectId = projectDetail?.project.id ?? null;
  React.useEffect(() => {
    setPageError(null);
    setEditingMeta(false);
    setEditingWsId(null);
    setAddingWs(false);
    setEditingConflictId(null);
    setAddingConflict(false);
    setEditingRuleId(null);
    setAddingRule(false);
  }, [projectId]);

  if (!projectDetail) return null;

  const { project } = projectDetail;
  const peopleById = new Map(projectDetail.people.people.map((p) => [p.id, p]));
  const sortedUpdates = sortCardUpdates(project.card_updates);
  const pendingUpdatesCount = project.card_updates.filter((u) => u.status === 'pending').length;
  const visibleUpdates =
    updateFilter === 'pending'
      ? sortedUpdates.filter((u) => u.status === 'pending')
      : sortedUpdates;

  const handleDecision = async (update: CardUpdate, status: 'confirmed' | 'dismissed') => {
    markAiChangeSeen(aiCardUpdateKey(update.id));
    setDecidingId(update.id);
    setPageError(null);
    const seenItemVersion = projectDetail.card_update_versions?.[update.id];
    try {
      await decideCardUpdate(update.id, status, {
        projectId: project.id,
        expectedItemVersion: seenItemVersion,
      });
      pushToast({
        tone: 'success',
        title: status === 'confirmed' ? '已采纳并锁定项目卡更新' : '已忽略并锁定该条更新',
        description: update.field,
      });
    } catch (err) {
      setPageError(formatErrorMessage(err));
    } finally {
      setDecidingId(null);
    }
  };

  const openMetaEditor = () => {
    const initial = {
      name: project.name,
      client_org: project.client_org,
      partner_org: project.partner_org ?? '',
      status: project.status,
      stage: project.stage,
      summary: project.summary,
    };
    setMetaDraft(initial);
    setMetaBaseline(initial);
    setEditingMeta(true);
    setPageError(null);
  };

  const handleSaveMeta = async (e: React.FormEvent) => {
    e.preventDefault();
    const trimmed = {
      name: metaDraft.name.trim(),
      client_org: metaDraft.client_org.trim(),
      partner_org: metaDraft.partner_org.trim(),
      status: metaDraft.status,
      stage: metaDraft.stage.trim(),
      summary: metaDraft.summary.trim(),
    };
    const stageRunes = Array.from(trimmed.stage).length;
    const summaryRunes = Array.from(trimmed.summary).length;
    if (!trimmed.name || !trimmed.client_org) {
      setPageError('项目名称与客户单位不能为空');
      return;
    }
    if (stageRunes === 0 || stageRunes > 15) {
      setPageError(`当前阶段需为 1–15 个字符（当前 ${stageRunes} 字）`);
      return;
    }
    if (summaryRunes === 0 || summaryRunes > 160) {
      setPageError(`项目摘要需为 1–160 个字符（当前 ${summaryRunes} 字）`);
      return;
    }

    const base = metaBaseline;
    const patch: Partial<typeof trimmed> = {};
    if (!base || trimmed.name !== base.name) patch.name = trimmed.name;
    if (!base || trimmed.client_org !== base.client_org) patch.client_org = trimmed.client_org;
    if (!base || trimmed.partner_org !== base.partner_org) patch.partner_org = trimmed.partner_org;
    if (!base || trimmed.status !== base.status) patch.status = trimmed.status;
    if (!base || trimmed.stage !== base.stage) patch.stage = trimmed.stage;
    if (!base || trimmed.summary !== base.summary) patch.summary = trimmed.summary;

    if (Object.keys(patch).length === 0) {
      setEditingMeta(false);
      setMetaBaseline(null);
      return;
    }

    setSavingMeta(true);
    setPageError(null);
    try {
      await patchProject(patch, { projectId: project.id });
      setEditingMeta(false);
      setMetaBaseline(null);
      pushToast({ tone: 'success', title: '已保存项目基础信息' });
    } catch (err) {
      setPageError(formatErrorMessage(err));
    } finally {
      setSavingMeta(false);
    }
  };

  const handleSaveWorkstream = async (existingId: string | null) => {
    if (!wsDraft.title.trim()) {
      setPageError('工作线标题不能为空');
      return;
    }
    const wsPayload = {
      title: wsDraft.title.trim(),
      status: wsDraft.status,
      summary: wsDraft.summary.trim(),
    };
    setSavingWs(true);
    setPageError(null);
    try {
      await mutateProject(
        (latestProject) => {
          const nextWorkstreams: Workstream[] = existingId
            ? latestProject.workstreams.map((ws) =>
                ws.id === existingId ? { ...ws, ...wsPayload } : ws
              )
            : [
                ...latestProject.workstreams,
                {
                  id: createUniqueId(
                    'ws',
                    latestProject.workstreams.map((w) => w.id)
                  ),
                  ...wsPayload,
                },
              ];
          return { workstreams: nextWorkstreams };
        },
        { projectId: project.id }
      );
      setEditingWsId(null);
      setAddingWs(false);
      pushToast({ tone: 'success', title: existingId ? '已更新工作线' : '已新增工作线' });
    } catch (err) {
      setPageError(formatErrorMessage(err));
    } finally {
      setSavingWs(false);
    }
  };

  const handleDeleteWorkstream = async (id: string) => {
    setSavingWs(true);
    setPageError(null);
    try {
      await mutateProject(
        (latestProject) => ({
          workstreams: latestProject.workstreams.filter((ws) => ws.id !== id),
        }),
        { projectId: project.id }
      );
      pushToast({ tone: 'success', title: '已移除工作线' });
    } catch (err) {
      setPageError(formatErrorMessage(err));
    } finally {
      setSavingWs(false);
    }
  };

  const startAddConflict = () => {
    const firstPersonId = projectDetail.people.people[0]?.id ?? '';
    const secondPersonId =
      projectDetail.people.people[1]?.id ?? projectDetail.people.people[0]?.id ?? '';
    setConflictDraft({
      topic: '',
      sides: firstPersonId
        ? [
            { person_id: firstPersonId, stance: '', evidence: [] },
            ...(secondPersonId && secondPersonId !== firstPersonId
              ? [{ person_id: secondPersonId, stance: '', evidence: [] }]
              : []),
          ]
        : [],
    });
    setEditingConflictId(null);
    setAddingConflict(true);
    setPageError(null);
  };

  const startEditConflict = (conflict: Conflict) => {
    setConflictDraft({
      topic: conflict.topic,
      sides: conflict.sides.map((s) => ({ ...s, evidence: [...s.evidence] })),
    });
    setAddingConflict(false);
    setEditingConflictId(conflict.id);
    setPageError(null);
  };

  const handleSaveConflict = async (existingId: string | null) => {
    const topic = conflictDraft.topic.trim();
    if (!topic) {
      setPageError('分歧议题不能为空');
      return;
    }
    const validSides: ConflictSide[] = conflictDraft.sides
      .map((s) => ({
        person_id: s.person_id,
        stance: s.stance.trim(),
        evidence: s.evidence,
      }))
      .filter((s) => s.person_id && s.stance);
    if (validSides.length === 0) {
      setPageError('请至少填写一位干系人的立场观点');
      return;
    }

    setSavingConflict(true);
    setPageError(null);
    try {
      await mutateProject(
        (latestProject) => {
          const nextConflicts: Conflict[] = existingId
            ? latestProject.conflicts.map((c) =>
                c.id === existingId ? { ...c, topic, sides: validSides } : c
              )
            : [
                ...latestProject.conflicts,
                {
                  id: createUniqueId(
                    'cf',
                    latestProject.conflicts.map((c) => c.id)
                  ),
                  topic,
                  sides: validSides,
                },
              ];
          return { conflicts: nextConflicts };
        },
        { projectId: project.id }
      );
      setAddingConflict(false);
      setEditingConflictId(null);
      pushToast({ tone: 'success', title: existingId ? '已更新口径分歧' : '已新增口径分歧' });
    } catch (err) {
      setPageError(formatErrorMessage(err));
    } finally {
      setSavingConflict(false);
    }
  };

  const handleDeleteConflict = async (id: string) => {
    setSavingConflict(true);
    setPageError(null);
    try {
      await mutateProject(
        (latestProject) => ({
          conflicts: latestProject.conflicts.filter((c) => c.id !== id),
        }),
        { projectId: project.id }
      );
      pushToast({ tone: 'success', title: '已删除口径分歧' });
    } catch (err) {
      setPageError(formatErrorMessage(err));
    } finally {
      setSavingConflict(false);
    }
  };

  const handleSaveRule = async (existingId: string | null) => {
    const content = ruleDraft.content.trim();
    if (!content) {
      setPageError('规则内容不能为空');
      return;
    }
    const level = ruleDraft.level;
    setSavingRule(true);
    setPageError(null);
    try {
      await mutateProject(
        (latestProject) => {
          const nextGuardrails: RuleItem[] = existingId
            ? latestProject.guardrails.map((rule) =>
                rule.id === existingId ? { ...rule, level, content } : rule
              )
            : [
                ...latestProject.guardrails,
                {
                  id: createUniqueId(
                    'gr',
                    latestProject.guardrails.map((r) => r.id)
                  ),
                  level,
                  content,
                  evidence: [],
                },
              ];
          return { guardrails: nextGuardrails };
        },
        { projectId: project.id }
      );
      setEditingRuleId(null);
      setAddingRule(false);
      pushToast({
        tone: 'success',
        title: existingId ? '已更新项目守则' : '已新增项目守则',
        description: '新规则已立即对防火墙审校生效',
      });
    } catch (err) {
      setPageError(formatErrorMessage(err));
    } finally {
      setSavingRule(false);
    }
  };

  const handleDeleteRule = async (id: string) => {
    setSavingRule(true);
    setPageError(null);
    try {
      await mutateProject(
        (latestProject) => ({
          guardrails: latestProject.guardrails.filter((rule) => rule.id !== id),
        }),
        { projectId: project.id }
      );
      pushToast({ tone: 'success', title: '已删除项目守则' });
    } catch (err) {
      setPageError(formatErrorMessage(err));
    } finally {
      setSavingRule(false);
    }
  };

  return (
    <div data-testid="project-card-view" className="mx-auto max-w-4xl space-y-5 p-5 pb-10">
      <div className="flex flex-wrap items-center justify-between gap-2 pb-1">
        <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
          <span className="text-sm font-semibold tracking-tight text-foreground mr-1">
            项目卡与守则
          </span>
          <Badge variant={pendingUpdatesCount > 0 ? 'warning' : 'muted'}>
            待拍板 {pendingUpdatesCount}
          </Badge>
          <Badge variant="muted">工作线 {project.workstreams.length}</Badge>
          <Badge variant="muted">口径分歧 {project.conflicts.length}</Badge>
          <Badge variant="redline">
            硬红线 {project.guardrails.filter((g) => g.level === 'redline').length}
          </Badge>
        </div>
      </div>

      {pageError && <Banner tone="error" title="操作未完成" description={pageError} />}

      {/* Section 1: Circle Triage Card Updates */}
      <Card data-testid="card-updates-section">
        <CardHeader className="flex-row flex-wrap items-center justify-between gap-2">
          <div>
            <CardTitle>项目卡新旧对比审阅 ({project.card_updates.length})</CardTitle>
            <CardDescription>
              拍板「采纳确认」或「忽略」后将自动人工锁定，后续 AI 同步不会覆写回退。
            </CardDescription>
          </div>
          <div className="flex items-center gap-1 rounded-md bg-muted p-0.5 text-[11px]">
            <button
              type="button"
              onClick={() => setUpdateFilter('all')}
              className={cn(
                'rounded px-2 py-0.5 font-medium cursor-pointer',
                updateFilter === 'all'
                  ? 'bg-surface text-foreground shadow-2xs'
                  : 'text-muted-foreground hover:text-foreground'
              )}
            >
              全部 ({project.card_updates.length})
            </button>
            <button
              type="button"
              onClick={() => setUpdateFilter('pending')}
              className={cn(
                'rounded px-2 py-0.5 font-medium cursor-pointer',
                updateFilter === 'pending'
                  ? 'bg-surface text-foreground shadow-2xs'
                  : 'text-muted-foreground hover:text-foreground'
              )}
            >
              待拍板 ({pendingUpdatesCount})
            </button>
          </div>
        </CardHeader>

        <CardContent className="space-y-3">
          {visibleUpdates.length === 0 ? (
            <p className="rounded-md border border-dashed border-border py-6 text-center text-xs text-muted-foreground">
              {updateFilter === 'pending'
                ? '所有项目卡更新均已拍板锁定。'
                : '当前暂无待审阅的项目卡更新。'}
            </p>
          ) : (
            visibleUpdates.map((cu) => {
              const isDeciding = decidingId === cu.id;
              const aiBadge = aiChanges.unseenByKey.get(aiCardUpdateKey(cu.id));
              return (
                <div
                  key={cu.id}
                  data-testid={`card-update-${cu.id}`}
                  data-update-status={cu.status}
                  data-ai-changed={aiBadge ? aiBadge.kind : undefined}
                  onClick={() => {
                    if (aiBadge) markAiChangeSeen(aiBadge.key);
                  }}
                  className={cn(
                    'relative rounded-lg border p-3.5 space-y-2.5 transition-colors',
                    aiBadge
                      ? 'border-rose-300/90 bg-rose-50/[0.16] shadow-[0_1px_4px_rgba(244,63,94,0.08)]'
                      : cu.status === 'pending'
                        ? 'border-amber-500/30 bg-card shadow-[0_1px_2px_rgba(0,0,0,0.035)]'
                        : 'border-border/70 bg-muted/25'
                  )}
                >
                  {aiBadge && (
                    <AiChangeDot
                      testId={`ai-change-dot-cu-${cu.id}`}
                      title={aiBadge.label}
                      className="pointer-events-none absolute right-2 top-2"
                    />
                  )}
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex min-w-0 flex-wrap items-center gap-2">
                      <span className="min-w-0 break-words text-[13px] font-semibold text-foreground">
                        {cu.field}
                      </span>
                      {aiBadge && (
                        <AiChangeTag
                          badge={aiBadge}
                          onDismiss={() => markAiChangeSeen(aiBadge.key)}
                        />
                      )}
                      {cu.status === 'pending' ? (
                        <Badge variant="warning">待拍板</Badge>
                      ) : cu.status === 'confirmed' ? (
                        <Badge variant="success">
                          <Lock className="size-3" />
                          已采纳 · 人工已锁定
                        </Badge>
                      ) : (
                        <Badge variant="muted">
                          <Lock className="size-3" />
                          已忽略 · 人工已锁定
                        </Badge>
                      )}
                    </div>

                    <div className="flex items-center gap-1.5">
                      <Button
                        variant="ghost"
                        size="xs"
                        data-testid={`ask-copilot-update-${cu.id}`}
                        className="text-muted-foreground hover:text-foreground"
                        onClick={() =>
                          attachCopilotContext(
                            buildCardUpdateContext(project.id, cu, cu.field)
                          )
                        }
                      >
                        <Sparkles className="size-3" />
                        引用到助手
                      </Button>
                      {cu.status === 'pending' && (
                        <>
                          <Button
                            variant="ghost"
                            size="xs"
                            data-testid={`dismiss-update-${cu.id}`}
                            disabled={decidingId !== null}
                            className="text-muted-foreground hover:text-foreground"
                            onClick={() => void handleDecision(cu, 'dismissed')}
                          >
                            <X className="size-3.5" />
                            忽略
                          </Button>
                          <Button
                            variant="outline"
                            size="xs"
                            data-testid={`confirm-update-${cu.id}`}
                            disabled={decidingId !== null}
                            className="border-emerald-200 bg-emerald-50/50 text-emerald-800 hover:bg-emerald-100/70 hover:text-emerald-900"
                            onClick={() => void handleDecision(cu, 'confirmed')}
                          >
                            {isDeciding ? (
                              <Loader2 className="size-3.5 animate-spin" />
                            ) : (
                              <Check className="size-3.5 text-emerald-600" />
                            )}
                            采纳确认
                          </Button>
                        </>
                      )}
                    </div>
                  </div>

                  <div className="grid grid-cols-1 gap-2 md:grid-cols-[1fr_auto_1fr] md:items-stretch">
                    <div className="rounded-md border border-border/60 bg-muted/35 px-3 py-2 text-xs">
                      <div className="mb-1 text-[10px] font-medium tracking-wide text-muted-foreground">
                        原项目卡记录
                      </div>
                      <p className="text-muted-foreground line-through decoration-muted-foreground/60 leading-relaxed">
                        {cu.old_value ? humanizeBusinessText(cu.old_value) : '（原记录空白）'}
                      </p>
                    </div>

                    <div className="hidden items-center justify-center md:flex">
                      <ArrowRight className="size-3.5 text-muted-foreground/60" />
                    </div>

                    <div className="rounded-md border border-emerald-200/70 bg-emerald-50/35 px-3 py-2 text-xs">
                      <div className="mb-1 text-[10px] font-medium tracking-wide text-emerald-700">
                        最新核实事实
                      </div>
                      <p className="font-medium text-foreground leading-relaxed">
                        {cu.new_value ? humanizeBusinessText(cu.new_value) : '（清空）'}
                      </p>
                    </div>
                  </div>

                  {cu.reason && (
                    <p className="text-xs leading-relaxed text-muted-foreground">
                      <span className="font-medium text-foreground/80">变更原因：</span>
                      {humanizeBusinessText(cu.reason)}
                    </p>
                  )}

                  <EvidenceTriggerList evidence={cu.evidence} label="查看原话" />
                </div>
              );
            })
          )}
        </CardContent>
      </Card>

      <Card data-testid="project-basics-section">
        <CardHeader className="flex-row items-center justify-between gap-2">
          <div>
            <CardTitle>项目基础信息</CardTitle>
            <CardDescription>维护项目阶段、状态、客户/渠道方与核心摘要。</CardDescription>
          </div>
          {!editingMeta && (
            <Button
              variant="outline"
              size="xs"
              data-testid="edit-project-basics-btn"
              onClick={openMetaEditor}
            >
              <Pencil className="size-3.5" />
              编辑信息
            </Button>
          )}
        </CardHeader>

        <CardContent>
          {editingMeta ? (
            <form onSubmit={(e) => void handleSaveMeta(e)} className="space-y-3">
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <div className="space-y-1">
                  <label htmlFor="proj-edit-name" className="text-xs font-medium">
                    项目名称 *
                  </label>
                  <Input
                    id="proj-edit-name"
                    value={metaDraft.name}
                    onChange={(e) => setMetaDraft((d) => ({ ...d, name: e.target.value }))}
                    disabled={savingMeta}
                    required
                  />
                </div>
                <div className="space-y-1">
                  <label htmlFor="proj-edit-status" className="text-xs font-medium">
                    跟进状态
                  </label>
                  <Select
                    id="proj-edit-status"
                    value={metaDraft.status}
                    onChange={(e) =>
                      setMetaDraft((d) => ({ ...d, status: e.target.value as ProjectStatus }))
                    }
                    disabled={savingMeta}
                  >
                    {PROJECT_STATUS_OPTIONS.map((st) => (
                      <option key={st} value={st}>
                        {PROJECT_STATUS_LABEL[st]}
                      </option>
                    ))}
                  </Select>
                </div>
              </div>

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <div className="space-y-1">
                  <label htmlFor="proj-edit-client" className="text-xs font-medium">
                    客户单位 *
                  </label>
                  <Input
                    id="proj-edit-client"
                    value={metaDraft.client_org}
                    onChange={(e) => setMetaDraft((d) => ({ ...d, client_org: e.target.value }))}
                    disabled={savingMeta}
                    required
                  />
                </div>
                <div className="space-y-1">
                  <label htmlFor="proj-edit-partner" className="text-xs font-medium">
                    渠道/合作方（选填）
                  </label>
                  <Input
                    id="proj-edit-partner"
                    value={metaDraft.partner_org}
                    onChange={(e) =>
                      setMetaDraft((d) => ({ ...d, partner_org: e.target.value }))
                    }
                    disabled={savingMeta}
                  />
                </div>
              </div>

              <div className="space-y-1">
                <div className="flex items-center justify-between">
                  <label htmlFor="proj-edit-stage" className="text-xs font-medium">
                    当前阶段 *（最多 15 字）
                  </label>
                  <span className="text-[11px] text-muted-foreground tabular-nums">
                    {Array.from(metaDraft.stage.trim()).length}/15
                  </span>
                </div>
                <Input
                  id="proj-edit-stage"
                  value={metaDraft.stage}
                  onChange={(e) => setMetaDraft((d) => ({ ...d, stage: e.target.value }))}
                  disabled={savingMeta}
                  required
                />
              </div>

              <div className="space-y-1">
                <div className="flex items-center justify-between">
                  <label htmlFor="proj-edit-summary" className="text-xs font-medium">
                    项目摘要 *（最多 160 字）
                  </label>
                  <span className="text-[11px] text-muted-foreground tabular-nums">
                    {Array.from(metaDraft.summary.trim()).length}/160
                  </span>
                </div>
                <Textarea
                  id="proj-edit-summary"
                  value={metaDraft.summary}
                  onChange={(e) => setMetaDraft((d) => ({ ...d, summary: e.target.value }))}
                  rows={3}
                  disabled={savingMeta}
                  required
                />
              </div>

              <div className="flex items-center justify-end gap-2">
                <Button
                  type="button"
                  variant="outline"
                  size="xs"
                  onClick={() => setEditingMeta(false)}
                  disabled={savingMeta}
                >
                  取消
                </Button>
                <Button type="submit" variant="brand" size="xs" disabled={savingMeta}>
                  {savingMeta ? (
                    <Loader2 className="size-3.5 animate-spin" />
                  ) : (
                    <Save className="size-3.5" />
                  )}
                  保存基础信息
                </Button>
              </div>
            </form>
          ) : (
            <div className="space-y-3 text-xs">
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                <div>
                  <div className="text-[11px] text-muted-foreground">客户单位</div>
                  <div className="mt-0.5 font-medium text-foreground">{project.client_org}</div>
                </div>
                <div>
                  <div className="text-[11px] text-muted-foreground">渠道/合作方</div>
                  <div className="mt-0.5 font-medium text-foreground">
                    {project.partner_org || '直签 / 暂无'}
                  </div>
                </div>
                <div>
                  <div className="text-[11px] text-muted-foreground">当前状态与阶段</div>
                  <div className="mt-0.5 inline-flex items-center gap-1.5 font-medium text-foreground">
                    <ProjectStatusDot status={project.status} />
                    <span>{PROJECT_STATUS_LABEL[project.status]}</span>
                    <span className="text-muted-foreground">·</span>
                    <span>{project.stage}</span>
                  </div>
                </div>
              </div>
              <div className="rounded-md bg-muted/40 px-3 py-2 leading-relaxed text-foreground">
                {humanizeBusinessText(project.summary)}
              </div>
            </div>
          )}
        </CardContent>
      </Card>

      {/* Section 3: Workstreams */}
      <Card data-testid="workstreams-section">
        <CardHeader className="flex-row items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <GitBranch className="size-4 text-muted-foreground" />
            <div>
              <CardTitle>分项工作线 ({project.workstreams.length})</CardTitle>
              <CardDescription>将复杂标的拆分为独立推进或待评估的子工作线。</CardDescription>
            </div>
          </div>
          <Button
            variant="outline"
            size="xs"
            onClick={() => {
              setWsDraft({ title: '', status: 'active', summary: '' });
              setEditingWsId(null);
              setAddingWs(true);
            }}
          >
            <Plus className="size-3.5" />
            新增工作线
          </Button>
        </CardHeader>

        <CardContent className="space-y-2.5">
          {addingWs && (
            <div className="space-y-2.5 rounded-md border border-brand/40 bg-brand-soft/30 p-3">
              <div className="grid grid-cols-1 gap-2 sm:grid-cols-[1fr_140px]">
                <Input
                  value={wsDraft.title}
                  onChange={(e) => setWsDraft((d) => ({ ...d, title: e.target.value }))}
                  placeholder="工作线标题"
                />
                <Select
                  aria-label="工作线状态"
                  value={wsDraft.status}
                  onChange={(e) =>
                    setWsDraft((d) => ({ ...d, status: e.target.value as WorkstreamStatus }))
                  }
                >
                  {WORKSTREAM_STATUS_OPTIONS.map((st) => (
                    <option key={st} value={st}>
                      {WORKSTREAM_STATUS_META[st].label}
                    </option>
                  ))}
                </Select>
              </div>
              <Textarea
                value={wsDraft.summary}
                onChange={(e) => setWsDraft((d) => ({ ...d, summary: e.target.value }))}
                rows={2}
                placeholder="工作线目标与当前进展摘要…"
              />
              <div className="flex justify-end gap-1.5">
                <Button
                  variant="ghost"
                  size="xs"
                  onClick={() => setAddingWs(false)}
                  disabled={savingWs}
                >
                  取消
                </Button>
                <Button
                  variant="brand"
                  size="xs"
                  onClick={() => void handleSaveWorkstream(null)}
                  disabled={savingWs}
                >
                  {savingWs && <Loader2 className="size-3.5 animate-spin" />}
                  保存
                </Button>
              </div>
            </div>
          )}

          {project.workstreams.length === 0 && !addingWs ? (
            <p className="text-xs text-muted-foreground">暂无拆分工作线。</p>
          ) : (
            project.workstreams.map((ws) => {
              const isEditing = editingWsId === ws.id;
              const statusMeta = WORKSTREAM_STATUS_META[ws.status];
              const aiBadge = aiChanges.unseenByKey.get(aiWorkstreamKey(ws.id));
              return (
                <div
                  key={ws.id}
                  data-ai-changed={aiBadge ? aiBadge.kind : undefined}
                  onClick={() => {
                    if (aiBadge) markAiChangeSeen(aiBadge.key);
                  }}
                  className={cn(
                    'relative rounded-md border p-3 space-y-1.5 transition-colors',
                    aiBadge
                      ? 'border-rose-300/90 bg-rose-50/[0.16]'
                      : 'border-border bg-surface'
                  )}
                >
                  {aiBadge && (
                    <AiChangeDot
                      testId={`ai-change-dot-ws-${ws.id}`}
                      title={aiBadge.label}
                      className="pointer-events-none absolute right-2 top-2"
                    />
                  )}
                  {isEditing ? (
                    <div className="space-y-2">
                      <div className="grid grid-cols-1 gap-2 sm:grid-cols-[1fr_140px]">
                        <Input
                          value={wsDraft.title}
                          onChange={(e) => setWsDraft((d) => ({ ...d, title: e.target.value }))}
                        />
                        <Select
                          aria-label="工作线状态"
                          value={wsDraft.status}
                          onChange={(e) =>
                            setWsDraft((d) => ({
                              ...d,
                              status: e.target.value as WorkstreamStatus,
                            }))
                          }
                        >
                          {WORKSTREAM_STATUS_OPTIONS.map((st) => (
                            <option key={st} value={st}>
                              {WORKSTREAM_STATUS_META[st].label}
                            </option>
                          ))}
                        </Select>
                      </div>
                      <Textarea
                        value={wsDraft.summary}
                        onChange={(e) => setWsDraft((d) => ({ ...d, summary: e.target.value }))}
                        rows={2}
                      />
                      <div className="flex justify-end gap-1.5">
                        <Button
                          variant="ghost"
                          size="xs"
                          onClick={() => setEditingWsId(null)}
                          disabled={savingWs}
                        >
                          取消
                        </Button>
                        <Button
                          variant="brand"
                          size="xs"
                          onClick={() => void handleSaveWorkstream(ws.id)}
                          disabled={savingWs}
                        >
                          保存
                        </Button>
                      </div>
                    </div>
                  ) : (
                    <>
                      <div className="flex items-start justify-between gap-2">
                        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
                          <span className="min-w-0 break-words text-xs font-semibold text-foreground">
                            {ws.title}
                          </span>
                          <Badge variant={statusMeta.variant}>{statusMeta.label}</Badge>
                        </div>
                        <div className="flex shrink-0 items-center gap-1">
                          <Button
                            variant="ghost"
                            size="icon-xs"
                            aria-label={`编辑工作线 ${ws.title}`}
                            onClick={() => {
                              setWsDraft({
                                title: ws.title,
                                status: ws.status,
                                summary: ws.summary,
                              });
                              setAddingWs(false);
                              setEditingWsId(ws.id);
                            }}
                          >
                            <Pencil className="size-3.5 text-muted-foreground" />
                          </Button>
                          <Button
                            variant="ghost"
                            size="icon-xs"
                            aria-label={`删除工作线 ${ws.title}`}
                            onClick={() => void handleDeleteWorkstream(ws.id)}
                            disabled={savingWs}
                          >
                            <Trash2 className="size-3.5 text-muted-foreground hover:text-red-600" />
                          </Button>
                        </div>
                      </div>
                      {ws.summary && (
                        <p className="text-xs leading-relaxed text-muted-foreground">
                          {humanizeBusinessText(ws.summary)}
                        </p>
                      )}
                    </>
                  )}
                </div>
              );
            })
          )}
        </CardContent>
      </Card>

      {/* Section 4: Stakeholder Conflicts */}
      <Card data-testid="conflicts-section">
        <CardHeader className="flex-row items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <Scale className="size-4 text-amber-600" />
            <div>
              <CardTitle>各方口径分歧对照 ({project.conflicts.length})</CardTitle>
              <CardDescription>并排核对不同干系人的真实立场与原话出处，避免踩坑。</CardDescription>
            </div>
          </div>
          {projectDetail.people.people.length > 0 && (
            <Button variant="outline" size="xs" onClick={startAddConflict}>
              <Plus className="size-3.5" />
              新增分歧
            </Button>
          )}
        </CardHeader>

        <CardContent className="space-y-3">
          {(addingConflict || editingConflictId) && (
            <div className="space-y-2.5 rounded-md border border-brand/40 bg-brand-soft/30 p-3">
              <Input
                value={conflictDraft.topic}
                onChange={(e) => setConflictDraft((d) => ({ ...d, topic: e.target.value }))}
                placeholder="分歧议题（例如：两项业务是否打包并走维修框架）"
              />
              <div className="space-y-2">
                {conflictDraft.sides.map((side, idx) => (
                  <div key={idx} className="space-y-1">
                    <div className="grid grid-cols-1 gap-2 sm:grid-cols-[160px_1fr_auto] items-start">
                      <Select
                        aria-label={`立场 ${idx + 1} 干系人`}
                        value={side.person_id}
                        onChange={(e) => {
                          const nextPersonId = e.target.value;
                          setConflictDraft((d) => ({
                            ...d,
                            sides: d.sides.map((s, i) => {
                              if (i !== idx) return s;
                              const changedPerson = s.person_id !== nextPersonId;
                              const hadEvidence = s.evidence.length > 0;
                              return {
                                ...s,
                                person_id: nextPersonId,
                                evidence: changedPerson ? [] : s.evidence,
                                clearedEvidenceHint:
                                  changedPerson && hadEvidence
                                    ? true
                                    : s.clearedEvidenceHint,
                              };
                            }),
                          }));
                        }}
                      >
                        {projectDetail.people.people.map((p) => (
                          <option key={p.id} value={p.id}>
                            {p.name}
                          </option>
                        ))}
                      </Select>
                      <Input
                        value={side.stance}
                        onChange={(e) =>
                          setConflictDraft((d) => ({
                            ...d,
                            sides: d.sides.map((s, i) =>
                              i === idx ? { ...s, stance: e.target.value } : s
                            ),
                          }))
                        }
                        placeholder="该方立场描述…"
                      />
                      <Button
                        variant="ghost"
                        size="icon-xs"
                        aria-label="移除该方立场"
                        onClick={() =>
                          setConflictDraft((d) => ({
                            ...d,
                            sides: d.sides.filter((_, i) => i !== idx),
                          }))
                        }
                      >
                        <Trash2 className="size-3.5 text-muted-foreground" />
                      </Button>
                    </div>
                    {side.clearedEvidenceHint && (
                      <p className="text-[11px] text-amber-800">
                        已切换干系人并自动清空原说话人引用，避免证据张冠李戴。
                      </p>
                    )}
                  </div>
                ))}
                <Button
                  variant="ghost"
                  size="xxs"
                  onClick={() =>
                    setConflictDraft((d) => ({
                      ...d,
                      sides: [
                        ...d.sides,
                        {
                          person_id: projectDetail.people.people[0]?.id ?? '',
                          stance: '',
                          evidence: [],
                        },
                      ],
                    }))
                  }
                >
                  <Plus className="size-3" />
                  添加一方立场
                </Button>
              </div>
              <div className="flex justify-end gap-1.5">
                <Button
                  variant="ghost"
                  size="xs"
                  onClick={() => {
                    setAddingConflict(false);
                    setEditingConflictId(null);
                  }}
                  disabled={savingConflict}
                >
                  取消
                </Button>
                <Button
                  variant="brand"
                  size="xs"
                  onClick={() => void handleSaveConflict(editingConflictId)}
                  disabled={savingConflict}
                >
                  {savingConflict && <Loader2 className="size-3.5 animate-spin" />}
                  保存分歧
                </Button>
              </div>
            </div>
          )}

          {project.conflicts.length === 0 && !addingConflict ? (
            <p className="text-xs text-muted-foreground">当前暂无记录在案的口径分歧。</p>
          ) : (
            project.conflicts.map((conflict) => {
              const aiBadge = aiChanges.unseenByKey.get(aiConflictKey(conflict.id));
              return (
                <div
                  key={conflict.id}
                  data-ai-changed={aiBadge ? aiBadge.kind : undefined}
                  onClick={() => {
                    if (aiBadge) markAiChangeSeen(aiBadge.key);
                  }}
                  className={cn(
                    'relative rounded-lg border p-3 space-y-2.5 transition-colors',
                    aiBadge
                      ? 'border-rose-300/90 bg-rose-50/[0.16]'
                      : 'border-border bg-muted/20'
                  )}
                >
                  {aiBadge && (
                    <AiChangeDot
                      testId={`ai-change-dot-cf-${conflict.id}`}
                      title={aiBadge.label}
                      className="pointer-events-none absolute right-2 top-2"
                    />
                  )}
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex min-w-0 flex-wrap items-center gap-2">
                      <h4 className="text-xs font-semibold text-foreground">{conflict.topic}</h4>
                      {aiBadge && (
                        <AiChangeTag
                          badge={aiBadge}
                          onDismiss={() => markAiChangeSeen(aiBadge.key)}
                        />
                      )}
                    </div>
                  <div className="flex items-center gap-1 shrink-0">
                    <Button
                      variant="ghost"
                      size="xxs"
                      data-testid={`ask-copilot-conflict-${conflict.id}`}
                      className="text-muted-foreground hover:text-foreground"
                      onClick={() =>
                        attachCopilotContext(
                          buildConflictContext(project.id, conflict)
                        )
                      }
                    >
                      <Sparkles className="size-3" />
                      引用到助手
                    </Button>
                    <Button
                      variant="ghost"
                      size="icon-xs"
                      aria-label={`编辑分歧 ${conflict.topic}`}
                      onClick={() => startEditConflict(conflict)}
                    >
                      <Pencil className="size-3.5 text-muted-foreground" />
                    </Button>
                    <Button
                      variant="ghost"
                      size="icon-xs"
                      aria-label={`删除分歧 ${conflict.topic}`}
                      onClick={() => void handleDeleteConflict(conflict.id)}
                      disabled={savingConflict}
                    >
                      <Trash2 className="size-3.5 text-muted-foreground hover:text-red-600" />
                    </Button>
                  </div>
                </div>

                <div
                  className={cn(
                    'grid grid-cols-1 gap-2',
                    conflict.sides.length === 3 ? 'md:grid-cols-3' : 'md:grid-cols-2'
                  )}
                >
                  {conflict.sides.map((side, idx) => {
                    const p = peopleById.get(side.person_id);
                    return (
                      <div
                        key={`${conflict.id}-${side.person_id}-${idx}`}
                        className="rounded-md border border-border bg-surface p-2.5 space-y-1.5"
                      >
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className="text-xs font-semibold text-foreground">
                            {p ? p.name : side.person_id}
                          </span>
                          {p && (
                            <Badge variant={PERSON_ROLE_META[p.role].badgeVariant}>
                              {PERSON_ROLE_META[p.role].label}
                            </Badge>
                          )}
                        </div>
                        <p className="text-xs leading-relaxed text-muted-foreground">
                          {side.stance}
                        </p>
                        <EvidenceTriggerList evidence={side.evidence} label="原话" compact />
                      </div>
                    );
                  })}
                </div>
              </div>
              );
            })
          )}
        </CardContent>
      </Card>

      {/* Section 5: Project Guardrails (REDLINE / GUIDELINE) */}
      <Card data-testid="guardrails-section">
        <CardHeader className="flex-row items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <ShieldAlert className="size-4 text-red-600" />
            <div>
              <CardTitle>项目硬红线与沟通准则 ({project.guardrails.length})</CardTitle>
              <CardDescription>
                保存后立即生效，作为团队跟进与对外交付审校的依据。
              </CardDescription>
            </div>
          </div>
          <Button
            variant="outline"
            size="xs"
            data-testid="add-guardrail-btn"
            onClick={() => {
              setRuleDraft({ level: 'redline', content: '' });
              setEditingRuleId(null);
              setAddingRule(true);
            }}
          >
            <Plus className="size-3.5" />
            新增守则
          </Button>
        </CardHeader>

        <CardContent className="space-y-2.5">
          {addingRule && (
            <div className="space-y-2.5 rounded-md border border-red-200 bg-red-50/30 p-3">
              <div className="flex items-center gap-2">
                <button
                  type="button"
                  onClick={() => setRuleDraft((d) => ({ ...d, level: 'redline' }))}
                  className={cn(
                    'rounded-md border px-2.5 py-1 text-xs font-medium cursor-pointer',
                    ruleDraft.level === 'redline'
                      ? 'border-red-300 bg-red-100 text-red-800'
                      : 'border-border bg-surface text-muted-foreground'
                  )}
                >
                  硬红线
                </button>
                <button
                  type="button"
                  onClick={() => setRuleDraft((d) => ({ ...d, level: 'guideline' }))}
                  className={cn(
                    'rounded-md border px-2.5 py-1 text-xs font-medium cursor-pointer',
                    ruleDraft.level === 'guideline'
                      ? 'border-foreground/30 bg-accent text-foreground'
                      : 'border-border bg-surface text-muted-foreground'
                  )}
                >
                  沟通准则
                </button>
              </div>
              <Textarea
                aria-label="新增项目守则内容"
                value={ruleDraft.content}
                onChange={(e) => setRuleDraft((d) => ({ ...d, content: e.target.value }))}
                rows={2}
                placeholder="例如：严禁向业主提及未确认的代理口头估价…"
              />
              <div className="flex justify-end gap-1.5">
                <Button
                  variant="ghost"
                  size="xs"
                  onClick={() => setAddingRule(false)}
                  disabled={savingRule}
                >
                  取消
                </Button>
                <Button
                  variant="brand"
                  size="xs"
                  data-testid="save-new-guardrail-btn"
                  onClick={() => void handleSaveRule(null)}
                  disabled={savingRule}
                >
                  {savingRule && <Loader2 className="size-3.5 animate-spin" />}
                  保存守则
                </Button>
              </div>
            </div>
          )}

          {project.guardrails.length === 0 && !addingRule ? (
            <p className="text-xs text-muted-foreground">暂未配置项目守则。</p>
          ) : (
            project.guardrails.map((rule) => {
              const isEditing = editingRuleId === rule.id;
              const aiBadge = aiChanges.unseenByKey.get(aiGuardrailKey(rule.id));
              return (
                <div
                  key={rule.id}
                  data-testid={`guardrail-${rule.id}`}
                  data-ai-changed={aiBadge ? aiBadge.kind : undefined}
                  onClick={() => {
                    if (aiBadge) markAiChangeSeen(aiBadge.key);
                  }}
                  className={cn(
                    'relative rounded-lg border px-3.5 py-2.5 text-xs space-y-1.5 transition-colors',
                    aiBadge
                      ? 'border-rose-300/90 bg-rose-50/[0.18]'
                      : rule.level === 'redline'
                        ? 'border-border/80 bg-card hover:border-red-300/70'
                        : 'border-border/70 bg-muted/25'
                  )}
                >
                  {aiBadge && (
                    <AiChangeDot
                      testId={`ai-change-dot-gr-${rule.id}`}
                      title={aiBadge.label}
                      className="pointer-events-none absolute right-2 top-2"
                    />
                  )}
                  {isEditing ? (
                    <div className="space-y-2">
                      <div className="flex items-center gap-2">
                        <Select
                          aria-label="守则级别"
                          containerClassName="w-auto"
                          value={ruleDraft.level}
                          onChange={(e) =>
                            setRuleDraft((d) => ({ ...d, level: e.target.value as RuleLevel }))
                          }
                        >
                          <option value="redline">硬红线</option>
                          <option value="guideline">沟通准则</option>
                        </Select>
                      </div>
                      <Textarea
                        value={ruleDraft.content}
                        onChange={(e) =>
                          setRuleDraft((d) => ({ ...d, content: e.target.value }))
                        }
                        rows={2}
                      />
                      <div className="flex justify-end gap-1.5">
                        <Button
                          variant="ghost"
                          size="xs"
                          onClick={() => setEditingRuleId(null)}
                          disabled={savingRule}
                        >
                          取消
                        </Button>
                        <Button
                          variant="brand"
                          size="xs"
                          onClick={() => void handleSaveRule(rule.id)}
                          disabled={savingRule}
                        >
                          保存
                        </Button>
                      </div>
                    </div>
                  ) : (
                    <>
                      <div className="flex items-start justify-between gap-2">
                        <div className="flex min-w-0 flex-1 flex-wrap items-start gap-2">
                          <RuleLevelBadge level={rule.level} />
                          {aiBadge && (
                            <AiChangeTag
                              badge={aiBadge}
                              onDismiss={() => markAiChangeSeen(aiBadge.key)}
                            />
                          )}
                          <span className="min-w-0 flex-1 leading-relaxed text-foreground break-words">
                            {rule.content}
                          </span>
                        </div>
                        <div className="flex shrink-0 items-center gap-1">
                          <Button
                            variant="ghost"
                            size="icon-xs"
                            aria-label={`编辑守则 ${rule.id}`}
                            onClick={() => {
                              setRuleDraft({ level: rule.level, content: rule.content });
                              setAddingRule(false);
                              setEditingRuleId(rule.id);
                            }}
                          >
                            <Pencil className="size-3.5 text-muted-foreground" />
                          </Button>
                          <Button
                            variant="ghost"
                            size="icon-xs"
                            aria-label={`删除守则 ${rule.id}`}
                            onClick={() => void handleDeleteRule(rule.id)}
                            disabled={savingRule}
                          >
                            <Trash2 className="size-3.5 text-muted-foreground hover:text-red-600" />
                          </Button>
                        </div>
                      </div>
                      <EvidenceTriggerList
                        evidence={rule.evidence}
                        label="出处原话"
                        compact
                        className="pl-7"
                      />
                    </>
                  )}
                </div>
              );
            })
          )}
        </CardContent>
      </Card>
    </div>
  );
}
