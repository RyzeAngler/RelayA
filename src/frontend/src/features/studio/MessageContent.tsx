import { memo } from "react";
import Markdown from "react-markdown";
import remarkGfm from "remark-gfm";

const markdownPlugins = [remarkGfm];

export const MessageContent = memo(function MessageContent({
  content,
}: {
  content: string;
}) {
  return (
    <div className="message-content">
      <Markdown
        remarkPlugins={markdownPlugins}
        components={{
          table: ({ children }) => (
            <div className="markdown-table-scroll">
              <table>{children}</table>
            </div>
          ),
          img: ({ alt }) => <span>{alt || "图片"}</span>,
          a: ({ href, children }) =>
            /^https?:\/\//i.test(href ?? "") ? (
              <a href={href} title={href} target="_blank" rel="noreferrer">
                {children}
              </a>
            ) : (
              <span>{children}</span>
            ),
        }}
      >
        {content}
      </Markdown>
    </div>
  );
});
