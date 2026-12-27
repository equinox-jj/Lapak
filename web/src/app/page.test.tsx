import { render, screen } from "@testing-library/react";
import { expect, test } from "vitest";
import HomePage from "./page";

test("home page renders", () => {
  render(<HomePage />);
  expect(screen.getByRole("heading", { name: "Lapak" })).toBeTruthy();
});
