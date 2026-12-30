import { useId, useState, type ReactNode } from "react";
import type { PersonCredit } from "../api/person-schemas.js";
import { TitleCard } from "./title-card.js";

type Order = "newest" | "popular";

// Everything a person worked on, each title once with every role. The server
// sends it newest first with undated titles last.
export function Filmography({
  credits,
}: Readonly<{ credits: readonly PersonCredit[] }>): ReactNode {
  const id = useId();
  const [order, setOrder] = useState<Order>("newest");
  if (credits.length === 0) {
    return null;
  }
  return (
    <section aria-labelledby={`${id}-heading`}>
      <div className="browse-head">
        <h2 id={`${id}-heading`}>Filmography</h2>
        <div className="browse-sort">
          <label htmlFor={`${id}-order`}>Sort by</label>
          <select
            id={`${id}-order`}
            value={order}
            onChange={(event) => {
              setOrder(
                event.currentTarget.value === "popular" ? "popular" : "newest",
              );
            }}
          >
            <option value="newest">Newest</option>
            <option value="popular">Most popular</option>
          </select>
        </div>
      </div>
      <ul className="poster-grid" aria-label="Filmography">
        {orderCredits(credits, order).map((credit) => (
          <li key={`${credit.kind}-${credit.provider_id}`}>
            <TitleCard title={credit} state={credit.request_state} />
            <CreditRoles credit={credit} />
          </li>
        ))}
      </ul>
    </section>
  );
}

function CreditRoles({
  credit,
}: Readonly<{ credit: PersonCredit }>): ReactNode {
  const roles = creditRoles(credit);
  return roles === "" ? null : <p className="credit-roles">{roles}</p>;
}

// "Paul, Producer": the characters first, then the jobs.
export function creditRoles(
  credit: Pick<PersonCredit, "characters" | "jobs">,
): string {
  return [...credit.characters, ...credit.jobs].join(", ");
}

export function orderCredits(
  credits: readonly PersonCredit[],
  order: Order,
): readonly PersonCredit[] {
  return order === "newest"
    ? credits
    : [...credits].sort((a, b) => b.popularity - a.popularity);
}
