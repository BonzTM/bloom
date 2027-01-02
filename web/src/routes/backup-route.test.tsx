import { expect, it } from "@jest/globals";
import { screen } from "@testing-library/react";
import { setMockPermissions, signInMockSession } from "../mocks/handlers.js";
import { renderApp } from "../test/render-app.js";

it("offers the backup as one download, and says what is in it", async () => {
  signInMockSession();
  renderApp("/admin/backup");

  expect(
    await screen.findByRole("heading", { name: "Backup", level: 1 }),
  ).toBeVisible();
  const link = screen.getByRole("link", { name: "Download backup" });
  expect(link).toHaveAttribute("href", "/api/v1/backup");
  expect(link).toHaveAttribute("download");
  expect(screen.getByText(/password hashes/)).toBeVisible();
  expect(screen.getByText("BLOOM_SECRET_KEY")).toBeVisible();
});

it("OP-17 refuses the page to an account with only admin.settings", async () => {
  setMockPermissions(["admin.settings"]);
  signInMockSession();
  renderApp("/admin/backup");

  expect(
    await screen.findByRole("heading", { name: "Access denied", level: 1 }),
  ).toBeVisible();
  expect(
    screen.queryByRole("link", { name: "Backup" }),
  ).not.toBeInTheDocument();
});

it("opens the backup for an account that can do nothing else there", async () => {
  setMockPermissions(["admin.backup"]);
  signInMockSession();
  renderApp("/admin");

  expect(
    await screen.findByRole("heading", { name: "Backup", level: 1 }),
  ).toBeVisible();
});
