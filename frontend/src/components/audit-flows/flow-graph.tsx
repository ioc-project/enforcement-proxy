/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { useEffect, useMemo, useState } from "react";
import ELK, { type ElkNode } from "elkjs/lib/elk.bundled.js";
import { Bot, Workflow } from "lucide-react";
import {
  Background,
  applyNodeChanges,
  BackgroundVariant,
  BaseEdge,
  Controls,
  EdgeLabelRenderer,
  getBezierPath,
  Handle,
  MiniMap,
  Panel,
  Position,
  ReactFlow,
  ReactFlowProvider,
  useReactFlow,
  type Edge,
  type EdgeProps,
  type Node,
  type NodeProps,
} from "@xyflow/react";
import "@xyflow/react/dist/style.css";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Badge } from "@/components/ui/badge";
import {
  Accordion,
  AccordionItem,
  AccordionTrigger,
  AccordionContent,
} from "@/components/ui/accordion";
import { outcomeCounters } from "@/components/audit-flows/flow-overview-card";
import { AgentPair } from "@/components/audit-flows/agent-pair";
import { cn } from "@/lib/utils";
import { formatCount } from "@/types/api/audit";
import type { AuditFlowConnection } from "@/types/api/audit-flow";

type AgentNode = Node<{
  label: string;
  outgoing: number;
  incoming: number;
  blocked: number;
  unknown: boolean;
  width: number;
  height: number;
}>;
type ConnectionEdge = Edge<{
  connection: AuditFlowConnection;
  color: string;
  labelWidth: number;
  labelHeight: number;
  curve?: "parallel" | "detour" | "loop";
  offset?: number;
  detourY?: number;
}>;
const nodeTypes = { agent: Agent };
const edgeTypes = { connection: Connection };
const elk = new ELK();
const protocolColor = (protocol?: string) =>
  protocol?.toLowerCase() === "a2a"
    ? "#a78bfa"
    : protocol?.toLowerCase() === "mcp"
      ? "#22d3ee"
      : "#94a3b8";

const upstreamCounters = [
  {
    key: "upstreamNotCalled",
    label: "Not called",
    style: "border-amber-400/25 bg-amber-400/5 text-amber-200",
  },
  {
    key: "upstreamAttempted",
    label: "Attempted",
    style: "border-sky-400/25 bg-sky-400/5 text-sky-200",
  },
  {
    key: "upstreamCompleted",
    label: "Completed",
    style: "border-emerald-400/25 bg-emerald-400/5 text-emerald-200",
  },
  {
    key: "upstreamUnspecified",
    label: "Unspecified",
    style: "text-muted-foreground",
  },
] as const;

function LegendLine({
  label,
  color,
  dashed = false,
  raw = false,
}: {
  label: string;
  color: string;
  dashed?: boolean;
  raw?: boolean;
}) {
  return (
    <span className="inline-flex items-center gap-1.5 text-[11px] text-foreground/70">
      <svg width="18" height="8" aria-hidden="true">
        <line
          x1="1"
          y1="4"
          x2="17"
          y2="4"
          stroke={color}
          strokeWidth="2"
          strokeDasharray={dashed ? "4 3" : undefined}
        />
      </svg>
      <span className={raw ? "normal-case" : undefined}>{label}</span>
    </span>
  );
}

function Agent({ data }: NodeProps<AgentNode>) {
  return (
    <div
      className={cn(
        "relative rounded-2xl bg-[linear-gradient(135deg,rgb(8,14,28),rgb(10,16,32))] px-4 py-3.5 transition-[filter,opacity] duration-200",
        data.blocked > 0 && "ring-1 ring-red-400/50",
      )}
      style={{
        width: data.width,
        minHeight: data.height,
        border: `1px solid ${data.unknown ? "rgba(148,163,184,0.38)" : "rgba(167,139,250,0.45)"}`,
        boxShadow:
          "0 4px 24px rgba(0,0,0,0.4), 0 0 22px rgba(167,139,250,0.14), inset 0 1px 0 rgba(255,255,255,0.04)",
      }}
    >
      <Handle
        type="target"
        position={Position.Left}
        id="left"
        className="opacity-0"
      />
      <Handle
        type="source"
        position={Position.Right}
        id="right"
        className="opacity-0"
      />
      <Handle
        type="target"
        position={Position.Top}
        id="top"
        className="opacity-0"
      />
      <Handle
        type="source"
        position={Position.Top}
        id="top-out"
        className="opacity-0"
      />
      <div className="absolute left-4 right-4 top-0 h-px rounded-full bg-[linear-gradient(90deg,transparent,rgba(167,139,250,0.6),transparent)]" />
      <div className="flex items-center justify-between gap-3">
        <span className="flex h-8 w-8 items-center justify-center rounded-lg border border-violet-400/45 bg-violet-400/15">
          <Bot className="h-4 w-4 text-violet-300" strokeWidth={1.6} />
        </span>
        <Badge
          variant="outline"
          className="rounded-full border-violet-400/45 bg-violet-400/15 px-2 py-0.5 text-[9px] font-semibold tracking-widest text-violet-300"
        >
          {data.unknown ? "Unknown endpoint" : "Agent"}
        </Badge>
      </div>
      <p className="mt-3 break-all font-mono text-sm font-medium text-foreground/90 normal-case">
        {data.label}
      </p>
      <div className="mt-3 space-y-1 border-t border-white/10 pt-2 font-mono text-[10px] text-white/55">
        <p>Source in {data.outgoing} records</p>
        <p>Destination in {data.incoming} records</p>
        {data.blocked > 0 && (
          <p className="text-red-300">{data.blocked} blocked records</p>
        )}
      </div>
    </div>
  );
}

function Connection({
  id,
  data,
  sourceX,
  sourceY,
  targetX,
  targetY,
  sourcePosition,
  targetPosition,
  style,
}: EdgeProps<ConnectionEdge>) {
  let [path, x, y] = getBezierPath({
    sourceX,
    sourceY,
    targetX,
    targetY,
    sourcePosition,
    targetPosition,
    curvature: 0.3,
  });
  if (data?.curve) {
    const reach = Math.max(100, Math.abs(targetX - sourceX) * 0.45);
    const first =
      data.curve === "loop"
        ? { x: sourceX, y: sourceY - 240 }
        : data.curve === "detour"
          ? { x: sourceX, y: data.detourY ?? sourceY - 180 }
          : { x: sourceX + reach, y: sourceY + (data.offset ?? 0) };
    const second =
      data.curve === "loop"
        ? { x: targetX - 240, y: targetY }
        : data.curve === "detour"
          ? { x: targetX, y: data.detourY ?? targetY - 180 }
          : { x: targetX - reach, y: targetY + (data.offset ?? 0) };
    path = `M ${sourceX} ${sourceY} C ${first.x} ${first.y} ${second.x} ${second.y} ${targetX} ${targetY}`;
    // Keep the label on the same continuous cubic curve, at its midpoint.
    x = (sourceX + 3 * first.x + 3 * second.x + targetX) / 8;
    y = (sourceY + 3 * first.y + 3 * second.y + targetY) / 8;
  }
  const notCalled = formatCount(data?.connection.upstreamNotCalled);
  return (
    <>
      <BaseEdge id={id} path={path} style={style} />
      <EdgeLabelRenderer>
        <div
          className="nodrag nopan pointer-events-auto absolute break-all rounded-md px-2 py-1 text-center font-mono text-[11px] font-semibold leading-[14px]"
          style={{
            transform: `translate(-50%, -50%) translate(${x}px, ${y}px)`,
            color: data?.color,
            width: data?.labelWidth,
            background: "rgba(4,8,18,0.92)",
            border: `1px solid ${data?.color ?? "#94a3b8"}44`,
            boxShadow: `0 0 8px ${data?.color ?? "#94a3b8"}33`,
          }}
        >
          <span className="font-mono">
            <span
              className={data?.connection.protocol ? "normal-case" : undefined}
            >
              {data?.connection.protocol || "Unknown"}
            </span>{" "}
            · {formatCount(data?.connection.recordCount)} records
          </span>
          {notCalled > 0 && (
            <span className="block text-amber-200">
              {notCalled} upstream not called
            </span>
          )}
        </div>
      </EdgeLabelRenderer>
    </>
  );
}

function model(connections: AuditFlowConnection[]) {
  const nodes = new Map<string, AgentNode>();
  const edges: ConnectionEdge[] = [];
  const endpoint = (
    label: string | undefined,
    side: "source" | "destination",
  ) => {
    // Unknown identities are not invented agents or merged with real IDs.
    const id = label ? `agent:${label}` : `unknown:${side}`;
    const name = label || `Unknown ${side}`;
    const width = Math.min(560, Math.max(260, 104 + name.length * 7));
    const height = 180 + Math.ceil((name.length * 7) / (width - 32)) * 20;
    if (!nodes.has(id))
      nodes.set(id, {
        id,
        type: "agent",
        position: { x: 0, y: 0 },
        data: {
          label: name,
          outgoing: 0,
          incoming: 0,
          blocked: 0,
          unknown: !label,
          width,
          height,
        },
        width,
        height,
      });
    return nodes.get(id)!;
  };
  connections.forEach((connection, index) => {
    const source = endpoint(connection.sourceAgentId, "source");
    const destination = endpoint(connection.destinationAgentId, "destination");
    const count = formatCount(connection.recordCount);
    source.data.outgoing += count;
    destination.data.incoming += count;
    const blocked = formatCount(connection.outcomes?.blocked);
    source.data.blocked += blocked;
    if (source.id !== destination.id) destination.data.blocked += blocked;
    const color = blocked > 0 ? "#f87171" : protocolColor(connection.protocol);
    const invoked =
      formatCount(connection.upstreamAttempted) +
      formatCount(connection.upstreamCompleted);
    const labelCharacters =
      (connection.protocol || "Unknown").length + String(count).length + 12;
    const labelWidth = Math.min(400, Math.max(160, labelCharacters * 6 + 24));
    const labelHeight =
      14 +
      14 *
        (Math.ceil((labelCharacters * 6) / (labelWidth - 24)) +
          Number(formatCount(connection.upstreamNotCalled) > 0));
    edges.push({
      id: `connection:${index}`,
      type: "connection",
      source: source.id,
      target: destination.id,
      sourceHandle: "right",
      targetHandle: "left",
      data: { connection, color, labelWidth, labelHeight },
      style: {
        stroke: color,
        strokeWidth: Math.min(4, 1.5 + count * 0.35),
        filter: `drop-shadow(0 0 6px ${color}66)`,
        strokeDasharray: invoked === 0 ? "6 5" : undefined,
      },
      ariaLabel: `${connection.sourceAgentId || "Unknown source"} to ${connection.destinationAgentId || "Unknown destination"}, ${connection.protocol || "Unknown protocol"}, ${count} audit records, ${formatCount(connection.upstreamNotCalled)} upstream not called`,
    });
  });
  return { nodes: [...nodes.values()], edges };
}

export function FlowGraph({
  connections,
}: {
  connections: AuditFlowConnection[];
}) {
  return (
    <ReactFlowProvider>
      <GraphCanvas connections={connections} />
    </ReactFlowProvider>
  );
}

function GraphCanvas({ connections }: { connections: AuditFlowConnection[] }) {
  const [protocol, setProtocol] = useState("all");
  const [layout, setLayout] = useState<{
    nodes: AgentNode[];
    edges: ConnectionEdge[];
  }>({ nodes: [], edges: [] });
  const [layoutError, setLayoutError] = useState(false);
  const { fitView } = useReactFlow();
  const protocols = useMemo(
    () =>
      [
        ...new Set(connections.map((item) => item.protocol || "Unknown")),
      ].sort(),
    [connections],
  );
  const visible = useMemo(
    () =>
      connections.filter(
        (item) =>
          protocol === "all" || (item.protocol || "Unknown") === protocol,
      ),
    [connections, protocol],
  );
  const graph = useMemo(() => model(visible), [visible]);
  const visibleProtocols = [
    ...new Set(visible.map((item) => item.protocol || "Unknown protocol")),
  ].sort();
  const recordCount = visible.reduce(
    (total, item) => total + formatCount(item.recordCount),
    0,
  );
  const hasBlocked = visible.some(
    (item) => formatCount(item.outcomes?.blocked) > 0,
  );
  useEffect(() => {
    let cancelled = false;
    const frame = { id: 0 };
    const input: ElkNode = {
      id: "root",
      layoutOptions: {
        "elk.algorithm": "layered",
        "elk.direction": "RIGHT",
        "elk.spacing.nodeNode": "150",
        "elk.layered.spacing.nodeNodeBetweenLayers": "220",
        "elk.edgeRouting": "SPLINES",
        "elk.alignment": "CENTER",
        "elk.layered.crossingMinimization.strategy": "LAYER_SWEEP",
        "elk.layered.nodePlacement.strategy": "BRANDES_KOEPF",
        "elk.padding": "[top=80, left=80, bottom=80, right=80]",
        "elk.separateConnectedComponents": "false",
        "elk.spacing.edgeNode": "32",
        "elk.spacing.nodeSelfLoop": "64",
        "elk.layered.spacing.edgeNodeBetweenLayers": "32",
      },
      children: graph.nodes.map((node) => ({
        id: node.id,
        width: node.data.width,
        height: node.data.height,
      })),
      edges: graph.edges.map((edge) => ({
        id: edge.id,
        sources: [edge.source],
        targets: [edge.target],
      })),
    };
    void elk
      .layout(input)
      .then((result) => {
        if (cancelled) return;
        setLayoutError(false);
        setLayout({
          nodes: graph.nodes.map((node) => {
            const position = result.children?.find(
              (child) => child.id === node.id,
            );
            return {
              ...node,
              position: { x: position?.x ?? 0, y: position?.y ?? 0 },
            };
          }),
          edges: graph.edges.map((edge) => {
            const source = result.children?.find(
              (node) => node.id === edge.source,
            );
            const target = result.children?.find(
              (node) => node.id === edge.target,
            );
            if (!source || !target) return edge;
            const peers = graph.edges.filter(
              (other) =>
                other.source === edge.source && other.target === edge.target,
            );
            const lane = peers.findIndex((other) => other.id === edge.id);
            const offset = (lane - (peers.length - 1) / 2) * 112;
            const shortcut = graph.nodes.some((node) => {
              if (node.id === edge.source || node.id === edge.target)
                return false;
              const position = result.children?.find(
                (child) => child.id === node.id,
              );
              return (
                position &&
                (position.x ?? 0) > (source.x ?? 0) &&
                (position.x ?? 0) < (target.x ?? 0)
              );
            });
            const loop = edge.source === edge.target;
            const detour =
              !loop && (shortcut || (target.x ?? 0) <= (source.x ?? 0));
            const top = Math.min(
              ...(result.children ?? []).map((node) => node.y ?? 0),
            );
            return {
              ...edge,
              sourceHandle: loop || detour ? "top-out" : "right",
              targetHandle: detour ? "top" : "left",
              data: {
                ...edge.data!,
                curve: loop
                  ? "loop"
                  : detour
                    ? "detour"
                    : peers.length > 1
                      ? "parallel"
                      : undefined,
                offset,
                detourY: top - 180 - lane * 112,
              },
            };
          }),
        });
        frame.id = requestAnimationFrame(
          () => void fitView({ padding: 0.4, duration: 200 }),
        );
      })
      .catch(() => {
        if (cancelled) return;
        setLayoutError(true);
        // The accessible connection list remains available if layout fails.
        setLayout({ nodes: [], edges: [] });
      });
    return () => {
      cancelled = true;
      cancelAnimationFrame(frame.id);
    };
  }, [graph, fitView]);
  return (
    <Card className="gap-0 overflow-hidden py-4">
      <CardHeader className="flex flex-col gap-3 border-b px-4 pb-4 sm:flex-row sm:items-start sm:justify-between">
        <div className="space-y-1.5">
          <CardTitle className="flex items-center gap-2 text-base">
            <Workflow className="h-4 w-4 text-cyan-300" />
            Agent flow
          </CardTitle>
          <CardDescription>
            Observed interactions across the full flow, not proof of upstream
            delivery.
          </CardDescription>
          <div
            data-testid="flow-graph-summary"
            className="flex flex-wrap gap-2 pt-1"
          >
            <Badge
              variant="outline"
              className="text-[11px] text-muted-foreground"
            >
              {graph.nodes.length}{" "}
              {graph.nodes.length === 1 ? "endpoint" : "endpoints"}
            </Badge>
            <Badge
              variant="outline"
              className="text-[11px] text-muted-foreground"
            >
              {graph.edges.length}{" "}
              {graph.edges.length === 1 ? "connection" : "connections"}
            </Badge>
            <Badge
              variant="outline"
              className="text-[11px] text-muted-foreground"
            >
              {recordCount} audit {recordCount === 1 ? "record" : "records"}
            </Badge>
          </div>
        </div>
        <Select value={protocol} onValueChange={setProtocol}>
          <SelectTrigger
            aria-label="Graph protocol"
            className="w-[160px] capitalize"
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">All protocols</SelectItem>
            {protocols.map((value) => (
              <SelectItem
                key={value}
                value={value}
                className={value === "Unknown" ? undefined : "normal-case"}
              >
                {value}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </CardHeader>
      <CardContent className="space-y-3 px-4 pt-4">
        <div
          data-testid="flow-graph-legend"
          className="flex flex-wrap items-center gap-x-5 gap-y-2 rounded-lg border border-white/[0.06] bg-[#040812]/70 px-3.5 py-2 text-[11px] text-muted-foreground"
        >
          <div className="flex flex-wrap items-center gap-3">
            <span className="text-[10px] font-medium">Protocols</span>
            {visibleProtocols.map((value) => (
              <LegendLine
                key={value}
                label={value}
                color={protocolColor(value)}
                raw={value !== "Unknown protocol"}
              />
            ))}
          </div>
          {hasBlocked && (
            <div className="flex items-center gap-3 border-l border-white/10 pl-4">
              <span className="text-[10px] font-medium">Outcome</span>
              <LegendLine label="Includes blocked records" color="#f87171" />
            </div>
          )}
          <div className="flex flex-wrap items-center gap-3 border-l border-white/10 pl-4">
            <span className="text-[10px] font-medium">Upstream</span>
            <LegendLine label="Invocation recorded" color="#94a3b8" />
            <LegendLine label="No invocation recorded" color="#94a3b8" dashed />
          </div>
        </div>
        {!visible.length ? (
          <div className="rounded-lg border border-dashed bg-muted/10 px-6 py-12 text-center">
            <Workflow
              className="mx-auto h-8 w-8 text-muted-foreground/45"
              aria-hidden="true"
            />
            <p className="mt-3 text-sm font-medium">
              No connection evidence recorded
            </p>
            <p className="mt-1 text-xs text-muted-foreground">
              No persisted source/destination pairs match this protocol.
            </p>
          </div>
        ) : layoutError ? (
          <p
            role="alert"
            className="rounded-lg border p-6 text-sm text-muted-foreground"
          >
            Graph layout unavailable. Review the connections below.
          </p>
        ) : (
          <div
            data-testid="audit-flow-graph"
            className="relative h-[640px] overflow-hidden rounded-xl border border-white/[0.07] capitalize"
            style={{
              background:
                "radial-gradient(ellipse 80% 60% at 50% 40%, rgba(0,30,70,0.35) 0%, rgba(4,8,18,0.95) 70%)",
              boxShadow: "inset 0 0 80px rgba(0,0,0,0.4)",
            }}
          >
            <ReactFlow
              nodes={layout.nodes}
              edges={layout.edges}
              nodeTypes={nodeTypes}
              edgeTypes={edgeTypes}
              onNodesChange={(changes) =>
                setLayout((current) => ({
                  ...current,
                  nodes: applyNodeChanges(changes, current.nodes),
                }))
              }
              nodesDraggable
              nodesConnectable={false}
              fitView
              minZoom={0.15}
              maxZoom={2.2}
              proOptions={{ hideAttribution: true }}
            >
              <Background
                variant={BackgroundVariant.Dots}
                gap={28}
                size={1}
                color="rgba(255,255,255,0.06)"
              />
              <Controls className="!bottom-4 !left-4 !overflow-hidden !rounded-[10px] !border-white/10 !bg-[#040812] [&_button]:!border-white/10 [&_button]:!bg-[#080e1c] [&_button]:!fill-white [&_button:hover]:!bg-[#172035]" />
              <MiniMap
                nodeColor={(node) =>
                  node.data?.unknown ? "#64748b" : "#a78bfa"
                }
                maskColor="rgba(0,0,0,0.55)"
                className="!bottom-4 !left-16 !right-auto !rounded-[10px] !border !border-white/10 !bg-[#040812]"
                pannable
                zoomable
              />
              <Panel
                position="top-right"
                className="rounded-lg border border-white/[0.07] bg-[#040812]/80 px-3 py-1.5 text-[11px] text-white/50"
              >
                {graph.nodes.length} endpoints · {graph.edges.length}{" "}
                connections
              </Panel>
            </ReactFlow>
          </div>
        )}
        {visible.length > 0 && (
          <Accordion
            type="single"
            collapsible
            defaultValue="connections"
            className="rounded-lg border bg-muted/10"
          >
            <AccordionItem value="connections" className="border-0">
              <AccordionTrigger className="px-4 py-3 text-xs capitalize">
                Connection evidence · {visible.length}{" "}
                {visible.length === 1 ? "connection" : "connections"}
              </AccordionTrigger>
              <AccordionContent className="pb-0">
                <div className="divide-y border-t">
                  {visible.map((connection, index) => (
                    <div
                      key={index}
                      data-testid="flow-connection-evidence"
                      className="grid gap-4 px-4 py-3 text-xs lg:grid-cols-[minmax(0,1fr)_180px_240px]"
                    >
                      <div className="min-w-0 space-y-2">
                        <AgentPair
                          source={connection.sourceAgentId}
                          destination={connection.destinationAgentId}
                        />
                        <div className="flex flex-wrap items-center gap-2 text-[11px] text-muted-foreground">
                          <Badge
                            variant="outline"
                            className="font-mono text-[10px] normal-case"
                          >
                            {connection.protocol || "Unknown protocol"}
                          </Badge>
                          <code className="break-all normal-case">
                            {connection.route || "Route not recorded"}
                          </code>
                          <span>
                            {formatCount(connection.recordCount)}{" "}
                            {formatCount(connection.recordCount) === 1
                              ? "record"
                              : "records"}
                          </span>
                        </div>
                      </div>
                      <div className="space-y-2 lg:border-l lg:pl-4">
                        <p className="text-[10px] font-medium text-muted-foreground">
                          Applied outcomes
                        </p>
                        <div className="flex flex-wrap gap-1.5">
                          {outcomeCounters
                            .filter(
                              ({ key }) =>
                                formatCount(connection.outcomes?.[key]) > 0,
                            )
                            .map(({ key, label, badge }) => (
                              <Badge
                                key={key}
                                variant="outline"
                                className={cn("gap-1.5 text-[11px]", badge)}
                              >
                                {label}{" "}
                                <span className="font-mono tabular-nums">
                                  {formatCount(connection.outcomes?.[key])}
                                </span>
                              </Badge>
                            ))}
                          {!outcomeCounters.some(
                            ({ key }) =>
                              formatCount(connection.outcomes?.[key]) > 0,
                          ) && (
                            <span className="text-muted-foreground">
                              Not recorded
                            </span>
                          )}
                        </div>
                      </div>
                      <div className="space-y-2 lg:border-l lg:pl-4">
                        <p className="text-[10px] font-medium text-muted-foreground">
                          Upstream invocation
                        </p>
                        <div className="flex flex-wrap gap-1.5">
                          {upstreamCounters
                            .filter(
                              ({ key }) => formatCount(connection[key]) > 0,
                            )
                            .map(({ key, label, style }) => (
                              <Badge
                                key={key}
                                variant="outline"
                                className={cn("gap-1.5 text-[11px]", style)}
                              >
                                {label}{" "}
                                <span className="font-mono tabular-nums">
                                  {formatCount(connection[key])}
                                </span>
                              </Badge>
                            ))}
                          {!upstreamCounters.some(
                            ({ key }) => formatCount(connection[key]) > 0,
                          ) && (
                            <span className="text-muted-foreground">
                              Not recorded
                            </span>
                          )}
                        </div>
                      </div>
                    </div>
                  ))}
                </div>
              </AccordionContent>
            </AccordionItem>
          </Accordion>
        )}
      </CardContent>
    </Card>
  );
}
