import { createRequiredContext } from "../../lib/react/required-context.js";
import type { IndexersApi } from "./api/indexers-api.js";

const context = createRequiredContext<IndexersApi>("IndexersApi");

export const IndexersApiContext = context.Provider;
export const useIndexersApi = context.useValue;
