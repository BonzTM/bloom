import { useEffect, useRef, type ReactNode } from "react";
import { useLocation, useNavigate, useParams } from "react-router-dom";
import { z } from "zod/v4";
import { publicUrlSchema } from "../features/media-servers/api/media-servers-schemas.js";
import { OpenServer } from "../features/media-servers/components/open-server.js";
import { AsyncStatus } from "../components/async-status.js";
import { RESET_CODE_PATTERN } from "../features/people/api/password-reset-schemas.js";
import { NewPasswordForm } from "../features/people/components/new-password-form.js";
import { describeResetError } from "../features/people/components/people-errors.js";
import {
  usePasswordResetPreview,
  useRedeemPasswordReset,
} from "../features/people/hooks/password-reset.js";
import { RetryButton } from "../features/requests/components/list-states.js";
import { ApiError } from "../lib/api/errors.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

export const RESET_DONE_PATH = "/reset/done";

// The public page a reset link opens. No sign-in is involved: the password
// belongs to the media server, not to Bloom.
export default function PasswordResetRoute(): ReactNode {
  usePageTitle(pageTitle("New password"));
  const { code = "" } = useParams();
  if (code === "done") {
    return <Done />;
  }
  if (!RESET_CODE_PATTERN.test(code)) {
    return <Invalid />;
  }
  return <ResetPage key={code} code={code} />;
}

function ResetPage({ code }: Readonly<{ code: string }>): ReactNode {
  const navigate = useNavigate();
  const preview = usePasswordResetPreview(code);
  const redeem = useRedeemPasswordReset(code, () => {
    // The code has done its job: it leaves the address bar with the page.
    void navigate(RESET_DONE_PATH, {
      replace: true,
      state: {
        server: {
          name: preview.data?.media_server_name,
          url: preview.data?.media_server_url,
        },
      },
    });
  });
  if (isNotFound(redeem.error) || isNotFound(preview.error)) {
    return <Invalid />;
  }
  if (preview.data === undefined) {
    return preview.isError ? (
      <div className="narrow">
        <h1>New password</h1>
        <AsyncStatus kind="alert">
          {describeResetError(preview.error)}
        </AsyncStatus>
        <RetryButton retrying={preview.isFetching} onRetry={preview.refetch} />
      </div>
    ) : (
      <AsyncStatus>Checking your link…</AsyncStatus>
    );
  }
  return (
    <div className="narrow">
      <h1>Choose a new password</h1>
      <p>
        This sets the password of <strong>{preview.data.username}</strong> on{" "}
        {preview.data.media_server_name} and signs out every device using it.
        Bloom does not keep the password.
      </p>
      <NewPasswordForm
        preview={preview.data}
        pending={redeem.isPending}
        failure={describeResetError(redeem.error)}
        onSubmit={redeem.redeem}
      />
    </div>
  );
}

function isNotFound(error: unknown): boolean {
  return error instanceof ApiError && error.status === 404;
}

// Where to sign in travels in router state; a reload or a bookmark without it
// still gets a truthful, if plainer, page.
const doneStateSchema = z.object({
  server: z.object({
    name: z.string().min(1),
    url: publicUrlSchema.optional(),
  }),
});

function Done(): ReactNode {
  const location = useLocation();
  const state = doneStateSchema.safeParse(location.state);
  const server = state.success ? state.data.server : undefined;
  return (
    <div className="narrow">
      <h1>Your password is changed</h1>
      <p role="status">
        Sign in to {server?.name ?? "your media server"} with the new password.
        The link no longer works.
      </p>
      {server === undefined ? null : (
        <OpenServer name={server.name} url={server.url} />
      )}
    </div>
  );
}

// This page can replace a focused form mid-flow, so it takes focus itself.
function Invalid(): ReactNode {
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    heading.current?.focus();
  }, []);
  return (
    <div className="narrow">
      <h1 tabIndex={-1} ref={heading}>
        Link not available
      </h1>
      <p role="alert">
        This password link is not valid, has expired, or has already been used.
      </p>
      <p>Ask the person who sent it for a new one.</p>
    </div>
  );
}
