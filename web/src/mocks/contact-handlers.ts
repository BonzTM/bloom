import {
  http,
  HttpResponse,
  type HttpResponseResolver,
  type JsonBodyType,
} from "msw";
import { z } from "zod/v4";
import type { OwnContact } from "../features/notifications/api/contact-schemas.js";

type Denial = () => HttpResponse<JsonBodyType> | undefined;

// What the shared mock server lends to the contact handlers.
export type ContactKit = Readonly<{
  jsonApi: (resolver: HttpResponseResolver) => HttpResponseResolver;
  ownDenial: Denial;
  accountsDenial: Denial;
  notFound: () => HttpResponse<JsonBodyType>;
  invalid: (field: string) => HttpResponse<JsonBodyType>;
}>;

export const MOCK_CONFIRM_CODE = "ABCDEFGHIJKLMNOPQRSTUVWX23";

const emptyContact: OwnContact = {
  email: "",
  pending_email: "",
  discord_id: "",
  email_available: true,
  problem_emails: true,
  problem_mentions: false,
};

let contact = emptyContact;
let accountDiscordIDs = new Map<string, string>();

export function resetMockContact(): void {
  contact = emptyContact;
  accountDiscordIDs = new Map();
}

export function setMockContact(patch: Partial<OwnContact>): void {
  contact = { ...emptyContact, ...patch };
}

const emailSchema = z.object({ email: z.email().max(254) });
const codeSchema = z.object({ code: z.string().min(1) });
const problemContactsSchema = z.strictObject({
  problem_emails: z.boolean(),
  problem_mentions: z.boolean(),
});
const discordSchema = z.object({
  discord_id: z.string().regex(/^[1-9][0-9]{16,19}$/),
});

export function createContactHandlers(kit: ContactKit) {
  const own = (resolver: HttpResponseResolver) =>
    kit.jsonApi((info) => kit.ownDenial() ?? resolver(info));
  const admin = (resolver: HttpResponseResolver) =>
    kit.jsonApi((info) => kit.accountsDenial() ?? resolver(info));
  return [
    http.get(
      "*/api/v1/me/contact",
      own(() => HttpResponse.json(contact)),
    ),
    http.put(
      "*/api/v1/me/contact/email",
      own(async ({ request }) => {
        const body = emailSchema.safeParse(await request.json());
        if (!body.success) {
          return kit.invalid("email");
        }
        contact = {
          ...contact,
          pending_email: body.data.email,
          pending_expires_at: "2027-01-01T12:00:00Z",
        };
        return HttpResponse.json(contact);
      }),
    ),
    http.post(
      "*/api/v1/me/contact/email/confirm",
      own(async ({ request }) => {
        const body = codeSchema.parse(await request.json());
        if (body.code !== MOCK_CONFIRM_CODE || contact.pending_email === "") {
          return kit.notFound();
        }
        contact = {
          ...emptyContact,
          discord_id: contact.discord_id,
          problem_emails: contact.problem_emails,
          problem_mentions: contact.problem_mentions,
          email: contact.pending_email,
        };
        return HttpResponse.json(contact);
      }),
    ),
    http.delete(
      "*/api/v1/me/contact/email",
      own(() => {
        contact = {
          ...emptyContact,
          discord_id: contact.discord_id,
          problem_emails: contact.problem_emails,
          problem_mentions: contact.problem_mentions,
        };
        return new HttpResponse(null, { status: 204 });
      }),
    ),
    http.delete(
      "*/api/v1/me/contact/discord",
      own(() => {
        contact = { ...contact, discord_id: "" };
        return new HttpResponse(null, { status: 204 });
      }),
    ),
    http.put(
      "*/api/v1/me/contact/problem-reports",
      own(async ({ request }) => {
        const body = problemContactsSchema.safeParse(await request.json());
        if (!body.success) {
          return kit.invalid("problem_emails");
        }
        contact = { ...contact, ...body.data };
        return HttpResponse.json(contact);
      }),
    ),
    http.get(
      "*/api/v1/accounts/:id/discord",
      admin(({ params }) =>
        HttpResponse.json({
          discord_id: accountDiscordIDs.get(String(params.id)) ?? "",
        }),
      ),
    ),
    http.put(
      "*/api/v1/accounts/:id/discord",
      admin(async ({ params, request }) => {
        const body = discordSchema.safeParse(await request.json());
        if (!body.success) {
          return kit.invalid("discord_id");
        }
        accountDiscordIDs.set(String(params.id), body.data.discord_id);
        return HttpResponse.json(body.data);
      }),
    ),
    http.delete(
      "*/api/v1/accounts/:id/discord",
      admin(({ params }) => {
        accountDiscordIDs.delete(String(params.id));
        return new HttpResponse(null, { status: 204 });
      }),
    ),
  ];
}
