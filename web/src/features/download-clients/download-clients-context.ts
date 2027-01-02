import { createRequiredContext } from "../../lib/react/required-context.js";
import type { DownloadClientsApi } from "./api/download-clients-api.js";

const context = createRequiredContext<DownloadClientsApi>("DownloadClientsApi");

export const DownloadClientsApiContext = context.Provider;
export const useDownloadClientsApi = context.useValue;
