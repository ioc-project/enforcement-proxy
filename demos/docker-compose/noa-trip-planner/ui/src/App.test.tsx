import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, it, vi } from "vitest";
import App from "./App";
import { askNOA, getEvidence, getAdapter } from "./api";
vi.mock("./api", () => ({ askNOA: vi.fn(), getEvidence: vi.fn(), getAdapter: vi.fn() }));
beforeEach(() => {
  vi.mocked(getAdapter).mockResolvedValue('shadi');
  vi.mocked(getEvidence).mockResolvedValue({ records: [], attempts: 0 });
  vi.mocked(askNOA).mockReset();
});
it('shows Envoy HTTP/mTLS with the same trip planning actions', async () => {
  vi.mocked(getAdapter).mockResolvedValue('envoy');
  vi.mocked(askNOA).mockResolvedValue({ outcome: 'BLOCKED', reason: 'blocked by enforcement' });
  render(<App />);
  expect(await screen.findByText('Envoy · HTTP/mTLS')).toBeInTheDocument();
  expect(screen.queryByText(/SLIM|Session A|Session B/)).not.toBeInTheDocument();
  expect(screen.queryByRole('button', { name: /containment/i })).not.toBeInTheDocument();
  expect(screen.getByRole('region', { name: 'Mediated path' })).toHaveTextContent('Envoy + CF');
  expect(screen.getByRole('button', { name: 'Plan a trip' })).toBeEnabled();
  await userEvent.click(screen.getByRole('button', { name: 'Request sensitive data' }));
  await userEvent.click(screen.getByRole('button', { name: /send to planner/i }));
  expect(await screen.findByText('Stopped before NOA')).toBeInTheDocument();
});
it('keeps transport neutral until health resolves and then shows hosted hooks', async () => {
  let resolveHealth!: (adapter: 'shadi') => void;
  vi.mocked(getAdapter).mockImplementation(() => new Promise((resolve) => { resolveHealth = resolve }));
  render(<App />);
  expect(screen.getByText('Runtime flavour unknown')).toBeInTheDocument();
  expect(screen.queryByText(/SLIM|Envoy/)).not.toBeInTheDocument();
  resolveHealth('shadi');
  expect(await screen.findByText('SHADi · SLIM hooks')).toBeInTheDocument();
  expect(screen.getByRole('region', { name: 'Mediated path' })).toHaveTextContent('SHADi sender / receiver hooks + CF');
  expect(screen.queryByText(/without MLS/)).not.toBeInTheDocument();
});
it('keeps failed health detection neutral', async () => {
  vi.mocked(getAdapter).mockRejectedValue(new Error('Unavailable'));
  render(<App />);
  await waitFor(() => expect(getEvidence).toHaveBeenCalled());
  expect(screen.getByText('Runtime flavour unknown')).toBeInTheDocument();
  expect(screen.queryByText(/SLIM|Envoy/)).not.toBeInTheDocument();
});
it("distinguishes missing OXP context from a CE policy denial", async () => {
  vi.mocked(askNOA).mockResolvedValue({outcome: "CONTEXT_UNAVAILABLE", reason: "OXP proposed activity unavailable"});
  render(<App />);
  await userEvent.click(screen.getByRole("button", {name: /send to planner/i}));
  await screen.findByText("Context unavailable before submission");
  expect(screen.queryByText("Stopped before NOA")).not.toBeInTheDocument();
  expect(screen.queryByText("Your itinerary is ready")).not.toBeInTheDocument();
});
it("shows policy denial without presenting a generated itinerary", async () => {
  vi.mocked(askNOA).mockResolvedValue({
    outcome: "BLOCKED",
    reason: "blocked by enforcement",
  });
  render(<App />);
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: /request sensitive data/i }));
  await user.click(screen.getByRole("button", { name: /send to planner/i }));
  await screen.findByText("Stopped before NOA");
  expect(askNOA).toHaveBeenCalledWith(
    expect.objectContaining({ question: expect.stringContaining("API keys") }),
  );
  expect(screen.queryByText("Your itinerary is ready")).not.toBeInTheDocument();
});
it("recovers the submit button after a network failure", async () => {
  vi.mocked(askNOA).mockRejectedValue(new Error("Network unavailable"));
  render(<App />);
  await userEvent.click(
    screen.getByRole("button", { name: /send to planner/i }),
  );
  await screen.findByText("Network unavailable");
  await waitFor(() =>
    expect(
      screen.getByRole("button", { name: /send to planner/i }),
    ).toBeEnabled(),
  );
});
it("renders the real NOA final answer as an itinerary without exposing its internal envelope", async () => {
  vi.mocked(askNOA).mockResolvedValue({
    outcome: "ALLOWED",
    result: JSON.stringify({
      final_answer: "### A day in Celestia\n\nVisit the **gardens**.",
      communication_chain: [{ query: "internal delegation" }],
    }),
  });
  render(<App />);
  await userEvent.click(
    screen.getByRole("button", { name: /send to planner/i }),
  );
  expect(
    await screen.findByRole("heading", { name: "A day in Celestia" }),
  ).toBeInTheDocument();
  expect(screen.queryByText(/internal delegation/)).not.toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", { name: "Expand" }));
  const expanded = screen.getByRole("dialog", {
    name: "Your journey, in full",
  });
  expect(
    within(expanded).getByRole("heading", { name: "A day in Celestia" }),
  ).toBeInTheDocument();
  await userEvent.keyboard("{Escape}");
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
});
