// Wrapped: 365 dots, one per plan day, that rearrange into each slide's picture.
// Every position comes from the reader's own data in #wrapped-data.
(function () {
  const data = JSON.parse(document.getElementById('wrapped-data').textContent);
  const root = document.documentElement;
  const canvas = document.getElementById('stage');
  const ctx = canvas.getContext('2d');
  const slides = [...document.querySelectorAll('.slide')];
  const segments = document.querySelector('.segments');
  const pauseButton = document.getElementById('pause');
  const still = matchMedia('(prefers-reduced-motion: reduce)').matches;
  const FONT = '"Bricolage Grotesque", system-ui, sans-serif';
  const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'Mei', 'Jun', 'Jul', 'Agu', 'Sep', 'Okt', 'Nov', 'Des'];
  const MONTH_DAYS = [31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31];
  const TAU = Math.PI * 2;

  root.classList.add('story');
  slides.forEach(() => segments.append(document.createElement('i')));

  const clamp = (t) => Math.min(1, Math.max(0, t));
  const ease = (t) => (t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2);
  const easeOut = (t) => 1 - Math.pow(1 - t, 4);
  // Stable pseudo-random number in [0, 1) so dots keep their place on resize.
  const noise = (n) => { const x = Math.sin(n * 127.1) * 43758.5453; return x - Math.floor(x); };

  // Day of year (1-365) to zero-based month and day of month.
  function calendar(date) {
    let month = 0;
    let day = date - 1;
    while (day >= MONTH_DAYS[month]) day -= MONTH_DAYS[month++];
    return { month, day };
  }

  const readings = data.readings.map((r, order) => ({ ...r, order }));
  const byDay = new Map(readings.map((r) => [r.day, r]));
  const activeDates = [...new Set(readings.map((r) => r.date))].filter(Boolean).sort((a, b) => a - b);
  // Place of each active date among its month's active dates.
  const rankInMonth = new Map();
  const perMonth = Array(12).fill(0);
  activeDates.forEach((date) => rankInMonth.set(date, perMonth[calendar(date).month]++));
  const bestMonth = perMonth.indexOf(Math.max(...perMonth));

  const dots = Array.from({ length: 365 }, (_, i) => ({
    reading: byDay.get(i + 1),
    from: null,
    to: null,
    now: { x: 0, y: 0, r: 0, a: 0, c: [0, 0, 0] },
    delay: 0,
  }));

  let W = 0;
  let H = 0;
  let index = 0;
  const startButton = document.getElementById('start');
  let scene = null; // { colors, decor } of the slide on screen
  let previousColor = null;
  let origin = { x: 0, y: 0 };
  let startedAt = 0;
  let frame = 0;

  const rgb = (hex) => [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16));
  const css = (c, a = 1) => `rgba(${c[0]},${c[1]},${c[2]},${a})`;

  function colorsOf(slide) {
    const style = getComputedStyle(slide);
    const read = (name) => rgb(style.getPropertyValue(name).trim());
    return { bg: read('--bg'), fg: read('--fg'), dot: read('--dot'), hi: read('--hi'), dim: read('--dim') };
  }

  // 365 evenly spread points inside the shape of the year, in reading order.
  // Tall boxes stack it as two lines so the digits stay large on phones.
  function yearPoints(year, box) {
    const lines = box.h > box.w * 0.9 ? [year.slice(0, 2), year.slice(2)] : [year];
    const off = document.createElement('canvas');
    const w = (off.width = Math.max(1, Math.round(box.w)));
    const h = (off.height = Math.max(1, Math.round(box.h)));
    const c = off.getContext('2d', { willReadFrequently: true });
    const font = (size) => { c.font = `800 ${size}px ${FONT}`; };
    font(100);
    const measured = lines.map((line) => c.measureText(line));
    const ascent = Math.max(...measured.map((m) => m.actualBoundingBoxAscent));
    const height = ascent + Math.max(...measured.map((m) => m.actualBoundingBoxDescent));
    const lineHeight = height * 1.12;
    const total = height + lineHeight * (lines.length - 1);
    const scale = Math.min((w * 0.98) / Math.max(...measured.map((m) => m.width)), (h * 0.98) / total);
    font(100 * scale);
    c.textAlign = 'center';
    const top = (h - total * scale) / 2;
    lines.forEach((line, i) => c.fillText(line, w / 2, top + (ascent + i * lineHeight) * scale));
    const pixels = c.getImageData(0, 0, w, h).data;
    const bottomOf = (i) => (i === lines.length - 1 ? h : top + ((i + 1) * lineHeight - (lineHeight - height) / 2) * scale);
    const sample = (step) => {
      const points = [];
      lines.forEach((_, i) => {
        for (let x = step / 2; x < w; x += step) {
          for (let y = step / 2; y < bottomOf(i); y += step) {
            if (i && y < bottomOf(i - 1)) continue;
            if (pixels[((y | 0) * w + (x | 0)) * 4 + 3] > 128) points.push([x, y]);
          }
        }
      });
      return points;
    };
    let low = 1;
    let high = Math.max(w, h);
    for (let i = 0; i < 24; i++) {
      const mid = (low + high) / 2;
      if (sample(mid).length >= 365) low = mid; else high = mid;
    }
    const points = sample(low);
    return {
      r: low * 0.4,
      at: (i) => {
        const p = points[Math.floor((i * points.length) / 365)] || [w / 2, h / 2];
        return { x: box.x + p[0], y: box.y + p[1] };
      },
    };
  }

  function label(text, x, y, color, alpha, align = 'center', size = 13) {
    ctx.font = `600 ${size}px ${FONT}`;
    ctx.textAlign = align;
    ctx.textBaseline = 'middle';
    ctx.fillStyle = css(color, alpha);
    ctx.fillText(text, x, y);
  }

  function circle(x, y, r, fill) {
    ctx.beginPath();
    ctx.arc(x, y, r, 0, TAU);
    ctx.fillStyle = fill;
    ctx.fill();
  }

  // The year as twelve rows of days, shared by the streak and comeback slides.
  function yearGrid(box) {
    const labels = 38;
    const cellY = Math.min(box.h / 12, 34);
    const cellX = Math.min((box.w - labels) / 31, cellY * 1.5);
    const r = Math.min(cellX, cellY) * 0.34;
    const at = (date) => {
      const { month, day } = calendar(date);
      return { x: box.x + labels + (day + 0.5) * cellX, y: box.y + (month + 0.5) * cellY };
    };
    // Calls draw(x1, x2, y) for the part of the span in each month.
    const rows = (span, draw) => {
      for (let date = span.from; date <= span.to; date++) {
        const { month, day } = calendar(date);
        const last = Math.min(span.to, date + MONTH_DAYS[month] - 1 - day);
        draw(at(date).x, at(last).x, at(date).y);
        date = last;
      }
    };
    const guides = (colors, p) => {
      MONTHS.forEach((name, i) => label(name, box.x, box.y + (i + 0.5) * cellY, colors.fg, 0.8 * p, 'left'));
      for (let date = 1; date <= 365; date++) {
        const { x, y } = at(date);
        circle(x, y, r * 0.55, css(colors.dim, p));
      }
    };
    return { at, r, rows, guides };
  }

  // Each scene returns place(dot, i) => {x, y, r, a, c, delay} and may draw
  // decor(p) beneath the dots, p running from 0 to 1 as the slide settles.
  const scenes = {
    intro(box, colors) {
      const points = yearPoints('2026', box);
      return {
        place: (dot, i) => ({
          ...points.at(i), r: points.r, a: 1,
          c: dot.reading ? colors.dot : colors.dim, delay: i / 365,
        }),
      };
    },

    total(box, colors) {
      let columns = 1;
      let cell = 0;
      for (let k = 1; k <= 365; k++) {
        const size = Math.min(box.w / k, box.h / Math.ceil(365 / k));
        if (size > cell) [columns, cell] = [k, size];
      }
      return {
        // Read dots land in the order they were checked.
        place: (dot, i) => ({
          x: box.x + ((i % columns) + 0.5) * cell,
          y: box.y + (Math.floor(i / columns) + 0.5) * cell,
          r: cell * (dot.reading ? 0.42 : 0.2), a: 1,
          c: dot.reading ? colors.dot : colors.dim,
          delay: dot.reading ? dot.reading.order / readings.length : 0,
        }),
      };
    },

    books(box, colors) {
      const rows = box.w > 700 ? 2 : 3;
      const perRow = Math.ceil(66 / rows);
      const width = Math.min(box.w / perRow, 44);
      const rowHeight = Math.min(box.h / rows, 220);
      const spines = data.books.map((book, i) => {
        const height = (rowHeight - 14) * (0.38 + 0.62 * Math.sqrt(book.total / 150));
        const base = box.y + (Math.floor(i / perRow) + 1) * rowHeight - 6;
        return { ...book, x: box.x + (i % perRow) * width, y: base - height, height, i };
      });
      const target = spines.filter((s) => s.read);
      return {
        decor(p) {
          for (let row = 0; row < rows; row++) {
            ctx.fillStyle = css(colors.dim, p);
            ctx.fillRect(box.x, box.y + (row + 1) * rowHeight - 5, width * Math.min(perRow, 66 - row * perRow) - 2, 3);
          }
          for (const s of spines) {
            const w = width - 3;
            ctx.fillStyle = css(colors.dim, p);
            ctx.beginPath();
            ctx.roundRect(s.x, s.y, w, s.height, [3, 3, 0, 0]);
            ctx.fill();
            const filled = s.height * (s.read / s.total) * easeOut(clamp(p * 2.2 - 0.5 - s.i / 95));
            if (filled <= 0) continue;
            ctx.save();
            ctx.clip();
            ctx.fillStyle = css(s.read === s.total ? colors.hi : colors.dot);
            ctx.fillRect(s.x, s.y + s.height - filled, w, filled);
            ctx.restore();
          }
        },
        // Readings fall into the shelf and become the fill.
        place(dot, i) {
          const s = target[Math.floor(noise(i) * target.length)];
          return {
            x: s.x + width / 2, y: s.y + s.height * 0.8, r: width * 0.16,
            a: 0, c: colors.hi, delay: s.i / 66, fadeLate: Boolean(dot.reading),
          };
        },
      };
    },

    months(box, colors) {
      const floor = 26;
      const height = box.h - floor;
      const column = Math.min(box.w / 12, 110);
      const tallest = perMonth[bestMonth];
      let across = 1;
      let cell = 0;
      for (let k = 1; k <= 8; k++) {
        const size = Math.min((column * 0.84) / k, height / Math.ceil(tallest / k));
        if (size > cell) [across, cell] = [k, size];
      }
      cell = Math.min(cell, 26);
      return {
        decor(p) {
          MONTHS.forEach((name, m) => {
            const x = box.x + (m + 0.5) * column;
            ctx.fillStyle = css(colors.dim, p);
            ctx.fillRect(x - column * 0.42, box.y + height + 3, column * 0.84, 3);
            label(column < 34 ? name[0] : name, x, box.y + box.h - 7, m === bestMonth ? colors.hi : colors.fg, p, 'center', 14);
          });
        },
        place(dot, i) {
          if (!dot.reading || !dot.reading.date) return hidden(i, box);
          const { month } = calendar(dot.reading.date);
          const rank = rankInMonth.get(dot.reading.date);
          return {
            x: box.x + (month + 0.5) * column + ((rank % across) - (across - 1) / 2) * cell,
            y: box.y + height - (Math.floor(rank / across) + 0.5) * cell,
            r: cell * 0.41, a: 1, c: month === bestMonth ? colors.hi : colors.dot,
            delay: month / 14 + rank / 200,
          };
        },
      };
    },

    streak(box, colors) {
      const grid = yearGrid(box);
      const { from, to } = data.streak;
      return {
        decor(p) {
          grid.guides(colors, p);
          // One continuous stroke, drawn day by day across the month rows.
          const drawn = from + (to - from) * easeOut(clamp(p * 2 - 1));
          if (p <= 0.5) return;
          grid.rows({ from, to: Math.round(drawn) }, (x1, x2, y) => {
            ctx.fillStyle = css(colors.hi);
            ctx.beginPath();
            ctx.roundRect(x1 - grid.r * 1.5, y - grid.r * 1.5, x2 - x1 + grid.r * 3, grid.r * 3, grid.r * 1.5);
            ctx.fill();
          });
        },
        place(dot, i) {
          if (!dot.reading || !dot.reading.date) return hidden(i, box);
          const { date } = dot.reading;
          const inside = date >= from && date <= to;
          return { ...grid.at(date), r: grid.r, a: 1, c: inside ? colors.bg : colors.dot, delay: date / 365 };
        },
      };
    },

    comeback(box, colors) {
      const grid = yearGrid(box);
      const { from, to } = data.gap;
      const back = to + 1;
      return {
        decor(p) {
          grid.guides(colors, p);
          const reach = clamp(p * 2 - 0.7);
          if (reach <= 0) return;
          grid.rows({ from, to: Math.round(from + (to - from) * reach) }, (x1, x2, y) => {
            ctx.strokeStyle = css(colors.hi, 0.75);
            ctx.lineWidth = 2;
            ctx.setLineDash([2, 5]);
            ctx.beginPath();
            ctx.moveTo(x1 - grid.r, y);
            ctx.lineTo(x2 + grid.r, y);
            ctx.stroke();
            ctx.setLineDash([]);
          });
          const ring = clamp(p * 3 - 2);
          if (ring <= 0) return;
          const { x, y } = grid.at(back);
          ctx.strokeStyle = css(colors.hi, ring);
          ctx.lineWidth = 3;
          ctx.beginPath();
          ctx.arc(x, y, grid.r * (5 - 2.6 * easeOut(ring)), 0, TAU);
          ctx.stroke();
        },
        place(dot, i) {
          if (!dot.reading || !dot.reading.date) return hidden(i, box);
          const { date } = dot.reading;
          return {
            ...grid.at(date), r: grid.r * (date === back ? 1.35 : 1), a: 1,
            c: date >= back ? colors.hi : colors.dot, delay: date / 365,
          };
        },
      };
    },

    clock(box, colors) {
      const radius = Math.min(box.w, box.h) / 2 - 18;
      const cx = box.x + box.w / 2;
      const cy = box.y + box.h / 2;
      const angle = (minute) => (minute / 1440) * TAU - Math.PI / 2;
      const { from, to } = data.period;
      const start = angle(from * 60);
      const sweep = (((to - from + 24) % 24) / 24) * TAU;
      return {
        decor(p) {
          ctx.beginPath();
          ctx.moveTo(cx, cy);
          ctx.arc(cx, cy, radius, start, start + sweep * easeOut(p));
          ctx.closePath();
          ctx.fillStyle = css(colors.dim, 0.75);
          ctx.fill();
          ctx.beginPath();
          ctx.arc(cx, cy, radius, 0, TAU);
          ctx.strokeStyle = css(colors.dim, p);
          ctx.lineWidth = 2;
          ctx.stroke();
          [0, 6, 12, 18].forEach((hour) => {
            const a = angle(hour * 60);
            label(String(hour).padStart(2, '0'), cx + Math.cos(a) * (radius + 11), cy + Math.sin(a) * (radius + 11), colors.fg, p);
          });
        },
        place(dot, i) {
          if (!dot.reading || !dot.reading.date) return hidden(i, box);
          const { minute, date } = dot.reading;
          const hour = minute / 60;
          const inside = from < to ? hour >= from && hour < to : hour >= from || hour < to;
          const distance = radius * (0.32 + 0.6 * Math.sqrt(noise(date)));
          return {
            x: cx + Math.cos(angle(minute)) * distance,
            y: cy + Math.sin(angle(minute)) * distance,
            r: Math.max(3, radius * 0.024), a: 0.95,
            c: inside ? colors.hi : colors.dot, delay: minute / 1440,
          };
        },
      };
    },

    community(box, colors) {
      const count = Math.min(365, data.readers);
      const spread = Math.min(box.w, box.h) / 2 / Math.sqrt(count + 3);
      const cx = box.x + box.w / 2;
      const cy = box.y + box.h / 2;
      return {
        // One dot per reader; the reader is the one in the middle.
        place(dot, i) {
          if (i >= count) return hidden(i, box);
          const you = i === 0 && readings.length > 0;
          const distance = i ? spread * Math.sqrt(i + 2) : 0;
          return {
            x: cx + Math.cos(i * 2.39996) * distance,
            y: cy + Math.sin(i * 2.39996) * distance,
            r: spread * (you ? 1 : 0.62), a: 1,
            c: you ? colors.hi : colors.dot, delay: i / count,
          };
        },
      };
    },

    finale(box, colors) {
      const points = yearPoints('2027', box);
      return { place: (dot, i) => ({ ...points.at(i), r: points.r, a: 1, c: colors.dot, delay: i / 365 }) };
    },
  };

  function hidden(i, box) {
    return { x: box.x + noise(i) * box.w, y: H + 20, r: 0, a: 0, delay: 0 };
  }

  const TRAVEL = 1000; // one dot's flight
  const STAGGER = 900; // spread of departures
  const SETTLE = TRAVEL + STAGGER;

  function layout(instant) {
    const box = canvas.getBoundingClientRect();
    const ratio = Math.min(window.devicePixelRatio || 1, 2);
    W = box.width;
    H = box.height;
    canvas.width = Math.round(W * ratio);
    canvas.height = Math.round(H * ratio);
    ctx.setTransform(ratio, 0, 0, ratio, 0, 0);

    const slide = slides[index];
    const viz = slide.querySelector('.viz').getBoundingClientRect();
    const colors = colorsOf(slide);
    const area = { x: viz.left, y: viz.top, w: viz.width, h: Math.max(40, viz.height) };
    const picture = scenes[slide.dataset.scene](area, colors);
    scene = { colors, decor: picture.decor };
    dots.forEach((dot, i) => {
      const to = picture.place(dot, i);
      to.c = to.c || dot.now.c;
      dot.from = { ...dot.now, c: dot.now.a ? dot.now.c : to.c };
      dot.to = to;
      dot.delay = to.delay * STAGGER;
    });
    startedAt = instant ? -1e6 : performance.now();
    cancelAnimationFrame(frame);
    draw(performance.now());
  }

  function draw(time) {
    const elapsed = time - startedAt;
    ctx.fillStyle = css(previousColor || scene.colors.bg);
    ctx.fillRect(0, 0, W, H);
    const reach = easeOut(clamp(elapsed / 900)) * Math.hypot(W, H);
    if (previousColor) circle(origin.x, origin.y, reach, css(scene.colors.bg));

    const p = clamp(elapsed / SETTLE);
    if (scene.decor) {
      ctx.save();
      scene.decor(ease(p));
      ctx.restore();
    }
    dots.forEach((dot, i) => {
      const t = ease(clamp((elapsed - dot.delay) / TRAVEL));
      const { from, to, now } = dot;
      // A slight arc keeps the flights from reading as straight lines.
      const bend = Math.sin(t * Math.PI) * 0.12 * (noise(i + 9) - 0.5);
      now.x = from.x + (to.x - from.x) * t - (to.y - from.y) * bend;
      now.y = from.y + (to.y - from.y) * t + (to.x - from.x) * bend;
      now.r = from.r + (to.r - from.r) * t;
      now.a = to.fadeLate ? (t < 0.85 ? Math.max(from.a, 0.9) : (1 - t) * 6) : from.a + (to.a - from.a) * t;
      now.c = from.c.map((v, k) => Math.round(v + (to.c[k] - v) * t));
      if (now.a > 0.01 && now.r > 0.1) circle(now.x, now.y, now.r, css(now.c, clamp(now.a)));
    });
    if (elapsed < SETTLE + 100) frame = requestAnimationFrame(draw);
    else previousColor = scene.colors.bg;
  }

  function countUp(element) {
    const total = Number(element.textContent);
    if (still || !total) return;
    const from = performance.now();
    (function tick(time) {
      const t = clamp((time - from) / 1400);
      element.textContent = Math.round(total * easeOut(t));
      if (t < 1 && !element.closest('[hidden]')) requestAnimationFrame(tick);
      else element.textContent = total;
    })(from);
  }

  function show(next, from) {
    if (next < 0 || next >= slides.length) return;
    if (scene) previousColor = scene.colors.bg;
    origin = from || { x: W, y: H / 2 };
    index = next;
    slides.forEach((slide, i) => { slide.hidden = i !== index; });
    [...segments.children].forEach((segment, i) => {
      segment.className = i < index ? 'done' : i === index ? 'now' : '';
    });
    root.classList.toggle('first', index === 0);
    root.classList.toggle('last', index === slides.length - 1);
    const slide = slides[index];
    document.querySelector('.bar').style.color = `rgb(${colorsOf(slide).fg})`;
    document.querySelector('meta[name=theme-color]').content = getComputedStyle(slide).getPropertyValue('--bg').trim();
    document.getElementById('announce').textContent = slide.querySelector('.copy').textContent.replace(/\s+/g, ' ').trim();
    layout(still);
    slide.querySelectorAll('[data-count]').forEach(countUp);
    root.classList.toggle('waiting', !startButton.hidden && index === 0);
  }

  // Playing, held and paused are separate so releasing a hold keeps a pause.
  let paused = false;
  let held = false;
  const updatePause = () => root.classList.toggle('paused', paused || held);
  function setPaused(value) {
    paused = value;
    pauseButton.setAttribute('aria-pressed', String(paused));
    updatePause();
    syncMusic();
  }
  pauseButton.addEventListener('click', () => setPaused(!paused));
  segments.addEventListener('animationend', () => show(index + 1));

  [['prev', -1], ['next', 1]].forEach(([id, step]) => {
    const zone = document.getElementById(id);
    let pressedAt = 0;
    zone.addEventListener('pointerdown', () => { pressedAt = performance.now(); held = true; updatePause(); });
    zone.addEventListener('contextmenu', (event) => event.preventDefault());
    zone.addEventListener('click', (event) => {
      // A long press only holds the slide. Keyboard clicks have detail 0.
      if (event.detail && performance.now() - pressedAt > 350) return;
      show(index + step, event.detail ? { x: event.clientX, y: event.clientY } : { x: step > 0 ? W : 0, y: H / 2 });
    });
  });
  ['pointerup', 'pointercancel'].forEach((type) => addEventListener(type, () => { held = false; updatePause(); }));

  addEventListener('keydown', (event) => {
    if (event.ctrlKey || event.metaKey || event.altKey) return;
    if (event.key === 'ArrowRight') show(index + 1, { x: W, y: H / 2 });
    else if (event.key === 'ArrowLeft') show(index - 1, { x: 0, y: H / 2 });
    else if (event.key === 'Escape') location.href = '/';
    else if (event.key === ' ' && event.target === document.body) { event.preventDefault(); setPaused(!paused); }
  });

  // Music plays from the start where the browser allows it. Otherwise the first
  // slide waits, and the tap that starts the story starts the music. Holding a slide keeps it playing; pausing stops it.
  const song = document.getElementById('song');
  const musicButton = document.getElementById('music');
  let blocked = false;
  let wanted = true;
  try { wanted = localStorage.getItem('wrapped-music') !== 'off'; } catch (e) { /* storage blocked */ }
  function syncMusic() {
    if (wanted && !paused && !document.hidden) {
      song.play().then(() => { blocked = false; showMusic(); }, (error) => {
        // AbortError only means a pause arrived before playback began.
        if (error.name !== 'AbortError') { blocked = true; showMusic(); }
      });
    } else {
      song.pause();
    }
    showMusic();
  }
  function showMusic() {
    musicButton.setAttribute('aria-pressed', String(wanted && !blocked));
    if (startButton.hidden !== blocked) return;
    startButton.hidden = !blocked;
    root.classList.toggle('waiting', blocked && index === 0);
    if (scene && index === 0) layout(still); // the button takes room from the picture
  }
  // The same tap reaches the listener below, which starts the music.
  startButton.addEventListener('click', (event) => {
    show(1, event.detail ? { x: event.clientX, y: event.clientY } : undefined);
  });
  musicButton.addEventListener('click', () => {
    wanted = !wanted || blocked;
    blocked = false;
    try { localStorage.setItem('wrapped-music', wanted ? 'on' : 'off'); } catch (e) { /* storage blocked */ }
    syncMusic();
  });
  ['click', 'keydown'].forEach((type) => addEventListener(type, (event) => {
    if (blocked && !musicButton.contains(event.target)) syncMusic();
  }));
  document.addEventListener('visibilitychange', syncMusic);
  syncMusic();

  // Choosing to continue also answers the New Year question on the tracker.
  document.querySelectorAll('[data-continue]').forEach((link) => {
    link.addEventListener('click', () => {
      try { localStorage.setItem(link.dataset.continue, 'yes'); } catch (e) { /* storage blocked; the question returns */ }
    });
  });

  addEventListener('resize', () => { previousColor = null; layout(true); });

  // The first picture is cut from the font, so wait for it, but not for long.
  slides.forEach((slide, i) => { slide.hidden = i !== 0; });
  const font = document.fonts ? document.fonts.load(`800 100px ${FONT}`, '2026') : Promise.resolve();
  Promise.race([font, new Promise((done) => setTimeout(done, 1500))]).catch(() => {}).then(() => {
    const { width, height } = canvas.getBoundingClientRect();
    dots.forEach((dot, i) => {
      dot.now = { x: noise(i) * width, y: height * (0.35 + 0.65 * noise(i + 400)), r: 1.5, a: 0.5, c: [240, 185, 95] };
    });
    show(0);
  });
})();
