// Baton's drawings: the interface's icons, and the scene and light each
// activity has. Loaded before app.js.
'use strict';

const ICONS = {
  activities: '<rect x="3" y="5" width="18" height="12" rx="2.5"/><path d="M10.2 8.4v5.2l4.4-2.6zM8 20.5h8"/>',
  devices: '<rect x="7" y="2.5" width="10" height="19" rx="4"/><circle cx="12" cy="8" r="2.4"/><path d="M10.5 14h3M10.5 17.2h3"/>',
  backup: '<path d="M4 12a8 8 0 1 0 2.6-5.9L4 8.5"/><path d="M4 4v4.5h4.5M12 8v4.4l3 1.8"/>',
  settings: '<path d="M4 7.5h8M18 7.5h2M4 16.5h2M12 16.5h8"/><circle cx="15" cy="7.5" r="2.6"/><circle cx="9" cy="16.5" r="2.6"/>',
  back: '<path d="M14.5 5.5 8 12l6.5 6.5"/>',
  chev: '<path d="m9.5 6 6 6-6 6"/>',
  reload: '<path d="M20 12a8 8 0 1 1-2.6-5.9L20 8.5"/><path d="M20 4v4.5h-4.5"/>',
  plus: '<path d="M12 5v14M5 12h14"/>',
  minus: '<path d="M5 12h14"/>',
  up: '<path d="m6 14.5 6-6 6 6"/>',
  down: '<path d="m6 9.5 6 6 6-6"/>',
  left: '<path d="m14.5 6-6 6 6 6"/>',
  right: '<path d="m9.5 6 6 6-6 6"/>',
  drag: '<path d="M5 9h14M5 15h14"/>',
  close: '<path d="m6.5 6.5 11 11M17.5 6.5l-11 11"/>',
  edit: '<path d="M4.5 19.5 5.6 15 15.8 4.8a1.8 1.8 0 0 1 2.5 0l.9.9a1.8 1.8 0 0 1 0 2.5L9 18.4z"/>',
  power: '<path d="M12 3.5v8M7 6.6a7.5 7.5 0 1 0 10 0"/>',
  stop: '<rect x="6.5" y="6.5" width="11" height="11" rx="2.5" class="f"/>',
  play: '<path d="M8 5.2v13.6a.6.6 0 0 0 .9.5l11-6.8a.6.6 0 0 0 0-1L8.9 4.7a.6.6 0 0 0-.9.5z" class="f"/>',
  pause: '<path d="M8.5 5.5v13M15.5 5.5v13" stroke-width="3.4"/>',
  rewind: '<path d="M11 6.5v11L3.5 12zM20 6.5v11L12.5 12z" class="f"/>',
  forward: '<path d="M13 6.500v11l7.5-5.500zM4 6.500v11l7.5-5.500z" class="f"/>',
  return: '<path d="M9 5 4.5 9.5 9 14"/><path d="M4.5 9.500H15a4.7 4.7 0 0 1 0 9.500h-4"/>',
  home: '<path d="m4 11 8-7 8 7M6.5 9.500V19.500h11V9.5"/>',
  menu: '<path d="M5 7.500h14M5 12h14M5 16.500h14"/>',
  input: '<path d="M13 4h4.500A2.5 2.5 0 0 1 20 6.500v11a2.5 2.5 0 0 1-2.5 2.500H13M4 12h10M10.5 8l4 4-4 4"/>',
  send: '<circle cx="6.5" cy="17.5" r="1.8" class="f"/><path d="M6 11a7 7 0 0 1 7 7M6 5a13 13 0 0 1 13 13"/>',
  clock: '<circle cx="12" cy="12" r="8"/><path d="M12 7.500V12l3 2"/>',
  star: '<path d="m12 4 2.4 5 5.4.7-4 3.8 1 5.4-4.8-2.7-4.8 2.7 1-5.4-4-3.8 5.4-.700z"/>',
  mute: '<path d="M4 9.500v5h3.500L12 18.500v-13L7.5 9.500zM16 9.800l4.5 4.500M20.5 9.8 16 14.3"/>',
};

// svgIcon is one of ICONS as an element.
function svgIcon(name) {
  const s = document.createElement('span');
  s.className = 'i';
  s.setAttribute('aria-hidden', 'true');
  s.innerHTML = `<svg viewBox="0 0 24 24">${ICONS[name]}</svg>`;
  return s;
}

// The scenes, 200x200, drawn in the light of their activity: .l is lit,
// .t the light itself, .d in shade, .k almost black.
const ring = (cx, cy, rs, cls) => rs.map((r) => `<circle cx="${cx}" cy="${cy}" r="${r}" class="${cls}"/>`).join('');
const seats = (y, w, n, off) => Array.from({ length: n }, (_, i) =>
  `<path class="k" d="M${off + i * (w + 5)} 200v-${200 - y - 9}q0-9 9-9h${w - 18}q9 0 9 9v${200 - y - 9}z"/>`).join('');

const SCENES = {
  theater: {
    tint: '#ffc45e',
    art: `<rect x="30" y="30" width="140" height="72" rx="3" class="l"/><path class="beam" d="M30 102h140l34 98H-4z"/>
      <path class="d" d="M0 0h20c4 40 2 84-6 122H0zM200 0h-20c-4 40-2 84 6 122h14z"/><path class="s d" d="M8 0c2 44 0 82-4 118M192 0c-2 44 0 82 4 118"/>
      ${seats(134, 36, 6, -18)}${seats(158, 46, 5, -24)}`,
  },
  stream: {
    tint: '#8f9dff',
    art: `<ellipse cx="100" cy="132" rx="104" ry="24" class="t o3"/><rect x="24" y="26" width="152" height="90" rx="6" class="k"/>
      <rect x="29" y="31" width="142" height="80" rx="3" class="t"/><path class="l o5" d="M29 74c30-26 52 6 78-14s42-22 64-16V34a3 3 0 0 0-3-3H32a3 3 0 0 0-3 3z"/>
      ${[0, 1, 2, 3, 4].map((i) => `<rect x="${37 + i * 26}" y="84" width="22" height="15" rx="3.5" class="${i === 1 ? 'l' : 'd'}"/>`).join('')}
      <path class="k" d="M70 116h60l4 9H66z"/><rect x="0" y="125" width="200" height="6" class="d"/><rect x="146" y="117" width="26" height="8" rx="2.5" class="k"/><circle cx="167" cy="121" r="1.3" class="l"/>`,
  },
  disc: {
    tint: '#ff9a4d',
    art: `<circle cx="112" cy="84" r="72" class="t"/><path class="l o7" d="M112 84 76 22a72 72 0 0 1 42-10zM112 84l36 62a72 72 0 0 1-42 10z"/>
      <path class="d o5" d="M112 84 44 60a72 72 0 0 1 20-30zM112 84l68 24a72 72 0 0 1-20 30z"/>${ring(112, 84, [62, 52, 42, 33], 's l o3')}
      <circle cx="112" cy="84" r="25" class="d"/><circle cx="112" cy="84" r="19" class="s l"/><circle cx="112" cy="84" r="9" class="k"/>`,
  },
  dimension: {
    tint: '#ff6fa3',
    art: `<g transform="rotate(-9 100 82)"><path class="k" d="M14 52q0-7 7-7h158q7 0 7 7v34q0 32-30 32h-22q-17 0-24-19-4-9-10-9t-10 9q-7 19-24 19H44q-30 0-30-32z"/>
      <path fill="#ff5a5f" d="M24 58q0-4 4-4h54q5 0 5 5v14q0 34-26 34H46q-22 0-22-24z"/><path fill="#3fd0e6" d="M176 58q0-4-4-4h-54q-5 0-5 5v14q0 34 26 34h15q22 0 22-24z"/>
      <path fill="#fff" opacity=".35" d="M30 60h22L34 92q-4-4-4-10zM120 60h22l-19 30q-3-7-3-16z"/></g>`,
  },
  game: {
    tint: '#4c9bff',
    art: `<path class="s l o3" d="M100 48V0"/><path class="t" d="M58 46h84c24 0 34 18 40 48 6 27 5 48-11 50-17 2-24-26-41-26H70c-17 0-24 28-41 26-16-2-17-23-11-50 6-30 16-48 40-48z"/>
      <path class="l o5" d="M58 46h84c17 0 27 9 33 26-20-13-130-13-150 0 6-17 16-26 33-26z"/><path class="k" d="M50 66h11v10h10v11H61v10H50V87H40V76h10z"/>
      <circle cx="146" cy="67" r="6" class="k"/><circle cx="146" cy="95" r="6" class="k"/><circle cx="132" cy="81" r="6" class="k"/><circle cx="160" cy="81" r="6" class="k"/>
      <circle cx="80" cy="104" r="12" class="d"/><circle cx="80" cy="102" r="8" class="l"/><circle cx="120" cy="104" r="12" class="d"/><circle cx="120" cy="102" r="8" class="l"/>`,
  },
  vinyl: {
    tint: '#ff6a55',
    art: `<circle cx="88" cy="88" r="78" class="k"/>${ring(88, 88, [70, 63, 56, 49, 42, 35], 's t o3')}
      <path class="l o3" d="M88 88 52 19a78 78 0 0 1 28-9zM88 88l36 69a78 78 0 0 1-28 9z"/><circle cx="88" cy="88" r="28" class="t"/><path class="l o5" d="M60 88a28 28 0 0 1 56 0z"/><circle cx="88" cy="88" r="3.5" class="k"/>
      <circle cx="176" cy="28" r="14" class="d"/><circle cx="176" cy="28" r="7" class="l"/><path class="arm" d="M176 28v66l-34 34"/><path class="l" d="m146 117 9 9-14 13-8-8z"/>`,
  },
  speaker: {
    tint: '#3fcfae',
    art: `${ring(100, 92, [128, 108, 88], 's t o3')}<rect x="58" y="16" width="84" height="134" rx="14" class="d"/><rect x="58" y="16" width="84" height="134" rx="14" class="s t"/>
      <circle cx="100" cy="50" r="17" class="k"/><circle cx="100" cy="50" r="8" class="l"/><circle cx="100" cy="106" r="32" class="k"/><circle cx="100" cy="106" r="25" class="t"/><circle cx="100" cy="106" r="25" class="s l"/><circle cx="100" cy="106" r="10" class="d"/><path class="l o5" d="M78 98a24 24 0 0 1 44 0 40 40 0 0 0-44 0z"/>`,
  },
  tv: {
    tint: '#59c1f0',
    art: `<path class="s l" d="M100 40 72 8M100 40l30-34" stroke-width="3"/><rect x="26" y="38" width="148" height="100" rx="18" class="d"/><rect x="36" y="48" width="106" height="80" rx="13" class="t"/>
      <path class="l o5" d="M49 48h50L58 128h-9q-13 0-13-13V61q0-13 13-13z"/><circle cx="158" cy="66" r="6.5" class="l"/><circle cx="158" cy="88" r="6.5" class="l"/><path class="s l" d="M152 108h12M152 116h12"/><path class="k" d="m54 138-8 16h9l11-16zM146 138l8 16h-9l-11-16z"/>`,
  },
};

// sceneOf picks an activity's scene: by its name, else by the icon it has
// on the remote.
function sceneOf(a) {
  const n = String(a.name || '').toLowerCase();
  const has = (...words) => words.some((w) => n.includes(w));
  if (has('vinyl', 'record', 'turntable', 'phono')) return 'vinyl';
  if (/\b3-?d\b/.test(n)) return 'dimension';
  if (has('blu-ray', 'bluray', 'dvd', 'disc')) return 'disc';
  if (has('playstation', 'xbox', 'nintendo', 'switch', 'game', 'gaming') || /\bps\d?\b/.test(n)) return 'game';
  if (has('bluetooth', 'music', 'speaker', 'radio', 'spotify', 'listen')) return 'speaker';
  if (has('theater', 'theatre', 'cinema', 'projector', 'movie')) return 'theater';
  if (has('apple', 'roku', 'fire tv', 'netflix', 'stream', 'shield')) return 'stream';
  const by = { theater: [10, 24, 32], disc: [4, 21], game: [6, 7, 41, 44], speaker: [3, 11, 23, 25], stream: [13, 14, 15, 16, 17, 22, 35, 36, 37, 38, 39, 40, 45] };
  for (const [scene, ids] of Object.entries(by)) if (ids.includes(a.icon)) return scene;
  return 'tv';
}

// sceneArt is an activity's scene as an element; the tint goes on what
// holds it (see tint).
function sceneArt(a) {
  const d = document.createElement('div');
  d.className = 'scene';
  d.setAttribute('aria-hidden', 'true');
  d.innerHTML = `<svg viewBox="0 0 200 200" preserveAspectRatio="xMidYMin slice">${SCENES[sceneOf(a)].art}</svg>`;
  return d;
}

const tintOf = (a) => SCENES[sceneOf(a)].tint;
