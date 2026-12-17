/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { useState } from "react";
import Markdown from "react-markdown";
import { Check, Copy, Maximize2, Sparkles } from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";

function responseText(raw: string) {
  try {
    const value = JSON.parse(raw);
    if (typeof value === "string") return value;
    for (const key of [
      "final_answer",
      "answer",
      "response",
      "output",
      "result",
    ]) {
      if (typeof value?.[key] === "string") return value[key];
    }
    return JSON.stringify(value, null, 2);
  } catch {
    return raw;
  }
}

function Itinerary({ text }: { text: string }) {
  return (
    <div className="itinerary-text">
      <Markdown
        skipHtml
        components={{
          img: () => null,
          h1: ({ children }) => <h3>{children}</h3>,
          h2: ({ children }) => <h3>{children}</h3>,
          h3: ({ children }) => <h3>{children}</h3>,
          h4: ({ children }) => <h4>{children}</h4>,
        }}
      >
        {text}
      </Markdown>
    </div>
  );
}

export function JourneyAnswer({ raw }: { raw: string }) {
  const text = responseText(raw);
  const [copyState, setCopyState] = useState<"idle" | "copied" | "failed">(
    "idle",
  );
  async function copy() {
    try {
      await navigator.clipboard.writeText(text);
      setCopyState("copied");
    } catch {
      setCopyState("failed");
    }
  }
  return (
    <Dialog>
      <div className="journey-answer">
        <div className="answer-toolbar">
          <span className="answer-author">
            <Sparkles size={14} /> Planned by NOA
          </span>
          <div className="answer-actions">
            <Button
              variant="ghost"
              size="sm"
              onClick={() => void copy()}
              aria-label="Copy itinerary"
            >
              {copyState === "copied" ? <Check /> : <Copy />}
              {copyState === "copied" ? "Copied" : "Copy"}
            </Button>
            <DialogTrigger asChild>
              <Button variant="outline" size="sm">
                <Maximize2 /> Expand
              </Button>
            </DialogTrigger>
          </div>
        </div>
        {copyState === "failed" && (
          <p role="status" className="copy-error">
            Could not copy. You can select the itinerary text instead.
          </p>
        )}
        <div
          className="answer-scroll"
          tabIndex={0}
          role="region"
          aria-label="NOA itinerary"
        >
          <Itinerary text={text} />
          <p className="answer-end">
            <span /> End of itinerary <span />
          </p>
        </div>
      </div>
      <DialogContent className="journey-dialog">
        <DialogHeader className="journey-dialog-header">
          <DialogTitle>Your journey, in full</DialogTitle>
          <DialogDescription>
            The itinerary returned by NOA for this request.
          </DialogDescription>
        </DialogHeader>
        <div className="journey-dialog-scroll" tabIndex={0}>
          <Itinerary text={text} />
        </div>
      </DialogContent>
    </Dialog>
  );
}
