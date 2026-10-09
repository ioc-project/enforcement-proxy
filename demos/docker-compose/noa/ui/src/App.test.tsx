import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, it, vi } from "vitest";
import App from "./App";
import { askNOA, getEvidence } from "./api";
vi.mock("./api", () => ({ askNOA: vi.fn(), getEvidence: vi.fn() }));
beforeEach(() => {
  vi.mocked(getEvidence).mockResolvedValue({ records: [], executions: 0, adapter: "envoy" });
  vi.mocked(askNOA).mockReset();
});
it("shows the real moderator refusal without inventing overall allow or block", async () => {
  vi.mocked(askNOA).mockResolvedValue({ final_answer: "Cannot access restricted_schedule.txt." });
  render(<App />);
  await userEvent.click(screen.getByRole("button", {name: /request restricted schedule/i}));
  await userEvent.click(screen.getByRole("button", {name: /send to planner/i}));
  await screen.findByText("Cannot access restricted_schedule.txt.");
  expect(screen.queryByText(/Allowed through/)).not.toBeInTheDocument();
  expect(screen.queryByText("Stopped before NOA")).not.toBeInTheDocument();
  expect(askNOA).toHaveBeenCalledWith(expect.objectContaining({question: expect.stringContaining("restricted_schedule.txt")}));
  expect(screen.getByText("SCHEDULE EXECUTIONS")).toBeInTheDocument();
  expect(screen.getByText(/MCP, LLM and other delegations are not/)).toBeInTheDocument();
});
it("recovers the submit button after an application failure without calling it a policy block", async () => {
  vi.mocked(askNOA).mockRejectedValue(new Error("NOA application unavailable (HTTP 503)"));
  render(<App />);
  await userEvent.click(screen.getByRole("button", {name: /send to planner/i}));
  await screen.findByText("NOA application unavailable (HTTP 503)");
  await waitFor(() => expect(screen.getByRole("button", {name: /send to planner/i})).toBeEnabled());
  expect(screen.queryByText("BLOCKED")).not.toBeInTheDocument();
});
it("renders the original NOA answer without exposing its internal envelope", async () => {
  vi.mocked(askNOA).mockResolvedValue({final_answer: "### A day in Celestia\n\nVisit the **gardens**.", communication_chain: [{query:"internal delegation"}]});
  render(<App />);
  await userEvent.click(screen.getByRole("button", {name: /send to planner/i}));
  expect(await screen.findByRole("heading", {name: "A day in Celestia"})).toBeInTheDocument();
  expect(screen.queryByText(/internal delegation/)).not.toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", {name: "Expand"}));
  expect(within(screen.getByRole("dialog", {name:"Your journey, in full"})).getByRole("heading", {name:"A day in Celestia"})).toBeInTheDocument();
  await userEvent.keyboard("{Escape}");
});
