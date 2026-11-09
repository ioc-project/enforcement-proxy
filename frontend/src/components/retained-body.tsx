/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { useMemo, useState } from "react";
import { Braces, FileText } from "lucide-react";
import { Button } from "@/components/ui/button";

const jsonTokens =
  /"(?:\\.|[^"\\])*"|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?|true|false|null|[{}[\],:]|\s+/g;

function formatJson(text: string): string | null {
  // Validate only: parsing and reserializing would round large numeric values
  // and discard duplicate keys in retained evidence.
  try {
    JSON.parse(text);
  } catch {
    return null;
  }
  const tokens = text.match(jsonTokens)?.filter((token) => token.trim()) ?? [];
  let depth = 0;
  let length = 0;
  const parts: string[] = [];
  for (let index = 0; index < tokens.length; index++) {
    const token = tokens[index];
    let part = token;
    if (token === "{" || token === "[") {
      depth++;
      if (depth > 64) return null;
      if (tokens[index + 1] !== "}" && tokens[index + 1] !== "]")
        part += `\n${"  ".repeat(depth)}`;
    } else if (token === "}" || token === "]") {
      depth--;
      if (tokens[index - 1] !== "{" && tokens[index - 1] !== "[")
        part = `\n${"  ".repeat(depth)}${token}`;
    } else if (token === ",") part += `\n${"  ".repeat(depth)}`;
    else if (token === ":") part += " ";
    length += part.length;
    if (length > 1_000_000) return null;
    parts.push(part);
  }
  return parts.join("");
}

function HighlightedJson({ text }: { text: string }) {
  const tokens = text.match(jsonTokens) ?? [];
  return tokens.map((token, index) => {
    const color = token.startsWith('"')
      ? tokens[index + 1] === ":" || tokens[index + 2] === ":"
        ? "text-cyan-300"
        : "text-emerald-200"
      : /^-?\d/.test(token)
        ? "text-amber-200"
        : /^(true|false|null)$/.test(token)
          ? "text-violet-300"
          : "text-muted-foreground";
    return (
      <span key={index} className={color}>
        {token}
      </span>
    );
  });
}

export function RetainedBody({
  text,
  base64 = false,
}: {
  text: string;
  base64?: boolean;
}) {
  const formatted = useMemo(
    () => (base64 ? null : formatJson(text)),
    [text, base64],
  );
  const [raw, setRaw] = useState(false);
  const display = formatted !== null && !raw ? formatted : text;
  const Icon = formatted !== null ? Braces : FileText;
  return (
    <section
      aria-label={base64 ? "Retained body (base64)" : "Retained body"}
      className="overflow-hidden rounded-md border bg-[#050c18] normal-case"
    >
      <div className="flex items-center justify-between gap-3 border-b px-3 py-2">
        <span className="inline-flex items-center gap-2 text-xs text-muted-foreground">
          <Icon className="h-3.5 w-3.5" aria-hidden="true" />
          {base64 ? "Base64" : formatted !== null ? "JSON" : "Text"}
        </span>
        {formatted !== null && (
          <div className="flex items-center gap-1 rounded-md bg-muted/30 p-0.5">
            <Button
              type="button"
              variant={raw ? "ghost" : "secondary"}
              size="sm"
              className="h-6 px-2 text-[11px]"
              aria-pressed={!raw}
              onClick={() => setRaw(false)}
            >
              Formatted
            </Button>
            <Button
              type="button"
              variant={raw ? "secondary" : "ghost"}
              size="sm"
              className="h-6 px-2 text-[11px]"
              aria-pressed={raw}
              onClick={() => setRaw(true)}
            >
              Raw
            </Button>
          </div>
        )}
      </div>
      <pre
        tabIndex={0}
        className="max-h-[480px] overflow-auto whitespace-pre-wrap break-all p-4 font-mono text-xs leading-5 text-foreground/85 normal-case focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
      >
        <code>
          {formatted !== null ? <HighlightedJson text={display} /> : display}
        </code>
      </pre>
    </section>
  );
}
