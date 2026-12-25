import { Quote, ShieldAlert } from 'lucide-react';
import { Badge, Card, CardContent, CardHeader, CardTitle } from '../components/ui';
import { useWorkbench } from '../store/WorkbenchContext';

/** ProjectCardView slot (implemented in full by M5-2 inside `web/src/views/`). */
export function ProjectCardView() {
  const { projectDetail, openSidePeek } = useWorkbench();
  if (!projectDetail) return null;

  const { project } = projectDetail;

  return (
    <div data-testid="project-card-view" className="mx-auto max-w-4xl space-y-4 p-4">
      <Card>
        <CardHeader>
          <CardTitle>项目卡更新审阅 ({project.card_updates.length})</CardTitle>
        </CardHeader>
        <CardContent className="space-y-2.5">
          {project.card_updates.length === 0 ? (
            <p className="text-xs text-muted-foreground">当前暂无待审阅的项目卡更新。</p>
          ) : (
            project.card_updates.map((cu) => (
              <div
                key={cu.id}
                className="rounded-md border border-border bg-muted/30 p-3 space-y-1.5"
              >
                <div className="flex items-center justify-between gap-2">
                  <span className="text-xs font-semibold text-foreground">{cu.field}</span>
                  <Badge
                    variant={
                      cu.status === 'pending'
                        ? 'warning'
                        : cu.status === 'confirmed'
                          ? 'success'
                          : 'muted'
                    }
                  >
                    {cu.status}
                  </Badge>
                </div>
                <div className="text-xs text-muted-foreground">
                  <span className="line-through">{cu.old_value || '（空）'}</span>
                  <span className="mx-1.5">→</span>
                  <span className="font-medium text-foreground">{cu.new_value}</span>
                </div>
                {cu.evidence[0] && (
                  <button
                    type="button"
                    onClick={() =>
                      openSidePeek({
                        kind: 'evidence',
                        sourcePath: cu.evidence[0].source_path,
                        quote: cu.evidence[0].quote,
                      })
                    }
                    className="inline-flex items-center gap-1 text-[11px] text-amber-800 hover:underline cursor-pointer"
                  >
                    <Quote className="size-3" />
                    查看原话出处
                  </button>
                )}
              </div>
            ))
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>项目硬红线与守则 ({project.guardrails.length})</CardTitle>
        </CardHeader>
        <CardContent className="space-y-2">
          {project.guardrails.length === 0 ? (
            <p className="text-xs text-muted-foreground">暂未配置项目守则。</p>
          ) : (
            project.guardrails.map((rule) => (
              <div
                key={rule.id}
                className="flex items-start gap-2 rounded-md border border-border px-3 py-2 text-xs"
              >
                <Badge variant={rule.level === 'redline' ? 'redline' : 'secondary'}>
                  {rule.level === 'redline' && <ShieldAlert className="size-3" />}
                  {rule.level === 'redline' ? 'REDLINE' : 'GUIDELINE'}
                </Badge>
                <span className="text-foreground leading-relaxed">{rule.content}</span>
              </div>
            ))
          )}
        </CardContent>
      </Card>
    </div>
  );
}
