import { useEffect, useRef, useState, type ReactNode } from "react";
import { AsyncStatus } from "../../../components/async-status.js";
import { LoadFailed } from "../../requests/components/list-states.js";
import type { AvailableSite } from "../api/indexer-schemas.js";
import { useAvailableSites } from "../hooks/available-sites-queries.js";
import { NO_FILTER } from "./site-filter.js";
import { SitePicker } from "./site-picker.js";

// The first questions for a new site: whether it has an API, and if not, which one it is.
export function AddSite({
  accountId,
  onCancel,
  withAPI,
  fromList,
}: Readonly<{
  accountId: string;
  onCancel: () => void;
  withAPI: ReactNode;
  fromList: (site: AvailableSite) => ReactNode;
}>): ReactNode {
  const [way, setWay] = useState<"api" | "list">();
  const [picked, setPicked] = useState<AvailableSite>();
  const [filter, setFilter] = useState(NO_FILTER);
  if (way === undefined) {
    return (
      <div className="form-actions">
        <button
          type="button"
          className="btn-primary"
          onClick={() => {
            setWay("list");
          }}
        >
          Choose from the list
        </button>
        <button
          type="button"
          onClick={() => {
            setWay("api");
          }}
        >
          A site with an API
        </button>
        <button type="button" className="btn-ghost" onClick={onCancel}>
          Cancel
        </button>
        <p className="field-hint">
          A site with an API speaks Newznab or Torznab. Bloom knows many others
          from the list.
        </p>
      </div>
    );
  }
  if (way === "api") {
    return <Step heading="A site with an API">{withAPI}</Step>;
  }
  return picked === undefined ? (
    <AvailableSites accountId={accountId} onCancel={onCancel}>
      {(sites) => (
        <SitePicker
          sites={sites}
          filter={filter}
          onFilter={setFilter}
          onPick={setPicked}
          onCancel={onCancel}
        />
      )}
    </AvailableSites>
  ) : (
    <Step
      heading={picked.name}
      onBack={() => {
        setPicked(undefined);
      }}
    >
      {fromList(picked)}
    </Step>
  );
}

// The button that led here is gone, so the heading takes the focus.
function Step({
  heading,
  onBack,
  children,
}: Readonly<{
  heading: string;
  onBack?: () => void;
  children: ReactNode;
}>): ReactNode {
  const ref = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    ref.current?.focus();
  }, []);
  return (
    <>
      <h3 ref={ref} tabIndex={-1}>
        {heading}
      </h3>
      {onBack === undefined ? null : (
        <p>
          <button type="button" className="btn-ghost" onClick={onBack}>
            Back to the list
          </button>
        </p>
      )}
      {children}
    </>
  );
}

function AvailableSites({
  accountId,
  onCancel,
  children,
}: Readonly<{
  accountId: string;
  onCancel: () => void;
  children: (sites: readonly AvailableSite[]) => ReactNode;
}>): ReactNode {
  const sites = useAvailableSites(accountId);
  if (sites.data === undefined) {
    return (
      <>
        {sites.isError ? (
          <LoadFailed noun="list of sites" onRetry={sites.refetch} />
        ) : (
          <AsyncStatus>Loading the list of sites…</AsyncStatus>
        )}
        <button type="button" className="btn-ghost" onClick={onCancel}>
          Cancel
        </button>
      </>
    );
  }
  return (
    <>
      {sites.data.some(({ problem }) => problem === undefined) ? null : (
        <p>
          Bloom has no definitions yet, so no site of the list can be added. See{" "}
          <strong>Definitions</strong> below.
        </p>
      )}
      {children(sites.data)}
    </>
  );
}
