import type { Checklist } from "../lib/types";

function Stat({ n, label, tone }: { n: number | string; label: string; tone?: string }) {
  return <div className={`stat ${tone ?? ""}`}><b>{n}</b><span>{label}</span></div>;
}

export function Overview({ cl, go }: { cl: Checklist; go: (v: "checklist" | "map") => void }) {
  const m = cl.summary, r = m.byRisk ?? {};
  const done = cl.steps.filter((s) => s.status === "imported").length;
  return (
    <section className="stack">
      <h1>What the analyzer found</h1>
      <div className="stats">
        <Stat n={m.total} label="resources" />
        <Stat n={r.low ?? 0} label="low risk" tone="low" />
        <Stat n={r.medium ?? 0} label="medium risk" tone="med" />
        <Stat n={r.high ?? 0} label="high risk" tone="high" />
        <Stat n={m.skippable} label="skipped as defaults" />
        <Stat n={`${done} of ${cl.steps.length}`} label="steps imported" />
      </div>
      <div className="prose">
        <h2>Complexity: {m.complexity}</h2>
        <p>{cl.narrative}</p>
        {cl.agentUsed && <p className="note">Written by the analyzer agent{cl.agentModel ? ` (${cl.agentModel})` : ""} from masked metadata. Risk tiers and the clean check are rule-based, not model-based.</p>}
      </div>
      <div className="prose">
        <h2>Before you start</h2>
        <ul className="watch">{(cl.watchOuts ?? []).map((w) => <li key={w}>{w}</li>)}</ul>
      </div>
      <div className="actions">
        <button className="btn" onClick={() => go("checklist")}>Open the checklist</button>
        <button className="btn ghost" onClick={() => go("map")}>See the map</button>
      </div>
    </section>
  );
}
