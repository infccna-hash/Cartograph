// Tiny API client. The server may protect reads with a "view token"
// (CARTOGRAPH_VIEW_TOKEN). We keep it in sessionStorage only: it is gone
// when the tab closes, and it is never put in the URL.

const KEY = "cartograph.viewToken";

export class NeedToken extends Error {}

export function setToken(t: string) {
  sessionStorage.setItem(KEY, t);
}

export async function get<T>(path: string): Promise<T> {
  const token = sessionStorage.getItem(KEY);
  const res = await fetch(path, { headers: token ? { Authorization: `Bearer ${token}` } : {} });
  if (res.status === 401) throw new NeedToken("view token required");
  if (res.status === 404) throw new Error("not found yet (no run with this data)");
  if (!res.ok) throw new Error(`${res.status} ${res.statusText}`);
  return (await res.json()) as T;
}
