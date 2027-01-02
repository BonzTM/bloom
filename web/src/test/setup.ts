import "@testing-library/jest-dom/jest-globals";
import { afterAll, afterEach, beforeAll } from "@jest/globals";
import { cleanup, configure } from "@testing-library/react";
import {
  resetMockAuthority,
  resetMockCatalog,
  resetMockImports,
  resetMockInvites,
  resetMockMediaServers,
  resetMockNotifications,
  resetMockOwnLinks,
  resetMockRequests,
  resetMockRoleQuotas,
  resetMockSession,
} from "../mocks/handlers.js";
import { resetMockBackupSchedule } from "../mocks/backup-handlers.js";
import { resetMockConnections } from "../mocks/connections-handlers.js";
import { resetMockPeople } from "../mocks/people-handlers.js";
import { resetMockSignupHelp } from "../mocks/signup-help.js";
import { server } from "./server.js";

// The first page of a test file waits for its route, and React then shows the text for loading for
// at least 0.3 s. On a busy machine that took longer than the usual limit of 1 s. The limit stays
// below the 5 s of a whole test, so a page that never comes still fails with what is missing.
configure({ asyncUtilTimeout: 3_000 });

beforeAll(() => {
  server.listen({ onUnhandledFrame: "error" });
});

afterEach(() => {
  cleanup();
  server.resetHandlers();
  resetMockSession();
  resetMockAuthority();
  resetMockMediaServers();
  resetMockInvites();
  resetMockRequests();
  resetMockRoleQuotas();
  resetMockNotifications();
  resetMockImports();
  resetMockCatalog();
  resetMockOwnLinks();
  resetMockPeople();
  resetMockSignupHelp();
  resetMockConnections();
  resetMockBackupSchedule();
});

afterAll(() => {
  server.close();
});
