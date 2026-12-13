// These types mirror the JSON the Go server returns. When a Go struct
// changes (internal/topology/model.go, internal/events/event.go,
// internal/diagnose/diagnose.go, internal/api/api.go), change them here too.

export interface Evidence {
  source: string;
  observed_at: string;
  detail: string;
}

export interface Summary {
  network_devices: number;
  hosts: number;
  links_verified: number;
  links_reported: number;
  links_inferred: number;
  segments: number;
  devices_verified: number;
  devices_reported: number;
}

export interface Collector {
  id: string;
  last_seen: string;
  last_run: string;
  runs: number;
}

export interface RunInfo {
  collector: string;
  run_id: string;
  generated_at: string;
  received_at: string;
  summary: Summary;
}

export interface Interface {
  name: string;
  mtu?: number;
  speed_mbps?: number;
  admin_status?: string;
  oper_status?: string;
  ips?: string[];
  mode?: string;
  access_vlan?: number;
}

export interface Device {
  id: string;
  kind: "network-device" | "host";
  name: string;
  status: "verified" | "reported" | "observed";
  management_ip?: string;
  platform?: string;
  model?: string;
  software?: string;
  addresses?: string[];
  interfaces?: Interface[];
  evidence: Evidence[];
}

export interface Endpoint {
  device: string;
  port: string;
}

export interface Link {
  id: string;
  a: Endpoint;
  b: Endpoint;
  status: "verified" | "reported" | "inferred";
  protocols: string[];
  stp_blocked?: boolean;
  evidence: Evidence[];
}

export interface Topology {
  generated_at: string;
  scope: string[];
  collector?: string;
  summary: Summary;
  devices: Device[];
  links: Link[];
  warnings: string[];
}

export interface StoredEvent {
  collector: string;
  run_id: string;
  key: string;
  kind: string;
  severity: "critical" | "warning" | "info";
  device: string;
  device_name: string;
  subject?: string;
  summary: string;
  observed_at: string;
  before?: string;
  after?: string;
  evidence: Evidence[];
}

export interface Diagnosis {
  id: string;
  title: string;
  severity: "critical" | "warning" | "info";
  confidence: "high" | "medium" | "low";
  explanation: string;
  devices: string[];
  symptoms: string[];
  evidence: Evidence[];
  ruled_out?: string[];
  impact: { cut_off: string[]; summary: string };
  verify?: string[];
  recommendations: string[];
}
