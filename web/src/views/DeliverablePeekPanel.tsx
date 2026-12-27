import type { AiFileDiff } from '../lib/aiDiff';
import { DeliverableAuditEditor } from './viewShared';

export interface DeliverablePeekPanelProps {
  projectId: string;
  path: string;
  aiDiff?: AiFileDiff;
}

/** Side Peek deliverable preview, AI diff inspection, pure Markdown copy, instant save, and manual firewall re-review panel. */
export function DeliverablePeekPanel({
  projectId,
  path,
  aiDiff,
}: DeliverablePeekPanelProps) {
  return (
    <DeliverableAuditEditor
      key={`${projectId}::${path}`}
      projectId={projectId}
      path={path}
      aiDiff={aiDiff}
      compact
      testId="deliverable-peek-panel"
    />
  );
}
