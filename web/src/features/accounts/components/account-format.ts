import type {
  AdminAccount,
  AccountRoleAssignment,
  SignInMethod,
} from "../api/accounts-schemas.js";

export function signInMethodLabel(method: SignInMethod): string {
  switch (method) {
    case "local":
      return "Password";
    case "oidc":
      return "Single sign-on";
    case "both":
      return "Password and single sign-on";
    case "media_server":
      return "Media server";
    case "none":
      return "Nothing yet";
  }
}

// "admin, viewer (SSO)": manual assignments plain, provider-managed marked.
export function rolesLabel(roles: readonly AccountRoleAssignment[]): string {
  if (roles.length === 0) {
    return "None";
  }
  return roles
    .map((role) => (role.source === "oidc" ? `${role.name} (SSO)` : role.name))
    .join(", ");
}

export function formatCreated(createdAt: string): string {
  return createdAt.slice(0, 10);
}

const METHOD_LABELS: Readonly<
  Record<AdminAccount["sign_in_methods"][number], string>
> = {
  local: "Bloom password",
  oidc: "Single sign-on",
  media_server: "Media server",
};

export function signInMethodsLabel(
  methods: AdminAccount["sign_in_methods"],
): string {
  return methods.length === 0
    ? "Nothing yet"
    : methods.map((method) => METHOD_LABELS[method]).join(", ");
}

// Order matters: Edge and Opera also say Chrome, Chrome also says Safari, and
// Android also says Linux.
const BROWSERS = [
  ["Edg/", "Edge"],
  ["OPR/", "Opera"],
  ["Firefox/", "Firefox"],
  ["Chrome/", "Chrome"],
  ["Safari/", "Safari"],
] as const;
const SYSTEMS = [
  ["Android", "Android"],
  ["iPhone", "iPhone"],
  ["iPad", "iPad"],
  ["Windows", "Windows"],
  ["Mac OS X", "macOS"],
  ["Linux", "Linux"],
] as const;

// "Firefox on Linux" from a user agent, or the start of what it said.
export function browserLabel(userAgent: string): string {
  const find = (names: readonly (readonly [string, string])[]) =>
    names.find(([mark]) => userAgent.includes(mark))?.[1];
  const browser = find(BROWSERS);
  const system = find(SYSTEMS);
  if (browser === undefined) {
    return userAgent === "" ? "Unknown browser" : userAgent.slice(0, 60);
  }
  return system === undefined ? browser : `${browser} on ${system}`;
}
