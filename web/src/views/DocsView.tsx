import { FileCheck2, FileText } from 'lucide-react';
import { Card, CardContent, CardHeader, CardTitle, FirewallShieldBadge } from '../components/ui';
import { formatFileSize, pathBasename } from '../lib/utils';
import { useWorkbench } from '../store/WorkbenchContext';

/** DocsView slot (implemented in full by M5-2 inside `web/src/views/`). */
export function DocsView() {
  const { projectDetail, openSidePeek } = useWorkbench();
  if (!projectDetail) return null;

  return (
    <div data-testid="docs-view" className="grid gap-4 p-4 lg:grid-cols-2">
      <Card>
        <CardHeader>
          <CardTitle>原始资料 ({projectDetail.sources.length})</CardTitle>
        </CardHeader>
        <CardContent className="space-y-1.5">
          {projectDetail.sources.length === 0 ? (
            <p className="text-xs text-muted-foreground">暂无原始资料。</p>
          ) : (
            projectDetail.sources.map((entry) => (
              <button
                key={entry.rel_path}
                type="button"
                onClick={() =>
                  openSidePeek({ kind: 'evidence', sourcePath: entry.rel_path })
                }
                className="flex w-full items-center justify-between gap-2 rounded-md border border-border px-2.5 py-2 text-left text-xs hover:bg-accent cursor-pointer"
              >
                <span className="inline-flex min-w-0 items-center gap-1.5">
                  <FileText className="size-3.5 shrink-0 text-muted-foreground" />
                  <span className="truncate font-mono">{pathBasename(entry.rel_path)}</span>
                </span>
                <span className="shrink-0 text-[11px] text-muted-foreground tabular-nums">
                  {entry.lines} 行 · {formatFileSize(entry.size_bytes)}
                </span>
              </button>
            ))
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>交付草稿 ({projectDetail.deliverables.length})</CardTitle>
        </CardHeader>
        <CardContent className="space-y-1.5">
          {projectDetail.deliverables.length === 0 ? (
            <p className="text-xs text-muted-foreground">暂无交付草稿。</p>
          ) : (
            projectDetail.deliverables.map((entry) => {
              const audit = projectDetail.audits.records[entry.rel_path];
              return (
                <button
                  key={entry.rel_path}
                  type="button"
                  onClick={() =>
                    openSidePeek({ kind: 'deliverable', path: entry.rel_path })
                  }
                  className="flex w-full items-center justify-between gap-2 rounded-md border border-border px-2.5 py-2 text-left text-xs hover:bg-accent cursor-pointer"
                >
                  <span className="inline-flex min-w-0 items-center gap-1.5">
                    <FileCheck2 className="size-3.5 shrink-0 text-muted-foreground" />
                    <span className="truncate font-mono">{entry.rel_path}</span>
                  </span>
                  <FirewallShieldBadge audit={audit} />
                </button>
              );
            })
          )}
        </CardContent>
      </Card>
    </div>
  );
}
