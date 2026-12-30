import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { personIdSchema } from "../api/people-schemas.js";
import { personPath } from "./person-path.js";

type ManagePersonLinkProps = Readonly<{
  serverId: string;
  personId: string;
  name: string;
}>;

// From what someone watched to what they may do. An imported watch can carry
// an id no media-server user has, and that has no page to open.
export function ManagePersonLink({
  serverId,
  personId,
  name,
}: ManagePersonLinkProps): ReactNode {
  return personIdSchema.safeParse(personId).success ? (
    <Link to={personPath(serverId, personId)}>Manage {name}</Link>
  ) : null;
}
