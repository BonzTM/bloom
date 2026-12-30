import { useId, type ReactNode } from "react";
import { Link } from "react-router-dom";

export type RankedRow = Readonly<{
  key: string;
  name: string;
  value: number;
  text: string;
  to?: string | undefined;
}>;

// A ranked list whose names are links: the bar says how a row compares with
// the first one, the text says how much it is.
export function RankedList({
  title,
  rows,
}: Readonly<{ title: string; rows: readonly RankedRow[] }>): ReactNode {
  const id = useId();
  const top = Math.max(1, ...rows.map((row) => row.value));
  return (
    <figure className="chart" aria-labelledby={id}>
      <figcaption id={id}>{title}</figcaption>
      {rows.length === 0 ? (
        <p className="chart-empty">Nothing recorded in this window.</p>
      ) : (
        <ol className="ranked-list">
          {rows.map((row) => (
            <li key={row.key}>
              <span className="ranked-list-name">
                {row.to === undefined ? (
                  row.name
                ) : (
                  <Link to={row.to}>{row.name}</Link>
                )}
              </span>
              <span className="ranked-list-value">{row.text}</span>
              <span className="ranked-list-bar" aria-hidden="true">
                <span
                  style={{ inlineSize: `${String((row.value / top) * 100)}%` }}
                />
              </span>
            </li>
          ))}
        </ol>
      )}
    </figure>
  );
}
