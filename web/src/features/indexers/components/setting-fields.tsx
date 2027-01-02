import type { ReactNode } from "react";
import type { NotePart, SiteSetting } from "../api/indexer-schemas.js";
import { fieldOf } from "./definition-site-input.js";
import { siteFields } from "./site-fields.js";

type SettingFieldsProps = Readonly<{
  formId: string;
  errors: Readonly<Partial<Record<string, string>>>;
  settings: readonly SiteSetting[];
  // What the site has now. Both are empty for a new one.
  values: Readonly<Record<string, string>>;
  stored: readonly string[];
}>;

// The fields that the definition of a site asks for, in its order.
export function SettingFields({
  formId,
  errors,
  settings,
  values,
  stored,
}: SettingFieldsProps): ReactNode {
  return settings.map((setting) => (
    <SettingField
      key={setting.name}
      formId={formId}
      errors={errors}
      setting={setting}
      value={values[setting.name] ?? setting.default ?? ""}
      isStored={stored.includes(setting.name)}
    />
  ));
}

function SettingField({
  formId,
  errors,
  setting,
  value,
  isStored,
}: Readonly<{
  formId: string;
  errors: SettingFieldsProps["errors"];
  setting: SiteSetting;
  value: string;
  isStored: boolean;
}>): ReactNode {
  const { field, after } = siteFields(formId, errors);
  const name = fieldOf(setting.name);
  const props = field(name);
  const label = setting.label === "" ? setting.name : setting.label;
  if (setting.type.startsWith("info")) {
    return setting.note === undefined ? null : (
      <div className="setting-note">
        <p>{label}</p>
        <Note parts={setting.note} />
      </div>
    );
  }
  if (setting.type === "checkbox") {
    return (
      <div className="checkbox-field">
        <label htmlFor={props.id}>
          <input {...props} type="checkbox" defaultChecked={value === "true"} />{" "}
          {label}
        </label>
        {after(name)}
      </div>
    );
  }
  if (setting.type === "select") {
    return (
      <div>
        <label htmlFor={props.id}>{label}</label>
        <select {...props} defaultValue={value}>
          {(setting.options ?? []).map((option) => (
            <option key={option.value} value={option.value}>
              {option.label}
            </option>
          ))}
        </select>
        {after(name)}
      </div>
    );
  }
  return (
    <>
      <div>
        <label htmlFor={props.id}>{label}</label>
        <input
          {...props}
          type={setting.secret ? "password" : "text"}
          autoComplete="off"
          spellCheck={false}
          defaultValue={setting.secret ? undefined : value}
        />
        {after(
          name,
          setting.secret
            ? isStored
              ? "One is stored. Leave this empty to keep it."
              : "From your account at the site."
            : undefined,
        )}
      </div>
      {setting.secret && isStored ? (
        <div className="checkbox-field">
          <label htmlFor={`${props.id}-remove`}>
            <input
              id={`${props.id}-remove`}
              name={`remove.${setting.name}`}
              type="checkbox"
            />{" "}
            Remove the stored value of {label}
          </label>
        </div>
      ) : null}
    </>
  );
}

// The words and links come from outside, so each link says where it leads.
function Note({ parts }: Readonly<{ parts: readonly NotePart[] }>): ReactNode {
  return (
    <p className="setting-note-text">
      {parts.map(({ text, url, host }, index) =>
        url === undefined ? (
          text
        ) : (
          <span key={`${String(index)} ${url}`}>
            <a href={url} target="_blank" rel="noopener noreferrer">
              {text}
            </a>
            {host === undefined || host === text ? null : ` (${host})`}
          </span>
        ),
      )}
    </p>
  );
}
