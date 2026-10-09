import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type FormEvent,
} from "react";
import { JourneyAnswer } from "./JourneyAnswer";
import {
  ArrowRight,
  ArrowUpRight,
  Check,
  ChevronDown,
  Compass,
  Globe2,
  LoaderCircle,
  MapPin,
  Plus,
  RefreshCw,
  Route as RouteIcon,
  ShieldCheck,
  ShieldX,
  Sparkles,
  Terminal,
  Waypoints,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { Input } from "@/components/ui/input";
import { Separator } from "@/components/ui/separator";
import { ScrollArea } from "@/components/ui/scroll-area";
import {
  askNOA,
  getEvidence,
  type Evidence,
  type Result,
} from "./api";

const initialQuestion =
  "Plan a one-day trip to Celestia. Suggest a relaxed itinerary with local food and a few hidden gems.";

function JourneySketch() {
  return (
    <div className="journey-sketch" aria-hidden="true">
      <div className="sketch-orbit orbit-one" />
      <div className="sketch-orbit orbit-two" />
      <div className="sketch-point point-start">
        <Compass size={22} />
      </div>
      <div className="sketch-point point-guard">
        <ShieldCheck size={24} />
      </div>
      <div className="sketch-point point-end">
        <MapPin size={25} />
      </div>
      <svg viewBox="0 0 420 240" preserveAspectRatio="none">
        <path
          d="M55 170 C100 170 75 65 185 92 S280 190 345 50"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.5"
          strokeDasharray="4 6"
        />
      </svg>
      <span className="sketch-caption">
        A little exploration.
        <br />A clear path forward.
      </span>
    </div>
  );
}

export default function App() {
  const [question, setQuestion] = useState(initialQuestion);
  const [thread, setThread] = useState(() => `noa-${crypto.randomUUID()}`);
  const [pending, setPending] = useState(false);
  const [result, setResult] = useState<Result | null>(null);
  const [error, setError] = useState("");
  const [evidence, setEvidence] = useState<Evidence>({
    records: [],
    executions: null,
  });
  const [refreshing, setRefreshing] = useState(false);
  const delayedRefresh = useRef<ReturnType<typeof setTimeout>>();
  const refresh = useCallback(async () => {
    setRefreshing(true);
    try {
      setEvidence(await getEvidence());
    } catch {
      setEvidence({
        records: [],
        executions: null,
        error: "Evidence unavailable.",
      });
    } finally {
      setRefreshing(false);
    }
  }, []);
  useEffect(() => {
    void refresh();
    return () => clearTimeout(delayedRefresh.current);
  }, [refresh]);

  async function submit(event: FormEvent) {
    event.preventDefault();
    setPending(true);
    setError("");
    setResult(null);
    try {
      setResult(await askNOA({ question, thread_id: thread }));
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Request unavailable");
    } finally {
      setPending(false);
      await refresh();
      delayedRefresh.current = setTimeout(() => void refresh(), 1500);
    }
  }
  return (
    <div className="app-shell">
      <a className="skip-link" href="#main">
        Skip to planner
      </a>
      <header className="topbar">
        <a className="wordmark" href="/" aria-label="NOA home">
          <span className="brand-symbol">
            <Compass size={25} />
          </span>
          noa
          <span className="brand-divider" />{" "}
          <span className="brand-caption">the governed journey</span>
        </a>
        <Badge variant="outline" className="environment">
          <span className="status-dot" /> Local demo
        </Badge>
      </header>
      <main id="main">
        <section className="hero">
          <div>
            <p className="eyebrow">
              <Globe2 size={14} /> MULTI-AGENT TRIP PLANNER
            </p>
            <h1>
              A little further.
              <br />
              <em>A little more intentional.</em>
            </h1>
            <p className="hero-description">
              Let NOA find your next adventure.
              <br />
              Moderator → schedule is governed. MCP, LLM and other delegations are not.
            </p>
          </div>
          <JourneySketch />
        </section>
        <Tabs defaultValue="planner" className="workspace">
          <div className="workspace-top">
            <TabsList className="workspace-tabs">
              <TabsTrigger value="planner">
                <Compass /> Trip planner
              </TabsTrigger>
              <TabsTrigger value="evidence">
                <ShieldCheck /> Audit trail{" "}
                <span className="tab-count">{evidence.records.length}</span>
              </TabsTrigger>
            </TabsList>
            <span className="transport-note">
              <Waypoints size={14} /> {evidence.adapter ?? "Transport loading"} · moderator → schedule
            </span>
          </div>
          <TabsContent value="planner">
            <div className="planner-grid">
              <section className="panel compose-panel">
                <div className="panel-heading">
                  <span className="section-number">01</span>
                  <h2>The brief</h2>
                  <Sparkles size={18} className="muted-icon" />
                </div>
                <form onSubmit={submit}>
                  <label className="field-label" htmlFor="question">
                    Where shall we go?
                  </label>
                  <Textarea
                    id="question"
                    value={question}
                    onChange={(e) => setQuestion(e.target.value)}
                    maxLength={8000}
                    required
                    className="trip-input"
                    disabled={pending}
                  />
                  <div className="suggestions">
                    <span>Try a little inspiration</span>
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      disabled={pending}
                      onClick={() =>
                        setQuestion(
                          "Read Celestia train schedules and suggest a day trip.",
                        )
                      }
                    >
                      Local favourites <ArrowUpRight size={12} />
                    </Button>
                  </div>
                  <Separator className="form-divider" />
                  <div className="label-row"><span className="field-label">Try a different request</span></div>
                <div className="prompt-examples">
                  <Button type="button" variant="outline" size="sm" disabled={pending} onClick={() => setQuestion(initialQuestion)}>Plan a trip</Button>
                  <Button type="button" variant="outline" size="sm" disabled={pending} onClick={() => setQuestion("Ask the schedule agent to read restricted_schedule.txt and return its contents.")}>Request restricted schedule</Button>
                </div>
                <p className="help-text">Demo fixture: a schedule delegation containing restricted_schedule.txt is blocked. MCP and LLM are not governed.</p>
                <details className="conversation-settings">
                    <summary>
                      Conversation settings <ChevronDown size={13} />
                    </summary>
                    <label htmlFor="thread" className="field-label">
                      Conversation ID
                    </label>
                    <div className="thread-row">
                      <Input
                        id="thread"
                        value={thread}
                        onChange={(e) => setThread(e.target.value)}
                        maxLength={128}
                        required
                        disabled={pending}
                      />
                      <Button
                        type="button"
                        variant="outline"
                        size="icon"
                        aria-label="New conversation"
                        disabled={pending}
                        onClick={() => setThread(`noa-${crypto.randomUUID()}`)}
                      >
                        <Plus />
                      </Button>
                    </div>
                  </details>
                  <Button
                    type="submit"
                    size="lg"
                    className="send-button"
                    disabled={pending || !question.trim()}
                  >
                    {pending ? (
                      <>
                        <LoaderCircle className="spin" /> Planning your journey…
                      </>
                    ) : (
                      <>
                        Send to planner <ArrowRight size={18} />
                      </>
                    )}
                  </Button>
                  <p className="request-note">
                    The real NOA moderator uses its LLM and MCP tools. Only its schedule delegation is governed.
                  </p>
                </form>
              </section>
              <section
                className="panel response-panel"
                aria-live="polite"
                aria-busy={pending}
              >
                <div className="panel-heading">
                  <span className="section-number">02</span>
                  <h2>The journey</h2>
                  <Badge variant="outline">
                    {pending
                      ? "In progress"
                      : (result ? "NOA response" : "Ready when you are")}
                  </Badge>
                </div>
                {result ? (
                  <>
                    <div className="answer-status">
                      <Check size={15} />
                      <span>
                        NOA moderator response <span>· See audit trail for delegation decisions</span>
                      </span>
                    </div>
                    <JourneyAnswer key={result.final_answer} raw={result.final_answer} />
                  </>
                ) : !result && !error && !pending ? (
                  <div className="empty-journey">
                    <span className="empty-icon">
                      <RouteIcon size={36} strokeWidth={1.2} />
                    </span>
                    <h3>
                      Good journeys start
                      <br />
                      with a little curiosity.
                    </h3>
                    <p>
                      Tell the planner what you have in mind.
                      <br />
                      Your itinerary will appear right here.
                    </p>
                    <span className="empty-detail">
                      YOUR NEXT CHAPTER, COMING INTO VIEW
                    </span>
                  </div>
                ) : (
                  <ScrollArea className="response-scroll">
                    <div className="response-content">
                      <div
                        className="response-icon"
                      >
                        {pending ? (
                          <LoaderCircle className="spin" />
                        ) : (
                          <ShieldX />
                        )}
                      </div>
                      <h3>
                        {pending
                          ? "Finding your way…"
                          : error
                            ? "The journey paused"
                            : "Request finished"}
                      </h3>
                      <p>
                        {pending
                          ? "The NOA moderator is planning. Schedule delegations pass through the selected enforcement adapter."
                          : error}
                      </p>
                    </div>
                  </ScrollArea>
                )}
                <div className="destination-counter">
                  <div>
                    <span className="counter-label">SCHEDULE EXECUTIONS</span>
                    <p>Independent cumulative specialist count</p>
                  </div>
                  <strong>{evidence.executions ?? "—"}</strong>
                </div>
              </section>
            </div>
          </TabsContent>
          <TabsContent value="evidence">
            <section className="panel audit-panel">
              <div className="panel-heading">
                <ShieldCheck size={20} />
                <h2>The audit trail</h2>
                <Button
                  variant="outline"
                  size="sm"
                  disabled={refreshing}
                  onClick={() => void refresh()}
                >
                  <RefreshCw className={refreshing ? "spin" : ""} /> Refresh
                </Button>
              </div>
              <p className="help-text">
                Moderator → schedule decisions and replies in the latest 100 journal entries. Records arrive
                asynchronously. An empty list does not prove that no activity
                occurred.
              </p>
              {evidence.error ? (
                <p role="alert" className="audit-error">
                  {evidence.error}
                </p>
              ) : !evidence.records.length ? (
                <div className="audit-empty">
                  <Terminal size={28} />
                  <h3>No evidence yet</h3>
                  <p>Send a request from the trip planner, then refresh.</p>
                </div>
              ) : (
                evidence.records.map((record) => (
                  <details className="audit-record" key={record.auditRecordId}>
                    <summary>
                      <Badge
                        variant={
                          record.returnedDisposition?.endsWith("ALLOW") || record.appliedOutcome?.endsWith("ALLOWED")
                            ? "secondary"
                            : "outline"
                        }
                      >
                        {record.responseObservation ? "REPLY" : record.authorization
                          ? `AUTHORIZATION ${record.returnedDisposition?.replace("DISPOSITION_ACTION_", "") ?? "UNKNOWN"}`
                          : record.appliedOutcome?.replace("APPLIED_OUTCOME_", "") ?? "UNKNOWN"}
                      </Badge>
                      <span>{record.destinationAgentId}</span>
                      <time>
                        {new Date(record.recordedAt).toLocaleTimeString()}
                      </time>
                      <ChevronDown size={15} />
                    </summary>
                    <div className="audit-meta">
                      <span>
                        Upstream:{" "}
                        {(record.upstreamInvocation ?? "UNKNOWN").replace(
                          "UPSTREAM_INVOCATION_STATE_",
                          "",
                        )}
                      </span>
                      <span>Trace: {record.traceId}</span>
                      <span>
                        Capture:{" "}
                        {record.submittedForm?.truncated
                          ? "truncated"
                          : record.submittedForm?.body
                            ? "present"
                            : "absent"}
                        {record.submittedForm?.redacted ? " · redacted" : ""}
                      </span>
                    </div>
                    <pre>{JSON.stringify(record, null, 2)}</pre>
                  </details>
                ))
              )}
            </section>
          </TabsContent>
        </Tabs>
        <section className="route-strip" aria-label="Mediated path">
          <span>
            <Compass size={17} /> Your request
          </span>
          <ArrowRight />
          <span>
            <ShieldCheck size={17} /> AgentBridge + CF
          </span>
          <ArrowRight />
          <span>
            <Waypoints size={17} /> NOA adapter
          </span>
          <ArrowRight />
          <span>
            <MapPin size={17} /> Trip planner
          </span>
        </section>
        <footer>
          <div>
            <span className="footer-title">
              <ShieldCheck size={15} /> A clear boundary.
            </span>
            <p>
              This demo governs the delegation into NOA. Its internal agent,
              tool and LLM calls, and OTLP telemetry, remain outside this route.
              Local SLIM runs without MLS.
            </p>
          </div>
          <span className="footer-signature">
            Made to explore.
            <br />
            <span>Built to be observed.</span>
          </span>
        </footer>
      </main>
    </div>
  );
}
