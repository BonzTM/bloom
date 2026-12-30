import { useState, type ReactNode } from "react";
import { useLocation } from "react-router-dom";
import { AsyncStatus } from "../components/async-status.js";
import { useAuthApi } from "../features/auth/auth-context.js";
import type {
  LoginInput,
  MediaServerProvider,
} from "../features/auth/api/auth-schemas.js";
import { describeMediaLoginError } from "../features/auth/components/login-errors.js";
import { LoginForm } from "../features/auth/components/login-form.js";
import { describeOidcError } from "../features/auth/components/oidc-errors.js";
import { OidcSignIn } from "../features/auth/components/oidc-sign-in.js";
import {
  useLogin,
  useSession,
  useSignInProviders,
} from "../features/auth/hooks/auth-queries.js";
import { chosenMediaServer } from "./media-sign-in-path.js";
import { safeDestination } from "./safe-destination.js";
import { useRedirectOnce } from "./use-redirect-once.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

export default function LoginRoute(): ReactNode {
  usePageTitle(pageTitle("Sign in"));
  const session = useSession();
  const { login, isPending, reset } = useLogin();
  const location = useLocation();
  const [serverError, setServerError] = useState<unknown>(null);
  const destination = safeDestination(location.state, window.location.origin);
  // The session cache is the single owner of the redirect: a successful login
  // writes the account there and this effect follows. A pending sign-in is
  // never cut short by a stale cached account.
  const signedIn =
    session.data !== undefined && session.data !== null && !isPending;
  useRedirectOnce(signedIn, destination, { replace: true });

  if (session.data === undefined && !session.isError) {
    return <AsyncStatus>Checking sign-in…</AsyncStatus>;
  }
  if (signedIn) {
    return <AsyncStatus>Signed in, taking you back…</AsyncStatus>;
  }
  return (
    <div className="narrow">
      <div className="brand-hero">
        <span className="brand-mark" aria-hidden="true" />
        <h1>Sign in</h1>
        <p>Bloom for your Jellyfin servers.</p>
      </div>
      <OidcFailure search={location.search} />
      <SignInMethods
        returnTo={destination}
        preferredServer={chosenMediaServer(location.search)}
        pending={isPending}
        serverError={serverError}
        onChoose={() => {
          setServerError(null);
        }}
        onSubmit={(input, mediaServerId) => {
          setServerError(null);
          login(input, {
            onError: setServerError,
            onSettled: reset,
            ...(mediaServerId === undefined ? {} : { mediaServerId }),
          });
        }}
      />
    </div>
  );
}

type SignInMethodsProps = Readonly<{
  returnTo: string;
  // The media server a link to this page names. An unknown one is ignored.
  preferredServer: string | null;
  pending: boolean;
  serverError: unknown;
  onChoose: () => void;
  onSubmit: (input: LoginInput, mediaServerId?: string) => void;
}>;

// Without media servers the password form stands alone, below single sign-on
// when there is one. With them the page asks first: the same username may
// exist in several places, so one form for all would guess.
function SignInMethods({
  returnTo,
  preferredServer,
  pending,
  serverError,
  onChoose,
  onSubmit,
}: SignInMethodsProps): ReactNode {
  const providers = useSignInProviders().data?.providers ?? [];
  const servers = providers.filter((p) => p.id === "media_server");
  const [picked, setPicked] = useState<
    MediaServerProvider | "local" | null | undefined
  >(undefined);
  const chosen =
    picked === undefined
      ? (servers.find((p) => p.media_server_id === preferredServer) ?? null)
      : picked;
  function choose(next: MediaServerProvider | "local" | null): void {
    onChoose();
    setPicked(next);
  }
  if (servers.length > 0 && chosen === null) {
    return (
      <SignInChoices
        servers={servers}
        singleSignOn={<SingleSignOn returnTo={returnTo} choice />}
        onChoose={choose}
      />
    );
  }
  const server = chosen === "local" ? null : chosen;
  return (
    <>
      {servers.length === 0 ? <SingleSignOn returnTo={returnTo} /> : null}
      {chosen === null ? null : (
        <h2 className="sign-in-method">
          {server === null
            ? "Bloom account"
            : `Sign in with ${server.display_name}`}
        </h2>
      )}
      <LoginForm
        key={server?.media_server_id ?? "local"}
        pending={pending}
        serverError={serverError}
        {...(server === null
          ? {}
          : {
              describeError: (error: unknown) =>
                describeMediaLoginError(server.display_name, error),
            })}
        onSubmit={(input) => {
          onSubmit(input, server?.media_server_id);
        }}
      />
      {chosen === null ? null : (
        <button
          type="button"
          className="btn-ghost sign-in-back"
          disabled={pending}
          onClick={() => {
            choose(null);
          }}
        >
          Other ways to sign in
        </button>
      )}
    </>
  );
}

function SignInChoices({
  servers,
  singleSignOn,
  onChoose,
}: Readonly<{
  servers: readonly MediaServerProvider[];
  singleSignOn: ReactNode;
  onChoose: (choice: MediaServerProvider | "local") => void;
}>): ReactNode {
  return (
    <section aria-label="Ways to sign in" className="sign-in-choices">
      {servers.map((server) => (
        <button
          key={server.media_server_id}
          type="button"
          className="btn-primary"
          onClick={() => {
            onChoose(server);
          }}
        >
          Sign in with {server.display_name}
        </button>
      ))}
      {singleSignOn}
      <button
        type="button"
        onClick={() => {
          onChoose("local");
        }}
      >
        Bloom account
      </button>
    </section>
  );
}

// The server sends a failed single sign-on back here with `?error=<code>`.
function OidcFailure({ search }: Readonly<{ search: string }>): ReactNode {
  const message = describeOidcError(new URLSearchParams(search).get("error"));
  if (message === undefined) {
    return null;
  }
  return <p role="alert">{message}</p>;
}

// Renders the single sign-on entry when the operator enabled one. A failure
// to load the provider list must never block password sign-in.
function SingleSignOn({
  returnTo,
  choice = false,
}: Readonly<{ returnTo: string; choice?: boolean }>): ReactNode {
  const api = useAuthApi();
  const providers = useSignInProviders();
  const oidc = providers.data?.providers.find((p) => p.id === "oidc");
  if (oidc === undefined) {
    return null;
  }
  return (
    <OidcSignIn
      provider={oidc}
      startUrl={api.oidcStartUrl()}
      returnTo={returnTo}
      choice={choice}
    />
  );
}
