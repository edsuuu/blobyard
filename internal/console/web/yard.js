import { Ui } from './ui.js';

const mebibyte = 1024 ** 2;

// O pátio em pé na borda direita: a listagem inteira em miniatura, um contêiner por linha, na ordem dela.
// Repete o que a tabela diz, então fica fora da leitura de tela e da ordem do teclado.
export class Yard {
  pairs = [];

  constructor() {
    this.frame = Ui.element('div', { class: 'frame', hidden: true });
    this.lane = Ui.element('div', {
      class: 'lane',
      'aria-hidden': 'true',
      onclick: (event) => this.jump(event),
      onmousemove: (event) => this.point(this.nearest(event)),
      onmouseleave: () => this.point(null),
    }, this.frame);
    this.space = Ui.element('a', { class: 'free', href: '#/health', hidden: true });
    this.node = Ui.element('aside', { class: 'yard', 'aria-label': 'Espaço no disco' }, this.lane, this.space);
  }

  // De 1 a 6: até 1 MiB vale um, e cada mais um vale oito vezes o tamanho.
  static length(size) {
    return size <= mebibyte ? 1 : Math.min(2 + Math.floor(Math.log2(size / mebibyte) / 3), 6);
  }

  add(row, title, size, kinds = []) {
    const box = Ui.element('span', { class: ['box', ...kinds].filter(Boolean).join(' '), title });
    box.style.setProperty('--length', Yard.length(size));
    const pair = { box, row };
    ['mouseenter', 'mouseleave', 'focusin', 'focusout'].forEach((event) => row.addEventListener(event, () => this.light(pair)));
    this.pairs.push(pair);
    this.lane.append(box);
    this.lane.classList.toggle('many', this.pairs.length > 40);
    this.lane.classList.toggle('crowded', this.pairs.length > 120);
  }

  light(pair) {
    const isPointed = pair === this.pointed || pair.row.matches(':hover, :focus-within');
    [pair.box, pair.row].forEach((node) => node.classList.toggle('pointed', isPointed));
  }

  point(pair) {
    const previous = this.pointed;
    this.pointed = pair;
    [previous, pair].filter(Boolean).forEach((each) => this.light(each));
  }

  // Um contêiner pode ter 3 px de altura: vale o mais perto do ponteiro, sem mira.
  nearest({ clientY }) {
    return this.pairs.find(({ box }) => clientY <= box.getBoundingClientRect().bottom) ?? this.pairs.at(-1) ?? null;
  }

  jump(event) {
    const pair = this.nearest(event);
    if (pair) {
      pair.row.scrollIntoView({ block: 'center' });
      pair.row.querySelector('a, button').focus({ preventScroll: true });
    }
  }

  // pick deixa a linha e o contêiner em cobre enquanto a gaveta dela está aberta.
  pick(row) {
    const pair = this.pairs.find((each) => each.row === row);
    const paint = (isPicked) => [pair.box, row].forEach((node) => node.classList.toggle('picked', isPicked));
    paint(true);
    return () => paint(false);
  }

  // ponytail: mede todas as linhas a cada rolagem; com dezenas de milhares carregadas, trocar por busca binária.
  follow(top) {
    const seen = this.pairs.filter(({ row }) => {
      const box = row.getBoundingClientRect();
      return box.bottom > top && box.top < innerHeight;
    });
    this.frame.hidden = !seen.length;
    if (seen.length) {
      const [first, last] = [seen[0].box, seen.at(-1).box];
      this.frame.style.top = `${first.offsetTop - 4}px`;
      this.frame.style.height = `${last.offsetTop + last.offsetHeight - first.offsetTop + 10}px`;
    }
  }

  showSpace({ free, total, writesSuspended }) {
    this.space.hidden = false;
    this.space.replaceChildren(
      Ui.element('strong', {}, Ui.bytes(free)), ' ',
      Ui.element('span', {}, writesSuspended ? 'livres, escrita suspensa' : `livres de ${Ui.bytes(total)}`));
  }
}
