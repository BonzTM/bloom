import { describeAuthorityError } from "../../../lib/api/authority-errors.js";
import { ApiError } from "../../../lib/api/errors.js";

// One sentence for each reason of `indexer_helper_check_failed`.
const REASONS: Readonly<Record<string, string>> = {
  unreachable:
    "Nothing answers at this address. Check that the helper runs, and that Bloom can reach it.",
  timeout: "The helper took too long to answer. Try again later.",
  certificate:
    "The certificate at this address is not valid, so Bloom does not trust it.",
  not_a_helper:
    "Something else answers at this address. Enter the address of the helper, with its port.",
  helper_failed: "The helper answers with an error. Its own log says more.",
};

export function describeHelperError(error: unknown): string | undefined {
  if (error instanceof ApiError) {
    if (error.helperCheck !== undefined) {
      return (
        REASONS[error.helperCheck] ??
        "The check of the helper failed. Try again later."
      );
    }
    if (error.code === "module_disabled") {
      return "Indexers was turned off in the meantime, so nothing was saved.";
    }
    if (error.code === "validation_failed") {
      return "Nothing was saved. Correct the field below.";
    }
  }
  return describeAuthorityError(error, "That did not work. Try again.");
}

// What the server says about the address. Its sentence begins with "must" or "leads".
export function helperAddressProblem(error: unknown): string | undefined {
  const refused =
    error instanceof ApiError
      ? error.fields.find(({ field }) => field === "address")
      : undefined;
  return refused && `This ${refused.message}.`;
}
