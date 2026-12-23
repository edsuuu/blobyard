import { Ui } from './ui.js';

export class KeysView {
  constructor(app) {
    this.app = app;
  }

  async render() {
    const [keys, buckets] = await Promise.all([this.app.api.call('GET', '/api/keys'), this.app.api.call('GET', '/api/buckets')]);
    return [
      Ui.element('div', { class: 'head' },
        Ui.element('div', {},
          Ui.element('h1', { tabindex: '-1' }, 'Chaves de acesso'),
          Ui.element('p', { class: 'suave' }, 'Dê a cada aplicação uma chave própria, presa aos buckets dela. A chave raiz fica só com você.'))),
      buckets.length ? this.creator(buckets) : null,
      Ui.element('div', { class: 'sheet' }, keys.length ? this.table(keys) : Ui.empty(
        'Nenhuma chave extra',
        buckets.length ? 'Escolha os buckets acima e crie a primeira.' : 'Crie um bucket antes: a chave é sempre presa a um ou mais buckets.')),
    ];
  }

  creator(buckets) {
    const choices = buckets.map((bucket) => Ui.element('input', { type: 'checkbox', value: bucket.name }));
    const readOnly = Ui.element('input', { type: 'radio', name: 'mode' });
    return Ui.element('form', {
      class: 'bar',
      onsubmit: (event) => {
        event.preventDefault();
        this.create(choices.filter((choice) => choice.checked).map((choice) => choice.value), readOnly.checked);
      },
    },
    Ui.element('fieldset', { class: 'stack choices' },
      Ui.element('legend', {}, 'Buckets da nova chave'),
      choices.map((choice) => Ui.element('label', { class: 'check' }, choice, choice.value))),
    Ui.element('fieldset', {},
      Ui.element('legend', {}, 'Acesso'),
      Ui.element('label', { class: 'check' }, Ui.element('input', { type: 'radio', name: 'mode', checked: true }), 'Leitura e escrita'),
      Ui.element('label', { class: 'check' }, readOnly, 'Somente leitura')),
    Ui.element('button', { class: 'primary push', type: 'submit', 'data-focus': 'new-key' }, 'Criar chave'));
  }

  async create(buckets, readOnly) {
    let key;
    try {
      key = await this.app.api.call('POST', '/api/keys', { body: { buckets, readOnly } });
    } catch (error) {
      this.app.toast(error.message);
      return;
    }
    await this.app.refresh('new-key');
    this.app.dialog.open('Chave criada',
      Ui.element('p', {}, 'Copie o segredo agora: ele não aparece de novo.'),
      Ui.copyField('Chave de acesso', key.accessKey),
      Ui.copyField('Segredo', key.secret),
      this.app.dialog.actions(this.app.dialog.closer('Já guardei')));
  }

  table(keys) {
    const columns = [['Chave'], ['Buckets'], ['Acesso'], ['Criada'], ['Ações']];
    return Ui.table('Chaves de acesso', columns, keys.map((key, position) => this.row(key, keys[position + 1] ?? keys[position - 1])));
  }

  row(key, neighbor) {
    const revoke = async () => {
      if (await this.app.dialog.confirm('Revogar chave', `Revogar ${key.accessKey}? A aplicação que a usa para de funcionar na requisição seguinte.`, 'Revogar chave')) {
        this.app.attempt(() => this.app.api.call('DELETE', `/api/keys/${key.accessKey}`), 'Chave revogada.', neighbor ? `key:${neighbor.accessKey}` : 'new-key');
      }
    };
    return Ui.element('tr', { onkeydown: (event) => ['Delete', 'Backspace'].includes(event.key) && revoke() },
      Ui.element('td', { class: 'name' }, Ui.element('span', { class: 'key' }, Ui.icon('key'), key.accessKey)),
      Ui.element('td', { class: 'mono', 'data-label': 'Buckets' }, key.buckets.join(', ')),
      Ui.element('td', {}, Ui.element('span', { class: 'tag plain' }, key.readOnly ? 'Somente leitura' : 'Leitura e escrita')),
      Ui.element('td', { class: 'when', 'data-label': 'Criada' }, Ui.date(key.created)),
      Ui.element('td', { class: 'row-actions' }, Ui.element('div', {},
        Ui.button('Revogar', { icon: 'trash', class: 'quiet danger', 'data-focus': `key:${key.accessKey}`, 'aria-label': `Revogar ${key.accessKey}`, onclick: revoke }))));
  }
}
