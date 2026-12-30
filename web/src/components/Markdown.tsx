import ReactMarkdown from "react-markdown";
import rehypeSanitize from "rehype-sanitize";
import remarkGfm from "remark-gfm";
import { cx } from "./ui";

/**
 * Agent-supplied markdown. Raw HTML in the source is not rendered at all, and the
 * resulting tree is passed through rehype-sanitize as a second line of defence.
 */
export function Markdown({
  children,
  className,
  inert,
}: {
  children: string;
  className?: string;
  /**
   * Nothing in it is fetched or followed: a picture and a link stand there as their words and
   * their address. For text that may come from who the text is about, such as the details of a
   * security finding: a picture loads by itself and tells its server who opened it.
   */
  inert?: boolean;
}) {
  const address = "font-mono text-[0.92em] break-all text-muted";
  return (
    <div className={cx("md", className)}>
      <ReactMarkdown
        remarkPlugins={[remarkGfm]}
        rehypePlugins={[rehypeSanitize]}
        components={
          inert
            ? {
                a: ({ node: _node, href, children: words }) => (
                  <span>
                    {words}
                    {href && String(words) !== href && <span className={address}> ({href})</span>}
                  </span>
                ),
                img: ({ node: _node, alt, src }) => (
                  <span>
                    {alt}
                    {typeof src === "string" && src && <span className={address}> ({src})</span>}
                  </span>
                ),
              }
            : {
                a: ({ node: _node, ...props }) => <a {...props} target="_blank" rel="noreferrer noopener" />,
              }
        }
      >
        {children}
      </ReactMarkdown>
    </div>
  );
}
