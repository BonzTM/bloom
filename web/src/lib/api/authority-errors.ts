import { ApiError, CSRF_REJECTED } from "./errors.js";

// Sentences for the rules about accounts and roles. The server names the rule
// in `code`; anything else falls back to what the person was doing.
const messagesByCode: ReadonlyMap<string, string> = new Map([
  [
    "last_role_administrator",
    "At least one enabled account must be able to sign in and administer roles. Give someone else that permission first.",
  ],
  [
    "permission_not_held",
    "You cannot give or manage permissions that you do not have yourself.",
  ],
  ["own_account", "You cannot disable or delete your own account."],
  [
    "last_sign_in_method",
    "This link is your only way to sign in, so it cannot be removed.",
  ],
  [
    "recent_sign_in_required",
    "Sign out and sign in again first. Then link the account within ten minutes.",
  ],
  ["role_built_in", "Built-in roles cannot be changed."],
  [
    "role_in_use",
    "Sign-in settings use this role. Choose another role there first.",
  ],
  ["role_limit", "The limit is reached. Remove a role that is not used."],
  [
    "role_managed_externally",
    "Single sign-on gives this role. Change it at the identity provider.",
  ],
  [
    "account_has_history",
    "This account has requests, invites or imports, so it cannot be deleted. Disable it instead.",
  ],
  [
    "api_key_limit",
    "You have 25 API keys, which is the limit. Revoke one first.",
  ],
  ["already_exists", "That name is already in use."],
  ["not_found", "It no longer exists. Reload the page."],
  [
    CSRF_REJECTED,
    "The request was refused as cross-site. Reload the page and try again.",
  ],
]);

export function describeAuthorityError(
  error: unknown,
  fallback: string,
): string | undefined {
  if (error === null || error === undefined) {
    return undefined;
  }
  if (!(error instanceof ApiError)) {
    return fallback;
  }
  const known =
    error.code === undefined ? undefined : messagesByCode.get(error.code);
  if (known !== undefined) {
    return known;
  }
  switch (error.status) {
    case 401:
      return "Your sign-in could not be confirmed. Sign in again and retry.";
    case 403:
      return "You no longer have permission to do this.";
    case undefined:
    default:
      return error.kind === "network"
        ? "Bloom could not be reached. Check your connection and try again."
        : fallback;
  }
}
