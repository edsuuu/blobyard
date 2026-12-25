import { Ui } from './ui.js';
import { Yard } from './yard.js';

const versioningTags = {
  Enabled: ['ok', 'Ligado'],
  Suspended: ['warn', 'Suspenso'],
  '': ['plain', 'Desligado'],
};

export class BucketsView {
  path = [];
  yard = new Yard();

  constructor(app) {
    this.app = app;
  }

  async render() {
    const buckets = await this.app.api.call('GET', '/api/buckets');
    const size = buckets.reduce((total, bucket) => total + bucket.bytes, 0);
    this.yard = new Yard();
    return [
      this.creator(`${Ui.count(buckets.length, 'bucket', 'buckets')}, ${Ui.bytes(size)} em objetos.`),
      Ui.element('div', { class: 'sheet' }, buckets.length ? this.table(buckets) : this.empty()),
    ];
  }

  creator(summary) {
    const name = Ui.element('input', { name: 'name', required: true, minlength: 3, maxlength: 63, autocomplete: 'off', spellcheck: 'false', autocapitalize: 'off', 'data-focus': 'new-bucket' });
    return Ui.element('form', {
      class: 'tools',
      onsubmit: (event) => {
        event.preventDefault();
        const wanted = name.value;
        this.app.attempt(() => this.app.api.call('POST', '/api/buckets', { body: { name: wanted } }), `Bucket ${wanted} criado.`, `bucket:${wanted}`);
      },
    },
    Ui.field('Nome do novo bucket', name),
    Ui.element('button', { class: 'primary', type: 'submit' }, 'Criar bucket'),
    Ui.element('p', { class: 'soft push' }, summary));
  }

  empty() {
    return Ui.empty('Nenhum bucket ainda', 'Crie o primeiro no campo acima, ou pelo terminal:', `aws s3 mb s3://meu-bucket \\\n  --endpoint-url ${this.app.session.endpoint}`);
  }

  table(buckets) {
    const columns = [['Nome'], ['Versionamento'], ['Versões', 'num'], ['Tamanho', 'num'], ['Criado'], ['Ações']];
    return Ui.table('Buckets', columns, buckets.map((bucket, position) => this.row(bucket, buckets[position + 1] ?? buckets[position - 1])));
  }

  row(bucket, neighbor) {
    const path = `/api/buckets/${bucket.name}`;
    const isEnabled = bucket.versioning === 'Enabled';
    const [kind, label] = versioningTags[bucket.versioning];
    const remove = async () => {
      if (await this.app.dialog.confirm('Apagar bucket', `Apagar o bucket ${bucket.name}? Só um bucket vazio pode ser apagado.`, 'Apagar bucket')) {
        this.app.attempt(() => this.app.api.call('DELETE', path), `Bucket ${bucket.name} apagado.`, neighbor && `bucket:${neighbor.name}`);
      }
    };
    const row = Ui.element('tr', { onkeydown: (event) => ['Delete', 'Backspace'].includes(event.key) && remove() },
      Ui.element('td', { class: 'name' }, Ui.element('span', {}, Ui.icon('bucket'), Ui.element('a', { href: `#/b/${bucket.name}`, 'data-focus': `bucket:${bucket.name}` }, bucket.name))),
      Ui.element('td', { 'data-label': 'Versionamento' }, Ui.element('span', { class: `tag ${kind}` }, label)),
      Ui.element('td', { class: 'num', 'data-label': 'Versões', title: 'Versões e marcadores de exclusão' }, bucket.versions),
      Ui.element('td', { class: 'num', 'data-label': 'Tamanho' }, Ui.bytes(bucket.bytes)),
      Ui.element('td', { class: 'when', 'data-label': 'Criado' }, Ui.date(bucket.created)),
      Ui.element('td', { class: 'row-actions' }, Ui.element('div', {},
        Ui.button(isEnabled ? 'Suspender versões' : 'Ligar versões', {
          class: 'quiet',
          'data-focus': `versioning:${bucket.name}`,
          'aria-label': `${isEnabled ? 'Suspender versões' : 'Ligar versões'} de ${bucket.name}`,
          onclick: () => this.app.attempt(
            () => this.app.api.call('PUT', `${path}/versioning`, { body: { enabled: !isEnabled } }),
            isEnabled ? 'Versionamento suspenso.' : 'Versionamento ligado.',
            `versioning:${bucket.name}`),
        }),
        Ui.button('Apagar', { icon: 'trash', class: 'quiet danger', 'aria-label': `Apagar ${bucket.name}`, onclick: remove }))));
    this.yard.add(row, `${bucket.name}, ${Ui.bytes(bucket.bytes)}`, bucket.bytes);
    return row;
  }
}
