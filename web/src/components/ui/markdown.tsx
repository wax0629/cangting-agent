import * as React from 'react';
import { Loader2 } from 'lucide-react';
import { cn } from '../../lib/utils';

const LazyMarkdownRenderer = React.lazy(() => import('./markdown-renderer'));

export interface MarkdownContentProps {
  content: string;
  className?: string;
}

/** Lazy-loaded GFM Markdown viewer that keeps react-markdown/remark-gfm out of the initial entry chunk. */
export function MarkdownContent({ content, className }: MarkdownContentProps) {
  return (
    <div className={cn('prose-workbench', className)}>
      <React.Suspense
        fallback={
          <div className="flex items-center gap-2 py-4 text-xs text-muted-foreground">
            <Loader2 className="size-3.5 animate-spin" />
            <span>正在渲染文档…</span>
          </div>
        }
      >
        <LazyMarkdownRenderer content={content} />
      </React.Suspense>
    </div>
  );
}
