import { formatExact } from "../../../lib/when.js";
import { ApiError } from "../../../lib/api/errors.js";
import { describeAuthorityError } from "../../../lib/api/authority-errors.js";

// One sentence for each reason of `indexer_check_failed`: what is wrong, and what to do.
const REASONS: Readonly<Record<string, string>> = {
  unauthorized:
    "The site refuses this API key. Copy it again from your account there.",
  unreadable_definition:
    "Bloom cannot read its copy of the definition of the site, so it makes no call. Remove the site and add it again.",
  needs_newer_version:
    "Only a newer version of Bloom can use the definition of this site, so Bloom makes no call.",
  missing_credentials:
    "Bloom has no key for this site any more. Edit the site and enter its key again.",
  needs_cookie:
    "The site does not know you by this cookie any more. Sign in there with your browser, and enter the new cookie.",
  login_refused:
    "The site refuses this name or this password. Enter them again. Bloom does not send them again by itself, because many sites lock an account after a few wrong ones.",
  login_unclear:
    "The site got the name and the password, but its answer does not show whether it took them. Sign in there with your browser to see what it wants, then test the site again.",
  no_login_form:
    "The page of the site does not have the login form that Bloom expects, so nothing was sent. Open the site with your browser: it may first want a check that you are no robot.",
  needs_code:
    "The site has forgotten Bloom, and your account there needs a code of your app. Edit the site, and enter the code of this moment. Nothing was sent. When your account does not use an app any more, enter your password again without a code.",
  needs_helper:
    "The site checks that a person with a browser is there. Your login is not the cause. For a site of the list, set up the bot-check helper under Settings → Indexers, and choose “Use the helper for bot checks” in the form of the site. A site without that choice works again when its check ends.",
  helper_unreachable:
    "The site has a bot check, and the helper for it does not answer. Look at the bot-check helper under Settings → Indexers.",
  helper_failed:
    "The helper could not pass the bot check of the site. The helper may not reach the site or may need an update, or the check can want something from a person. Its own log says more.",
  bot_check_stays:
    "The helper has passed the bot check of the site, but the site shows it to Bloom again. The helper and Bloom must reach the site from the same public address.",
  bot_check_elsewhere:
    "Another host that the site uses checks that a person with a browser is there, and the helper passes only the check of the site itself.",
  needs_picture:
    "The site shows a picture that a person has to read before it lets Bloom in, so nothing was sent. Choose Test at the site, and enter what you see.",
  picture_unusable:
    "The site wants a person to read a picture, but it sent none that Bloom can show. Nothing was sent. Try a new picture, or look at the login page of the site with your browser.",
  login_or_picture_refused:
    "The site refuses the login or your answer to its picture, and does not say which. Check the name and the password, then try a new picture.",
  wrong_protocol:
    "The site answers, but for the other kind. Choose the other kind and try again.",
  malformed:
    "The address answers, but not like an indexer. It may be a web page or a sign-in page. Check the address of its API.",
  unknown_answer:
    "The site answered in a way that Bloom does not know. Its key may be wrong, or the site has changed. Check what you entered and your account there.",
  limit_or_key:
    "The site refuses the call. It says the same after too many calls and for a wrong key. Check the key, or wait a while and try again.",
  limited:
    "The site says that there were too many calls. Wait a while, then try again.",
  unavailable:
    "The site does not answer. Check the address, or try again later.",
  timeout: "The site took too long to answer. Try again later.",
  too_large: "The answer of the site is too large to read.",
  rejected:
    "The site refuses the search. Check the address and your account there.",
  certificate:
    "The certificate of the site is not valid, so Bloom does not trust it.",
  invalid_address: "This address cannot be used. Check it.",
  forbidden_address:
    "This address leads to the computer that runs Bloom, or to a reserved network, so Bloom does not call it.",
  private_host:
    "The site sends Bloom to another address in a private network, which Bloom does not follow.",
  other_port:
    "The site sends Bloom to another port of its address, which Bloom does not follow.",
  insecure_after_https:
    "The site sends Bloom from https to http, which Bloom does not follow.",
  too_many_redirects:
    "The site sends Bloom from one address to the next without an end.",
  secret_in_address:
    "The site puts the API key into an address of somebody else, so Bloom stopped.",
};

export function describeSiteError(error: unknown): string | undefined {
  if (error instanceof ApiError) {
    if (error.siteCheck !== undefined) {
      return describeCheck(error.siteCheck);
    }
    switch (error.code) {
      case "indexer_site_changed":
        return "Somebody else changed this site in the meantime. Cancel, and open it again to see its settings now.";
      case "indexer_definition_changed":
        return "The definition of this site has changed since you opened the form, so nothing was sent to the site or saved. Open the form again and enter your settings anew.";
      case "indexer_site_off":
        return "This site is off, so Bloom does not call it. Turn it on first.";
      case "indexer_site_busy":
        return "Bloom is still busy with this site, so it was not asked. Try again in a minute.";
      case "indexer_bot_check_running":
        return "The helper is still at the bot check of this site. Try again in a minute.";
      case "indexer_signed_in_again":
        return "Signing in at this site takes long. Try again in a minute.";
      case "login_was_refused":
        return "The site has refused this name and password before, so Bloom did not send them again. Many sites lock an account after a few wrong ones.";
      case "already_exists":
        return "Another site already has this name.";
      case "module_disabled":
        return "Indexers was turned off in the meantime, so nothing was sent or saved.";
      case "validation_failed":
        return "Check the fields and try again.";
      case undefined:
      default:
        break;
    }
  }
  return describeAuthorityError(error, "That did not work. Try again.");
}

// What a reason means, and what to do about it.
export function describeCheck({
  reason,
  host,
  until,
}: Readonly<{
  reason: string;
  host?: string | undefined;
  until?: string | undefined;
}>): string {
  if (reason === "login_paused") {
    const again =
      until === undefined ? "" : ` It can again from ${formatExact(until)}.`;
    return `Bloom has sent this name and password as often as it does in 24 hours, so it did not send them now. Many sites lock an account after a few wrong ones.${again} Another name or password goes out at once.`;
  }
  const other = host ?? "another address";
  if (reason === "host_not_allowed") {
    return `The site sends Bloom to ${other}, which you have not allowed. Allow it below when you trust it. It never gets the API key.`;
  }
  if (reason === "login_elsewhere") {
    return `The login form of the site leads to ${other}. Bloom sends your password only to the address of the site, so nothing was sent. Check the address.`;
  }
  if (reason === "use_https_address") {
    return `The site sends Bloom to https at ${other}. Enter that address, so that the API key is never sent unprotected.`;
  }
  return REASONS[reason] ?? "The check of the site failed. Try again later.";
}

// The site has refused this login before, and only a person can send it again.
export function asksToConfirmLogin(error: unknown): boolean {
  return error instanceof ApiError && error.code === "login_was_refused";
}
