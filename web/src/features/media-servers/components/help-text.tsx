import { Fragment, useMemo, type ReactNode } from "react";
import { parseHelp, type HelpBlock, type HelpInline } from "./help-markup.js";

// The operator's help text as elements. React escapes every piece of text, and
// the parser lets only plain web addresses become links.
export function HelpText({ text }: Readonly<{ text: string }>): ReactNode {
  const blocks = useMemo(() => parseHelp(text), [text]);
  return (
    <div className="help-text">
      {blocks.map((block, index) => (
        <Block key={index} block={block} />
      ))}
    </div>
  );
}

function Block({ block }: Readonly<{ block: HelpBlock }>): ReactNode {
  if (block.kind === "paragraph") {
    return (
      <p>
        <Inline parts={block.content} />
      </p>
    );
  }
  const items = block.items.map((item, index) => (
    <li key={index}>
      <Inline parts={item} />
    </li>
  ));
  return block.start === undefined ? (
    <ul>{items}</ul>
  ) : (
    <ol start={block.start}>{items}</ol>
  );
}

function Inline({
  parts,
}: Readonly<{ parts: readonly HelpInline[] }>): ReactNode {
  return parts.map((part, index) => (
    <Fragment key={index}>
      <Part part={part} />
    </Fragment>
  ));
}

function Part({ part }: Readonly<{ part: HelpInline }>): ReactNode {
  switch (part.kind) {
    case "text":
      return part.text;
    case "strong":
      return (
        <strong>
          <Inline parts={part.content} />
        </strong>
      );
    case "emphasis":
      return (
        <em>
          <Inline parts={part.content} />
        </em>
      );
    case "link":
      return (
        <a href={part.href} rel="noreferrer">
          <Inline parts={part.content} />
        </a>
      );
  }
}
