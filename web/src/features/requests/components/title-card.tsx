import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { NavIcon, type IconName } from "../../../app/nav-icons.js";
import type {
  MetadataTitle,
  TitleAvailability,
} from "../api/metadata-schemas.js";
import type { MediaKind } from "../api/requests-schemas.js";
import { Poster } from "./poster.js";
import { kindLabel, titleWithYear } from "./request-format.js";
import { titlePath } from "./title-grid.js";

// What Bloom knows about a title in the library or the requests: held whole
// or in part, requested and waiting, or on its way. It is the same for every
// person and never says who asked.
export type TitleMark = Exclude<TitleAvailability, "none">;

const MARKS = {
  available: { label: "Available", icon: "check" },
  partial: { label: "Partially available" },
  requested: { label: "Requested", icon: "clock" },
  processing: { label: "Processing", icon: "download" },
} as const satisfies Record<TitleMark, { label: string; icon?: IconName }>;

export function markLabel(mark: TitleMark): string {
  return MARKS[mark].label;
}

export function titleMark(state: TitleAvailability): TitleMark | undefined {
  return state === "none" ? undefined : state;
}

// The art of a card: the image, the MOVIE or SERIES badge, and the status
// mark. The badge repeats the kind the card names, so it is hidden from
// assistive technology; the mark's word is read after the title instead.
export function CardArt({
  kind,
  mark,
  children,
}: Readonly<{
  kind: MediaKind;
  mark: TitleMark | undefined;
  children: ReactNode;
}>): ReactNode {
  return (
    <span className="title-card-art">
      {children}
      <span
        className={`title-card-kind title-card-kind-${kind}`}
        aria-hidden="true"
      >
        {kindLabel(kind)}
      </span>
      {mark === "partial" ? (
        <span
          className="partial-banner"
          aria-hidden="true"
          title={MARKS.partial.label}
        >
          Partial
        </span>
      ) : mark === undefined ? null : (
        <span
          className={`title-card-mark title-card-mark-${mark}`}
          aria-hidden="true"
          title={MARKS[mark].label}
        >
          <NavIcon name={MARKS[mark].icon} />
        </span>
      )}
    </span>
  );
}

// The words under the art. The kind and the mark are spoken but not shown,
// so a card reads "Heat (1995) Movie" or "Heat (1995) Movie, Available".
export function CardCaption({
  title,
  kind,
  mark,
}: Readonly<{
  title: string;
  kind: MediaKind;
  mark: TitleMark | undefined;
}>): ReactNode {
  return (
    <>
      <span className="poster-card-title">{title}</span>
      <span className="visually-hidden">
        {" "}
        {kindLabel(kind)}
        {mark === undefined ? "" : `, ${MARKS[mark].label}`}
      </span>
    </>
  );
}

// A TMDB title as a poster card that opens the title's page.
export function TitleCard({
  title,
  state = "none",
}: Readonly<{
  title: MetadataTitle;
  state?: TitleAvailability | undefined;
}>): ReactNode {
  const mark = titleMark(state);
  return (
    <Link to={titlePath(title)} className="poster-card title-card">
      <CardArt kind={title.kind} mark={mark}>
        <Poster
          posterPath={title.poster_path}
          title={title.title}
          size="w342"
        />
      </CardArt>
      <CardCaption title={titleWithYear(title)} kind={title.kind} mark={mark} />
    </Link>
  );
}
