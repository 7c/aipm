import ReactMarkdown, { type Components } from "react-markdown";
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
  noPictures,
}: {
  children: string;
  className?: string;
  /**
   * Nothing in it is fetched or followed: a picture and a link stand there as their words and
   * their address. For text that may come from who the text is about, such as the details of a
   * security finding: a picture loads by itself and tells its server who opened it.
   */
  inert?: boolean;
  /**
   * Links work, and no picture is fetched: it stands there as its words and its address. For a
   * long text of an agent that is read as a page, such as the body of a feedback: its links are
   * what the human follows, and a picture from elsewhere would load by opening the row.
   */
  noPictures?: boolean;
}) {
  const address = "font-mono text-[0.92em] break-all text-muted";
  const picture: Components["img"] = ({ node: _node, alt, src }) => (
    <span>
      {alt}
      {typeof src === "string" && src && <span className={address}> ({src})</span>}
    </span>
  );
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
                img: picture,
              }
            : {
                a: ({ node: _node, ...props }) => <a {...props} target="_blank" rel="noreferrer noopener" />,
                ...(noPictures ? { img: picture } : {}),
              }
        }
      >
        {children}
      </ReactMarkdown>
    </div>
  );
}
