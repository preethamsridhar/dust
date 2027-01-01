// Draws Dust's pixel-art logo: the animated README banner (docs/images/banner-pixel.gif) and the
// pixel cube (apps/web/public/favicon.svg, also the sidebar logo, and docs/images/logo.svg).
//   node scripts/pixel-logo.mjs
import { writeFileSync } from "node:fs";
import { deflateSync } from "node:zlib";
import { fileURLToPath } from "node:url";
import gifenc from "gifenc";
const { GIFEncoder } = gifenc;

const root = fileURLToPath(new URL("..", import.meta.url));

// ---------------------------------------------------------------- palette (indexes are exact)

const hex = (h) => [parseInt(h.slice(1, 3), 16), parseInt(h.slice(3, 5), 16), parseInt(h.slice(5, 7), 16)];
const P = {
  sky0: "#0b0d1f", sky1: "#11142c", sky2: "#181b3a", sky3: "#201f47",
  star: "#e8e6ff", starDim: "#6e6a9e",
  shadow: "#05040f", rim: "#2a1a4d",
  // Letter gradient, top to bottom: amber, coral, pink, magenta, violet.
  g0: "#ffe08a", g1: "#ffc15e", g2: "#ff9a5a", g3: "#ff6f6f", g4: "#f2527f", g5: "#d9449b", g6: "#b443c4", g7: "#8a4de0",
  shine: "#fff7e6", shine2: "#ffe9c2",
  // The cube: light top, warm left, cool right.
  cTop0: "#fff1c9", cTop1: "#ffd58a", cLeft0: "#ff8f6b", cLeft1: "#e0567a", cRight0: "#9a4fd6", cRight1: "#6b3bb0",
  edge: "#fffaf0",
  text: "#c9c3ee", textDim: "#7d77b0", accent: "#ffd166",
  spark0: "#ffe08a", spark1: "#ff8fb1", spark2: "#a98bff", spark3: "#7fe3ff",
  ground: "#1d1a3f", ground2: "#27235a",
};
const names = Object.keys(P);
const palette = names.map((n) => hex(P[n]));
const C = Object.fromEntries(names.map((n, i) => [n, i]));

// ---------------------------------------------------------------- canvas

const W = 240, H = 72, SCALE = 4; // 960 x 288
function canvas() {
  const px = new Uint8Array(W * H);
  const set = (x, y, c) => {
    x = Math.round(x); y = Math.round(y);
    if (x >= 0 && y >= 0 && x < W && y < H) px[y * W + x] = c;
  };
  return { px, set };
}

// ---------------------------------------------------------------- glyphs

const BIG = {
  D: ["#######..", "########.", "##....###", "##.....##", "##.....##", "##.....##", "##.....##", "##.....##", "##....###", "########.", "#######.."],
  U: ["##.....##", "##.....##", "##.....##", "##.....##", "##.....##", "##.....##", "##.....##", "##.....##", "##.....##", "###...###", ".#######."],
  S: [".########", "#########", "##.......", "##.......", "########.", ".########", ".......##", ".......##", ".......##", "#########", "########."],
  T: ["#########", "#########", "...###...", "...###...", "...###...", "...###...", "...###...", "...###...", "...###...", "...###...", "...###..."],
};
const SMALL = {
  A: ["###", "#.#", "###", "#.#", "#.#"], C: ["###", "#..", "#..", "#..", "###"], D: ["##.", "#.#", "#.#", "#.#", "##."],
  E: ["###", "#..", "##.", "#..", "###"], H: ["#.#", "#.#", "###", "#.#", "#.#"], I: ["###", ".#.", ".#.", ".#.", "###"],
  K: ["#.#", "#.#", "##.", "#.#", "#.#"], L: ["#..", "#..", "#..", "#..", "###"], M: ["#.#", "###", "###", "#.#", "#.#"],
  N: ["##.", "#.#", "#.#", "#.#", "#.#"], O: ["###", "#.#", "#.#", "#.#", "###"], P: ["###", "#.#", "###", "#..", "#.."],
  R: ["##.", "#.#", "##.", "#.#", "#.#"], S: ["###", "#..", "###", "..#", "###"], T: ["###", ".#.", ".#.", ".#.", ".#."],
  U: ["#.#", "#.#", "#.#", "#.#", "###"], V: ["#.#", "#.#", "#.#", "#.#", ".#."], Y: ["#.#", "#.#", ".#.", ".#.", ".#."],
  "-": ["...", "...", "###", "...", "..."], ".": ["...", "...", "...", "...", ".#."], " ": ["...", "...", "...", "...", "..."],
  "·": ["...", "...", ".#.", "...", "..."], ">": ["#..", "##.", "###", "##.", "#.."],
};
function smallWidth(s) { return s.length * 4 - 1; }
function drawSmall(cv, s, x, y, c) {
  for (const ch of s) {
    const g = SMALL[ch] ?? SMALL[" "];
    g.forEach((row, j) => [...row].forEach((v, i) => v === "#" && cv.set(x + i, y + j, c)));
    x += 4;
  }
}

// ---------------------------------------------------------------- the cube

// An isometric cube, `s` wide: returns the colour of (x, y) or null.
function cubeAt(x, y, s) {
  const h = s / 2, q = s / 4;
  const cx = x + 0.5, cy = y + 0.5;
  if (Math.abs(cx - h) + 2 * Math.abs(cy - q) <= h) return cy < q * 0.9 ? "cTop0" : "cTop1";
  if (cx < h && cy >= q + cx / 2 && cy <= q + h + cx / 2) return cy - cx / 2 < q + h * 0.55 ? "cLeft0" : "cLeft1";
  if (cx >= h && cy >= q + (s - cx) / 2 && cy <= q + h + (s - cx) / 2) return cy - (s - cx) / 2 < q + h * 0.55 ? "cRight0" : "cRight1";
  return null;
}
function cubeEdge(x, y, s) {
  const h = s / 2, q = s / 4, cx = x + 0.5, cy = y + 0.5;
  // The two top edges meeting at the front corner, and the front vertical.
  const onLeft = cx <= h && Math.abs(cy - (q + cx / 2)) < 0.6;
  const onRight = cx >= h && Math.abs(cy - (q + (s - cx) / 2)) < 0.6;
  const onFront = Math.abs(cx - h) < 0.5 && cy > h && cy < q + s;
  return onLeft || onRight || onFront;
}

// ---------------------------------------------------------------- the banner

const GRAD = ["g0", "g1", "g2", "g3", "g4", "g5", "g6", "g7"];
const PX = 3; // one glyph pixel = 3x3 canvas pixels
const letters = "DUST";
const glyphW = 9 * PX, gap = 2 * PX, cubeS = 30;
const wordW = letters.length * glyphW + (letters.length - 1) * gap;
const totalW = cubeS + 10 + wordW;
const x0 = Math.round((W - totalW) / 2), top = 9;
const cubeX = x0, cubeY = top + 1;
const wordX = x0 + cubeS + 10;

// Stars: fixed places, each twinkling on its own phase.
let seed = 7;
const rnd = () => ((seed = (seed * 1103515245 + 12345) & 0x7fffffff) / 0x7fffffff);
const stars = Array.from({ length: 46 }, () => ({ x: Math.floor(rnd() * W), y: Math.floor(rnd() * 44), p: rnd() }));
const FRAMES = 40;
// Sparks rise from the cube and fade, looping.
const sparks = Array.from({ length: 14 }, (_, i) => ({ x: cubeX + 4 + rnd() * (cubeS - 8), p: i / 14, drift: rnd() * 2 - 1, c: ["spark0", "spark1", "spark2", "spark3"][i % 4] }));

function frame(f) {
  const cv = canvas();
  const t = f / FRAMES;
  // Night sky in bands, with a dithered step between bands.
  const bands = ["sky0", "sky1", "sky2", "sky3"];
  for (let y = 0; y < H; y++) {
    const b = Math.min(3, Math.floor((y / H) * 4));
    for (let x = 0; x < W; x++) {
      const dither = (y % 18 === 17 || y % 18 === 0) && (x + y) % 2 === 0 && b < 3;
      cv.set(x, y, C[bands[dither ? b + 1 : b]]);
    }
  }
  for (const s of stars) {
    const phase = (t + s.p) % 1;
    if (phase < 0.12) cv.set(s.x, s.y, C.star), cv.set(s.x - 1, s.y, C.starDim), cv.set(s.x + 1, s.y, C.starDim), cv.set(s.x, s.y - 1, C.starDim), cv.set(s.x, s.y + 1, C.starDim);
    else if (phase < 0.6) cv.set(s.x, s.y, C.starDim);
    else cv.set(s.x, s.y, C.star);
  }
  // A pixel horizon.
  for (let x = 0; x < W; x++) {
    cv.set(x, H - 9, C.ground2);
    for (let y = H - 8; y < H; y++) cv.set(x, y, (x + y) % 7 === 0 ? C.ground2 : C.ground);
  }

  // The cube, bobbing a pixel.
  const bob = Math.round(Math.sin(t * Math.PI * 2) * 1.2);
  for (let y = 0; y < cubeS + 4; y++)
    for (let x = 0; x < cubeS; x++) {
      const c = cubeAt(x, y, cubeS);
      if (!c) continue;
      cv.set(cubeX + x + 1, cubeY + y + bob + 2, C.shadow);
    }
  for (let y = 0; y < cubeS + 4; y++)
    for (let x = 0; x < cubeS; x++) {
      const c = cubeAt(x, y, cubeS);
      if (c) cv.set(cubeX + x, cubeY + y + bob, C[cubeEdge(x, y, cubeS) ? "edge" : c]);
    }
  // Sparks ("dust") drifting up from the cube.
  for (const s of sparks) {
    const life = (t + s.p) % 1;
    const y = cubeY + 6 - life * 22 + bob;
    const x = s.x + Math.sin((life + s.p) * Math.PI * 4) * 2 + s.drift * life * 6;
    if (life < 0.75) cv.set(x, y, C[s.c]);
    if (life < 0.3) cv.set(x, y - 1, C[s.c]);
  }

  // DUST: a drop shadow, then the gradient letters with a shine sweeping across.
  const shineX = -40 + t * (wordW + 80);
  letters.split("").forEach((ch, li) => {
    const gx = wordX + li * (glyphW + gap);
    BIG[ch].forEach((row, j) =>
      [...row].forEach((v, i) => {
        if (v !== "#") return;
        for (let dy = 0; dy < PX; dy++) for (let dx = 0; dx < PX; dx++) cv.set(gx + i * PX + dx + 2, top + j * PX + dy + 2, C.shadow);
      }),
    );
  });
  letters.split("").forEach((ch, li) => {
    const gx = wordX + li * (glyphW + gap);
    BIG[ch].forEach((row, j) =>
      [...row].forEach((v, i) => {
        if (v !== "#") return;
        for (let dy = 0; dy < PX; dy++)
          for (let dx = 0; dx < PX; dx++) {
            const y = top + j * PX + dy, x = gx + i * PX + dx;
            let c = GRAD[Math.min(GRAD.length - 1, Math.floor(((j * PX + dy) / (11 * PX)) * GRAD.length))];
            // A highlight along each top edge.
            const above = j > 0 && BIG[ch][j - 1][i] === "#";
            if (dy === 0 && !above) c = "shine2";
            const d = x - wordX + (y - top) * 0.6 - shineX;
            if (d > 0 && d < 3) c = "shine";
            else if (d >= 3 && d < 5) c = "shine2";
            cv.set(x, y, C[c]);
          }
      }),
    );
  });

  // Tagline and a blinking PRESS START.
  const tag = "OPEN-SOURCE LEAD ENRICHMENT";
  const tag2 = "YOUR KEYS · YOUR DATA · YOUR SERVER";
  drawSmall(cv, tag, Math.round((W - smallWidth(tag)) / 2), top + 11 * PX + 5, C.text);
  drawSmall(cv, tag2, Math.round((W - smallWidth(tag2)) / 2), top + 11 * PX + 12, C.textDim);
  if (Math.floor(t * 4) % 2 === 0) {
    const ps = "> PRESS START";
    drawSmall(cv, ps, Math.round((W - smallWidth(ps)) / 2), H - 6, C.accent);
  }
  return cv.px;
}

function upscale(px) {
  const out = new Uint8Array(W * SCALE * H * SCALE);
  for (let y = 0; y < H * SCALE; y++) for (let x = 0; x < W * SCALE; x++) out[y * W * SCALE + x] = px[Math.floor(y / SCALE) * W + Math.floor(x / SCALE)];
  return out;
}

const gif = GIFEncoder();
for (let f = 0; f < FRAMES; f++) gif.writeFrame(upscale(frame(f)), W * SCALE, H * SCALE, { palette, delay: 90, repeat: 0 });
gif.finish();
writeFileSync(root + "docs/images/banner-pixel.gif", gif.bytes());

// ---------------------------------------------------------------- favicon: the cube, pixel by pixel

const FS = 16;
let rects = "";
for (let y = 0; y < FS; y++)
  for (let x = 0; x < FS; x++) {
    const c = cubeAt(x, y, FS);
    if (c) rects += `<rect x="${x}" y="${y}" width="1" height="1" fill="${P[cubeEdge(x, y, FS) ? "edge" : c]}"/>`;
  }
const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${FS} ${FS}" shape-rendering="crispEdges">${rects}</svg>\n`;
writeFileSync(root + "apps/web/public/favicon.svg", svg);
writeFileSync(root + "docs/images/logo.svg", svg);

// PNGs of the same cube, for browsers and home screens that don't take an SVG icon. `pad` leaves a
// margin on a solid background (iOS doesn't show transparency on the home screen).
function crc32(buf) {
  let c = ~0;
  for (const b of buf) {
    c ^= b;
    for (let k = 0; k < 8; k++) c = c & 1 ? (c >>> 1) ^ 0xedb88320 : c >>> 1;
  }
  return ~c >>> 0;
}
function chunk(type, data) {
  const len = Buffer.alloc(4);
  len.writeUInt32BE(data.length);
  const td = Buffer.concat([Buffer.from(type), data]);
  const crc = Buffer.alloc(4);
  crc.writeUInt32BE(crc32(td));
  return Buffer.concat([len, td, crc]);
}
function png(size, pad, background) {
  const cell = Math.floor((size - 2 * pad) / FS);
  const off = Math.floor((size - cell * FS) / 2);
  const raw = Buffer.alloc((size * 4 + 1) * size);
  for (let y = 0; y < size; y++) {
    raw[y * (size * 4 + 1)] = 0;
    for (let x = 0; x < size; x++) {
      const gx = Math.floor((x - off) / cell), gy = Math.floor((y - off) / cell);
      const inside = x >= off && y >= off && gx < FS && gy < FS;
      const c = inside ? cubeAt(gx, gy, FS) : null;
      const rgba = c ? [...hex(P[cubeEdge(gx, gy, FS) ? "edge" : c]), 255] : background ? [...hex(background), 255] : [0, 0, 0, 0];
      rgba.forEach((v, i) => (raw[y * (size * 4 + 1) + 1 + x * 4 + i] = v));
    }
  }
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(size, 0);
  ihdr.writeUInt32BE(size, 4);
  ihdr.set([8, 6, 0, 0, 0], 8);
  return Buffer.concat([Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]), chunk("IHDR", ihdr), chunk("IDAT", deflateSync(raw)), chunk("IEND", Buffer.alloc(0))]);
}
writeFileSync(root + "apps/web/public/favicon-32.png", png(32, 0, null));
writeFileSync(root + "apps/web/public/apple-touch-icon.png", png(180, 26, P.sky0));
console.log("wrote docs/images/banner-pixel.gif, the favicons in apps/web/public and docs/images/logo.svg");
