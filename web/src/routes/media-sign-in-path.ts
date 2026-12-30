const SERVER_PARAM = "server";

// The sign-in page with one media server already chosen.
export function mediaSignInPath(mediaServerId: string): string {
  return `/login?${new URLSearchParams({ [SERVER_PARAM]: mediaServerId }).toString()}`;
}

export function chosenMediaServer(search: string): string | null {
  return new URLSearchParams(search).get(SERVER_PARAM);
}
