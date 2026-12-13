"use client";
import { useMemo, useState } from "react";
import { Badge } from "./bits";
import { WAVES, type Checklist, type Resource } from "../lib/types";

const COLW = 270, W = 220, H = 36, GAP = 12, TOP = 44, PAD = 20;

export function MapView({ cl }: { cl: Checklist }) {
  const [focus, setFocus] = useState<string | null>(null);
  const { cols, pos, width, height } = useMemo(() => {
    const by = new Map<number, Resource[]>();
    cl.resources.filter((r) => r.disposition !== "skip").forEach((r) => by.set(r.wave, [...(by.get(r.wave) ?? []), r]));
    const waves = [...by.keys()].sort((a, b) => a - b);
    const pos = new Map<string, { x: number; y: number; r: Resource }>();
    let rows = 0;
    waves.forEach((w, c) => {
      const rs = by.get(w)!.sort((a, b) => (a.address < b.address ? -1 : 1));
      rows = Math.max(rows, rs.length);
      rs.forEach((r, i) => pos.set(r.address, { x: PAD + c * COLW, y: TOP + i * (H + GAP), r }));
    });
    return { cols: waves, pos, width: PAD * 2 + waves.length * COLW, height: TOP + rows * (H + GAP) + PAD };
  }, [cl]);

  const cur = focus ? pos.get(focus)?.r : undefined;
  const related = new Set<string>(cur ? [cur.address, ...(cur.dependsOn ?? []), ...(cur.usedBy ?? [])] : []);
  const edges: { a: string; b: string; d: string }[] = [];
  pos.forEach((p, a) => (p.r.dependsOn ?? []).forEach((b) => {
    const q = pos.get(b); if (!q) return;
    let x1 = p.x, x2 = q.x + W; const y1 = p.y + H / 2, y2 = q.y + H / 2;
    if (q.x >= p.x) { x1 = p.x + W; x2 = q.x; }
    const mx = (x1 + x2) / 2;
    edges.push({ a, b, d: `M${x1} ${y1} C${mx} ${y1} ${mx} ${y2} ${x2} ${y2}` });
  }));

  return (
    <section className="stack">
      <div className="panel-head">
        <h1>Infrastructure map</h1>
        <a className="btn ghost" href="/api/diagram.drawio" download="infrastructure.drawio">Download for draw.io</a>
      </div>
      <p className="note">Built from the discovered resources before any import. Arrows point from a resource to what it needs. For a plan-level view run <code>tf-importium rover</code>.</p>
      <div className="mapbox">
        <svg width={width} height={height} viewBox={`0 0 ${width} ${height}`} role="img" aria-label="Infrastructure map">
          {cols.map((w, c) => <text key={w} className="colhead" x={PAD + c * COLW} y={24}>{WAVES[w] ?? "Other"}</text>)}
          {edges.map((e) => <path key={e.a + e.b} className={`edge ${focus && (e.a === focus || e.b === focus) ? "on" : ""}`} d={e.d} />)}
          {[...pos.entries()].map(([a, p]) => (
            <g key={a} className={`node ${p.r.risk} ${focus && !related.has(a) ? "dim" : ""}`} tabIndex={0} role="button"
              aria-label={`${a}, ${p.r.risk} risk`} transform={`translate(${p.x},${p.y})`}
              onClick={() => setFocus(a)} onKeyDown={(e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); setFocus(a); } }}>
              <rect width={W} height={H} rx={6} />
              <text x={10} y={15}>{p.r.type.replace(/^(aws|google|azurerm)_/, "")}</text>
              <text x={10} y={29}>{p.r.name.replace(/^tfer--/, "").slice(0, 34)}</text>
            </g>
          ))}
        </svg>
      </div>
      <div className="detail note">
        {cur ? <><b>{cur.address}</b> <Badge risk={cur.risk} />
          <p>Depends on {(cur.dependsOn ?? []).length}, used by {(cur.usedBy ?? []).length}. {(cur.reasons ?? []).join(" ")}</p></>
          : "Select a resource to see what it depends on and what depends on it."}
      </div>
    </section>
  );
}
