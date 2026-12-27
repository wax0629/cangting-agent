import * as React from 'react';
import {
  Building2,
  CalendarClock,
  FileCheck2,
  Lightbulb,
  Loader2,
  PanelLeftClose,
  PanelLeftOpen,
  Pencil,
  Plus,
  Save,
  ShieldAlert,
  Sparkles,
  Trash2,
  UserPlus,
} from 'lucide-react';
import {
  DEFAULT_ROLE_TIPS,
  type Person,
  type PersonRole,
  type RuleItem,
  type RuleLevel,
} from '../api/types';
import {
  AiChangeDot,
  AiChangeTag,
  Badge,
  Banner,
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  FirewallShieldBadge,
  Input,
  Select,
  StatusIcon,
  Textarea,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '../components/ui';
import { aiPersonKey } from '../lib/aiChangeTracker';
import { buildPersonContext } from '../lib/copilotContext';
import { cn, pathBasename } from '../lib/utils';
import { useWorkbenchCore } from '../store/WorkbenchContext';
import {
  EvidenceTriggerList,
  PERSON_ROLE_META,
  PERSON_ROLE_OPTIONS,
  RuleLevelBadge,
  createUniqueId,
  describeApiConflict,
  normalizePersonId,
} from './viewShared';

interface PersonFormState {
  mode: 'create' | 'edit';
  id: string;
  name: string;
  org: string;
  role: PersonRole;
  title: string;
  concernsText: string;
  boundaries: RuleItem[];
}

function emptyPersonForm(): PersonFormState {
  return {
    mode: 'create',
    id: '',
    name: '',
    org: '',
    role: 'client_decision',
    title: '',
    concernsText: '',
    boundaries: [],
  };
}

function personToForm(person: Person): PersonFormState {
  return {
    mode: 'edit',
    id: person.id,
    name: person.name,
    org: person.org,
    role: person.role,
    title: person.title ?? '',
    concernsText: person.concerns.join('\n'),
    boundaries: person.boundaries.map((b) => ({
      ...b,
      evidence: b.evidence ? [...b.evidence] : undefined,
    })),
  };
}

function mergePersonBoundaries(
  baselineRules: RuleItem[],
  editedRules: RuleItem[],
  latestRules: RuleItem[]
): { merged: RuleItem[]; conflicts: string[] } {
  const baselineById = new Map(baselineRules.map((r) => [r.id, r]));
  const latestById = new Map(latestRules.map((r) => [r.id, r]));
  const editedIds = new Set(editedRules.map((r) => r.id));

  const merged: RuleItem[] = [];
  const conflicts: string[] = [];
  for (const rule of editedRules) {
    const base = baselineById.get(rule.id);
    const latest = latestById.get(rule.id);
    if (!base) {
      merged.push(rule);
      continue;
    }
    const unchangedByUser =
      rule.level === base.level && rule.content === base.content;
    if (unchangedByUser) {
      if (latest) {
        merged.push(latest);
      }
      // If `latest` is absent, the boundary was removed in the background while untouched by user; do not resurrect it.
    } else {
      const removedInBg = !latest;
      const modifiedInBg =
        Boolean(latest) && (latest!.level !== base.level || latest!.content !== base.content);
      if (removedInBg || modifiedInBg) {
        conflicts.push(`沟通边界「${rule.content.slice(0, 18)}」已在后台被${removedInBg ? '删除' : '更新'}`);
        continue;
      }
      merged.push({
        ...rule,
        evidence: rule.evidence ?? latest?.evidence,
      });
    }
  }

  for (const latest of latestRules) {
    if (!baselineById.has(latest.id) && !editedIds.has(latest.id)) {
      merged.push(latest);
    }
  }
  return { merged, conflicts };
}

const PEOPLE_DIR_COLLAPSED_KEY = 'cangting.peopleDirectoryCollapsed';

function readStoredCollapse(key: string): boolean {
  try {
    return window.localStorage.getItem(key) === '1';
  } catch {
    return false;
  }
}

/**
 * PeopleView: full-height Master-Detail split workspace with collapsible left stakeholder directory
 * and right full dossier (profile header, communication tips & concerns, personal boundaries,
 * linked board items, and outbound deliverables) with 409-safe CRUD.
 */
export function PeopleView() {
  const {
    projectDetail,
    openSidePeek,
    focusedPersonId,
    focusedPersonSeq,
    attachCopilotContext,
    mutatePeople,
    pushToast,
    aiChanges,
    markAiChangeSeen,
  } = useWorkbenchCore();

  const [directoryCollapsed, setDirectoryCollapsed] = React.useState<boolean>(() =>
    readStoredCollapse(PEOPLE_DIR_COLLAPSED_KEY)
  );
  const [roleFilter, setRoleFilter] = React.useState<'all' | PersonRole>('all');

  const toggleDirectory = React.useCallback((next: boolean) => {
    setDirectoryCollapsed(next);
    try {
      window.localStorage.setItem(PEOPLE_DIR_COLLAPSED_KEY, next ? '1' : '0');
    } catch {
      // Ignore storage failures in restricted environments.
    }
  }, []);
  const [selectedPersonId, setSelectedPersonId] = React.useState<string | null>(null);
  const [confirmDeleteId, setConfirmDeleteId] = React.useState<string | null>(null);
  const [deletingId, setDeletingId] = React.useState<string | null>(null);
  const [pageError, setPageError] = React.useState<{ title: string; detail: string } | null>(
    null
  );

  const [quickRulePersonId, setQuickRulePersonId] = React.useState<string | null>(null);
  const [quickRuleLevel, setQuickRuleLevel] = React.useState<RuleLevel>('redline');
  const [quickRuleContent, setQuickRuleContent] = React.useState('');
  const [savingQuickRule, setSavingQuickRule] = React.useState(false);

  const [dialogOpen, setDialogOpen] = React.useState(false);
  const [form, setForm] = React.useState<PersonFormState>(emptyPersonForm);
  const [editBaseline, setEditBaseline] = React.useState<Person | null>(null);
  const [savingForm, setSavingForm] = React.useState(false);
  const [formError, setFormError] = React.useState<string | null>(null);

  const projectId = projectDetail?.project.id ?? null;
  const peopleList = projectDetail?.people.people;

  React.useEffect(() => {
    setRoleFilter('all');
    setSelectedPersonId(null);
    setConfirmDeleteId(null);
    setPageError(null);
    setQuickRulePersonId(null);
    setDialogOpen(false);
  }, [projectId]);

  React.useEffect(() => {
    if (roleFilter !== 'all' && peopleList && !peopleList.some((p) => p.role === roleFilter)) {
      setRoleFilter('all');
    }
  }, [peopleList, roleFilter]);

  React.useEffect(() => {
    if (!focusedPersonId || focusedPersonSeq === 0 || !peopleList) return;
    if (!peopleList.some((p) => p.id === focusedPersonId)) return;
    setRoleFilter('all');
    setSelectedPersonId(focusedPersonId);
    setConfirmDeleteId(null);
    setQuickRulePersonId(null);
    setPageError(null);
  }, [focusedPersonId, focusedPersonSeq, peopleList]);

  const people = projectDetail?.people.people ?? [];
  const effectiveRoleFilter =
    roleFilter !== 'all' && people.some((p) => p.role === roleFilter) ? roleFilter : 'all';
  const visiblePeople =
    effectiveRoleFilter === 'all' ? people : people.filter((p) => p.role === effectiveRoleFilter);

  const activePerson = React.useMemo(() => {
    if (visiblePeople.length === 0) return null;
    if (selectedPersonId) {
      const matched = visiblePeople.find((p) => p.id === selectedPersonId);
      if (matched) return matched;
    }
    return visiblePeople[0];
  }, [selectedPersonId, visiblePeople]);

  React.useEffect(() => {
    if (activePerson && activePerson.id !== selectedPersonId) {
      setSelectedPersonId(activePerson.id);
    } else if (!activePerson && selectedPersonId !== null) {
      setSelectedPersonId(null);
    }
  }, [activePerson, selectedPersonId]);

  if (!projectDetail) return null;

  const openCreateDialog = () => {
    setForm(emptyPersonForm());
    setEditBaseline(null);
    setFormError(null);
    setDialogOpen(true);
  };

  const openEditDialog = (person: Person) => {
    setForm(personToForm(person));
    setEditBaseline(person);
    setFormError(null);
    setDialogOpen(true);
  };

  const handleSavePerson = async (e: React.FormEvent) => {
    e.preventDefault();
    const name = form.name.trim();
    const org = form.org.trim();
    if (!name) {
      setFormError('请填写人物姓名或称呼');
      return;
    }
    if (!org) {
      setFormError('请填写所属单位');
      return;
    }

    const targetProjectId = projectDetail.project.id;
    const formSnapshot = { ...form, boundaries: form.boundaries.map((b) => ({ ...b })) };
    const baselineSnapshot = editBaseline;

    let preValidatedId = formSnapshot.id;
    if (formSnapshot.mode === 'create') {
      const rawId = formSnapshot.id.trim();
      const normalized = normalizePersonId(rawId);
      if (rawId && !normalized) {
        setFormError('人物 ID 不能仅包含点号或符号，请使用字母、数字或短横线');
        return;
      }
      if (
        normalized === '_shared' ||
        normalized.startsWith('.') ||
        normalized === '.' ||
        normalized === '..'
      ) {
        setFormError('人物 ID 不能使用保留名 _shared 或以小数点开头');
        return;
      }
      preValidatedId = normalized;
    }

    const concerns = formSnapshot.concernsText
      .split(/\r?\n/)
      .map((line) => line.trim())
      .filter(Boolean);
    const titleValue = formSnapshot.title.trim() || undefined;

    setSavingForm(true);
    setFormError(null);
    let createdPersonId: string | null = null;
    try {
      await mutatePeople(
        (latestPeople) => {
          if (formSnapshot.mode === 'create') {
            const personId =
              preValidatedId ||
              createUniqueId(
                'person',
                latestPeople.map((p) => p.id)
              );
            if (latestPeople.some((p) => p.id.toLowerCase() === personId.toLowerCase())) {
              throw new Error(`已存在同名人物 ID「${personId}」（不区分大小写），请更换`);
            }
            const cleanedBoundaries: RuleItem[] = [];
            for (const b of formSnapshot.boundaries) {
              const content = b.content.trim();
              if (!content) continue;
              cleanedBoundaries.push({
                id:
                  b.id ||
                  createUniqueId(
                    `rule-${personId}`,
                    cleanedBoundaries.map((r) => r.id)
                  ),
                level: b.level,
                content,
                evidence: b.evidence,
              });
            }
            const created: Person = {
              id: personId,
              name,
              org,
              role: formSnapshot.role,
              title: titleValue,
              concerns,
              boundaries: cleanedBoundaries,
            };
            createdPersonId = personId;
            return [...latestPeople, created];
          }

          const personId = formSnapshot.id;
          const latestPerson = latestPeople.find((p) => p.id === personId);
          if (!latestPerson) {
            throw new Error('该人物已在后台被删除，无法保存修改。');
          }
          const base = baselineSnapshot ?? latestPerson;
          const takenRuleIds = new Set<string>([
            ...latestPerson.boundaries.map((r) => r.id),
            ...formSnapshot.boundaries.map((r) => r.id).filter(Boolean),
          ]);
          const cleanedBoundaries: RuleItem[] = [];
          for (const b of formSnapshot.boundaries) {
            const content = b.content.trim();
            if (!content) continue;
            let ruleId = b.id;
            if (!ruleId) {
              ruleId = createUniqueId(`rule-${personId}`, takenRuleIds);
              takenRuleIds.add(ruleId);
            }
            cleanedBoundaries.push({
              id: ruleId,
              level: b.level,
              content,
              evidence: b.evidence,
            });
          }

          const boundaryMerge = mergePersonBoundaries(
            base.boundaries,
            cleanedBoundaries,
            latestPerson.boundaries
          );
          if (boundaryMerge.conflicts.length > 0) {
            throw new Error(
              `${boundaryMerge.conflicts.join('；')}，请关闭弹窗刷新最新档案后再核对保存。`
            );
          }

          const baseConcernsText = base.concerns.join('\n');
          const editedConcernsText = concerns.join('\n');
          const mergedPerson: Person = {
            ...latestPerson,
            name: name === base.name ? latestPerson.name : name,
            org: org === base.org ? latestPerson.org : org,
            role: formSnapshot.role === base.role ? latestPerson.role : formSnapshot.role,
            title:
              (titleValue ?? '') === (base.title ?? '') ? latestPerson.title : titleValue,
            concerns:
              editedConcernsText === baseConcernsText ? latestPerson.concerns : concerns,
            boundaries: boundaryMerge.merged,
          };
          return latestPeople.map((p) => (p.id === personId ? mergedPerson : p));
        },
        { projectId: targetProjectId }
      );
      if (createdPersonId) {
        setSelectedPersonId(createdPersonId);
        setRoleFilter('all');
      }
      setDialogOpen(false);
      setEditBaseline(null);
      pushToast({
        tone: 'success',
        title:
          formSnapshot.mode === 'create' ? `已新增人物「${name}」` : `已更新人物「${name}」`,
      });
    } catch (err) {
      const formatted = describeApiConflict(err, '保存人物档案失败');
      setFormError(`${formatted.title}：${formatted.detail}`);
    } finally {
      setSavingForm(false);
    }
  };

  const handleDeletePerson = async (person: Person) => {
    const targetProjectId = projectDetail.project.id;
    setDeletingId(person.id);
    setPageError(null);
    try {
      await mutatePeople(
        (latestPeople) => latestPeople.filter((p) => p.id !== person.id),
        { projectId: targetProjectId }
      );
      setConfirmDeleteId(null);
      pushToast({ tone: 'success', title: `已删除人物「${person.name}」` });
    } catch (err) {
      setConfirmDeleteId(null);
      const formatted = describeApiConflict(err, `无法删除人物「${person.name}」`);
      setPageError(formatted);
      pushToast({
        tone: 'error',
        title: formatted.title,
        description: formatted.detail,
      });
    } finally {
      setDeletingId(null);
    }
  };

  const handleSaveQuickBoundary = async (person: Person) => {
    const content = quickRuleContent.trim();
    if (!content) return;
    const targetProjectId = projectDetail.project.id;
    const level = quickRuleLevel;
    setSavingQuickRule(true);
    setPageError(null);
    try {
      await mutatePeople(
        (latestPeople) =>
          latestPeople.map((p) => {
            if (p.id !== person.id) return p;
            const newRule: RuleItem = {
              id: createUniqueId(
                `rule-${p.id}`,
                p.boundaries.map((b) => b.id)
              ),
              level,
              content,
              evidence: [],
            };
            return { ...p, boundaries: [...p.boundaries, newRule] };
          }),
        { projectId: targetProjectId }
      );
      setQuickRulePersonId(null);
      setQuickRuleContent('');
      pushToast({
        tone: 'success',
        title: `已为「${person.name}」添加个人沟通边界`,
        description: '新边界将自动生效并约束后续对外草稿审校',
      });
    } catch (err) {
      setPageError(describeApiConflict(err, '添加个人沟通边界失败'));
    } finally {
      setSavingQuickRule(false);
    }
  };

  const activeRoleMeta = activePerson ? PERSON_ROLE_META[activePerson.role] : null;
  const activeRoleTips = activePerson ? DEFAULT_ROLE_TIPS[activePerson.role] : [];
  const activeOwnedDeliverables = activePerson
    ? projectDetail.deliverables.filter((entry) =>
        entry.rel_path.startsWith(`deliverables/${activePerson.id}/`)
      )
    : [];
  const activeLinkedBoardItems = activePerson
    ? projectDetail.board.items.filter((item) => item.target_person_id === activePerson.id)
    : [];
  const isDeletingActive = Boolean(activePerson && deletingId === activePerson.id);

  return (
    <div
      data-testid="people-view"
      className="flex h-full min-h-0 flex-col overflow-hidden bg-white md:flex-row"
    >
      {/* Left Directory Pane (collapsible) */}
      {!directoryCollapsed && (
        <aside
          data-testid="people-directory"
          className="flex max-h-64 w-full shrink-0 flex-col border-b border-border/70 bg-muted/20 md:max-h-none md:w-[232px] md:border-b-0 md:border-r"
        >
          <div className="shrink-0 space-y-2 border-b border-border/70 px-3 py-2.5">
            <div className="flex items-center justify-between gap-1.5">
              <span className="truncate text-xs font-semibold text-foreground">
                干系人名录
                <span className="ml-1 text-[11px] font-normal text-muted-foreground tabular-nums">
                  ({people.length})
                </span>
              </span>
              <div className="flex shrink-0 items-center gap-1">
                <Button
                  variant="outline"
                  size="xxs"
                  data-testid="add-person-btn"
                  onClick={openCreateDialog}
                >
                  <UserPlus className="size-3" />
                  新增
                </Button>
                <Tooltip>
                  <TooltipTrigger asChild>
                    <Button
                      variant="ghost"
                      size="icon-xs"
                      data-testid="collapse-people-directory-btn"
                      aria-label="收起干系人名录"
                      onClick={() => toggleDirectory(true)}
                    >
                      <PanelLeftClose className="size-3.5 text-muted-foreground" />
                    </Button>
                  </TooltipTrigger>
                  <TooltipContent side="right">收起人物名录</TooltipContent>
                </Tooltip>
              </div>
            </div>

            <div className="flex flex-wrap items-center gap-1 pt-0.5">
              <button
                type="button"
                onClick={() => setRoleFilter('all')}
                className={cn(
                  'rounded-md px-2 py-0.5 text-[10.5px] font-medium transition-colors cursor-pointer',
                  effectiveRoleFilter === 'all'
                    ? 'bg-primary text-primary-foreground'
                    : 'bg-white/70 text-muted-foreground hover:bg-accent hover:text-foreground'
                )}
              >
                全部 {people.length}
              </button>
              {PERSON_ROLE_OPTIONS.map((role) => {
                const count = people.filter((p) => p.role === role).length;
                if (count === 0) return null;
                return (
                  <button
                    key={role}
                    type="button"
                    onClick={() => setRoleFilter(role)}
                    className={cn(
                      'rounded-md px-2 py-0.5 text-[10.5px] font-medium transition-colors cursor-pointer',
                      effectiveRoleFilter === role
                        ? 'bg-primary text-primary-foreground'
                        : 'bg-white/70 text-muted-foreground hover:bg-accent hover:text-foreground'
                    )}
                  >
                    {PERSON_ROLE_META[role].label}
                  </button>
                );
              })}
            </div>
          </div>

          <div className="min-h-0 flex-1 overflow-y-auto p-2 space-y-0.5 workbench-scroll">
            {visiblePeople.length === 0 ? (
              <div className="rounded-md border border-dashed border-border/80 px-3 py-6 text-center text-[11px] text-muted-foreground">
                当前筛选下暂无干系人
              </div>
            ) : (
              visiblePeople.map((person) => {
                const active = activePerson?.id === person.id;
                const roleMeta = PERSON_ROLE_META[person.role];
                const redlineCount = person.boundaries.filter((b) => b.level === 'redline').length;
                const personAiBadge = aiChanges.unseenByKey.get(aiPersonKey(person.id));
                return (
                  <button
                    key={person.id}
                    type="button"
                    data-testid={`person-list-item-${person.id}`}
                    data-ai-changed={personAiBadge ? personAiBadge.kind : undefined}
                    aria-current={active ? 'true' : undefined}
                    onClick={() => {
                      setSelectedPersonId(person.id);
                      setConfirmDeleteId(null);
                      setQuickRulePersonId(null);
                      setPageError(null);
                      if (personAiBadge) {
                        markAiChangeSeen(personAiBadge.key);
                      }
                    }}
                    className={cn(
                      'relative flex w-full items-center gap-2.5 rounded-md px-2 py-2 text-left transition-colors cursor-pointer',
                      active
                        ? 'bg-accent text-foreground'
                        : personAiBadge
                          ? 'bg-rose-50/45 text-foreground hover:bg-rose-50/80'
                          : 'text-foreground/85 hover:bg-accent/60'
                    )}
                  >
                    <div
                      className={cn(
                        'relative flex size-7 shrink-0 items-center justify-center rounded-md text-xs font-semibold',
                        active
                          ? 'bg-primary text-primary-foreground'
                          : 'bg-white border border-border text-foreground/80'
                      )}
                    >
                      {person.name.slice(0, 1)}
                      {personAiBadge && (
                        <AiChangeDot
                          testId={`ai-change-dot-person-${person.id}`}
                          title={personAiBadge.label}
                          className="absolute -right-0.5 -top-0.5 size-2"
                        />
                      )}
                    </div>
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center justify-between gap-1.5">
                        <span
                          title={person.name}
                          className="truncate text-xs font-medium text-foreground"
                        >
                          {person.name}
                        </span>
                        {redlineCount > 0 && (
                          <span
                            title={`${redlineCount} 条沟通硬红线`}
                            className="inline-flex shrink-0 items-center gap-0.5 rounded bg-red-50 px-1 py-0 text-[10px] font-medium text-red-700 tabular-nums"
                          >
                            <span className="size-1.5 rounded-full bg-red-500" />
                            {redlineCount}
                          </span>
                        )}
                      </div>
                      <div className="mt-0.5 flex items-center gap-1 text-[11px] text-muted-foreground">
                        <span className="shrink-0">{roleMeta.label}</span>
                        <span className="opacity-50">·</span>
                        <span
                          title={person.title || person.org}
                          className="truncate"
                        >
                          {person.title || person.org}
                        </span>
                      </div>
                    </div>
                  </button>
                );
              })
            )}
          </div>
        </aside>
      )}

      {/* Right Full Dossier Workspace */}
      <section
        data-testid="people-detail-pane"
        className="@container flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-white"
      >
        {directoryCollapsed && (
          <div
            data-testid="people-collapsed-bar"
            className="flex shrink-0 items-center gap-2 border-b border-border/70 bg-muted/15 px-4 py-1.5"
          >
            <Tooltip>
              <TooltipTrigger asChild>
                <Button
                  variant="ghost"
                  size="xs"
                  data-testid="expand-people-directory-btn"
                  aria-label="展开干系人名录"
                  onClick={() => toggleDirectory(false)}
                  className="shrink-0 text-muted-foreground hover:text-foreground"
                >
                  <PanelLeftOpen className="size-3.5" />
                  <span>名录</span>
                </Button>
              </TooltipTrigger>
              <TooltipContent side="bottom">展开左侧人物名录</TooltipContent>
            </Tooltip>

            <span aria-hidden="true" className="h-4 w-px shrink-0 bg-border/70" />

            <div className="flex min-w-0 flex-1 items-center gap-1 overflow-x-auto py-0.5 workbench-scroll">
              {people.map((person) => {
                const active = activePerson?.id === person.id;
                const redlineCount = person.boundaries.filter((b) => b.level === 'redline').length;
                const personAiBadge = aiChanges.unseenByKey.get(aiPersonKey(person.id));
                return (
                  <button
                    key={person.id}
                    type="button"
                    data-testid={`person-pill-${person.id}`}
                    aria-current={active ? 'true' : undefined}
                    onClick={() => {
                      setSelectedPersonId(person.id);
                      setRoleFilter('all');
                      setConfirmDeleteId(null);
                      setQuickRulePersonId(null);
                      setPageError(null);
                      if (personAiBadge) {
                        markAiChangeSeen(personAiBadge.key);
                      }
                    }}
                    className={cn(
                      'inline-flex shrink-0 items-center gap-1.5 rounded-md px-2.5 py-1 text-xs transition-colors cursor-pointer',
                      active
                        ? 'bg-primary font-medium text-primary-foreground shadow-2xs'
                        : 'text-muted-foreground hover:bg-accent hover:text-foreground'
                    )}
                  >
                    {personAiBadge && (
                      <AiChangeDot
                        title={personAiBadge.label}
                        className={cn('size-1.5 ring-0', active && 'bg-rose-300')}
                      />
                    )}
                    <span>{person.name}</span>
                    {redlineCount > 0 && (
                      <span
                        title={`${redlineCount} 条沟通硬红线`}
                        className={cn(
                          'inline-flex items-center gap-0.5 rounded px-1 text-[10px] font-medium tabular-nums',
                          active
                            ? 'bg-white/20 text-primary-foreground'
                            : 'bg-red-500/10 text-red-600'
                        )}
                      >
                        <span
                          className={cn(
                            'size-1 rounded-full',
                            active ? 'bg-red-300' : 'bg-red-500'
                          )}
                        />
                        {redlineCount}
                      </span>
                    )}
                  </button>
                );
              })}
            </div>

            <Button
              variant="outline"
              size="xxs"
              data-testid="add-person-btn"
              onClick={openCreateDialog}
              className="shrink-0"
            >
              <UserPlus className="size-3" />
              新增人物
            </Button>
          </div>
        )}
        {pageError && (
          <div className="shrink-0 border-b border-border/70 px-6 py-3">
            <Banner
              tone="error"
              title={pageError.title}
              description={pageError.detail}
              onDismiss={() => setPageError(null)}
              data-testid="people-conflict-banner"
            />
          </div>
        )}

        {!activePerson || !activeRoleMeta ? (
          <div className="flex flex-1 flex-col items-center justify-center gap-3 p-8 text-center text-xs text-muted-foreground">
            <p>暂无干系人档案记录，点击下方按钮新增第一位关键干系人。</p>
            <Button variant="default" size="xs" onClick={openCreateDialog}>
              <UserPlus className="size-3.5" />
              新增人物
            </Button>
          </div>
        ) : (
          <div
            data-testid={`person-card-${activePerson.id}`}
            className="min-h-0 flex-1 overflow-y-auto px-6 py-5 workbench-scroll"
          >
            <div className="mx-auto w-full max-w-4xl space-y-6">
            {/* 1. Profile Header */}
            <header className="space-y-3 border-b border-border/80 pb-5">
              <div className="flex items-start justify-between gap-3">
                <div className="flex min-w-0 flex-1 items-start gap-3">
                  <div className="flex size-10 shrink-0 items-center justify-center rounded-lg bg-muted text-sm font-semibold text-foreground">
                    {activePerson.name.slice(0, 1)}
                  </div>
                  <div className="min-w-0 flex-1 space-y-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <h2 className="text-base font-semibold tracking-tight text-foreground">
                        {activePerson.name}
                      </h2>
                      <Badge variant={activeRoleMeta.badgeVariant}>{activeRoleMeta.label}</Badge>
                      {(() => {
                        const activePersonAiBadge = aiChanges.unseenByKey.get(
                          aiPersonKey(activePerson.id)
                        );
                        return activePersonAiBadge ? (
                          <AiChangeTag
                            badge={activePersonAiBadge}
                            testId={`ai-change-tag-person-${activePerson.id}`}
                            onDismiss={() => markAiChangeSeen(activePersonAiBadge.key)}
                          />
                        ) : null;
                      })()}
                    </div>
                    <p
                      title={`${activePerson.org}${activePerson.title ? ` · ${activePerson.title}` : ''}`}
                      className="flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground"
                    >
                      <Building2 className="size-3.5 shrink-0" />
                      <span className="min-w-0 break-words">
                        {activePerson.org}
                        {activePerson.title ? ` · ${activePerson.title}` : ''}
                      </span>
                    </p>
                  </div>
                </div>

                <div className="flex shrink-0 items-center gap-1.5">
                  <Button
                    variant="ghost"
                    size="xs"
                    data-testid="ask-copilot-person"
                    className="text-muted-foreground hover:text-foreground"
                    onClick={() =>
                      attachCopilotContext(
                        buildPersonContext(projectDetail.project.id, activePerson)
                      )
                    }
                  >
                    <Sparkles className="size-3.5" />
                    引用到助手
                  </Button>
                  <Button
                    variant="outline"
                    size="xs"
                    data-testid={`edit-person-${activePerson.id}`}
                    aria-label={`编辑人物 ${activePerson.name}`}
                    onClick={() => openEditDialog(activePerson)}
                  >
                    <Pencil className="size-3.5" />
                    编辑信息
                  </Button>
                  <Button
                    variant="ghost"
                    size="xs"
                    data-testid={`delete-person-${activePerson.id}`}
                    aria-label={`删除人物 ${activePerson.name}`}
                    className="text-muted-foreground hover:bg-red-50 hover:text-red-700"
                    onClick={() =>
                      setConfirmDeleteId((prev) =>
                        prev === activePerson.id ? null : activePerson.id
                      )
                    }
                  >
                    <Trash2 className="size-3.5" />
                    删除
                  </Button>
                </div>
              </div>

              {confirmDeleteId === activePerson.id && (
                <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-red-200 bg-red-50/80 px-3 py-2 text-xs text-red-900">
                  <span>确认删除「{activePerson.name}」？若仍关联项目事项或草稿，将先保留该档案。</span>
                  <div className="flex items-center gap-1.5">
                    <Button
                      variant="ghost"
                      size="xxs"
                      onClick={() => setConfirmDeleteId(null)}
                      disabled={isDeletingActive}
                    >
                      取消
                    </Button>
                    <Button
                      variant="destructive"
                      size="xxs"
                      data-testid={`confirm-delete-person-${activePerson.id}`}
                      onClick={() => void handleDeletePerson(activePerson)}
                      disabled={isDeletingActive}
                    >
                      {isDeletingActive && <Loader2 className="size-3 animate-spin" />}
                      确认删除
                    </Button>
                  </div>
                </div>
              )}

              {/* Role tips & concerns */}
              <div className="grid grid-cols-1 gap-3 pt-1 @2xl:grid-cols-2">
                <div className="rounded-lg border border-border/80 bg-muted/30 px-3.5 py-2.5 space-y-1">
                  <div className="text-[11px] font-medium text-muted-foreground">
                    核心关注点 ({activePerson.concerns.length})
                  </div>
                  {activePerson.concerns.length === 0 ? (
                    <p className="text-xs text-muted-foreground">暂未记录核心关注点。</p>
                  ) : (
                    <ul className="list-disc space-y-1 pl-4 text-xs leading-relaxed text-foreground/85 break-words">
                      {activePerson.concerns.map((concern, idx) => (
                        <li key={idx}>{concern}</li>
                      ))}
                    </ul>
                  )}
                </div>

                {activeRoleTips.length > 0 && (
                  <div className="rounded-lg border border-border/80 bg-muted/30 px-3.5 py-2.5 space-y-1">
                    <div className="inline-flex items-center gap-1.5 text-[11px] font-medium text-muted-foreground">
                      <Lightbulb className="size-3 text-amber-600/80" />
                      角色通用沟通提示
                    </div>
                    <ul className="list-disc space-y-0.5 pl-4 text-xs text-foreground/85 leading-relaxed">
                      {activeRoleTips.map((tip, idx) => (
                        <li key={idx}>{tip}</li>
                      ))}
                    </ul>
                  </div>
                )}
              </div>
            </header>

            {/* 2. Personal Communication Boundaries */}
            <section className="space-y-3">
              <div className="flex items-center justify-between gap-2">
                <div className="flex items-center gap-1.5">
                  <ShieldAlert className="size-4 text-red-600/85" />
                  <h3 className="text-xs font-semibold text-foreground">
                    个人沟通红线与建议 ({activePerson.boundaries.length})
                  </h3>
                </div>
                <Button
                  variant="outline"
                  size="xxs"
                  onClick={() => {
                    setQuickRulePersonId((prev) =>
                      prev === activePerson.id ? null : activePerson.id
                    );
                    setQuickRuleLevel('redline');
                    setQuickRuleContent('');
                  }}
                >
                  <Plus className="size-3" />
                  添加边界
                </Button>
              </div>

              {quickRulePersonId === activePerson.id && (
                <div className="space-y-2 rounded-lg border border-border bg-muted/35 p-3">
                  <div className="flex items-center gap-2">
                    <Select
                      aria-label="新边界级别"
                      size="xs"
                      containerClassName="w-auto"
                      value={quickRuleLevel}
                      onChange={(e) => setQuickRuleLevel(e.target.value as RuleLevel)}
                    >
                      <option value="redline">硬红线</option>
                      <option value="guideline">沟通准则</option>
                    </Select>
                  </div>
                  <Textarea
                    aria-label="新个人沟通边界内容"
                    value={quickRuleContent}
                    onChange={(e) => setQuickRuleContent(e.target.value)}
                    rows={2}
                    placeholder="输入针对该联系人的沟通红线或注意事项…"
                  />
                  <div className="flex justify-end gap-1.5">
                    <Button
                      variant="ghost"
                      size="xxs"
                      onClick={() => setQuickRulePersonId(null)}
                      disabled={savingQuickRule}
                    >
                      取消
                    </Button>
                    <Button
                      variant="default"
                      size="xxs"
                      onClick={() => void handleSaveQuickBoundary(activePerson)}
                      disabled={savingQuickRule || !quickRuleContent.trim()}
                    >
                      {savingQuickRule && <Loader2 className="size-3 animate-spin" />}
                      保存边界
                    </Button>
                  </div>
                </div>
              )}

              {activePerson.boundaries.length === 0 ? (
                <div className="rounded-lg border border-dashed border-border/80 px-4 py-6 text-center text-xs text-muted-foreground">
                  暂无专属个人沟通红线或建议，点击右上角「添加边界」即可记录。
                </div>
              ) : (
                <div className="space-y-2">
                  {activePerson.boundaries.map((rule) => (
                    <div
                      key={rule.id}
                      className={cn(
                        'rounded-lg border px-3.5 py-2.5 text-xs space-y-1.5 transition-colors',
                        rule.level === 'redline'
                          ? 'border-border/80 bg-card hover:border-red-300/70'
                          : 'border-border/70 bg-muted/25'
                      )}
                    >
                      <div className="flex min-w-0 items-start gap-2">
                        <RuleLevelBadge level={rule.level} />
                        <span className="min-w-0 flex-1 leading-relaxed text-foreground break-words">
                          {rule.content}
                        </span>
                      </div>
                      <EvidenceTriggerList
                        evidence={rule.evidence}
                        label="出处原话"
                        compact
                        className="pl-7"
                      />
                    </div>
                  ))}
                </div>
              )}
            </section>

            {/* 3. Linked Board Items & Outbound Deliverables */}
            <section className="grid grid-cols-1 gap-4 border-t border-border/80 pt-5 @2xl:grid-cols-2">
              <div className="space-y-2.5 min-w-0">
                <h3 className="text-xs font-semibold text-foreground">
                  关联推进事项 ({activeLinkedBoardItems.length})
                </h3>
                {activeLinkedBoardItems.length === 0 ? (
                  <p className="rounded-lg border border-dashed border-border/80 px-3.5 py-5 text-center text-xs text-muted-foreground">
                    暂无关联看板事项
                  </p>
                ) : (
                  <div className="space-y-1.5">
                    {activeLinkedBoardItems.map((item) => (
                      <button
                        key={item.id}
                        type="button"
                        title={item.title}
                        onClick={() =>
                          openSidePeek({ kind: 'board_item', itemId: item.id })
                        }
                        className="flex w-full min-w-0 flex-col gap-1 rounded-lg border border-border/80 bg-white px-3 py-2 text-left text-xs text-foreground transition-colors hover:border-foreground/30 hover:bg-muted/35 cursor-pointer"
                      >
                        <div className="flex min-w-0 items-start gap-2">
                          <StatusIcon column={item.column} size={13} className="mt-0.5 shrink-0" />
                          <span className="min-w-0 flex-1 font-medium leading-snug break-words">
                            {item.title}
                          </span>
                        </div>
                        {item.deadline && (
                          <div className="flex min-w-0 items-center gap-1 pl-5 text-[11px] text-muted-foreground tabular-nums">
                            <CalendarClock className="size-3 shrink-0 text-amber-600/80" />
                            <span className="min-w-0 truncate">截止 {item.deadline}</span>
                          </div>
                        )}
                      </button>
                    ))}
                  </div>
                )}
              </div>

              <div className="space-y-2.5 min-w-0">
                <h3 className="text-xs font-semibold text-foreground">
                  待发给 Ta 的交付草稿 ({activeOwnedDeliverables.length})
                </h3>
                {activeOwnedDeliverables.length === 0 ? (
                  <p className="rounded-lg border border-dashed border-border/80 px-3.5 py-5 text-center text-xs text-muted-foreground">
                    暂无名下待发交付草稿
                  </p>
                ) : (
                  <div className="space-y-1.5">
                    {activeOwnedDeliverables.map((entry) => {
                      const audit = projectDetail.audits.records[entry.rel_path];
                      return (
                        <button
                          key={entry.rel_path}
                          type="button"
                          title={pathBasename(entry.rel_path)}
                          onClick={() =>
                            openSidePeek({ kind: 'deliverable', path: entry.rel_path })
                          }
                          className="flex w-full min-w-0 items-center justify-between gap-2 rounded-lg border border-border/80 bg-white px-3 py-2 text-left text-xs text-foreground transition-colors hover:border-foreground/30 hover:bg-muted/35 cursor-pointer"
                        >
                          <span className="inline-flex min-w-0 flex-1 items-center gap-2">
                            <FileCheck2 className="size-3.5 shrink-0 text-muted-foreground" />
                            <span className="min-w-0 truncate font-medium">
                              {pathBasename(entry.rel_path)}
                            </span>
                          </span>
                          <FirewallShieldBadge audit={audit} />
                        </button>
                      );
                    })}
                  </div>
                )}
              </div>
            </section>
            </div>
          </div>
        )}
      </section>

      <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
        <DialogContent className="max-w-xl max-h-[85vh] overflow-y-auto workbench-scroll">
          <DialogHeader>
            <DialogTitle>
              {form.mode === 'create' ? '新增项目人物' : `编辑人物：${form.name}`}
            </DialogTitle>
            <DialogDescription>
              维护干系人角色、核心关注点与个人沟通边界；个人边界将自动参与后续交付草稿审校。
            </DialogDescription>
          </DialogHeader>

          {formError && <Banner tone="error" description={formError} />}

          <form onSubmit={(e) => void handleSavePerson(e)} className="space-y-3">
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div className="space-y-1">
                <label htmlFor="person-form-name" className="text-xs font-medium">
                  姓名/称呼 *
                </label>
                <Input
                  id="person-form-name"
                  value={form.name}
                  onChange={(e) => setForm((f) => ({ ...f, name: e.target.value }))}
                  placeholder="例如：邱主任"
                  required
                />
              </div>
              <div className="space-y-1">
                <label htmlFor="person-form-id" className="text-xs font-medium">
                  人物 ID {form.mode === 'create' ? '（选填，留空自动生成）' : '（不可更改）'}
                </label>
                <Input
                  id="person-form-id"
                  value={form.id}
                  disabled={form.mode === 'edit'}
                  onChange={(e) => setForm((f) => ({ ...f, id: e.target.value }))}
                  placeholder="例如：person-wang"
                  className="font-mono"
                />
              </div>
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
              <div className="space-y-1">
                <label htmlFor="person-form-org" className="text-xs font-medium">
                  所属单位 *
                </label>
                <Input
                  id="person-form-org"
                  value={form.org}
                  onChange={(e) => setForm((f) => ({ ...f, org: e.target.value }))}
                  placeholder="例如：砚湖水库运行中心"
                  required
                />
              </div>
              <div className="space-y-1">
                <label htmlFor="person-form-role" className="text-xs font-medium">
                  角色分类
                </label>
                <Select
                  id="person-form-role"
                  value={form.role}
                  onChange={(e) =>
                    setForm((f) => ({ ...f, role: e.target.value as PersonRole }))
                  }
                >
                  {PERSON_ROLE_OPTIONS.map((role) => (
                    <option key={role} value={role}>
                      {PERSON_ROLE_META[role].label}
                    </option>
                  ))}
                </Select>
              </div>
              <div className="space-y-1">
                <label htmlFor="person-form-title" className="text-xs font-medium">
                  职务（选填）
                </label>
                <Input
                  id="person-form-title"
                  value={form.title}
                  onChange={(e) => setForm((f) => ({ ...f, title: e.target.value }))}
                  placeholder="例如：主任 / 技术骨干"
                />
              </div>
            </div>

            <div className="space-y-1">
              <label htmlFor="person-form-concerns" className="text-xs font-medium">
                核心关注点（每行一条）
              </label>
              <Textarea
                id="person-form-concerns"
                value={form.concernsText}
                onChange={(e) => setForm((f) => ({ ...f, concernsText: e.target.value }))}
                rows={3}
                placeholder="每行输入一条关注点或决策诉求…"
              />
            </div>

            <div className="space-y-2">
              <div className="flex items-center justify-between">
                <span className="text-xs font-medium">个人沟通边界 ({form.boundaries.length})</span>
                <Button
                  type="button"
                  variant="ghost"
                  size="xxs"
                  onClick={() =>
                    setForm((f) => ({
                      ...f,
                      boundaries: [
                        ...f.boundaries,
                        {
                          id: createUniqueId(
                            'rule',
                            f.boundaries.map((b) => b.id)
                          ),
                          level: 'redline',
                          content: '',
                          evidence: [],
                        },
                      ],
                    }))
                  }
                >
                  <Plus className="size-3" />
                  添加边界
                </Button>
              </div>

              {form.boundaries.length === 0 ? (
                <p className="rounded border border-dashed border-border py-3 text-center text-[11px] text-muted-foreground">
                  暂无个人沟通边界，可点击右上角添加。
                </p>
              ) : (
                <div className="space-y-2">
                  {form.boundaries.map((rule, idx) => (
                    <div
                      key={rule.id || idx}
                      className="flex items-start gap-2 rounded-md border border-border bg-muted/25 p-2"
                    >
                      <Select
                        aria-label={`边界 ${idx + 1} 级别`}
                        containerClassName="w-auto shrink-0"
                        className="text-[11px]"
                        value={rule.level}
                        onChange={(e) =>
                          setForm((f) => ({
                            ...f,
                            boundaries: f.boundaries.map((b, i) =>
                              i === idx ? { ...b, level: e.target.value as RuleLevel } : b
                            ),
                          }))
                        }
                      >
                        <option value="redline">硬红线</option>
                        <option value="guideline">沟通准则</option>
                      </Select>
                      <Input
                        aria-label={`边界 ${idx + 1} 内容`}
                        value={rule.content}
                        onChange={(e) =>
                          setForm((f) => ({
                            ...f,
                            boundaries: f.boundaries.map((b, i) =>
                              i === idx ? { ...b, content: e.target.value } : b
                            ),
                          }))
                        }
                        placeholder="沟通红线或准则内容…"
                      />
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-xs"
                        aria-label="删除该条边界"
                        onClick={() =>
                          setForm((f) => ({
                            ...f,
                            boundaries: f.boundaries.filter((_, i) => i !== idx),
                          }))
                        }
                      >
                        <Trash2 className="size-3.5 text-muted-foreground" />
                      </Button>
                    </div>
                  ))}
                </div>
              )}
            </div>

            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={() => setDialogOpen(false)}
                disabled={savingForm}
              >
                取消
              </Button>
              <Button
                type="submit"
                variant="brand"
                data-testid="save-person-submit-btn"
                disabled={savingForm}
              >
                {savingForm ? (
                  <Loader2 className="size-3.5 animate-spin" />
                ) : (
                  <Save className="size-3.5" />
                )}
                保存人物档案
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  );
}
