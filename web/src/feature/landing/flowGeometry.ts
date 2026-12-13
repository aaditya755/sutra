/**
 * Layouts of the hero diagram: your services -> Sutra server (2 replicas, with
 * Postgres and GCS) -> a worker pool that long-polls for tasks. HTML cards sit
 * over the SVG at the same coordinates (as percentages), so lines meet card
 * edges at any width. "wide" is for tablets and desktops, "compact" is a
 * vertical layout for phones.
 */
export interface Box { cx: number; cy: number; w: number; h: number }
export interface Anchor { x: number; y: number; align?: "left" | "right" }
export interface FlowLayout {
  W: number;
  H: number;
  services: Box[];
  server: Box;
  replicas: Box[];
  postgres: Box;
  gcs: Box;
  workers: Box[];
  servicesLabel: Anchor;
  workersLabel: Anchor;
  /** service i -> server */
  svcPaths: string[];
  /** server -> worker j (walk backwards for worker -> server) */
  wrkPaths: string[];
  toPostgres: string;
  toGcs: string;
}

function wide(): FlowLayout {
  const W = 680, H = 420;
  const svcX = 2, svcW = 150, wrkW = 150, wrkL = W - 2 - wrkW;
  const ys = [100, 195, 290];
  const server = { cx: 340, cy: 152, w: 196, h: 128 };
  const sL = server.cx - server.w / 2, sR = server.cx + server.w / 2, sB = server.cy + server.h / 2;
  const postgres = { cx: 340, cy: 286, w: 196, h: 62 };
  const gcs = { cx: 340, cy: 376, w: 196, h: 50 };
  return {
    W, H, server, postgres, gcs,
    services: ys.map((cy) => ({ cx: svcX + svcW / 2, cy, w: svcW, h: 56 })),
    workers: ys.map((cy) => ({ cx: wrkL + wrkW / 2, cy, w: wrkW, h: 56 })),
    replicas: [
      { cx: server.cx, cy: server.cy - 6, w: server.w - 24, h: 34 },
      { cx: server.cx, cy: server.cy + 38, w: server.w - 24, h: 34 },
    ],
    servicesLabel: { x: svcX, y: 52, align: "left" },
    workersLabel: { x: W - 2, y: 52, align: "right" },
    svcPaths: ys.map((y) => `M${svcX + svcW} ${y} C${svcX + svcW + 56} ${y} ${sL - 52} ${server.cy} ${sL} ${server.cy}`),
    wrkPaths: ys.map((y) => `M${sR} ${server.cy} C${sR + 52} ${server.cy} ${wrkL - 56} ${y} ${wrkL} ${y}`),
    toPostgres: `M${server.cx} ${sB} V${postgres.cy - postgres.h / 2}`,
    toGcs: `M${sR - 18} ${sB} C${sR + 40} ${sB + 40} ${sR + 46} ${gcs.cy} ${gcs.cx + gcs.w / 2} ${gcs.cy}`,
  };
}

function compact(): FlowLayout {
  const W = 360, H = 480;
  const xs = [62, 180, 298];
  const server = { cx: 180, cy: 168, w: 240, h: 64 };
  const sL = server.cx - server.w / 2, sR = server.cx + server.w / 2, sB = server.cy + server.h / 2, sT = server.cy - server.h / 2;
  const wy = 296;
  const postgres = { cx: 92, cy: 436, w: 168, h: 60 };
  const gcs = { cx: 268, cy: 436, w: 168, h: 60 };
  const pT = postgres.cy - postgres.h / 2;
  return {
    W, H, server, postgres, gcs,
    services: xs.map((cx) => ({ cx, cy: 56, w: 104, h: 50 })),
    workers: xs.map((cx) => ({ cx, cy: wy, w: 88, h: 50 })),
    replicas: [
      { cx: server.cx - 58, cy: server.cy + 8, w: 104, h: 30 },
      { cx: server.cx + 58, cy: server.cy + 8, w: 104, h: 30 },
    ],
    servicesLabel: { x: W / 2, y: 14 },
    workersLabel: { x: W / 2, y: wy + 40 },
    svcPaths: xs.map((cx) => `M${cx} 81 C${cx} 106 ${server.cx} 104 ${server.cx} ${sT}`),
    wrkPaths: xs.map((cx) => `M${server.cx} ${sB} C${server.cx} ${sB + 30} ${cx} ${wy - 55} ${cx} ${wy - 25}`),
    toPostgres: `M${sL} ${server.cy} H24 C14 ${server.cy} 12 ${server.cy + 10} 12 ${server.cy + 20} V${pT - 20} C12 ${pT - 8} 30 ${pT} 46 ${pT}`,
    toGcs: `M${sR} ${server.cy} H336 C346 ${server.cy} 348 ${server.cy + 10} 348 ${server.cy + 20} V${pT - 20} C348 ${pT - 8} 330 ${pT} 314 ${pT}`,
  };
}

export const LAYOUTS = { wide: wide(), compact: compact() };

export const pct = (v: number, of: number) => `${(v / of) * 100}%`;
export const place = (b: Box, L: FlowLayout) => ({
  left: pct(b.cx - b.w / 2, L.W),
  top: pct(b.cy - b.h / 2, L.H),
  width: pct(b.w, L.W),
  height: pct(b.h, L.H),
});

export const SERVICES = ["order-service", "import-service", "billing"];
export const WORKERS = ["worker-1", "worker-2", "worker-3"];
