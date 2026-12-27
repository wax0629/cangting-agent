import * as React from 'react';
import Markdown, { type Components } from 'react-markdown';
import remarkGfm from 'remark-gfm';

const InPreContext = React.createContext(false);

interface MarkdownHooks {
  renderText?: (text: string) => React.ReactNode;
  renderInlineCode?: (text: string) => React.ReactNode | null;
}

const MarkdownHooksContext = React.createContext<MarkdownHooks>({});

export interface MarkdownRendererProps {
  content: string;
  renderText?: (text: string) => React.ReactNode;
  renderInlineCode?: (text: string) => React.ReactNode | null;
}

function transformNodeChildren(
  children: React.ReactNode,
  renderText?: (text: string) => React.ReactNode
): React.ReactNode {
  if (!renderText) return children;
  return React.Children.map(children, (child) => {
    if (typeof child === 'string') {
      return renderText(child);
    }
    return child;
  });
}

function makeTextWrapper<Tag extends keyof React.JSX.IntrinsicElements>(tag: Tag) {
  return function MarkdownTextElement({
    children,
    ...props
  }: React.HTMLAttributes<HTMLElement> & { children?: React.ReactNode }) {
    const { renderText } = React.useContext(MarkdownHooksContext);
    return React.createElement(tag, props, transformNodeChildren(children, renderText));
  };
}

function MarkdownTable({
  children,
  ...props
}: React.TableHTMLAttributes<HTMLTableElement>) {
  return (
    <div className="prose-table-wrap workbench-scroll">
      <table {...props}>{children}</table>
    </div>
  );
}

function MarkdownPre({
  children,
  ...props
}: React.HTMLAttributes<HTMLPreElement>) {
  return (
    <InPreContext.Provider value={true}>
      <pre {...props}>{children}</pre>
    </InPreContext.Provider>
  );
}

function MarkdownCode({
  children,
  className,
  ...props
}: React.HTMLAttributes<HTMLElement>) {
  const inPre = React.useContext(InPreContext);
  const { renderInlineCode } = React.useContext(MarkdownHooksContext);
  if (!inPre && renderInlineCode) {
    const raw =
      typeof children === 'string'
        ? children
        : Array.isArray(children) && children.every((c) => typeof c === 'string')
          ? children.join('')
          : null;
    if (raw) {
      const rendered = renderInlineCode(raw);
      if (rendered) {
        return <>{rendered}</>;
      }
    }
  }
  return (
    <code className={className} {...props}>
      {children}
    </code>
  );
}

// Keep component constructors module-static so react-markdown never unmounts/remounts
// DOM subtrees across message renders or workspace silent refreshes.
const MARKDOWN_COMPONENTS: Components = {
  table: MarkdownTable,
  pre: MarkdownPre,
  code: MarkdownCode,
  p: makeTextWrapper('p'),
  li: makeTextWrapper('li'),
  td: makeTextWrapper('td'),
  th: makeTextWrapper('th'),
  strong: makeTextWrapper('strong'),
  em: makeTextWrapper('em'),
  del: makeTextWrapper('del'),
  blockquote: makeTextWrapper('blockquote'),
  h1: makeTextWrapper('h1'),
  h2: makeTextWrapper('h2'),
  h3: makeTextWrapper('h3'),
  h4: makeTextWrapper('h4'),
  h5: makeTextWrapper('h5'),
  h6: makeTextWrapper('h6'),
};

const REMARK_PLUGINS = [remarkGfm];

const MarkdownRenderer = React.memo(function MarkdownRenderer({
  content,
  renderText,
  renderInlineCode,
}: MarkdownRendererProps) {
  const hooks = React.useMemo<MarkdownHooks>(
    () => ({ renderText, renderInlineCode }),
    [renderText, renderInlineCode]
  );

  return (
    <MarkdownHooksContext.Provider value={hooks}>
      <Markdown remarkPlugins={REMARK_PLUGINS} components={MARKDOWN_COMPONENTS}>
        {content}
      </Markdown>
    </MarkdownHooksContext.Provider>
  );
});

export default MarkdownRenderer;
