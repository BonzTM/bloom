import { expect, it } from "@jest/globals";
import { parseHelp, safeWebAddress } from "./help-markup.js";

it("reads paragraphs, lists, emphasis, and links", () => {
  expect(
    parseHelp(
      "Get **the app**\nfrom *your* store.\n\n- one\n* [two](https://example.com/a?b=1#c)\n\n3. three\n4) four",
    ),
  ).toEqual([
    {
      kind: "paragraph",
      content: [
        { kind: "text", text: "Get " },
        { kind: "strong", content: [{ kind: "text", text: "the app" }] },
        { kind: "text", text: "\nfrom " },
        { kind: "emphasis", content: [{ kind: "text", text: "your" }] },
        { kind: "text", text: " store." },
      ],
    },
    {
      kind: "list",
      start: undefined,
      items: [
        [{ kind: "text", text: "one" }],
        [
          {
            kind: "link",
            href: "https://example.com/a?b=1#c",
            content: [{ kind: "text", text: "two" }],
          },
        ],
      ],
    },
    {
      kind: "list",
      start: 3,
      items: [
        [{ kind: "text", text: "three" }],
        [{ kind: "text", text: "four" }],
      ],
    },
  ]);
});

it("starts a list right after a paragraph and keeps a wrapped item whole", () => {
  expect(parseHelp("Steps:\n1. open\n   the app\n- other")).toEqual([
    { kind: "paragraph", content: [{ kind: "text", text: "Steps:" }] },
    {
      kind: "list",
      start: 1,
      items: [[{ kind: "text", text: "open\nthe app" }]],
    },
    {
      kind: "list",
      start: undefined,
      items: [[{ kind: "text", text: "other" }]],
    },
  ]);
});

it("combines emphasis and links in either order", () => {
  const link = {
    kind: "link",
    href: "https://example.com/",
    content: [{ kind: "text", text: "a" }],
  };
  expect(parseHelp("**[a](https://example.com/)**")).toEqual([
    { kind: "paragraph", content: [{ kind: "strong", content: [link] }] },
  ]);
  expect(parseHelp("[**a**](https://example.com/)")).toEqual([
    {
      kind: "paragraph",
      content: [
        { ...link, content: [{ kind: "strong", content: link.content }] },
      ],
    },
  ]);
});

it.each(["2 * 3 * 4", "**open", "[x]", "[x](", "a_b_c", "# title", "`code`"])(
  "leaves %s as it was typed",
  (text) => {
    expect(parseHelp(text)).toEqual([
      { kind: "paragraph", content: [{ kind: "text", text }] },
    ]);
  },
);

// AC-10: nothing but a plain web address becomes a link.
it.each([
  "javascript:alert(1)",
  "JaVaScRiPt:alert(1)",
  " javascript:alert(1)",
  "java\tscript:alert(1)",
  "java\nscript:alert(1)",
  "\u0001javascript:alert(1)",
  "&#106;avascript:alert(1)",
  "java&Tab;script:alert(1)",
  "%6Aavascript:alert(1)",
  "javascript%3Aalert(1)",
  "javascript://https://example.com/%0Aalert(1)",
  "data:text/html,<script>alert(1)</script>",
  "DATA:text/html;base64,PHNjcmlwdD4=",
  "vbscript:msgbox(1)",
  "file:///etc/passwd",
  "blob:https://example.com/1",
  "view-source:https://example.com",
  "//example.com",
  "/logout",
  "https:example.com",
  "https:/\\example.com",
  "https://user:password@example.com",
  "https://",
  "https://exa mple.com",
  "",
])("refuses the address %j", (address) => {
  expect(safeWebAddress(address)).toBeUndefined();
  const shown = JSON.stringify(parseHelp(`[x](${address})`));
  expect(shown).not.toContain('"link"');
});

it.each([
  ["https://example.com", "https://example.com/"],
  ["HTTPS://Example.com/A", "https://example.com/A"],
  ["http://10.0.0.5:8096/web", "http://10.0.0.5:8096/web"],
  ['https://example.com/"onclick=x', "https://example.com/%22onclick=x"],
])("accepts %s", (address, href) => {
  expect(safeWebAddress(address)).toBe(href);
});

it("reads the longest text with unfinished markup quickly", () => {
  const started = performance.now();
  for (const piece of ["*a", "**", "[", "[a](", "- ", "*a ", "[a](b"]) {
    parseHelp(piece.repeat(10_000 / piece.length));
  }
  parseHelp(`-${" ".repeat(9_999)}`);
  expect(performance.now() - started).toBeLessThan(2_000);
});

it.each([" ", "\t", "\u00a0", "\u200b", "\u200b \u2060"])(
  "leaves a link with the blank label %j as it was typed",
  (label) => {
    const text = `a[${label}](https://example.com)b`;
    expect(parseHelp(text)).toEqual([
      { kind: "paragraph", content: [{ kind: "text", text }] },
    ]);
  },
);

it("leaves a link whose emphasis holds nothing to see", () => {
  for (const label of ["*\u200b*", "**\u200b**"]) {
    expect(
      JSON.stringify(parseHelp(`[${label}](https://a.example)`)),
    ).not.toContain('"link"');
  }
});

it("keeps a link whose label is only a symbol", () => {
  for (const label of ["→", "🌸", "*", "1"]) {
    expect(
      JSON.stringify(parseHelp(`[${label}](https://a.example)`)),
    ).toContain('"link"');
  }
});
