import "@testing-library/jest-dom/jest-globals";
import { afterAll, afterEach, beforeAll } from "@jest/globals";
import { cleanup } from "@testing-library/react";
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
