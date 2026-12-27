// Status ring SVG geometry adapted from Circle (MIT, ln-dev7/circle).
import { Shield, ShieldAlert, ShieldCheck, ShieldQuestion } from 'lucide-react';
import type { BoardColumn, FirewallAuditRecord, ProjectStatus } from '../../api/types';
import { cn } from '../../lib/utils';

const DASHED_RING_PATH =
  'M13.9408 7.91426L11.9576 7.65557C11.9855 7.4419 12 7.22314 12 7C12 6.77686 11.9855 6.5581 11.9576 6.34443L13.9408 6.08573C13.9799 6.38496 14 6.69013 14 7C14 7.30987 13.9799 7.61504 13.9408 7.91426ZM13.4688 4.32049C13.2328 3.7514 12.9239 3.22019 12.5538 2.73851L10.968 3.95716C11.2328 4.30185 11.4533 4.68119 11.6214 5.08659L13.4688 4.32049ZM11.2615 1.4462L10.0428 3.03204C9.69815 2.76716 9.31881 2.54673 8.91341 2.37862L9.67951 0.531163C10.2486 0.767153 10.7798 1.07605 11.2615 1.4462ZM7.91426 0.0591659L7.65557 2.04237C7.4419 2.01449 7.22314 2 7 2C6.77686 2 6.5581 2.01449 6.34443 2.04237L6.08574 0.059166C6.38496 0.0201343 6.69013 0 7 0C7.30987 0 7.61504 0.0201343 7.91426 0.0591659ZM4.32049 0.531164L5.08659 2.37862C4.68119 2.54673 4.30185 2.76716 3.95716 3.03204L2.73851 1.4462C3.22019 1.07605 3.7514 0.767153 4.32049 0.531164ZM1.4462 2.73851L3.03204 3.95716C2.76716 4.30185 2.54673 4.68119 2.37862 5.08659L0.531164 4.32049C0.767153 3.7514 1.07605 3.22019 1.4462 2.73851ZM0.0591659 6.08574C0.0201343 6.38496 0 6.69013 0 7C0 7.30987 0.0201343 7.61504 0.059166 7.91426L2.04237 7.65557C2.01449 7.4419 2 7.22314 2 7C2 6.77686 2.01449 6.5581 2.04237 6.34443L0.0591659 6.08574ZM0.531164 9.67951L2.37862 8.91341C2.54673 9.31881 2.76716 9.69815 3.03204 10.0428L1.4462 11.2615C1.07605 10.7798 0.767153 10.2486 0.531164 9.67951ZM2.73851 12.5538L3.95716 10.968C4.30185 11.2328 4.68119 11.4533 5.08659 11.6214L4.32049 13.4688C3.7514 13.2328 3.22019 12.9239 2.73851 12.5538ZM6.08574 13.9408L6.34443 11.9576C6.5581 11.9855 6.77686 12 7 12C7.22314 12 7.4419 11.9855 7.65557 11.9576L7.91427 13.9408C7.61504 13.9799 7.30987 14 7 14C6.69013 14 6.38496 13.9799 6.08574 13.9408ZM9.67951 13.4688L8.91341 11.6214C9.31881 11.4533 9.69815 11.2328 10.0428 10.968L11.2615 12.5538C10.7798 12.9239 10.2486 13.2328 9.67951 13.4688ZM12.5538 11.2615L10.968 10.0428C11.2328 9.69815 11.4533 9.31881 11.6214 8.91341L13.4688 9.67951C13.2328 10.2486 12.924 10.7798 12.5538 11.2615Z';

/** Linear/Circle-style SVG ring indicator for the three Kanban board columns. */
export function StatusIcon({
  column,
  size = 14,
  className,
}: {
  column: BoardColumn;
  size?: number;
  className?: string;
}) {
  if (column === 'blocked') {
    return (
      <svg
        width={size}
        height={size}
        viewBox="0 0 14 14"
        fill="#d97706"
        aria-label="待核实卡点"
        className={cn('shrink-0', className)}
      >
        <path d={DASHED_RING_PATH} stroke="none" />
        <circle cx="7" cy="7" r="2.1" fill="#dc2626" />
      </svg>
    );
  }

  if (column === 'todo') {
    return (
      <svg
        width={size}
        height={size}
        viewBox="0 0 14 14"
        fill="none"
        aria-label="待推进"
        className={cn('shrink-0', className)}
      >
        <rect x="1" y="1" width="12" height="12" rx="6" stroke="#2563eb" strokeWidth="1.5" />
        <path
          fill="#2563eb"
          d="M 3.5,3.5 L3.5,0 A3.5,3.5 0 0,1 3.5,7 z"
          transform="translate(3.5,3.5)"
        />
      </svg>
    );
  }

  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 14 14"
      fill="none"
      aria-label="已解决"
      className={cn('shrink-0', className)}
    >
      <circle cx="7" cy="7" r="6.25" fill="#059669" />
      <path
        d="M4.3 7.15L6.1 8.95L9.8 5.25"
        stroke="#ffffff"
        strokeWidth="1.6"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}

/** Compact status dot for project lifecycle states (`active`, `on_hold`, `closed`). */
export function ProjectStatusDot({
  status,
  className,
}: {
  status: ProjectStatus;
  className?: string;
}) {
  const color =
    status === 'active'
      ? 'bg-emerald-500'
      : status === 'on_hold'
        ? 'bg-amber-500'
        : 'bg-slate-400';
  return (
    <span
      aria-hidden="true"
      className={cn('inline-block size-2 shrink-0 rounded-full', color, className)}
    />
  );
}

export type FirewallBadgeState = 'pass' | 'stale' | 'block' | 'unreviewed';

export function getFirewallBadgeState(
  audit?: FirewallAuditRecord | null
): FirewallBadgeState {
  if (!audit) return 'unreviewed';
  if (audit.stale) return 'stale';
  return audit.passed ? 'pass' : 'block';
}

/** Outbound firewall audit shield badge (`pass` green / `stale` amber / `block` red / `unreviewed` muted). */
export function FirewallShieldBadge({
  audit,
  state,
  compact = false,
  className,
}: {
  audit?: FirewallAuditRecord | null;
  state?: FirewallBadgeState;
  compact?: boolean;
  className?: string;
}) {
  const resolved = state ?? getFirewallBadgeState(audit);

  if (resolved === 'pass') {
    return (
      <span
        data-firewall-state="pass"
        className={cn(
          'inline-flex shrink-0 items-center gap-1 rounded-md border border-emerald-200/80 bg-emerald-50/55 px-1.5 py-0.5 text-[11px] font-medium text-emerald-700',
          className
        )}
      >
        <ShieldCheck className="size-3 shrink-0" />
        {!compact && <span>已过审</span>}
      </span>
    );
  }

  if (resolved === 'stale') {
    return (
      <span
        data-firewall-state="stale"
        title={audit?.stale_reason ?? '正文或适用规则已变更，需重新审校'}
        className={cn(
          'inline-flex shrink-0 items-center gap-1 rounded-md border border-amber-200/90 bg-amber-50/80 px-1.5 py-0.5 text-[11px] font-medium text-amber-800',
          className
        )}
      >
        <ShieldAlert className="size-3 shrink-0" />
        {!compact && <span>规则变更 · 待重审</span>}
      </span>
    );
  }

  if (resolved === 'block') {
    return (
      <span
        data-firewall-state="block"
        className={cn(
          'inline-flex shrink-0 items-center gap-1 rounded-md border border-red-200/90 bg-red-50/70 px-1.5 py-0.5 text-[11px] font-medium text-red-700',
          className
        )}
      >
        <ShieldAlert className="size-3 shrink-0" />
        {!compact && <span>防火墙拦截</span>}
      </span>
    );
  }

  return (
    <span
      data-firewall-state="unreviewed"
      className={cn(
        'inline-flex shrink-0 items-center gap-1 rounded-md border border-border/80 bg-muted/70 px-1.5 py-0.5 text-[11px] font-medium text-muted-foreground',
        className
      )}
    >
      {compact ? (
        <Shield className="size-3 shrink-0" />
      ) : (
        <>
          <ShieldQuestion className="size-3 shrink-0" />
          <span>待审校</span>
        </>
      )}
    </span>
  );
}
