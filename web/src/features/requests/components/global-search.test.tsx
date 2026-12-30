import { expect, it } from "@jest/globals";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { signInMockSession } from "../../../mocks/handlers.js";
import { renderApp } from "../../../test/render-app.js";
import { nextIndex } from "./global-search.js";

function findBox(): Promise<HTMLElement> {
  return screen.findByRole("combobox", { name: "Search movies and series" });
}

it("moves through the list and back to the typed text", () => {
  expect([-1, 0, 1].map((from) => nextIndex(from, 2, 1))).toEqual([0, 1, -1]);
  expect([-1, 1, 0].map((from) => nextIndex(from, 2, -1))).toEqual([1, 0, -1]);
  expect(nextIndex(-1, 0, 1)).toBe(-1);
});

it("suggests while typing and opens the marked entry with Enter", async () => {
  const user = userEvent.setup();
  signInMockSession();
  const { router } = renderApp();
  const box = await findBox();
  expect(box).toHaveAttribute("aria-expanded", "false");
  await user.type(box, "un");
  const list = await screen.findByRole("listbox", { name: "Suggestions" });
  expect(box).toHaveAttribute("aria-expanded", "true");
  expect(box).toHaveAttribute("aria-controls", list.id);
  const options = within(list).getAllByRole("option");
  expect(options.map((option) => option.textContent)).toEqual([
    expect.stringContaining("Dune (2021) Movie"),
    expect.stringContaining("Unpictured Actor Acting"),
    expect.stringContaining("See all results for “un”"),
  ]);
  expect(
    screen.getByText("2 suggestions. Use the arrow keys to choose."),
  ).toBeInTheDocument();

  await user.keyboard("{ArrowDown}{ArrowDown}");
  expect(box).toHaveFocus();
  expect(box).toHaveAttribute("aria-activedescendant", options[1]?.id);
  expect(options[1]).toHaveAttribute("aria-selected", "true");
  expect(options[0]).toHaveAttribute("aria-selected", "false");
  await user.keyboard("{Enter}");
  expect(router.state.location.pathname).toBe("/people/2");
  expect(box).toHaveValue("");
  expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
});

it("closes on Escape and keeps the text, then searches with Enter", async () => {
  const user = userEvent.setup();
  signInMockSession();
  const { router } = renderApp();
  const box = await findBox();
  await user.type(box, "heat");
  await screen.findByRole("listbox");
  await user.keyboard("{ArrowDown}{Escape}");
  expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
  expect(box).toHaveValue("heat");
  expect(box).not.toHaveAttribute("aria-activedescendant");
  await user.keyboard("{Enter}");
  expect(router.state.location.pathname).toBe("/search");
  expect(router.state.location.search).toBe("?q=heat");
});

it("opens an entry with the pointer and closes when left", async () => {
  const user = userEvent.setup();
  signInMockSession();
  const { router } = renderApp();
  const box = await findBox();
  await user.type(box, "dune");
  await screen.findByRole("listbox");
  await user.tab();
  expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
  await user.type(box, " ");
  await user.click(await screen.findByRole("option", { name: /^D?Dune/ }));
  expect(router.state.location.pathname).toBe("/requests/movies/438631");
});

it("stays quiet for one letter and for no match", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp();
  const box = await findBox();
  await user.type(box, "h");
  await user.type(box, "zzz");
  await waitFor(() => {
    expect(box).toHaveValue("hzzz");
  });
  expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
  expect(box).toHaveAttribute("aria-expanded", "false");
});
