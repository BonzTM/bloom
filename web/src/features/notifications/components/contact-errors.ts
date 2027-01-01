import { ApiError } from "../../../lib/api/errors.js";

// Why an address could not be entered, confirmed, or removed.
export function describeContactError(error: unknown): string | undefined {
  if (error === null || error === undefined) {
    return undefined;
  }
  if (error instanceof ApiError) {
    if (error.code === "email_not_configured") {
      return "Bloom cannot send email yet. Ask an administrator to add an email channel.";
    }
    if (error.code === "notification_channel_failure") {
      return "The message could not be sent. Check the address, or try again later.";
    }
    if (error.status === 429) {
      return "Too many attempts. Wait a few minutes and try again.";
    }
    const field = error.fields[0];
    if (field !== undefined) {
      return "Enter one complete email address, such as mia@example.com.";
    }
  }
  return "That did not work. Please try again.";
}
