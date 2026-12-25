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
  yard = new Yard();

  constructor(app, bucket, parameters) {
    this.app = app;
    this.bucket = bucket;
    this.prefix = parameters.get('prefix') ?? '';
    this.isShowingVersions = parameters.has('versions');
    this.url = `/api/buckets/${encodeURIComponent(bucket)}`;
    const parts = this.prefix.split('/').slice(0, -1);
    this.path = [[bucket, this.link('')], ...parts.map((part, position) => [part || '(vazio)', this.link(`${parts.slice(0, position + 1).join('/')}/`)])];
  }

  async render() {
    const page = await this.load();
    this.versioning = page.versioning;
    this.yard = new Yard();
    const known = this.known;
    this.known = new Set();
    const rows = this.rows(page, known);
    return [
      this.tools(),
      Ui.element('div', { class: 'sheet' },
        rows.length ? this.table(rows) : this.empty(),
        page.next && this.pager(page.next)),
    ];
  }

  load(next) {
    const query = { prefix: this.prefix, versions: this.isShowingVersions && '1', after: next?.key, afterVersion: next?.versionId };
    return this.app.api.call('GET', `${this.url}/objects`, { query });
  }

  link(prefix, isShowingVersions = this.isShowingVersions) {
    return Api.url(`#/b/${encodeURIComponent(this.bucket)}`, { prefix, versions: isShowingVersions && '1' });
  }

  tools() {
    const isEnabled = this.versioning === 'Enabled';
    return Ui.element('div', { class: 'tools' },
      Ui.element('p', { class: 'soft' }, versioningLabels[this.versioning]),
      Ui.element('div', { class: 'actions push' },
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
            () => this.app.api.call('PUT', `${this.url}/versioning`, { body: { enabled: !isEnabled } }),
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
        this.app.follow();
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
      const name = this.nameOf(entry);
      this.yard.add(row, entry.marker ? `${name}, marcador de exclusão` : `${name}, ${Ui.bytes(entry.size)}`, entry.size, [
        entry.marker && 'marker',
        !entry.isLatest && 'old',
        entry.corrupt && 'damaged',
        known && !known.has(id) && 'arriving',
      ]);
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
    const open = (isSharing) => this.details(entry, version, row, isSharing);
    const row = Ui.element('tr', { onkeydown: (event) => ['Delete', 'Backspace'].includes(event.key) && this.remove(entry, version) },
      Ui.element('td', { class: 'name' }, Ui.element('span', {},
        Ui.icon('file'),
        entry.marker
          ? Ui.element('span', { class: 'label' }, name)
          : Ui.button(name, { class: 'link label', 'data-focus': `object:${entry.key}:${version}`, onclick: () => open(false) }),
        entry.corrupt && Ui.element('span', { class: 'tag bad' }, 'Com dano'))),
      this.isShowingVersions && Ui.element('td', { class: 'mono', 'data-label': 'Versão' },
        entry.versionId, ' ',
        entry.marker && Ui.element('span', { class: 'tag warn' }, 'Marcador de exclusão'), ' ',
        entry.isLatest && Ui.element('span', { class: 'tag ok' }, 'Atual')),
      Ui.element('td', { class: 'num', 'data-label': 'Tamanho' }, entry.marker ? '—' : Ui.bytes(entry.size)),
      Ui.element('td', { class: 'when', 'data-label': 'Modificado' }, Ui.date(entry.modified)),
      Ui.element('td', { class: 'row-actions' }, Ui.element('div', {}, this.actions(entry, version, spoken,
        entry.isLatest && !this.isShowingVersions && Ui.button('Link', { icon: 'link', class: 'quiet', 'aria-label': `Link assinado de ${spoken}`, onclick: () => open(true) })))));
    return row;
  }

  actions(entry, version, spoken, extra) {
    const remove = () => this.remove(entry, version);
    if (entry.marker) {
      return [Ui.button(entry.isLatest ? 'Desfazer exclusão' : 'Apagar marcador', {
        icon: entry.isLatest ? 'restore' : 'trash',
        class: 'quiet',
        'data-focus': `object:${entry.key}:${version}`,
        'aria-label': `${entry.isLatest ? 'Desfazer exclusão' : 'Apagar marcador'} de ${spoken}`,
        onclick: remove,
      })];
    }
    return [
      Ui.element('a', { class: 'button quiet', download: true, href: this.source(entry.key, version), 'aria-label': `Baixar ${spoken}` }, Ui.icon('download'), 'Baixar'),
      !entry.isLatest && Ui.button('Restaurar', { icon: 'restore', class: 'quiet', 'data-focus': `restore:${entry.key}:${version}`, 'aria-label': `Restaurar ${spoken}`, onclick: () => this.restore(entry) }),
      extra,
      Ui.button('Apagar', { icon: 'trash', class: 'quiet danger', 'data-focus': `delete:${entry.key}:${version}`, 'aria-label': `Apagar ${spoken}`, onclick: remove }),
    ];
  }

  source(key, version) {
    return Api.url(`${this.url}/download`, { key, versionId: version });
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
      () => this.app.api.call('DELETE', `${this.url}/object`, { query: { key: entry.key, versionId: version } }),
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
      () => this.app.api.call('POST', `${this.url}/restore`, { query: { key: entry.key, versionId: entry.versionId } }),
      'Versão restaurada como a atual.',
      'show-versions');
  }

  // A gaveta: o objeto aberto por cima do pátio, com link assinado, versões e integridade.
  async details(entry, version, row, isSharing) {
    const { key } = entry;
    let object;
    let history;
    try {
      [object, history] = await Promise.all([
        this.app.api.call('GET', `${this.url}/object`, { query: { key, versionId: version } }),
        this.app.api.call('GET', `${this.url}/objects`, { query: { prefix: key, versions: '1' } }),
      ]);
    } catch (error) {
      this.app.toast(error.message);
      return;
    }
    const drawer = this.app.drawer;
    const release = this.yard.pick(row);
    drawer.node.addEventListener('close', release, { once: true });
    drawer.show(
      Ui.element('header', { class: 'lid' },
        Ui.element('h2', { id: 'drawer-title', tabindex: '-1' }, this.nameOf(entry)),
        Ui.button('Fechar', { icon: 'close', onclick: () => drawer.close() })),
      Ui.element('div', { class: 'drawer-body' },
        this.summary(object, key, version),
        this.share(key, version),
        this.history(key, history),
        this.integrity(object)));
    drawer.node.querySelector(isSharing ? '[type=submit]' : 'h2').focus();
  }

  part(title, ...content) {
    return Ui.element('section', {}, title && Ui.element('h3', {}, title), content);
  }

  facts(pairs) {
    return Ui.element('dl', { class: 'facts' }, pairs.map(([term, value]) => [Ui.element('dt', {}, term), Ui.element('dd', {}, value)]));
  }

  summary(object, key, version) {
    return this.part(null,
      object.corrupt && Ui.element('div', { class: 'notice bad' }, Ui.element('p', {}, 'Há um bloco com dano. A leitura daquele trecho falha até o segmento voltar do backup.')),
      this.facts([
        ['Objeto', `${this.bucket}/${key}`],
        ['Tamanho', `${Ui.bytes(object.size)} (${object.size} bytes)`],
        ['Modificado', Ui.date(object.modified)],
        ...Object.entries(object.headers ?? {}),
        ...Object.entries(object.metadata ?? {}).map(([name, value]) => [`x-amz-meta-${name}`, value]),
      ]),
      Ui.element('div', {}, Ui.element('a', { class: 'button', download: true, href: this.source(key, version) }, Ui.icon('download'), 'Baixar')));
  }

  share(key, version) {
    const endpoint = Ui.element('input', { type: 'url', required: true, value: this.app.session.endpoint });
    const expires = Ui.element('select', {}, expirations.map(([seconds, label]) => Ui.element('option', { value: seconds, selected: seconds === 3600 }, label)));
    const result = Ui.element('div', { 'aria-live': 'polite' });
    const submit = Ui.element('button', { class: 'primary', type: 'submit' }, 'Gerar link');
    const form = Ui.element('form', {
      class: 'dialog-form',
      onsubmit: async (event) => {
        event.preventDefault();
        submit.disabled = true;
        try {
          const body = { key, versionId: version, endpoint: endpoint.value, expires: Number(expires.value) };
          const { url } = await this.app.api.call('POST', `${this.url}/link`, { body });
          result.replaceChildren(Ui.copyField('Link assinado', url));
          result.querySelector('button').focus();
        } catch (error) {
          result.replaceChildren(Ui.element('p', { class: 'error', role: 'alert' }, error.message));
        }
        submit.disabled = false;
      },
    },
    Ui.field('Endereço da API S3', endpoint, 'O endereço que quem recebe o link alcança.'),
    Ui.field('Vale por', expires),
    Ui.element('div', {}, submit),
    result);
    return this.part('Link assinado', Ui.element('p', { class: 'soft' }, 'Quem tiver o link baixa este objeto sem chave, até a validade acabar.'), form);
  }

  history(key, { entries, next }) {
    const versions = entries.filter((entry) => entry.key === key);
    if (!this.versioning && versions.length < 2) {
      return this.part('Versões', Ui.element('p', { class: 'soft' }, 'Só esta. Com o versionamento desligado, um envio com o mesmo nome substitui o objeto.'));
    }
    return this.part('Versões',
      Ui.element('ul', { class: 'stack' }, versions.map((entry) => Ui.element('li', {},
        Ui.element('span', { class: 'mono' }, entry.versionId),
        Ui.element('span', { class: 'soft' }, Ui.date(entry.modified)),
        !entry.marker && Ui.element('span', { class: 'soft' }, Ui.bytes(entry.size)),
        entry.marker && Ui.element('span', { class: 'tag warn' }, 'Marcador de exclusão'),
        entry.isLatest && Ui.element('span', { class: 'tag ok' }, 'Atual'),
        Ui.element('div', {}, this.actions(entry, entry.versionId, `versão ${entry.versionId}`))))),
      next?.key === key && Ui.element('p', { class: 'soft' }, 'Há mais versões do que as mostradas: use "Mostrar versões" na lista.'));
  }

  integrity(object) {
    return this.part('Integridade',
      Ui.element('p', {}, `${Ui.count(object.blocks, 'bloco', 'blocos')} de até 1 MiB, cada um com SHA-256, conferido em toda leitura.`),
      Ui.element('div', { class: 'blocks', 'aria-hidden': 'true' }, Array.from({ length: Math.min(object.blocks, 120) }, () => Ui.element('i'))),
      this.facts([['Versão', object.versionId], ['ETag', object.etag], ...Object.entries(object.checksums ?? {})]));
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
        await this.app.api.upload(`${this.url}/object`, { key: prefix + file.name }, file, {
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
