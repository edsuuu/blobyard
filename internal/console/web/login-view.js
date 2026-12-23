import { Ui } from './ui.js';

export class LoginView {
  constructor(app) {
    this.app = app;
  }

  show(root, message) {
    const accessKey = Ui.element('input', { name: 'accessKey', autocomplete: 'username', required: true, spellcheck: 'false', autocapitalize: 'off' });
    const secretKey = Ui.element('input', { name: 'secretKey', type: 'password', autocomplete: 'current-password', required: true });
    const error = Ui.element('p', { class: 'error', role: 'alert' }, message);
    const submit = Ui.element('button', { class: 'primary', type: 'submit' }, 'Entrar');
    const form = Ui.element('form', {
      class: 'corners',
      onsubmit: async (event) => {
        event.preventDefault();
        submit.disabled = true;
        submit.textContent = 'Entrando…';
        error.textContent = '';
        try {
          this.app.signIn(await this.app.api.call('POST', '/api/session', { body: { accessKey: accessKey.value, secretKey: secretKey.value } }));
        } catch (failure) {
          error.textContent = failure.message;
          submit.disabled = false;
          submit.textContent = 'Entrar';
          secretKey.select();
        }
      },
    },
    Ui.element('h1', {}, Ui.element('img', { src: 'favicon.svg', alt: '', width: 48, height: 48 }), 'blobyard'),
    Ui.element('p', { class: 'suave' }, 'Console deste servidor. Entre com a chave raiz, a mesma de BLOBYARD_ROOT_ACCESS_KEY.'),
    Ui.field('Chave de acesso', accessKey),
    Ui.field('Segredo', secretKey),
    error,
    submit);
    document.title = 'Entrar · blobyard';
    root.replaceChildren(Ui.element('main', { class: 'entry ground marked' }, form));
    accessKey.focus();
  }
}
