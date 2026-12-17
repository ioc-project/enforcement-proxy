/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

export type AskInput = { question: string; thread_id: string };
export type Delegation = { from: string; to: string; query?: string; response?: string };
export type Result = {
  final_answer: string;
  session_id?: string | null;
  messages?: unknown[];
  communication_chain?: Delegation[];
};
export async function askNOA(input: AskInput): Promise<Result> {
  const response = await fetch("/api/ask", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ ...input, debugging: false }),
  });
  if (!response.ok)
    throw new Error(`NOA application unavailable (HTTP ${response.status})`);
  if (!response.headers.get("content-type")?.includes("application/json"))
    throw new Error(`Invalid response (HTTP ${response.status})`);
  const result = (await response.json()) as Result;
  if (!result || typeof result.final_answer !== "string")
    throw new Error(`Invalid response (HTTP ${response.status})`);
  return result;
}
