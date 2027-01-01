import { z } from "zod/v4";

// Wire contract for the help text of a media server, mirroring `SignupHelp` and
// `OwnSignupHelpResponse` in api/openapi.yaml.
export const MAX_HELP_CHARACTERS = 10_000;

// The server counts characters, and a string's length counts UTF-16 units.
export function helpLength(text: string): number {
  return Array.from(text).length;
}

export const helpTextSchema = z
  .string()
  .refine(
    (value) => helpLength(value) <= MAX_HELP_CHARACTERS,
    `Use at most ${MAX_HELP_CHARACTERS.toLocaleString("en")} characters.`,
  );

export const signupHelpSchema = z.object({ text: helpTextSchema });

export type SignupHelp = z.output<typeof signupHelpSchema>;

const ownHelpItemSchema = z.object({
  media_server_id: z.uuid(),
  media_server_name: z.string().min(1),
  media_server_url: z.string().optional(),
  username: z.string(),
  text: helpTextSchema.min(1),
});

export const ownSignupHelpSchema = z.object({
  items: z.array(ownHelpItemSchema).max(100),
});

export type OwnSignupHelp = z.output<typeof ownHelpItemSchema>;
