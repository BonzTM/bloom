import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { personPath } from "../api/person-schemas.js";
import type { PersonMatch } from "../api/search-schemas.js";
import { ProfilePhoto } from "./profile-photo.js";

// A person a search found, with the titles that tell them apart.
export function PersonCard({
  person,
}: Readonly<{ person: PersonMatch }>): ReactNode {
  const detail = personDetail(person);
  return (
    <Link to={personPath(person.id)} className="cast-card">
      <ProfilePhoto path={person.profile_path} />
      <span className="cast-card-text">
        <span className="cast-card-name">{person.name}</span>{" "}
        {detail === "" ? null : (
          <span className="cast-card-role">{detail}</span>
        )}
      </span>
    </Link>
  );
}

// What they are known for, or their trade when TMDB names no title.
export function personDetail(person: PersonMatch): string {
  return person.known_for.length === 0
    ? person.known_for_department
    : person.known_for.join(", ");
}
