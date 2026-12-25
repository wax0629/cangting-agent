import * as React from 'react';
import { Bot, Loader2, Send, Square, Wifi, WifiOff } from 'lucide-react';
import { Badge, Button, Textarea } from '../components/ui';
import { formatErrorMessage, useWorkbench } from '../store/WorkbenchContext';

/**
 * Right-column AI Copilot slot.
 * M5-3 replaces/expands this module exclusively inside `web/src/copilot/**`.
 * Shell integration test contract: keep `data-testid="copilot-stream-draft"` on live streaming assistant draft containers.
 */
export function CopilotPanel() {
  const {
    projectDetail,
    models,
    defaultModel,
    sseStatus,
    streamingDrafts,
    mergedSessionActions,
    submitPrompt,
    abortRun,
    pushToast,
  } = useWorkbench();

  const [input, setInput] = React.useState('');
  const [sending, setSending] = React.useState(false);

  const session = projectDetail?.session ?? null;
  const isRunning = session?.status === 'running';
  const activeModel = session?.active_model || defaultModel || '未配置模型';
  const activeModelInfo = models.find((m) => m.ref === activeModel);

  const handleSend = async () => {
    const trimmed = input.trim();
    if (!trimmed || sending) return;
    setSending(true);
    try {
      await submitPrompt(trimmed);
      setInput('');
    } catch (err) {
      pushToast({
        tone: 'error',
        title: '发送指令失败',
        description: formatErrorMessage(err),
      });
    } finally {
      setSending(false);
    }
  };

  return (
    <div data-testid="copilot-panel" className="flex h-full flex-col bg-surface">
      <header className="flex h-12 shrink-0 items-center justify-between border-b border-border px-3.5">
        <div className="flex items-center gap-2 min-w-0">
          <div className="flex size-6 items-center justify-center rounded-md bg-brand-soft text-brand">
            <Bot className="size-3.5" />
          </div>
          <span className="truncate text-xs font-semibold text-foreground">
            AI 销售助手
          </span>
          {isRunning && (
            <Badge variant="info" className="gap-1">
              <Loader2 className="size-2.5 animate-spin" />
              运行中
            </Badge>
          )}
        </div>

        <span
          title={`实时事件流状态：${sseStatus}`}
          className="inline-flex items-center gap-1 text-[11px] text-muted-foreground"
        >
          {sseStatus === 'open' ? (
            <Wifi className="size-3 text-emerald-600" />
          ) : (
            <WifiOff className="size-3 text-amber-500" />
          )}
          <span>{sseStatus === 'open' ? '实时同步' : '连接中'}</span>
        </span>
      </header>

      <div className="flex-1 overflow-auto p-3.5 space-y-3 workbench-scroll">
        {session && session.messages.length > 0 ? (
          session.messages
            .filter((msg) => msg.role !== 'tool_result')
            .map((msg) => {
              const text = msg.content
                .filter((b) => b.type === 'text' && b.text)
                .map((b) => b.text)
                .join('\n');
              if (!text) return null;
              return (
                <div
                  key={msg.id}
                  className={
                    msg.role === 'user'
                      ? 'ml-6 rounded-lg bg-brand-soft px-3 py-2 text-xs text-slate-900'
                      : 'mr-2 rounded-lg border border-border bg-muted/40 px-3 py-2 text-xs text-foreground whitespace-pre-wrap'
                  }
                >
                  {text}
                </div>
              );
            })
        ) : (
          <div className="rounded-lg border border-dashed border-border bg-muted/30 p-4 text-xs text-muted-foreground space-y-1.5">
            <div className="font-medium text-foreground">项目常驻 AI 助手已就绪</div>
            <p className="leading-relaxed">
              可直接粘贴最新客户微信、询问跟进优先级，或让助手起草并过审待发话术。
            </p>
          </div>
        )}

        {streamingDrafts.map((draft) => {
          const text = draft.content
            .filter((b) => b.type === 'text' && b.text)
            .map((b) => b.text)
            .join('');
          if (!text) return null;
          return (
            <div
              key={`${draft.run_id}-${draft.step_no}`}
              data-testid="copilot-stream-draft"
              className="mr-2 rounded-lg border border-blue-200 bg-blue-50/40 px-3 py-2 text-xs text-foreground whitespace-pre-wrap"
            >
              {text}
            </div>
          );
        })}

        {mergedSessionActions.length > 0 && (
          <div className="text-[11px] text-muted-foreground">
            本会话累计工具调用：{mergedSessionActions.length} 次
          </div>
        )}
      </div>

      <div className="shrink-0 border-t border-border p-3 space-y-2 bg-muted/20">
        <Textarea
          value={input}
          onChange={(e) => setInput(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.shiftKey) {
              e.preventDefault();
              void handleSend();
            }
          }}
          rows={2}
          placeholder="输入业务问题或粘贴客户最新微信…"
          className="min-h-14 resize-none bg-surface"
        />
        <div className="flex items-center justify-between gap-2">
          <Badge variant="outline" className="max-w-44 truncate text-[11px]">
            {activeModelInfo?.display_name ?? activeModel}
          </Badge>
          {isRunning ? (
            <Button
              variant="destructive"
              size="xs"
              onClick={() => void abortRun()}
            >
              <Square className="size-3" />
              停止
            </Button>
          ) : (
            <Button
              variant="brand"
              size="xs"
              disabled={!input.trim() || sending || !projectDetail}
              onClick={() => void handleSend()}
            >
              <Send className="size-3" />
              发送
            </Button>
          )}
        </div>
      </div>
    </div>
  );
}
