import { z } from "zod/v4";
import { publicUrlSchema } from "../../media-servers/api/media-servers-schemas.js";

// Wire contract for the operator's `PasswordResetLink` and the public
// `/api/v1/password-reset/{code}` routes in api/openapi.yaml.
export const RESET_CODE_PATTERN = /^[A-Z2-7]{26}$/u;

export const resetCodeSchema = z.string().regex(RESET_CODE_PATTERN);

export const passwordResetLinkSchema = z.object({
  reset_path: z.string().regex(/^\/reset\/[A-Z2-7]{26}$/u),
  expires_at: z.iso.datetime({ offset: true }),
});

export type PasswordResetLink = z.output<typeof passwordResetLinkSchema>;

export const passwordResetPreviewSchema = z.object({
  media_server_name: z.string().min(1),
  media_server_url: publicUrlSchema.optional(),
  username: z.string().min(1),
  password_rule: z.string().min(1),
});

export type PasswordResetPreview = z.output<typeof passwordResetPreviewSchema>;

export const newPasswordSchema = z
  .string()
  .min(15, "Use at least 15 characters.")
  .max(1024, "Use at most 1024 characters.");
