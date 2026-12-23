// Grava os prints e o vídeo da página com o console de um blobyard de verdade e dados fictícios.
// Uso: node qa/gravar.mjs. Precisa do Chrome e do ffmpeg; BLOBYARD_BIN reaproveita um binário pronto.
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { Browser, sleep, temporaryFolder } from './cdp.mjs';
import { accessKey, apiSession, secretKey, startMultipart, startServer, stopServer } from './servidor.mjs';

const root = fileURLToPath(new URL('..', import.meta.url));
const media = join(root, 'site/media');
const themes = [['light', 'claro'], ['dark', 'escuro']];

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
  await waitFor(`Boolean(document.querySelector('#content h1'))`, 'entrar no console');
}

async function open(hash, expected) {
  await browser.evaluate(`location.hash = ${JSON.stringify(hash)}`);
  await waitFor(`Boolean(document.querySelector('#content h1')) && !document.querySelector('.loading')`, `abrir ${hash}`);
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

async function prints(name, { pointed, isWide = true } = {}) {
  for (const [theme, label] of themes) {
    await paint(theme);
    if (isWide) {
      await resize(1440, 900);
      await rest(pointed);
      await shoot(`${name}-${label}.png`);
    }
    for (const [width, height] of [[768, 900], [375, 812]]) {
      await resize(width, height);
      await rest(pointed);
      await shoot(`${name}-${width}-${label}.webp`);
    }
  }
}

// A saúde não cabe na altura da tela: o print vai do título ao último envio pendente.
async function healthPrints() {
  const sizes = new Set();
  for (const [theme, label] of themes) {
    await paint(theme);
    for (const width of [768, 375]) {
      await resize(width, 812);
      await resize(width, await browser.evaluate('document.documentElement.scrollHeight'));
      await rest();
      const box = await browser.evaluate(`(() => {
        const top = document.querySelector('#content h1').getBoundingClientRect().top - 16;
        return { y: Math.floor(top), height: Math.ceil(document.querySelector('#content').lastElementChild.getBoundingClientRect().bottom + 16 - top) };
      })()`);
      sizes.add(`${width} x ${box.height}`);
      await shoot(`saude-${width}-${label}.webp`, { clip: { x: 0, width, scale: 1, ...box } });
    }
  }
  return [...sizes].join(', ');
}

async function seed() {
  const { call, put } = await apiSession(server);
  const versioning = (bucket) => call('PUT', `/api/buckets/${bucket}/versioning`, JSON.stringify({ enabled: true }));
  for (const name of ['artefatos-de-build', 'backups', 'envios-da-loja', 'fotos']) {
    await call('POST', '/api/buckets', JSON.stringify({ name }));
  }
  // Tamanhos diferentes dão contêineres diferentes. O pátio da primeira dobra (site/index.html) repete esta pasta.
  await put('backups', 'acervo-2026-11.tar.zst', randomBytes(71_000_000));
  for (let day = 1; day <= 22; day++) {
    const date = `2026-12-${String(day).padStart(2, '0')}`;
    await put('backups', `banco-${date}.sql.gz`, randomBytes(620_000 + day * 41_000 + (day % 5) * 90_000));
    if (day % 7 === 6) {
      await put('backups', `acervo-${date}.tar.zst`, randomBytes(9_000_000 + day * 260_000));
    }
  }
  await put('backups', 'configuracao.tar', randomBytes(81_920));
  await put('backups', 'relatorio-mensal.pdf', randomBytes(182_000));
  await put('backups', 'sites/loja/uploads.tar.zst', randomBytes(5_300_000));
  for (let number = 1; number <= 230; number++) {
    await put('artefatos-de-build', `pacote-${String(number).padStart(4, '0')}.zip`, randomBytes(64));
  }
  // O print de 375 px corta antes do bucket "fotos": um dos três de cima precisa mostrar versões ligadas.
  await versioning('envios-da-loja');
  await versioning('fotos');
  await put('fotos', 'viagem/2026/mapa.pdf', randomBytes(48_000));
  for (const text of ['Dia 1: chegada.', 'Dia 1: chegada e praia.', 'Dia 1: chegada, praia e farol.']) {
    await put('fotos', 'viagem/2026/notas.txt', text);
  }
  await startMultipart(server.api, 'backups', 'video-do-evento.mp4', Buffer.alloc(5 * 1024 * 1024, 1));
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
  await waitFor(`Boolean(document.querySelector('#dialog [data-value]'))`, 'o link gerado');
  const link = await browser.evaluate(`document.querySelector('#dialog [data-value]').textContent`);
  const downloaded = Buffer.from(await (await fetch(link)).arrayBuffer());
  assert.ok(downloaded.equals(readFileSync(report)), 'o link assinado não devolveu o arquivo enviado');
  await sleep(3000);
}

// Troca um byte do maior objeto, achado como o README ensina, e sobe de novo para a verificação ver.
async function damage(binary) {
  await stopServer(server);
  const segment = readdirSync(join(data, 'seg'), { recursive: true, withFileTypes: true })
    .filter((entry) => entry.isFile())
    .map((entry) => join(entry.parentPath, entry.name))
    .find((path) => readFileSync(path).includes('"key":"sites/loja/uploads.tar.zst"'));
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
  browser = await Browser.launch();
  browser.on('Runtime.exceptionThrown', ({ exceptionDetails }) => problems.push(exceptionDetails.exception?.description ?? exceptionDetails.text));
  for (const domain of ['Page', 'Runtime', 'DOM']) {
    await browser.send(`${domain}.enable`);
  }
  await seed();

  await signIn();
  await open('#/', 'envios-da-loja');
  await prints('buckets', { isWide: false });
  await open('#/b/backups', 'configuracao.tar');
  await prints('objetos', { pointed: 'acervo-2026-12-20.tar.zst' });
  await open('#/b/fotos?prefix=viagem/2026/&versions=1', 'notas.txt');
  await prints('versoes');

  await resize(1440, 900);
  await paint('light');
  await open('#/', 'envios-da-loja');
  await rest();
  await film(join(media, 'demo.mp4'), tour);

  await damage(binary);
  await signIn();
  await open('#/health', 'video-do-evento.mp4');
  await sees('sites/loja/uploads.tar.zst');
  const sizes = await healthPrints();

  assert.deepEqual(problems, [], 'erros no navegador');
  console.log(`gravação: prints e demo.mp4 em site/media; os prints da saúde têm ${sizes}`);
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
