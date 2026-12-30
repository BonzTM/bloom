import { ApiError, CSRF_REJECTED } from "../../../lib/api/errors.js";

// Why a new password was not set, for the person holding the link.
export function describeResetError(error: unknown): string | undefined {
  if (error === null || error === undefined) {
    return undefined;
  }
  const status = error instanceof ApiError ? error.status : undefined;
  switch (status) {
    case 422:
      return "That password was refused. Choose a longer or less common one.";
    case 429:
      return "Too many attempts. Wait a minute and try again.";
    case 502:
    case 503:
      return "The media server did not answer. Your link still works; try again in a moment.";
    case undefined:
      return "Bloom could not be reached. Check your connection and try again.";
    default:
      return "The password could not be set. Try again in a moment.";
  }
}

const MESSAGES: Readonly<Record<number, string>> = {
  401: "Your sign-in could not be confirmed. Sign in again and retry.",
  403: "You no longer have permission to manage people.",
  404: "That person is no longer on the media server.",
  409: "The media server does not support this.",
  422: "Check the values and try again.",
  502: "The media server refused the change or did not answer.",
  503: "The media server is busy right now. Try again in a moment.",
};

// Why a change to one person did not happen, in a sentence to act on.
export function describePersonError(
  error: unknown,
  fallback: string,
): string | undefined {
  if (error === null || error === undefined) {
    return undefined;
  }
  if (!(error instanceof ApiError)) {
    return fallback;
  }
  if (error.kind === "network") {
    return "Bloom could not be reached. Check your connection and try again.";
  }
  if (error.code === CSRF_REJECTED) {
    return "The request was refused as cross-site. Reload the page and try again.";
  }
  if (error.code === "media_user_administrator") {
    return "Bloom never changes a media-server administrator. Manage them on the server.";
  }
  if (error.code === "permission_not_held") {
    return "This person may sign in to Bloom, and you do not have every permission that takes. Ask someone with more permissions.";
  }
  if (error.code === "last_role_administrator") {
    return "This is the only way into the last account that can administer roles. Give someone else that permission first.";
  }
  if (error.code === "media_user_libraries_blocked") {
    return "The media server blocks libraries for this person, and only a new user can change that.";
  }
  if (error.code === "media_user_expiry_leased") {
    return "Bloom is ending this person's access right now. Reload in a minute.";
  }
  return (
    (error.status === undefined ? undefined : MESSAGES[error.status]) ??
    fallback
  );
}
