import { afterEach, beforeEach, expect, it, jest } from "@jest/globals";
import { act, render, screen } from "@testing-library/react";
import { When } from "./when.js";

const START = Date.parse("2027-01-01T12:00:00Z");

beforeEach(() => {
  jest.useFakeTimers({ now: START });
});

afterEach(() => {
  jest.useRealTimers();
});

function at(seconds: number): string {
  return new Date(START + seconds * 1000).toISOString();
}

// The page moves its times once a minute. What was made since then is not in the future.
it.each([
  ["made since the last minute", 20, 20, "just now"],
  ["made by a server whose clock is a little ahead", 20, 23, "just now"],
  ["still to come", 20, 50, "in a moment"],
  ["made before the page opened", 20, -30, "just now"],
])("says when something was %s", (_, passed, seconds, want) => {
  const page = render(<When at={at(-600)} />);
  act(() => {
    jest.advanceTimersByTime(passed * 1000);
  });
  page.rerender(
    <>
      <When at={at(-600)} />
      <When at={at(seconds)} />
    </>,
  );
  expect(screen.getByText("10 min ago")).toBeVisible();
  expect(screen.getByText(want)).toBeVisible();
});

it("moves on from a fresh time with the next minute", () => {
  render(<When at={at(-600)} />);
  act(() => {
    jest.advanceTimersByTime(20_000);
  });
  render(<When at={at(20)} />);
  expect(screen.getByText("just now")).toBeVisible();
  act(() => {
    jest.advanceTimersByTime(100_000);
  });
  expect(screen.getByText("1 min ago")).toBeVisible();
});
