import type { AiChangeBadge } from '../../lib/aiChangeTracker';
import { cn } from '../../lib/utils';

export interface AiChangeDotProps {
  title?: string;
  className?: string;
  testId?: string;
}

/** Compact corner/inline rose notification dot signaling a recent AI modification. */
export function AiChangeDot({
  title = 'AI 最近更新',
  className,
  testId,
}: AiChangeDotProps) {
  return (
    <span
      data-testid={testId}
      title={title}
      aria-label={title}
      className={cn(
        'inline-block size-2 shrink-0 rounded-full bg-rose-500 ring-2 ring-white',
        className
      )}
    />
  );
}

export interface AiChangeTagProps {
  badge: AiChangeBadge;
  onDismiss?: () => void;
  className?: string;
  testId?: string;
}

/** Compact rose-tinted label showing what AI recently changed (added, moved, or updated). */
export function AiChangeTag({
  badge,
  onDismiss,
  className,
  testId,
}: AiChangeTagProps) {
  const text = badge.detail ? `${badge.label} · ${badge.detail}` : badge.label;
  const sharedClass = cn(
    'inline-flex max-w-full items-center gap-1 rounded-full border border-rose-200/90 bg-rose-50/90 px-1.5 py-0 text-[10px] font-medium leading-4 text-rose-700',
    className
  );

  if (onDismiss) {
    return (
      <button
        type="button"
        data-testid={testId}
        title={`${text}（点击标为已阅）`}
        onClick={(e) => {
          e.stopPropagation();
          onDismiss();
        }}
        className={cn(
          sharedClass,
          'transition-colors hover:border-rose-300 hover:bg-rose-100/80 cursor-pointer'
        )}
      >
        <span className="size-1.5 shrink-0 rounded-full bg-rose-500" aria-hidden="true" />
        <span className="truncate">{text}</span>
      </button>
    );
  }

  return (
    <span data-testid={testId} title={text} className={sharedClass}>
      <span className="size-1.5 shrink-0 rounded-full bg-rose-500" aria-hidden="true" />
      <span className="truncate">{text}</span>
    </span>
  );
}
