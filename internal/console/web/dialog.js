import { Ui } from './ui.js';

export class Dialog {
  constructor(node) {
    this.node = node;
    node.addEventListener('close', () => node.open || this.clear());
  }

  open(title, ...content) {
    this.show(Ui.element('div', { class: 'dialog-body' }, Ui.element('h2', { id: 'dialog-title' }, title), content));
  }

  show(...nodes) {
    this.node.replaceChildren(...nodes);
    if (!this.node.open) {
      this.node.showModal();
    }
  }

  close(result = '') {
    this.node.close(result);
    // O evento close espera o próximo quadro e não vem com a aba oculta: o segredo da chave ficaria na página.
    this.clear();
  }

  clear() {
    this.node.replaceChildren();
  }

  actions(...buttons) {
    return Ui.element('div', { class: 'dialog-actions' }, buttons);
  }

  closer(label = 'Fechar') {
    return Ui.button(label, { onclick: () => this.close() });
  }

  confirm(title, text, action) {
    return new Promise((resolve) => {
      this.node.returnValue = '';
      this.open(title,
        Ui.element('p', {}, text),
        this.actions(
          Ui.button('Cancelar', { autofocus: true, onclick: () => this.close() }),
          Ui.button(action, { class: 'danger', onclick: () => this.close('confirmed') })));
      this.node.addEventListener('close', () => resolve(this.node.returnValue === 'confirmed'), { once: true });
    });
  }
}
