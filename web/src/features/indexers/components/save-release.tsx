import { useState, type ReactNode } from "react";
import { When } from "../../../components/when.js";
import { copyText } from "../../../lib/clipboard.js";
import { accessDenial, ApiError } from "../../../lib/api/errors.js";
import type { DownloadedFile } from "../../../lib/api/http-client.js";
import type { Release } from "../api/release-schemas.js";
import type { useSaveRelease } from "../hooks/release-queries.js";
import { describeSaveError, pauseText } from "./release-format.js";

// Hands a file to the browser, as a click on a link to it would.
export function keepFile({ name, content }: DownloadedFile): void {
  const address = URL.createObjectURL(content);
  const link = document.createElement("a");
  link.href = address;
  link.download = name;
  link.click();
  // The browser needs the address until it has begun.
  setTimeout(() => {
    URL.revokeObjectURL(address);
  }, 60_000);
}

// Saves the file of one result. What came of it stays beside the button until the next one.
export function SaveRelease({
  release,
  save,
}: Readonly<{
  release: Release;
  save: ReturnType<typeof useSaveRelease>;
}>): ReactNode {
  const mine = save.variables?.id === release.id;
  return (
    <>
      <button
        type="button"
        aria-disabled={save.isPending}
        onClick={() => {
          if (!save.isPending) {
            save.mutate(release);
          }
        }}
      >
        {mine && save.isPending ? "Getting it…" : "Save"}
        <span className="visually-hidden"> {release.title}</span>
      </button>
      <span role="status">
        {mine && save.isSuccess && save.data === undefined ? (
          <span className="row-detail">Saved.</span>
        ) : null}
      </span>
      {mine && save.isSuccess && save.data !== undefined ? (
        <MagnetLink magnet={save.data} title={release.title} />
      ) : null}
      {mine && save.isError && accessDenial(save.error) === undefined ? (
        <SaveFailed error={save.error} site={release.site_name} />
      ) : null}
    </>
  );
}

function MagnetLink({
  magnet,
  title,
}: Readonly<{ magnet: string; title: string }>): ReactNode {
  const [copied, setCopied] = useState<boolean>();
  return (
    <span className="row-detail" role="group" aria-label="Magnet link">
      This site has a link instead of a file.{" "}
      <a href={magnet}>
        Open it<span className="visually-hidden"> for {title}</span>
      </a>{" "}
      <button
        type="button"
        onClick={() => {
          void copyText(magnet).then(setCopied);
        }}
      >
        Copy
      </button>
      <span role="status">
        {copied === true ? " Copied." : null}
        {copied === false
          ? " Copying failed. Select the link and copy it by hand."
          : null}
      </span>
      {copied === false ? <code className="link-text">{magnet}</code> : null}
    </span>
  );
}

function SaveFailed({
  error,
  site,
}: Readonly<{ error: unknown; site: string }>): ReactNode {
  const pause = error instanceof ApiError ? error.sitePause : undefined;
  return (
    <span role="alert" className="row-detail release-failed">
      {pause === undefined ? (
        describeSaveError(error, site)
      ) : (
        <>
          {pauseText(pause, site)}
          {pause.until === undefined ? null : (
            <>
              {" "}
              The next file can be saved <When at={pause.until} />.
            </>
          )}
        </>
      )}
    </span>
  );
}
