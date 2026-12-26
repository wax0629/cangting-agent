import * as React from 'react';
import { cva, type VariantProps } from 'class-variance-authority';
import { cn } from '../../lib/utils';

export const badgeVariants = cva(
  'inline-flex shrink-0 items-center rounded-md border px-1.5 py-0.5 text-[11px] font-medium leading-tight max-w-full min-w-0 overflow-hidden whitespace-nowrap [&>svg]:size-3 [&>svg]:shrink-0 gap-1 [&>svg]:pointer-events-none transition-colors',
  {
    variants: {
      variant: {
        default: 'border-transparent bg-primary text-primary-foreground',
        secondary: 'border-transparent bg-muted text-foreground/80',
        outline: 'border-border/90 bg-card text-foreground/80',
        muted: 'border-border/70 bg-muted/70 text-muted-foreground',
        info: 'border-border/80 bg-muted/70 text-foreground/85',
        success: 'border-emerald-200/80 bg-emerald-50/60 text-emerald-800',
        warning: 'border-amber-200/80 bg-amber-50/55 text-amber-900',
        destructive: 'border-red-200/90 bg-red-50/70 text-red-700',
        redline: 'border-red-200/90 bg-red-50/60 text-red-700 font-semibold',
      },
    },
    defaultVariants: {
      variant: 'secondary',
    },
  }
);

export type BadgeProps = React.ComponentProps<'span'> &
  VariantProps<typeof badgeVariants>;

export function Badge({ className, variant, children, ...props }: BadgeProps) {
  const childArray = React.Children.toArray(children);
  const isPlainText =
    childArray.length > 0 &&
    childArray.every((child) => typeof child === 'string' || typeof child === 'number');
  return (
    <span
      data-slot="badge"
      className={cn(badgeVariants({ variant }), className)}
      {...props}
    >
      {isPlainText ? <span className="min-w-0 truncate">{children}</span> : children}
    </span>
  );
}
