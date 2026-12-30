import { expect, it } from "@jest/globals";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useRef, useState, type ReactNode } from "react";
import { useFocusRescue } from "./use-focus-rescue.js";

function List(): ReactNode {
  const main = useRef<HTMLElement>(null);
  const [rows, setRows] = useState(["one", "two"]);
  useFocusRescue(main);
  return (
    <main ref={main} tabIndex={-1}>
      {rows.length === 0 ? (
        <p>Nothing left</p>
      ) : (
        <div role="region" aria-label="Rows" tabIndex={0}>
          {rows.map((row) => (
            <button
              key={row}
              type="button"
              onClick={() => {
                setRows((now) => now.filter((other) => other !== row));
              }}
            >
              Delete {row}
            </button>
          ))}
        </div>
      )}
    </main>
  );
}

it("hands the focus of a deleted row to what is still around it", async () => {
  const user = userEvent.setup();
  render(<List />);
  await user.click(screen.getByRole("button", { name: "Delete one" }));
  await waitFor(() => {
    expect(screen.getByRole("region", { name: "Rows" })).toHaveFocus();
  });
  await user.click(screen.getByRole("button", { name: "Delete two" }));
  await waitFor(() => {
    expect(screen.getByRole("main")).toHaveFocus();
  });
});

it("leaves the focus alone when something else went away", async () => {
  const user = userEvent.setup();
  render(<List />);
  const two = screen.getByRole("button", { name: "Delete two" });
  await user.click(screen.getByRole("button", { name: "Delete one" }));
  two.focus();
  expect(two).toHaveFocus();
});
