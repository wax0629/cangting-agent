import { Badge, Card, CardContent, CardHeader, CardTitle } from '../components/ui';
import { useWorkbench } from '../store/WorkbenchContext';

/** PeopleView slot (implemented in full by M5-2 inside `web/src/views/`). */
export function PeopleView() {
  const { projectDetail } = useWorkbench();
  if (!projectDetail) return null;

  const { people } = projectDetail.people;

  return (
    <div data-testid="people-view" className="grid gap-3 p-4 sm:grid-cols-2">
      {people.length === 0 ? (
        <div className="col-span-full rounded-lg border border-dashed border-border p-8 text-center text-xs text-muted-foreground">
          暂无人物档案记录。
        </div>
      ) : (
        people.map((person) => (
          <Card key={person.id}>
            <CardHeader className="pb-2">
              <div className="flex items-center justify-between gap-2">
                <CardTitle>{person.name}</CardTitle>
                <Badge variant="outline">{person.role}</Badge>
              </div>
              <p className="text-xs text-muted-foreground">
                {person.org}
                {person.title ? ` · ${person.title}` : ''}
              </p>
            </CardHeader>
            <CardContent className="space-y-1.5 text-xs">
              <div className="text-muted-foreground">
                沟通边界：{person.boundaries.length} 条 · 核心关注：{person.concerns.length} 项
              </div>
            </CardContent>
          </Card>
        ))
      )}
    </div>
  );
}
