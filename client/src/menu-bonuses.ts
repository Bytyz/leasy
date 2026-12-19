// Bonus icons bouncing inside the menu controls area. The arena is part of the
// overlay, so the loop stops while the menu is hidden and restarts when shown.

interface BonusOrb {
  el: HTMLElement;
  x: number;
  y: number;
  vx: number;
  vy: number;
  size: number;
  angle: number;
  spin: number;
}

const ORB_SIZE = 34;
const ORB_EDGE_PADDING = 6;

export function startMenuBonusArena(): void {
  const arena = document.getElementById('bonus-arena');
  if (!arena) return;
  const orbs: BonusOrb[] = Array.from(arena.querySelectorAll<HTMLElement>('.bonus-icon')).map((el) => ({
    el,
    x: 0,
    y: 0,
    vx: 0,
    vy: 0,
    size: ORB_SIZE,
    angle: 0,
    spin: 0,
  }));
  if (orbs.length === 0) return;

  const menu = arena.closest<HTMLElement>('#menu');
  const tooltip = document.getElementById('bonus-tooltip');
  let tooltipTimer = 0;
  let width = 0;
  let height = 0;
  let seeded = false;
  let running = false;
  let raf = 0;
  let lastFrame = 0;

  const hideTooltip = () => {
    if (!tooltip) return;
    tooltip.classList.add('hidden');
    tooltip.textContent = '';
  };
  const showTooltip = (orb: HTMLElement) => {
    const text = orb.dataset.tip;
    if (!tooltip || !text) return;
    tooltip.textContent = text;
    tooltip.classList.remove('hidden');
    if (tooltipTimer !== 0) window.clearTimeout(tooltipTimer);
    tooltipTimer = window.setTimeout(() => {
      tooltipTimer = 0;
      hideTooltip();
    }, 5000);
  };

  arena.addEventListener('click', (event) => {
    const target = (event.target as Element | null)?.closest<HTMLElement>('.bonus-icon');
    if (target && arena.contains(target)) showTooltip(target);
  });
  document.addEventListener('pointerdown', (event) => {
    const target = event.target as Element | null;
    if (target?.closest('.bonus-icon')) return;
    hideTooltip();
  });

  const clampOrbs = () => {
    for (const orb of orbs) {
      orb.size = orb.el.offsetWidth || ORB_SIZE;
      const maxX = Math.max(0, width - orb.size);
      const maxY = Math.max(0, height - orb.size);
      orb.x = Math.min(maxX, Math.max(0, orb.x));
      orb.y = Math.min(maxY, Math.max(0, orb.y));
    }
  };

  const seedOrbs = () => {
    const cols = Math.ceil(Math.sqrt(orbs.length));
    const rows = Math.ceil(orbs.length / cols);
    const cellW = (width - ORB_EDGE_PADDING * 2) / cols;
    const cellH = (height - ORB_EDGE_PADDING * 2) / rows;
    for (let i = 0; i < orbs.length; i += 1) {
      const orb = orbs[i];
      orb.size = orb.el.offsetWidth || ORB_SIZE;
      const col = i % cols;
      const row = Math.floor(i / cols);
      const fx = ((i * 53) % 100) / 100;
      const fy = ((i * 29) % 100) / 100;
      const maxX = Math.max(0, width - orb.size);
      const maxY = Math.max(0, height - orb.size);
      orb.x = Math.min(
        maxX,
        Math.max(0, ORB_EDGE_PADDING + col * cellW + fx * Math.max(0, cellW - orb.size)),
      );
      orb.y = Math.min(
        maxY,
        Math.max(0, ORB_EDGE_PADDING + row * cellH + fy * Math.max(0, cellH - orb.size)),
      );
      const speed = 40 + (i % 4) * 6;
      const angle = 0.7 + i * 2.399963;
      orb.vx = Math.cos(angle) * speed * 1.25;
      orb.vy = Math.sin(angle) * speed;
      if (Math.abs(orb.vy) < 14) orb.vy = (orb.vy < 0 ? -1 : 1) * 18;
      // Each bonus spins around its own center in a random direction.
      orb.angle = Math.random() * Math.PI * 2;
      orb.spin = (Math.random() < 0.5 ? -1 : 1) * (0.9 + Math.random() * 1.1);
    }
    seeded = true;
  };

  const renderOrbs = () => {
    for (const orb of orbs) {
      orb.el.style.transform = `translate3d(${orb.x.toFixed(2)}px, ${orb.y.toFixed(2)}px, 0) rotate(${orb.angle.toFixed(3)}rad)`;
    }
  };

  const step = (now: number) => {
    raf = 0;
    if (!running) return;
    const dt = Math.min(0.05, Math.max(0, (now - lastFrame) / 1000));
    lastFrame = now;
    for (const orb of orbs) {
      orb.angle += orb.spin * dt;
      orb.x += orb.vx * dt;
      orb.y += orb.vy * dt;
      const maxX = Math.max(0, width - orb.size);
      const maxY = Math.max(0, height - orb.size);
      let bounced = false;
      if (orb.x <= 0) {
        orb.x = 0;
        orb.vx = Math.abs(orb.vx);
        bounced = true;
      } else if (orb.x >= maxX) {
        orb.x = maxX;
        orb.vx = -Math.abs(orb.vx);
        bounced = true;
      }
      if (orb.y <= 0) {
        orb.y = 0;
        orb.vy = Math.abs(orb.vy);
        bounced = true;
      } else if (orb.y >= maxY) {
        orb.y = maxY;
        orb.vy = -Math.abs(orb.vy);
        bounced = true;
      }
      if (bounced && Math.random() < 0.5) orb.spin = -orb.spin;
    }
    renderOrbs();
    raf = requestAnimationFrame(step);
  };

  const stop = () => {
    running = false;
    if (raf !== 0) {
      cancelAnimationFrame(raf);
      raf = 0;
    }
  };

  const start = () => {
    if (running) return;
    running = true;
    lastFrame = performance.now();
    raf = requestAnimationFrame(step);
  };

  const sync = () => {
    width = arena.clientWidth;
    height = arena.clientHeight;
    const visible =
      width > 0 && height > 0 && (!menu || !menu.classList.contains('hidden'));
    if (!visible) {
      stop();
      return;
    }
    if (!seeded) seedOrbs();
    else clampOrbs();
    renderOrbs();
    start();
  };

  const resizeObserver = new ResizeObserver(() => sync());
  resizeObserver.observe(arena);
  if (menu) {
    const classObserver = new MutationObserver(() => sync());
    classObserver.observe(menu, { attributes: true, attributeFilter: ['class', 'style'] });
  }
  sync();
}
