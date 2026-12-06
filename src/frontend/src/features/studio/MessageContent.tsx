import {
  Children,
  cloneElement,
  isValidElement,
  memo,
  type ReactNode,
} from "react";
import Markdown from "react-markdown";
import remarkGfm from "remark-gfm";

const markdownPlugins = [remarkGfm];

export const MessageContent = memo(function MessageContent({
  content,
  openFile,
  filePaths = [],
}: {
  content: string;
  openFile?: (path: string) => void;
  filePaths?: string[];
}) {
  const fileLink = (path: string | undefined, label: ReactNode) =>
    path && openFile && filePaths.includes(path) ? (
      <button
        type="button"
        className="message-file-link"
        title={path}
        onClick={() => openFile(path)}
      >
        {label}
      </button>
    ) : null;
  function inlineFiles(children: ReactNode) {
    if (!filePaths.length) return children;
    return Children.map(children, (child) => {
      if (typeof child === "string") return fileLink(child, child) ?? child;
      if (
        isValidElement<{ children?: ReactNode }>(child) &&
        child.type === "code" &&
        typeof child.props.children === "string"
      ) {
        const link = fileLink(child.props.children, child.props.children);
        if (link) return cloneElement(child, {}, link);
      }
      return child;
    });
  }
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
          p: ({ children }) => <p>{inlineFiles(children)}</p>,
          a: ({ href, children }) => {
            // Markdown percent-encodes spaces and non-ASCII characters in destinations.
            let path: string | undefined;
            try {
              if (href) path = decodeURIComponent(href);
            } catch {
              path = undefined;
            }
            return (
              fileLink(path, children) ??
              (/^https?:\/\//i.test(href ?? "") ? (
                <a href={href} title={href} target="_blank" rel="noreferrer">
                  {children}
                </a>
              ) : (
                <span>{children}</span>
              ))
            );
          },
        }}
      >
        {content}
      </Markdown>
    </div>
  );
});
