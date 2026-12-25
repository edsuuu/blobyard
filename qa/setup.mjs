// Sobe um blobyard de verdade com dados fictícios e serve as páginas estáticas para qa/screens.spec.mjs.
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:http';
import { extname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { temporaryFolder } from './cdp.mjs';
import { apiSession, firstPort, startMultipart, startServer, stopServer } from './server.mjs';

const root = fileURLToPath(new URL('..', import.meta.url));
const types = { '.html': 'text/html', '.css': 'text/css', '.js': 'text/javascript', '.svg': 'image/svg+xml', '.png': 'image/png', '.webp': 'image/webp', '.woff2': 'font/woff2', '.mp4': 'video/mp4', '.txt': 'text/plain' };

export const longBucket = 'um-bucket-com-o-nome-mais-comprido-que-a-regra-do-s3-deixa-usar';
export const longName = `relatorio-consolidado-${'sem-espaco-'.repeat(16)}final.pdf`;
export const deepFolder = 'clientes/associação de moradores do jardim das palmeiras/2026/12/contratos assinados/';

// O WebKit só abre vídeo de servidor que responde a Range.
function serve(request, response) {
  const { pathname } = new URL(request.url, 'http://localhost');
  let content;
  try {
    assert.match(pathname, /^\/(site|docs|internal\/console\/web)\//);
    content = readFileSync(join(root, decodeURIComponent(pathname.endsWith('/') ? `${pathname}index.html` : pathname)));
  } catch {
    response.writeHead(404).end();
    return;
  }
  const headers = { 'content-type': types[extname(pathname) || '.html'] ?? 'application/octet-stream', 'accept-ranges': 'bytes' };
  const range = request.headers.range?.match(/^bytes=(\d+)-(\d*)$/);
  if (!range) {
    response.writeHead(200, headers).end(content);
    return;
  }
  const start = Number(range[1]);
  const end = Math.min(Number(range[2] || content.length - 1), content.length - 1);
  response.writeHead(206, { ...headers, 'content-range': `bytes ${start}-${end}/${content.length}` }).end(content.subarray(start, end + 1));
}

async function seed(server, data) {
  const { call, put, cookie } = await apiSession(server);
  const versioning = (bucket, enabled) => call('PUT', `/api/buckets/${bucket}/versioning`, JSON.stringify({ enabled }));
  for (const name of ['artefatos-de-build', 'backups', 'fotos', 'suspenso', longBucket]) {
    await call('POST', '/api/buckets', JSON.stringify({ name }));
  }

  await put('backups', 'banco/2026-12-21.sql.gz', randomBytes(2_400_000));
  await put('backups', 'configuracao.tar', randomBytes(81_920));
  await put('backups', 'imagem-do-servidor.tar.zst', randomBytes(5_300_000));
  await put('backups', longName, randomBytes(12_000));
  await put('backups', `${deepFolder}anexo.pdf`, randomBytes(48_000));
  for (let day = 1; day <= 12; day++) {
    await put('backups', `banco-2026-12-${String(day).padStart(2, '0')}.sql.gz`, randomBytes(200_000 * day));
  }
  for (let number = 1; number <= 230; number++) {
    await put('artefatos-de-build', `pacote-${String(number).padStart(4, '0')}.zip`, randomBytes(64));
  }

  await versioning('fotos', true);
  for (const text of ['primeira', 'segunda', 'terceira']) {
    await put('fotos', 'viagem/notas.txt', text);
    await put('fotos', `viagem/${longName}`, text);
  }
  await put('fotos', 'viagem/apagado.txt', 'some da lista');
  await call('DELETE', `/api/buckets/fotos/object?key=${encodeURIComponent('viagem/apagado.txt')}`);

  await versioning('suspenso', true);
  await put('suspenso', 'notas.txt', 'antiga');
  await versioning('suspenso', false);
  await put('suspenso', 'notas.txt', 'atual, sem id');

  await call('POST', '/api/keys', JSON.stringify({ buckets: ['artefatos-de-build', 'backups', 'fotos', 'suspenso', longBucket], readOnly: true }));
  await call('POST', '/api/keys', JSON.stringify({ buckets: ['backups'], readOnly: false }));
  await startMultipart(server.api, 'backups', 'video-do-evento.mp4');
  await startMultipart(server.api, 'backups', longName);

  // Um byte trocado no maior segmento: o download encontra o dano e marca o objeto.
  const [largest] = readdirSync(join(data, 'seg'), { recursive: true, withFileTypes: true })
    .filter((entry) => entry.isFile())
    .map((entry) => join(entry.parentPath, entry.name))
    .sort((first, second) => readFileSync(second).length - readFileSync(first).length);
  const content = readFileSync(largest);
  content[content.length - 1000] ^= 1;
  writeFileSync(largest, content);
  await call('GET', '/api/buckets/backups/download?key=imagem-do-servidor.tar.zst').then((response) => response.text()).catch(() => {});
  const health = await (await call('GET', '/api/health')).json();
  assert.equal(health.corrupted.length, 1, 'o objeto com dano não foi marcado');
  return cookie;
}

export default async function prepare() {
  const work = temporaryFolder();
  const pages = createServer(serve);
  let server;
  const finish = async () => {
    pages.close();
    pages.closeAllConnections();
    await stopServer(server);
    rmSync(work, { recursive: true, force: true });
  };
  try {
    const binary = process.env.BLOBYARD_BIN ?? join(work, 'blobyard');
    if (!process.env.BLOBYARD_BIN) {
      execFileSync('go', ['build', '-p=2', '-o', binary, './cmd/blobyard'], { cwd: root, stdio: 'inherit', env: { ...process.env, GOMAXPROCS: '2' } });
    }
    server = await startServer(binary, join(work, 'data'));
    process.env.QA_COOKIE = await seed(server, join(work, 'data'));
    await new Promise((resolve, reject) => pages.once('error', reject).listen(firstPort + 8, '127.0.0.1', resolve));
  } catch (error) {
    await finish();
    throw error;
  }
  process.env.QA_CONSOLE = server.console;
  process.env.QA_PAGES = `http://127.0.0.1:${firstPort + 8}`;
  return finish;
}
