import { useMemo, useState } from "react";
import type { Device, Link, Topology } from "./types";

// A deliberately simple, deterministic layout: network devices on a circle,
// each host just outside the device it is plugged into. The same topology
// always draws the same way, so two runs can be compared by eye.

const W = 900;
const H = 640;
const R = 210; // circle of network devices
const HOST_R = 90; // how far hosts sit outside their switch

interface Pos {
  x: number;
  y: number;
}

function layout(t: Topology): Map<string, Pos> {
  const pos = new Map<string, Pos>();
  const net = t.devices.filter((d) => d.kind === "network-device").sort((a, b) => a.name.localeCompare(b.name));
  net.forEach((d, i) => {
    const a = (2 * Math.PI * i) / Math.max(net.length, 1) - Math.PI / 2;
    pos.set(d.id, { x: W / 2 + R * Math.cos(a), y: H / 2 + R * Math.sin(a) });
  });
  const hosts = t.devices.filter((d) => d.kind === "host");
  const perParent = new Map<string, number>();
  let loose = 0;
  for (const h of hosts) {
    const l = t.links.find((l) => l.a.device === h.id || l.b.device === h.id);
    const parent = l ? (l.a.device === h.id ? l.b.device : l.a.device) : "";
    const pp = pos.get(parent);
    if (pp) {
      const n = perParent.get(parent) ?? 0;
      perParent.set(parent, n + 1);
      const a = Math.atan2(pp.y - H / 2, pp.x - W / 2) + (n - 0.5) * 0.35;
      pos.set(h.id, { x: pp.x + HOST_R * Math.cos(a), y: pp.y + HOST_R * Math.sin(a) });
    } else {
      // A host we only know by IP (no switch port): park it along the bottom.
      pos.set(h.id, { x: 60 + loose * 110, y: H - 30 });
      loose++;
    }
  }
  return pos;
}

// "R1.lab.local" -> "R1", but keep IP addresses whole.
function label(name: string) {
  return /^\d+\.\d+\.\d+\.\d+$/.test(name) ? name : name.split(".")[0];
}

function linkClass(l: Link) {
  return `link ${l.status}${l.stp_blocked ? " blocked" : ""}`;
}

export function TopologyMap({ topo, cutOff }: { topo: Topology; cutOff: string[] }) {
  const pos = useMemo(() => layout(topo), [topo]);
  const [sel, setSel] = useState<Device | null>(null);
  const cut = new Set(cutOff);

  return (
    <section className="topo">
      <svg viewBox={`0 0 ${W} ${H}`} role="img" aria-label="Topology map">
        {topo.links.map((l) => {
          const a = pos.get(l.a.device);
          const b = pos.get(l.b.device);
          if (!a || !b) return null;
          return (
            <g key={l.id}>
              <line className={linkClass(l)} x1={a.x} y1={a.y} x2={b.x} y2={b.y}>
                <title>
                  {l.a.port} ↔ {l.b.port} ({l.status}
                  {l.stp_blocked ? ", STP blocking" : ""}; {l.protocols.join(", ")})
                </title>
              </line>
            </g>
          );
        })}
        {topo.devices.map((d) => {
          const p = pos.get(d.id);
          if (!p) return null;
          const cls = `node ${d.kind} ${d.status}${cut.has(d.name) ? " cut" : ""}${topo.collector === d.id ? " collector" : ""}`;
          return (
            <g key={d.id} className={cls} transform={`translate(${p.x},${p.y})`} onClick={() => setSel(d)}>
              {d.kind === "host" ? <circle r={14} /> : <rect x={-30} y={-16} width={60} height={32} rx={6} />}
              <text y={d.kind === "host" ? 30 : 34}>{label(d.name)}</text>
            </g>
          );
        })}
      </svg>
      <aside>
        <h3>Legend</h3>
        <ul className="legend">
          <li><span className="sw verified" /> verified link: both ends report each other</li>
          <li><span className="sw reported" /> one-sided: only one end reports it</li>
          <li><span className="sw inferred" /> inferred: host placed from a MAC table</li>
          <li><span className="sw blocked" /> blocked by spanning tree</li>
          <li><span className="dot cut" /> cut off by a current problem</li>
        </ul>
        {sel ? <DeviceInfo d={sel} /> : <p>Click a device for its details.</p>}
      </aside>
    </section>
  );
}

function DeviceInfo({ d }: { d: Device }) {
  return (
    <div className="device">
      <h3>{d.name}</h3>
      <p>
        {d.kind}, <b>{d.status}</b>
        {d.management_ip && <> · management {d.management_ip}</>}
      </p>
      {(d.model || d.software) && (
        <p>
          {d.model} {d.software}
        </p>
      )}
      {d.interfaces && d.interfaces.length > 0 && (
        <table>
          <tbody>
            {d.interfaces.map((i) => (
              <tr key={i.name} className={i.oper_status === "up" ? "" : "down"}>
                <td>{i.name}</td>
                <td>
                  {i.admin_status}/{i.oper_status}
                </td>
                <td>{(i.ips ?? []).join(" ")}</td>
                <td>{i.mode === "access" ? `vlan ${i.access_vlan}` : i.mode}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      <details>
        <summary>Evidence ({d.evidence.length})</summary>
        <ul>
          {d.evidence.map((x, i) => (
            <li key={i}>
              {x.detail} <code>{x.source}</code>
            </li>
          ))}
        </ul>
      </details>
    </div>
  );
}
