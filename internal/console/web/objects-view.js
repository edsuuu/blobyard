import { Api } from './api.js';
import { Ui } from './ui.js';
import { Yard } from './yard.js';

const versioningLabels = { Enabled: 'Versionamento ligado', Suspended: 'Versionamento suspenso', '': 'Versionamento desligado' };

const deletionTexts = {
  Enabled: 'Um marcador de exclusão é criado. As versões continuam guardadas e dá para restaurar.',
  Suspended: 'Um marcador de exclusão toma o lugar da versão sem id. As versões com id continuam guardadas.',
  '': 'Não há como desfazer: o versionamento está desligado.',
};

const expirations = [[900, '15 minutos'], [3600, '1 hora'], [86400, '24 horas'], [604800, '7 dias']];

export class ObjectsView {
  constructor(app, bucket, parameters) {
    this.app = app;
    this.bucket = bucket;
    this.prefix = parameters.get('prefix') ?? '';
    this.isShowingVersions = parameters.has('versions');
    this.path = `/api/buckets/${encodeURIComponent(bucket)}`;
  }

  async render() {
    const page = await this.load();
    this.versioning = page.versioning;
    this.yard = new Yard();
    const known = this.known;
    this.known = new Set();
    const rows = this.rows(page, known);
    return [
      this.head(),
      page.entries.length ? this.yard.node : null,
      Ui.element('div', { class: 'sheet' },
        rows.length ? this.table(rows) : this.empty(),
        page.next && this.pager(page.next)),
    ];
  }

  load(next) {
    const query = { prefix: this.prefix, versions: this.isShowingVersions && '1', after: next?.key, afterVersion: next?.versionId };
    return this.app.api.call('GET', `${this.path}/objects`, { query });
  }

  link(prefix, isShowingVersions = this.isShowingVersions) {
    return Api.url(`#/b/${encodeURIComponent(this.bucket)}`, { prefix, versions: isShowingVersions && '1' });
  }

  head() {
    const parts = this.prefix.split('/').slice(0, -1);
    const crumbs = [['Buckets', '#/'], [this.bucket, this.link('')], ...parts.map((part, position) => [part || '(vazio)', this.link(`${parts.slice(0, position + 1).join('/')}/`)])];
    const trail = crumbs.map(([label, href], position) => Ui.element('li', {}, position === crumbs.length - 1 ? label : Ui.element('a', { href }, label)));
    const isEnabled = this.versioning === 'Enabled';
    return Ui.element('div', { class: 'head' },
      Ui.element('div', {},
        Ui.element('h1', { tabindex: '-1' }, Ui.element('ol', { class: 'crumbs' }, trail)),
        Ui.element('p', { class: 'suave' }, versioningLabels[this.versioning])),
      Ui.element('div', { class: 'actions' },
        Ui.element('label', { class: 'check' },
          Ui.element('input', {
            type: 'checkbox',
            checked: this.isShowingVersions,
            'data-focus': 'show-versions',
            onchange: (event) => this.showVersions(event.target.checked),
            onkeydown: (event) => event.key === 'Enter' && this.showVersions(!this.isShowingVersions),
          }),
          'Mostrar versões'),
        Ui.button(isEnabled ? 'Suspender versões' : 'Ligar versões', {
          'data-focus': 'versioning',
          onclick: () => this.app.attempt(
            () => this.app.api.call('PUT', `${this.path}/versioning`, { body: { enabled: !isEnabled } }),
            isEnabled ? 'Versionamento suspenso.' : 'Versionamento ligado.',
            'versioning'),
        }),
        Ui.button('Enviar arquivos', { icon: 'upload', class: 'primary', 'data-focus': 'upload', onclick: () => this.upload() })));
  }

  async showVersions(isShowing) {
    history.replaceState(null, '', this.link(this.prefix, isShowing));
    this.isShowingVersions = isShowing;
    this.known = undefined;
    await this.app.refresh('show-versions');
  }

  empty() {
    const target = `s3://${this.bucket}/${this.prefix}`;
    const command = `aws s3 cp arquivo.txt '${target}' \\\n  --endpoint-url ${this.app.session.endpoint}`;
    return Ui.empty(this.prefix ? 'Nada nesta pasta' : 'Bucket vazio', 'Use "Enviar arquivos", ou pelo terminal:', command);
  }

  table(rows) {
    const columns = [['Nome'], this.isShowingVersions && ['Versão'], ['Tamanho', 'num'], ['Modificado'], ['Ações']];
    return Ui.table(`Objetos de ${this.bucket}/${this.prefix}`, columns.filter(Boolean), rows);
  }

  pager(next) {
    const button = Ui.button('Carregar mais', {
      onclick: async () => {
        button.disabled = true;
        let page;
        try {
          page = await this.load(next);
        } catch (error) {
          this.app.toast(error.message);
          button.disabled = false;
          return;
        }
        const rows = this.rows(page);
        const holder = button.closest('.sheet');
        holder.querySelector('tbody').append(...rows);
        rows[0]?.querySelector('a, button')?.focus();
        const more = button.parentElement;
        if (page.next) {
          more.replaceWith(this.pager(page.next));
          return;
        }
        more.remove();
      },
    });
    return Ui.element('div', { class: 'more' }, button);
  }

  // known são os objetos da leitura anterior da mesma pasta: o que não estava lá chega ao pátio à vista.
  rows(page, known) {
    const rows = page.entries.map((entry) => {
      const id = `${entry.key}\n${entry.versionId}\n${entry.modified}`;
      const row = this.row(entry);
      this.yard.add(entry, row, this.nameOf(entry), known && !known.has(id));
      this.known.add(id);
      return row;
    });
    return [...page.prefixes.map((prefix) => this.folder(prefix)), ...rows];
  }

  folder(prefix) {
    const name = prefix.slice(this.prefix.length);
    return Ui.element('tr', {},
      Ui.element('td', { class: 'name' }, Ui.element('span', {}, Ui.icon('folder'), Ui.element('a', { href: this.link(prefix), 'data-focus': `folder:${prefix}` }, name))),
      this.isShowingVersions && Ui.element('td'),
      Ui.element('td', { class: 'num' }),
      Ui.element('td', { class: 'when' }),
      Ui.element('td'));
  }

  nameOf(entry) {
    return entry.key.slice(this.prefix.length) || '(objeto com o nome da pasta)';
  }

  row(entry) {
    const name = this.nameOf(entry);
    const version = this.isShowingVersions ? entry.versionId : '';
    const spoken = version ? `${name}, versão ${version}` : name;
    const focus = `object:${entry.key}:${version}`;
    const remove = () => this.remove(entry, version);
    const download = () => Ui.element('a', {
      class: 'button quiet',
      download: true,
      href: Api.url(`${this.path}/download`, { key: entry.key, versionId: version }),
      'aria-label': `Baixar ${spoken}`,
    }, Ui.icon('download'), 'Baixar');
    const actions = entry.marker ? [
      Ui.button(entry.isLatest ? 'Desfazer exclusão' : 'Apagar marcador', {
        icon: entry.isLatest ? 'restore' : 'trash',
        class: 'quiet',
        'data-focus': focus,
        'aria-label': `${entry.isLatest ? 'Desfazer exclusão' : 'Apagar marcador'} de ${spoken}`,
        onclick: remove,
      }),
    ] : [
      download(),
      !entry.isLatest && Ui.button('Restaurar', { icon: 'restore', class: 'quiet', 'data-focus': `restore:${entry.key}:${version}`, 'aria-label': `Restaurar ${spoken}`, onclick: () => this.restore(entry) }),
      entry.isLatest && !this.isShowingVersions && Ui.button('Link', { icon: 'link', class: 'quiet', 'aria-label': `Link assinado de ${spoken}`, onclick: () => this.share(entry.key, version) }),
      Ui.button('Apagar', { icon: 'trash', class: 'quiet danger', 'data-focus': `delete:${entry.key}:${version}`, 'aria-label': `Apagar ${spoken}`, onclick: remove }),
    ];
    return Ui.element('tr', { onkeydown: (event) => ['Delete', 'Backspace'].includes(event.key) && remove() },
      Ui.element('td', { class: 'name' }, Ui.element('span', {},
        Ui.icon('file'),
        entry.marker
          ? Ui.element('span', { class: 'label' }, name)
          : Ui.button(name, { class: 'link label', 'data-focus': focus, onclick: () => this.details(entry.key, version) }),
        entry.corrupt && Ui.element('span', { class: 'tag bad' }, 'Com dano'))),
      this.isShowingVersions && Ui.element('td', { class: 'mono', 'data-label': 'Versão' },
        entry.versionId, ' ',
        entry.marker && Ui.element('span', { class: 'tag warn' }, 'Marcador de exclusão'), ' ',
        entry.isLatest && Ui.element('span', { class: 'tag ok' }, 'Atual')),
      Ui.element('td', { class: 'num', 'data-label': 'Tamanho' }, entry.marker ? '—' : Ui.bytes(entry.size)),
      Ui.element('td', { class: 'when', 'data-label': 'Modificado' }, Ui.date(entry.modified)),
      Ui.element('td', { class: 'row-actions' }, Ui.element('div', {}, actions)));
  }

  async remove(entry, version) {
    const isUndo = entry.marker && entry.isLatest;
    if (!isUndo) {
      const title = version ? 'Apagar versão' : 'Apagar objeto';
      const text = version
        ? `Apagar de vez a versão ${version} de ${entry.key}? Não há como desfazer.`
        : `Apagar ${entry.key}? ${deletionTexts[this.versioning]}`;
      if (!await this.app.dialog.confirm(title, text, title)) {
        return;
      }
    }
    this.app.attempt(
      () => this.app.api.call('DELETE', `${this.path}/object`, { query: { key: entry.key, versionId: version } }),
      isUndo ? 'Objeto de volta.' : 'Apagado.');
  }

  async restore(entry) {
    // Com versões suspensas, a gravação entra na versão sem id (null) e apaga o que estava nela.
    if (this.versioning === 'Suspended' && entry.versionId !== 'null') {
      const text = `Restaurar a versão ${entry.versionId} de ${entry.key}? A versão sem id (null), se houver, será substituída de vez. Não há como desfazer.`;
      if (!await this.app.dialog.confirm('Restaurar versão', text, 'Restaurar e substituir')) {
        return;
      }
    }
    this.app.attempt(
      () => this.app.api.call('POST', `${this.path}/restore`, { query: { key: entry.key, versionId: entry.versionId } }),
      'Versão restaurada como a atual.',
      'show-versions');
  }

  async details(key, version) {
    let object;
    try {
      object = await this.app.api.call('GET', `${this.path}/object`, { query: { key, versionId: version } });
    } catch (error) {
      this.app.toast(error.message);
      return;
    }
    const facts = [
      ['Objeto', `${this.bucket}/${key}`],
      ['Tamanho', `${Ui.bytes(object.size)} (${object.size} bytes)`],
      ['Modificado', Ui.date(object.modified)],
      ['Versão', object.versionId],
      ['ETag', object.etag],
      ...Object.entries(object.checksums ?? {}).map(([algorithm, value]) => [algorithm, value]),
      ['Blocos', `${object.blocks} de até 1 MiB, cada um com SHA-256`],
      ...Object.entries(object.headers ?? {}),
      ...Object.entries(object.metadata ?? {}).map(([name, value]) => [`x-amz-meta-${name}`, value]),
    ];
    const dialog = this.app.dialog;
    dialog.open('Detalhe do objeto',
      object.corrupt && Ui.element('div', { class: 'notice bad' }, Ui.element('p', {}, 'Há um bloco com dano. A leitura daquele trecho falha até o segmento voltar do backup.')),
      Ui.element('dl', { class: 'facts' }, facts.map(([term, value]) => [Ui.element('dt', {}, term), Ui.element('dd', {}, value)])),
      dialog.actions(
        dialog.closer(),
        Ui.element('a', { class: 'button', download: true, href: Api.url(`${this.path}/download`, { key, versionId: version }) }, Ui.icon('download'), 'Baixar'),
        Ui.button('Gerar link assinado', { icon: 'link', class: 'primary', autofocus: true, onclick: () => this.share(key, version) })));
  }

  share(key, version) {
    const dialog = this.app.dialog;
    const endpoint = Ui.element('input', { type: 'url', required: true, value: this.app.session.endpoint });
    const expires = Ui.element('select', {}, expirations.map(([seconds, label]) => Ui.element('option', { value: seconds, selected: seconds === 3600 }, label)));
    const result = Ui.element('div', { 'aria-live': 'polite' });
    const submit = Ui.element('button', { class: 'primary', type: 'submit', autofocus: true }, 'Gerar link');
    const form = Ui.element('form', {
      class: 'dialog-form',
      onsubmit: async (event) => {
        event.preventDefault();
        submit.disabled = true;
        try {
          const body = { key, versionId: version, endpoint: endpoint.value, expires: Number(expires.value) };
          const { url } = await this.app.api.call('POST', `${this.path}/link`, { body });
          result.replaceChildren(Ui.copyField('Link assinado', url));
          result.querySelector('button').focus();
        } catch (error) {
          result.replaceChildren(Ui.element('p', { class: 'error', role: 'alert' }, error.message));
        }
        submit.disabled = false;
      },
    },
    Ui.element('div', { class: 'dialog-fields' },
      Ui.field('Endereço da API S3', endpoint, 'O endereço que quem recebe o link alcança.'),
      Ui.field('Vale por', expires)),
    result,
    dialog.actions(dialog.closer(), submit));
    dialog.open('Link assinado',
      Ui.element('p', {}, 'Quem tiver o link baixa ', Ui.element('code', {}, key), ' sem chave, até a validade acabar.'),
      form);
    submit.focus();
  }

  upload() {
    const dialog = this.app.dialog;
    const folder = Ui.element('input', { value: this.prefix, autocomplete: 'off', spellcheck: 'false' });
    const files = Ui.element('input', { type: 'file', multiple: true, required: true });
    const progress = Ui.element('progress', { max: 1, value: 0, 'aria-label': 'Progresso do envio', hidden: true });
    const status = Ui.element('p', { role: 'status' });
    const submit = Ui.element('button', { class: 'primary', type: 'submit' }, 'Enviar');
    const cancel = new AbortController();
    const form = Ui.element('form', {
      class: 'dialog-form',
      onsubmit: async (event) => {
        event.preventDefault();
        submit.disabled = true;
        const sent = await this.send(folder.value, [...files.files], { progress, status, signal: cancel.signal });
        submit.disabled = false;
        if (sent) {
          dialog.close();
          this.app.toast(`${Ui.count(files.files.length, 'arquivo enviado', 'arquivos enviados')}.`);
          this.app.refresh('upload');
        }
      },
    },
    Ui.element('div', { class: 'dialog-fields' },
      Ui.field('Pasta de destino', folder, 'Vazio é a raiz do bucket. Exemplo de pasta: fotos/2026/'),
      Ui.field('Arquivos', files, 'Até 5 GiB cada. O mesmo nome substitui o objeto.')),
    progress,
    status,
    dialog.actions(dialog.closer('Cancelar'), submit));
    dialog.open('Enviar arquivos', form);
    dialog.node.addEventListener('close', () => cancel.abort(), { once: true });
    files.focus();
  }

  async send(folder, files, { progress, status, signal }) {
    // A chave é literal: "/fotos/" e "fotos/" são pastas diferentes.
    const prefix = folder && !folder.endsWith('/') ? `${folder}/` : folder;
    progress.hidden = false;
    status.className = '';
    for (const [position, file] of files.entries()) {
      status.textContent = `Enviando ${position + 1} de ${files.length}: ${file.name}`;
      try {
        await this.app.api.upload(`${this.path}/object`, { key: prefix + file.name }, file, {
          signal,
          onProgress: (loaded) => (progress.value = loaded / (file.size || 1)),
        });
      } catch (error) {
        status.className = 'error';
        status.textContent = `${file.name}: ${error.message}`;
        return false;
      }
    }
    return true;
  }
}
