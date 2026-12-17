/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, it, vi } from "vitest";
import App from "./App";
import { askNOA } from "./api";
vi.mock("./api", () => ({ askNOA: vi.fn() }));
beforeEach(() => vi.mocked(askNOA).mockReset());
async function choose(label: string, value: string) {
  const trigger = screen.getByRole("combobox", {name: label});
  trigger.focus();
  await userEvent.keyboard(value[0]);
  await waitFor(() => expect(trigger).toHaveTextContent(value));
}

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
  await userEvent.click(screen.getByRole("button", {name: /plan my trip/i}));
  expect(await screen.findByRole("heading", {name: "A day in Celestia"})).toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", {name: "Expand"}));
  expect(within(screen.getByRole("dialog", {name: "Your journey, in full"}))
    .getByRole("heading", {name: "A day in Celestia"})).toBeInTheDocument();
  await userEvent.keyboard("{Escape}");
  await waitFor(() => expect(screen.getByRole("button", {name: "Expand"})).toHaveFocus());
  await userEvent.click(screen.getByRole("tab", {name: /agent collaboration/i}));
  expect(screen.getByText("Find morning departures")).toBeInTheDocument();
  expect(screen.getByText("The first train leaves at 06:30.")).toBeInTheDocument();
  expect(screen.getAllByText("schedule_agent")).toHaveLength(2);
  expect(screen.getByText("Session: session-1")).toBeInTheDocument();
});

it("recovers after an application failure and allows retry", async () => {
  vi.mocked(askNOA).mockRejectedValueOnce(new Error("NOA application unavailable (HTTP 503)"));
  render(<App />);
  await userEvent.click(screen.getByRole("button", {name: /plan my trip/i}));
  expect(await screen.findByRole("alert")).toHaveTextContent("503");
  await waitFor(() => expect(screen.getByRole("button", {name: /plan my trip/i})).toBeEnabled());
  vi.mocked(askNOA).mockResolvedValueOnce({final_answer: "Your trip is ready."});
  await userEvent.click(screen.getByRole("button", {name: /plan my trip/i}));
  expect(await screen.findByText("Your trip is ready.")).toBeInTheDocument();
});

it("shows an empty collaboration view when the moderator answers directly", async () => {
  vi.mocked(askNOA).mockResolvedValue({final_answer: "Hello!", communication_chain: []});
  render(<App />);
  await userEvent.click(screen.getByRole("button", {name: /plan my trip/i}));
  await screen.findByText("Hello!");
  await userEvent.click(screen.getByRole("tab", {name: /agent collaboration/i}));
  expect(screen.getByText("No delegations yet")).toBeInTheDocument();
});


it("submits the selected route, time and notes to the real API contract", async () => {
  vi.mocked(askNOA).mockResolvedValue({final_answer: "Route options."});
  render(<App />);
  await choose("From", "Verdantia");
  await choose("To", "Celestia");
  await choose("Preferred departure", "Afternoon");
  await userEvent.type(screen.getByLabelText(/Anything else/i), "Prefer fewer changes.");
  await userEvent.click(screen.getByRole("button", {name: "Compare routes"}));
  await userEvent.click(screen.getByRole("button", {name: /plan my trip/i}));
  await waitFor(() => expect(askNOA).toHaveBeenCalledOnce());
  const request = vi.mocked(askNOA).mock.calls[0][0];
  expect(request.question).toContain("from Verdantia to Celestia");
  expect(request.question).toContain("Afternoon");
  expect(request.question).toContain("Compare");
  expect(request.question).toContain("Prefer fewer changes.");
  expect(request.thread_id).toMatch(/^noa-/);
});

it("swaps cities and prevents a trip with the same origin and destination", async () => {
  render(<App />);
  await userEvent.click(screen.getByRole("button", {name: "Swap origin and destination"}));
  expect(screen.getByRole("combobox", {name: "From"})).toHaveTextContent("Luminos");
  expect(screen.getByRole("combobox", {name: "To"})).toHaveTextContent("Celestia");
  await choose("To", "Luminos");
  expect(screen.getByRole("button", {name: /plan my trip/i})).toBeDisabled();
  expect(screen.getByText(/Choose two different cities/i)).toBeInTheDocument();
  expect(askNOA).not.toHaveBeenCalled();
});

it("disables inputs while planning and resets the journey for a new trip", async () => {
  let finish!: (value: {final_answer: string}) => void;
  vi.mocked(askNOA).mockReturnValue(new Promise(resolve => { finish = resolve; }));
  render(<App />);
  await userEvent.click(screen.getByRole("button", {name: /plan my trip/i}));
  expect(screen.getByLabelText("From")).toBeDisabled();
  expect(screen.getByRole("button", {name: /planning your journey/i})).toBeDisabled();
  finish({final_answer: "Your trip is ready."});
  await screen.findByText("Your trip is ready.");
  await userEvent.click(screen.getByRole("button", {name: /new trip/i}));
  expect(screen.queryByText("Your trip is ready.")).not.toBeInTheDocument();
  expect(screen.getByRole("button", {name: /plan my trip/i})).toBeEnabled();
});


it("supports keyboard typeahead without moving focus from the select", async () => {
  render(<App />);
  await choose("From", "Verdantia");
  expect(screen.getByRole("combobox", {name: "From"})).toHaveFocus();
});

it("expands advanced request settings without submitting a trip", async () => {
  render(<App />);
  const trigger = screen.getByRole("button", {name: "Advanced"});
  expect(trigger).toHaveAttribute("aria-expanded", "false");
  await userEvent.click(trigger);
  expect(trigger).toHaveAttribute("aria-expanded", "true");
  expect(screen.getByLabelText("Request ID")).toBeVisible();
  expect(askNOA).not.toHaveBeenCalled();
});


it("updates the route preview before submitting a trip", async () => {
  render(<App />);
  const preview = screen.getByRole("group", {name: "Selected route"});
  expect(within(preview).getByText("Celestia")).toBeInTheDocument();
  await choose("From", "Verdantia");
  expect(within(preview).getByText("Verdantia")).toBeInTheDocument();
  expect(within(preview).queryByText("Celestia")).not.toBeInTheDocument();
  expect(askNOA).not.toHaveBeenCalled();
});
