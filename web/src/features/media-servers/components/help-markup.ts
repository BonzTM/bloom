// The markup of a help text: paragraphs, lists, emphasis, and links. The result
// is data for React elements, never HTML, so anything else stays plain text.
export type HelpInline =
  | Readonly<{ kind: "text"; text: string }>
  | Readonly<{ kind: "strong" | "emphasis"; content: readonly HelpInline[] }>
  | Readonly<{ kind: "link"; href: string; content: readonly HelpInline[] }>;

export type HelpBlock =
  | Readonly<{ kind: "paragraph"; content: readonly HelpInline[] }>
  // A numbered list has the number of its first item.
  | Readonly<{
      kind: "list";
      start: number | undefined;
      items: readonly (readonly HelpInline[])[];
    }>;

type Draft =
  | { kind: "paragraph"; text: string }
  | { kind: "list"; start: number | undefined; items: string[] };

const LIST_ITEM = /^\s*(?:[-*]|(\d{1,9})[.)])\s+(\S.*)$/u;

// `**strong**`, `*emphasis*`, and `[label](address)`. No part can hold its own
// delimiter, so the parts nest at most two deep and a search never starts over.
const INLINE =
  /\*\*([^\s*](?:[^*]*[^\s*])?)\*\*|\*([^\s*](?:[^*]*[^\s*])?)\*|\[([^[\]]+)\]\(([^()\s]+)\)/gu;

// A link that nobody can see is a trap, so its label needs something that shows.
const VISIBLE = /[\p{L}\p{N}\p{P}\p{S}]/u;

export function parseHelp(text: string): readonly HelpBlock[] {
  const drafts: Draft[] = [];
  let open: Draft | undefined;
  for (const line of text.split("\n")) {
    if (line.trim() === "") {
      open = undefined;
      continue;
    }
    const next = extend(open, line);
    if (next !== open) {
      drafts.push(next);
      open = next;
    }
  }
  return drafts.map(finish);
}

// Adds the line to the open block, or returns the block that it starts.
function extend(open: Draft | undefined, line: string): Draft {
  const match = LIST_ITEM.exec(line);
  if (match !== null) {
    const [, number, item = ""] = match;
    const start = number === undefined ? undefined : Number(number);
    if (
      open?.kind === "list" &&
      (open.start === undefined) === (start === undefined)
    ) {
      open.items.push(item);
      return open;
    }
    return { kind: "list", start, items: [item] };
  }
  const rest = line.trim();
  if (open === undefined) {
    return { kind: "paragraph", text: rest };
  }
  if (open.kind === "paragraph") {
    open.text += `\n${rest}`;
  } else {
    open.items.push(`${open.items.pop() ?? ""}\n${rest}`);
  }
  return open;
}

function finish(draft: Draft): HelpBlock {
  return draft.kind === "paragraph"
    ? { kind: "paragraph", content: parseInline(draft.text) }
    : {
        kind: "list",
        start: draft.start,
        items: draft.items.map(parseInline),
      };
}

function parseInline(text: string): readonly HelpInline[] {
  const parts: HelpInline[] = [];
  let end = 0;
  for (const match of text.matchAll(INLINE)) {
    const part = inlinePart(match);
    // A refused address or a blank label leaves the whole link as the operator typed it.
    if (part === undefined) {
      continue;
    }
    if (match.index > end) {
      parts.push({ kind: "text", text: text.slice(end, match.index) });
    }
    parts.push(part);
    end = match.index + match[0].length;
  }
  if (end < text.length) {
    parts.push({ kind: "text", text: text.slice(end) });
  }
  return parts;
}

function inlinePart(match: RegExpExecArray): HelpInline | undefined {
  const [, strong, emphasis, label = "", address = ""] = match;
  if (strong !== undefined) {
    return { kind: "strong", content: parseInline(strong) };
  }
  if (emphasis !== undefined) {
    return { kind: "emphasis", content: parseInline(emphasis) };
  }
  const href = safeWebAddress(address);
  const content = parseInline(label);
  return href === undefined || !VISIBLE.test(shownText(content))
    ? undefined
    : { kind: "link", href, content };
}

// What a reader sees of the parts, without the markup around them.
function shownText(parts: readonly HelpInline[]): string {
  return parts
    .map((part) => (part.kind === "text" ? part.text : shownText(part.content)))
    .join("");
}

// Only a complete http or https address without a password. It is compared as it
// was typed and as the browser reads it, so no spelling of another scheme passes.
export function safeWebAddress(address: string): string | undefined {
  if (!/^https?:\/\/[^\s\\]+$/iu.test(address) || !URL.canParse(address)) {
    return undefined;
  }
  const url = new URL(address);
  const web = url.protocol === "https:" || url.protocol === "http:";
  return web && url.username === "" && url.password === ""
    ? url.href
    : undefined;
}
