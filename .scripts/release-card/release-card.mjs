#!/usr/bin/env node
/* Renders the shareable card that the Release workflow attaches to each GitHub release, on white in
   Answr's purple, 1080x1350 (4:5). Ported from fonoster/roomr's. It lists the pull requests that GitHub
   puts in its own notes for the tag, and not the commits, because Answr merges without squashing. To
   reword a line, edit the title of its pull request. satori lays the card out as SVG and resvg
   rasterizes it; fonts and emoji come from pinned CDN versions.

   Usage, with gh signed in and allowed to write to the repository, which GitHub asks for its notes:
     npm ci --prefix .scripts/release-card
     node .scripts/release-card/release-card.mjs v0.2.0 release-card-v0.2.0.png */
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import satori from "satori";
import { Resvg } from "@resvg/resvg-js";

const WIDTH = 1080;
const HEIGHT = 1350;
// Room left for sections between the title and the footer, in px, and the rough height of what
// goes in it. Messages wrap at about CHARS_PER_LINE, so the cut is by height, not by item count,
// or a release with long subjects pushes the footer off the card.
const SECTIONS_HEIGHT = 800;
const SECTION_HEADER_HEIGHT = 100;
const LINE_HEIGHT = 41;
const ROW_GAP = 14;
const CHARS_PER_LINE = 44;
const REPO = process.env.GITHUB_REPOSITORY || "fonoster/answr";

const SECTIONS = {
  feat: { emoji: "🎉", label: "Features" },
  fix: { emoji: "🐛", label: "Bug Fixes" },
  perf: { emoji: "⚡", label: "Performance" },
  revert: { emoji: "↩️", label: "Reverts" }
};

// Fonoster neutrals with the Answr purple (designs/README.md).
const COLORS = {
  accent: "#B08CFF",
  pillBg: "#F6F1FF",
  pillText: "#1B1230",
  pillBorder: "#DCCBFF",
  ink: "#252525",
  body: "#333333",
  muted: "#8D8D8D",
  hair: "#E8E8E8",
  bullet: "#C2C2C2",
  chipBg: "#F4F4F4",
  chipText: "#555555"
};

const gh = (...args) => execFileSync("gh", args, { encoding: "utf8" }).trim();

// The pull requests between the release before `tag` and `tag`, grouped by type.
function collectNotes(tag) {
  const body = gh("api", `repos/${REPO}/releases/generate-notes`, "-f", `tag_name=${tag}`, "-q", ".body");
  const pulls = [...body.matchAll(/^\* (.+) by @(\S+) in \S+\/pull\/(\d+)$/gm)].map(([, title, author, number]) => ({
    title, author, number: Number(number)
  })).sort((a, b) => b.number - a.number); // the newest first

  const sections = Object.keys(SECTIONS).map((type) => ({ type, items: [] }));
  for (const { title, number } of pulls) {
    const match = title.match(/^(\w+)(\([^)]*\))?!?:\s*(.+)$/);
    const section = match && sections.find((s) => s.type === match[1].toLowerCase());
    if (!section || match[2] === "(demos)") continue; // a card is for what Answr itself does
    const message = match[3].replace(/`/g, "");
    // Capitalize prose, but leave identifiers like agent.yaml as written.
    const prose = !/[._/-]/.test(message.split(" ")[0]);
    section.items.push({ number, message: prose ? message.charAt(0).toUpperCase() + message.slice(1) : message });
  }

  const humans = new Set(pulls.map((p) => p.author).filter((a) => !/\[bot\]$/.test(a)));
  return {
    tag,
    date: gh("api", `repos/${REPO}/commits/${tag}`, "-q", ".commit.committer.date").slice(0, 10),
    contributors: humans.size,
    pulls: pulls.length,
    sections: sections.filter((s) => s.items.length)
  };
}

const CACHE = path.join(os.tmpdir(), "answr-release-card");
fs.mkdirSync(CACHE, { recursive: true });

async function fetchCached(url, file) {
  const cached = path.join(CACHE, file);
  if (fs.existsSync(cached)) return fs.readFileSync(cached);
  const res = await fetch(url);
  if (!res.ok) throw new Error(`${res.status} ${url}`);
  const buf = Buffer.from(await res.arrayBuffer());
  fs.writeFileSync(cached, buf);
  return buf;
}

// The last @fontsource 4.x release of each family, the line that still ships .woff files.
// Poppins and Roboto Mono are the README banner's faces.
const FONT_VERSIONS = { inter: "4.5.15", poppins: "4.5.10", "roboto-mono": "4.5.10" };

const loadFont = (pkg, weight) => {
  const file = `${pkg}-latin-${weight}-normal.woff`;
  return fetchCached(`https://cdn.jsdelivr.net/npm/@fontsource/${pkg}@${FONT_VERSIONS[pkg]}/files/${file}`, file);
};

// A missing emoji renders as nothing rather than failing the card.
async function loadEmoji(emoji) {
  const code = [...emoji]
    .filter((c) => c !== "️")
    .map((c) => c.codePointAt(0).toString(16))
    .join("-");
  try {
    const svg = await fetchCached(
      `https://cdn.jsdelivr.net/gh/jdecked/twemoji@15.1.0/assets/svg/${code}.svg`,
      `emoji-${code}.svg`
    );
    return `data:image/svg+xml;base64,${svg.toString("base64")}`;
  } catch {
    return "";
  }
}

const h = (type, style, children) => ({ type, props: { style, children } });

// The name in lowercase and a purple dot, as in the README's banner.
const logo = (size) =>
  h("div", { display: "flex", fontFamily: "Poppins", fontSize: size, fontWeight: 600, letterSpacing: -size / 40 }, [
    h("div", { display: "flex", color: COLORS.ink }, "answr"),
    h("div", { display: "flex", color: COLORS.accent }, ".")
  ]);

function row(item) {
  return h("div", { display: "flex", alignItems: "flex-start", marginTop: 14, width: "100%" }, [
    h("div", {
      display: "flex",
      width: 8,
      height: 8,
      borderRadius: 8,
      backgroundColor: COLORS.bullet,
      marginTop: 14,
      marginRight: 16,
      flexShrink: 0
    }, []),
    h("div", { display: "flex", flex: 1, color: COLORS.body, fontSize: 30, lineHeight: 1.35 }, item.message),
    h("div", {
      display: "flex",
      fontFamily: "Roboto Mono",
      fontSize: 22,
      color: COLORS.chipText,
      backgroundColor: COLORS.chipBg,
      border: `1px solid ${COLORS.hair}`,
      borderRadius: 8,
      padding: "2px 10px",
      marginLeft: 12,
      lineHeight: 1.4
    }, `#${item.number}`)
  ]);
}

function sectionBlock(section) {
  const { emoji, label } = SECTIONS[section.type];
  return h("div", { display: "flex", flexDirection: "column", marginTop: 24 }, [
    h("div", { display: "flex", alignItems: "center", marginBottom: 6, marginTop: 14 }, [
      h("div", { display: "flex", fontSize: 34, marginRight: 14 }, emoji),
      h("div", { display: "flex", fontSize: 36, fontWeight: 700, color: COLORS.ink }, label)
    ]),
    h("div", { display: "flex", width: "100%", height: 1, backgroundColor: COLORS.hair }, []),
    ...section.items.map(row)
  ]);
}

function buildCard(notes) {
  // Fill the card until the next row would not fit; the rest becomes "+N more".
  const rowHeight = (item) => ROW_GAP + LINE_HEIGHT * Math.ceil(item.message.length / CHARS_PER_LINE);
  let room = SECTIONS_HEIGHT;
  let dropped = 0;
  const sections = [];
  for (const section of notes.sections) {
    const items = [];
    for (const item of section.items) {
      const needed = rowHeight(item) + (items.length ? 0 : SECTION_HEADER_HEIGHT);
      if (dropped || needed > room) {
        dropped++;
        continue;
      }
      room -= needed;
      items.push(item);
    }
    if (items.length) sections.push({ ...section, items });
  }

  const header = h("div", { display: "flex", alignItems: "center", justifyContent: "space-between", width: "100%" }, [
    logo(46),
    h("div", {
      display: "flex",
      fontFamily: "Roboto Mono",
      fontSize: 26,
      fontWeight: 700,
      color: COLORS.pillText,
      backgroundColor: COLORS.pillBg,
      border: `1px solid ${COLORS.pillBorder}`,
      borderRadius: 999,
      padding: "6px 20px"
    }, notes.tag)
  ]);

  const title = h("div", { display: "flex", flexDirection: "column", marginTop: 40 }, [
    h("div", { display: "flex", fontSize: 24, fontWeight: 700, letterSpacing: 4, color: COLORS.muted }, "RELEASE"),
    h("div", { display: "flex", fontSize: 84, fontWeight: 800, color: COLORS.ink, marginTop: 4, lineHeight: 1 }, notes.tag),
    h("div", { display: "flex", fontSize: 28, color: COLORS.muted, marginTop: 12 }, notes.date)
  ]);

  const stats = [
    REPO,
    `${notes.contributors} contributor${notes.contributors === 1 ? "" : "s"}`,
    `${notes.pulls} pull requests`
  ].join("  ·  ");
  const footer = h("div", {
    display: "flex",
    alignItems: "center",
    justifyContent: "space-between",
    width: "100%",
    marginTop: "auto",
    paddingTop: 28,
    borderTop: `1px solid ${COLORS.hair}`,
    color: COLORS.muted,
    fontSize: 26
  }, [
    h("div", { display: "flex" }, stats),
    logo(30)
  ]);

  const more = dropped
    ? [h("div", { display: "flex", color: COLORS.muted, fontSize: 26, marginTop: 22 }, `+ ${dropped} more`)]
    : [];

  return h("div", {
    display: "flex",
    flexDirection: "column",
    position: "relative",
    width: WIDTH,
    height: HEIGHT,
    backgroundColor: "#FFFFFF",
    padding: "72px 72px 56px",
    fontFamily: "Inter"
  }, [
    h("div", { display: "flex", width: WIDTH, height: 14, backgroundColor: COLORS.accent, position: "absolute", top: 0, left: 0 }, []),
    header,
    title,
    ...sections.map(sectionBlock),
    ...more,
    footer
  ]);
}

async function main() {
  const [tag, out] = process.argv.slice(2);
  if (!tag || !out) {
    console.error("usage: release-card.mjs <tag> <out.png>");
    process.exit(1);
  }

  const notes = collectNotes(tag);
  if (!notes.sections.length) {
    console.error(`no ${Object.keys(SECTIONS).join(", ")} pull requests in ${tag}; no card`);
    process.exit(1);
  }

  const [inter400, inter700, inter800, mono400, mono700, poppins] = await Promise.all([
    loadFont("inter", 400),
    loadFont("inter", 700),
    loadFont("inter", 800),
    loadFont("roboto-mono", 400),
    loadFont("roboto-mono", 700),
    loadFont("poppins", 600)
  ]);
  const svg = await satori(buildCard(notes), {
    width: WIDTH,
    height: HEIGHT,
    fonts: [
      { name: "Inter", data: inter400, weight: 400, style: "normal" },
      { name: "Inter", data: inter700, weight: 700, style: "normal" },
      { name: "Inter", data: inter800, weight: 800, style: "normal" },
      { name: "Roboto Mono", data: mono400, weight: 400, style: "normal" },
      { name: "Roboto Mono", data: mono700, weight: 700, style: "normal" },
      { name: "Poppins", data: poppins, weight: 600, style: "normal" }
    ],
    loadAdditionalAsset: async (code, segment) => (code === "emoji" ? loadEmoji(segment) : code)
  });
  fs.writeFileSync(out, new Resvg(svg, { fitTo: { mode: "width", value: WIDTH } }).render().asPng());

  const counts = notes.sections.map((s) => `${s.items.length} ${s.type}`).join(" · ");
  console.log(`${out}: ${counts} of ${notes.pulls} pull requests`);
}

main().catch((e) => {
  console.error(e.message || e);
  process.exit(1);
});
