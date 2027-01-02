import { ApiError } from "../../../lib/api/errors.js";
import { describeAuthorityError } from "../../../lib/api/authority-errors.js";

// One sentence for each reason of `download_client_check_failed`: what is wrong, and
// what to do.
const REASONS: Readonly<Record<string, string>> = {
  wrong_key: "The client refuses this key. Copy it again from its settings.",
  wrong_login:
    "The client refuses this user or password. Check both before you try again, because qBittorrent blocks an address after a few wrong passwords.",
  add_only_key:
    "This key or user can only add jobs. Bloom also has to follow them, so enter the API key of SABnzbd and not its NZB key, or another user of NZBGet.",
  old_version:
    "This version is too old. Bloom needs SABnzbd 4.2.0, NZBGet 16, or qBittorrent 5.0.0, or a later one.",
  unknown_category:
    "The client does not have this category. Choose one that it has, or add it there.",
  host_refused:
    "The client does not accept the host name or the port of this address. Allow it in the settings of the client, or enter its IP address.",
  access_denied:
    "The client, or something in front of it, denies access. Check whether a sign-in page or a proxy is in the way.",
  banned:
    "qBittorrent blocks Bloom for a while, because there were too many wrong passwords. Try again in an hour.",
  unreachable:
    "The client does not answer. Check that it runs and that Bloom can reach its address.",
  timeout: "The client took too long to answer. Try again later.",
  unavailable: "The client has an error. Look at its log, or try again later.",
  blocked_address:
    "Bloom does not call this address. It leads to the computer that runs Bloom, or to a reserved network.",
  certificate:
    "The certificate of the client is not valid, so Bloom does not trust it.",
  malformed:
    "The address answers, but not like this kind of client. Check the kind and the address.",
  rejected: "The client refused the check. Look at its log.",
  job_gone: "The client does not have this job any more.",
  job_changed:
    "The job is not the one from Bloom any more, or it moved at this moment.",
  cannot_keep_files: "The client would delete files with this job.",
};

// What is wrong with a client, by the reason that Bloom gives for it.
export function clientReasonText(reason: string): string | undefined {
  return REASONS[reason];
}

export function describeClientError(error: unknown): string | undefined {
  if (error instanceof ApiError) {
    if (error.clientCheck !== undefined) {
      return (
        REASONS[error.clientCheck] ??
        "The check of the client failed. Try again later."
      );
    }
    switch (error.code) {
      case "download_client_changed":
        return "Somebody else changed this client in the meantime. Cancel, and open it again to see its settings now.";
      case "download_client_in_use":
        return "Downloads still need this client. Wait until they are sent, or give them up first.";
      case "already_exists":
        return "Another client already has this name.";
      case "module_disabled":
        return "Downloaders was turned off in the meantime, so nothing was sent or saved.";
      case "validation_failed":
        return "Check the fields and try again.";
      case undefined:
      default:
        break;
    }
  }
  return describeAuthorityError(error, "That did not work. Try again.");
}
