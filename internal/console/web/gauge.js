import { Ui } from './ui.js';

const columns = 20;
const rows = 5;
const pitch = { width: 20, height: 12 };

// O disco em planta: 100 vagas, cada uma 1% da capacidade.
export class Gauge {
  static draw({ free, total, reserve }, { isDetailed = false } = {}) {
    const slots = columns * rows;
    const used = total ? (total - free) / total : 0;
    const taken = used > 0 ? Math.max(Math.round(used * slots), 1) : 0;
    const reserved = total ? Math.min(Math.round(reserve / total * slots), slots - taken) : 0;
    const each = (start, end, draw) => Array.from({ length: end - start }, (_, index) => {
      const slot = start + index;
      return draw(slot % columns * pitch.width, Math.floor(slot / columns) * pitch.height);
    }).join('');
    const box = (x, y) => `M${x + 1} ${y + 1.5}h18v9h-18z`;
    const ribs = (x, y) => [4, 7, 10, 13, 16].map((rib) => `M${x + rib} ${y + 2.5}v7`).join('');
    const hatch = (x, y) => `M${x + 3} ${y + 10}l8 -8M${x + 9} ${y + 10}l8 -8`;
    return Ui.svg('svg', { viewBox: `0 0 ${columns * pitch.width} ${rows * pitch.height}`, class: 'disk-plan', role: 'img', 'aria-label': `Disco ${Math.round(used * 100)}% ocupado` },
      Ui.svg('path', { d: each(taken, slots, box), class: 'plan-free' }),
      isDetailed && Ui.svg('path', { d: each(slots - reserved, slots, hatch), class: 'plan-reserve' }),
      Ui.svg('g', { class: isDetailed ? 'plan-arrive' : null },
        Ui.svg('path', { d: each(0, taken, box), class: 'plan-box' }),
        isDetailed && Ui.svg('path', { d: each(0, taken, ribs), class: 'plan-ribs' })));
  }
}
