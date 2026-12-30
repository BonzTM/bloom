import { createRequiredContext } from "../../lib/react/required-context.js";
import type { PeopleApi } from "./api/people-api.js";

const context = createRequiredContext<PeopleApi>("PeopleApi");

export const PeopleApiContext = context.Provider;
export const usePeopleApi = context.useValue;
