import * as React from 'react';
import { Copy, Loader2 } from 'lucide-react';
import { apiClient } from '../api/client';
import type { FirewallAuditRecord } from '../api/types';
import { Banner, Button, FirewallShieldBadge, MarkdownContent } from '../components/ui';
import { formatErrorMessage, useWorkbench } from '../store/WorkbenchContext';

export interface DeliverablePeekPanelProps {
  projectId: string;
  path: string;
}

/** Deliverable Side Peek slot (enriched with editing & re-review controls by M5-2). */
export function DeliverablePeekPanel({ projectId, path }: DeliverablePeekPanelProps) {
  const { refreshVersion, pushToast } = useWorkbench();
  const [content, setContent] = React.useState('');
  const [audit, setAudit] = React.useState<FirewallAuditRecord | null>(null);
  const [loading, setLoading] = React.useState(true);
  const [error, setError] = React.useState<string | null>(null);
  const loadedKeyRef = React.useRef<string | null>(null);

  React.useEffect(() => {
    let active = true;
    const controller = new AbortController();
    const docKey = `${projectId}::${path}`;
    const isTargetChange = loadedKeyRef.current !== docKey;

    if (isTargetChange) {
      setLoading(true);
      setError(null);
    }

    void apiClient
      .getProjectDoc(projectId, path, { signal: controller.signal })
      .then((res) => {
        if (!active) return;
        loadedKeyRef.current = docKey;
        setContent(res.content);
        setAudit(res.latest_audit);
        setError(null);
        setLoading(false);
      })
      .catch((err) => {
        if (!active || controller.signal.aborted) return;
        setError(formatErrorMessage(err));
        setLoading(false);
      });

    return () => {
      active = false;
      controller.abort();
    };
  }, [projectId, path, refreshVersion]);

  const handleCopy = async () => {
    if (!navigator.clipboard || typeof navigator.clipboard.writeText !== 'function') {
      pushToast({ tone: 'error', title: '当前环境不支持自动复制，请手动选中复制' });
      return;
    }
    try {
      await navigator.clipboard.writeText(content);
      pushToast({ tone: 'success', title: '已复制纯净 Markdown 正文' });
    } catch {
      pushToast({ tone: 'error', title: '复制失败，请手动选中复制' });
    }
  };

  if (loading) {
    return (
      <div className="flex items-center justify-center gap-2 py-12 text-xs text-muted-foreground">
        <Loader2 className="size-4 animate-spin" />
        <span>正在加载交付草稿…</span>
      </div>
    );
  }

  if (error) {
    return (
      <div className="p-4">
        <Banner tone="error" title="无法读取交付草稿" description={error} />
      </div>
    );
  }

  return (
    <div className="flex h-full flex-col" data-testid="deliverable-peek-panel">
      <div className="flex items-center justify-between gap-2 border-b border-border bg-muted/40 px-4 py-2">
        <FirewallShieldBadge audit={audit} />
        <Button variant="outline" size="xs" onClick={() => void handleCopy()}>
          <Copy className="size-3.5" />
          复制正文
        </Button>
      </div>
      <div className="flex-1 overflow-auto p-4 workbench-scroll">
        <MarkdownContent content={content} />
      </div>
    </div>
  );
}
