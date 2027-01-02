import { http, HttpResponse, type HttpResponseResolver } from "msw";
import {
  backupConfirmationSchema,
  type BackupSchedule,
} from "../features/system/api/system-schemas.js";

type BackupMock = Readonly<{
  jsonApi: (resolver: HttpResponseResolver) => HttpResponseResolver;
  denial: () => Response | undefined;
}>;

const OFF: BackupSchedule = {
  enabled: false,
  overdue: false,
};

let schedule = OFF;

// There is no directory for the daily backup until a test says otherwise.
export function setMockBackupSchedule(next: Partial<BackupSchedule>): void {
  schedule = { ...OFF, enabled: true, ...next };
}

export function resetMockBackupSchedule(): void {
  schedule = OFF;
}

export function createBackupHandlers(mock: BackupMock) {
  return [
    http.get(
      "*/api/v1/backup/schedule",
      mock.jsonApi(() => mock.denial() ?? HttpResponse.json(schedule)),
    ),
    http.post(
      "*/api/v1/backup/schedule/confirm-directory",
      mock.jsonApi(async ({ request }) => {
        const denied = mock.denial();
        if (denied !== undefined) {
          return denied;
        }
        const seen = backupConfirmationSchema.parse(await request.json());
        if (seen.failed_at !== schedule.confirmation?.failed_at) {
          return HttpResponse.json(
            { code: "backup_directory_changed", message: "look at it again" },
            { status: 409 },
          );
        }
        schedule = { ...schedule };
        delete schedule.confirmation;
        return HttpResponse.json(schedule);
      }),
    ),
  ];
}
