import { createRequiredContext } from "../../lib/react/required-context.js";
import type { DownloadsApi } from "./api/downloads-api.js";

const context = createRequiredContext<DownloadsApi>("DownloadsApi");

export const DownloadsApiContext = context.Provider;
export const useDownloadsApi = context.useValue;
