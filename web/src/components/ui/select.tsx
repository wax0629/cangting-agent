import * as React from 'react';
import { ChevronDown } from 'lucide-react';
import { cn } from '../../lib/utils';

export interface SelectProps extends Omit<React.ComponentProps<'select'>, 'size'> {
  size?: 'default' | 'xs';
  containerClassName?: string;
}

/** Styled native `<select>` with symmetric inset chevron and Input-aligned height. */
export function Select({
  className,
  containerClassName,
  size = 'default',
  children,
  ...props
}: SelectProps) {
  return (
    <div className={cn('relative inline-flex w-full items-center', containerClassName)}>
      <select
        data-slot="select"
        className={cn(
          'flex w-full appearance-none rounded-md border border-input bg-surface text-foreground shadow-2xs transition-colors focus-visible:border-ring focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/30 disabled:cursor-not-allowed disabled:opacity-50',
          size === 'xs'
            ? 'h-7 pl-2 pr-7 py-0.5 text-[11px]'
            : 'h-8 pl-2.5 pr-8 py-1 text-xs',
          className
        )}
        {...props}
      >
        {children}
      </select>
      <ChevronDown
        aria-hidden="true"
        className={cn(
          'pointer-events-none absolute text-muted-foreground',
          size === 'xs' ? 'right-2 size-3' : 'right-2.5 size-3.5'
        )}
      />
    </div>
  );
}
