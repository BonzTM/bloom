import type {
  IndexerSite,
  IndexerSiteInput,
  SiteFormFields,
  SiteSetting,
} from "../api/indexer-schemas.js";
import { originOf, readCommonFields } from "./site-input.js";

export type DefinitionSiteErrors = Readonly<Partial<Record<string, string>>>;

// The name of the field of a setting, which is also how the server calls it in an error.
export function fieldOf(setting: string): string {
  return `settings.${setting}`;
}

const SECRET_AGAIN =
  "Enter this again. The stored one belongs to the address before.";

// Reads what the operator entered for a site of the list, or says what to correct. Only
// what changed is sent, so that a new default of the definition reaches every site that
// uses the default.
export function readDefinitionSiteInput(
  data: FormData,
  form: SiteFormFields,
  stored: IndexerSite | undefined,
):
  | Readonly<{ input: IndexerSiteInput }>
  | Readonly<{ errors: DefinitionSiteErrors }> {
  const { common, errors: commonErrors } = readCommonFields(data);
  const errors: Partial<Record<string, string>> = { ...commonErrors };
  const before = stored?.definition;
  const isMoved =
    stored !== undefined &&
    originOf(common.address) !== originOf(stored.address);
  const changed: Record<string, string | null> = {};
  for (const setting of form.settings) {
    const value = readSetting(data, setting);
    if (value === undefined) {
      continue;
    }
    if (setting.secret) {
      const isStored = before?.stored_settings.includes(setting.name) === true;
      if (data.get(`remove.${setting.name}`) === "on") {
        changed[setting.name] = null;
      } else if (value !== "") {
        changed[setting.name] = value;
      } else if (isStored && isMoved && errors.address === undefined) {
        errors[fieldOf(setting.name)] = SECRET_AGAIN;
      }
    } else if (
      value !==
      (before?.settings[setting.name] ?? setting.default ?? emptyOf(setting))
    ) {
      changed[setting.name] = value;
    }
  }
  return Object.keys(errors).length > 0
    ? { errors }
    : {
        input: {
          ...common,
          definition_id: form.id,
          definition_checksum: form.definition_checksum,
          settings: changed,
        },
      };
}

// What a field shows when nobody chose anything.
function emptyOf({ type, options }: SiteSetting): string {
  return type === "checkbox"
    ? "false"
    : type === "select"
      ? (options?.[0]?.value ?? "")
      : "";
}

// Undefined is a setting that only shows a text.
function readSetting(
  data: FormData,
  { name, type, secret }: SiteSetting,
): string | undefined {
  const value = data.get(fieldOf(name));
  switch (type) {
    case "checkbox":
      return value === null ? "false" : "true";
    case "select":
    case "text":
    case "password":
      return typeof value !== "string" ? "" : secret ? value : value.trim();
    default:
      return undefined;
  }
}

// What the server says about single fields. Its sentences begin with "must" or "is".
export function definitionSiteServerErrors(
  fields: readonly Readonly<{ field: string; message: string }>[],
): DefinitionSiteErrors {
  return Object.fromEntries(
    fields.map(({ field, message }) => [field, `This ${message}.`]),
  );
}
