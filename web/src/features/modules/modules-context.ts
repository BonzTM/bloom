import { createRequiredContext } from "../../lib/react/required-context.js";
import type { ModulesApi } from "./api/modules-api.js";

const context = createRequiredContext<ModulesApi>("ModulesApi");

export const ModulesApiContext = context.Provider;
export const useModulesApi = context.useValue;
