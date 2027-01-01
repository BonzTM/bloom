import { z } from "zod/v4";

export const MAX_REPORT_TEXT = 2000;
const MAX_CURSOR = 200;

export const problemKindSchema = z.enum([
  "video",
  "audio",
  "subtitles",
  "other",
]);

export type ProblemKind = z.output<typeof problemKindSchema>;

const mediaKindSchema = z.enum(["movie", "series"]);

export const reportIdSchema = z.uuid();
export const reportCursorSchema = z.string().min(1).max(MAX_CURSOR);

export const problemReportSchema = z.object({
  id: reportIdSchema,
  kind: mediaKindSchema,
  provider_id: z.string().regex(/^[1-9][0-9]{0,19}$/),
  title: z.string().min(1),
  season: z.number().int().min(0).optional(),
  episode: z.number().int().min(0).optional(),
  problem: problemKindSchema,
  text: z.string().min(1),
  reporter_username: z.string(),
  is_own: z.boolean(),
  created_at: z.iso.datetime({ offset: true }),
  updated_at: z.iso.datetime({ offset: true }),
  resolved_at: z.iso.datetime({ offset: true }).optional(),
});

export type ProblemReport = z.output<typeof problemReportSchema>;

export const problemCommentSchema = z.object({
  id: z.uuid(),
  author_username: z.string(),
  is_own: z.boolean(),
  text: z.string().min(1),
  created_at: z.iso.datetime({ offset: true }),
});

export const problemReportDetailSchema = problemReportSchema.extend({
  // The newest ones, oldest first. comment_count has all of them.
  comments: z.array(problemCommentSchema).max(200),
  comment_count: z.number().int().min(0),
  can_comment: z.boolean(),
});

export type ProblemReportDetail = z.output<typeof problemReportDetailSchema>;

export const problemReportsPageSchema = z.object({
  items: z.array(problemReportSchema).max(100),
  next_cursor: z.string().max(MAX_CURSOR),
});

export type ProblemReportsPage = z.output<typeof problemReportsPageSchema>;

export const createReportSchema = z.strictObject({
  kind: mediaKindSchema,
  provider_id: z.string().regex(/^[1-9][0-9]{0,19}$/),
  season: z.number().int().min(0).optional(),
  episode: z.number().int().min(0).optional(),
  problem: problemKindSchema,
  text: z.string().trim().min(1).max(MAX_REPORT_TEXT),
});

export type CreateReportInput = z.output<typeof createReportSchema>;
