import type {
  DownloadClientCheck,
  DownloadClientKind,
} from "../api/download-client-schemas.js";

type Kind = Readonly<{
  label: string;
  oldest: string;
  address: string;
  // Nothing for a client without users.
  userHint: string | undefined;
  credential: string;
  credentialHint: string;
}>;

const KINDS: Readonly<Record<DownloadClientKind, Kind>> = {
  sabnzbd: {
    label: "SABnzbd",
    oldest: "4.2.0",
    address: "http://192.168.1.10:8080",
    userHint: undefined,
    credential: "API key",
    credentialHint:
      "From Config → General in SABnzbd. The NZB key there is not enough.",
  },
  nzbget: {
    label: "NZBGet",
    oldest: "16",
    address: "http://192.168.1.10:6789",
    userHint: "The restricted user of NZBGet is enough.",
    credential: "Password",
    credentialHint: "The password of this user.",
  },
  qbittorrent: {
    label: "qBittorrent",
    oldest: "5.0.0",
    address: "http://192.168.1.10:8080",
    userHint: "Leave it empty to use an API key, from qBittorrent 5.2.0 on.",
    credential: "Password or API key",
    credentialHint: "The password of the user, or an API key without a user.",
  },
};

export function kindOf(kind: DownloadClientKind): Kind {
  return KINDS[kind];
}

// The categories to choose from. SABnzbd lists "*" for no category.
export function choices({
  categories,
}: DownloadClientCheck): readonly string[] {
  return categories.filter((category) => category !== "*");
}

const REFUSES: Readonly<Record<string, string>> = {
  merges_trackers:
    "But it merges trackers, so Bloom will give it no torrents. Turn off that setting in qBittorrent, so that no tracker is added to a torrent of somebody else.",
};

export function refusalText({
  refuses,
}: DownloadClientCheck): string | undefined {
  return refuses === undefined
    ? undefined
    : (REFUSES[refuses] ?? "But it takes no releases for now.");
}
