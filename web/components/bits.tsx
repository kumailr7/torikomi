import type { Risk, Status } from "../lib/types";

export function Badge({ risk }: { risk: Risk }) {
  return <span className={`badge ${risk}`}>{risk} risk</span>;
}

const PATHS: Record<Status, string> = {
  green: "M5 12l4 4 10-10", imported: "M3 12l4 4 6-8M11 16l2 2 8-10",
  red: "M6 6l12 12M18 6L6 18", pending: "M12 5v7l4 2", skipped: "M6 12h12", rolledback: "M9 7L4 12l5 5M4 12h12a4 4 0 010 8h-3",
};

export function StatusIcon({ status }: { status: Status }) {
  return (
    <svg className={`ico s-${status}`} viewBox="0 0 24 24" aria-hidden="true">
      {status === "pending" && <circle cx="12" cy="12" r="9" />}
      <path d={PATHS[status]} />
    </svg>
  );
}
