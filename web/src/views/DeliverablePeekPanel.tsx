import { DeliverableAuditEditor } from './viewShared';

export interface DeliverablePeekPanelProps {
  projectId: string;
  path: string;
}

/** Side Peek deliverable preview, pure Markdown copy, instant save, and manual firewall re-review panel. */
export function DeliverablePeekPanel({ projectId, path }: DeliverablePeekPanelProps) {
  return (
    <DeliverableAuditEditor
      key={`${projectId}::${path}`}
      projectId={projectId}
      path={path}
      compact
      testId="deliverable-peek-panel"
    />
  );
}
