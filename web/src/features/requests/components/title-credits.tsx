import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { MediaRow } from "../../../components/media-row.js";
import { browseTitlesPath } from "../api/browse-schemas.js";
import type {
  MetadataCredit,
  MetadataDetails,
  MetadataTitle,
} from "../api/metadata-schemas.js";
import type { MediaKind } from "../api/requests-schemas.js";
import { personPath } from "../api/person-schemas.js";
import { tmdbCreditsUrl } from "./detail-format.js";
import { ProfilePhoto } from "./profile-photo.js";

type CrewGridProps = Readonly<{
  crew: readonly MetadataCredit[];
  title: Pick<MetadataTitle, "kind" | "provider_id">;
}>;

// The key crew, job over name, with a link to TMDB's full credits.
export function CrewGrid({ crew, title }: CrewGridProps): ReactNode {
  if (crew.length === 0) {
    return null;
  }
  return (
    <div className="title-crew">
      <dl>
        {crew.map((member) => (
          <div key={`${String(member.person_id)}-${member.role}`}>
            <dt>{member.role}</dt>
            <dd>
              <Link to={personPath(member.person_id)}>{member.name}</Link>
            </dd>
          </div>
        ))}
      </dl>
      <a
        href={tmdbCreditsUrl(title)}
        target="_blank"
        rel="noopener noreferrer"
        className="title-crew-more"
      >
        View full crew<span className="visually-hidden"> on TMDB</span>
      </a>
    </div>
  );
}

// The keywords, each leading to the other titles that carry it.
export function KeywordChips({
  kind,
  details,
}: Readonly<{
  kind: MediaKind;
  details: Pick<MetadataDetails, "keywords" | "keyword_refs">;
}>): ReactNode {
  if (details.keywords.length === 0) {
    return null;
  }
  return (
    <ul className="title-keywords" aria-label="Keywords">
      {details.keyword_refs?.map((keyword) => (
        <li key={keyword.id}>
          <Link to={browseTitlesPath(kind, { keyword: keyword.id })}>
            {keyword.name}
          </Link>
        </li>
      )) ??
        details.keywords.map((keyword, index) => (
          <li key={`${String(index)}-${keyword}`}>{keyword}</li>
        ))}
    </ul>
  );
}

// The cast in billing order, in the same sideways row as the posters.
export function CastRow({
  cast,
}: Readonly<{ cast: readonly MetadataCredit[] }>): ReactNode {
  if (cast.length === 0) {
    return null;
  }
  return (
    <MediaRow title="Cast">
      {/* TMDB may bill one person twice, once per character. */}
      {cast.map((member, index) => (
        <li key={`${String(index)}-${String(member.person_id)}`}>
          <CastCard member={member} />
        </li>
      ))}
    </MediaRow>
  );
}

// A cast member as a card that opens the person's page.
function CastCard({ member }: Readonly<{ member: MetadataCredit }>): ReactNode {
  return (
    <Link to={personPath(member.person_id)} className="cast-card">
      <ProfilePhoto path={member.profile_path} />
      <span className="cast-card-text">
        <span className="cast-card-name">{member.name}</span>{" "}
        {member.role === "" ? null : (
          <span className="cast-card-role">{member.role}</span>
        )}
      </span>
    </Link>
  );
}
