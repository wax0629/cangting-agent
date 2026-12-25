import * as React from 'react';
import { AlertCircle, CheckCircle2, Info, TriangleAlert, X } from 'lucide-react';
import { cn } from '../../lib/utils';

export type FeedbackTone = 'info' | 'success' | 'warning' | 'error';

export interface ToastMessage {
  id: string;
  title: string;
  description?: string;
  tone?: FeedbackTone;
}

const toneStyles: Record<FeedbackTone, string> = {
  info: 'border-blue-200 bg-blue-50/95 text-blue-900',
  success: 'border-emerald-200 bg-emerald-50/95 text-emerald-900',
  warning: 'border-amber-200 bg-amber-50/95 text-amber-900',
  error: 'border-red-200 bg-red-50/95 text-red-900',
};

function ToneIcon({ tone }: { tone: FeedbackTone }) {
  switch (tone) {
    case 'success':
      return <CheckCircle2 className="size-4 shrink-0 text-emerald-600" />;
    case 'warning':
      return <TriangleAlert className="size-4 shrink-0 text-amber-600" />;
    case 'error':
      return <AlertCircle className="size-4 shrink-0 text-red-600" />;
    default:
      return <Info className="size-4 shrink-0 text-blue-600" />;
  }
}

export interface BannerProps extends React.ComponentProps<'div'> {
  tone?: FeedbackTone;
  title?: string;
  description?: string;
  onDismiss?: () => void;
}

export function Banner({
  tone = 'info',
  title,
  description,
  onDismiss,
  className,
  children,
  ...props
}: BannerProps) {
  return (
    <div
      role="status"
      data-slot="banner"
      className={cn(
        'flex items-start gap-2.5 rounded-lg border px-3 py-2 text-xs',
        toneStyles[tone],
        className
      )}
      {...props}
    >
      <div className="mt-0.5">
        <ToneIcon tone={tone} />
      </div>
      <div className="min-w-0 flex-1 space-y-0.5">
        {title && <div className="font-medium leading-snug">{title}</div>}
        {description && <div className="opacity-90 leading-relaxed">{description}</div>}
        {children}
      </div>
      {onDismiss && (
        <button
          type="button"
          onClick={onDismiss}
          aria-label="关闭提示"
          className="rounded p-0.5 opacity-70 transition-opacity hover:opacity-100 cursor-pointer"
        >
          <X className="size-3.5" />
        </button>
      )}
    </div>
  );
}

export function ToastViewport({
  toasts,
  onDismiss,
}: {
  toasts: ToastMessage[];
  onDismiss: (id: string) => void;
}) {
  if (toasts.length === 0) return null;
  return (
    <div
      aria-live="polite"
      className="pointer-events-none fixed bottom-4 left-1/2 z-50 flex w-full max-w-md -translate-x-1/2 flex-col gap-2 px-4"
    >
      {toasts.map((toast) => (
        <div key={toast.id} className="pointer-events-auto shadow-lg rounded-lg">
          <Banner
            tone={toast.tone ?? 'info'}
            title={toast.title}
            description={toast.description}
            onDismiss={() => onDismiss(toast.id)}
          />
        </div>
      ))}
    </div>
  );
}
