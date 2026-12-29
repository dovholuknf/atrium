// Every skin's colour pairs, checked for contrast against the surface they sit on.
//
// A hover means "more prominent", so it is also checked against the colour it replaces: a hover that is less legible
// than the resting state fails, whichever way the skin is pointed.
//
// Hovers and lifts are `rgba` over a backdrop, and a raw `--lift` against a text colour proves nothing. So every pair
// names the whole stack it sits on, bottom layer first, and each layer is composited before a ratio is taken.
//
// It catches a colour that is invisible or far too light. It does not catch one that is ugly or misleading.
//
//   node scripts/check-contrast.js internal/api/web/index.html
//   node scripts/check-contrast.js internal/api/web/index.html --report
//
// `--report` prints every ratio in every skin and not only the failures.
"use strict";
const fs = require("fs");

// ── the stylesheet ─────────────────────────────────────────────────────────
// Comments are replaced by their own newlines, because the block scanner below works on line shape and prose mentions
// variables by name.
function stripComments(css) {
  return css.replace(/\/\*[\s\S]*?\*\//g, (m) => m.replace(/[^\n]/g, " "));
}

// `:root { ... }` and every `:root[data-skin="x"] { ... }`, flattened to a map of variable to unresolved value text. A
// block is closed by a `}` at two spaces.
//
// A second block for the same selector adds to the first, as it does in CSS.
function parseSkins(css) {
  const lines = stripComments(css).split("\n");
  const blocks = new Map();
  let current = null;
  const open = (name) => { current = name; if (!blocks.has(name)) blocks.set(name, {}); };
  for (const line of lines) {
    if (/^\s{0,2}:root\s*\{/.test(line)) { open(":root"); continue; }
    const skin = line.match(/^\s{0,2}:root\[data-skin="([^"]+)"\]\s*\{/);
    if (skin) { open(skin[1]); continue; }
    if (current && /^\s{0,2}\}/.test(line)) { current = null; continue; }
    if (!current) continue;
    for (const decl of line.split(";")) {
      const m = decl.match(/^\s*(--[a-z0-9-]+)\s*:\s*(.+?)\s*$/);
      if (m) blocks.get(current)[m[1]] = m[2];
    }
  }
  const root = blocks.get(":root");
  if (!root) throw new Error("no :root block found. the parser is broken, not the stylesheet.");
  const skins = new Map();
  // The default board wears `:root` and no `data-skin`, so it is a skin here.
  skins.set("(default)", { ...root });
  for (const [name, vars] of blocks) {
    if (name === ":root") continue;
    skins.set(name, { ...root, ...vars });
  }
  return skins;
}

// Read the colour out of the rule, not out of this file. A pair that restates the stylesheet's colour keeps checking
// the old one after an edit. So a colour in a rule is named by selector, and only the palette variables are written as
// `var(--x)`.
function parseRules(css) {
  const text = stripComments(css);
  const rules = [];
  let at = 0;
  const scan = (from, to) => {
    let selStart = from;
    for (let i = from; i < to; i++) {
      if (text[i] === "}") { selStart = i + 1; continue; }
      if (text[i] !== "{") continue;
      const selector = text.slice(selStart, i).trim();
      // Find this block's close, allowing for @media wrapping other rules.
      let depth = 1, j = i + 1;
      while (j < to && depth > 0) {
        if (text[j] === "{") depth++;
        else if (text[j] === "}") depth--;
        j++;
      }
      if (selector.startsWith("@")) scan(i + 1, j - 1);
      else rules.push({ selector, body: text.slice(i + 1, j - 1) });
      selStart = j;
      i = j - 1;
    }
  };
  scan(at, text.length);
  return rules;
}

// The last declaration of a property on a rule whose selector list contains the one asked for. Last wins, which is the
// cascade for equal specificity.
//
// A miss is an error and not a skipped check, because it means the rule was renamed.
function ruleValue(rules, selector, prop) {
  const want = selector.replace(/\s+/g, " ").trim();
  let found = null;
  for (const rule of rules) {
    const list = rule.selector.split(",").map((s) => s.replace(/\s+/g, " ").trim());
    if (!list.includes(want)) continue;
    for (const decl of rule.body.split(";")) {
      const m = decl.match(/^\s*([a-z-]+)\s*:\s*(.+?)\s*$/is);
      if (m && m[1] === prop) found = m[2].replace(/\s+/g, " ").trim();
    }
  }
  if (found === null) {
    throw new Error(`no \`${prop}\` on \`${selector}\` in the stylesheet. ` +
      "the rule was renamed or removed, so this pair is checking a colour that " +
      "is no longer on the board. point it at the rule that carries the colour now.");
  }
  return found;
}

// ── colour ─────────────────────────────────────────────────────────────────
// Split on a separator only at bracket depth zero, so the commas inside `rgba(var(--x-rgb),.4)` do not split the list.
function splitTop(s, seps) {
  const out = [];
  let depth = 0, at = 0;
  for (let i = 0; i < s.length; i++) {
    const c = s[i];
    if (c === "(") depth++;
    else if (c === ")") depth--;
    else if (depth === 0 && seps.includes(c)) { out.push(s.slice(at, i)); at = i + 1; }
  }
  out.push(s.slice(at));
  return out.map((x) => x.trim()).filter((x) => x.length > 0);
}

// `var(--x)` substituted as text and not as a colour, because `rgba(var(--warn-rgb),.13)` is three channels and an
// alpha only after the variable is spliced in.
function expandVars(expr, vars, seen) {
  let out = expr, guard = 0;
  while (/var\(\s*--/.test(out)) {
    if (guard++ > 40) throw new Error(`variable expansion does not terminate: ${expr}`);
    out = out.replace(/var\(\s*(--[a-z0-9-]+)\s*(?:,\s*([^()]*))?\)/g, (m, name, fallback) => {
      if (seen.has(name)) throw new Error(`${name} is defined in terms of itself`);
      const v = vars[name];
      if (v === undefined) {
        if (fallback !== undefined) return fallback;
        throw new Error(`${name} is used but never defined`);
      }
      return v;
    });
  }
  return out;
}

// Only what the stylesheet writes: a sum or difference of numbers, as in `calc(var(--group-fill) + .06)`.
function num(text) {
  const t = text.trim();
  const calc = t.match(/^calc\((.+)\)$/);
  if (calc) {
    const parts = calc[1].match(/^\s*(-?[\d.]+%?)\s*([+\-*/])\s*(-?[\d.]+%?)\s*$/);
    if (!parts) throw new Error(`calc too clever for this checker: ${t}`);
    const a = num(parts[1]), b = num(parts[3]);
    return parts[2] === "+" ? a + b : parts[2] === "-" ? a - b
      : parts[2] === "*" ? a * b : a / b;
  }
  if (t.endsWith("%")) return parseFloat(t) / 100;
  const n = parseFloat(t);
  if (Number.isNaN(n)) throw new Error(`not a number: ${t}`);
  return n;
}

function hslToRgb(h, s, l) {
  h = ((h % 360) + 360) % 360;
  const c = (1 - Math.abs(2 * l - 1)) * s;
  const x = c * (1 - Math.abs(((h / 60) % 2) - 1));
  const m = l - c / 2;
  const seg = [[c, x, 0], [x, c, 0], [0, c, x], [0, x, c], [x, 0, c], [c, 0, x]][Math.floor(h / 60) % 6];
  return { r: (seg[0] + m) * 255, g: (seg[1] + m) * 255, b: (seg[2] + m) * 255 };
}

// A colour expression to straight (not premultiplied) rgba, channels 0-255 and alpha 0-1. The alpha is kept, because
// the stack does the flattening.
function parseColor(expr, vars, seen = new Set()) {
  const s = expandVars(String(expr).trim(), vars, seen);
  const hex = s.match(/^#([0-9a-f]{3,8})$/i);
  if (hex) {
    const h = hex[1];
    const wide = h.length <= 4 ? h.split("").map((c) => c + c).join("") : h;
    if (wide.length !== 6 && wide.length !== 8) throw new Error(`not a colour: ${s}`);
    const ch = (i) => parseInt(wide.slice(i * 2, i * 2 + 2), 16);
    return { r: ch(0), g: ch(1), b: ch(2), a: wide.length === 8 ? ch(3) / 255 : 1 };
  }
  const fn = s.match(/^([a-z-]+)\((.*)\)$/is);
  if (!fn) {
    if (s === "transparent") return { r: 0, g: 0, b: 0, a: 0 };
    if (s === "white") return { r: 255, g: 255, b: 255, a: 1 };
    if (s === "black") return { r: 0, g: 0, b: 0, a: 1 };
    throw new Error(`not a colour this checker understands: ${s}`);
  }
  const name = fn[1].toLowerCase(), args = fn[2];
  if (name === "rgb" || name === "rgba") {
    const p = splitTop(args, ",/").map(num);
    if (p.length < 3) throw new Error(`rgb() wants three channels: ${s}`);
    return { r: p[0], g: p[1], b: p[2], a: p.length > 3 ? p[3] : 1 };
  }
  if (name === "hsl" || name === "hsla") {
    const p = splitTop(args, ", /").map(num);
    if (p.length < 3) throw new Error(`hsl() wants three parts: ${s}`);
    const rgb = hslToRgb(p[0], p[1], p[2]);
    return { ...rgb, a: p.length > 3 ? p[3] : 1 };
  }
  // The fixed hover blends toward the skin's own head colour with `color-mix(in srgb, A 45%, B)`.
  if (name === "color-mix") {
    const parts = splitTop(args, ",");
    if (parts.length !== 3 || !/^in\s+srgb$/i.test(parts[0])) {
      throw new Error(`only \`color-mix(in srgb, A, B)\` is understood: ${s}`);
    }
    const side = (text) => {
      const m = text.match(/^(.*?)\s+(-?[\d.]+%)$/);
      return m ? { c: parseColor(m[1], vars, seen), w: num(m[2]) } : { c: parseColor(text, vars, seen), w: null };
    };
    const a = side(parts[1]), b = side(parts[2]);
    let wa = a.w, wb = b.w;
    if (wa === null && wb === null) { wa = 0.5; wb = 0.5; }
    else if (wa === null) wa = 1 - wb;
    else if (wb === null) wb = 1 - wa;
    const total = wa + wb;
    wa /= total; wb /= total;
    return {
      r: a.c.r * wa + b.c.r * wb,
      g: a.c.g * wa + b.c.g * wb,
      b: a.c.b * wa + b.c.b * wb,
      a: a.c.a * wa + b.c.a * wb,
    };
  }
  throw new Error(`colour function this checker does not know: ${name}()`);
}

// Bottom layer first, each one painted onto what is already there. The bottom layer has to be opaque, or the ratio
// describes no real pixel.
function flatten(layers, vars, label) {
  let out = null;
  for (const expr of layers) {
    const c = parseColor(expr, vars);
    if (out === null) {
      if (c.a < 0.999) {
        throw new Error(`${label}: the bottom layer \`${expr}\` is translucent. ` +
          `name the surface under it, or the ratio is against nothing.`);
      }
      out = { r: c.r, g: c.g, b: c.b };
      continue;
    }
    out = {
      r: c.r * c.a + out.r * (1 - c.a),
      g: c.g * c.a + out.g * (1 - c.a),
      b: c.b * c.a + out.b * (1 - c.a),
    };
  }
  if (out === null) throw new Error(`${label}: no layers`);
  return out;
}

// Text is composited too, onto the same stack, because some foregrounds are rgba.
function overlay(fgExpr, layers, vars, label) {
  return flatten([...layers, fgExpr], vars, label);
}

function luminance({ r, g, b }) {
  const ch = (v) => {
    const s = v / 255;
    return s <= 0.03928 ? s / 12.92 : Math.pow((s + 0.055) / 1.055, 2.4);
  };
  return 0.2126 * ch(r) + 0.7152 * ch(g) + 0.0722 * ch(b);
}

function ratio(a, b) {
  const la = luminance(a), lb = luminance(b);
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
}

// ── the surfaces ───────────────────────────────────────────────────────────
// An array inside a stack is a set of alternatives, such as the stops of a gradient. The pair is scored at every stop
// and judged on the worst one.
const PAGE = [["var(--bg-0)", "var(--bg-1)", "var(--bg-2)"]];
const COL = [...PAGE, ["rgba(var(--shell0-rgb),.7)", "rgba(var(--shell1-rgb),.7)"]];
const CARD = [["var(--card-0)", "var(--card-1)"]];
const SINK = ["var(--bg-2)"];
const MENU = ["var(--shell-0)"];
// A project group is a wash of the group's own hue over the column, and the
// cards inside it carry a weaker wash of the same hue over their own gradient.
const GROUP = [...COL, "hsl(var(--ghue) 60% 45% / var(--group-fill))"];
const PINS = [...COL, "hsl(var(--ghue) 70% 50% / calc(var(--group-fill) + .06))"];
const PROJECT_CARD = [...CARD, "hsl(var(--ghue) 60% 45% / var(--card-tint))"];

// Every group hue the board can hash a project name onto. Twelve stops are enough to find a whole skin being wrong.
const HUES = [0, 30, 60, 90, 120, 150, 180, 210, 240, 270, 300, 330];

// The pinned group is not hashed: `pinnedGroupHTML` writes `--ghue:41` on it. Sweeping the hues would score a group
// that cannot exist.
const PIN_HUE = [41];

// ── the floors ─────────────────────────────────────────────────────────────
// These are not WCAG AA, because the palette runs its recessive tiers (`--dim`, `--dimmest`) under it on purpose. Each
// floor is below what the palette manages and above what is unreadable, with the worst value measured next to it.
// Tighten a floor by fixing the colours first.
const READ = 4.0;    // text read at length. Worst today: 4.70, a column heading.
const LABEL = 2.8;   // a coloured label, chip or heading. Worst today: 2.98, warn on linen.
const QUIET = 1.8;   // deliberately recessive. Worst today: 1.92, an idle chip on clay.
const VISIBLE = 1.02; // a surface tellable from the one under it. Worst today: 1.04.

// ── the pairs ──────────────────────────────────────────────────────────────
// Each entry names a pair that has to stay legible, the stack it sits on, and the floor it has to clear.
//
//   text:    `fg` against `on`.
//   surface: `on` plus `hover` against `on`, which is whether a hover is visible at all.
//   hover:   `fg` against `on`, and `fg` no worse than `rest` on the same stack.
const PAIRS = [
  // The page, and the shell.
  { what: "body text on the page", kind: "text", fg: "var(--body)", on: PAGE, floor: READ },
  { what: "body text on a column", kind: "text", fg: "var(--body)", on: COL, floor: READ },
  { what: "a column heading", kind: "text", fg: "var(--label)", on: COL, floor: READ },
  { what: "a status group heading", kind: "text", fg: "var(--dim)", on: COL, floor: LABEL },
  { what: "a status group's count", kind: "text", fg: "var(--dimmest)", on: COL, floor: QUIET },

  // A card.
  { what: "a card title", kind: "text", fg: "var(--head)", on: CARD, floor: READ },
  { what: "body text on a card", kind: "text", fg: "var(--body)", on: CARD, floor: READ },
  { what: "a card's quiet facts", kind: "text", fg: "var(--dim)", on: CARD, floor: LABEL },
  { what: "a card's quietest facts", kind: "text", fg: "var(--dimmest)", on: CARD, floor: QUIET },
  { what: "a card in a project group", kind: "text", fg: "var(--head)", on: PROJECT_CARD, floor: READ, hues: HUES },
  { what: "body text on a card in a project group", kind: "text", fg: "var(--body)",
    on: PROJECT_CARD, floor: READ, hues: HUES },

  // Chips. Each one is its own tint over the card it sits on.
  { what: "a neutral chip's text", kind: "text", fg: "var(--label)", on: [...CARD, "var(--chip)"], floor: LABEL },
  { what: "an accent chip's text", kind: "text", fg: "var(--chip-accent-text)",
    on: [...CARD, "var(--chip-accent)"], floor: READ },
  { what: "a warn chip's text", kind: "text", fg: "var(--warn)", on: [...CARD, "var(--warn-bg)"], floor: LABEL },
  { what: "a waiting chip's text", kind: "text", fg: "var(--wait)", on: [...CARD, "var(--wait-bg)"], floor: LABEL },
  { what: "a shell runner chip's text", kind: "text", fg: "var(--warn)",
    on: [...CARD, "rgba(var(--warn-rgb),.10)"], floor: LABEL },
  { what: "a live chip's text", kind: "text", fg: "var(--teal)",
    on: [...CARD, "rgba(var(--teal-rgb),.10)"], floor: LABEL },
  { what: "a codex runner chip's text", kind: "text", fg: "var(--path)",
    on: [...CARD, "rgba(var(--path-rgb),.14)"], floor: LABEL },
  { what: "a subscribed chip's text", kind: "text", fg: "var(--path)",
    on: [...CARD, "rgba(var(--path-rgb),.12)"], floor: LABEL },
  { what: "an idle chip's text", kind: "text", fg: "var(--dimmest)", on: [...CARD, "var(--hairline)"], floor: QUIET },

  // Warnings and refusals, on the panels they get drawn on.
  { what: "warn text on a warn panel", kind: "text", fg: "var(--warn)", on: [...CARD, "var(--warn-bg)"], floor: LABEL },
  { what: "warn text on a soft warn panel", kind: "text", fg: "var(--warn)",
    on: [...COL, "var(--warn-bg-soft)"], floor: LABEL },
  { what: "the text of a refusal", kind: "text", fg: "var(--danger-text)",
    on: [...CARD, "rgba(var(--danger-rgb),.24)"], floor: READ },
  // The perms tab's count, which is a number read at a glance from across the
  // room and wears the refusal colour over the header rather than over a card.
  { what: "the perms tab's blocked count", kind: "text", fg: "var(--danger-text)",
    on: [...PAGE, "rgba(var(--danger-rgb),.24)"], floor: READ },
  { what: "an accent on a card", kind: "text", fg: "var(--teal)", on: CARD, floor: LABEL },
  { what: "a path on a card", kind: "text", fg: "var(--path)", on: CARD, floor: LABEL },
  { what: "a wait timer on a row", kind: "text", fg: "var(--warn)", on: CARD, floor: LABEL },

  // Buttons.
  { what: "a button's label", kind: "text", fg: "var(--body)", on: [...CARD, "var(--chip)"], floor: READ },
  { what: "a go button's label", kind: "text", fg: "var(--chip-accent-text)",
    on: [...CARD, "var(--chip-accent)"], floor: READ },
  { what: "an icon button", kind: "text", fg: "var(--teal)", on: COL, floor: LABEL },
  { what: "a menu entry", kind: "text", fg: "var(--label)", on: MENU, floor: READ },
  { what: "a menu entry's note", kind: "text", fg: "var(--dimmest)", on: MENU, floor: QUIET },
  { what: "a dangerous menu entry", kind: "text", fg: "var(--warn)", on: MENU, floor: LABEL },

  // Lists in a recess.
  { what: "a file's name", kind: "text", fg: "var(--body)", on: SINK, floor: READ },
  { what: "a file's size and age", kind: "text", fg: "var(--dimmest)", on: SINK, floor: QUIET },
  { what: "a directory's name", kind: "text", fg: "var(--teal)", on: SINK, floor: LABEL },

  // Hovers, as surfaces. Every one of these is `rgba` over something, and the
  // question is whether the pointer being over the row is visible at all.
  { what: "a hovered file row", kind: "surface", on: SINK, hover: ["var(--lift)"], floor: VISIBLE },
  { what: "a hovered stack row", kind: "surface", on: CARD, hover: ["var(--lift)"], floor: VISIBLE },
  { what: "a hovered decision row", kind: "surface", on: CARD, hover: ["rgba(var(--chip-rgb),.4)"], floor: VISIBLE },
  { what: "a hovered log line", kind: "surface", on: CARD, hover: ["rgba(var(--chip-rgb),.5)"], floor: VISIBLE },
  { what: "a hovered menu entry", kind: "surface", on: MENU, hover: ["var(--lift)"], floor: VISIBLE },
  { what: "a hovered column heading", kind: "surface", on: COL, hover: ["rgba(var(--chip-rgb),.35)"], floor: VISIBLE },
  { what: "a hovered button", kind: "surface",
    on: [...CARD, "var(--chip)"], hover: ["var(--btn-hover)"], floor: VISIBLE },
  { what: "a hairline between rows", kind: "surface", on: CARD, hover: ["var(--hairline)"], floor: VISIBLE },

  // Text on a hovered surface. A hover that is visible and that swallows the
  // text on it is still a bug.
  { what: "body text on a hovered row", kind: "text", fg: "var(--body)",
    on: [...CARD, "rgba(var(--chip-rgb),.4)"], floor: READ },
  { what: "quiet text on a hovered row", kind: "text", fg: "var(--dimmest)",
    on: [...CARD, "rgba(var(--chip-rgb),.4)"], floor: QUIET },
  { what: "a file's name on a hovered row", kind: "text", fg: "var(--body)",
    on: [...SINK, "var(--lift)"], floor: READ },
  { what: "a hovered menu entry's text", kind: "text", fg: "var(--head)", on: [...MENU, "var(--lift)"], floor: READ },

  // Hovers, as text. `rest` is what the colour is before the pointer arrives, and a hover that scores below it fails.
  {
    what: "a hovered status group heading",
    kind: "hover", on: COL, rest: "var(--dim)", fg: "var(--head)", floor: READ,
  },
  {
    what: "a hovered column heading's text",
    kind: "hover", on: [...COL, "rgba(var(--chip-rgb),.35)"], rest: "var(--label)", fg: "var(--head)", floor: READ,
  },
  {
    what: "a hovered button's label",
    kind: "hover", on: [...CARD, "var(--btn-hover)"], rest: "var(--body)", fg: "var(--head)", floor: READ,
  },
  {
    what: "a hovered menu entry's label",
    kind: "hover", on: [...MENU, "var(--lift)"], rest: "var(--label)", fg: "var(--head)", floor: READ,
  },
  {
    what: "a hovered tab",
    kind: "hover", on: PAGE, rest: "var(--label)", fg: "var(--head)", floor: READ,
  },
  // The resting name is the group's own hue, and hovering blends it toward `--head`, which is lighter on a dark skin
  // and darker on a light one.
  {
    what: "a hovered project group name",
    kind: "hover", on: GROUP, hues: HUES,
    rest: [".cardgroup.project > summary .gname", "color"],
    from: [".cardgroup.project > summary:hover .gname", "color"],
    floor: LABEL,
  },
  {
    what: "a hovered stack group name",
    kind: "hover", on: [...COL, "hsl(var(--ghue) 60% 45% / var(--group-fill))"], hues: HUES,
    rest: [".stackgroup > summary .gname", "color"],
    from: [".stackgroup > summary:hover .gname", "color"],
    floor: LABEL,
  },
  // Warn, blended toward the skin's own head colour. The raw `var(--warn)` is under the floor on `linen`.
  {
    what: "a pinned group's name", kind: "text", hues: PIN_HUE,
    from: [".cardgroup.project.pins > summary .gname", "color"], on: PINS, floor: LABEL,
  },

  // A known defect, pinned (see `pinned` below). On the light skins the resting name is nearly the pastel of the wash
  // behind it. The colours that clear the floor on `linen` are close to `--head`, which leaves the hover nowhere to go,
  // so fixing it is a design choice.
  {
    what: "a project group name at rest",
    kind: "text", on: GROUP, hues: HUES,
    from: [".cardgroup.project > summary .gname", "color"],
    floor: LABEL, nit: "docs/ui/css-nits.md, open nit 4",
    // Exactly 1.00 on all four, at whichever hue crosses the wash in
    // luminance. Not "low": gone.
    pinned: { paper: 1.00, daylight: 1.00, linen: 1.00, frost: 1.00 },
  },
  {
    what: "a stack group name at rest",
    kind: "text", on: [...COL, "hsl(var(--ghue) 60% 45% / var(--group-fill))"], hues: HUES,
    from: [".stackgroup > summary .gname", "color"],
    floor: LABEL, nit: "docs/ui/css-nits.md, open nit 4",
    // Exactly 1.00 on all four, at whichever hue crosses the wash in
    // luminance. Not "low": gone.
    pinned: { paper: 1.00, daylight: 1.00, linen: 1.00, frost: 1.00 },
  },
];

// ── scoring ────────────────────────────────────────────────────────────────
// A stack may hold alternatives, so a pair is scored at every combination and judged on the worst.
function stacks(layers) {
  let out = [[]];
  for (const layer of layers) {
    const options = Array.isArray(layer) ? layer : [layer];
    const next = [];
    for (const base of out) for (const opt of options) next.push([...base, opt]);
    out = next;
  }
  return out;
}

// `from` and a selector-shaped `rest` are resolved against the stylesheet once and written into `fg`, so everything
// below works on colour expressions.
function bindRules(pairs, rules) {
  return pairs.map((pair) => {
    const bound = { ...pair };
    if (pair.from) bound.fg = ruleValue(rules, pair.from[0], pair.from[1]);
    if (Array.isArray(pair.rest)) bound.rest = ruleValue(rules, pair.rest[0], pair.rest[1]);
    if (bound.kind !== "surface" && !bound.fg) {
      throw new Error(`the pair "${pair.what}" names no colour. give it \`fg\` or \`from\`.`);
    }
    return bound;
  });
}

function score(pair, vars, label) {
  let worst = null;
  const hues = pair.hues || [null];
  for (const hue of hues) {
    const v = hue === null ? vars : { ...vars, "--ghue": String(hue) };
    for (const stack of stacks(pair.on)) {
      const bg = flatten(stack, v, label);
      let value, rest = null;
      if (pair.kind === "surface") {
        value = ratio(flatten([...stack, ...pair.hover], v, label), bg);
      } else {
        value = ratio(overlay(pair.fg, stack, v, label), bg);
        if (pair.kind === "hover") rest = ratio(overlay(pair.rest, stack, v, label), bg);
      }
      const where = hue === null ? "" : ` at hue ${hue}`;
      if (worst === null || value < worst.value) worst = { value, rest, where };
      // A hover that loses contrast is its own failure and can happen at a
      // ratio that is not the worst one, so it is kept separately.
      if (rest !== null && value < rest && (worst.lost === undefined || rest - value > worst.lostBy)) {
        worst.lost = where; worst.lostBy = rest - value; worst.lostValue = value; worst.lostRest = rest;
      }
    }
  }
  return worst;
}

// ── judging ────────────────────────────────────────────────────────────────
// A pinned pair is a known defect. It is held to the ratio it measures today, within a tolerance, and fails in both
// directions: worse is a regression, and better means the pin must be deleted.
const PIN_TOLERANCE = 0.05;

// One pair in one skin, to a list of complaints. Empty means it passed.
function judge(pair, skin, vars) {
  const label = `${skin}: ${pair.what}`;
  let s;
  try {
    s = score(pair, vars, label);
  } catch (e) {
    return { label, ratio: null, bad: [e.message] };
  }
  const bad = [];
  // A pin is per skin. A skin it does not name is held to the floor.
  const pinned = pair.pinned === undefined ? undefined : pair.pinned[skin];
  if (pinned !== undefined) {
    if (s.value >= pair.floor) {
      bad.push(`this is a KNOWN defect pinned at ${pinned.toFixed(2)} and it now scores ` +
        `${s.value.toFixed(2)}, over its floor of ${pair.floor.toFixed(2)}. if you fixed it, ` +
        `delete the pin here and the entry in ${pair.nit}.`);
    } else if (Math.abs(s.value - pinned) > PIN_TOLERANCE) {
      bad.push(`this is a KNOWN defect pinned at ${pinned.toFixed(2)} and it has MOVED to ` +
        `${s.value.toFixed(2)}${s.where}. something changed a colour it depends on. ` +
        `see ${pair.nit}.`);
    }
    return { label, ratio: s.value, rest: s.rest, bad, what: pair.what, skin, known: bad.length === 0 };
  }
  if (s.value < pair.floor) {
    bad.push(`${s.value.toFixed(2)} against a floor of ${pair.floor.toFixed(2)}${s.where}`);
  }
  if (s.lost !== undefined) {
    bad.push("the hover reads as LESS prominent than the resting colour " +
      `(${s.lostValue.toFixed(2)} hovered, ${s.lostRest.toFixed(2)} at rest${s.lost}). ` +
      "move it relative to --head, not toward white.");
  }
  return { label, ratio: s.value, rest: s.rest, bad, what: pair.what, skin };
}

function judgeAll(pairs, skins) {
  const out = [];
  for (const [skin, vars] of skins) for (const pair of pairs) out.push(judge(pair, skin, vars));
  return out;
}

// ── the self test ──────────────────────────────────────────────────────────
// Every case below is a colour broken on purpose, in memory, and the check has to catch it and name the right pair. It
// runs on every invocation.
const BROKEN = [
  {
    // More prominent on a dark board, nearly invisible on a light one. Only the comparison with the resting colour
    // catches it, because on `paper` it clears a useful floor.
    story: "the hover that raises lightness to a fixed 85%",
    pair: "a hovered project group name",
    fg: "hsl(var(--ghue) 70% 85%)",
    skins: ["paper", "linen", "daylight", "frost"],
  },
  {
    // This hover clears the floor at about 4.1, but the resting colour scores about 6.8, so the pointer makes the name
    // quieter. It proves the comparison with the resting colour is wired up.
    story: "a hover that is legible and still less prominent than the rest",
    pair: "a hovered project group name",
    fg: "hsl(var(--ghue) 45% 55%)",
    skins: ["plum", "ember", "noir", "vapor", "abyss"],
  },
  {
    // This proves the checker composites. A white lift over a near-white card is nothing, and `rgba(255,255,255,.05)`
    // scored as a colour in its own right would pass.
    story: "a light skin left holding the dark skins' white lift",
    vars: { "--lift": "rgba(255,255,255,.05)", "--lift-strong": "rgba(255,255,255,.09)" },
    skins: ["paper", "daylight", "linen", "frost"],
    expect: "a hovered stack row",
  },
  {
    story: "a hover tinted the same colour as the surface under it",
    vars: { "--chip-rgb": "18,41,63", "--card-0": "#12293F", "--card-1": "#12293F" },
    skins: ["(default)"],
    expect: "a hovered decision row",
  },
  {
    story: "the quietest text taken one shade too far",
    vars: { "--dimmest": "#1E2228" },
    skins: ["graphite"],
    expect: "a card's quietest facts",
  },
  {
    story: "a warn colour tuned against navy and worn by a light skin",
    vars: { "--warn-rgb": "250,240,200" },
    skins: ["paper"],
    expect: "a warn chip's text",
  },
  {
    // `linen` alone, because only `linen` is under the floor at the hue the pinned group is drawn at.
    story: "the pinned group's name at the raw warn colour",
    pair: "a pinned group's name",
    fg: "var(--warn)",
    skins: ["linen"],
  },
];

function selftest(skins, bound) {
  let broken = 0;
  for (const c of BROKEN) {
    const want = c.expect || c.pair;
    const pairs = c.pair
      ? bound.filter((p) => p.what === c.pair).map((p) => ({ ...p, fg: c.fg }))
      : bound;
    if (c.pair && pairs.length !== 1) {
      console.error(`SELFTEST BROKEN: no pair named "${c.pair}". the case is stale.`);
      broken++;
      continue;
    }
    for (const skin of c.skins) {
      if (!skins.has(skin)) {
        console.error(`SELFTEST BROKEN: there is no skin called "${skin}".`);
        broken++;
        continue;
      }
      const vars = { ...skins.get(skin), ...(c.vars || {}) };
      const caught = judgeAll(pairs, new Map([[skin, vars]]))
        .filter((r) => r.bad.length > 0)
        .map((r) => r.what);
      if (!caught.includes(want)) {
        console.error(`SELFTEST FAILED on ${skin}: ${c.story}`);
        console.error(`  expected "${want}" to fail, and it did not.`);
        console.error(caught.length > 0
          ? `  what failed instead: ${caught.join(", ")}`
          : "  nothing failed at all, so this check is measuring the wrong thing.");
        broken++;
      }
    }
  }
  return broken;
}

// ── run ────────────────────────────────────────────────────────────────────
// One path, or a directory of them. All the files are read at once, because a pair can bind a colour from one file to a
// background from another. They are read in name order, which is not the cascade, and does not matter here: the two
// rules of a pair do not compete.
const page = process.argv[2];
const report = process.argv.includes("--report");
if (!page) {
  console.error("usage: node scripts/check-contrast.js <file.css|dir> [--report]");
  process.exit(2);
}

let css;
if (fs.statSync(page).isDirectory()) {
  const files = fs.readdirSync(page).filter(f => f.endsWith(".css")).sort();
  if (!files.length) {
    console.error(`no stylesheets in ${page}`);
    process.exit(2);
  }
  css = files.map(f => fs.readFileSync(require("path").join(page, f), "utf8")).join("\n");
} else {
  css = fs.readFileSync(page, "utf8");
}
const skins = parseSkins(css);
if (skins.size < 2) {
  console.error(`found ${skins.size} skins in ${page}. expected the whole set: the parser is broken.`);
  process.exit(1);
}

let bound;
try {
  bound = bindRules(PAIRS, parseRules(css));
} catch (e) {
  console.error(`the pair table no longer matches the stylesheet: ${e.message}`);
  process.exit(1);
}

const selfBroken = selftest(skins, bound);
if (selfBroken > 0) {
  console.error(`\nthe contrast check cannot detect ${selfBroken} defect(s) it is supposed to. ` +
    "fix the check before trusting the run below.");
  process.exit(1);
}

const results = judgeAll(bound, skins);
let failures = 0;
for (const r of results) {
  for (const b of r.bad) console.error(`FAIL ${r.label}: ${b}`);
  if (r.bad.length > 0) failures++;
}

if (report) {
  for (const [skin] of skins) {
    console.log(`\n${skin}`);
    for (const r of results.filter((x) => x.skin === skin)) {
      console.log(`  ${(r.ratio === null ? NaN : r.ratio).toFixed(2).padStart(6)}  ${r.what}` +
        (r.rest === null || r.rest === undefined ? "" : ` (at rest ${r.rest.toFixed(2)})`));
    }
  }
}

if (failures > 0) {
  console.error(`\n${failures} contrast failures across ${skins.size} skins.`);
  process.exit(1);
}
// The known defects are named on a green run too. A pin that goes quiet is a
// pin that becomes permanent.
const known = results.filter((r) => r.known);
console.log(`contrast: ${results.length} pairs across ${skins.size} skins, all above their floor, ` +
  `and ${BROKEN.length} deliberately broken colours all caught.`);
if (known.length > 0) {
  const what = [...new Set(known.map((r) => r.what))];
  console.log(`still open, pinned at the ratio it scores today: ${what.join("; ")} ` +
    `(${known.length} skin/pair combinations). see docs/ui/css-nits.md.`);
}
