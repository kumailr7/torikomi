"use client";
import { useCallback, useEffect, useState } from "react";
import { api } from "../lib/api";
import type { LLMInfo, LLMStatus } from "../lib/types";

const where: Record<LLMStatus["source"], string> = {
  env: "key from environment", saved: "key saved", local: "no key needed", none: "no key yet",
};

export function AgentSettings({ useAgent = false, setUseAgent, ready: readyProp, onReady, standalone = false }: {
  useAgent?: boolean; setUseAgent?: (v: boolean) => void; ready?: boolean; onReady?: (v: boolean) => void; standalone?: boolean;
}) {
  const [info, setInfo] = useState<LLMInfo | null>(null);
  const [open, setOpen] = useState(standalone);
  const [id, setId] = useState("");
  const [model, setModel] = useState("");
  const [key, setKey] = useState("");
  const [msg, setMsg] = useState("");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);

  const apply = useCallback((i: LLMInfo) => {
    setInfo(i); onReady?.(!!i.current);
    const a = i.providers.find((p) => p.active) ?? i.providers[0];
    setId((cur) => cur || a.id);
    setModel((cur) => cur || a.model);
  }, [onReady]);
  useEffect(() => { api.llm().then(apply).catch((e) => setErr(String(e.message))); }, [apply]);

  const ready = readyProp ?? !!info?.current;
  const sel = info?.providers.find((p) => p.id === id);
  function choose(next: string) {
    setId(next); setKey(""); setMsg(""); setErr("");
    setModel(info?.providers.find((p) => p.id === next)?.model ?? "");
  }
  async function run(fn: () => Promise<void>) {
    setBusy(true); setErr(""); setMsg("");
    try { await fn(); } catch (e) { setErr((e as Error).message); }
    setBusy(false);
  }
  const save = () => run(async () => { apply(await api.saveLLM(id, model, key)); setKey(""); setMsg("Saved and selected."); });
  const test = () => run(async () => { setMsg("Working: " + (await api.testLLM()).ok); });
  const remove = () => run(async () => { apply(await api.removeLLM(id)); setMsg("Saved key removed."); });

  return (
    <div className="stack">
      {!standalone && <label className="check">
        <input type="checkbox" checked={useAgent} disabled={!ready} onChange={(e) => setUseAgent?.(e.target.checked)} />
        <span>
          Let an AI model write the summary. It sees only resource types, rule-based risks and counts, never IDs or values.
          {ready ? <> Using <b>{info?.current}</b>.</> : " Add a provider key below first."}
        </span>
      </label>}
      {!standalone && <button type="button" className="btn ghost" aria-expanded={open} onClick={() => setOpen(!open)}>
        {open ? "Hide AI provider settings" : "AI provider and API key"}
      </button>}
      {open && info && (
        <div className="panel stack">
          <label className="field">
            <span>Provider</span>
            <select value={id} onChange={(e) => choose(e.target.value)}>
              {info.providers.map((p) => (
                <option key={p.id} value={p.id}>{p.label} ({where[p.source]}){p.active ? " - active" : ""}</option>
              ))}
            </select>
          </label>
          {sel?.hint && <p className="note">{sel.hint}</p>}
          <label className="field">
            <span>Model</span>
            <input value={model} onChange={(e) => setModel(e.target.value)} placeholder="model name" autoComplete="off" spellCheck={false} />
          </label>
          {sel?.needsKey && (
            <label className="field">
              <span>API key</span>
              <input type="password" value={key} onChange={(e) => setKey(e.target.value)} autoComplete="off" spellCheck={false}
                placeholder={sel.source === "none" ? `Paste key (or set ${sel.keyEnv})` : sel.source === "env" ? `Using ${sel.keyEnv} from the environment` : "Saved. Paste to replace"} />
            </label>
          )}
          {sel?.needsUrl && <p className="note">This provider needs an endpoint. Set it in a terminal: <code>torikomi llm set {sel.id} --base-url URL --model NAME</code></p>}
          <p className="note">Keys are write-only here and stored in <code>~/.torikomi/llm.json</code> (mode 0600). An environment variable always wins. Prefer that on shared machines.</p>
          {msg && <p className="verdict green">{msg}</p>}
          {err && <p className="verdict red" role="alert">{err}</p>}
          <div className="actions">
            <button type="button" className="btn" disabled={busy || !model || (sel?.needsKey && !key && sel.source === "none")} onClick={save}>{busy ? "Working…" : "Save and use"}</button>
            <button type="button" className="btn ghost" disabled={busy || !ready} onClick={test}>Test</button>
            {sel?.source === "saved" && <button type="button" className="btn ghost" disabled={busy} onClick={remove}>Remove saved key</button>}
          </div>
        </div>
      )}
    </div>
  );
}
