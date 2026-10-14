import { useState, type FormEvent } from "react";
import { JourneyAnswer } from "./JourneyAnswer";
import {
  ArrowRight, ArrowLeftRight, Check, ChevronDown, Clock3, Compass, Globe2,
  LoaderCircle, MapPin, Plus, Route as RouteIcon, Sparkles, Terminal, TrainFront, Waypoints,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { Input } from "@/components/ui/input";
import { askNOA, type Result } from "./api";

const cities = ["Celestia", "Luminos", "Verdantia"];
const intentions = ["Full itinerary", "Compare routes", "Train schedules"] as const;
type Intention = typeof intentions[number];
type Trip = { from: string; to: string; departure: string; intention: Intention; notes: string };
const initialTrip: Trip = { from: "Celestia", to: "Luminos", departure: "Morning", intention: "Full itinerary", notes: "" };

function tripQuestion(trip: Trip) {
  const goal = trip.intention === "Compare routes"
    ? "Compare available routes, travel times, changes and fares."
    : trip.intention === "Train schedules"
      ? "Find train departures and arrival times using the schedule specialist."
      : "Plan a one-day trip with an ordered itinerary, train departures, travel times and fares. Ask the schedule, itinerary and concierge specialists for their findings.";
  return `${goal} Travel from ${trip.from} to ${trip.to}. Preferred departure: ${trip.departure}. Use the available travel documents; clearly state when information is unavailable. Present the answer in readable Markdown with headings for route, schedule and fares where relevant.${trip.notes.trim() ? ` Additional preferences: ${trip.notes.trim()}` : ""}`;
}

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
  const [trip, setTrip] = useState<Trip>(initialTrip);
  const [submittedTrip, setSubmittedTrip] = useState<Trip | null>(null);
  const validRoute = trip.from !== trip.to;
  function updateTrip(patch: Partial<Trip>) { setTrip(current => ({ ...current, ...patch })); }
  function newTrip() {
    setTrip(initialTrip);
    setThread(`noa-${crypto.randomUUID()}`);
    setResult(null);
    setSubmittedTrip(null);
    setError("");
  }
  const [thread, setThread] = useState(() => `noa-${crypto.randomUUID()}`);
  const [pending, setPending] = useState(false);
  const [result, setResult] = useState<Result | null>(null);
  const [error, setError] = useState("");
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (pending || !validRoute) return;
    setSubmittedTrip({ ...trip });
    setPending(true);
    setError("");
    setResult(null);
    try {
      setResult(await askNOA({ question: tripQuestion(trip), thread_id: thread }));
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
            <h1>Your next stop.<br /><em>A little closer.</em></h1>
            <p className="hero-description">
              Three cities. A journey made for you.<br />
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
                  <span className="section-number">01</span><h2>Your trip</h2>
                  <Sparkles size={18} className="muted-icon" />
                </div>
                <form id="trip-planner" onSubmit={submit}>
                  <p className="planner-intro">Where would you like to go?</p>
                  <div className="trip-route-fields">
                    <div className="trip-field">
                      <label className="field-label" htmlFor="origin"><MapPin size={13} /> From</label>
                      <select id="origin" value={trip.from} disabled={pending} onChange={e => updateTrip({ from: e.target.value })}>
                        {cities.map(city => <option key={city}>{city}</option>)}
                      </select>
                    </div>
                    <Button type="button" variant="outline" size="icon" className="swap-cities" aria-label="Swap origin and destination"
                      disabled={pending} onClick={() => updateTrip({ from: trip.to, to: trip.from })}><ArrowLeftRight size={15} /></Button>
                    <div className="trip-field">
                      <label className="field-label" htmlFor="destination"><MapPin size={13} /> To</label>
                      <select id="destination" value={trip.to} disabled={pending} onChange={e => updateTrip({ to: e.target.value })}>
                        {cities.map(city => <option key={city}>{city}</option>)}
                      </select>
                    </div>
                  </div>
                  {!validRoute && <p className="route-validation" role="status">Choose two different cities to plan your journey.</p>}
                  <div className="trip-field departure-field">
                    <label className="field-label" htmlFor="departure"><Clock3 size={13} /> Preferred departure</label>
                    <select id="departure" value={trip.departure} disabled={pending} onChange={e => updateTrip({ departure: e.target.value })}>
                      {["Morning", "Afternoon", "Evening", "Any time"].map(time => <option key={time}>{time}</option>)}
                    </select>
                  </div>
                  <fieldset className="trip-intentions" disabled={pending}>
                    <legend className="field-label">What would help you most?</legend>
                    <div className="intention-options">
                      {intentions.map(intention => <Button key={intention} type="button" variant="outline" size="sm"
                        aria-pressed={trip.intention === intention} onClick={() => updateTrip({ intention })}>
                        {intention === "Train schedules" ? <TrainFront size={14} /> : intention === "Compare routes" ? <RouteIcon size={14} /> : <Compass size={14} />}
                        {intention}
                      </Button>)}
                    </div>
                  </fieldset>
                  <label className="field-label" htmlFor="question">Anything else? <span className="optional-label">Optional</span></label>
                  <Textarea id="question" value={trip.notes} onChange={e => updateTrip({ notes: e.target.value })}
                    maxLength={7000} className="trip-input trip-notes" disabled={pending}
                    placeholder="A slower pace, fewer changes, or something you’d love to see…" />
                  <Button type="submit" size="lg" className="send-button" disabled={pending || !validRoute}>
                    {pending ? <><LoaderCircle className="spin" /> Planning your journey…</>
                      : <>Plan my trip <ArrowRight size={18} /></>}
                  </Button>
                  <p className="request-note">Schedules, routes and fares from the NOA travel documents.</p>
                  <details className="conversation-settings trip-advanced">
                    <summary>Advanced <ChevronDown size={13} /></summary>
                    <label htmlFor="thread" className="field-label">Request ID</label>
                    <div className="thread-row">
                      <Input id="thread" value={thread} onChange={e => setThread(e.target.value)} maxLength={128} required disabled={pending} />
                      <Button type="button" variant="outline" size="icon" aria-label="New request" disabled={pending}
                        onClick={() => { setThread(`noa-${crypto.randomUUID()}`); setResult(null); setSubmittedTrip(null); setError(""); }}><Plus /></Button>
                    </div>
                  </details>
                </form>
              </section>
              <section className="panel response-panel" aria-live="polite" aria-busy={pending}>
                <div className="panel-heading">
                  <span className="section-number">02</span><h2>Your itinerary</h2>
                  <Badge variant="outline">{pending ? "Planning" : error ? "Try again" : result ? "Your travel plan" : "Ready when you are"}</Badge>
                </div>
                {submittedTrip && <div className="journey-route-summary">
                  <div className="journey-route-cities"><span>{submittedTrip.from}</span><ArrowRight size={18} /><span>{submittedTrip.to}</span></div>
                  <span className="journey-route-time"><Clock3 size={12} /> {submittedTrip.departure} · {submittedTrip.intention}</span>
                </div>}
                {result ? <>
                  <div className="answer-status"><Check size={15} /><span>Prepared from NOA’s travel documents</span></div>
                  <JourneyAnswer key={result.final_answer} raw={result.final_answer} />
                </> : error || pending ? (
                  <div className="response-content">
                    <div className="response-icon">{pending ? <LoaderCircle className="spin" /> : <RouteIcon />}</div>
                    <h3>{pending ? "Planning the details…" : "We couldn’t finish this journey"}</h3>
                    <p role={error ? "alert" : undefined}>{pending ? "NOA is checking schedules, comparing routes and looking up fares. This can take a little time." : error}</p>
                    {pending ? <div className="planning-placeholder" aria-hidden="true"><span /><span /><span /></div>
                      : <Button type="submit" form="trip-planner" variant="outline" disabled={!validRoute}>Try again <ArrowRight size={14} /></Button>}
                  </div>
                ) : (
                  <div className="empty-journey">
                    <span className="empty-icon"><RouteIcon size={36} strokeWidth={1.2} /></span>
                    <h3>A route worth<br />looking forward to.</h3>
                    <p>Choose your cities and a preferred departure.<br />We’ll bring the journey together here.</p>
                    <span className="empty-detail">CELESTIA · LUMINOS · VERDANTIA</span>
                  </div>
                )}
                <div className="destination-counter trip-result-footer">
                  <span>{result ? "Review the itinerary before you travel." : "One request. A thoughtfully planned journey."}</span>
                  {result && <Button type="button" variant="ghost" size="sm" onClick={newTrip}>New trip <Plus size={14} /></Button>}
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
