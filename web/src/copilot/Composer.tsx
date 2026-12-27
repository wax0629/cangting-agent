import * as React from 'react';
import { Loader2, Send, Sparkles, Square } from 'lucide-react';
import type { ModelInfo } from '../api/types';
import { Button, Textarea } from '../components/ui';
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
      '请按增量最小改动原则梳理本项目最新补充或更新的原始资料：对照当前简报仅读取变动资料及受影响的文件，用 edit 局部同步必要的项目卡变更、人物档案与推进看板（若涉及守则、人物边界或项目记忆更新，先确认台账落盘成功再更新相关交付草稿），并简要说明本次关键变化。',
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
  textareaRef?: React.RefObject<HTMLTextAreaElement | null>;
  onInputChange: (value: string) => void;
  onSend: (prompt: string, options?: { clearInput?: boolean }) => Promise<void>;
  onAbort: () => Promise<void>;
  models: ModelInfo[];
  modelsLoading: boolean;
  isModelUnavailable: boolean;
  hasModelLoadError: boolean;
  isRunning: boolean;
  sending: boolean;
  aborting: boolean;
  disabled: boolean;
}

export function Composer({
  input,
  textareaRef,
  onInputChange,
  onSend,
  onAbort,
  models,
  modelsLoading,
  isModelUnavailable,
  hasModelLoadError,
  isRunning,
  sending,
  aborting,
  disabled,
}: ComposerProps) {
  const isBusyMutating = sending || isRunning;
  const canSendInput = Boolean(input.trim()) && !disabled && !isBusyMutating;
  const canUseCapsules =
    !disabled &&
    !isBusyMutating &&
    !modelsLoading &&
    !isModelUnavailable &&
    (models.length > 0 || hasModelLoadError);
  const footerHint = modelsLoading
    ? '正在加载模型状态…'
    : isModelUnavailable
      ? '服务暂未配置模型凭证'
      : 'Enter 发送 · Shift+Enter 换行';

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
          ref={textareaRef}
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
          placeholder="输入业务问题、粘贴客户最新微信，或让助手起草话术…"
          className="min-h-14 max-h-36 resize-none border-0 bg-transparent px-3 pt-2.5 text-xs shadow-none focus-visible:border-0 focus-visible:ring-0"
        />

        <div className="flex items-center justify-between gap-2 px-3 pb-2 pt-1">
          <span className="truncate text-[11px] text-muted-foreground select-none">
            {footerHint}
          </span>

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
