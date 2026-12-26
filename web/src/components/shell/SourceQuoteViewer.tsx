import * as React from 'react';
import { AlertCircle, CheckCircle2, FileText, Loader2, Quote } from 'lucide-react';
import { apiClient } from '../../api/client';
import { splitHighlightedSegments } from '../../lib/quoteMatch';
import { pathBasename } from '../../lib/utils';
import { formatErrorMessage } from '../../store/WorkbenchContext';
import { Badge } from '../ui/badge';
import { Banner } from '../ui/toast';

export interface SourceQuoteViewerProps {
  projectId: string;
  sourcePath: string;
  quote?: string;
  refreshVersion?: number;
  scrollTrigger?: number;
  className?: string;
}

/**
 * Fetches a project source Markdown file and highlights an exact verbatim quote
 * across line breaks and Unicode whitespace, auto-scrolling to the highlighted mark.
 */
export function SourceQuoteViewer({
  projectId,
  sourcePath,
  quote,
  refreshVersion = 0,
  scrollTrigger = 0,
  className,
}: SourceQuoteViewerProps) {
  const [content, setContent] = React.useState<string>('');
  const [loading, setLoading] = React.useState<boolean>(true);
  const [error, setError] = React.useState<string | null>(null);
  const markRef = React.useRef<HTMLElement | null>(null);
  const loadedKeyRef = React.useRef<string | null>(null);

  React.useEffect(() => {
    let active = true;
    const controller = new AbortController();
    const docKey = `${projectId}::${sourcePath}`;
    const isTargetChange = loadedKeyRef.current !== docKey;

    // Only show loading spinner on target change; silent refreshes update content in place without losing scroll.
    if (isTargetChange) {
      setLoading(true);
      setError(null);
    }

    void apiClient
      .getProjectDoc(projectId, sourcePath, { signal: controller.signal })
      .then((res) => {
        if (!active) return;
        loadedKeyRef.current = docKey;
        setContent(res.content);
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
  }, [projectId, sourcePath, refreshVersion]);

  const segments = React.useMemo(
    () => splitHighlightedSegments(content, quote),
    [content, quote]
  );

  const matched = React.useMemo(
    () => segments.some((seg) => seg.highlighted),
    [segments]
  );

  React.useEffect(() => {
    if (!loading && matched && markRef.current) {
      markRef.current.scrollIntoView?.({ block: 'center', behavior: 'smooth' });
    }
  }, [loading, matched, quote, sourcePath, scrollTrigger]);

  if (loading) {
    return (
      <div className="flex items-center justify-center gap-2 py-12 text-xs text-muted-foreground">
        <Loader2 className="size-4 animate-spin" />
        <span>正在加载资料原文…</span>
      </div>
    );
  }

  if (error) {
    return (
      <div className="p-4">
        <Banner tone="error" title="无法读取原始资料" description={error} />
      </div>
    );
  }

  return (
    <div className={className} data-testid="source-quote-viewer">
      <div className="sticky top-0 z-10 bg-white/95 backdrop-blur-xs">
        {quote && (
          <div className="border-b border-border/80 bg-amber-50/45 px-4 py-2.5 space-y-1">
            <div className="flex items-center justify-between gap-2">
              <span className="inline-flex items-center gap-1.5 text-[11px] font-medium text-amber-900">
                <Quote className="size-3.5 text-amber-600" />
                原文证据核对
              </span>
              {matched ? (
                <Badge variant="success">
                  <CheckCircle2 className="size-3" />
                  已定位原话
                </Badge>
              ) : (
                <Badge variant="warning">
                  <AlertCircle className="size-3" />
                  未在当前原文匹配
                </Badge>
              )}
            </div>
            <p className="text-xs text-foreground/85 leading-relaxed line-clamp-2">
              “{quote}”
            </p>
          </div>
        )}

        <div className="flex items-center gap-1.5 border-b border-border/70 bg-muted/35 px-4 py-1.5 text-[11px] text-muted-foreground">
          <FileText className="size-3.5 shrink-0" />
          <span title={sourcePath} className="truncate font-mono">
            {pathBasename(sourcePath)}
          </span>
        </div>
      </div>

      <div className="px-5 py-4">
        <div className="whitespace-pre-wrap break-words font-sans text-[13px] leading-7 text-foreground/90">
          {segments.map((seg, idx) =>
            seg.highlighted ? (
              <mark
                key={idx}
                ref={markRef}
                data-testid="quote-highlight-mark"
                className="quote-mark"
              >
                {seg.text}
              </mark>
            ) : (
              <React.Fragment key={idx}>{seg.text}</React.Fragment>
            )
          )}
        </div>
      </div>
    </div>
  );
}
