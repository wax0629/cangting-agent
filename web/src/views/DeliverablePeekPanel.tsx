import type { AiFileDiff } from '../lib/aiDiff';
import { DeliverableAuditEditor } from './viewShared';

export interface DeliverablePeekPanelProps {
  projectId: string;
  path: string;
  aiDiff?: AiFileDiff;
  onDirtyChange?: (dirty: boolean) => void;
}

/** Side Peek deliverable preview, AI diff inspection, pure Markdown copy, instant save, and manual firewall re-review panel. */
export function DeliverablePeekPanel({
  projectId,
  path,
  aiDiff,
  onDirtyChange,
}: DeliverablePeekPanelProps) {
  return (
    <DeliverableAuditEditor
      key={`${projectId}::${path}`}
      projectId={projectId}
      path={path}
      aiDiff={aiDiff}
      compact
      onDirtyChange={onDirtyChange}
      testId="deliverable-peek-panel"
    />
  );
}
