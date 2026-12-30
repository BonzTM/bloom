import type { ReactNode } from "react";

type OpenServerProps = Readonly<{
  name: string;
  // The server's public address; nothing is shown when none is set.
  url: string | undefined;
}>;

// The next step for someone who just got a working sign-in.
export function OpenServer({ name, url }: OpenServerProps): ReactNode {
  if (url === undefined || url === "") {
    return null;
  }
  return (
    <p>
      <a className="btn btn-primary" href={url} rel="noreferrer">
        Open {name}
      </a>
    </p>
  );
}
