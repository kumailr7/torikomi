export type Risk = "low" | "medium" | "high";
export type Status = "pending" | "green" | "red" | "imported" | "skipped" | "rolledback";

export interface Resource {
  address: string; type: string; name: string; id: string; category: string; wave: number;
  risk: Risk; reasons: string[] | null; disposition: "import" | "review" | "skip";
  tfName?: string; managedAs?: string; complexity: number; dependsOn: string[] | null; usedBy: string[] | null;
}
export interface Suggestion { address: string; attr: string; kind: string; live: string; remove: boolean }
export interface Gate { notes?: string[]; suggest?: Suggestion[]; add: number; change: number; destroy: number; import: number; green: boolean; problems: string[] | null }
export interface Step {
  id: number; title: string; wave: number; category: string; risk: Risk;
  resources: string[]; status: Status; gate?: Gate; note?: string; target?: string; backup?: string;
}
export interface Checklist {
  session: { provider: string; engine: string; identity: string };
  resources: Resource[]; steps: Step[];
  summary: { total: number; byRisk: Partial<Record<Risk, number>>; skippable: number; redactions: number; complexity: string };
  narrative: string; watchOuts: string[] | null; agentUsed: boolean; agentModel?: string;
}
export interface Field { Key: string; Label: string; Default: string; Placeholder: string; Required: boolean }
export interface Provider { Name: string; Label: string; Engine: string; Fields: Field[]; Missing: string[] | null }
export interface Jobs { running: number[]; log: string; scan: { state: "" | "idle" | "running" | "done" | "error"; error?: string } }

export const WAVES = ["Foundation and network", "Identity and security", "Data", "Compute", "Edge and DNS"];
export const STATUS_LABEL: Record<Status, string> = {
  pending: "Not checked", green: "Clean", red: "Blocked", imported: "Imported", skipped: "Skipped", rolledback: "Rolled back",
};

export type LLMStatus = {
  id: string; label: string; model: string; source: "env" | "saved" | "local" | "none";
  needsKey: boolean; needsUrl: boolean; keyEnv: string; hint?: string; active: boolean;
};
export type LLMInfo = { providers: LLMStatus[]; current: string };
