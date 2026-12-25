import * as React from 'react';
import {
  Building2,
  FileCheck2,
  Lightbulb,
  Loader2,
  Pencil,
  Plus,
  Save,
  ShieldAlert,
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
  Badge,
  Banner,
  Button,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  FirewallShieldBadge,
  Input,
  StatusIcon,
  Textarea,
} from '../components/ui';
import { cn, pathBasename } from '../lib/utils';
import { useWorkbench } from '../store/WorkbenchContext';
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
): RuleItem[] {
  const baselineById = new Map(baselineRules.map((r) => [r.id, r]));
  const latestById = new Map(latestRules.map((r) => [r.id, r]));
  const editedIds = new Set(editedRules.map((r) => r.id));

  const merged: RuleItem[] = [];
  for (const rule of editedRules) {
    const base = baselineById.get(rule.id);
    const latest = latestById.get(rule.id);
    if (!base) {
      merged.push(rule);
      continue;
    }
    const unchangedByUser =
      rule.level === base.level && rule.content === base.content;
    if (unchangedByUser && latest) {
      merged.push(latest);
    } else {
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
  return merged;
}

/**
 * PeopleView: stakeholder directory with role classification, built-in role communication tips,
 * personal boundaries (REDLINE / GUIDELINE), linked board items/deliverables, and 409-safe CRUD.
 */
export function PeopleView() {
  const { projectDetail, openSidePeek, mutatePeople, pushToast } = useWorkbench();

  const [roleFilter, setRoleFilter] = React.useState<'all' | PersonRole>('all');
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

  if (!projectDetail) return null;

  const { people } = projectDetail.people;
  const effectiveRoleFilter =
    roleFilter !== 'all' && people.some((p) => p.role === roleFilter) ? roleFilter : 'all';
  const visiblePeople =
    effectiveRoleFilter === 'all' ? people : people.filter((p) => p.role === effectiveRoleFilter);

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
            boundaries: mergePersonBoundaries(
              base.boundaries,
              cleanedBoundaries,
              latestPerson.boundaries
            ),
          };
          return latestPeople.map((p) => (p.id === personId ? mergedPerson : p));
        },
        { projectId: targetProjectId }
      );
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
        description: '新边界已立即约束该联系人的交付草稿防火墙审校',
      });
    } catch (err) {
      setPageError(describeApiConflict(err, '添加个人沟通边界失败'));
    } finally {
      setSavingQuickRule(false);
    }
  };

  return (
    <div data-testid="people-view" className="mx-auto max-w-5xl space-y-4 p-4 pb-10">
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-surface px-4 py-2.5">
        <div className="flex flex-wrap items-center gap-1.5">
          <button
            type="button"
            onClick={() => setRoleFilter('all')}
            className={cn(
              'rounded-md px-2 py-0.5 text-[11px] font-medium transition-colors cursor-pointer',
              effectiveRoleFilter === 'all'
                ? 'bg-primary text-primary-foreground'
                : 'bg-muted text-muted-foreground hover:text-foreground'
            )}
          >
            全部 ({people.length})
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
                  'rounded-md px-2 py-0.5 text-[11px] font-medium transition-colors cursor-pointer',
                  effectiveRoleFilter === role
                    ? 'bg-primary text-primary-foreground'
                    : 'bg-muted text-muted-foreground hover:text-foreground'
                )}
              >
                {PERSON_ROLE_META[role].label} ({count})
              </button>
            );
          })}
        </div>

        <Button
          variant="outline"
          size="xs"
          data-testid="add-person-btn"
          onClick={openCreateDialog}
        >
          <UserPlus className="size-3.5" />
          新增人物
        </Button>
      </div>

      {pageError && (
        <Banner
          tone="error"
          title={pageError.title}
          description={pageError.detail}
          data-testid="people-conflict-banner"
        />
      )}

      {visiblePeople.length === 0 ? (
        <div className="rounded-lg border border-dashed border-border bg-surface p-10 text-center text-xs text-muted-foreground">
          当前筛选下暂无人物档案记录。
        </div>
      ) : (
        <div className="grid grid-cols-1 gap-3.5 xl:grid-cols-2">
          {visiblePeople.map((person) => {
            const roleMeta = PERSON_ROLE_META[person.role];
            const roleTips = DEFAULT_ROLE_TIPS[person.role];
            const ownedDeliverables = projectDetail.deliverables.filter((entry) =>
              entry.rel_path.startsWith(`deliverables/${person.id}/`)
            );
            const linkedBoardItems = projectDetail.board.items.filter(
              (item) => item.target_person_id === person.id
            );
            const isDeleting = deletingId === person.id;

            return (
              <Card key={person.id} data-testid={`person-card-${person.id}`}>
                <CardHeader className="pb-2.5">
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0 space-y-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <CardTitle className="text-sm">{person.name}</CardTitle>
                        <Badge variant={roleMeta.badgeVariant}>{roleMeta.label}</Badge>
                        <span className="font-mono text-[10px] text-muted-foreground">
                          {person.id}
                        </span>
                      </div>
                      <p className="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
                        <Building2 className="size-3.5 shrink-0" />
                        <span>
                          {person.org}
                          {person.title ? ` · ${person.title}` : ''}
                        </span>
                      </p>
                    </div>

                    <div className="flex shrink-0 items-center gap-1">
                      <Button
                        variant="ghost"
                        size="icon-xs"
                        data-testid={`edit-person-${person.id}`}
                        aria-label={`编辑人物 ${person.name}`}
                        onClick={() => openEditDialog(person)}
                      >
                        <Pencil className="size-3.5 text-muted-foreground" />
                      </Button>
                      <Button
                        variant="ghost"
                        size="icon-xs"
                        data-testid={`delete-person-${person.id}`}
                        aria-label={`删除人物 ${person.name}`}
                        onClick={() =>
                          setConfirmDeleteId((prev) => (prev === person.id ? null : person.id))
                        }
                      >
                        <Trash2 className="size-3.5 text-muted-foreground hover:text-red-600" />
                      </Button>
                    </div>
                  </div>
                </CardHeader>

                <CardContent className="space-y-3 text-xs">
                  {confirmDeleteId === person.id && (
                    <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-red-200 bg-red-50/80 px-3 py-2 text-red-900">
                      <span>确认删除「{person.name}」？若仍存在引用将被拦截。</span>
                      <div className="flex items-center gap-1.5">
                        <Button
                          variant="ghost"
                          size="xxs"
                          onClick={() => setConfirmDeleteId(null)}
                          disabled={isDeleting}
                        >
                          取消
                        </Button>
                        <Button
                          variant="destructive"
                          size="xxs"
                          data-testid={`confirm-delete-person-${person.id}`}
                          onClick={() => void handleDeletePerson(person)}
                          disabled={isDeleting}
                        >
                          {isDeleting && <Loader2 className="size-3 animate-spin" />}
                          确认删除
                        </Button>
                      </div>
                    </div>
                  )}

                  {roleTips.length > 0 && (
                    <div className="rounded-md border border-blue-200/70 bg-blue-50/50 px-2.5 py-2 space-y-1">
                      <div className="inline-flex items-center gap-1 text-[11px] font-semibold text-blue-900">
                        <Lightbulb className="size-3 text-blue-600" />
                        角色通用沟通提示
                      </div>
                      <ul className="list-disc space-y-0.5 pl-4 text-[11px] text-blue-950/85">
                        {roleTips.map((tip, idx) => (
                          <li key={idx}>{tip}</li>
                        ))}
                      </ul>
                    </div>
                  )}

                  <div className="space-y-1">
                    <div className="text-[11px] font-semibold text-muted-foreground">
                      核心诉求与关注点 ({person.concerns.length})
                    </div>
                    {person.concerns.length === 0 ? (
                      <p className="text-[11px] text-muted-foreground">暂未记录核心诉求。</p>
                    ) : (
                      <ul className="list-disc space-y-1 pl-4 text-xs text-foreground/90 leading-relaxed">
                        {person.concerns.map((concern, idx) => (
                          <li key={idx}>{concern}</li>
                        ))}
                      </ul>
                    )}
                  </div>

                  <div className="space-y-1.5">
                    <div className="flex items-center justify-between gap-2">
                      <span className="inline-flex items-center gap-1 text-[11px] font-semibold text-muted-foreground">
                        <ShieldAlert className="size-3 text-red-600" />
                        个人沟通边界 ({person.boundaries.length})
                      </span>
                      <button
                        type="button"
                        onClick={() => {
                          setQuickRulePersonId((prev) =>
                            prev === person.id ? null : person.id
                          );
                          setQuickRuleLevel('redline');
                          setQuickRuleContent('');
                        }}
                        className="inline-flex items-center gap-0.5 text-[11px] font-medium text-brand hover:underline cursor-pointer"
                      >
                        <Plus className="size-3" />
                        添加边界
                      </button>
                    </div>

                    {quickRulePersonId === person.id && (
                      <div className="space-y-2 rounded-md border border-brand/40 bg-brand-soft/30 p-2.5">
                        <div className="flex items-center gap-1.5">
                          <select
                            aria-label="新边界级别"
                            value={quickRuleLevel}
                            onChange={(e) => setQuickRuleLevel(e.target.value as RuleLevel)}
                            className="h-7 rounded border border-input bg-surface px-2 text-[11px] outline-none"
                          >
                            <option value="redline">REDLINE（硬红线）</option>
                            <option value="guideline">GUIDELINE（沟通准则）</option>
                          </select>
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
                            variant="brand"
                            size="xxs"
                            onClick={() => void handleSaveQuickBoundary(person)}
                            disabled={savingQuickRule || !quickRuleContent.trim()}
                          >
                            {savingQuickRule && <Loader2 className="size-3 animate-spin" />}
                            保存边界
                          </Button>
                        </div>
                      </div>
                    )}

                    {person.boundaries.length === 0 ? (
                      <p className="text-[11px] text-muted-foreground">暂无专属个人沟通边界。</p>
                    ) : (
                      <div className="space-y-1.5">
                        {person.boundaries.map((rule) => (
                          <div
                            key={rule.id}
                            className={cn(
                              'rounded-md border px-2.5 py-2 space-y-1.5',
                              rule.level === 'redline'
                                ? 'border-red-200 bg-red-50/45'
                                : 'border-border bg-muted/25'
                            )}
                          >
                            <div className="flex items-start gap-2">
                              <RuleLevelBadge level={rule.level} />
                              <span className="leading-relaxed text-foreground">
                                {rule.content}
                              </span>
                            </div>
                            <EvidenceTriggerList
                              evidence={rule.evidence}
                              label="出处原话"
                              compact
                            />
                          </div>
                        ))}
                      </div>
                    )}
                  </div>

                  {(ownedDeliverables.length > 0 || linkedBoardItems.length > 0) && (
                    <div className="space-y-2 border-t border-border/80 pt-2.5">
                      {ownedDeliverables.length > 0 && (
                        <div className="space-y-1">
                          <div className="text-[11px] font-semibold text-muted-foreground">
                            名下交付草稿 ({ownedDeliverables.length})
                          </div>
                          <div className="flex flex-wrap gap-1.5">
                            {ownedDeliverables.map((entry) => {
                              const audit = projectDetail.audits.records[entry.rel_path];
                              return (
                                <button
                                  key={entry.rel_path}
                                  type="button"
                                  onClick={() =>
                                    openSidePeek({ kind: 'deliverable', path: entry.rel_path })
                                  }
                                  className="inline-flex max-w-full items-center gap-1.5 rounded-md border border-border bg-muted/50 px-2 py-1 text-[11px] text-foreground transition-colors hover:border-brand hover:text-brand cursor-pointer"
                                >
                                  <FileCheck2 className="size-3 shrink-0 text-brand" />
                                  <span className="max-w-44 truncate">
                                    {pathBasename(entry.rel_path)}
                                  </span>
                                  <FirewallShieldBadge
                                    audit={audit}
                                    compact
                                    className="border-0 bg-transparent px-0 py-0"
                                  />
                                </button>
                              );
                            })}
                          </div>
                        </div>
                      )}

                      {linkedBoardItems.length > 0 && (
                        <div className="space-y-1">
                          <div className="text-[11px] font-semibold text-muted-foreground">
                            关联看板事项 ({linkedBoardItems.length})
                          </div>
                          <div className="flex flex-wrap gap-1.5">
                            {linkedBoardItems.map((item) => (
                              <button
                                key={item.id}
                                type="button"
                                onClick={() =>
                                  openSidePeek({ kind: 'board_item', itemId: item.id })
                                }
                                className="inline-flex max-w-full items-center gap-1.5 rounded-md border border-border bg-surface px-2 py-0.5 text-[11px] text-foreground transition-colors hover:border-brand hover:text-brand cursor-pointer"
                              >
                                <StatusIcon column={item.column} size={12} />
                                <span className="max-w-48 truncate">{item.title}</span>
                              </button>
                            ))}
                          </div>
                        </div>
                      )}
                    </div>
                  )}
                </CardContent>
              </Card>
            );
          })}
        </div>
      )}

      <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
        <DialogContent className="max-w-xl max-h-[85vh] overflow-y-auto workbench-scroll">
          <DialogHeader>
            <DialogTitle>
              {form.mode === 'create' ? '新增项目人物' : `编辑人物：${form.name}`}
            </DialogTitle>
            <DialogDescription>
              维护干系人角色、核心诉求与专属沟通边界；个人边界将自动参与其交付草稿的防火墙审校。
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
                <select
                  id="person-form-role"
                  value={form.role}
                  onChange={(e) =>
                    setForm((f) => ({ ...f, role: e.target.value as PersonRole }))
                  }
                  className="flex h-8.5 w-full rounded-md border border-input bg-surface px-2.5 text-xs outline-none"
                >
                  {PERSON_ROLE_OPTIONS.map((role) => (
                    <option key={role} value={role}>
                      {PERSON_ROLE_META[role].label}
                    </option>
                  ))}
                </select>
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
                核心诉求（每行一条）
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
                      <select
                        aria-label={`边界 ${idx + 1} 级别`}
                        value={rule.level}
                        onChange={(e) =>
                          setForm((f) => ({
                            ...f,
                            boundaries: f.boundaries.map((b, i) =>
                              i === idx ? { ...b, level: e.target.value as RuleLevel } : b
                            ),
                          }))
                        }
                        className="h-8 shrink-0 rounded border border-input bg-surface px-1.5 text-[11px] outline-none"
                      >
                        <option value="redline">REDLINE</option>
                        <option value="guideline">GUIDELINE</option>
                      </select>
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
