import type { ReactNode } from "react";
import { When } from "../../../components/when.js";
import type { DefinitionSet, DefinitionState } from "../api/indexer-schemas.js";

// The address of the public set says little to an operator, so it is behind its name.
function SourceName({
  address,
  isDefault,
  inSentence = false,
}: Readonly<{
  address: string;
  isDefault: boolean;
  inSentence?: boolean;
}>): ReactNode {
  return isDefault ? (
    <a href={address} target="_blank" rel="noopener noreferrer">
      {inSentence ? "the public set on GitHub" : "The public set on GitHub"}
    </a>
  ) : (
    address
  );
}

// What Bloom does about the definitions now. Nothing, when it has them.
export function DefinitionProgress({
  state: { source, loading, looking, failure, set },
}: Readonly<{ state: DefinitionState }>): ReactNode {
  const from = (
    <SourceName
      address={source.address}
      isDefault={source.is_default}
      inSentence
    />
  );
  return (
    <>
      <p role="status" className="create-note">
        {loading && failure === undefined ? (
          <>Bloom gets the definitions from {from}. This can take 2 minutes.</>
        ) : looking === true && failure === undefined ? (
          <>Bloom looks for newer definitions at {from}.</>
        ) : null}
      </p>
      {failure === undefined ? null : (
        <p role="alert">
          {loading
            ? "Bloom has no definitions from "
            : "Bloom could not look for newer definitions at "}
          {from}: {failure.message}.
          {loading ? null : " It keeps the ones below."}
          {failure.retry_at === undefined ? null : (
            <>
              {" "}
              Next try: <When at={failure.retry_at} />.
            </>
          )}
        </p>
      )}
      {loading && set !== undefined ? (
        <p>Until then, Bloom keeps the ones below.</p>
      ) : null}
    </>
  );
}

export function DefinitionFacts({
  set,
}: Readonly<{ set: DefinitionSet }>): ReactNode {
  return (
    <>
      <dl className="facts">
        <Fact label="Source">
          {set.address === undefined ? (
            "An uploaded file"
          ) : (
            <SourceName address={set.address} isDefault={set.is_default} />
          )}
        </Fact>
        <Fact label="Definitions">{set.definitions.toLocaleString("en")}</Fact>
        <Fact label="Version">
          <code>{set.version}</code>
        </Fact>
        <Fact label="Date">
          {set.published_at === undefined ? (
            "Not known"
          ) : (
            <When at={set.published_at} />
          )}
        </Fact>
        <Fact label="License">{set.license ?? "Not declared"}</Fact>
        <Fact label="In use since">
          <When at={set.added_at} />
        </Fact>
      </dl>
      <Unreadable set={set} />
    </>
  );
}

function Fact({
  label,
  children,
}: Readonly<{ label: string; children: ReactNode }>): ReactNode {
  return (
    <div>
      <dt>{label}</dt>
      <dd>{children}</dd>
    </div>
  );
}

function Unreadable({
  set: { unreadable, problems },
}: Readonly<{ set: DefinitionSet }>): ReactNode {
  if (unreadable === 0) {
    return null;
  }
  return (
    <details className="samples-details">
      <summary>{unreadable.toLocaleString("en")} that Bloom cannot use</summary>
      <ul>
        {problems.map(({ site_id, problem }, index) => (
          <li key={`${String(index)} ${site_id}`}>
            <strong>{site_id}</strong>: {problem}
          </li>
        ))}
      </ul>
      {unreadable > problems.length ? (
        <p>Only the first {problems.length} are shown.</p>
      ) : null}
    </details>
  );
}
