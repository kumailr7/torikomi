"use client";
import { useEffect, useState } from "react";
import { api } from "../lib/api";
import type { Jobs, Provider } from "../lib/types";

type Phase = "choose" | "connect" | "scanning";

export function Setup({ jobs, onDone, hasResults }: { jobs: Jobs | null; onDone: () => void; hasResults: boolean }) {
  const [providers, setProviders] = useState<Provider[]>([]);
  const [agentOK, setAgentOK] = useState(false);
  const [prov, setProv] = useState<Provider | null>(null);
  const [scope, setScope] = useState<Record<string, string>>({});
  const [identity, setIdentity] = useState("");
  const [useAgent, setUseAgent] = useState(false);
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const scanState = jobs?.scan?.state;
  const [phase, setPhase] = useState<Phase>("choose");

  useEffect(() => {
    api.providers().then((r) => { setProviders(r.providers); setAgentOK(r.agentAvailable); }).catch((e) => setErr(String(e.message)));
  }, []);
  useEffect(() => { if (scanState === "running") setPhase("scanning"); }, [scanState]);
  useEffect(() => { if (phase === "scanning" && scanState === "done") onDone(); }, [phase, scanState, onDone]);

  function pick(p: Provider) {
    setProv(p); setIdentity(""); setErr("");
    setScope(Object.fromEntries(p.Fields.map((f) => [f.Key, f.Default])));
    setPhase("connect");
  }
  const complete = prov?.Fields.every((f) => !f.Required || scope[f.Key]?.trim());

  async function check() {
    if (!prov) return;
    setBusy(true); setErr(""); setIdentity("");
    try { setIdentity((await api.connect(prov.Name, scope)).identity); }
    catch (e) { setErr((e as Error).message); }
    setBusy(false);
  }
  async function scan() {
    if (!prov) return;
    setBusy(true); setErr("");
    try { await api.scan(prov.Name, scope, useAgent); setPhase("scanning"); }
    catch (e) { setErr((e as Error).message); }
    setBusy(false);
  }

  if (phase === "scanning") {
    return (
      <section className="stack">
        <h1>{scanState === "error" ? "The scan stopped" : "Scanning and analyzing"}</h1>
        <p className="note">
          {scanState === "error" ? jobs?.scan?.error :
            "Discovery is read-only. This can take a few minutes on a large account."}
        </p>
        <div className="log" role="log" aria-live="polite">{jobs?.log || "Starting…"}</div>
        {scanState === "error" && <div className="actions"><button className="btn" onClick={() => setPhase("connect")}>Back</button></div>}
      </section>
    );
  }

  return (
    <section className="stack">
      <h1>Which cloud are you importing from?</h1>
      <p className="note">Pick one, connect it read-only, and the analyzer will rank everything it finds by risk.</p>
      <div className="choices" role="group" aria-label="Cloud provider">
        {providers.map((p) => (
          <button key={p.Name} className="choice" aria-pressed={prov?.Name === p.Name} onClick={() => pick(p)}>
            <b>{p.Label}</b>
            <span>via {p.Engine}</span>
            {p.Missing?.length ? <span className="warn">Missing: {p.Missing.join(", ")}</span> : <span className="ok">Tools found</span>}
          </button>
        ))}
      </div>

      {prov && (
        <form className="panel stack" onSubmit={(e) => { e.preventDefault(); identity ? scan() : check(); }}>
          <h2>Connect {prov.Label}</h2>
          {prov.Missing?.length ? <p className="verdict red">Missing {prov.Missing.join(", ")}. In your terminal run <code>tf-importium setup --provider {prov.Name}</code>, then reload.</p> : null}
          {prov.Fields.map((f) => (
            <label key={f.Key} className="field">
              <span>{f.Label}</span>
              <input value={scope[f.Key] ?? ""} placeholder={f.Placeholder} required={f.Required}
                onChange={(e) => { setScope({ ...scope, [f.Key]: e.target.value }); setIdentity(""); }} />
            </label>
          ))}
          {identity && <p className="verdict green"><b>Connected as</b> {identity}</p>}
          {err && <p className="verdict red" role="alert">{err}</p>}
          {agentOK && (
            <label className="check">
              <input type="checkbox" checked={useAgent} onChange={(e) => setUseAgent(e.target.checked)} />
              <span>Let the analyzer agent write the summary. It sees only resource types, rule-based risks and counts, never IDs or values.</span>
            </label>
          )}
          <div className="actions">
            {!identity
              ? <button className="btn" disabled={busy || !complete || !!prov.Missing?.length}>{busy ? "Checking…" : "Check connection"}</button>
              : <button className="btn" disabled={busy}>{busy ? "Starting…" : "Scan and analyze"}</button>}
            {hasResults && <button type="button" className="btn ghost" onClick={onDone}>Back to results</button>}
          </div>
        </form>
      )}
    </section>
  );
}
