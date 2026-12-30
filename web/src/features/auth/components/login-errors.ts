import { ApiError } from "../../../lib/api/errors.js";

const GENERIC_FAILURE = "Sign-in failed. Please try again.";

const messagesByStatus: Readonly<Record<number, string>> = {
  401: "The username or password is incorrect.",
  422: "Check the username and password and try again.",
};

// Maps a failed sign-in into one sentence a person can act on. The server never
// says whether the username or the password was wrong, and neither do we.
export function describeLoginError(error: unknown): string | undefined {
  if (error === null || error === undefined) {
    return undefined;
  }
  if (!(error instanceof ApiError)) {
    return GENERIC_FAILURE;
  }
  if (error.status === 429) {
    return describeRateLimit(error.retryAfterSeconds);
  }
  if (error.status !== undefined && error.status in messagesByStatus) {
    return messagesByStatus[error.status];
  }
  if (error.kind === "network") {
    return "The server could not be reached. Check your connection and try again.";
  }
  return GENERIC_FAILURE;
}

// Maps a failed media-server sign-in. A server that did not answer never reads
// as a wrong password.
export function describeMediaLoginError(
  serverName: string,
  error: unknown,
): string | undefined {
  if (error instanceof ApiError) {
    switch (error.code) {
      case "account_conflict":
        return "A Bloom account already uses this username. Sign in with your Bloom account and link this server from your account page, or ask an administrator.";
      case "provisioning_disabled":
        return `Your ${serverName} account has no Bloom account yet. Ask an administrator to add you.`;
      case "media_user_unlinked":
        return `An administrator removed the link to your ${serverName} account. Ask them to restore it.`;
      case "not_found":
        return `Sign-in with ${serverName} is turned off. Reload the page.`;
      case "unavailable":
        return "Too many people are signing in right now. Please try again in a moment.";
      case "media_server_failure":
        return `${serverName} is not answering, so your password could not be checked. Please try again later.`;
      case undefined:
      default:
        break;
    }
    if (error.kind === "aborted") {
      return `${serverName} took too long to answer. Please try again.`;
    }
  }
  return describeLoginError(error);
}

function describeRateLimit(retryAfterSeconds: number | undefined): string {
  if (retryAfterSeconds === undefined || retryAfterSeconds < 1) {
    return "Too many sign-in attempts. Please wait a moment and try again.";
  }
  const unit = retryAfterSeconds === 1 ? "second" : "seconds";
  return `Too many sign-in attempts. Try again in ${String(retryAfterSeconds)} ${unit}.`;
}
