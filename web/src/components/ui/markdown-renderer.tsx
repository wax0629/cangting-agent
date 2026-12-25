import Markdown from 'react-markdown';
import remarkGfm from 'remark-gfm';

export interface MarkdownRendererProps {
  content: string;
}

export default function MarkdownRenderer({ content }: MarkdownRendererProps) {
  return <Markdown remarkPlugins={[remarkGfm]}>{content}</Markdown>;
}
