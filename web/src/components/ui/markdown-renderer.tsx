import * as React from 'react';
import Markdown from 'react-markdown';
import remarkGfm from 'remark-gfm';

const InPreContext = React.createContext(false);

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

function MarkdownCode({
  children,
  className,
  renderInlineCode,
  ...props
}: React.HTMLAttributes<HTMLElement> & {
  renderInlineCode?: (text: string) => React.ReactNode | null;
}) {
  const inPre = React.useContext(InPreContext);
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

export default function MarkdownRenderer({
  content,
  renderText,
  renderInlineCode,
}: MarkdownRendererProps) {
  const components = React.useMemo(() => {
    const wrapText = <T extends React.HTMLAttributes<HTMLElement>>(
      Tag: 'p' | 'li' | 'td' | 'th' | 'strong' | 'em' | 'del' | 'blockquote' | 'h1' | 'h2' | 'h3' | 'h4' | 'h5' | 'h6'
    ) => {
      return ({ children, ...props }: T & { children?: React.ReactNode }) => (
        <Tag {...props}>{transformNodeChildren(children, renderText)}</Tag>
      );
    };

    return {
      table: ({ children, ...props }: React.TableHTMLAttributes<HTMLTableElement>) => (
        <div className="prose-table-wrap workbench-scroll">
          <table {...props}>{children}</table>
        </div>
      ),
      pre: ({ children, ...props }: React.HTMLAttributes<HTMLPreElement>) => (
        <InPreContext.Provider value={true}>
          <pre {...props}>{children}</pre>
        </InPreContext.Provider>
      ),
      code: ({
        children,
        className,
        ...props
      }: React.HTMLAttributes<HTMLElement>) => (
        <MarkdownCode
          className={className}
          renderInlineCode={renderInlineCode}
          {...props}
        >
          {children}
        </MarkdownCode>
      ),
      ...(renderText
        ? {
            p: wrapText('p'),
            li: wrapText('li'),
            td: wrapText('td'),
            th: wrapText('th'),
            strong: wrapText('strong'),
            em: wrapText('em'),
            del: wrapText('del'),
            blockquote: wrapText('blockquote'),
            h1: wrapText('h1'),
            h2: wrapText('h2'),
            h3: wrapText('h3'),
            h4: wrapText('h4'),
            h5: wrapText('h5'),
            h6: wrapText('h6'),
          }
        : {}),
    };
  }, [renderText, renderInlineCode]);

  return (
    <Markdown remarkPlugins={[remarkGfm]} components={components}>
      {content}
    </Markdown>
  );
}
