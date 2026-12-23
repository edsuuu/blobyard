// Faz o fluxo do critério 26 no console só com teclado, confere segurança, foco, largura e
// movimento reduzido. CAPTURE=1 também grava os prints em docs/evidencias/design.
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { existsSync, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { Browser, sleep, temporaryFolder } from './cdp.mjs';
import { accessKey, apiSession, secretKey, startMultipart, startServer, stopServer } from './servidor.mjs';

const root = fileURLToPath(new URL('..', import.meta.url));
const evidence = join(root, 'docs/evidencias/design');
const hostile = '<img src=x onerror=alert(1)>.txt';

const work = temporaryFolder();
const data = join(work, 'data');
const downloads = join(work, 'downloads');
let server;
let browser;
let problems = [];

async function waitFor(expression, what = expression) {
  for (let attempt = 0; attempt < 100; attempt++) {
    if (await browser.evaluate(expression)) {
      return;
    }
    await sleep(50);
  }
  const screen = await browser.evaluate('document.body.innerText.slice(0, 1500)');
  throw new Error(`não aconteceu: ${what}\n--- tela ---\n${screen}`);
}

const sees = (text) => waitFor(`document.body.innerText.includes(${JSON.stringify(text)})`, `aparecer "${text}"`);
const gone = (text) => waitFor(`!document.querySelector('#content').innerText.includes(${JSON.stringify(text)})`, `sumir "${text}"`);
const dialogClosed = () => waitFor(`!document.querySelector('#dialog').open`, 'o diálogo fechar');

const keys = {
  Tab: { code: 'Tab', windowsVirtualKeyCode: 9 },
  Enter: { code: 'Enter', windowsVirtualKeyCode: 13, text: '\r' },
  Escape: { code: 'Escape', windowsVirtualKeyCode: 27 },
  Delete: { code: 'Delete', windowsVirtualKeyCode: 46 },
  ' ': { code: 'Space', windowsVirtualKeyCode: 32, text: ' ' },
};

async function press(key, { isShift = false } = {}) {
  const event = { key, ...keys[key], modifiers: isShift ? 8 : 0 };
  await browser.send('Input.dispatchKeyEvent', { type: 'keyDown', ...event });
  await browser.send('Input.dispatchKeyEvent', { type: 'keyUp', ...event });
}

const type = (text) => browser.send('Input.insertText', { text });

const focused = () => browser.evaluate(`(() => {
  const node = document.activeElement;
  const name = node.getAttribute('aria-label') || node.labels?.[0]?.textContent || node.textContent.trim() || node.value || '';
  const style = getComputedStyle(node);
  return { name, tag: node.tagName, isVisible: style.outlineStyle !== 'none' && parseFloat(style.outlineWidth) >= 2 };
})()`);

// tabTo anda com Tab até o controle com esse nome: prova que dá para chegar e que o foco aparece.
async function tabTo(wanted, { isShift = false } = {}) {
  const matches = (name) => (wanted instanceof RegExp ? wanted.test(name) : name.startsWith(wanted));
  const seen = [];
  for (let step = 0; step < 1200; step++) {
    await press('Tab', { isShift });
    const current = await focused();
    if (matches(current.name)) {
      assert.ok(current.isVisible, `foco invisível em "${current.name}"`);
      return current;
    }
    seen.push(current.name);
  }
  throw new Error(`Tab não chegou em ${wanted}; passou por: ${[...new Set(seen)].join(' | ')}`);
}

async function activate(wanted, key = 'Enter') {
  await tabTo(wanted);
  await press(key);
}

async function pickFiles(paths) {
  const opened = new Promise((resolve) => browser.on('Page.fileChooserOpened', resolve));
  await tabTo('Arquivos', { isShift: false });
  await press('Enter');
  const { backendNodeId } = await opened;
  await browser.send('DOM.setFileInputFiles', { files: paths, backendNodeId });
}

async function upload(folder, paths) {
  await activate('Enviar arquivos');
  await waitFor(`document.activeElement.type === 'file'`, 'o foco no campo de arquivos');
  await tabTo('Pasta de destino', { isShift: true });
  await browser.evaluate('document.activeElement.select()');
  await type(folder);
  await pickFiles(paths);
  await activate('Enviar');
  await dialogClosed();
  await sees(paths.length === 1 ? '1 arquivo enviado' : `${paths.length} arquivos enviados`);
}

async function downloadedText(control, filename) {
  const target = join(downloads, filename);
  rmSync(target, { force: true });
  await activate(control);
  for (let attempt = 0; attempt < 100 && !existsSync(target); attempt++) {
    await sleep(50);
  }
  assert.ok(existsSync(target), `o download de ${filename} não chegou: ${readdirSync(downloads)}`);
  return readFileSync(target, 'utf8');
}

function write(name, content) {
  const path = join(work, name);
  writeFileSync(path, content);
  return path;
}

// seed enche o console por fora da tela, para os prints e o teste de largura com muitos dados.
async function seed() {
  const { call, put: send } = await apiSession(server);
  const put = (bucket, key, size) => send(bucket, key, randomBytes(size));
  for (const name of ['artefatos-de-build', 'backups', 'um-bucket-com-o-nome-mais-comprido-que-a-regra-do-s3-deixa-usar']) {
    await call('POST', '/api/buckets', JSON.stringify({ name }));
  }
  await put('backups', 'banco/2026-12-21.sql.gz', 2_400_000);
  await put('backups', 'banco/2026-12-22.sql.gz', 2_450_000);
  await put('backups', 'configuracao.tar', 81_920);
  await put('backups', 'sites/loja/uploads.tar.zst', 5_300_000);
  await put('backups', `relatorio-consolidado-${'sem-espaco-'.repeat(16)}final.pdf`, 12_000);
  for (let number = 1; number <= 230; number++) {
    await put('artefatos-de-build', `pacote-${String(number).padStart(4, '0')}.zip`, 64);
  }
  await startMultipart(server.api, 'backups', 'video-do-evento.mp4');
}

async function assertFits(width) {
  const found = await browser.evaluate(`(() => {
    const wide = [...document.querySelectorAll('body *')].filter((node) => {
      const box = node.getBoundingClientRect();
      return box.width > 0 && box.right > innerWidth + 1 && !node.closest('.sr, thead');
    });
    return { scroll: document.documentElement.scrollWidth, width: innerWidth, wide: wide.slice(0, 5).map((node) => node.outerHTML.slice(0, 120)) };
  })()`);
  assert.ok(found.scroll <= found.width && found.wide.length === 0, `em ${width}px algo passa da tela: ${JSON.stringify(found)}`);
  // Um fundo já cobriu a página inteira: o título tem de ser o que se vê no lugar dele.
  const cover = await browser.evaluate(`(() => {
    const title = document.querySelector('h1');
    if (document.querySelector('#dialog').open || !title) {
      return '';
    }
    title.scrollIntoView({ block: 'center' });
    const box = title.getBoundingClientRect();
    const onTop = document.elementFromPoint(box.left + 4, box.top + box.height / 2);
    scrollTo(0, 0);
    return title.contains(onTop) ? '' : (onTop?.outerHTML.slice(0, 120) ?? 'nada');
  })()`);
  assert.equal(cover, '', `em ${width}px o título está coberto`);
}

// screens confere a largura em 375, 768 e 1440 nos dois temas e, com CAPTURE=1, grava o print.
async function screens(name) {
  for (const width of [375, 768, 1440]) {
    for (const theme of ['light', 'dark']) {
      await browser.send('Emulation.setDeviceMetricsOverride', { width, height: width === 375 ? 812 : 900, deviceScaleFactor: 1, mobile: false });
      await browser.send('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-color-scheme', value: theme }] });
      await sleep(350);
      await assertFits(width);
      if (process.env.CAPTURE) {
        const { data: image } = await browser.send('Page.captureScreenshot', { format: 'webp', quality: 80 });
        writeFileSync(join(evidence, `${name}-${width}-${theme === 'light' ? 'claro' : 'escuro'}.webp`), image, 'base64');
      }
    }
  }
  await browser.send('Emulation.setDeviceMetricsOverride', { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false });
  await browser.send('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-color-scheme', value: 'light' }] });
}

async function goTo(section, heading) {
  await activate(section);
  await waitFor(`document.querySelector('#content h1')?.textContent.startsWith(${JSON.stringify(heading)})`, `abrir ${heading}`);
}

// Com versões suspensas, restaurar substitui a versão null de vez: só depois de confirmar.
async function restoreWhileSuspended() {
  const { call, put, read } = await apiSession(server);
  const versioning = (enabled) => call('PUT', '/api/buckets/suspenso/versioning', JSON.stringify({ enabled }));
  await call('POST', '/api/buckets', JSON.stringify({ name: 'suspenso' }));
  await versioning(true);
  await put('suspenso', 'a', 'antiga');
  await versioning(false);
  await put('suspenso', 'a', 'atual, sem id');

  await goTo('Buckets', 'Buckets');
  await activate(/^suspenso$/);
  await sees('Versionamento suspenso');
  await activate('Mostrar versões', ' ');
  await sees('Atual');
  await activate(/^Restaurar a, versão/);
  await waitFor(`document.querySelector('#dialog').open && document.querySelector('#dialog').innerText.includes('substituída de vez')`, 'o aviso de que a versão null será substituída');
  await screens('confirmar-restaurar');
  await press('Escape');
  await dialogClosed();
  await sleep(300);
  assert.equal(await read('suspenso', 'a'), 'atual, sem id', 'Esc não preservou o conteúdo atual');

  await activate(/^Restaurar a, versão/);
  await activate('Restaurar e substituir');
  await sees('Versão restaurada');
  assert.equal(await read('suspenso', 'a'), 'antiga');
}

// A pasta aberta vira a chave ao pé da letra: "/fotos/" e "fotos/" são lugares diferentes.
async function uploadUnderLeadingSlash() {
  const { call, put, read } = await apiSession(server);
  await call('POST', '/api/buckets', JSON.stringify({ name: 'literal' }));
  await put('literal', '/fotos/a.txt', 'a');
  await put('literal', 'fotos/notas.txt', 'de outra pasta');

  await goTo('Buckets', 'Buckets');
  await activate(/^literal$/);
  await sees('Versionamento desligado');
  await activate(/^\/$/);
  await sees('(vazio)');
  await activate('fotos/');
  await sees('a.txt');
  await upload('/fotos/', [write('notas.txt', 'da pasta com barra')]);
  assert.equal(await read('literal', 'fotos/notas.txt'), 'de outra pasta', 'o envio sobrescreveu o objeto de outra pasta');
  assert.equal(await read('literal', '/fotos/notas.txt'), 'da pasta com barra');
  await sees('notas.txt');
}

// "Sair" só mostra a tela de entrada quando a sessão acabou mesmo no servidor.
async function leaveOnlyWhenClosed() {
  const sessionStatus = () => browser.evaluate(`fetch('/api/session').then((response) => response.status)`);
  // Entrar em outra aba troca o cookie e deixa esta com o token anti-CSRF antigo.
  const login = JSON.stringify({ accessKey, secretKey });
  assert.equal(await browser.evaluate(`fetch('/api/session', { method: 'POST', headers: { 'X-Blobyard-CSRF': 'login' }, body: ${JSON.stringify(login)} }).then((response) => response.status)`), 200);
  await activate('Sair');
  await sees('Você ainda não saiu');
  await screens('sair-recusado');
  assert.ok(await browser.evaluate(`Boolean(document.querySelector('#content h1'))`), 'a tela fingiu a saída');
  assert.equal(await sessionStatus(), 200);

  await browser.evaluate('window.isBeforeReload = true');
  await browser.send('Page.reload');
  await waitFor(`!window.isBeforeReload && Boolean(document.querySelector('#content h1'))`, 'o console recarregar com a sessão aberta');
  await activate('Sair');
  await waitFor(`document.activeElement?.name === 'accessKey'`, 'a tela de entrada depois de sair');
  assert.equal(await sessionStatus(), 401, 'a sessão continuou aberta depois de sair');

  await type(accessKey);
  await tabTo('Segredo');
  await type(secretKey);
  await press('Enter');
  await waitFor(`Boolean(document.querySelector('#content h1'))`, 'entrar de novo');
}

// O contêiner fica aceso enquanto a linha dele tiver o foco ou o ponteiro: perder um não apaga o outro.
async function boxFollowsFocusAndPointer(name) {
  const row = `[...document.querySelectorAll('#content tbody tr')].find((node) => node.querySelector('td.name').innerText.trim() === ${JSON.stringify(name)})`;
  const { x, y } = await browser.evaluate(`(() => {
    const line = ${row};
    line.scrollIntoView({ block: 'center' });
    const { left, top, height } = line.getBoundingClientRect();
    return { x: left + 4, y: top + height / 2 };
  })()`);
  const movePointer = (position) => browser.send('Input.dispatchMouseEvent', { type: 'mouseMoved', ...position });
  const away = { x: 1, y: 1 };
  const lit = () => browser.evaluate(`[...document.querySelectorAll('.box.pointed')].map((box) => box.title.split(' · ')[0]).join()`);

  await tabTo(`Link assinado de ${name}`);
  assert.equal(await lit(), name, 'o foco não acendeu o contêiner');
  await movePointer({ x, y });
  await movePointer(away);
  assert.equal(await lit(), name, 'o ponteiro saiu e apagou o contêiner da linha com foco');
  await movePointer({ x, y });
  await browser.evaluate('document.activeElement.blur()');
  assert.equal(await lit(), name, 'o foco saiu e apagou o contêiner da linha sob o ponteiro');
  await movePointer(away);
  assert.equal(await lit(), '', 'o contêiner ficou aceso sem foco nem ponteiro');
}

async function run() {
  const binary = process.env.BLOBYARD_BIN ?? join(work, 'blobyard');
  if (!process.env.BLOBYARD_BIN) {
    execFileSync('go', ['build', '-p=2', '-o', binary, './cmd/blobyard'], { cwd: root, stdio: 'inherit', env: { ...process.env, GOMAXPROCS: '2' } });
  }
  mkdirSync(downloads);
  if (process.env.CAPTURE) {
    mkdirSync(evidence, { recursive: true });
  }
  server = await startServer(binary, data);
  browser = await Browser.launch();
  browser.on('Runtime.exceptionThrown', ({ exceptionDetails }) => problems.push(exceptionDetails.exception?.description ?? exceptionDetails.text));
  browser.on('Log.entryAdded', ({ entry }) => ['security', 'javascript'].includes(entry.source) && entry.level === 'error' && problems.push(entry.text));
  browser.on('Page.javascriptDialogOpening', ({ message }) => problems.push(`o navegador abriu um alerta: ${message}`));
  for (const domain of ['Page', 'Runtime', 'Log', 'DOM']) {
    await browser.send(`${domain}.enable`);
  }
  await browser.send('Page.setInterceptFileChooserDialog', { enabled: true });
  await browser.send('Page.setDownloadBehavior', { behavior: 'allow', downloadPath: downloads });
  await browser.send('Emulation.setDeviceMetricsOverride', { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false });
  await browser.send('Page.navigate', { url: server.console });

  await waitFor(`document.activeElement?.name === 'accessKey'`, 'o foco na chave de acesso');
  await type(accessKey);
  await tabTo('Segredo');
  await type('segredo-errado-de-proposito');
  await press('Enter');
  await sees('Chave ou segredo não conferem');
  await screens('entrar');
  await waitFor(`document.activeElement?.name === 'secretKey'`, 'o foco no segredo');
  await type(secretKey);
  await press('Enter');
  await sees('Nenhum bucket ainda');
  await screens('buckets-vazio');

  await tabTo('Nome do novo bucket');
  await type('Nome Inválido');
  await press('Enter');
  await sees('Nome de bucket inválido');
  await browser.evaluate('document.activeElement.select()');
  await type('fotos');
  await press('Enter');
  await sees('Bucket fotos criado');

  await tabTo('Nome do novo bucket');
  await type('temporario');
  await press('Enter');
  await sees('Bucket temporario criado');
  await activate('Ligar versões de temporario');
  await sees('Suspender versões');
  await activate('Suspender versões de temporario');
  await sees('Suspenso');
  await activate('Apagar temporario');
  await activate('Apagar bucket');
  await gone('temporario');

  await activate(/^fotos$/);
  await sees('Bucket vazio');
  await screens('bucket-vazio');

  await activate('Ligar versões');
  await sees('Versionamento ligado');

  await activate('Enviar arquivos');
  await waitFor(`document.activeElement.type === 'file'`, 'o foco no campo de arquivos');
  // Um exemplo dentro do campo parecia a pasta para onde o arquivo ia.
  assert.equal(await browser.evaluate(`[...document.querySelectorAll('#dialog input')].map((node) => node.value + node.placeholder).join('')`), '', 'campo de envio vazio com texto dentro');
  await screens('envio');
  await press('Escape');
  await dialogClosed();

  await upload('viagem/2026/', [write('notas.txt', 'primeira versão'), write(hostile, 'nome hostil')]);
  await activate('viagem/');
  await sees('2026/');
  await activate('2026/');
  await sees('notas.txt');
  assert.ok(await browser.evaluate(`document.querySelector('#content').innerText.includes(${JSON.stringify(hostile)})`), 'nome com HTML não apareceu como texto');
  assert.equal(await browser.evaluate(`document.querySelectorAll('#content img').length`), 0, 'o nome do objeto virou elemento');
  assert.equal(await downloadedText('Baixar notas.txt', 'notas.txt'), 'primeira versão');

  await upload('viagem/2026/', [write('notas.txt', 'segunda versão')]);
  await activate('Mostrar versões', ' ');
  await sees('Atual');
  const rows = (name) => `[...document.querySelectorAll('#content tbody tr')].filter((row) => row.querySelector('td.name').innerText.trim() === ${JSON.stringify(name)}).length`;
  await waitFor(`${rows('notas.txt')} === 2`, 'duas versões de notas.txt');
  await activate(/^Restaurar notas\.txt/);
  await waitFor(`${rows('notas.txt')} === 3`, 'três versões depois de restaurar');
  await screens('versoes');

  // "Restaurar" só existe em versão antiga: Delete ali apaga essa, não a atual.
  await tabTo(/^Restaurar notas\.txt/);
  await press('Delete');
  await sees('Não há como desfazer');
  await screens('confirmar');
  await activate('Apagar versão');
  await waitFor(`${rows('notas.txt')} === 2`, 'duas versões depois de apagar uma');

  await activate('Mostrar versões', ' ');
  await waitFor(`${rows('notas.txt')} === 1`, 'só a versão atual');
  assert.equal(await downloadedText('Baixar notas.txt', 'notas.txt'), 'primeira versão');

  await activate(/^notas\.txt$/);
  await sees('cada um com SHA-256');
  await screens('detalhe');
  await press('Escape');
  await dialogClosed();

  await activate('Link assinado de notas.txt');
  await sees('Vale por');
  await press('Enter');
  await waitFor(`Boolean(document.querySelector('#dialog [data-value]'))`, 'o link gerado');
  const link = await browser.evaluate(`document.querySelector('#dialog [data-value]').textContent`);
  assert.ok(link.startsWith(`${server.api}/fotos/viagem/2026/notas.txt?`), link);
  assert.equal(await (await fetch(link)).text(), 'primeira versão', 'o link assinado não baixou o objeto sem credencial');
  await screens('link');
  await press('Escape');
  await dialogClosed();

  await activate('Apagar notas.txt');
  await sees('marcador de exclusão é criado');
  await activate('Apagar objeto');
  await gone('notas.txt');
  await activate('Mostrar versões', ' ');
  await activate('Desfazer exclusão de notas.txt');
  await sees('Objeto de volta');
  await activate('Mostrar versões', ' ');
  await sees('notas.txt');

  await seed();
  await browser.send('Fetch.enable', { patterns: [{ urlPattern: '*/api/buckets' }] });
  const held = new Promise((resolve) => browser.on('Fetch.requestPaused', resolve));
  await activate('Buckets');
  const { requestId } = await held;
  await waitFor(`Boolean(document.querySelector('.loading[aria-busy]'))`, 'o estado de carregando');
  await screens('carregando');
  await browser.send('Fetch.continueRequest', { requestId });
  await browser.send('Fetch.disable');
  await sees('um-bucket-com-o-nome');
  await screens('buckets');
  await activate(/^artefatos-de-build$/);
  await sees('pacote-0001.zip');
  await activate('Carregar mais');
  await sees('pacote-0230.zip');
  await screens('muitos-objetos');
  await goTo('Buckets', 'Buckets');
  await activate(/^backups$/);
  await sees('configuracao.tar');
  await screens('objetos');
  await boxFollowsFocusAndPointer('configuracao.tar');

  await goTo('Chaves', 'Chaves de acesso');
  await sees('Nenhuma chave extra');
  await tabTo(/^backups$/);
  await press(' ');
  await activate('Criar chave');
  await sees('Copie o segredo agora');
  const secret = await browser.evaluate(`document.querySelector('#dialog [data-value="Segredo"]').textContent`);
  assert.ok(secret.length >= 40, 'segredo curto');
  await screens('chave-criada');
  await tabTo('Já guardei');
  // Sem esperar o evento close: o Chrome só o dispara com quadro na tela, e a aba pode estar oculta.
  assert.ok(await browser.evaluate(`document.activeElement.click(), !document.body.innerHTML.includes(${JSON.stringify(secret)})`), 'o segredo continuou na página depois de fechar');
  await dialogClosed();
  await screens('chaves');
  await activate(/^Revogar BLOBYARD/);
  await activate('Revogar chave');
  await sees('Nenhuma chave extra');

  // Um byte trocado no maior segmento, para a saúde mostrar o dano que o download encontra.
  const segments = readdirSync(join(data, 'seg'), { recursive: true, withFileTypes: true })
    .filter((entry) => entry.isFile())
    .map((entry) => join(entry.parentPath, entry.name));
  const largest = segments.sort((first, second) => readFileSync(second).length - readFileSync(first).length)[0];
  const content = readFileSync(largest);
  content[content.length - 1000] ^= 1;
  writeFileSync(largest, content);
  await goTo('Buckets', 'Buckets');
  await activate(/^backups$/);
  await activate('sites/');
  await activate('loja/');
  await activate('Baixar uploads.tar.zst');
  await sleep(500);

  await goTo('Saúde', 'Saúde');
  await sees('uploads.tar.zst');
  await sees('video-do-evento.mp4');
  await sees('Livre no disco');
  await screens('saude');
  await activate(/^Abortar o envio/);
  await activate('Abortar envio');
  await sees('Nenhum envio em partes pela metade');

  await restoreWhileSuspended();
  await uploadUnderLeadingSlash();
  await leaveOnlyWhenClosed();

  await browser.send('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-reduced-motion', value: 'reduce' }] });
  const moving = await browser.evaluate(`[...document.querySelectorAll('*')].filter((node) => {
    const style = getComputedStyle(node);
    return style.animationName !== 'none' || style.transitionDuration.split(',').some((part) => parseFloat(part) > 0);
  }).length`);
  assert.equal(moving, 0, 'sobrou movimento com prefers-reduced-motion');

  await stopServer(server);
  await goTo('Chaves', 'Não deu para carregar');
  await sees('Não foi possível falar com o blobyard');
  const gap = await browser.evaluate(`document.querySelector('#content .notice').getBoundingClientRect().top - document.querySelector('#content h1').getBoundingClientRect().bottom`);
  assert.ok(gap >= 16, `o título do erro está colado no aviso: ${gap}px`);
  await screens('erro');
  await activate('Tentar de novo');
  await sees('Não foi possível falar com o blobyard');
  await activate('Sair');
  await sees('Você ainda não saiu');

  assert.deepEqual(problems, [], 'erros no navegador');
  console.log(`console: fluxo do critério 26 só com teclado, largura em 375, 768 e 1440 px nos dois temas${process.env.CAPTURE ? `, prints em docs/evidencias/design` : ''}: ok`);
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
