import { Ui } from './ui.js';

const mebibyte = 1024 ** 2;

// O pátio da pasta aberta, visto de cima: um contêiner por objeto, na ordem da lista. Repete o que a
// lista já diz, então fica fora da leitura de tela e da ordem do teclado.
export class Yard {
  constructor() {
    this.floor = Ui.element('div', { class: 'yard' });
    this.node = Ui.element('figure', { class: 'yard-sheet', 'aria-hidden': 'true' },
      this.floor,
      Ui.element('figcaption', { class: 'suave' }, 'Cada contêiner é um objeto da lista. Quanto maior o objeto, mais comprido.'));
  }

  // De 1 a 6 vagas: até 1 MiB ocupa uma, e cada mais uma vale oito vezes o tamanho.
  static length(size) {
    return size <= mebibyte ? 1 : Math.min(2 + Math.floor(Math.log2(size / mebibyte) / 3), 6);
  }

  add(entry, row, name, isArriving) {
    const kinds = [
      'box',
      `long-${Yard.length(entry.size)}`,
      entry.marker && 'marker',
      !entry.isLatest && 'old',
      entry.corrupt && 'bad',
      isArriving && 'arriving',
    ];
    const box = Ui.element('span', { class: kinds.filter(Boolean).join(' '), title: entry.marker ? `${name} · marcador de exclusão` : `${name} · ${Ui.bytes(entry.size)}` });
    const pair = [box, row];
    const point = () => {
      const isPointed = pair.some((node) => node.matches(':hover, :focus-within'));
      pair.forEach((node) => node.classList.toggle('pointed', isPointed));
    };
    for (const node of pair) {
      ['mouseenter', 'mouseleave', 'focusin', 'focusout'].forEach((event) => node.addEventListener(event, point));
    }
    box.addEventListener('click', () => row.querySelector('a, button').focus());
    this.floor.append(box);
  }
}
