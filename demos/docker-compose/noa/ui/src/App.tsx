import { useState, type FormEvent } from "react";
import { JourneyAnswer } from "./JourneyAnswer";
import {
  ArrowRight, ArrowUpRight, Check, ChevronDown, Compass, Globe2,
  LoaderCircle, MapPin, Plus, Route as RouteIcon, Sparkles, Terminal, Waypoints,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { Input } from "@/components/ui/input";
import { Separator } from "@/components/ui/separator";
import { askNOA, type Result } from "./api";

const initialQuestion =
  "Plan a one-day trip to Celestia. Include morning train departures, travel times and fares. Ask the schedule, itinerary and concierge specialists for their findings.";

function JourneySketch() {
  return (
    <div className="journey-sketch" aria-hidden="true">
      <div className="sketch-orbit orbit-one" />
      <div className="sketch-orbit orbit-two" />
      <div className="sketch-point point-start"><Compass size={22} /></div>
      <div className="sketch-point point-guard"><Waypoints size={24} /></div>
      <div className="sketch-point point-end"><MapPin size={25} /></div>
      <svg viewBox="0 0 420 240" preserveAspectRatio="none">
        <path d="M55 170 C100 170 75 65 185 92 S280 190 345 50"
          fill="none" stroke="currentColor" strokeWidth="1.5" strokeDasharray="4 6" />
      </svg>
      <span className="sketch-caption">A little exploration.<br />A clear path forward.</span>
    </div>
  );
}

export default function App() {
  const [question, setQuestion] = useState(initialQuestion);
  const [thread, setThread] = useState(() => `noa-${crypto.randomUUID()}`);
  const [pending, setPending] = useState(false);
  const [result, setResult] = useState<Result | null>(null);
  const [error, setError] = useState("");
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (pending || !question.trim()) return;
    setPending(true);
    setError("");
    setResult(null);
    try {
      setResult(await askNOA({ question, thread_id: thread }));
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Request unavailable");
    } finally {
      setPending(false);
    }
  }
  return (
    <div className="app-shell">
      <a className="skip-link" href="#main">Skip to planner</a>
      <header className="topbar">
        <a className="wordmark" href="/" aria-label="NOA home">
          <span className="brand-symbol"><Compass size={25} /></span>
          noa<span className="brand-divider" />
          <span className="brand-caption">the shared journey</span>
        </a>
        <Badge variant="outline" className="environment"><span className="status-dot" /> Local demo</Badge>
      </header>
      <main id="main">
        <section className="hero">
          <div>
            <p className="eyebrow"><Globe2 size={14} /> MULTI-AGENT TRIP PLANNER</p>
            <h1>A little further.<br /><em>A little more intentional.</em></h1>
            <p className="hero-description">
              Let NOA find your next adventure.<br />
              A moderator and three specialists bring schedules, routes and fares together.
            </p>
          </div>
          <JourneySketch />
        </section>
        <Tabs defaultValue="planner" className="workspace">
          <div className="workspace-top">
            <TabsList className="workspace-tabs">
              <TabsTrigger value="planner"><Compass /> Trip planner</TabsTrigger>
              <TabsTrigger value="agents">
                <Waypoints /> Agent collaboration
                <span className="tab-count">{result?.communication_chain?.length ?? 0}</span>
              </TabsTrigger>
            </TabsList>
            <span className="transport-note"><Waypoints size={14} /> Schedule · Itinerary · Concierge</span>
          </div>
          <TabsContent value="planner">
            <div className="planner-grid">
              <section className="panel compose-panel">
                <div className="panel-heading">
                  <span className="section-number">01</span><h2>The brief</h2>
                  <Sparkles size={18} className="muted-icon" />
                </div>
                <form onSubmit={submit}>
                  <label className="field-label" htmlFor="question">Where shall we go?</label>
                  <Textarea id="question" value={question} onChange={(e) => setQuestion(e.target.value)}
                    maxLength={8000} required className="trip-input" disabled={pending} />
                  <div className="suggestions">
                    <span>Try a little inspiration</span>
                    <Button type="button" variant="outline" size="sm" disabled={pending}
                      onClick={() => setQuestion("Ask the schedule specialist for morning train departures from Celestia. Use its schedule documents.")}>
                      Train schedules <ArrowUpRight size={12} />
                    </Button>
                  </div>
                  <Separator className="form-divider" />
                  <div className="label-row"><span className="field-label">Explore with the specialists</span></div>
                  <div className="prompt-examples">
                    <Button type="button" variant="outline" size="sm" disabled={pending}
                      onClick={() => setQuestion(initialQuestion)}>Plan a trip</Button>
                    <Button type="button" variant="outline" size="sm" disabled={pending}
                      onClick={() => setQuestion("Ask the itinerary and concierge specialists to compare routes, travel times and train fares between Celestia and Luminos.")}>
                      Routes & fares
                    </Button>
                  </div>
                  <details className="conversation-settings">
                    <summary>Request settings <ChevronDown size={13} /></summary>
                    <label htmlFor="thread" className="field-label">Request ID</label>
                    <div className="thread-row">
                      <Input id="thread" value={thread} onChange={(e) => setThread(e.target.value)}
                        maxLength={128} required disabled={pending} />
                      <Button type="button" variant="outline" size="icon" aria-label="New request"
                        disabled={pending} onClick={() => { setThread(`noa-${crypto.randomUUID()}`); setResult(null); setError(""); }}>
                        <Plus />
                      </Button>
                    </div>
                  </details>
                  <Button type="submit" size="lg" className="send-button" disabled={pending || !question.trim()}>
                    {pending ? <><LoaderCircle className="spin" /> Planning your journey…</>
                      : <>Send to planner <ArrowRight size={18} /></>}
                  </Button>
                  <p className="request-note">The moderator delegates to specialists and combines their findings into your journey.</p>
                </form>
              </section>
              <section className="panel response-panel" aria-live="polite" aria-busy={pending}>
                <div className="panel-heading">
                  <span className="section-number">02</span><h2>The journey</h2>
                  <Badge variant="outline">{pending ? "In progress" : result ? "NOA response" : "Ready when you are"}</Badge>
                </div>
                {result ? <>
                  <div className="answer-status"><Check size={15} /><span>NOA moderator response</span></div>
                  <JourneyAnswer key={result.final_answer} raw={result.final_answer} />
                </> : error || pending ? (
                  <div className="response-content">
                    <div className="response-icon">{pending ? <LoaderCircle className="spin" /> : <RouteIcon />}</div>
                    <h3>{pending ? "Finding your way…" : "The journey paused"}</h3>
                    <p role={error ? "alert" : undefined}>{pending ? "The moderator and specialists are gathering schedules, routes and fares." : error}</p>
                  </div>
                ) : (
                  <div className="empty-journey">
                    <span className="empty-icon"><RouteIcon size={36} strokeWidth={1.2} /></span>
                    <h3>Good journeys start<br />with a little curiosity.</h3>
                    <p>Tell the planner what you have in mind.<br />Your itinerary will appear right here.</p>
                    <span className="empty-detail">YOUR NEXT CHAPTER, COMING INTO VIEW</span>
                  </div>
                )}
                <div className="destination-counter">
                  <div><span className="counter-label">SPECIALIST DELEGATIONS</span><p>In this response</p></div>
                  <strong>{result ? result.communication_chain?.filter((call) => call.from === "moderator").length ?? 0 : "—"}</strong>
                </div>
              </section>
            </div>
          </TabsContent>
          <TabsContent value="agents">
            <section className="panel audit-panel">
              <div className="panel-heading"><Waypoints size={20} /><h2>Agent collaboration</h2></div>
              <p className="help-text">Requests and replies between the moderator and specialists for your latest journey.</p>
              {result?.session_id && <p className="help-text">Session: {result.session_id}</p>}
              {!result?.communication_chain?.length ? (
                <div className="audit-empty"><Terminal size={28} /><h3>No delegations yet</h3>
                  <p>Send a request that needs schedules, routes or fares.</p></div>
              ) : result.communication_chain.map((call, index) => (
                <details className="audit-record" key={index}>
                  <summary><Badge variant="secondary">{call.from}</Badge>
                    <ArrowRight size={15} /><span>{call.to}</span><ChevronDown size={15} /></summary>
                  <p className="audit-meta">{call.query ?? call.response}</p>
                </details>
              ))}
            </section>
          </TabsContent>
        </Tabs>
        <section className="route-strip" aria-label="Planning flow">
          <span><Compass size={17} /> Your request</span><ArrowRight />
          <span><Waypoints size={17} /> Moderator</span><ArrowRight />
          <span><RouteIcon size={17} /> Specialists</span><ArrowRight />
          <span><MapPin size={17} /> Your journey</span>
        </section>
        <footer>
          <div><span className="footer-title"><Compass size={15} /> A shared journey.</span>
            <p>Explore Celestia, Luminos and Verdantia with NOA's schedule, itinerary and concierge specialists.</p></div>
          <span className="footer-signature">Made to explore.<br /><span>Built to be observed.</span></span>
        </footer>
      </main>
    </div>
  );
}
