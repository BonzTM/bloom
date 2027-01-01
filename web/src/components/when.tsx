import type { ReactNode } from "react";
import { useNow } from "../lib/react/use-now.js";
import {
  formatDate,
  formatExact,
  formatTime,
  formatWhen,
} from "../lib/when.js";

// A moment as people say it. The exact time is on hover, and a screen reader
// hears what the short form leaves out.
export function When({ at }: Readonly<{ at: string }>): ReactNode {
  const now = useNow(Date.parse(at));
  const exact = formatExact(at);
  const shown = formatWhen(at, now);
  return (
    <time dateTime={at} title={exact} className="when">
      {shown}
      <span className="visually-hidden">
        {shown === formatDate(at) ? `, ${formatTime(at)}` : ` (${exact})`}
      </span>
    </time>
  );
}
