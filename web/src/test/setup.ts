import "@testing-library/jest-dom/jest-globals";
import { afterAll, afterEach, beforeAll } from "@jest/globals";
import { cleanup } from "@testing-library/react";
import {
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
import { resetMockPeople } from "../mocks/people-handlers.js";
import { server } from "./server.js";

beforeAll(() => {
  server.listen({ onUnhandledFrame: "error" });
});

afterEach(() => {
  cleanup();
  server.resetHandlers();
  resetMockSession();
  resetMockMediaServers();
  resetMockInvites();
  resetMockRequests();
  resetMockRoleQuotas();
  resetMockNotifications();
  resetMockImports();
  resetMockCatalog();
  resetMockOwnLinks();
  resetMockPeople();
});

afterAll(() => {
  server.close();
});
