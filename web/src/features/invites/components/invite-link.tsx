import type { ReactNode } from "react";
import { OneTimeLink } from "../../people/components/one-time-link.js";
import type { CreatedInvite } from "../api/invites-schemas.js";
import { QrCode } from "./qr-code.js";

type InviteLinkProps = Readonly<{
  created: CreatedInvite;
  origin: string;
  onDismiss: () => void;
}>;

export function InviteLink({
  created,
  origin,
  onDismiss,
}: InviteLinkProps): ReactNode {
  const link = `${origin}${created.accept_path}`;
  const { label } = created.invite;
  return (
    <OneTimeLink
      heading={`Invite ${label} is ready`}
      link={link}
      onDismiss={onDismiss}
    >
      <p>
        Share this link now. It is shown once and cannot be recovered later.
      </p>
      <p>
        <code>{link}</code>
      </p>
      <QrCode text={link} label={`QR code for the ${label} invite`} />
    </OneTimeLink>
  );
}
