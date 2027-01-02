import { Component, type ReactNode } from "react";
import ReactMarkdown, { type Components } from "react-markdown";
import rehypeSanitize from "rehype-sanitize";
import remarkGfm from "remark-gfm";
import { cx } from "./ui";

/**
 * Where the human may be led by an address in the text of an agent, written out whole, or null:
 * it is on the web, it has no login in it, and it leads away from this board. A link into the
 * board is followed as the human: the text of one project's agent would reach what the human
 * alone may reach. What does not pass stands there as its words and its address.
 *
 * The address is read twice: alone, and as the browser reads it, from the page it is on. Only
 * where both come to the same it is whole: "https:/api/v1/me" is a host named api to the first
 * reading and a path of the board to the second.
 */
export function leadsTo(
  href: string | undefined,
  here: string = document.baseURI,
): string | null {
  if (!href) return null;
  let to: URL;
  let board: URL;
  try {
    to = new URL(href);
    board = new URL(here);
    if (new URL(href, board).href !== to.href) return null;
  } catch {
    return null;
  }
  if (to.protocol !== "http:" && to.protocol !== "https:") return null;
  if (to.username !== "" || to.password !== "") return null;
  if (to.origin === board.origin) return null;
  // A board on this machine has more names than one: localhost, 127.0.0.1, [::1].
  if (
    onThisMachine(to.hostname) &&
    onThisMachine(board.hostname) &&
    portOf(to) === portOf(board)
  )
    return null;
  return to.href;
}

/** Whether the human may follow an address in the text of an agent: see leadsTo. */
export function followable(href: string | undefined, here?: string): boolean {
  return leadsTo(href, here) !== null;
}

const portOf = (u: URL) => u.port || (u.protocol === "https:" ? "443" : "80");

/** A name or number of the machine that the browser runs on, as URL writes a host. */
function onThisMachine(host: string): boolean {
  const h = host.toLowerCase().replace(/\.$/, "");
  return (
    h === "localhost" ||
    h.endsWith(".localhost") ||
    /^127\.\d+\.\d+\.\d+$/.test(h) ||
    h === "0.0.0.0" ||
    h === "[::1]" ||
    h === "[::]" ||
    h.startsWith("[::ffff:7f")
  );
}

const MARK = /^([ \t]*)(?:>|[-*+](?=[ \t]|$)|\d{1,9}[.)](?=[ \t]|$))/;

/** How wide white space is at most: a tab reaches to the next stop, up to four signs on. */
const widthOf = (space: string) => {
  let wide = 0;
  for (const c of space) wide += c === "\t" ? 4 : 1;
  return wide;
};

/**
 * How deep the deepest line of a text is nested in quotes and lists at most. A level is opened
 * by a mark on the line ("> > - x" is three deep), or by a mark on a line before it, and then
 * the line is indented below that one by two signs or more. So a line that begins with a mark
 * is as deep as its marks and half the white space before and between them. Never less than it
 * is; a little more where marks stand close.
 */
export function nestingOf(text: string): number {
  let deepest = 0;
  for (const line of text.split("\n")) {
    let rest = line;
    let marks = 0;
    let space = 0;
    for (let m = MARK.exec(rest); m; m = MARK.exec(rest)) {
      marks++;
      space += widthOf(m[1]!);
      rest = rest.slice(m[0].length);
    }
    const deep = marks === 0 ? 0 : marks + Math.floor(space / 2);
    if (deep > deepest) deepest = deep;
  }
  return deepest;
}

// A fence begins code only at the beginning of a line here: indented, it may stand within a
// point of a list, and ends with that point. Its end may be indented by up to three.
const FENCE = /^(`{3,}|~{3,})(.*)$/;
const FENCE_END = /^ {0,3}(`{3,}|~{3,})[ \t]*$/;
/** A block that is left as it is begins so, and a fence within it is none. */
const LEFT_AS_IT_IS = /^ {0,3}</;
/**
 * A line that begins a list anew wherever it stands: a bullet or the number 1, indented by less
 * than four, with words behind it. Such a line ends the paragraph before it. Another number
 * does not, nor does a line indented further: both go on with the paragraph.
 */
const BEGINS_ANEW = /^ {0,3}(?:[-*+]|1[.)])[ \t]+\S/;
const wordSign = (c: string | undefined) =>
  c !== undefined && /[A-Za-z0-9]/.test(c);

/**
 * The most signs of emphasis that stand together in a text: *, ~ and _, the last only where it
 * is not within a word. Emphasis within emphasis cannot be deeper than half of them. Together
 * means: with no empty line between them and no line that begins a list anew, for emphasis
 * ends where a paragraph does. Signs are counted one by one: a run of two thousand stars opens
 * a thousand levels.
 *
 * It is never less than what is drawn, and more for what is drawn as code within a line or a
 * list: only code between fences at the beginning of a line is left out, so that a page of code
 * stays a page of code, and that no longer after a line that begins a block left as it is.
 * A mark that begins a list is none.
 */
export function emphasisOf(text: string): number {
  return emphasisIn(text).most;
}

/**
 * What the emphasis of a text weighs: the squares of the signs that stand together, added up.
 * Drawing emphasis costs more than its depth, so many paragraphs that are each nearly too deep
 * cost as much as one that is.
 */
export function emphasisWeightOf(text: string): number {
  return emphasisIn(text).weight;
}

function emphasisIn(text: string): { most: number; weight: number } {
  let most = 0;
  let weight = 0;
  let here = 0;
  const ends = () => {
    weight += here * here;
    here = 0;
  };
  let fence: string | null = null;
  let fences = true;
  for (const line of text.split("\n")) {
    if (fence !== null) {
      const end = FENCE_END.exec(line);
      if (end && end[1]![0] === fence[0] && end[1]!.length >= fence.length)
        fence = null;
      continue;
    }
    const f = fences ? FENCE.exec(line) : null;
    if (f && !(f[1]![0] === "`" && f[2]!.includes("`"))) {
      fence = f[1]!;
      ends();
      continue;
    }
    if (LEFT_AS_IT_IS.test(line)) fences = false;
    if (line.trim() === "" || BEGINS_ANEW.test(line)) ends();
    let rest = line;
    for (let m = MARK.exec(rest); m; m = MARK.exec(rest))
      rest = rest.slice(m[0].length);
    for (let i = 0; i < rest.length; i++) {
      const c = rest[i]!;
      if (c !== "*" && c !== "~" && c !== "_") continue;
      const from = i;
      while (rest[i + 1] === c) i++;
      if (c === "_" && wordSign(rest[from - 1]) && wordSign(rest[i + 1]))
        continue;
      here += i - from + 1;
    }
    if (here > most) most = here;
  }
  ends();
  return { most, weight };
}

/** Deeper than anybody writes, and far from where drawing it takes seconds or fails. */
const TOO_DEEP = 100;
/**
 * Emphasis a thousand deep is drawn in well under a second; two thousand deep takes more than
 * one, and five thousand fails. Two thousand signs together can be a thousand deep.
 */
const TOO_MANY = 2000;
/** Two paragraphs that are as deep as one may be. Pages of ordinary text weigh a hundredth. */
const TOO_HEAVY = 2 * TOO_MANY * TOO_MANY;

/** Shows the text as written when drawing it fails, so that the page around it stays. */
export class DrawnOrWritten extends Component<
  { written: ReactNode; children: ReactNode },
  { failed: boolean }
> {
  state = { failed: false };
  static getDerivedStateFromError() {
    return { failed: true };
  }
  render() {
    return this.state.failed ? this.props.written : this.props.children;
  }
}

/**
 * Agent-supplied markdown. Raw HTML in the source is not rendered at all, and the
 * resulting tree is passed through rehype-sanitize as a second line of defence. A link works
 * only where followable says so.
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
      {typeof src === "string" && src && (
        <span className={address}> ({src})</span>
      )}
    </span>
  );
  // A picture is fetched by opening the page, as the human and without their doing: only from
  // where a link may lead.
  const fetched: Components["img"] = ({ node, alt, src, ...props }) => {
    const from = typeof src === "string" ? leadsTo(src) : null;
    return from ? (
      <img {...props} alt={alt ?? ""} src={from} />
    ) : (
      picture({ node, alt, src })
    );
  };
  const link: Components["a"] = ({
    node: _node,
    href,
    children: words,
    ...props
  }) =>
    leadsTo(href) ? (
      <a
        {...props}
        href={leadsTo(href)!}
        target="_blank"
        rel="noreferrer noopener"
      >
        {words}
      </a>
    ) : (
      <span>
        {words}
        {href && !href.startsWith("#") && String(words) !== href && (
          <span className={address}> ({href})</span>
        )}
      </span>
    );
  // A text that cannot be drawn is shown as it was written: nested a thousand deep, drawing it
  // takes seconds or fails, and would take the page down with it.
  const written = (
    <div className={cx("md", className)} data-testid="md-as-written">
      <p className="text-xs text-muted">
        This text cannot be drawn as a page, so it stands here as it was
        written.
      </p>
      <pre className="font-sans whitespace-pre-wrap [overflow-wrap:anywhere]">
        {children}
      </pre>
    </div>
  );
  const emphasis = emphasisIn(children);
  if (
    nestingOf(children) > TOO_DEEP ||
    emphasis.most > TOO_MANY ||
    emphasis.weight > TOO_HEAVY
  )
    return written;
  return (
    <DrawnOrWritten key={children} written={written}>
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
                      {href && String(words) !== href && (
                        <span className={address}> ({href})</span>
                      )}
                    </span>
                  ),
                  img: picture,
                }
              : {
                  a: link,
                  img: noPictures ? picture : fetched,
                }
          }
        >
          {children}
        </ReactMarkdown>
      </div>
    </DrawnOrWritten>
  );
}
