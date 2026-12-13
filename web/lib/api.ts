import type { Checklist, Jobs, LLMInfo, Provider } from "./types";

async function call<T>(path: string, method = "GET", body?: unknown): Promise<T> {
  const res = await fetch(path, {
    method,
    headers: { "X-Torikomi": "1", ...(body ? { "Content-Type": "application/json" } : {}) },
    body: body ? JSON.stringify(body) : undefined,
    cache: "no-store",
  });
  if (!res.ok) throw new Error((await res.text()).trim() || res.statusText);
  const text = await res.text();
  return (text ? JSON.parse(text) : undefined) as T;
}

export const api = {
  checklist: () => call<Checklist>("/api/checklist").catch(() => null),
  jobs: () => call<Jobs>("/api/jobs"),
  providers: () => call<{ providers: Provider[]; agentAvailable: boolean }>("/api/providers"),
  llm: () => call<LLMInfo>("/api/llm"),
  saveLLM: (provider: string, model: string, apiKey: string) => call<LLMInfo>("/api/llm", "POST", { provider, model, apiKey }),
  removeLLM: (provider: string) => call<LLMInfo>("/api/llm/remove", "POST", { provider }),
  testLLM: () => call<{ ok: string }>("/api/llm/test", "POST", {}),
  connect: (provider: string, scope: Record<string, string>) =>
    call<{ identity: string }>("/api/connect", "POST", { provider, scope }),
  scan: (provider: string, scope: Record<string, string>, useAgent: boolean) =>
    call<void>("/api/scan", "POST", { provider, scope, useAgent }),
  dryPlan: (id: number) => call<void>(`/api/steps/${id}/dryplan`, "POST"),
  skip: (id: number) => call<void>(`/api/steps/${id}/skip`, "POST"),
  unskip: (id: number) => call<void>(`/api/steps/${id}/unskip`, "POST"),
};
