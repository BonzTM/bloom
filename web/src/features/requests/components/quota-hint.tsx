import type { ReactNode } from "react";
import type { MediaKind, RequestAllowance } from "../api/requests-schemas.js";

type QuotaHintProps = Readonly<{
  kind: MediaKind;
  allowance: RequestAllowance | undefined;
}>;

// How much of the account's limit is left. An account without a limit, or an
// answer that never came, shows nothing.
export function QuotaHint({ kind, allowance }: QuotaHintProps): ReactNode {
  const side = kind === "movie" ? allowance?.movies : allowance?.seasons;
  if (side === undefined || side === null) {
    return null;
  }
  const noun = kind === "movie" ? "movie" : "season";
  return (
    <p className="field-hint">
      {String(side.remaining)} of {String(side.limit)} {noun} requests left in{" "}
      {side.period_days === 1 ? "one day" : `${String(side.period_days)} days`}.
    </p>
  );
}
