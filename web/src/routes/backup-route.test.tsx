import { expect, it } from "@jest/globals";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { setMockBackupSchedule } from "../mocks/backup-handlers.js";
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

const ago = (hours: number) =>
  new Date(Date.now() - hours * 3_600_000).toISOString();

it("OP-13 says that the daily backup is off", async () => {
  signInMockSession();
  renderApp("/admin/backup");

  expect(await screen.findByText(/The daily backup is off/)).toBeVisible();
  expect(screen.getByText("BLOOM_BACKUP_DIR")).toBeVisible();
});

it("OP-13 says why it fails, next to the last good backup and its age", async () => {
  setMockBackupSchedule({
    last_good: { at: ago(50), bytes: 65_400_000, missing: false },
    overdue: true,
    failure: { reason: "directory_full", at: ago(1), retry_at: ago(-1) },
  });
  signInMockSession();
  renderApp("/admin/backup");

  expect(await screen.findByText(/The directory is full/)).toBeVisible();
  expect(screen.getByText(/Last good backup/)).toHaveTextContent("65.4 MB");
  expect(screen.getByText(/older than two days/)).toBeVisible();
  expect(screen.getByText(/Bloom tries again/)).toBeVisible();
  expect(
    screen.queryByRole("button", { name: "Use this directory" }),
  ).not.toBeInTheDocument();
});

it("shows since when a backup is under way, and one that was cut off", async () => {
  setMockBackupSchedule({ started_at: ago(0.2) });
  signInMockSession();
  const first = renderApp("/admin/backup");
  expect(await screen.findByText(/under way since/)).toBeVisible();
  expect(screen.getByText("There is no backup yet.")).toBeVisible();
  first.unmount();

  setMockBackupSchedule({ failure: { reason: "interrupted", at: ago(1) } });
  renderApp("/admin/backup");
  expect(
    await screen.findByText(/ended before the backup was complete/),
  ).toBeVisible();
});

const exchanged = (failedAt: string) => ({
  last_good: { at: ago(25), bytes: 900, missing: true },
  failure: { reason: "last_file_missing", at: failedAt, retry_at: ago(-1) },
  confirmation: { series: "series", failed_at: failedAt },
});

it("writes into another directory only after the operator confirms it", async () => {
  setMockBackupSchedule(exchanged(ago(1)));
  signInMockSession();
  renderApp("/admin/backup");

  await userEvent.click(
    await screen.findByRole("button", { name: "Use this directory" }),
  );
  expect(
    await screen.findByText(/You confirmed the directory/),
  ).toHaveAttribute("role", "status");
  expect(screen.getByRole("heading", { name: "Daily backup" })).toHaveFocus();
  expect(screen.getByText(/Last good backup/)).toHaveTextContent(
    "you cannot restore it from there",
  );
  expect(
    screen.queryByRole("button", { name: "Use this directory" }),
  ).not.toBeInTheDocument();
});

it("promises no backup in a minute after the next one failed too", async () => {
  setMockBackupSchedule(exchanged(ago(1)));
  signInMockSession();
  const { queryClient } = renderApp("/admin/backup");
  await userEvent.click(
    await screen.findByRole("button", { name: "Use this directory" }),
  );
  await screen.findByText(/You confirmed the directory/);

  setMockBackupSchedule({
    failure: { reason: "directory_full", at: ago(0), retry_at: ago(-1) },
  });
  await queryClient.invalidateQueries();
  expect(await screen.findByText(/The directory is full/)).toBeVisible();
  expect(screen.queryByText(/You confirmed/)).not.toBeInTheDocument();
});

it("does not confirm a later failure from an old page", async () => {
  setMockBackupSchedule(exchanged(ago(30)));
  signInMockSession();
  renderApp("/admin/backup");
  const button = await screen.findByRole("button", {
    name: "Use this directory",
  });
  setMockBackupSchedule(exchanged(ago(1)));
  await userEvent.click(button);

  expect(
    await screen.findByText(/The state has changed since you opened this page/),
  ).toBeVisible();
  expect(screen.getByRole("heading", { name: "Daily backup" })).toHaveFocus();
  expect(screen.queryByText(/You confirmed/)).not.toBeInTheDocument();
});

it("has a sentence for a reason that only a newer server knows", async () => {
  setMockBackupSchedule({ failure: { reason: "something_new" } });
  signInMockSession();
  renderApp("/admin/backup");

  expect(await screen.findByText(/The log of Bloom says why/)).toBeVisible();
});

it("says how many old files stay, next to a good backup", async () => {
  setMockBackupSchedule({
    last_good: { at: ago(2), bytes: 900, missing: false },
    leftover_files: { count: 2, reason: "directory_not_writable" },
  });
  signInMockSession();
  renderApp("/admin/backup");

  expect(
    await screen.findByText(/2 old files could not be removed/),
  ).toHaveTextContent("Bloom may not delete them");
  expect(screen.queryByText(/The last backup failed/)).not.toBeInTheDocument();
});
