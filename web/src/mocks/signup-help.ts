import { http, HttpResponse } from "msw";
import {
  signupHelpSchema,
  type OwnSignupHelp,
} from "../features/media-servers/api/signup-help-schemas.js";
import type { ErrorCode } from "./handlers.js";

// What the help mock needs from the process-wide mock session.
export type SignupHelpMockContext = Readonly<{
  envelope: (status: number, code: ErrorCode, message: string) => Response;
  denial: () => Response | undefined;
  signedIn: () => boolean;
  servers: () => readonly { id: string }[];
}>;

let texts = new Map<string, string>();
let own: readonly OwnSignupHelp[] = [];

export function resetMockSignupHelp(): void {
  texts = new Map();
  own = [];
}

export function setMockSignupHelp(serverId: string, text: string): void {
  texts.set(serverId, text);
}

export function setMockOwnSignupHelp(items: readonly OwnSignupHelp[]): void {
  own = items;
}

// The text that a guest gets with the answer of a signup, if any.
export function signupHelpForGuests(
  serverId: string,
): { signup_help: string } | undefined {
  const text = texts.get(serverId) ?? "";
  return text === "" ? undefined : { signup_help: text };
}

export function signupHelpHandlers(context: SignupHelpMockContext) {
  const { envelope } = context;
  const path = "*/api/v1/media-servers/:id/signup-help";
  const refusal = (id: string) =>
    context.denial() ??
    (context.servers().some((server) => server.id === id)
      ? undefined
      : envelope(404, "not_found", "no such server"));
  return [
    http.get(path, ({ params }) => {
      const id = String(params.id);
      return refusal(id) ?? HttpResponse.json({ text: texts.get(id) ?? "" });
    }),
    http.put(path, async ({ params, request }) => {
      const id = String(params.id);
      const refused = refusal(id);
      if (refused !== undefined) {
        return refused;
      }
      const input = signupHelpSchema.safeParse(await request.json());
      if (!input.success) {
        return envelope(422, "validation_failed", "invalid text");
      }
      texts.set(id, input.data.text.trim());
      return HttpResponse.json({ text: texts.get(id) });
    }),
    http.get("*/api/v1/me/signup-help", () =>
      context.signedIn()
        ? HttpResponse.json({ items: own })
        : envelope(401, "unauthorized", "sign in required"),
    ),
  ];
}
