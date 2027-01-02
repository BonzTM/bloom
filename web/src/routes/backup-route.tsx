import type { ReactNode } from "react";
import { PageHead } from "../components/create-flow.js";
import { useSession } from "../features/auth/hooks/auth-queries.js";
import { BACKUP_PATH } from "../features/system/backup-path.js";
import { BackupScheduleCard } from "../features/system/components/backup-schedule.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

export default function BackupRoute(): ReactNode {
  usePageTitle(pageTitle("Backup"));
  const accountId = useSession().data?.account.id;
  return (
    <>
      <PageHead
        title="Backup"
        intro="Every record of Bloom in one file, as it is at this moment."
      />
      <section aria-labelledby="download-heading" className="card">
        <h2 id="download-heading">Download a backup</h2>
        <p>
          <strong>Keep the file as safe as a password.</strong> Anyone who has
          it can read names, email addresses, watch history, password hashes,
          and sign-in sessions. Only stored credentials are encrypted.
        </p>
        <p>
          The file does not have <code>BLOOM_SECRET_KEY</code>. Without that
          key, nobody can restore it. Keep both, in different places.
        </p>
        <p>
          <a className="btn btn-primary" href={BACKUP_PATH} download>
            Download backup
          </a>
        </p>
        <p>
          The download is complete when your browser says so. To restore the
          file, use the command <code>bloom restore</code>. It makes a new
          database.
        </p>
      </section>
      {accountId === undefined ? null : (
        <BackupScheduleCard key={accountId} accountId={accountId} />
      )}
    </>
  );
}
