"use client";
import { useCallback, useEffect, useState } from "react";
import { api } from "../lib/api";
import type { Checklist, Jobs } from "../lib/types";
import { Setup } from "../components/Setup";
import { Overview } from "../components/Overview";
import { ChecklistView } from "../components/Checklist";
import { MapView } from "../components/MapView";
import { AgentSettings } from "../components/AgentSettings";

type View = "setup" | "overview" | "checklist" | "map" | "settings";
const TABS: { id: View; label: string }[] = [
  { id: "overview", label: "Overview" }, { id: "checklist", label: "Checklist" }, { id: "map", label: "Map" },
];

export default function Home() {
  const [cl, setCl] = useState<Checklist | null>(null);
  const [jobs, setJobs] = useState<Jobs | null>(null);
  const [view, setView] = useState<View | null>(null);
  const [sel, setSel] = useState(0);
  const [offline, setOffline] = useState(false);

  const refresh = useCallback(async () => {
    try {
      const [c, j] = await Promise.all([api.checklist(), api.jobs()]);
      setCl(c); setJobs(j); setOffline(false);
      setView((v) => v ?? (c ? "overview" : "setup"));
    } catch { setOffline(true); }
  }, []);

  useEffect(() => {
    refresh();
    const t = setInterval(() => { if (document.visibilityState === "visible") refresh(); }, 3000);
    return () => clearInterval(t);
  }, [refresh]);

  const current = view ?? "setup";
  const onDone = useCallback(async () => { await refresh(); setView("overview"); }, [refresh]);

  return (
    <>
      <a className="skip" href="#main">Skip to content</a>
      <header className="top">
        <div className="wrap top-in">
          <div className="brand">Torikomi</div>
          <div className="who">{cl ? `${cl.session.provider} via ${cl.session.engine}, ${cl.session.identity}` : ""}</div>
          <nav className="tabs" aria-label="Views">
            {cl && TABS.map((t) => (
              <button key={t.id} className="tab" aria-current={current === t.id ? "page" : undefined} onClick={() => setView(t.id)}>{t.label}</button>
            ))}
            <button className="tab" aria-current={current === "setup" ? "page" : undefined} onClick={() => setView("setup")}>{cl ? "New scan" : "Connect"}</button>
            <button className="tab" aria-current={current === "settings" ? "page" : undefined} onClick={() => setView("settings")}>Settings</button>
          </nav>
        </div>
      </header>
      <main id="main" className="wrap">
        {offline && <p className="verdict red" role="alert">Cannot reach the Torikomi server. Is <code>torikomi ui</code> still running?</p>}
        {current === "setup" && <Setup jobs={jobs} onDone={onDone} hasResults={!!cl} />}
        {current === "settings" && (
          <section className="stack">
            <h1>Settings</h1>
            <h2>AI summary provider</h2>
            <p className="note">Optional. A model can write the plain-language summary and step notes. It sees only resource types, rule-based risks and counts, never IDs or values, and it cannot change a risk tier or the clean check. Turn it on per scan with the checkbox on the connect screen.</p>
            <AgentSettings standalone />
          </section>
        )}
        {cl && current === "overview" && <Overview cl={cl} go={setView} />}
        {cl && current === "checklist" && <ChecklistView cl={cl} jobs={jobs} sel={sel || cl.steps[0]?.id} setSel={setSel} refresh={refresh} />}
        {cl && current === "map" && <MapView cl={cl} />}
      </main>
    </>
  );
}
