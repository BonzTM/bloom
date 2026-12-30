import { z } from "zod/v4";

// Wire contract for `/api/v1/media-servers/{id}/sign-in`: whether people sign
// in to Bloom with this server's accounts, and which role a new account gets.
export const mediaServerSignInSchema = z.object({
  enabled: z.boolean(),
  match_usernames: z.boolean(),
  default_role_id: z.string(),
  default_role: z.string(),
  available_roles: z
    .array(
      z.object({
        id: z.uuid(),
        name: z.string().min(1),
        administrative: z.boolean(),
      }),
    )
    .max(100),
});

export type MediaServerSignIn = z.output<typeof mediaServerSignInSchema>;

export const mediaServerSignInInputSchema = z.strictObject({
  enabled: z.boolean(),
  match_usernames: z.boolean(),
  default_role_id: z.union([z.uuid(), z.literal("")]),
});

export type MediaServerSignInInput = z.output<
  typeof mediaServerSignInInputSchema
>;
