import type { ReactNode } from "react";
import { OpenServer } from "./open-server.js";

type ServerSignInHelpProps = Readonly<{
  name: string;
  username: string;
  url: string | undefined;
  // Announced where it is the answer to what the person just did.
  announce?: boolean;
}>;

// How to sign in to one server, and the link that leads there.
export function ServerSignInHelp({
  name,
  username,
  url,
  announce = false,
}: ServerSignInHelpProps): ReactNode {
  return (
    <>
      <p role={announce ? "status" : undefined}>
        Sign in to {name} as <strong>{username}</strong> with the password you
        chose.
      </p>
      <OpenServer name={name} url={url} />
    </>
  );
}
