import * as React from 'react';
import {
  ChevronDown,
  Cpu,
  Loader2,
  Send,
  ShieldCheck,
  Sparkles,
  Square,
} from 'lucide-react';
import type { ModelInfo } from '../api/types';
import {
  Badge,
  Button,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  Textarea,
} from '../components/ui';
import { cn } from '../lib/utils';

export interface QuickPromptCapsule {
  id: string;
  label: string;
  prompt: string;
}

/** Authentic B2B sales follow-up quick prompts (no synthetic test shortcuts). */
export const QUICK_PROMPT_CAPSULES: readonly QuickPromptCapsule[] = [
  {
    id: 'sync-sources',
    label: '梳理最新资料并同步看板',
    prompt:
      '请梳理本项目最新补充的原始资料，对照现有记录更新项目卡变更建议、人物档案与推进看板，并说明本次关键变化。',
  },
  {
    id: 'triage-priorities',
    label: '盘点当前卡点与跟进优先级',
    prompt:
      '请结合当前项目进展与截止时间，盘点待核实卡点、下一步跟进优先级及需要重点防范的沟通风险。',
  },
  {
    id: 'audit-deliverables',
    label: '核查待发草稿是否触碰沟通红线',
    prompt:
      '请逐份核查当前项目 deliverables/ 下的待发交付草稿，确认是否符合公司产品手册、项目红线与接收人沟通边界，如发现问题请直接修订。',
  },
];

export interface ComposerProps {
  input: string;
  onInputChange: (value: string) => void;
  onSend: (prompt: string, options?: { clearInput?: boolean }) => Promise<void>;
  onAbort: () => Promise<void>;
  onSelectModel: (modelRef: string) => Promise<void>;
  models: ModelInfo[];
  modelsLoading: boolean;
  activeModelRef: string;
  isRunning: boolean;
  sending: boolean;
  aborting: boolean;
  switchingModel: boolean;
  disabled: boolean;
}

export function Composer({
  input,
  onInputChange,
  onSend,
  onAbort,
  onSelectModel,
  models,
  modelsLoading,
  activeModelRef,
  isRunning,
  sending,
  aborting,
  switchingModel,
  disabled,
}: ComposerProps) {
  const activeModelInfo = React.useMemo(
    () => models.find((m) => m.ref === activeModelRef) ?? null,
    [models, activeModelRef]
  );

  const modelButtonLabel = modelsLoading
    ? '加载模型…'
    : activeModelInfo?.display_name ??
      (activeModelRef || (models.length === 0 ? '暂无可选模型' : '选择模型'));

  const isBusyMutating = sending || switchingModel || isRunning;
  const canSendInput = Boolean(input.trim()) && !disabled && !isBusyMutating;
  const canUseCapsules = !disabled && !isBusyMutating && models.length > 0;
  const canSwitchModel =
    !disabled && !isBusyMutating && !modelsLoading && models.length > 0;

  return (
    <div className="shrink-0 border-t border-border/80 bg-white px-3 py-2.5 space-y-2">
      <div
        data-testid="copilot-quick-capsules"
        className="flex flex-wrap gap-1.5"
        aria-label="常用业务快捷指令"
      >
        {QUICK_PROMPT_CAPSULES.map((capsule) => (
          <button
            key={capsule.id}
            type="button"
            data-testid={`quick-capsule-${capsule.id}`}
            disabled={!canUseCapsules}
            onClick={() => void onSend(capsule.prompt, { clearInput: false })}
            className={cn(
              'inline-flex max-w-full items-center gap-1 rounded-full border border-border/90 bg-white px-2.5 py-1 text-[11px] font-medium text-foreground/80 transition-colors',
              canUseCapsules
                ? 'hover:border-foreground/30 hover:bg-accent hover:text-foreground cursor-pointer'
                : 'opacity-50 cursor-not-allowed'
            )}
          >
            <Sparkles className="size-2.5 shrink-0 text-muted-foreground" />
            <span className="truncate">{capsule.label}</span>
          </button>
        ))}
      </div>

      <div className="rounded-xl border border-border bg-white shadow-2xs focus-within:border-foreground/30">
        <Textarea
          value={input}
          onChange={(e) => onInputChange(e.target.value)}
          onKeyDown={(e) => {
            if (
              e.key === 'Enter' &&
              !e.shiftKey &&
              !e.nativeEvent.isComposing
            ) {
              e.preventDefault();
              if (canSendInput) {
                void onSend(input, { clearInput: true });
              }
            }
          }}
          rows={2}
          disabled={disabled}
          placeholder="输入业务问题、粘贴客户最新微信，或让助手起草话术…（Enter 发送，Shift+Enter 换行）"
          className="min-h-14 max-h-36 resize-none border-0 bg-transparent px-3 pt-2.5 text-xs shadow-none focus-visible:border-0 focus-visible:ring-0"
        />

        <div className="flex items-center justify-between gap-2 px-2 pb-2 pt-1">
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <button
              type="button"
              data-testid="model-switcher-trigger"
              aria-label="切换对话模型"
              disabled={!canSwitchModel}
              title={
                isRunning
                  ? '生成结束后可切换模型'
                  : sending
                    ? '指令发送中，暂不可切换模型'
                    : switchingModel
                      ? '正在切换模型…'
                      : models.length === 0
                        ? '当前无可选模型列表'
                        : `当前模型：${activeModelRef || modelButtonLabel}`
              }
              className={cn(
                'inline-flex h-7 max-w-48 items-center gap-1.5 rounded-full border border-border bg-surface px-2.5 text-[11px] font-medium text-foreground shadow-2xs transition-colors',
                canSwitchModel
                  ? 'hover:bg-accent cursor-pointer'
                  : 'opacity-60 cursor-not-allowed'
              )}
            >
              {switchingModel ? (
                <Loader2 className="size-3 shrink-0 animate-spin text-brand" />
              ) : (
                <Cpu className="size-3 shrink-0 text-muted-foreground" />
              )}
              <span className="truncate">{modelButtonLabel}</span>
              <ChevronDown className="size-3 shrink-0 text-muted-foreground" />
            </button>
          </DropdownMenuTrigger>

          <DropdownMenuContent align="start" side="top" className="w-64">
            <DropdownMenuLabel>当前项目会话模型</DropdownMenuLabel>
            <DropdownMenuSeparator />
            <DropdownMenuRadioGroup
              value={activeModelRef}
              onValueChange={(nextRef) => {
                if (canSwitchModel && nextRef && nextRef !== activeModelRef) {
                  void onSelectModel(nextRef);
                }
              }}
            >
              {models.map((m) => (
                <DropdownMenuRadioItem
                  key={m.ref}
                  value={m.ref}
                  data-testid={`model-option-${m.ref}`}
                  className="items-start py-2"
                >
                  <div className="min-w-0 flex-1 space-y-0.5">
                    <div className="flex items-center gap-1.5">
                      <span className="truncate font-medium text-foreground">
                        {m.display_name}
                      </span>
                      {m.is_default && (
                        <Badge variant="info" className="px-1 py-0 text-[9.5px]">
                          默认
                        </Badge>
                      )}
                      {m.is_firewall && (
                        <Badge variant="muted" className="px-1 py-0 text-[9.5px]">
                          <ShieldCheck className="size-2.5" />
                          防火墙
                        </Badge>
                      )}
                    </div>
                    <div className="truncate font-mono text-[10px] text-muted-foreground">
                      {m.ref}
                    </div>
                  </div>
                </DropdownMenuRadioItem>
              ))}
            </DropdownMenuRadioGroup>
          </DropdownMenuContent>
        </DropdownMenu>

        {isRunning ? (
          <Button
            variant="destructive"
            size="xs"
            data-testid="copilot-abort-button"
            disabled={aborting}
            onClick={() => void onAbort()}
          >
            {aborting ? (
              <Loader2 className="size-3 animate-spin" />
            ) : (
              <Square className="size-3 fill-current" />
            )}
            <span>{aborting ? '停止中' : '停止'}</span>
          </Button>
        ) : (
          <Button
            variant="brand"
            size="xs"
            data-testid="copilot-send-button"
            disabled={!canSendInput}
            onClick={() => void onSend(input, { clearInput: true })}
          >
            {sending ? (
              <Loader2 className="size-3 animate-spin" />
            ) : (
              <Send className="size-3" />
            )}
            <span>发送</span>
          </Button>
        )}
        </div>
      </div>
    </div>
  );
}
