// Grava o que a página mostra com um blobyard de verdade e dados fictícios: os contêineres da primeira dobra
// (yard, escritos em site/index.html), os prints do console (prints) e o vídeo (film).
// Uso: node qa/record.mjs [yard] [prints] [film]; sem nada, os três. Precisa do Chrome e, para o vídeo, do ffmpeg.
// BLOBYARD_BIN reaproveita um binário pronto.
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { Ui } from '../internal/console/web/ui.js';
import { Yard } from '../internal/console/web/yard.js';
import { Browser, sleep, temporaryFolder } from './cdp.mjs';
import { accessKey, apiSession, secretKey, signed, startMultipart, startServer, stopServer } from './server.mjs';

const root = fileURLToPath(new URL('..', import.meta.url));
const media = join(root, 'site/media');
const wanted = process.argv.length > 2 ? process.argv.slice(2) : ['yard', 'prints', 'film'];
const themes = ['light', 'dark'];

const work = temporaryFolder();
const data = join(work, 'data');
const frames = join(work, 'frames');
let server;
let browser;
const problems = [];

async function waitFor(expression, what = expression) {
  for (let attempt = 0; attempt < 200; attempt++) {
    if (await browser.evaluate(expression)) {
      return;
    }
    await sleep(50);
  }
  throw new Error(`não aconteceu: ${what}`);
}

const sees = (text) => waitFor(`document.body.innerText.includes(${JSON.stringify(text)})`, `aparecer "${text}"`);

async function press(key, code, windowsVirtualKeyCode, text) {
  const event = { key, code, windowsVirtualKeyCode };
  await browser.send('Input.dispatchKeyEvent', { type: 'keyDown', text, ...event });
  await browser.send('Input.dispatchKeyEvent', { type: 'keyUp', ...event });
}

// Os prints estreitos aparecem na página perto do tamanho real: com o dobro de pontos ficam nítidos.
const resize = (width, height) => browser.send('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: width < 1440 ? 2 : 1, mobile: false });
const paint = (theme) => browser.send('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-color-scheme', value: theme }] });

async function signIn() {
  await resize(1440, 900);
  await paint('light');
  await browser.send('Page.navigate', { url: server.console });
  await waitFor(`document.activeElement?.name === 'accessKey'`, 'a tela de entrada');
  await browser.send('Input.insertText', { text: accessKey });
  await browser.evaluate(`document.querySelector('[name=secretKey]').focus()`);
  await browser.send('Input.insertText', { text: secretKey });
  await press('Enter', 'Enter', 13, '\r');
  await waitFor(`Boolean(document.querySelector('#title')) && !document.querySelector('.loading')`, 'entrar no console');
}

async function open(hash, expected) {
  await browser.evaluate(`location.hash = ${JSON.stringify(hash)}`);
  await waitFor(`Boolean(document.querySelector('#title')) && !document.querySelector('.loading')`, `abrir ${hash}`);
  await sees(expected);
}

// point põe o ponteiro na linha do objeto, para o print mostrar o contêiner dela aceso no pátio.
async function point(name) {
  const box = await browser.evaluate(`(() => {
    const row = [...document.querySelectorAll('tbody tr')].find((node) => node.querySelector('td.name').innerText.trim() === ${JSON.stringify(name ?? '')});
    const { left, top, height } = row?.getBoundingClientRect() ?? { left: 0, top: 0, height: 0 };
    return { x: left + 4, y: top + height / 2 };
  })()`);
  await browser.send('Input.dispatchMouseEvent', { type: 'mouseMoved', ...box });
}

// Sem aviso passageiro nem contorno de foco: o print mostra a tela em repouso.
async function rest(pointed) {
  await waitFor(`!document.querySelector('.toast')`, 'o aviso sumir');
  await browser.evaluate(`document.activeElement.blur(); scrollTo(0, 0)`);
  await point(pointed);
  await sleep(300);
}

async function shoot(filename, options) {
  const format = filename.endsWith('.png') ? 'png' : 'webp';
  const { data: image } = await browser.send('Page.captureScreenshot', { format, ...(format === 'webp' && { quality: 80 }), ...options });
  writeFileSync(join(media, filename), image, 'base64');
}

async function prints(name, pointed) {
  for (const theme of themes) {
    await paint(theme);
    for (const [width, height] of [[1440, 900], [768, 900], [375, 812]]) {
      await resize(width, height);
      await rest(pointed);
      await shoot(width === 1440 ? `${name}-${theme}.png` : `${name}-${width}-${theme}.webp`);
    }
  }
}

// A gaveta fecha ao trocar de tela, não de largura: abre uma vez e fotografa em todas.
async function drawerPrints(name) {
  await browser.evaluate(`[...document.querySelectorAll('td.name button')].find((node) => node.textContent === ${JSON.stringify(name)}).click()`);
  await waitFor(`document.querySelector('#drawer').open`, 'a gaveta abrir');
  for (const theme of themes) {
    await paint(theme);
    for (const [width, height, file] of [[1440, 900, `drawer-${theme}.png`], [375, 812, `drawer-375-${theme}.webp`]]) {
      await resize(width, height);
      await sleep(400);
      await shoot(file);
    }
  }
  await browser.evaluate(`document.querySelector('#drawer').close()`);
}

// A saúde não cabe na altura do tablet: o print vai do começo ao último envio pendente.
async function healthPrints() {
  let height;
  for (const theme of themes) {
    await paint(theme);
    await resize(768, 812);
    height = await browser.evaluate(`Math.ceil(document.querySelector('#content').getBoundingClientRect().bottom + scrollY)`);
    for (const size of [[768, height], [375, 812]]) {
      await resize(...size);
      await rest();
      await shoot(`health-${size[0]}-${theme}.webp`);
    }
  }
  return height;
}

const megabyte = 1_000_000;
// O bucket de exemplo. Os tamanhos variam de propósito: é o comprimento do contêiner que os mostra.
const backups = {
  'acervo-2026-10.tar.zst': 88, 'acervo-2026-11.tar.zst': 71, 'acervo-2026-12-06.tar.zst': 10.56, 'acervo-2026-12-13.tar.zst': 12.38,
  'acervo-2026-12-20.tar.zst': 71, 'agenda.ics': 0.031, 'banco-2026-12-08.sql.gz': 0.94, 'banco-2026-12-09.sql.gz': 1.7, 'banco-2026-12-10.sql.gz': 0.82,
  'banco-2026-12-11.sql.gz': 2.1, 'banco-2026-12-12.sql.gz': 2.4, 'banco-2026-12-13.sql.gz': 11.2, 'banco-2026-12-14.sql.gz': 0.99, 'catalogo.pdf': 5.4,
  'configuracao.tar': 0.082, 'contratos-2026.zip': 22, 'discos-virtuais.qcow2.zst': 94, 'envios-2026-10.tar': 18, 'envios-2026-11.tar': 7.1, 'envios-2026-12.tar': 31,
  'faturas-2026.zip': 3.2, 'git-espelho.bundle': 45, 'imagens-produtos.tar': 76, 'logs-2026-12-01.gz': 0.41, 'logs-2026-12-02.gz': 0.38,
  'logs-2026-12-03.gz': 1.9, 'logs-2026-12-04.gz': 0.44, 'manuais.zip': 9.3, 'notas.md': 0.006, 'planilhas.zip': 2.2, 'plantas.dwg': 14,
  'relatorio-2025.pdf': 0.9, 'relatorio-2026.pdf': 1.3, 'site-estatico.tar': 6.4,
  'site-imagens.tar': 39, 'suporte-2025.mbox': 17, 'suporte-2026.mbox': 80, 'tabelas.csv.gz': 0.7, 'tarefas.json': 0.05, 'telefonia.wav.zst': 13,
  'treinamento-01.mp4': 68, 'treinamento-02.mp4': 24, 'treinamento-03.mp4': 5.8, 'usuarios.ldif': 0.3, 'vendas-2025.parquet': 4.7, 'vendas-2026.parquet': 9.9,
  'vetores.svgz': 0.2, 'videos-da-loja.tar': 73, 'vigencia.xlsx': 0.1, 'wiki.tar.zst': 11.6, 'xml-das-notas.zip': 1.8,
};
const damaged = 'git-espelho.bundle';
const picked = 'acervo-2026-12-20.tar.zst';
const partSize = 5 * 1024 * 1024;
const pending = { 'copia-do-notebook.dmg': 15, 'ensaio-em-4k.mov': 21, 'imagem-do-servidor.img': 26 };
// Quantas versões cada um ganha e, no fim, o tamanho em MB da atual.
const versioned = {
  'apresentacao.key': [3, 9.1], 'ata-da-assembleia.docx': [4, 0.08], 'banner.psd': [2, 11], 'cardapio.pdf': [3, 1.6], 'contrato-de-locacao.docx': [4, 0.09],
  'curriculo.pdf': [2, 0.2], 'estatuto.pdf': [2, 1.2], 'folder.ai': [3, 8.9], 'inventario.xlsx': [4, 0.3], 'logo.svg': [3, 0.01], 'mapa-do-terreno.pdf': [2, 9.7],
  'orcamento-2027.xlsx': [4, 0.4], 'planta-baixa.dwg': [3, 2.8], 'projeto-eletrico.dwg': [2, 9.2], 'regimento.docx': [3, 0.07], 'roteiro.md': [4, 0.02],
  'tabela-de-precos.xlsx': [4, 0.2], 'termo-de-entrega.pdf': [2, 1.4], 'tutorial.mp4': [2, 12.6], 'vistoria.pdf': [3, 3.1],
};
const uploads = {};

async function seed() {
  const { call, put } = await apiSession(server);
  const versioning = (bucket) => call('PUT', `/api/buckets/${bucket}/versioning`, JSON.stringify({ enabled: true }));
  for (const name of ['artefatos-de-build', 'backups', 'documentos', 'envios-da-loja']) {
    await call('POST', '/api/buckets', JSON.stringify({ name }));
  }
  await versioning('documentos');
  await versioning('envios-da-loja');
  for (const [key, size] of Object.entries(backups)) {
    await put('backups', key, randomBytes(size * megabyte));
  }
  for (const [key, [count, size]] of Object.entries(versioned)) {
    for (let left = count - 1; left >= 0; left--) {
      await put('documentos', key, randomBytes(Math.round(size * megabyte * (left ? 0.1 : 1))));
    }
  }
  for (let number = 1; number <= 40; number++) {
    await put('artefatos-de-build', `pacote-${String(number).padStart(4, '0')}.zip`, randomBytes(300_000));
  }
  for (const [key, count] of Object.entries(pending)) {
    const parts = Array.from({ length: count }, (_, position) => randomBytes(position === count - 1 ? partSize * 0.4 : partSize));
    uploads[key] = await startMultipart(server.api, 'backups', key, parts);
  }
}

// yardMarkup desenha as três quadras com o que o produto responde: objetos, partes e versões.
async function yardMarkup() {
  const { call } = await apiSession(server);
  const get = async (path) => (await call('GET', path)).json();
  const escape = (text) => text.replace(/[&"<]/g, (letter) => `&#${letter.charCodeAt()};`);
  let order = 0;
  const box = (length, name, size, proof, ...kinds) => `<button type="button" class="${['box', ...kinds].filter(Boolean).join(' ')}" tabindex="-1" style="--n:${length};--i:${order++}" aria-label="${escape(name)}, ${size}" data-proof="${escape(proof)}"></button>`;
  const bays = (label, lists) => lists.map((boxes, position) => {
    order = 0;
    const [first, ...others] = boxes;
    const row = [position ? first : first.replace('tabindex="-1"', 'tabindex="0"'), ...others];
    return `      <div class="bay" role="group" aria-label="${label}, ${position ? 'lado de baixo' : 'lado de cima'} da rua">\n${row.map((each) => `        ${each}`).join('\n')}\n      </div>`;
  }).join('\n');
  // halve enche o lado de cima da rua até a fila de número rows e deixa o resto para baixo.
  const halve = (items, slots, rows) => {
    let row = 1;
    let used = 0;
    const split = items.findIndex(({ length }) => {
      if (used + length > slots) {
        row++;
        used = 0;
      }
      used += length;
      return row > rows;
    });
    return [items.slice(0, split), items.slice(split)].map((side) => side.map(({ html }) => html()));
  };

  const { entries } = await get('/api/buckets/backups/objects');
  const objects = await Promise.all(entries.map(async (entry) => {
    const { blocks } = await get(`/api/buckets/backups/object?key=${encodeURIComponent(entry.key)}`);
    const proof = entry.corrupt ? 'Um bloco não confere com o SHA-256: a leitura dele é recusada' : blocks === 1 ? 'Um bloco com SHA-256, conferido em toda leitura' : `${blocks} blocos com SHA-256, conferidos em toda leitura`;
    const length = Yard.length(entry.size);
    return { length, html: () => box(length, entry.key, Ui.bytes(entry.size), proof, entry.corrupt && 'damaged', entry.key === picked && 'picked') };
  }));

  const parts = [];
  for (const [key, id] of Object.entries(uploads)) {
    const listed = await signed(server.api, 'GET', `/backups/${key}`, `uploadId=${encodeURIComponent(id)}`);
    const found = [...listed.matchAll(/<Part>.*?<\/Part>/gs)].map(([part]) => ['PartNumber', 'Size', 'ETag'].map((name) => part.match(new RegExp(`<${name}>([^<]+)<`))[1]));
    assert.equal(found.length, pending[key], `partes de ${key}`);
    for (const [number, size, etag] of found) {
      const isLast = Number(number) === found.length;
      parts.push({ length: 1, html: () => box(1, `${key}, parte ${number} de ${found.length}`, Ui.bytes(Number(size)), `Gravada e à espera das outras; ETag ${etag.replace(/&quot;|"/g, '').slice(0, 12)}`, 'upright', isLast && 'tail') });
    }
  }

  const listed = await get('/api/buckets/documentos/objects?versions=1');
  const stacks = Object.keys(versioned).map((key) => {
    const floors = listed.entries.filter((entry) => entry.key === key);
    const size = Ui.bytes(floors.find((entry) => entry.isLatest).size);
    const length = Math.min(Yard.length(floors[0].size), 3);
    return { length, html: () => box(length, key, size, `${floors.length} versões guardadas: qualquer uma volta a ser a atual`, `floors-${floors.length}`) };
  });

  const chosen = entries.find((entry) => entry.key === picked);
  const { blocks } = await get(`/api/buckets/backups/object?key=${encodeURIComponent(picked)}`);
  return {
    a: bays('Objetos do bucket de exemplo', halve(objects, 12, 6)),
    b: bays('Partes de envios em andamento', halve(parts, 11, 3)),
    c: bays('Objetos com versões', halve(stacks, 6, 4)),
    reading: `    <p class="reading"><strong>${picked}</strong> <span class="size">${Ui.bytes(chosen.size)}</span> <span class="proof">${blocks} blocos com SHA-256, conferidos em toda leitura</span></p>`,
    link: await linkMarkup(call),
  };
}

// O link é gerado, usado e adulterado aqui: a página só diz o que esta gravação viu acontecer.
async function linkMarkup(call) {
  const answer = await call('POST', '/api/buckets/backups/link', JSON.stringify({ key: picked, endpoint: server.api, expires: 3600 }));
  const { url } = await answer.json();
  assert.equal((await fetch(url)).status, 200, 'o link assinado não baixou');
  assert.equal((await fetch(url.replace(picked, damaged))).status, 403, 'o link serviu para outro objeto');
  const [address, query] = url.split('?');
  const field = Object.fromEntries(query.split('&').map((pair) => [pair.split('=')[0], pair]));
  const floors = [
    [address, 'O endereço do seu servidor e o objeto. Trocar o objeto invalida o link.'],
    [`${field['X-Amz-Date']}&${field['X-Amz-Expires']}`, 'Quando foi assinado e por quantos segundos vale. Aqui, uma hora.'],
    [field['X-Amz-Credential'], 'A chave que assinou. O segredo dela não vai no link.'],
    [field['X-Amz-Signature'], 'A assinatura SigV4 de tudo o que está acima.'],
  ];
  return `    <ol class="floors">\n${floors.map(([value, text], position) => `      <li style="--floor:${position}"><code>${value.replaceAll('&', '&amp;')}</code> <span>${text}</span></li>`).join('\n')}\n    </ol>`;
}

async function writeYard() {
  const path = join(root, 'site/index.html');
  let html = readFileSync(path, 'utf8');
  for (const [name, markup] of Object.entries(await yardMarkup())) {
    const spot = new RegExp(`(<!-- yard:${name} -->\\n)[\\s\\S]*?(<!-- /yard:${name} -->)`);
    assert.match(html, spot);
    html = html.replace(spot, (_, open, close) => `${open}${markup}\n${close}`);
  }
  writeFileSync(path, html);
}

// act leva o foco ao controle, espera quem assiste ver onde está e aciona com Enter.
async function act(expression) {
  await waitFor(`Boolean(${expression})`);
  await browser.evaluate(`(${expression}).focus({ focusVisible: true })`);
  await sleep(900);
  await press('Enter', 'Enter', 13, '\r');
}

async function typeSlowly(text) {
  for (const letter of text) {
    await browser.send('Input.insertText', { text: letter });
    await sleep(90);
  }
}

const button = (label) => `[...document.querySelectorAll('button')].find((node) => node.textContent.trim() === ${JSON.stringify(label)} && node.offsetParent)`;

// film grava a tela enquanto steps roda e monta o MP4 com o tempo real de cada quadro.
async function film(target, steps) {
  mkdirSync(frames);
  const shots = [];
  browser.on('Page.screencastFrame', ({ data: image, metadata, sessionId }) => {
    const file = join(frames, `${String(shots.length).padStart(5, '0')}.jpg`);
    writeFileSync(file, image, 'base64');
    shots.push({ file, at: metadata.timestamp });
    browser.send('Page.screencastFrameAck', { sessionId });
  });
  await browser.send('Page.startScreencast', { format: 'jpeg', quality: 92, maxWidth: 1440, maxHeight: 900 });
  await steps();
  await browser.send('Page.stopScreencast');
  const end = Date.now() / 1000;
  assert.ok(shots.length > 10, `o Chrome mandou só ${shots.length} quadros`);

  const list = shots.map(({ file, at }, position) => `file '${file}'\nduration ${Math.max((shots[position + 1]?.at ?? end) - at, 0.01).toFixed(3)}`);
  const playlist = join(frames, 'quadros.txt');
  writeFileSync(playlist, `${list.join('\n')}\nfile '${shots.at(-1).file}'\n`);
  execFileSync('ffmpeg', [
    '-v', 'error', '-y', '-f', 'concat', '-safe', '0', '-i', playlist,
    '-vf', 'fps=30,scale=1440:900:out_range=tv,format=yuv420p', '-c:v', 'libx264', '-preset', 'slow', '-crf', '24',
    '-map_metadata', '-1', '-movflags', '+faststart', target,
  ], { stdio: 'inherit' });
}

// O fluxo do rótulo do vídeo na página: criar um bucket, enviar um arquivo e gerar o link assinado.
async function tour() {
  const report = join(work, 'relatorio-anual.pdf');
  writeFileSync(report, randomBytes(640_000));
  await sleep(1500);
  await browser.evaluate(`document.querySelector('[name=name]').focus({ focusVisible: true })`);
  await sleep(700);
  await typeSlowly('relatorios');
  await sleep(500);
  await press('Enter', 'Enter', 13, '\r');
  await sees('Bucket relatorios criado');
  await sleep(1200);
  await act(`document.querySelector('a[data-focus="bucket:relatorios"]')`);
  await sees('Bucket vazio');
  await sleep(1000);
  await act(button('Enviar arquivos'));
  await waitFor(`document.activeElement?.type === 'file'`, 'o campo de arquivos');
  await sleep(900);
  const { result } = await browser.send('Runtime.evaluate', { expression: 'document.activeElement' });
  await browser.send('DOM.setFileInputFiles', { files: [report], objectId: result.objectId });
  await sleep(1000);
  await act(button('Enviar'));
  await sees('1 arquivo enviado');
  await sleep(1500);
  await act(`document.querySelector('[aria-label="Link assinado de relatorio-anual.pdf"]')`);
  await sees('Vale por');
  await sleep(1200);
  await press('Enter', 'Enter', 13, '\r');
  await waitFor(`Boolean(document.querySelector('#drawer [data-value]'))`, 'o link gerado');
  const link = await browser.evaluate(`document.querySelector('#drawer [data-value]').textContent`);
  const downloaded = Buffer.from(await (await fetch(link)).arrayBuffer());
  assert.ok(downloaded.equals(readFileSync(report)), 'o link assinado não devolveu o arquivo enviado');
  await sleep(3000);
}

// Troca um byte do objeto escolhido, achado como o README ensina, e sobe de novo para a verificação ver.
async function damage(binary) {
  await stopServer(server);
  const segment = readdirSync(join(data, 'seg'), { recursive: true, withFileTypes: true })
    .filter((entry) => entry.isFile())
    .map((entry) => join(entry.parentPath, entry.name))
    .find((path) => readFileSync(path).includes(`"key":"${damaged}"`));
  assert.ok(segment, 'o segmento do objeto não foi achado');
  const content = readFileSync(segment);
  content[content.length >> 1] ^= 1;
  writeFileSync(segment, content);
  server = await startServer(binary, data, ['--scrub-interval', '1s']);
  for (let attempt = 0; attempt < 200 && !server.log.includes('"msg":"verificação concluída"'); attempt++) {
    await sleep(50);
  }
  assert.match(server.log, /"corrompidas":1\b/, server.log);
}

async function run() {
  const binary = process.env.BLOBYARD_BIN ?? join(work, 'blobyard');
  if (!process.env.BLOBYARD_BIN) {
    execFileSync('go', ['build', '-p=2', '-o', binary, './cmd/blobyard'], { cwd: root, stdio: 'inherit', env: { ...process.env, GOMAXPROCS: '2' } });
  }
  server = await startServer(binary, data);
  await seed();
  await damage(binary);
  if (wanted.includes('yard')) {
    await writeYard();
  }
  if (!wanted.includes('prints') && !wanted.includes('film')) {
    return;
  }

  browser = await Browser.launch();
  browser.on('Runtime.exceptionThrown', ({ exceptionDetails }) => problems.push(exceptionDetails.exception?.description ?? exceptionDetails.text));
  for (const domain of ['Page', 'Runtime', 'DOM']) {
    await browser.send(`${domain}.enable`);
  }
  await signIn();
  if (wanted.includes('prints')) {
    await open('#/b/backups', picked);
    await prints('objects', picked);
    await drawerPrints(picked);
    await open('#/health', damaged);
    console.log(`prints em site/media; o da saúde em 768 tem ${await healthPrints()} px de altura`);
  }
  if (wanted.includes('film')) {
    await resize(1440, 900);
    await paint('light');
    await open('#/', 'envios-da-loja');
    await rest();
    await film(join(media, 'demo.mp4'), tour);
  }
  assert.deepEqual(problems, [], 'erros no navegador');
  console.log(`gravado: ${wanted.join(', ')}`);
}

try {
  await run();
} catch (error) {
  console.error(error.message ?? error);
  if (problems.length) {
    console.error('erros no navegador:', problems);
  }
  process.exitCode = 1;
} finally {
  await browser?.close();
  await stopServer(server);
  rmSync(work, { recursive: true, force: true });
}
