/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { afterEach, expect, it, vi } from "vitest";
import { askNOA } from "./api";
afterEach(() => vi.unstubAllGlobals());

it("sends the upstream request and preserves its answer, session and chain", async () => {
  const result = {final_answer: "Take the morning train.", session_id: "session-1",
    communication_chain: [{from:"moderator", to:"schedule_agent", query:"Find departures"}]};
  const fetcher = vi.fn().mockResolvedValue(new Response(JSON.stringify(result),
    {status:200, headers:{"content-type":"application/json"}}));
  vi.stubGlobal("fetch", fetcher);
  expect(await askNOA({question:"A day in Celestia", thread_id:"request-1"})).toEqual(result);
  expect(fetcher.mock.calls[0][0]).toBe("/api/ask");
  expect(JSON.parse(fetcher.mock.calls[0][1].body))
    .toEqual({question:"A day in Celestia", thread_id:"request-1", debugging:false});
});

it.each([502, 503])("reports HTTP %s as an application error", async (status) => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response("Unavailable", {status})));
  await expect(askNOA({question:"Hello", thread_id:"request-1"})).rejects.toThrow(String(status));
});

it.each([null, {}, {final_answer:42}])("rejects malformed responses: %j", async (payload) => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(JSON.stringify(payload),
    {status:200, headers:{"content-type":"application/json"}})));
  await expect(askNOA({question:"Hello", thread_id:"request-1"})).rejects.toThrow("Invalid response");
});
