import { Ui } from './ui.js';

const shape = 'M12 18H88L78.5 101Q78 106 72 106H28Q22 106 21.5 101Z';
const top = 18;
const height = 88;
let instances = 0;

export class Gauge {
  static draw({ free, total, reserve }, { isDetailed = false } = {}) {
    const used = total ? (total - free) / total : 0;
    const clip = `bucket-clip-${++instances}`;
    const line = (fraction, attributes) => Ui.svg('line', { y1: top + height * (1 - fraction), y2: top + height * (1 - fraction), ...attributes });
    return Ui.svg('svg', { viewBox: '0 0 100 110', role: 'img', 'aria-label': `Disco ${Math.round(used * 100)}% ocupado` },
      Ui.svg('clipPath', { id: clip }, Ui.svg('path', { d: shape })),
      Ui.svg('path', { d: 'M12 18C20-5 80-5 88 18', class: 'bucket-wall', 'fill-opacity': '0' }),
      Ui.svg('path', { d: shape, class: 'bucket-wall' }),
      Ui.svg('g', { 'clip-path': `url(#${clip})` },
        Ui.svg('rect', { x: 0, y: top + height * (1 - used), width: 100, height: height * used, class: 'bucket-level' })),
      isDetailed && [0.25, 0.5, 0.75].map((fraction) => line(fraction, { x1: 13 + (1 - fraction) * 9.8, x2: 27 + (1 - fraction) * 9.8, class: 'bucket-mark' })),
      isDetailed && reserve / total >= 0.04 && line(Math.max(1 - reserve / total, 0), { x1: 6, x2: 94, class: 'bucket-reserve' }),
      Ui.svg('path', { d: 'M10 18H90', class: 'bucket-rim' }));
  }
}
