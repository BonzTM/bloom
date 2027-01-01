import { createRequiredContext } from "../../lib/react/required-context.js";
import type { ReportsApi } from "./api/reports-api.js";

const context = createRequiredContext<ReportsApi>("ReportsApi");

export const ReportsApiContext = context.Provider;
export const useReportsApi = context.useValue;
