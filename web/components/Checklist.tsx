"use client";
import { Fragment } from "react";
import { api } from "../lib/api";
import { Badge, StatusIcon } from "./bits";
import { STATUS_LABEL, WAVES, type Checklist as CL, type Jobs, type Step } from "../lib/types";

export function ChecklistView({ cl, jobs, sel, setSel, refresh }: {
  cl: CL; jobs: Jobs | null; sel: number; setSel: (n: number) => void; refresh: () => void;
}) {
  const running = jobs?.running ?? [];
  const step = cl.steps.find((s) => s.id === sel) ?? cl.steps[0];
  let lastWave = -1;
  return (
    <div className="split">
      <ol className="steps">
        {cl.steps.map((s) => {
          const head = s.wave !== lastWave;
          lastWave = s.wave;
          return (
            <Fragment key={s.id}>
              {head && <li className="wave-head">Wave {s.wave + 1}: {WAVES[s.wave] ?? "Other"}</li>}
              <li>
                <button className="step" aria-current={s.id === step?.id} onClick={() => setSel(s.id)}>
                  <StatusIcon status={s.status} />
                  <span>
                    <span className="t">{s.id}. {s.title}</span>
                    <span className="sub"> {running.includes(s.id) ? "Planning" : STATUS_LABEL[s.status]}</span>
                  </span>
                  <Badge risk={s.risk} />
                </button>
              </li>
            </Fragment>
          );
        })}
      </ol>
      {step ? <StepPanel cl={cl} step={step} busy={running.includes(step.id)} log={jobs?.log ?? ""} refresh={refresh} /> : <p>No steps.</p>}
    </div>
  );
}

function StepPanel({ cl, step, busy, log, refresh }: { cl: CL; step: Step; busy: boolean; log: string; refresh: () => void }) {
  const g = step.gate;
  const act = (f: () => Promise<void>) => () => f().then(refresh).catch(() => refresh());
  return (
    <div className="panel stack">
      <div className="panel-head"><h2>{step.id}. {step.title}</h2><Badge risk={step.risk} /></div>
      {step.note && <p className="note">{step.note}</p>}
      <div className="actions">
        <button className="btn" disabled={busy || step.status === "imported"} onClick={act(() => api.dryPlan(step.id))}>
          {busy ? "Planning…" : "Run dry plan"}
        </button>
        {step.status === "skipped"
          ? <button className="btn ghost" onClick={act(() => api.unskip(step.id))}>Put back</button>
          : <button className="btn ghost" onClick={act(() => api.skip(step.id))}>Skip this step</button>}
      </div>
      {g && (
        <div className={`verdict ${step.status === "green" ? "green" : g.destroy > 0 ? "red danger" : "red"}`}>
          <b>{step.status === "green" ? "Clean: zero add, zero change, zero destroy"
            : `Blocked: ${g.add} add, ${g.change} change, ${g.destroy} destroy`}</b>
          {g.problems?.length ? <ul>{g.problems.slice(0, 12).map((p) => <li key={p} className={/DESTROYED|REPLACED/.test(p) ? "destroy" : undefined}>{p}</li>)}</ul> : null}
        </div>
      )}
      {g?.notes?.length ? <p className="note">{g.notes.join(" ")}</p> : null}
      {g?.suggest?.length ? (
        <div className="stack">
          <h3>suggested config fixes</h3>
          <p className="note">Make the generated config match the live resource. Apply them in your terminal: <code>tf-importium fix --step {step.id}</code></p>
          <table>
            <thead><tr><th>Resource</th><th>Attribute</th><th>Change</th></tr></thead>
            <tbody>
              {g.suggest.slice(0, 20).map((x) => (
                <tr key={x.address + x.attr}>
                  <td className="addr">{x.address}</td><td className="addr">{x.attr}</td>
                  <td>{x.remove ? "remove it" : <>set to <code>{x.live}</code></>}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : null}
      {step.status === "imported" && step.target && <p className="note">Imported into <code>{step.target}</code>. Undo with <code>tf-importium rollback --step {step.id}</code></p>}
      <p className="note">Importing happens in your terminal, behind a typed confirmation: <code>tf-importium run --step {step.id}</code></p>
      <table>
        <thead><tr><th>Resource</th><th>Risk</th><th>Why</th><th>Complexity</th></tr></thead>
        <tbody>
          {step.resources.map((a) => {
            const r = cl.resources.find((x) => x.address === a);
            if (!r) return null;
            return (
              <tr key={a}>
                <td className="addr">{r.address}</td><td><Badge risk={r.risk} /></td>
                <td className="reasons">{(r.reasons ?? []).join(" ") || "No special concerns."}{r.tfName && r.tfName !== r.name ? <> Becomes <code>{r.type}.{r.tfName}</code>.</> : null}</td><td>{r.complexity}/10</td>
              </tr>
            );
          })}
        </tbody>
      </table>
      {log && <div className="log" role="log">{log.slice(-4000)}</div>}
    </div>
  );
}
