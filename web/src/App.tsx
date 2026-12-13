import { useCallback, useEffect, useState } from "react";
import { get, NeedToken, setToken } from "./api";
import type { Collector, Diagnosis, RunInfo, StoredEvent, Topology } from "./types";
import { TopologyMap } from "./TopologyMap";
import { DiagnosisCard } from "./DiagnosisCard";

type Tab = "overview" | "topology" | "diagnoses" | "events";
const REFRESH_MS = 30_000; // collectors usually run every few minutes

export function App() {
  const [collectors, setCollectors] = useState<Collector[]>([]);
  const [current, setCurrent] = useState<string>("");
  const [tab, setTab] = useState<Tab>("overview");
  const [runs, setRuns] = useState<RunInfo[]>([]);
  const [topo, setTopo] = useState<Topology | null>(null);
  const [diags, setDiags] = useState<Diagnosis[] | null>(null);
  const [events, setEvents] = useState<StoredEvent[]>([]);
  const [error, setError] = useState<string>("");
  const [needToken, setNeedToken] = useState(false);

  const fail = (e: unknown) => {
    if (e instanceof NeedToken) setNeedToken(true);
    else setError(String(e instanceof Error ? e.message : e));
  };

  const load = useCallback(async () => {
    try {
      const cs = await get<Collector[]>("/api/v1/collectors");
      setCollectors(cs);
      const id = current || cs[0]?.id || "";
      if (!current && id) setCurrent(id);
      if (!id) return;
      const enc = encodeURIComponent(id);
      setRuns(await get<RunInfo[]>(`/api/v1/collectors/${enc}/runs?limit=20`));
      setTopo(await get<Topology>(`/api/v1/collectors/${enc}/topology`));
      setEvents(await get<StoredEvent[]>(`/api/v1/events?collector=${enc}&limit=200`));
      // The first run has nothing to compare with, so no diagnoses yet.
      setDiags(await get<Diagnosis[]>(`/api/v1/collectors/${enc}/diagnoses`).catch(() => null));
      setError("");
    } catch (e) {
      fail(e);
    }
  }, [current]);

  useEffect(() => {
    load();
    const t = setInterval(load, REFRESH_MS);
    return () => clearInterval(t);
  }, [load]);

  if (needToken) {
    return (
      <main className="login">
        <h1>Cartograph</h1>
        <p>This server needs a view token (CARTOGRAPH_VIEW_TOKEN).</p>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            const v = new FormData(e.currentTarget).get("token");
            setToken(String(v ?? ""));
            setNeedToken(false);
            load();
          }}
        >
          <input name="token" type="password" autoFocus placeholder="view token" />
          <button type="submit">Open</button>
        </form>
      </main>
    );
  }

  const problems = (diags ?? []).filter((d) => d.severity !== "info");

  return (
    <>
      <header>
        <h1>Cartograph</h1>
        <select value={current} onChange={(e) => setCurrent(e.target.value)} aria-label="Collector">
          {collectors.map((c) => (
            <option key={c.id} value={c.id}>
              {c.id}
            </option>
          ))}
        </select>
        <nav>
          {(["overview", "topology", "diagnoses", "events"] as Tab[]).map((t) => (
            <button key={t} className={t === tab ? "active" : ""} onClick={() => setTab(t)}>
              {t}
              {t === "diagnoses" && problems.length > 0 && <span className="badge">{problems.length}</span>}
            </button>
          ))}
        </nav>
        <span className="mode">read-only: Cartograph observes and recommends, it never changes the network</span>
      </header>
      {error && <p className="error">{error}</p>}
      {collectors.length === 0 && !error && (
        <p className="empty">No collector has sent data yet. Start one with "cartograph collect --server ...".</p>
      )}
      <main>
        {tab === "overview" && <Overview topo={topo} runs={runs} problems={problems} collectors={collectors} />}
        {tab === "topology" && topo && <TopologyMap topo={topo} cutOff={problems.flatMap((d) => d.impact.cut_off ?? [])} />}
        {tab === "diagnoses" &&
          (diags === null ? (
            <p className="empty">No diagnoses yet: they need two runs to compare.</p>
          ) : diags.length === 0 ? (
            <p className="ok">No problem found in the latest run.</p>
          ) : (
            diags.map((d) => <DiagnosisCard key={d.id} d={d} />)
          ))}
        {tab === "events" && <Events events={events} />}
      </main>
    </>
  );
}

function Overview(p: { topo: Topology | null; runs: RunInfo[]; problems: Diagnosis[]; collectors: Collector[] }) {
  const s = p.topo?.summary;
  return (
    <section className="overview">
      <div className="tiles">
        <Tile label="network devices" value={s?.network_devices} />
        <Tile label="hosts" value={s?.hosts} />
        <Tile label="verified links" value={s?.links_verified} />
        <Tile label="one-sided links" value={s?.links_reported} />
        <Tile label="open problems" value={p.problems.length} alert={p.problems.length > 0} />
      </div>
      <h2>Latest problems</h2>
      {p.problems.length === 0 ? <p className="ok">None.</p> : p.problems.map((d) => <p key={d.id}>{d.title}</p>)}
      <h2>Recent runs</h2>
      <table>
        <thead>
          <tr>
            <th>run</th>
            <th>devices</th>
            <th>hosts</th>
            <th>links (verified / one-sided / inferred)</th>
            <th>received</th>
          </tr>
        </thead>
        <tbody>
          {p.runs.map((r) => (
            <tr key={r.run_id}>
              <td>{r.run_id}</td>
              <td>{r.summary.network_devices}</td>
              <td>{r.summary.hosts}</td>
              <td>
                {r.summary.links_verified} / {r.summary.links_reported} / {r.summary.links_inferred}
              </td>
              <td>{new Date(r.received_at).toLocaleString()}</td>
            </tr>
          ))}
        </tbody>
      </table>
      {p.topo && p.topo.warnings.length > 0 && (
        <>
          <h2>Warnings from the latest run</h2>
          <ul>
            {p.topo.warnings.map((w) => (
              <li key={w}>{w}</li>
            ))}
          </ul>
        </>
      )}
    </section>
  );
}

function Tile(p: { label: string; value?: number; alert?: boolean }) {
  return (
    <div className={p.alert ? "tile alert" : "tile"}>
      <div className="value">{p.value ?? "-"}</div>
      <div className="label">{p.label}</div>
    </div>
  );
}

function Events({ events }: { events: StoredEvent[] }) {
  if (events.length === 0) return <p className="empty">No events yet.</p>;
  return (
    <table className="events">
      <thead>
        <tr>
          <th>when</th>
          <th>severity</th>
          <th>kind</th>
          <th>what</th>
        </tr>
      </thead>
      <tbody>
        {events.map((e) => (
          <tr key={e.collector + e.key} className={e.severity}>
            <td>{new Date(e.observed_at).toLocaleString()}</td>
            <td>{e.severity}</td>
            <td>{e.kind}</td>
            <td>
              {e.summary}
              <details>
                <summary>evidence ({e.evidence.length})</summary>
                <ul>
                  {e.evidence.map((x, i) => (
                    <li key={i}>
                      {x.detail} <code>{x.source}</code>
                    </li>
                  ))}
                </ul>
              </details>
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}
