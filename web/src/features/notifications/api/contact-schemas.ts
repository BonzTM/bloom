import { z } from "zod/v4";

// Where Bloom can reach the signed-in person. Only they can read it.
export const ownContactSchema = z.object({
  email: z.string().max(254),
  pending_email: z.string().max(254),
  pending_expires_at: z.iso.datetime({ offset: true }).optional(),
  discord_id: z.string().max(20),
  email_available: z.boolean(),
  problem_emails: z.boolean(),
  problem_mentions: z.boolean(),
});

export type OwnContact = z.output<typeof ownContactSchema>;

// The code of a link: base32, as the server makes it.
export const CONFIRM_CODE_PATTERN = /^[A-Z2-7]{16,128}$/;

// How the person hears that their problem report is resolved.
export type ProblemContacts = Pick<
  OwnContact,
  "problem_emails" | "problem_mentions"
>;
