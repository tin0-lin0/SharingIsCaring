// Original pixel illustration for the README. Run from the repo root with
// Node, FFmpeg and the same .local resvg installation used for the app icon.
const fs = require('node:fs');
const { execFileSync } = require('node:child_process');
const { Resvg } = require('../.local/node_modules/@resvg/resvg-js');
const temp = fs.mkdtempSync('.local/readme-');
const tau = Math.PI * 2;
function gif(name, w, h, fps, count, render, scale = 1) {
  const raw = temp + '/' + name + '.rgba',
    fd = fs.openSync(raw, 'w');
  for (let i = 0; i < count; i++) fs.writeSync(fd, render(i / count));
  fs.closeSync(fd);
  execFileSync('ffmpeg', [
    '-hide_banner',
    '-loglevel',
    'error',
    '-y',
    '-f',
    'rawvideo',
    '-pix_fmt',
    'rgba',
    '-s',
    w + 'x' + h,
    '-r',
    String(fps),
    '-i',
    raw,
    '-filter_complex',
    'split[a][b];[b]palettegen=stats_mode=full:reserve_transparent=1[p];' +
      '[a]scale=iw*' +
      scale +
      ':ih*' +
      scale +
      ':flags=neighbor[large];[large][p]paletteuse=dither=none:diff_mode=rectangle',
    '-loop',
    '0',
    'docs/' + name + '.gif',
  ]);
  fs.unlinkSync(raw);
}

// One bit per pixel, one column of bits per number.
const type = {
  A: [126, 9, 9, 9, 126],
  B: [127, 73, 73, 73, 54],
  C: [62, 65, 65, 65, 34],
  D: [127, 65, 65, 65, 62],
  E: [127, 73, 73, 73, 65],
  F: [127, 9, 9, 9, 1],
  G: [62, 65, 73, 73, 122],
  H: [127, 8, 8, 8, 127],
  I: [65, 127, 65],
  K: [127, 8, 20, 34, 65],
  L: [127, 64, 64, 64, 64],
  N: [127, 2, 12, 16, 127],
  O: [62, 65, 65, 65, 62],
  P: [127, 9, 9, 9, 6],
  R: [127, 9, 25, 41, 70],
  S: [38, 73, 73, 73, 50],
  T: [1, 1, 127, 1, 1],
  U: [63, 64, 64, 64, 63],
  Y: [3, 4, 120, 4, 3],
  ' ': [0, 0],
  0: [62, 81, 73, 69, 62],
  4: [24, 20, 18, 127, 16],
};
const width = 400,
  height = 144,
  pixels = new Uint32Array(width * height);
const color = (hex) =>
  0xff000000 |
  (parseInt(hex.slice(4), 16) << 16) |
  (parseInt(hex.slice(2, 4), 16) << 8) |
  parseInt(hex.slice(0, 2), 16);
const ink = color('100f29'),
  white = color('fff8ed'),
  lilac = color('c8abff'),
  mint = color('70ffd5'),
  rose = color('ff89ac');
function box(x, y, w, h, c) {
  x = Math.round(x);
  y = Math.round(y);
  for (let j = Math.max(y, 0); j < Math.min(height, y + h); j++)
    pixels.fill(c, j * width + Math.max(0, x), j * width + Math.min(width, x + w));
}
function tile(x, y, w, h, c, r = 1) {
  box(x + r, y, w - r * 2, h, c);
  box(x, y + r, w, h - 2 * r, c);
  if (r >= 2) box(x + 1, y + 1, w - 2, h - 2, c);
}
function label(str, cx, y, s, fg) {
  const n = [...str].reduce((v, k) => v + type[k].length + 1, -1);
  let x = Math.round(cx - (n * s) / 2);
  for (const k of str) {
    for (const bits of type[k]) {
      for (let j = 0; j < 7; j++) if (bits & (1 << j)) box(x, y + j * s, s, s, fg);
      x += s;
    }
    x += s;
  }
}
function star(x, y, c, r) {
  box(x - r, y, r * 2 + 1, 1, c);
  box(x, y - r, 1, r * 2 + 1, c);
  if (r >= 3) box(x - 1, y - 1, 3, 3, c);
}
function heart(x, y, c, s = 1) {
  for (const [j, line] of [
    '01100110',
    '11111111',
    '11111111',
    '01111110',
    '00111100',
    '00011000',
  ].entries()) {
    for (let i = 0; i < 8; i++) if (line[i] == 1) box(x + (i - 4) * s, y + j * s, s, s, c);
  }
}
let seed = 2747;
const rand = () => (seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0) / 4294967296;
function scenery() {
  const stops = ['100f2f', '201947', '362667', '654087', 'a65591', 'e87595', 'ffa48e', 'ffd890'].map(color);
  for (let y = 0; y < height; y++) {
    const v = Math.min(6.999, y / 14),
      i = Math.floor(v);
    let rgb = 0xff000000;
    for (const b of [0, 8, 16]) {
      const a = (stops[i] >> b) & 255,
        z = (stops[i + 1] >> b) & 255;
      rgb |= Math.round(a + (z - a) * (v - i)) << b;
    }
    box(0, y, width, 1, rgb);
  }
  for (let i = 0; i < 160; i++) {
    const x = rand() * width,
      y = rand() * 65;
    if (y > 9 && y < 42 && Math.abs(x - 200) < 146) continue;
    box(x, y, 1, 1, rand() < 0.25 ? white : color('907db8'));
  }
  // Crescent, high clouds and a lake between two layers of mountain peaks.
  for (let y = -10; y <= 10; y++)
    for (let x = -10; x <= 10; x++)
      if (x * x + y * y < 100 && (x - 5) ** 2 + (y + 4) ** 2 >= 90)
        box(369 + x, 22 + y, 1, 1, color('ffeab9'));
  for (let i = 0; i < 25; i++) {
    const x = rand() * 400,
      y = 54 + rand() * 41;
    for (let j = 0; j < 6; j++)
      box(
        x - 9 + rand() * 18,
        y + rand() * 4,
        6 + Math.floor(rand() * 28),
        1,
        color(y > 85 ? 'ffbb93' : y > 68 ? 'c76a99' : '915193'),
      );
  }
  function ridge(points, rock, snow, depth) {
    for (let i = 1; i < points.length; i++) {
      const [a, u] = points[i - 1],
        [b, v] = points[i];
      for (let x = a; x < b; x++) {
        const y = Math.round(u + ((v - u) * (x - a)) / (b - a) + rand() * 2);
        box(x, y, 1, height - y, rock);
        const light = Math.round((depth - y) * 0.55 + rand() * 3 + Math.sin(x * 0.8));
        if (light > 0 && u > v) box(x, y, 1, light, snow);
      }
    }
  }
  ridge(
    [
      [0, 62],
      [50, 89],
      [78, 66],
      [110, 92],
      [141, 75],
      [174, 104],
      [193, 94],
      [209, 103],
      [264, 74],
      [295, 98],
      [353, 56],
      [398, 86],
      [400, 82],
    ],
    color('674278'),
    color('ed8fa5'),
    91,
  );
  ridge(
    [
      [0, 77],
      [64, 93],
      [87, 82],
      [119, 108],
      [149, 99],
      [179, 110],
      [218, 113],
      [247, 99],
      [262, 101],
      [304, 86],
      [321, 93],
      [370, 78],
      [400, 86],
    ],
    color('322960'),
    color('76508d'),
    94,
  );
  box(0, 111, 400, 33, color('382e67'));
  for (let i = 0; i < 190; i++) {
    const x = 135 + rand() * 130,
      y = 111 + rand() * 33;
    box(
      x,
      y,
      1 + Math.floor(rand() * 12),
      1,
      color(Math.abs(x - 201) < rand() * 32 ? 'da769e' : rand() > 0.5 ? '63447d' : '4d3975'),
    );
  }
  for (let side = 0; side < 2; side++) {
    for (let x = 0; x < 189; x++) {
      const y = Math.round(95 + x * 0.112 + rand() * 3);
      const a = side ? 399 - x : x;
      box(a, y, 1, 3 + Math.round(rand() * 4), color('231e4b'));
      if (x % 4 === 0 && x < 160) {
        const h = Math.round((0.25 + rand()) * (9 + Math.abs(x - 95) * 0.19));
        for (let j = 0; j < h; j++) {
          const w = Math.round(j * 0.14 + (j % 5) * 0.5);
          box(a - w, y - h + j, w * 2 + 1, 1, color('231e4b'));
        }
      }
    }
    for (let x = 0; x < 182; x++) {
      const y = Math.round(118 + Math.max(0, x - 121) * 0.44 + rand() * 2);
      const a = side ? 399 - x : x;
      box(a, y, 1, 40, ink);
      box(a, y - 1, 1, 2, color('534588'));
      if (rand() < 0.42) box(a, y - rand() * 4, 1, 3, ink);
      if (rand() < 0.08) box(a, y - 2, 1, 1, side ? lilac : mint);
    }
  }
  for (const [word, x, c] of [
    ['SHARING', 122, mint],
    ['IS', 209, white],
    ['CARING', 287, lilac],
  ]) {
    for (let j = 0; j < 5; j++) label(word, x, 20 + j, 3, ink);
    label(word, x, 20, 3, c);
  }
  return pixels.slice();
}
const sky = scenery();
const mintCase = ['edfff6', 'b3fee5', '64c3b4', '3c7786', '22405d', '103044', '55ffcf'].map(color);
const berryCase = ['fdf0ff', 'd9caff', 'a996e2', '6859a5', '393365', '261d4a', 'cbb1ff'].map(color);
function desktop(x, y, p, t, friend, done) {
  const [edge, light, shade, mid, dark, screen, glow] = p;
  const r = (a, b, w, h, c) => box(x + a, y + b, w, h, c);
  const b = (a, d, w, h, c, k) => tile(x + a, y + d, w, h, c, k);
  // Case, bezel and phosphor screen.
  b(-35, 0, 70, 51, ink, 3);
  b(-33, 2, 66, 47, mid, 2);
  b(-33, 2, 63, 44, light, 2);
  r(-31, 2, 59, 2, edge);
  r(-33, 4, 2, 39, edge);
  b(-29, 6, 54, 35, shade, 2);
  b(-28, 6, 53, 34, dark, 2);
  b(-26, 8, 49, 31, ink, 2);
  b(-25, 9, 47, 28, screen, 2);
  for (let k = 0; k < 8; k++) r(28, 10 + k * 3, 3, 1, dark);
  for (let k = 0; k < 4; k++) r(-26 + k * 3, 43, 2, 1, mid);
  r(19, 42, 6, 2, dark);
  r(20, 42, 4, 1, glow);
  r(-22, 11, 13, 1, dark);
  r(-23, 12, 4, 1, dark);
  const blink = (t + (friend ? 0.45 : 0)) % 1 > 0.958;
  const dx = friend ? -3 : 0;
  for (let k of [-9, 9]) {
    const a = k + dx;
    if (done) {
      r(a - 2, 20, 2, 3, glow);
      r(a, 18, 3, 2, glow);
      r(a + 3, 20, 2, 3, glow);
    } else {
      b(a - 1, blink ? 22 : 17, 4, blink ? 2 : 7, glow, 1);
      if (!blink) r(a, 17, 2, 1, white);
    }
    r(a + (k < 0 ? -6 : 4), 25, 5, 2, rose);
  }
  r(dx - 3, 24, 2, 2, glow);
  r(dx + 4, 24, 2, 2, glow);
  r(dx - 1, 26, 5, 2, glow);
  r(-20, 50, 40, 4, dark);
  b(-36, 52, 72, 13, ink, 2);
  b(-34, 54, 68, 9, shade, 1);
  r(-33, 54, 64, 6, light);
  r(-28, 56, 10, 3, mid);
  r(-27, 57, 5, 1, glow);
  r(6, 56, 21, 3, dark);
  r(7, 56, 19, 1, ink);
  for (let i = 0; i < 5; i++) r(-12 + 3 * i, 56, 1, 3, mid);
  // Keyboard.
  b(-31, 65, 62, 8, ink, 1);
  r(-28, 66, 56, 4, light);
  r(-29, 69, 58, 2, shade);
  for (let i = 0; i < 13; i++) r(-26 + 4 * i, 67, 3, 1, mid);
  r(-11, 69, 22, 1, light);
  if (done) heart(x - 2, y - 10 - Math.round(Math.sin(t * tau * 5)), rose);
}
function draw(t) {
  pixels.set(sky);
  const f = Math.min(1, t / 0.79),
    done = f === 1;
  for (const [x, y, phase] of [
    [17, 22, 0],
    [43, 40, 0.2],
    [121, 57, 0.3],
    [346, 40, 0.8],
    [270, 8, 0.1],
    [280, 61, 0.5],
    [391, 47, 0.3],
    [24, 69, 0.65],
  ]) {
    star(x, y, white, Math.round(1.2 + 1.2 * Math.sin(t * tau * 2 + phase * tau)));
  }
  if (t < 0.25) {
    const a = Math.round(t * 330);
    for (let j = 0; j < 20; j++) box(80 + a - j, Math.round(1 + (a - j) * 0.16), 2, 1, j < 4 ? white : lilac);
  }
  desktop(65, 56, mintCase, t, false, done);
  desktop(335, 56, berryCase, t, true, done);
  tile(144, 60, 112, 40, ink, 3);
  tile(146, 62, 108, 36, color('251e47'), 2);
  const msg = done ? 'SENT' : '40 GB';
  label(msg, 200, 68, 2, done ? mint : white);
  tile(154, 86, 92, 7, ink);
  for (let i = 0; i < 18; i++)
    box(156 + 5 * i, 88, 4, 3, i < Math.round(f * 18) ? (i < 9 ? mint : lilac) : color('504472'));
  for (let i = 0; i < 2; i++) {
    const a = i ? 256 : 101;
    box(a, 79, 43, 3, ink);
    box(a, 80, 43, 1, i ? lilac : mint);
    for (let j = 0; j < 2; j++) {
      let dx = Math.floor(((t * 5 + j * 0.5) % 1) * 44);
      if (!done && dx >= 4 && dx < 39) {
        tile(a + dx - 4, 76, 9, 9, ink);
        heart(a + dx, 77, i ? lilac : mint);
      }
    }
  }
  for (let i = 0; i < 9; i++)
    box(192 + Math.sin(i * 7 + t * tau) * 8, 111 + i * 4, 6 + i, 1, color('fb92a3'));
  return Buffer.from(pixels.buffer);
}
gif('direct', width, height, 15, 90, draw, 3);

// Illustrative walkthrough. Every folder, time and event below is fictional.
const W = 1120,
  H = 408;
const paper = '#eaf1ff',
  purple = '#c8acff',
  green = '#71f4c6',
  gray = '#9eafcb',
  yellow = '#ffd094',
  blue = '#87ccff';
const clamp = (x) => Math.min(1, Math.max(0, x));
const font = {
  font: {
    loadSystemFonts: false,
    fontFiles: ['consola', 'consolab', 'segoeui', 'segoeuib'].map((n) => 'C:/Windows/Fonts/' + n + '.ttf'),
  },
};
function canvas() {
  let s = '<svg xmlns="http://www.w3.org/2000/svg" width="' + W + '" height="' + H + '">';
  function rect(x, y, w, h, c, r = 0, border = 'none') {
    s +=
      '<rect x="' +
      x +
      '" y="' +
      y +
      '" width="' +
      w +
      '" height="' +
      h +
      '" rx="' +
      r +
      '" fill="' +
      c +
      '" stroke="' +
      border +
      '" stroke-width="2"/>';
  }
  function path(d, c, w = 3, fill = 'none') {
    s +=
      '<path d="' +
      d +
      '" fill="' +
      fill +
      '" stroke="' +
      c +
      '" stroke-width="' +
      w +
      '" stroke-linecap="round" stroke-linejoin="round"/>';
  }
  function dot(x, y, r, c) {
    s += '<circle cx="' + x + '" cy="' + y + '" r="' + r + '" fill="' + c + '"/>';
  }
  function text(x, y, msg, size = 24, c = paper, weight = 400, mono = false, anchor = 'start') {
    s +=
      '<text x="' +
      x +
      '" y="' +
      y +
      '" font-size="' +
      size +
      '" font-weight="' +
      weight +
      '" text-anchor="' +
      anchor +
      '" font-family="' +
      (mono ? 'Consolas' : 'Segoe UI') +
      '" fill="' +
      c +
      '">' +
      msg +
      '</text>';
  }
  function key(x, y, k, label, on) {
    rect(x, y - 29, 39, 39, on ? green : purple, 5);
    text(x + 20, y, k, 27, '#141829', 700, true, 'middle');
    text(x + 54, y, label, 25, on ? green : paper, 600, true);
  }
  function check(x, y, c) {
    path('M' + x + ' ' + y + 'l7 7 14 -16', c, 4);
  }
  const render = () => new Resvg(s + '</svg>', font).render().pixels;
  return { rect, path, dot, text, key, check, render };
}

const drawDemo = (t) => {
  const sec = t * 14;
  const { rect, path, dot, text, key, check, render } = canvas();
  const ready = sec >= 4.2,
    sent = sec >= 6.8,
    opened = sec >= 8.65,
    dl = sec >= 10;
  const pct = clamp((sec - 10) / 2.7),
    done = pct === 1;
  rect(0, 0, W, H, '#101324');
  for (let i = 0; i < 2; i++) {
    const x = i ? 580 : 26,
      tint = i ? purple : green;
    rect(x, 29, 514, 356, '#090c18', 20);
    rect(x, 23, 514, 356, '#171d2f', 20, '#37405c');
    rect(x + 1, 98, 512, 2, '#323a56');
    if (!i) {
      path('M61 49l13 12-13 12M80 73h16', tint, 4);
    } else {
      rect(613, 46, 35, 28, 'none', 5, tint);
      path('M614 55h33', tint, 2);
    }
    text(x + 88, 70, i ? 'Friend’s browser' : 'Your PC', 28, paper, 700);
    for (let j = 0; j < 3; j++) dot(x + 435 + j * 20, 60, 5, '#505977');
  }
  if (!ready) {
    text(60, 145, 'Router checks', 29, purple, 700, true);
    for (const [i, method] of ['PCP', 'NAT-PMP', 'UPnP'].entries()) {
      const y = 193 + i * 45,
        at = 0.1 + 1.24 * i;
      if (sec < at && i) continue;
      const run = sec < at + 1.17,
        c = run ? blue : i === 2 ? green : yellow;
      if (run) {
        for (let j = 0; j < 8; j++)
          dot(
            70 + 9 * Math.cos((tau * j) / 8),
            y - 8 + 9 * Math.sin((tau * j) / 8),
            3,
            (Math.floor(sec * 10) + 8 - j) % 8 < 3 ? blue : '#394e68',
          );
      } else if (i === 2) check(60, y - 9, c);
      else path('M64 ' + (y - 15) + 'l14 14m0 -14-14 14', c);
      text(99, y, 'IPv4', 25, blue, 400, true);
      text(193, y, method, 25, paper, 400, true);
      text(345, y, run ? 'Checking' : i === 2 ? 'Ready' : 'Timed out', 25, c, 400, true);
    }
    key(60, 343, 'A', 'Automatic', false);
  } else {
    dot(69, 141, 8, green);
    text(92, 150, 'Listening', 28, green, 700, true);
    text(60, 199, 'IPv4 / UPnP', 25, blue, 400, true);
    if (!dl) {
      text(
        60,
        245,
        sec < 5.35 ? 'Temporary rule ready' : sent ? 'Link sent privately' : 'Send it in a private chat',
        25,
        gray,
        400,
        true,
      );
      key(60, 331, 'C', sec >= 5.35 ? 'Link copied' : 'Copy link', sec >= 5.35);
    } else {
      text(60, 247, 'DefinitelyPhotos.iso', 26, paper, 700, true);
      rect(60, 275, 446, 12, '#323b54', 6);
      rect(60, 275, Math.max(10, Math.round(446 * pct)), 12, green, 6);
      text(60, 335, done ? 'Sent' : (40 * pct).toFixed(1) + ' / 40.0 GB', 26, green, 700, true);
      text(500, 335, Math.floor(pct * 100) + '%', 26, gray, 400, true, 'end');
    }
  }
  if (!sent) {
    const cy = 197 + Math.round(Math.sin(sec * 2) * 4);
    dot(837, cy, 66, '#252942');
    rect(799, cy - 22, 76, 48, 'none', 6, purple);
    path('M800 ' + (cy - 20) + 'l37 27 37 -27', purple);
    text(837, 318, 'Waiting for the link…', 26, gray, 400, false, 'middle');
  } else if (!opened) {
    rect(805, 139, 64, 64, '#323048', 17);
    path('M819 162l18 -6 18 6v10q0 15 -18 23q-18 -8 -18 -23z', yellow);
    path('M837 165v10', yellow);
    dot(837, 182, 2.5, yellow);
    text(837, 258, 'Certificate warning', 30, yellow, 700, false, 'middle');
    text(837, 307, 'Did your friend send this link?', 25, paper, 400, false, 'middle');
  } else {
    text(614, 150, 'Shared files', 30, paper, 700);
    dot(917, 140, 6, green);
    text(934, 148, 'Connected', 22, green, 600);
    rect(610, 181, 454, 89, '#101624', 10, '#2d3953');
    text(627, 218, 'DefinitelyPhotos.iso', 23, paper, 600);
    text(627, 249, '40 GB', 20, gray);
    const hot = sec > 9.55 && sec < 10.3;
    rect(903, 204, 144, 43, hot ? green : '#1c3a3a', 9);
    text(975, 233, 'Download', 22, hot ? '#11272d' : green, 700, false, 'middle');
    if (dl) {
      if (done) check(618, 319, green);
      text(done ? 655 : 617, 328, done ? 'Download complete' : 'Downloading…', 25, done ? green : gray, 600);
      if (!done) text(1047, 328, Math.floor(pct * 100) + '%', 24, purple, 700, true, 'end');
    }
    if (sec < 10.4) {
      const u = clamp((sec - 8.6) / 1.12),
        k = sec >= 9.94 && sec < 10.12 ? 3 : 0;
      const x = Math.round(838 + 164 * u),
        y = Math.round(342 - 109 * u) + k;
      path('M' + x + ' ' + y + 'l6 33 8 -11 14 -1z', '#080b14', 3, '#ffffff');
    }
  }
  // The two panels connect only once the sender shares the link.
  if (sent && !done) {
    const x = 540 + Math.round(((sec * 2) % 1) * 39);
    for (let j = 0; j < 3; j++) dot(550 + j * 10, 213, 2, '#625983');
    dot(x, 213, 4, green);
  }
  return render();
};
gif('walkthrough', W, H, 10, 140, drawDemo);

// One successful IPv4 mapping on a home router. Requests travel right,
// the file travels left, and the last step shows normal cleanup.
function drawMapping(t) {
  const { rect, dot, path, text, render } = canvas();
  const sec = t * 12;
  const step = Math.floor(sec / 3);
  const u = (sec % 3) / 3;
  const coral = '#ff91ac';
  const ink = '#0c1020';
  const accent = [coral, yellow, green, purple][step];
  const isOpen = sec >= 4.65 && sec < 10.4;
  const color = isOpen ? green : coral;
  const captions = [
    'An incoming request stops at the router.',
    'The app asks the router to forward one port.',
    'Your friend connects and downloads the file.',
    'You quit. The app asks to remove the rule.',
  ];
  const label = (x, y, value, tint = paper, size = 30) => text(x, y, value, size, tint, 700, false, 'middle');
  rect(0, 0, W, H, '#101324');
  rect(21, 20, W - 42, H - 40, ink, 24);
  for (let i = 0; i < 4; i++) {
    const x = 55 + i * 255;
    rect(x, 48, 244, 8, '#2f354f', 4);
    if (i <= step) rect(x, 48, i === step ? Math.max(8, 244 * u) : 244, 8, accent, 4);
  }
  label(560, 113, captions[step], paper, 36);
  const link = isOpen ? '#277461' : '#38435f';
  path('M244 234H876', link, 5);
  function pc(x, tint, name) {
    rect(x - 82, 174, 164, 112, tint, 14);
    rect(x - 72, 184, 144, 92, '#1d2340', 7);
    path('M' + (x - 91) + ' 294h182', tint, 10);
    for (const dx of [-24, 24]) rect(x + dx - 5, 213, 10, 17, tint, 4);
    path('M' + (x - 15) + ' 240q15 18 30 0', tint, 6);
    label(x, 352, name, tint);
  }
  pc(163, purple, 'Friend');
  pc(957, blue, 'Your PC');
  path('M489 236l-11 -62M631 236l11 -62', gray, 9);
  rect(459, 209, 202, 75, '#202842', 15, color);
  for (const x of [483, 500, 517]) dot(x, 247, 5, x === 517 ? color : gray);
  text(585, 256, isOpen ? '38471' : 'CLOSED', 25, color, 700, true, 'middle');
  label(560, 352, 'Home router');
  function arrow(x, dir, shade) {
    const d = dir * 12;
    path(`M${x - d} 234h${2 * d}m${-d} -12l${d} 12 ${-d} 12`, shade, 6);
  }
  if (step === 0) {
    if (u < 0.45) arrow(268 + 160 * u / 0.45, 1, purple);
    else path('M415 222l24 24m0 -24-24 24', coral, 6);
  } else if (step === 1 || step === 3) {
    const end = step === 1 ? 0.55 : 1.4 / 3;
    if (u < end) arrow(850 - 160 * u / end, -1, accent);
    else if (isOpen) path('M680 233l10 10 20 -22', green, 6);
    else path('M682 222l24 24m0 -24-24 24', coral, 6);
  } else if (u < 0.4) {
    const x = 266 + 588 * u / 0.4;
    if (x < 441 || x > 679) arrow(x, 1, purple);
  } else {
    for (let j = 0; j < 10; j++) {
      const x = 850 - (u - 0.4) * 1260 + j * 72;
      if ((x > 262 && x < 440) || (x > 680 && x < 852)) arrow(x, -1, green);
    }
  }
  return render();
}
gif('mapping', W, H, 12, 144, drawMapping);
fs.rmdirSync(temp);
