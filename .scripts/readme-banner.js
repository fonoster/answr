#!/usr/bin/env node
/* Generates assets/banner.svg, the animated README banner (designed in designs/answr.nib, frame
   "Banner"). GitHub renders README SVGs inside <img>, so no web fonts and no scripts: text is
   outlined with Poppins and Roboto Mono (one <path> per glyph in <defs>, placed with <use>), and the
   motion is CSS keyframes inside the SVG, the same approach as fonoster/routr and fonoster/roomr.

   Usage: node .scripts/readme-banner.js <fonts dir> [out file]
   The fonts dir needs Poppins-SemiBold.ttf, Poppins-Regular.ttf and RobotoMono[wght].ttf
   (OFL, from github.com/google/fonts). opentype.js must be resolvable (npm i opentype.js), or set
   OPENTYPE_PATH to its folder. */
const fs = require("fs");
const path = require("path");
const opentype = require(process.env.OPENTYPE_PATH || "opentype.js");

const fontsDir = process.argv[2];
const out = process.argv[3] || path.join(__dirname, "..", "assets", "banner.svg");
if (!fontsDir) {
  console.error("usage: readme-banner.js <fonts dir> [out file]");
  process.exit(1);
}
const load = (file) => {
  const b = fs.readFileSync(file);
  return opentype.parse(b.buffer.slice(b.byteOffset, b.byteOffset + b.byteLength));
};
const F = {
  semi: ["s", load(path.join(fontsDir, "Poppins-SemiBold.ttf"))],
  reg: ["r", load(path.join(fontsDir, "Poppins-Regular.ttf"))],
  mono: ["m", load(path.join(fontsDir, "RobotoMono[wght].ttf"))]
};

const W = 1280, H = 460;
const C = {
  bg: "#181818", raised: "#1E1E1E", surface: "#252525", border: "#333333",
  t1: "#FFFFFF", t3: "#C2C2C2", t4: "#8D8D8D", accent: "#B08CFF"
};
const r1 = (n) => Math.round(n * 10) / 10;

/* ---------- Text as glyph <use>s ---------- */
const glyphDefs = new Map();
const text = (font, str, x, y, size, opts = {}) => {
  const [tag, f] = font;
  const scale = size / f.unitsPerEm;
  const ls = (opts.ls || 0) * size;
  const uses = [];
  let cx = x;
  const glyphs = f.stringToGlyphs(str);
  for (let i = 0; i < glyphs.length; i++) {
    const g = glyphs[i];
    if (g.index !== 0 && str[i] !== " ") {
      const id = `${tag}${g.index}`;
      if (!glyphDefs.has(id)) glyphDefs.set(id, g.getPath(0, 0, f.unitsPerEm).toPathData(1));
      uses.push(`<use href="#${id}" transform="translate(${r1(cx)} ${r1(y)}) scale(${scale.toFixed(5)})"/>`);
    }
    let adv = g.advanceWidth * scale;
    if (i < glyphs.length - 1) adv += f.getKerningValue(g, glyphs[i + 1]) * scale;
    cx += adv + ls;
  }
  return { svg: uses.join(""), w: cx - x };
};
const tp = (font, str, x, y, size, fill, opts = {}) => {
  const t = text(font, str, x, y, size, opts);
  return { svg: `<g fill="${fill}">${t.svg}</g>`, w: t.w };
};

const body = [];
const push = (s) => body.push(s);

/* ---------- Card, dot grid, light sweep (same construction as routr's banner) ---------- */
push(`<g clip-path="url(#card)">
<rect width="${W}" height="${H}" fill="${C.bg}"/>
<g mask="url(#atmos)"><rect width="${W}" height="${H}" fill="url(#dots)"/><rect width="${W}" height="${H}" fill="url(#dots-hi)" mask="url(#band)"/></g>
</g>`);

/* ---------- Logo: Poppins SemiBold wordmark and an accent dot on the baseline ---------- */
const word = tp(F.semi, "answr", 64, 83.5, 44, C.t1, { ls: -0.0227 });
push(word.svg);
push(`<circle cx="${r1(64 + word.w + 7.5)}" cy="79.2" r="4.5" fill="${C.accent}"/>`);

/* ---------- Copy ---------- */
push(tp(F.semi, "Ahead-of-Time", 64, 174.3, 52, C.t1, { ls: -0.0288 }).svg);
push(tp(F.semi, "compiler and runtime", 64, 230.5, 52, C.t1, { ls: -0.0288 }).svg);
push(tp(F.semi, "for voice and chat.", 64, 286.7, 52, C.t1, { ls: -0.0288 }).svg);
push(tp(F.reg, "The work is done before the conversation begins.", 64, 338.4, 19, C.t3).svg);
push(tp(F.reg, "During it, the answers are ready.", 64, 366, 19, C.t3).svg);
push(tp(F.mono, "github.com/fonoster/answr", 64, 417.7, 15, C.t4).svg);

const ICONS = {
  "message-circle": `<path d="M2.992 16.342a2 2 0 0 1 .094 1.167l-1.065 3.29a1 1 0 0 0 1.236 1.168l3.413-.998a2 2 0 0 1 1.099.092 10 10 0 1 0-4.777-4.719" />`,
  "mic": `<path d="M12 19v3" /> <path d="M19 10v2a7 7 0 0 1-14 0v-2" /> <rect x="9" y="2" width="6" height="13" rx="3" />`,
  "sparkles": `<path d="M11.017 2.814a1 1 0 0 1 1.966 0l1.051 5.558a2 2 0 0 0 1.594 1.594l5.558 1.051a1 1 0 0 1 0 1.966l-5.558 1.051a2 2 0 0 0-1.594 1.594l-1.051 5.558a1 1 0 0 1-1.966 0l-1.051-5.558a2 2 0 0 0-1.594-1.594l-5.558-1.051a1 1 0 0 1 0-1.966l5.558-1.051a2 2 0 0 0 1.594-1.594z" /> <path d="M20 2v4" /> <path d="M22 4h-4" /> <circle cx="4" cy="20" r="2" />`,
  "package": `<path d="M11 21.73a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16V8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73z" /> <path d="M12 22V12" /> <polyline points="3.29 7 12 12 20.71 7" /> <path d="m7.5 4.27 9 5.15" />`
};

/* ---------- Bundle panel ---------- */
const PX = 675, PY = 49, PW = 545, PH = 362;
push(`<rect x="${PX}" y="${PY}" width="${PW}" height="${PH}" rx="16" fill="${C.raised}" stroke="${C.border}"/>`);
push(`<line x1="${PX}" y1="${PY + 52.5}" x2="${PX + PW}" y2="${PY + 52.5}" stroke="${C.border}"/>`);
push(`<g transform="translate(693 66.5) scale(.6667)" fill="none" stroke="${C.accent}" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">${ICONS.package}</g>`);
push(tp(F.mono, "dental.answr", 719, 79.6, 13, C.t3).svg);
push(`<circle class="live" cx="1133.5" cy="75" r="3.5" fill="${C.accent}"/>`);
push(tp(F.mono, "compiled", 1144, 79.6, 12, C.t4).svg);

/* Turns. Each row comes in turn. The spoken one has level bars that move, and the typed one three dots. */
const turns = [
  { icon: "mic", name: "“How late are you open?”", tag: "voice · answer.hours · recorded", y: 126, hot: true, bars: [[155.5, 10], [151.5, 18], [147.5, 26], [153.5, 14], [149.5, 22], [145.5, 30], [152.5, 16], [148.5, 24], [154.5, 12], [150.5, 20]], cls: "b-hot" },
  { icon: "message-circle", name: "“A cleaning on Friday at two”", tag: "chat · book_visit · ready", y: 207, dots: 3, cls: "b-app" },
  { icon: "sparkles", name: "“Can I bring my parrot?”", tag: "off_map · live LLM", y: 288, bars: Array.from({ length: 10 }, () => [320, 5]), cls: "b-still" }
];
turns.forEach((p, i) => {
  const fill = p.hot ? `fill="${C.accent}" fill-opacity=".14" stroke="${C.accent}"` : `fill="${C.surface}" stroke="${C.border}"`;
  const iconY = p.y + 24.5;
  const bars = p.dots ? Array.from({ length: p.dots }, (_, k) =>
    `<circle class="${p.cls} d${k}" cx="${1155 + k * 11}" cy="${p.y + 34.5}" r="3" fill="${C.t4}"/>`).join("") : p.bars.map(([y, h], k) =>
    `<rect class="bar ${p.cls} d${k}" x="${1123 + k * 6}" y="${y}" width="3" height="${h}" rx="1.5" fill="${p.hot ? C.accent : C.t4}"/>`).join("");
  push(`<g class="join j${i}">
<rect x="699.5" y="${p.y + 0.5}" width="496" height="68" rx="10" ${fill}/>
<g transform="translate(715 ${iconY}) scale(.8333)" fill="none" stroke="${p.hot ? C.accent : C.t3}" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">${ICONS[p.icon]}</g>
${tp(F.semi, p.name, 749, p.y + 30.8, 16, C.t1).svg}
${tp(F.mono, p.tag, 749, p.y + 51.6, 12, C.t4).svg}
${bars}
</g>`);
});
push(`<g class="join j3">${tp(F.mono, "one bundle · the same agent in voice and chat", 699, 382.7, 12, C.t4).svg}</g>`);

/* ---------- Motion (CSS keyframes) ----------
   One cycle: a spoken answer, a typed task, a live one, then the note, then a hold. Bars and dots move
   after a row comes in. prefers-reduced-motion shows the end state. */
const JOIN = [0.3, 1.1, 1.9, 2.7], HOLD = 4.2, T = JOIN[3] + 0.4 + HOLD;
const pct = (s) => ((s / T) * 100).toFixed(3);
let css = `
.sweep { transform: translateX(-200px); }
.join { opacity: 0 }
.bar { transform-box: fill-box; transform-origin: center }
@media (prefers-reduced-motion: reduce) { .join { opacity: 1 } }
@media (prefers-reduced-motion: no-preference) {
.sweep { animation: sweep 8s cubic-bezier(.65,0,.35,1) .6s infinite; }
@keyframes sweep { 0% { transform: translateX(0) } 40%, 100% { transform: translateX(${W + 380}px) } }
.live { animation: live 2.2s ease-in-out infinite }
@keyframes live { 0%, 100% { opacity: 1 } 50% { opacity: .35 } }
.b-hot { animation: lvl 1.1s ease-in-out infinite }
.b-app { animation: live 1.5s ease-in-out infinite }
@keyframes lvl { 0%, 100% { transform: scaleY(.35) } 50% { transform: scaleY(1) } }
.d1 { animation-delay: -.15s } .d2 { animation-delay: -.55s } .d3 { animation-delay: -.3s } .d4 { animation-delay: -.8s }
.d5 { animation-delay: -.05s } .d6 { animation-delay: -.65s } .d7 { animation-delay: -.4s } .d8 { animation-delay: -.9s } .d9 { animation-delay: -.2s }
`;
JOIN.forEach((t0, i) => {
  css += `.j${i} { animation: j${i} ${T}s linear infinite; }
@keyframes j${i} { 0% { opacity: 0 } ${pct(t0)}% { opacity: 0 } ${pct(t0 + 0.35)}% { opacity: 1 } ${pct(T - 0.4)}% { opacity: 1 } 100% { opacity: 0 } }
`;
});
css += `}\n`;

const defs = `<defs>
<clipPath id="card"><rect width="${W}" height="${H}" rx="28"/></clipPath>
<pattern id="dots" width="28" height="28" patternUnits="userSpaceOnUse"><circle cx="14" cy="14" r="1.35" fill="#fff" fill-opacity=".13"/></pattern>
<pattern id="dots-hi" width="28" height="28" patternUnits="userSpaceOnUse"><circle cx="14" cy="14" r="1.6" fill="#fff" fill-opacity=".6"/></pattern>
<radialGradient id="atmos-g" gradientUnits="userSpaceOnUse" cx="920" cy="193" r="832" gradientTransform="translate(920 193) scale(1 0.387) translate(-920 -193)"><stop offset="0" stop-color="#fff"/><stop offset=".72" stop-color="#fff" stop-opacity="0"/></radialGradient>
<mask id="atmos" maskUnits="userSpaceOnUse" x="0" y="0" width="${W}" height="${H}"><rect width="${W}" height="${H}" fill="url(#atmos-g)"/></mask>
<linearGradient id="band-g"><stop offset="0" stop-color="#fff" stop-opacity="0"/><stop offset=".32" stop-color="#fff" stop-opacity=".35"/><stop offset=".5" stop-color="#fff"/><stop offset=".68" stop-color="#fff" stop-opacity=".35"/><stop offset="1" stop-color="#fff" stop-opacity="0"/></linearGradient>
<mask id="band" maskUnits="userSpaceOnUse" x="0" y="0" width="${W}" height="${H}"><g class="sweep"><rect x="-180" y="-40" width="180" height="540" fill="url(#band-g)" transform="skewX(-10)"/></g></mask>
${Array.from(glyphDefs, ([id, d]) => `<path id="${id}" d="${d}"/>`).join("\n")}
</defs>`;

const doc = `<svg xmlns="http://www.w3.org/2000/svg" width="${W}" height="${H}" viewBox="0 0 ${W} ${H}" role="img" aria-labelledby="t d">
<title id="t">Answr: Ahead-of-Time compiler and runtime for voice and chat.</title>
<desc id="d">The work is done before the conversation begins. A panel shows one compiled bundle answering three people in turn: one by voice with a recorded reply, one in a chat with a reply that is ready, and one with the live LLM.</desc>
<style>${css}</style>
${defs}
${body.join("\n")}
</svg>
`;
fs.mkdirSync(path.dirname(out), { recursive: true });
fs.writeFileSync(out, doc);
console.log(`wrote ${out} (${(doc.length / 1024).toFixed(1)} KB, ${glyphDefs.size} glyphs, cycle ${T.toFixed(2)}s)`);
