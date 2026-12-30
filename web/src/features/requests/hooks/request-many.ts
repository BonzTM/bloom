import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useState } from "react";
import { accessDenial, ApiError } from "../../../lib/api/errors.js";
import type { MetadataTitle } from "../api/metadata-schemas.js";
import { useRequestsApi } from "../requests-context.js";
import { invalidateRequestStates } from "./browse-queries.js";

// What became of one film. "already" means someone had asked for it and
// "held" that the library has it; both are as good as asking. "skipped" was never sent, because an earlier
// answer meant every later one would be refused too.
export type FilmOutcome =
  | Readonly<{
      status:
        "waiting" | "sending" | "requested" | "already" | "held" | "skipped";
    }>
  | Readonly<{ status: "failed"; error: unknown }>;

export type FilmOutcomes = Readonly<Record<string, FilmOutcome>>;

// Few enough that a long collection does not crowd out anyone else.
const CONCURRENCY = 3;

// True when the refusal is about the account and not the film.
export function refusesEveryFilm(error: unknown): boolean {
  return (
    accessDenial(error) !== undefined ||
    (error instanceof ApiError &&
      (error.code === "request_quota_exceeded" || error.status === 429))
  );
}

// True once the film needs nothing more.
export function isDone(outcome: FilmOutcome | undefined): boolean {
  return (
    outcome?.status === "requested" ||
    outcome?.status === "already" ||
    outcome?.status === "held"
  );
}

// A conflict means the film needs no request. Its code says why.
function refusedOutcome(error: unknown): FilmOutcome {
  if (!(error instanceof ApiError) || error.status !== 409) {
    return { status: "failed", error };
  }
  return {
    status: error.code === "title_already_available" ? "held" : "already",
  };
}

// Requests films one at a time through the ordinary request endpoint, a few
// side by side. One film's failure never stops the others.
export function useRequestMany(accountId: string) {
  const api = useRequestsApi();
  const queryClient = useQueryClient();
  const [outcomes, setOutcomes] = useState<FilmOutcomes>({});
  const [running, setRunning] = useState(false);
  const busy = useRef(false);
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);

  const start = useCallback(
    async (films: readonly MetadataTitle[], profileId: string) => {
      if (busy.current) {
        return;
      }
      busy.current = true;
      setRunning(true);
      const mark = (film: MetadataTitle, outcome: FilmOutcome): void => {
        setOutcomes((all) => ({ ...all, [film.provider_id]: outcome }));
      };
      films.forEach((film) => {
        mark(film, { status: "waiting" });
      });
      const queue = [...films];
      const refusal = { met: false };
      const work = async (): Promise<void> => {
        for (
          let film = queue.shift();
          film !== undefined;
          film = queue.shift()
        ) {
          // Leaving the page or a refusal of the account ends the queue.
          if (refusal.met || !mounted.current) {
            mark(film, { status: "skipped" });
            continue;
          }
          mark(film, { status: "sending" });
          try {
            await api.create({
              kind: "movie",
              provider_id: film.provider_id,
              profile_id: profileId,
              seasons: [],
            });
            mark(film, { status: "requested" });
          } catch (error) {
            refusal.met ||= refusesEveryFilm(error);
            mark(film, refusedOutcome(error));
          }
        }
      };
      await Promise.all(Array.from({ length: CONCURRENCY }, work));
      busy.current = false;
      setRunning(false);
      await invalidateRequestStates(queryClient, accountId);
    },
    [api, queryClient, accountId],
  );
  return { outcomes, running, start };
}
