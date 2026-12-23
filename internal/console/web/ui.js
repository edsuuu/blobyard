const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB'];
const number = new Intl.NumberFormat('pt-BR', { maximumFractionDigits: 1 });
const moment = new Intl.DateTimeFormat('pt-BR', { dateStyle: 'short', timeStyle: 'short' });

export class Ui {
  static element(tag, attributes = {}, ...children) {
    return Ui.fill(document.createElement(tag), attributes, children);
  }

  static svg(tag, attributes = {}, ...children) {
    return Ui.fill(document.createElementNS('http://www.w3.org/2000/svg', tag), attributes, children);
  }

  static fill(node, attributes, children) {
    for (const [name, value] of Object.entries(attributes)) {
      if ([false, null, undefined].includes(value)) {
        continue;
      }
      if (name.startsWith('on')) {
        node.addEventListener(name.slice(2), value);
        continue;
      }
      node.setAttribute(name, value === true ? '' : value);
    }
    node.append(...children.flat(Infinity).filter((child) => ![false, null, undefined].includes(child)));
    return node;
  }

  static icon(name) {
    return Ui.svg('svg', { class: 'icon', 'aria-hidden': 'true' }, Ui.svg('use', { href: `#i-${name}` }));
  }

  static button(label, { icon, ...attributes } = {}) {
    return Ui.element('button', { type: 'button', ...attributes }, icon && Ui.icon(icon), label);
  }

  static bytes(total) {
    const power = total > 0 ? Math.min(Math.floor(Math.log2(total) / 10), units.length - 1) : 0;
    return `${number.format(total / 1024 ** power)} ${units[power]}`;
  }

  static count(total, one, many) {
    return `${number.format(total)} ${total === 1 ? one : many}`;
  }

  static date(text) {
    return moment.format(new Date(text));
  }

  static field(label, control, hint) {
    return Ui.element('label', { class: 'field' }, label, control, hint && Ui.element('small', {}, hint));
  }

  static table(caption, columns, rows) {
    return Ui.element('table', {},
      Ui.element('caption', { class: 'sr' }, caption),
      Ui.element('thead', {}, Ui.element('tr', {}, columns.map(([label, kind]) => Ui.element('th', { scope: 'col', class: kind }, label)))),
      Ui.element('tbody', {}, rows));
  }

  static copyField(label, value) {
    const text = Ui.element('code', { class: 'command', 'data-value': label }, value);
    const button = Ui.button('Copiar', {
      icon: 'copy',
      'aria-label': `Copiar ${label.toLowerCase()}`,
      onclick: async () => {
        button.lastChild.textContent = await Ui.copy(text) ? 'Copiado' : 'Selecionado: copie pelo teclado';
      },
    });
    return Ui.element('div', { class: 'field' }, label, Ui.element('div', { class: 'copy' }, text, button));
  }

  static async copy(node) {
    getSelection().selectAllChildren(node);
    if (!navigator.clipboard) {
      return document.execCommand('copy');
    }
    return navigator.clipboard.writeText(node.textContent).then(() => true, () => false);
  }

  static empty(title, text, command) {
    return Ui.element('div', { class: 'state' },
      Ui.element('h2', {}, title),
      Ui.element('p', { class: 'suave' }, text),
      command && Ui.element('pre', {}, command));
  }
}
