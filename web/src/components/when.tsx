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
// `past` says that the moment has come, whatever the clock of this computer says.
export function When({
  at,
  past = false,
}: Readonly<{ at: string; past?: boolean }>): ReactNode {
  const clock = useNow(Date.parse(at));
  const now = past ? Math.max(clock, Date.parse(at)) : clock;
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
