import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, it, vi } from "vitest";
import App from "./App";
import { askNOA } from "./api";
vi.mock("./api", () => ({ askNOA: vi.fn() }));
beforeEach(() => vi.mocked(askNOA).mockReset());

it("renders the upstream answer and exposes its actual specialist delegations", async () => {
  vi.mocked(askNOA).mockResolvedValue({
    final_answer: "### A day in Celestia\n\nVisit the **gardens**.",
    session_id: "session-1",
    communication_chain: [
      {from: "moderator", to: "schedule_agent", query: "Find morning departures"},
      {from: "schedule_agent", to: "moderator", response: "The first train leaves at 06:30."},
    ],
  });
  render(<App />);
  await userEvent.click(screen.getByRole("button", {name: /send to planner/i}));
  expect(await screen.findByRole("heading", {name: "A day in Celestia"})).toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", {name: "Expand"}));
  expect(within(screen.getByRole("dialog", {name: "Your journey, in full"}))
    .getByRole("heading", {name: "A day in Celestia"})).toBeInTheDocument();
  await userEvent.keyboard("{Escape}");
  await userEvent.click(screen.getByRole("tab", {name: /agent collaboration/i}));
  expect(screen.getByText("Find morning departures")).toBeInTheDocument();
  expect(screen.getByText("The first train leaves at 06:30.")).toBeInTheDocument();
  expect(screen.getAllByText("schedule_agent")).toHaveLength(2);
  expect(screen.getByText("Session: session-1")).toBeInTheDocument();
});

it("recovers after an application failure and allows retry", async () => {
  vi.mocked(askNOA).mockRejectedValueOnce(new Error("NOA application unavailable (HTTP 503)"));
  render(<App />);
  await userEvent.click(screen.getByRole("button", {name: /send to planner/i}));
  expect(await screen.findByRole("alert")).toHaveTextContent("503");
  await waitFor(() => expect(screen.getByRole("button", {name: /send to planner/i})).toBeEnabled());
  vi.mocked(askNOA).mockResolvedValueOnce({final_answer: "Your trip is ready."});
  await userEvent.click(screen.getByRole("button", {name: /send to planner/i}));
  expect(await screen.findByText("Your trip is ready.")).toBeInTheDocument();
});

it("shows an empty collaboration view when the moderator answers directly", async () => {
  vi.mocked(askNOA).mockResolvedValue({final_answer: "Hello!", communication_chain: []});
  render(<App />);
  await userEvent.click(screen.getByRole("button", {name: /send to planner/i}));
  await screen.findByText("Hello!");
  await userEvent.click(screen.getByRole("tab", {name: /agent collaboration/i}));
  expect(screen.getByText("No delegations yet")).toBeInTheDocument();
});
