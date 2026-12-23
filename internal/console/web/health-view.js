import { Gauge } from './gauge.js';
import { Ui } from './ui.js';

export class HealthView {
  constructor(app) {
    this.app = app;
  }

  async render() {
    const health = await this.app.api.call('GET', '/api/health');
    return [
      Ui.element('div', { class: 'head' },
        Ui.element('div', {},
          Ui.element('h1', { tabindex: '-1' }, 'Saúde'),
          Ui.element('p', { class: 'suave' }, 'Disco, verificação dos dados e envios que ficaram pela metade.')),
        Ui.button('Atualizar', { 'data-focus': 'reload', onclick: () => this.app.refresh('reload') })),
      health.writesSuspended && this.notice('bad', 'Escrita suspensa', 'O índice não confirmou uma gravação. As leituras seguem. Reinicie o blobyard para voltar a escrever.'),
      health.free <= health.reserve && this.notice('warn', 'Sem espaço para envios', 'O espaço livre chegou à reserva. Apagar continua funcionando.'),
      this.disk(health),
      this.scrub(health.lastScrub),
      this.corrupted(health.corrupted),
      this.uploads(health.uploads, health.moreUploads),
    ];
  }

  notice(kind, title, text) {
    return Ui.element('div', { class: `notice ${kind}`, role: 'alert' }, Ui.element('strong', {}, title), Ui.element('p', {}, text));
  }

  figures(pairs) {
    return Ui.element('dl', { class: 'figures' }, pairs.map(([term, value]) => Ui.element('div', {}, Ui.element('dt', {}, term), Ui.element('dd', {}, value))));
  }

  disk(health) {
    return Ui.element('section', { class: 'sheet disk', 'aria-label': 'Disco' },
      Gauge.draw(health, { isDetailed: true }),
      Ui.element('p', { class: 'suave' }, `Cada vaga é 1% do disco: ${Ui.bytes(health.total / 100)}.`),
      this.figures([
        ['Livre no disco', Ui.bytes(health.free)],
        ['Capacidade', Ui.bytes(health.total)],
        ['Reserva que os envios respeitam', Ui.bytes(health.reserve)],
        ['Guardado em objetos e versões', Ui.bytes(health.used)],
      ]));
  }

  section(title, ...content) {
    return Ui.element('section', { class: 'section' }, Ui.element('h2', {}, title), content);
  }

  scrub(last) {
    if (!last) {
      return this.section('Última verificação', Ui.element('p', { class: 'suave' }, 'Nenhuma verificação terminou ainda. Ela relê todos os blocos e confere o SHA-256 de cada um.'));
    }
    return this.section('Última verificação', Ui.element('div', { class: 'sheet padded' }, this.figures([
      ['Terminou em', Ui.date(last.finished)],
      ['Versões conferidas', last.versions],
      ['Com dano', last.corrupt],
      ['Não verificadas', last.unverified],
      ['Órfãos apagados', last.orphans],
      ['Envios abortados', last.uploads],
    ])));
  }

  corrupted(marked) {
    if (!marked.length) {
      return this.section('Objetos com dano', Ui.element('p', {}, Ui.element('span', { class: 'tag ok' }, 'Nenhum'), ' conhecido.'));
    }
    const rows = marked.map((object) => Ui.element('tr', {},
      Ui.element('td', { class: 'name' }, Ui.element('span', {}, Ui.icon('file'), `${object.bucket}/${object.key}`)),
      Ui.element('td', { class: 'mono', 'data-label': 'Versão' }, object.versionId),
      Ui.element('td', { class: 'num', 'data-label': 'Tamanho' }, Ui.bytes(object.size))));
    return this.section('Objetos com dano',
      Ui.element('p', { class: 'suave' }, 'A marca é informativa: a leitura continua sendo tentada e o trecho ruim nunca é entregue. Restaure o segmento do backup; a marca sai sozinha na verificação seguinte.'),
      Ui.element('div', { class: 'sheet' }, Ui.table('Objetos com dano', [['Objeto'], ['Versão'], ['Tamanho', 'num']], rows)));
  }

  uploads(pending, hasMore) {
    if (!pending.length) {
      return this.section('Envios pendentes', Ui.element('p', { class: 'suave' }, 'Nenhum envio em partes pela metade.'));
    }
    const rows = pending.map((upload) => Ui.element('tr', {},
      Ui.element('td', { class: 'name' }, Ui.element('span', {}, Ui.icon('upload'), `${upload.bucket}/${upload.key}`)),
      Ui.element('td', { class: 'num', 'data-label': 'Partes' }, upload.parts),
      Ui.element('td', { class: 'num', 'data-label': 'Tamanho' }, Ui.bytes(upload.bytes)),
      Ui.element('td', { class: 'when', 'data-label': 'Iniciado' }, Ui.date(upload.created)),
      Ui.element('td', { class: 'row-actions' }, Ui.element('div', {},
        Ui.button('Abortar', { icon: 'trash', class: 'quiet danger', 'aria-label': `Abortar o envio de ${upload.key}`, onclick: () => this.abort(upload) })))));
    return this.section('Envios pendentes',
      Ui.element('div', { class: 'sheet' }, Ui.table('Envios pendentes', [['Objeto'], ['Partes', 'num'], ['Tamanho', 'num'], ['Iniciado'], ['Ações']], rows)),
      hasMore && Ui.element('p', { class: 'suave' }, 'Há mais envios do que os mostrados.'));
  }

  async abort(upload) {
    if (await this.app.dialog.confirm('Abortar envio', `Abortar o envio de ${upload.key}? As partes já recebidas são apagadas.`, 'Abortar envio')) {
      this.app.attempt(
        () => this.app.api.call('DELETE', `/api/buckets/${upload.bucket}/uploads`, { query: { key: upload.key, uploadId: upload.id } }),
        'Envio abortado.');
    }
  }
}
